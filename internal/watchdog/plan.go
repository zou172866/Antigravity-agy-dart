package watchdog

import (
	"fmt"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/keepalive"
	"agy-dart/internal/lease"
	"agy-dart/internal/notify"
	"agy-dart/internal/store"
)

const (
	defaultStaleLeaseMs  int64 = 2 * 60 * 60 * 1000
	defaultOrphanTurn0Ms int64 = 15 * 60 * 1000
)

type action interface {
	isAction()
}

type casLease struct {
	Conv   identity.ConvID
	Event  lease.Event
	Reason string
}

type sendNotify struct {
	Msg         notify.Message
	Desktop     bool
	Remote      bool
	DedupKey    string
	IncidentKey string
}

type fireKeepalive struct {
	Conv            identity.ConvID
	Anchor          int64
	OriginTs        int64
	EffectiveTTLSec int
	Manual          bool
}

type notifyKeepaliveExhausted struct {
	Conv            identity.ConvID
	Anchor          int64
	EffectiveTTLSec int
	Msg             notify.Message
}

type distillArchive struct {
	Conv    identity.ConvID
	Summary string
}

func (casLease) isAction()                 {}
func (sendNotify) isAction()               {}
func (fireKeepalive) isAction()            {}
func (notifyKeepaliveExhausted) isAction() {}
func (distillArchive) isAction()           {}

type convObservation struct {
	LeaseObs          lease.Observation
	TranscriptPath    string
	TranscriptMtimeMs int64
	TranscriptSize    int64
	TranscriptGrowing bool
	Terminal          bool
	HasAssistantSteps bool
	Killed            bool
	Archived          bool
	ArchiveSummary    string
	KeepaliveConv     *store.KeepaliveConvState
	ColdMissTripped   bool
}

type convMemState struct {
	TranscriptPath               string
	LastStatMtimeMs              int64
	LastStatSize                 int64
	LastTranscriptGrowthTs       int64
	LastInspectedMtimeMs         int64
	LastInspectedSize            int64
	LastTerminal                 bool
	LastHasAssistantSteps        bool
	SleepGraceMs                 int64
	LastSleepJumpWallMs          int64
	LastLeaseUpdatedTs           int64
	LastNotifyKey                string
	LastNotifyTs                 int64
	LastKeepaliveExhaustedAnchor int64
	Keepalive                    keepalive.State
	ShortCliffBlocked            bool
	Distilled                    bool
}

type planInput struct {
	WatchdogEnabled      bool
	Leases               []store.LeaseRow
	Obs                  map[identity.ConvID]convObservation
	Mem                  map[identity.ConvID]*convMemState
	Config               config.Snapshot
	DesktopNotifyEnabled bool
	RemoteNotifyEnabled  bool
	GlobalKeepaliveMax   *int
	GlobalKeepaliveSet   bool
	SleepJumpMs          int64
	NowMs                int64
	StaleLeaseMs         int64
	OrphanTurn0Ms        int64
	DistillerEnabled     bool
}

type planResult struct {
	Actions     []action
	Evaluations map[identity.ConvID]SessionStatus
}

func thresholdConfigFromSnapshot(cfg config.Snapshot) lease.ThresholdConfig {
	return lease.ThresholdConfig{
		SuspectRatio:     cfg.WatchdogSuspectRatio,
		SubagentSec:      cfg.WatchdogSubagentSec,
		ToolCmdSec:       cfg.WatchdogToolCmdSec,
		ToolFastSec:      cfg.WatchdogToolFastSec,
		LlmCompoundSec:   cfg.WatchdogLlmCompoundSec,
		LlmReasoningSec:  cfg.WatchdogLlmReasoningSec,
		LlmMultimodalSec: cfg.WatchdogLlmMultimodalSec,
		LlmHighSec:       cfg.WatchdogLlmHighSec,
		LlmLowSec:        cfg.WatchdogLlmLowSec,
	}
}

func plan(in planInput) planResult {
	res := planResult{
		Evaluations: make(map[identity.ConvID]SessionStatus, len(in.Leases)),
	}
	threshCfg := thresholdConfigFromSnapshot(in.Config)
	staleMs := in.StaleLeaseMs
	if staleMs <= 0 {
		staleMs = defaultStaleLeaseMs
	}
	orphanMs := in.OrphanTurn0Ms
	if orphanMs <= 0 {
		orphanMs = defaultOrphanTurn0Ms
	}
	cooldownMs := int64(in.Config.WatchdogNotifyCooldownSec) * 1000
	if cooldownMs < 10_000 {
		cooldownMs = 120_000
	}

	for _, row := range in.Leases {
		l := row.Lease
		cid := row.ConvID
		if cid == "" {
			cid = l.ConversationID
		}
		if cid == "" {
			continue
		}
		obs := in.Obs[cid]
		mem := in.Mem[cid]

		if l.Phase == lease.Idle {
			eval := buildSessionStatus(cid, l, lease.Assess(l, obs.LeaseObs, threshCfg, in.NowMs))
			res.Evaluations[cid] = eval

			if in.DistillerEnabled && obs.Archived && (mem == nil || !mem.Distilled) {
				res.Actions = append(res.Actions, distillArchive{
					Conv:    cid,
					Summary: obs.ArchiveSummary,
				})
			}

			if dec, policy, kaState := decideKeepalive(cid, l, obs, mem, in); dec.Kind == keepalive.Fire {
				res.Actions = append(res.Actions, fireKeepalive{
					Conv:            cid,
					Anchor:          dec.Timing.IdleAnchorTs,
					OriginTs:        dec.Timing.OriginTs,
					EffectiveTTLSec: dec.Timing.EffectiveTTLSec,
					Manual:          false,
				})
			} else if dec.Kind == keepalive.Exhausted &&
				in.RemoteNotifyEnabled &&
				hasNotifyEvent(in.Config.RemoteNotifyEvents, string(notify.EventKeepaliveExhausted)) &&
				(mem == nil || mem.LastKeepaliveExhaustedAnchor != dec.Timing.IdleAnchorTs) {
				res.Actions = append(res.Actions, notifyKeepaliveExhausted{
					Conv:            cid,
					Anchor:          dec.Timing.IdleAnchorTs,
					EffectiveTTLSec: dec.Timing.EffectiveTTLSec,
					Msg: notify.Message{
						Event:          notify.EventKeepaliveExhausted,
						Severity:       "warn",
						Conv:           cid,
						ConvTitle:      l.ConvTitle,
						WorkspaceLabel: l.WorkspaceLabel,
						Cwd:            l.Cwd,
						Lang:           in.Config.UILang,
						Metrics: map[string]any{
							"usedCount":     kaState.UsedCount,
							"maxCount":      policy.MaxCount,
							"remSec":        dec.Timing.RemSec,
							"contextTokens": l.ContextTokens,
						},
					},
				})
			}
			continue
		}

		if obs.Terminal && obs.TranscriptPath != "" {
			stopReason := "transcript_terminal_self_heal"
			res.Actions = append(res.Actions, casLease{
				Conv: cid,
				Event: lease.SidecarHeal{
					ExpectUpdatedTs: l.UpdatedTs,
					ExpectPhase:     l.Phase,
					Subphase:        "self_healed",
					StopReason:      stopReason,
					TranscriptPath:  obs.TranscriptPath,
					TranscriptMtime: obs.TranscriptMtimeMs,
					TranscriptSize:  obs.TranscriptSize,
				},
				Reason: "terminal_self_heal",
			})
			eval := buildSessionStatus(cid, l, lease.Assessment{
				Severity: lease.SeverityIdle,
				Raw:      lease.SeverityIdle,
				Bucket:   "idle",
			})
			eval.SelfHealed = true
			res.Evaluations[cid] = eval
			continue
		}

		leaseObs := obs.LeaseObs
		if mem != nil && leaseObs.SleepGraceMs == 0 {
			leaseObs.SleepGraceMs = mem.SleepGraceMs
		}
		assess := lease.Assess(l, leaseObs, threshCfg, in.NowMs)
		eval := buildSessionStatus(cid, l, assess)
		res.Evaluations[cid] = eval

		isRuntimeStale := staleMs > 0 && assess.SilentMs >= staleMs
		minOrphanMs := int64(assess.StalledSec)*1000 + 60_000
		if orphanMs > minOrphanMs {
			minOrphanMs = orphanMs
		}
		invZero := l.InvocationNum == nil || *l.InvocationNum == 0
		isAbandonedTurn0Orphan := !isRuntimeStale &&
			orphanMs > 0 &&
			l.Phase == lease.LLMInflight &&
			invZero &&
			l.ContextTokens == 0 &&
			l.LastCompletedTool == "" &&
			l.ActiveTool == "" &&
			!obs.TranscriptGrowing &&
			!obs.HasAssistantSteps &&
			l.AckedUntilTs <= in.NowMs &&
			assess.SilentMs >= minOrphanMs

		if isRuntimeStale || isAbandonedTurn0Orphan {
			cause := "orphan_turn0_abandoned"
			if isRuntimeStale {
				cause = "stale_lease_expired"
			}
			res.Actions = append(res.Actions, casLease{
				Conv: cid,
				Event: lease.StaleRetire{
					ExpectUpdatedTs: l.UpdatedTs,
					ExpectPhase:     l.Phase,
					Cause:           cause,
				},
				Reason: cause,
			})
			continue
		}

		if !in.WatchdogEnabled || in.SleepJumpMs != 0 || l.IsSubagent {
			continue
		}
		if assess.Severity != lease.SeverityStalled || l.AckedUntilTs > in.NowMs {
			continue
		}

		dedupKey := assess.IncidentKey
		if dedupKey == "" {
			dedupKey = fmt.Sprintf("%s:%s:%d", cid, l.Phase, l.PhaseChangedTs)
		}
		if mem != nil {
			if mem.LastNotifyKey == dedupKey {
				continue
			}
			if mem.LastNotifyTs > 0 && in.NowMs-mem.LastNotifyTs < cooldownMs {
				continue
			}
		}

		if in.DesktopNotifyEnabled || in.RemoteNotifyEnabled {
			title := l.ConvTitle
			if title == "" {
				title = string(cid)
			}
			body := fmt.Sprintf("%s stalled (%ds silent, phase %s)", title, assess.SilentSec, l.Phase)
			res.Actions = append(res.Actions, sendNotify{
				Msg: notify.Message{
					Event:          notify.EventStall,
					Severity:       assess.Severity.String(),
					Conv:           cid,
					ConvTitle:      l.ConvTitle,
					WorkspaceLabel: l.WorkspaceLabel,
					Cwd:            l.Cwd,
					Title:          "agy-dart Stall Watchdog",
					Body:           body,
					Lang:           in.Config.UILang,
				},
				Desktop:     in.DesktopNotifyEnabled,
				Remote:      in.RemoteNotifyEnabled,
				DedupKey:    dedupKey,
				IncidentKey: assess.IncidentKey,
			})
		}
	}

	return res
}

func hasNotifyEvent(events []string, target string) bool {
	for _, ev := range events {
		if ev == target {
			return true
		}
	}
	return false
}

func decideKeepalive(cid identity.ConvID, l lease.Lease, obs convObservation, mem *convMemState, in planInput) (keepalive.Decision, keepalive.Policy, keepalive.State) {
	if l.IsSubagent {
		return keepalive.Decision{Kind: keepalive.Skip, Reason: "subagent"}, keepalive.Policy{}, keepalive.State{}
	}

	var convEnabled *bool
	var convMax *int
	if obs.KeepaliveConv != nil {
		convEnabled = obs.KeepaliveConv.Enabled
		convMax = obs.KeepaliveConv.MaxCount
	}

	cfgExplicit := in.Config.SourceOf("ttlKeepalive") != config.SourceDefault ||
		in.Config.SourceOf("ttlKeepaliveMaxCount") != config.SourceDefault

	globalMax := 0
	globalExplicit := in.GlobalKeepaliveSet
	if in.GlobalKeepaliveSet && in.GlobalKeepaliveMax != nil {
		globalMax = *in.GlobalKeepaliveMax
	}

	policy := keepalive.Resolve(keepalive.Sources{
		IsSubagent:        l.IsSubagent,
		ConvEnabled:       convEnabled,
		ConvMax:           convMax,
		GlobalMax:         globalMax,
		GlobalMaxExplicit: globalExplicit,
		ConfigEnabled:     in.Config.TTLKeepalive,
		ConfigMaxCount:    in.Config.TTLKeepaliveMaxCount,
		ConfigExplicit:    cfgExplicit,
	})

	var kaState keepalive.State
	var shortCliff bool
	if mem != nil {
		kaState = mem.Keepalive
		shortCliff = mem.ShortCliffBlocked
	}
	if obs.ColdMissTripped {
		kaState.ColdMissTripped = true
	}

	effectiveTTLSec := l.CacheTtlSec
	if effectiveTTLSec <= 0 && in.Config.CacheTTLSec != nil {
		effectiveTTLSec = int(*in.Config.CacheTTLSec)
	}
	if effectiveTTLSec <= 0 {
		effectiveTTLSec = 300
	}

	intervalSec := in.Config.TTLKeepaliveIntervalSec
	if obs.KeepaliveConv != nil && obs.KeepaliveConv.IntervalSec != nil {
		intervalSec = *obs.KeepaliveConv.IntervalSec
	}

	dec := keepalive.Decide(kaState, keepalive.Inputs{
		Lease:             l,
		Policy:            policy,
		Manual:            false,
		SleepJump:         in.SleepJumpMs != 0,
		ShortCliffBlocked: shortCliff,
		EffectiveTTLSec:   effectiveTTLSec,
		LeadSec:           in.Config.TTLKeepaliveLeadSec,
		MinRemainSec:      in.Config.TTLKeepaliveMinRemainSec,
		DeliveryCompSec:   5,
		IntervalSec:       intervalSec,
		MinTokens:         in.Config.TTLKeepaliveMinTokens,
		Killed:            obs.Killed,
		Archived:          obs.Archived,
	}, in.NowMs)

	return dec, policy, kaState
}

func planKeepalive(cid identity.ConvID, l lease.Lease, obs convObservation, mem *convMemState, in planInput) (fireKeepalive, bool) {
	dec, _, _ := decideKeepalive(cid, l, obs, mem, in)
	if dec.Kind != keepalive.Fire {
		return fireKeepalive{}, false
	}
	return fireKeepalive{
		Conv:            cid,
		Anchor:          dec.Timing.IdleAnchorTs,
		OriginTs:        dec.Timing.OriginTs,
		EffectiveTTLSec: dec.Timing.EffectiveTTLSec,
		Manual:          false,
	}, true
}

func buildSessionStatus(cid identity.ConvID, l lease.Lease, assess lease.Assessment) SessionStatus {
	return SessionStatus{
		ConversationID:    cid,
		Phase:             l.Phase,
		Subphase:          l.Subphase,
		Severity:          assess.Severity,
		RawSeverity:       assess.Raw,
		SilentSec:         assess.SilentSec,
		StalledSec:        assess.StalledSec,
		SuspectSec:        assess.SuspectSec,
		ProgressPct:       assess.ProgressPct,
		CauseID:           assess.CauseID,
		IncidentKey:       assess.IncidentKey,
		UpdatedTs:         l.UpdatedTs,
		AckedUntilTs:      l.AckedUntilTs,
		IsSubagent:        l.IsSubagent,
		ConvTitle:         l.ConvTitle,
		Cwd:               l.Cwd,
		WorkspaceLabel:    l.WorkspaceLabel,
		ActiveTool:        l.ActiveTool,
		ActiveToolSummary: l.ActiveToolSummary,
		ContextTokens:     l.ContextTokens,
		Model:             l.Model,
	}
}
