package watchdog

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/diag"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/keepalive"
	"agy-dart/internal/lease"
	"agy-dart/internal/notify"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
)

const keepalivePingPrompt = "Keepalive ping (ignore; reply with a single dot)."

type Distiller interface {
	Distill(ctx context.Context, convID identity.ConvID, summary string) error
}

type Notifiers struct {
	Desktop notify.Desktop
	Remote  notify.Remote
}

type FocusRequest struct {
	ConversationID identity.ConvID
	Cwd            string
	WorkspaceLabel string
	ConvTitle      string
	Source         string
}

type FocusFunc func(ctx context.Context, req FocusRequest) error

type Deps struct {
	DB            *store.DB
	Config        *config.Provider
	Host          hostapi.Conversations
	Notifiers     Notifiers
	Distiller     Distiller
	Log           *diag.Log
	StatFn        func(path string) (os.FileInfo, error)
	ReadTailFn    func(path pathutil.Abs, maxBytes int64) (transcript.Tail, error)
	NowWallMs     func() int64
	NowMono       func() time.Duration
	StaleLeaseMs  int64
	OrphanTurn0Ms int64
	FocusFn       FocusFunc
}

type SessionStatus struct {
	ConversationID    identity.ConvID `json:"conversationId"`
	Phase             lease.Phase     `json:"phase"`
	Subphase          string          `json:"subphase"`
	Severity          lease.Severity  `json:"severity"`
	RawSeverity       lease.Severity  `json:"rawSeverity"`
	SilentSec         int             `json:"silentSec"`
	StalledSec        int             `json:"stalledSec"`
	SuspectSec        int             `json:"suspectSec"`
	ProgressPct       float64         `json:"progressPct"`
	CauseID           string          `json:"causeId"`
	IncidentKey       string          `json:"incidentKey"`
	UpdatedTs         int64           `json:"updatedTs"`
	AckedUntilTs      int64           `json:"ackedUntilTs"`
	IsSubagent        bool            `json:"isSubagent"`
	SelfHealed        bool            `json:"selfHealed"`
	ConvTitle         string          `json:"convTitle"`
	Cwd               string          `json:"cwd"`
	WorkspaceLabel    string          `json:"workspaceLabel"`
	ActiveTool        string          `json:"activeTool"`
	ActiveToolSummary string          `json:"activeToolSummary"`
	ContextTokens     int             `json:"contextTokens"`
	Model             string          `json:"model"`
}

type Status struct {
	WatchdogEnabled            bool
	DesktopNotifyEnabled       bool
	TTLDesktopNotifyEnabled    bool
	LastTickTs                 int64
	SleepGuardCount            int
	LastSleepJumpMs            int64
	StatCalls                  int64
	KeepaliveBusy              bool
	GlobalKeepaliveMax         int
	GlobalKeepaliveIntervalSec int
	Sessions                   map[identity.ConvID]SessionStatus
}

type KeepaliveSnapshot struct {
	ConversationID   identity.ConvID `json:"conversationId"`
	Enabled          bool            `json:"enabled"`
	UsedCount        int             `json:"usedCount"`
	ColdMissTripped  bool            `json:"coldMissTripped,omitempty"`
	MaxCount         int             `json:"maxCount"`
	IntervalSec      int             `json:"intervalSec"`
	IsCustomOverride bool            `json:"isCustomOverride"`
}

type UserActionKind string

const (
	ActionSnooze                    UserActionKind = "snooze"
	ActionMarkIdle                  UserActionKind = "markIdle"
	ActionClearAllActive            UserActionKind = "clearAllActive"
	ActionManualKeepalive           UserActionKind = "manualKeepalive"
	ActionSetConvKeepalive          UserActionKind = "setConvKeepalive"
	ActionSetTTLKeepalive           UserActionKind = "setTtlKeepalive"
	ActionResetTTLKeepalive         UserActionKind = "resetTtlKeepalive"
	ActionResetTTLKeepaliveOverride UserActionKind = "resetTtlKeepaliveOverride"
	ActionSetGlobalKA               UserActionKind = "setGlobalKeepalive"
	ActionSetDesktopNotify          UserActionKind = "setDesktopNotify"
	ActionSetTTLDesktopNotify       UserActionKind = "setTtlDesktopNotify"
	ActionSetSafetyDesktopNotify    UserActionKind = "setSafetyDesktopNotify"
	ActionSetUIAppearance           UserActionKind = "setUiAppearance"
	ActionSetUILang                 UserActionKind = "setUiLang"
	ActionFocus                     UserActionKind = "focus"
)

type UserAction struct {
	Kind              UserActionKind
	ConversationID    identity.ConvID
	SnoozeSec         int
	Reason            string
	Source            string
	SkipOSFocus       bool
	Enabled           *bool
	MaxCount          *int
	IntervalSec       *int
	FollowGlobal      bool
	ResetCount        bool
	UIAppearancePatch *store.UIAppearancePatch
}

type ActionResult struct {
	OK             bool            `json:"ok"`
	ConversationID identity.ConvID `json:"conversationId,omitempty"`
	SnoozedUntilTs int64           `json:"snoozedUntilTs,omitempty"`
	Phase          lease.Phase     `json:"phase"`
	ClearedCount   int             `json:"clearedCount,omitempty"`
	Focused        bool            `json:"focused,omitempty"`
	Error          string          `json:"error,omitempty"`
}

type shortCliffEntry struct {
	postCompact bool
	checkedAt   int64
}

const maxShortCliffCacheEntries = 256

const (
	maxIdleLeaseRetentionMs    int64 = 24 * 60 * 60 * 1000
	maxIdleLeaseRetentionCount       = 256
	idleLeaseOverflowMinAgeMs  int64 = 30 * 60 * 1000
	idleLeasePruneIntervalMs   int64 = 5 * 60 * 1000
)

type Monitor struct {
	deps Deps

	tickMu               sync.Mutex
	kaMu                 sync.Mutex
	kaPersistMu          sync.Mutex
	mu                   sync.RWMutex
	clock                driftClock
	lastIdleLeasePruneTs int64
	convMem              map[identity.ConvID]*convMemState
	kaOverrides          map[identity.ConvID]store.KeepaliveConvState
	shortCliffCache      map[string]shortCliffEntry
	shortCliffOrder      []string
	lastStatus           Status
	statCalls            atomic.Int64
	tailReadCount        atomic.Int64
	keepaliveBusy        atomic.Int32
	hasPoller            atomic.Bool
	desktopOver          *bool
	ttlDesktopOver       *bool
	globalKAMax          *int
	globalKASet          bool
	globalKAIntervalSec  *int
	globalKAIntervalSet  bool
}

func New(deps Deps) *Monitor {
	if deps.StatFn == nil {
		deps.StatFn = os.Stat
	}
	if deps.ReadTailFn == nil {
		deps.ReadTailFn = transcript.ReadTail
	}
	if deps.NowWallMs == nil {
		deps.NowWallMs = func() int64 { return time.Now().UnixMilli() }
	}
	if deps.NowMono == nil {
		origin := time.Now()
		deps.NowMono = func() time.Duration { return time.Since(origin) }
	}
	m := &Monitor{
		deps:            deps,
		convMem:         make(map[identity.ConvID]*convMemState),
		kaOverrides:     make(map[identity.ConvID]store.KeepaliveConvState),
		shortCliffCache: make(map[string]shortCliffEntry),
		lastStatus: Status{
			Sessions: make(map[identity.ConvID]SessionStatus),
		},
	}
	m.loadKeepaliveState()
	return m
}

func (m *Monitor) TailReadCount() int64 {
	return m.tailReadCount.Load()
}

func (m *Monitor) Run(ctx context.Context) {
	m.hasPoller.Store(true)
	defer m.hasPoller.Store(false)

	m.Tick(ctx)
	for {
		pollMs := pollIntervalMs(m.currentConfig().WatchdogPollMs)
		timer := time.NewTimer(time.Duration(pollMs) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			m.Tick(ctx)
		}
	}
}

func (m *Monitor) currentConfig() config.Snapshot {
	if m.deps.Config == nil {
		return config.Snapshot{}
	}
	return m.deps.Config.Current()
}

func pollIntervalMs(ms int) int64 {
	if ms < 1_000 {
		return 5_000
	}
	return int64(ms)
}

func keepaliveConfigured(cfg *config.Snapshot) bool {
	return cfg.SourceOf("ttlKeepalive") != config.SourceDefault ||
		cfg.SourceOf("ttlKeepaliveMaxCount") != config.SourceDefault
}

func clampGlobalKeepaliveMax(v int) int {
	if v < 0 {
		return 0
	}
	if v > 20 {
		return 20
	}
	return v
}

func clampKeepaliveIntervalSec(v int) int {
	if v == 0 || v < 60 || v > 3600 {
		return 0
	}
	return v
}

func (m *Monitor) resolveGlobalKeepaliveIntervalSec(cfg config.Snapshot) (int, bool) {
	if m.deps.Config != nil && cfg.SourceOf("ttlKeepaliveIntervalSec") == config.SourceEnv {
		return clampKeepaliveIntervalSec(cfg.TTLKeepaliveIntervalSec), true
	}
	m.mu.RLock()
	inMemSet := m.globalKAIntervalSet
	var inMemVal int
	if inMemSet && m.globalKAIntervalSec != nil {
		inMemVal = clampKeepaliveIntervalSec(*m.globalKAIntervalSec)
	}
	m.mu.RUnlock()
	if inMemSet {
		return inMemVal, true
	}
	if m.deps.DB != nil {
		if raw, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyKeepaliveGlobalIntervalSec()); err == nil && ok {
			return clampKeepaliveIntervalSec(int(raw)), true
		}
	}
	return clampKeepaliveIntervalSec(cfg.TTLKeepaliveIntervalSec), false
}

func (m *Monitor) resolveGlobalKeepaliveMax(cfg config.Snapshot) (int, bool) {
	if m.deps.Config != nil {
		if cfg.SourceOf("ttlKeepalive") == config.SourceEnv && !cfg.TTLKeepalive {
			return 0, true
		}
		if cfg.SourceOf("ttlKeepaliveMaxCount") == config.SourceEnv {
			return clampGlobalKeepaliveMax(cfg.TTLKeepaliveMaxCount), true
		}
	}
	m.mu.RLock()
	inMemSet := m.globalKASet
	var inMemVal int
	if inMemSet && m.globalKAMax != nil {
		inMemVal = clampGlobalKeepaliveMax(*m.globalKAMax)
	}
	m.mu.RUnlock()
	if inMemSet {
		return inMemVal, true
	}
	if m.deps.DB != nil {
		if raw, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyKeepaliveGlobalMax()); err == nil && ok {
			return clampGlobalKeepaliveMax(int(raw)), true
		}
	}
	if !cfg.TTLKeepalive {
		return 0, false
	}
	return clampGlobalKeepaliveMax(cfg.TTLKeepaliveMaxCount), false
}

func (m *Monitor) resolveDesktopNotifyPref(cfg config.Snapshot, cfgField string, cfgVal bool, memOver *bool, key store.MetaKey[string]) bool {
	if m.deps.Config != nil {
		if src := cfg.SourceOf(cfgField); src == config.SourceEnv || src == config.SourceEnvLegacy || src == config.SourceEnvDisable {
			return cfgVal
		}
	}
	if memOver != nil {
		return *memOver
	}
	if m.deps.DB != nil {
		if raw, ok, err := store.GetMeta(m.deps.DB.Q, key); err == nil && ok {
			if parsed, valid := store.ParseMetaBool(raw); valid {
				return parsed
			}
		}
	}
	return cfgVal
}

func (m *Monitor) Snapshot() Status {
	cfg := m.currentConfig()
	globalMax, _ := m.resolveGlobalKeepaliveMax(cfg)
	globalInterval, _ := m.resolveGlobalKeepaliveIntervalSec(cfg)

	m.mu.RLock()
	desktopOver := m.desktopOver
	ttlDesktopOver := m.ttlDesktopOver
	cp := m.lastStatus
	cp.Sessions = make(map[identity.ConvID]SessionStatus, len(m.lastStatus.Sessions))
	for k, v := range m.lastStatus.Sessions {
		cp.Sessions[k] = v
	}
	m.mu.RUnlock()

	cp.DesktopNotifyEnabled = m.resolveDesktopNotifyPref(cfg, "watchdogDesktopNotify", cfg.WatchdogDesktopNotify, desktopOver, store.KeyWatchdogDesktopNotify())
	cp.TTLDesktopNotifyEnabled = m.resolveDesktopNotifyPref(cfg, "ttlDesktopNotify", cfg.TTLDesktopNotify, ttlDesktopOver, store.KeyTTLDesktopNotify())
	cp.StatCalls = m.statCalls.Load()
	cp.KeepaliveBusy = m.KeepaliveBusy()
	cp.GlobalKeepaliveMax = globalMax
	cp.GlobalKeepaliveIntervalSec = globalInterval
	return cp
}

func (m *Monitor) KeepaliveBusy() bool {
	return m.keepaliveBusy.Load() > 0
}

func (m *Monitor) KeepaliveInfo(convID identity.ConvID) KeepaliveSnapshot {
	targetConv := convID
	if targetConv.IsDefaultOrEmpty() {
		targetConv = identity.ConvID("__unbound__")
	}
	cfg := m.currentConfig()

	var convEnabled *bool
	var convMax *int
	var convInterval *int
	var isSubagent bool
	var hasOverride bool

	var leaseRow lease.Lease
	var hasLease bool
	if m.deps.DB != nil {
		if ks, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyKeepaliveConv(targetConv)); err == nil && ok {
			convEnabled = ks.Enabled
			convMax = ks.MaxCount
			convInterval = ks.IntervalSec
			hasOverride = ks.Enabled != nil || ks.MaxCount != nil || ks.IntervalSec != nil
		}
		if targetConv != "__unbound__" {
			if l, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyWatchdogLease(targetConv)); err == nil && ok {
				leaseRow = l
				hasLease = true
				isSubagent = l.IsSubagent
			}
		}
	}

	m.mu.RLock()
	if !hasOverride {
		if ks, ok := m.kaOverrides[targetConv]; ok {
			convEnabled = ks.Enabled
			convMax = ks.MaxCount
			convInterval = ks.IntervalSec
			hasOverride = ks.Enabled != nil || ks.MaxCount != nil || ks.IntervalSec != nil
		}
	}
	var ka keepalive.State
	if cm, ok := m.convMem[targetConv]; ok {
		ka = cm.Keepalive
	}
	if st, ok := m.lastStatus.Sessions[targetConv]; ok && st.IsSubagent {
		isSubagent = true
	}
	m.mu.RUnlock()
	if hasLease && shouldResetKeepaliveForUserTurn(ka, leaseRow) {
		ka = keepalive.State{}
	}

	globalMax, globalExplicit := m.resolveGlobalKeepaliveMax(cfg)

	policy := keepalive.Resolve(keepalive.Sources{
		IsSubagent:        isSubagent,
		ConvEnabled:       convEnabled,
		ConvMax:           convMax,
		GlobalMax:         globalMax,
		GlobalMaxExplicit: globalExplicit,
		ConfigEnabled:     cfg.TTLKeepalive,
		ConfigMaxCount:    cfg.TTLKeepaliveMaxCount,
		ConfigExplicit:    keepaliveConfigured(&cfg),
	})

	intervalSec, _ := m.resolveGlobalKeepaliveIntervalSec(cfg)
	if convInterval != nil {
		intervalSec = *convInterval
	}

	return KeepaliveSnapshot{
		ConversationID:   targetConv,
		Enabled:          policy.Enabled,
		UsedCount:        ka.UsedCount,
		ColdMissTripped:  ka.ColdMissTripped,
		MaxCount:         policy.MaxCount,
		IntervalSec:      intervalSec,
		IsCustomOverride: !isSubagent && hasOverride,
	}
}

func (m *Monitor) Tick(ctx context.Context) Status {
	m.tickMu.Lock()
	defer m.tickMu.Unlock()

	cfg := m.currentConfig()
	nowWall := m.deps.NowWallMs()
	nowMono := m.deps.NowMono()
	pollMs := pollIntervalMs(cfg.WatchdogPollMs)

	m.mu.Lock()
	driftMs := m.clock.Step(nowWall, nowMono, pollMs, m.hasPoller.Load())
	if driftMs != 0 {
		for _, st := range m.convMem {
			st.SleepGraceMs += driftMs
			st.LastSleepJumpWallMs = nowWall
			if st.LastTranscriptGrowthTs > 0 {
				shifted := st.LastTranscriptGrowthTs + driftMs
				if shifted < 0 {
					shifted = 0
				} else if shifted > nowWall {
					shifted = nowWall
				}
				st.LastTranscriptGrowthTs = shifted
			}
		}
	}
	m.mu.Unlock()

	var leases []store.LeaseRow
	if m.deps.DB != nil {
		var err error
		leases, err = store.AllLeases(m.deps.DB.Q)
		if err != nil && m.deps.Log != nil {
			m.deps.Log.Err("watchdog.AllLeases", err)
		}
		leases = m.pruneExpiredIdleLeases(ctx, leases, nowWall)
	}

	if len(leases) > 0 {
		kaDirty := false
		m.mu.Lock()
		for _, r := range leases {
			if cm, ok := m.convMem[r.ConvID]; ok && shouldResetKeepaliveForUserTurn(cm.Keepalive, r.Lease) {
				cm.Keepalive = keepalive.State{}
				cm.LastKeepaliveExhaustedAnchor = 0
				kaDirty = true
			}
		}
		m.mu.Unlock()
		if kaDirty {
			m.saveKeepaliveState()
		}
	}

	resolvedGlobalMax, globalKASet := m.resolveGlobalKeepaliveMax(cfg)
	resolvedGlobalInterval, globalKAIntervalSet := m.resolveGlobalKeepaliveIntervalSec(cfg)
	obs := m.observe(ctx, leases, cfg, resolvedGlobalMax, globalKASet, nowWall)

	m.mu.Lock()
	memSnap := make(map[identity.ConvID]*convMemState, len(leases))
	for _, r := range leases {
		st := m.getOrCreateMemLocked(r.ConvID)
		if r.Lease.UpdatedTs != st.LastLeaseUpdatedTs {
			st.LastLeaseUpdatedTs = r.Lease.UpdatedTs
			if r.Lease.Phase == lease.Idle {
				st.SleepGraceMs = 0
				st.LastTranscriptGrowthTs = 0
			}
		}
		cp := *st
		memSnap[r.ConvID] = &cp
	}
	desktopOver := m.desktopOver
	ttlDesktopOver := m.ttlDesktopOver
	sleepGuardCount := m.clock.sleepGuardCount
	lastSleepJumpMs := m.clock.lastSleepJumpMs
	m.mu.Unlock()

	desktopEnabled := m.resolveDesktopNotifyPref(cfg, "watchdogDesktopNotify", cfg.WatchdogDesktopNotify, desktopOver, store.KeyWatchdogDesktopNotify())
	ttlDesktopEnabled := m.resolveDesktopNotifyPref(cfg, "ttlDesktopNotify", cfg.TTLDesktopNotify, ttlDesktopOver, store.KeyTTLDesktopNotify())

	var globalKAMax *int
	if globalKASet {
		v := resolvedGlobalMax
		globalKAMax = &v
	}
	var globalKAInterval *int
	if globalKAIntervalSet {
		iv := resolvedGlobalInterval
		globalKAInterval = &iv
	}

	planRes := plan(planInput{
		WatchdogEnabled:            cfg.StallWatchdog,
		Leases:                     leases,
		Obs:                        obs,
		Mem:                        memSnap,
		Config:                     cfg,
		DesktopNotifyEnabled:       desktopEnabled,
		RemoteNotifyEnabled:        cfg.RemoteNotifyEnabled,
		GlobalKeepaliveMax:         globalKAMax,
		GlobalKeepaliveSet:         globalKASet,
		GlobalKeepaliveIntervalSec: globalKAInterval,
		SleepJumpMs:                driftMs,
		NowMs:                      nowWall,
		StaleLeaseMs:               m.deps.StaleLeaseMs,
		OrphanTurn0Ms:              m.deps.OrphanTurn0Ms,
		DistillerEnabled:           m.deps.Distiller != nil,
	})

	m.apply(ctx, planRes.Actions, nowWall)

	status := Status{
		WatchdogEnabled:            cfg.StallWatchdog,
		DesktopNotifyEnabled:       desktopEnabled,
		TTLDesktopNotifyEnabled:    ttlDesktopEnabled,
		LastTickTs:                 nowWall,
		SleepGuardCount:            sleepGuardCount,
		LastSleepJumpMs:            lastSleepJumpMs,
		StatCalls:                  m.statCalls.Load(),
		KeepaliveBusy:              m.KeepaliveBusy(),
		GlobalKeepaliveMax:         resolvedGlobalMax,
		GlobalKeepaliveIntervalSec: resolvedGlobalInterval,
		Sessions:                   planRes.Evaluations,
	}

	m.mu.Lock()
	m.lastStatus = status
	m.mu.Unlock()

	return status
}

func (m *Monitor) deleteLeaseIfUnchanged(
	ctx context.Context,
	cid identity.ConvID,
	expectUpdatedTs int64,
	expectPhase lease.Phase,
) (deleted bool, current *lease.Lease) {
	if m.deps.DB == nil {
		return false, nil
	}
	err := m.deps.DB.Update(ctx, func(tx *store.Tx) error {
		var txErr error
		deleted, current, txErr = store.DeleteLeaseIfUnchanged(tx, cid, expectUpdatedTs, expectPhase)
		return txErr
	})
	if err != nil {
		if m.deps.Log != nil {
			m.deps.Log.Err("watchdog.deleteLeaseIfUnchanged", err)
		}
		return false, nil
	}
	if deleted {
		m.mu.Lock()
		if cm, ok := m.convMem[cid]; ok && !cm.Keepalive.InFlight {
			delete(m.convMem, cid)
		}
		m.mu.Unlock()
	}
	return deleted, current
}

func (m *Monitor) pruneExpiredIdleLeases(ctx context.Context, leases []store.LeaseRow, nowWall int64) []store.LeaseRow {
	if m.deps.DB == nil || len(leases) == 0 {
		return leases
	}
	if m.lastIdleLeasePruneTs > 0 && nowWall-m.lastIdleLeasePruneTs < idleLeasePruneIntervalMs {
		return leases
	}
	m.lastIdleLeasePruneTs = nowWall

	kept := make([]store.LeaseRow, 0, len(leases))
	var prunableIdle []store.LeaseRow
	for _, row := range leases {
		l := row.Lease
		cid := cmp.Or(row.ConvID, l.ConversationID)
		isPrunableIdle := l.Phase == lease.Idle && l.Subphase != "stopped_bg_pending"
		if isPrunableIdle && (l.UpdatedTs <= 0 || nowWall-l.UpdatedTs > maxIdleLeaseRetentionMs) {
			deleted, cur := m.deleteLeaseIfUnchanged(ctx, cid, l.UpdatedTs, l.Phase)
			if deleted {
				continue
			}
			if cur != nil {
				kept = append(kept, store.LeaseRow{ConvID: cid, Lease: *cur})
				continue
			}
		}
		if isPrunableIdle {
			prunableIdle = append(prunableIdle, row)
		}
		kept = append(kept, row)
	}

	if len(prunableIdle) <= maxIdleLeaseRetentionCount {
		return kept
	}

	sort.Slice(prunableIdle, func(i, j int) bool {
		if prunableIdle[i].Lease.UpdatedTs != prunableIdle[j].Lease.UpdatedTs {
			return prunableIdle[i].Lease.UpdatedTs > prunableIdle[j].Lease.UpdatedTs
		}
		return prunableIdle[i].ConvID < prunableIdle[j].ConvID
	})

	overflowByID := make(map[identity.ConvID]store.LeaseRow)
	for i := maxIdleLeaseRetentionCount; i < len(prunableIdle); i++ {
		cand := prunableIdle[i]
		if nowWall-cand.Lease.UpdatedTs >= idleLeaseOverflowMinAgeMs {
			overflowByID[cand.ConvID] = cand
		}
	}
	if len(overflowByID) == 0 {
		return kept
	}

	finalKept := make([]store.LeaseRow, 0, len(kept))
	for _, row := range kept {
		cid := cmp.Or(row.ConvID, row.Lease.ConversationID)
		if ov, ok := overflowByID[cid]; ok && ov.Lease.UpdatedTs == row.Lease.UpdatedTs && ov.Lease.Phase == row.Lease.Phase {
			deleted, cur := m.deleteLeaseIfUnchanged(ctx, cid, row.Lease.UpdatedTs, row.Lease.Phase)
			if deleted {
				continue
			}
			if cur != nil {
				finalKept = append(finalKept, store.LeaseRow{ConvID: cid, Lease: *cur})
				continue
			}
		}
		finalKept = append(finalKept, row)
	}
	return finalKept
}

func (m *Monitor) observe(
	ctx context.Context,
	leases []store.LeaseRow,
	cfg config.Snapshot,
	resolvedGlobalMax int,
	globalKASet bool,
	nowWall int64,
) map[identity.ConvID]convObservation {
	cfgExplicit := keepaliveConfigured(&cfg)

	out := make(map[identity.ConvID]convObservation, len(leases))
	for _, row := range leases {
		l := row.Lease
		cid := cmp.Or(row.ConvID, l.ConversationID)
		var o convObservation

		if l.Phase == lease.Idle {
			if m.deps.DB != nil {
				if ks, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyKeepaliveConv(cid)); err == nil && ok {
					o.KeepaliveConv = &ks
				}
			} else {
				m.mu.RLock()
				if ks, ok := m.kaOverrides[cid]; ok {
					cp := ks
					o.KeepaliveConv = &cp
				}
				m.mu.RUnlock()
			}
			m.mu.RLock()
			distilled := false
			checkReply := false
			if cm, ok := m.convMem[cid]; ok {
				distilled = cm.Distilled
				checkReply = cm.Keepalive.PendingAck && l.IdleAnchorTs >= cm.Keepalive.LastSentTs && l.UpdatedTs != cm.LastLeaseUpdatedTs
			}
			m.mu.RUnlock()

			needDistill := m.deps.Distiller != nil && !distilled
			needKeepaliveSummary := false
			if !l.IsSubagent && l.Subphase == "stopped" {
				// Inspect a newly stopped keepalive once. The pre-send guard
				// retries if the planner had not been flushed at Stop.
				if checkReply {
					m.evaluateShortCliffGuard(cid, l.TranscriptPath, l.IdleAnchorTs, nowWall)
				}
				var convEnabled *bool
				var convMax *int
				if o.KeepaliveConv != nil {
					convEnabled = o.KeepaliveConv.Enabled
					convMax = o.KeepaliveConv.MaxCount
				}
				policy := keepalive.Resolve(keepalive.Sources{
					IsSubagent:        l.IsSubagent,
					ConvEnabled:       convEnabled,
					ConvMax:           convMax,
					GlobalMax:         resolvedGlobalMax,
					GlobalMaxExplicit: globalKASet,
					ConfigEnabled:     cfg.TTLKeepalive,
					ConfigMaxCount:    cfg.TTLKeepaliveMaxCount,
					ConfigExplicit:    cfgExplicit,
				})
				needKeepaliveSummary = policy.Enabled
			}
			if m.deps.Host != nil && (needDistill || needKeepaliveSummary) {
				if sum, ok := m.deps.Host.Summary(cid); ok && sum.Found {
					o.Killed = sum.Killed
					o.Archived = sum.Archived
					o.ArchiveSummary = sum.Title
				}
			}
			out[cid] = o
			continue
		}

		txPath := strings.TrimSpace(l.TranscriptPath)
		if txPath != "" {
			o.TranscriptPath = txPath
			m.statCalls.Add(1)
			if st, err := m.deps.StatFn(txPath); err == nil && st != nil {
				mtimeMs := st.ModTime().UnixMilli()
				size := st.Size()
				o.TranscriptMtimeMs = mtimeMs
				o.TranscriptSize = size

				m.mu.Lock()
				mem := m.getOrCreateMemLocked(cid)
				samePath := mem.TranscriptPath == txPath
				if !samePath || size != mem.LastStatSize || mtimeMs != mem.LastStatMtimeMs {
					if samePath && (size > mem.LastStatSize || mtimeMs > mem.LastStatMtimeMs) {
						o.TranscriptGrowing = true
						mem.LastTranscriptGrowthTs = nowWall
						mem.LastNotifyKey = "" // Keep the time-based cooldown across growth.
					} else if mtimeMs > 0 {
						mem.LastTranscriptGrowthTs = mtimeMs
					}
					mem.TranscriptPath = txPath
					mem.LastStatSize = size
					mem.LastStatMtimeMs = mtimeMs
				}
				if !samePath || size == 0 {
					mem.LastInspectedSize = -1
					mem.LastTerminal = false
					mem.LastHasAssistantSteps = false
					mem.LastAssistantTs = 0
				}
				needTail := size > 0 && (size != mem.LastInspectedSize || mtimeMs != mem.LastInspectedMtimeMs)
				var assistantTs int64
				if !needTail {
					o.Terminal = mem.LastTerminal
					o.HasAssistantSteps = mem.LastHasAssistantSteps
					assistantTs = mem.LastAssistantTs
				}
				sleepGrace := mem.SleepGraceMs
				growthTs := mem.LastTranscriptGrowthTs
				m.mu.Unlock()

				o.LeaseObs.SleepGraceMs = sleepGrace
				o.LeaseObs.TranscriptGrowthTs = growthTs

				if needTail {
					if tail, err := m.readTail(txPath, 0); err == nil {
						o.Terminal = tail.Terminal
						o.HasAssistantSteps = tail.HasAssistantSteps
						assistantTs = tail.LastAssistantAt.UnixMilli()
						o.LeaseObs.TranscriptGrowthTs = max(growthTs, tail.LastGrowth.UnixMilli())
						m.mu.Lock()
						mem := m.getOrCreateMemLocked(cid)
						mem.LastInspectedSize = size
						mem.LastInspectedMtimeMs = mtimeMs
						mem.LastTerminal = tail.Terminal
						mem.LastHasAssistantSteps = tail.HasAssistantSteps
						mem.LastAssistantTs = assistantTs
						m.mu.Unlock()
					}
				}
				// An undated primary response rules out abandonment but cannot
				// establish that the current turn has already finished.
				o.HasAssistantSteps = o.HasAssistantSteps && (assistantTs <= 0 || assistantTs >= l.StartedTs)
				o.Terminal = o.Terminal && assistantTs > 0 && assistantTs >= l.StartedTs
			}
		} else {
			m.mu.RLock()
			if mem, ok := m.convMem[cid]; ok {
				o.LeaseObs.SleepGraceMs = mem.SleepGraceMs
				o.LeaseObs.TranscriptGrowthTs = mem.LastTranscriptGrowthTs
			}
			m.mu.RUnlock()
		}

		out[cid] = o
	}
	return out
}

func (m *Monitor) readTail(path string, maxBytes int64) (transcript.Tail, error) {
	abs, err := pathutil.Resolve("", path)
	if err != nil {
		return transcript.Tail{}, err
	}
	m.tailReadCount.Add(1)
	return m.deps.ReadTailFn(abs, maxBytes)
}

func (m *Monitor) apply(ctx context.Context, acts []action, nowWall int64) {
	for _, act := range acts {
		switch a := act.(type) {
		case casLease:
			m.applyCASLease(ctx, a, nowWall)
		case sendNotify:
			m.applyNotify(ctx, a, nowWall)
		case fireKeepalive:
			m.applyKeepalive(ctx, a, nowWall)
		case notifyKeepaliveExhausted:
			m.applyKeepaliveExhausted(ctx, a, nowWall)
		case distillArchive:
			m.applyDistill(ctx, a)
		}
	}
}

func (m *Monitor) applyCASLease(ctx context.Context, a casLease, nowWall int64) {
	if m.deps.DB == nil {
		return
	}
	var updated bool
	err := m.deps.DB.Update(ctx, func(tx *store.Tx) error {
		return store.UpdateLease(tx, a.Conv, func(old lease.Lease) (lease.Lease, bool) {
			next, changed := lease.Transition(old, a.Event, nowWall)
			if !changed {
				return old, false
			}
			updated = true
			return next, true
		})
	})
	if err != nil {
		if m.deps.Log != nil {
			m.deps.Log.Err("watchdog.applyCASLease", err)
		}
		return
	}
	if updated {
		m.mu.Lock()
		st := m.getOrCreateMemLocked(a.Conv)
		st.LastLeaseUpdatedTs = nowWall
		st.SleepGraceMs = 0
		st.LastSleepJumpWallMs = 0
		st.LastTranscriptGrowthTs = 0
		st.LastNotifyKey = ""
		m.mu.Unlock()
	}
}

func (m *Monitor) applyNotify(ctx context.Context, a sendNotify, nowWall int64) {
	m.mu.Lock()
	st := m.getOrCreateMemLocked(a.Msg.Conv)
	st.LastNotifyKey = a.DedupKey
	st.LastNotifyTs = nowWall
	m.mu.Unlock()

	if a.Desktop && m.deps.Notifiers.Desktop != nil {
		if _, err := m.deps.Notifiers.Desktop.Show(ctx, a.Msg); err != nil && m.deps.Log != nil {
			m.deps.Log.Err("watchdog.desktopNotify", err)
		}
	}
	if a.Remote && m.deps.Notifiers.Remote != nil {
		if err := m.deps.Notifiers.Remote.Send(ctx, a.Msg); err != nil && m.deps.Log != nil {
			m.deps.Log.Err("watchdog.remoteNotify", err)
		}
	}
}

func shortCliffCacheKey(convID identity.ConvID, idleAnchorTs int64) string {
	return fmt.Sprintf("%s:%d", convID, idleAnchorTs)
}

func (m *Monitor) deleteShortCliffCache(convID identity.ConvID, idleAnchorTs int64) {
	key := shortCliffCacheKey(convID, idleAnchorTs)
	m.mu.Lock()
	delete(m.shortCliffCache, key)
	m.removeShortCliffOrderLocked(key)
	m.mu.Unlock()
}

func (m *Monitor) removeShortCliffOrderLocked(key string) {
	n := 0
	for _, k := range m.shortCliffOrder {
		if k != key {
			m.shortCliffOrder[n] = k
			n++
		}
	}
	clear(m.shortCliffOrder[n:])
	m.shortCliffOrder = m.shortCliffOrder[:n]
}

// /compact does not advance the idle anchor. Persist positive postCompact
// verdicts across ticks; negative results stay scoped to the current tick only.
func (m *Monitor) evaluateShortCliffGuard(convID identity.ConvID, transcriptPath string, idleAnchorTs, nowWall int64) bool {
	txRaw := strings.TrimSpace(transcriptPath)
	if convID == "" || txRaw == "" {
		return false
	}
	key := shortCliffCacheKey(convID, idleAnchorTs)

	m.mu.RLock()
	cached, hasCached := m.shortCliffCache[key]
	m.mu.RUnlock()
	if hasCached && (cached.postCompact || cached.checkedAt == nowWall) {
		return cached.postCompact
	}

	remember := func(postCompact bool) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, exists := m.shortCliffCache[key]; !exists && len(m.shortCliffCache) >= maxShortCliffCacheEntries {
			for len(m.shortCliffOrder) > 0 && len(m.shortCliffCache) >= maxShortCliffCacheEntries {
				oldest := m.shortCliffOrder[0]
				m.shortCliffOrder = m.shortCliffOrder[1:]
				delete(m.shortCliffCache, oldest)
			}
		}
		if _, exists := m.shortCliffCache[key]; !exists {
			m.removeShortCliffOrderLocked(key)
			m.shortCliffOrder = append(m.shortCliffOrder, key)
		}
		m.shortCliffCache[key] = shortCliffEntry{
			postCompact: postCompact,
			checkedAt:   nowWall,
		}
		return postCompact
	}

	tail, err := m.readTail(txRaw, 131072)
	if err != nil || len(tail.Steps) == 0 {
		return remember(false)
	}
	info := transcript.InspectLatestTurn(tail.Steps)
	if info.KeepaliveCacheRead != nil {
		m.recordKeepaliveRead(convID, idleAnchorTs, info.KeepalivePlannerAt, *info.KeepaliveCacheRead)
	}
	return remember(info.HasCompactionAfterLastPlanner)
}

// Match explicit cache usage to this conversation's latest successful dispatch.
// An absent counter or an older planner cannot establish a cold miss.
func (m *Monitor) recordKeepaliveRead(cid identity.ConvID, anchor int64, at time.Time, tokens int) {
	m.mu.Lock()
	st := m.getOrCreateMemLocked(cid)
	ka := &st.Keepalive
	if !ka.PendingAck || ka.InFlight || ka.LastSentTs <= 0 ||
		at.UnixMilli() < ka.LastSentTs || at.UnixMilli() > anchor+5_000 {
		m.mu.Unlock()
		return
	}
	ka.PendingAck = false
	ka.ColdMissTripped = ka.ColdMissTripped || tokens == 0
	m.mu.Unlock()
	m.saveKeepaliveState()
}

func (m *Monitor) clearCompactedContext(ctx context.Context, convID identity.ConvID, cur lease.Lease) {
	if m.deps.DB == nil || cur.ContextTokens <= 0 {
		return
	}
	_ = m.deps.DB.Update(ctx, func(tx *store.Tx) error {
		return store.UpdateLease(tx, convID, func(old lease.Lease) (lease.Lease, bool) {
			if old.UpdatedTs != cur.UpdatedTs || old.Phase != cur.Phase || old.ContextTokens <= 0 {
				return old, false
			}
			old.ContextTokens = 0
			return old, true
		})
	})
}

func (m *Monitor) skipCompactedAlert(ctx context.Context, l lease.Lease, idleAnchorTs, nowWall int64) bool {
	if !m.evaluateShortCliffGuard(l.ConversationID, l.TranscriptPath, idleAnchorTs, nowWall) {
		return false
	}
	m.clearCompactedContext(ctx, l.ConversationID, l)
	return true
}

func (m *Monitor) applyKeepaliveExhausted(ctx context.Context, a notifyKeepaliveExhausted, nowWall int64) {
	if m.deps.Notifiers.Remote == nil {
		return
	}
	if m.deps.DB != nil {
		cur, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyWatchdogLease(a.Conv))
		if err != nil || !ok {
			return
		}
		if cur.Phase != lease.Idle || cur.Subphase != "stopped" || cur.IsSubagent ||
			keepalive.ComputeTiming(cur, a.EffectiveTTLSec, nowWall).IdleAnchorTs != a.Anchor {
			return
		}
		if m.skipCompactedAlert(ctx, cur, a.Anchor, nowWall) {
			return
		}
	}
	m.mu.Lock()
	st := m.getOrCreateMemLocked(a.Conv)
	if st.LastKeepaliveExhaustedAnchor == a.Anchor {
		m.mu.Unlock()
		return
	}
	st.LastKeepaliveExhaustedAnchor = a.Anchor
	m.mu.Unlock()

	if err := m.deps.Notifiers.Remote.Send(ctx, a.Msg); err != nil && m.deps.Log != nil {
		m.deps.Log.Err("watchdog.keepaliveExhaustedNotify", err)
	}
}

func (m *Monitor) applyKeepalive(ctx context.Context, a fireKeepalive, nowWall int64) error {
	if m.deps.Host == nil {
		return errors.New("watchdog: hostapi not configured")
	}

	if !a.Manual && m.deps.DB != nil {
		cur, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyWatchdogLease(a.Conv))
		if err != nil || !ok {
			return errors.New("watchdog: keepalive aborted because lease could not be verified")
		}
		if cur.Phase != lease.Idle || cur.Subphase != "stopped" || cur.IsSubagent ||
			keepalive.ComputeTiming(cur, a.EffectiveTTLSec, nowWall).IdleAnchorTs != a.Anchor {
			return errors.New("watchdog: keepalive aborted because lease changed")
		}
		if m.evaluateShortCliffGuard(a.Conv, cur.TranscriptPath, a.Anchor, nowWall) {
			m.clearCompactedContext(ctx, a.Conv, cur)
			return nil
		}
	}

	m.mu.Lock()
	st := m.getOrCreateMemLocked(a.Conv)
	if !a.Manual && st.Keepalive.ColdMissTripped {
		m.mu.Unlock()
		return nil
	}
	if st.Keepalive.InFlight || (!a.Manual && st.Keepalive.LastIdleAnchorTs == a.Anchor) {
		m.mu.Unlock()
		return errors.New("watchdog: keepalive already in flight or claimed for anchor")
	}
	prevAnchor := st.Keepalive.LastIdleAnchorTs
	st.Keepalive.InFlight = true
	st.Keepalive.LastAttemptTs = nowWall
	st.Keepalive.LastIdleAnchorTs = a.Anchor
	m.mu.Unlock()

	m.keepaliveBusy.Add(1)
	defer m.keepaliveBusy.Add(-1)

	rollback := func(suppress bool) {
		m.mu.Lock()
		st := m.getOrCreateMemLocked(a.Conv)
		st.Keepalive.InFlight = false
		if !suppress {
			st.Keepalive.LastIdleAnchorTs = prevAnchor
		}
		m.mu.Unlock()
		if !suppress {
			// A failed send can retry on this same idle anchor after the user compacts.
			m.deleteShortCliffCache(a.Conv, a.Anchor)
		}
		if suppress {
			m.saveKeepaliveState()
		}
	}

	sum, found := m.deps.Host.Summary(a.Conv)
	if sum.IsSubagent || sum.Killed || sum.Archived {
		rollback(true)
		return errors.New("watchdog: keepalive suppressed for subagent/killed/archived conversation")
	}
	meta, err := hostapi.FreshMetadata(ctx, m.deps.Host, a.Conv)
	if errors.Is(err, hostapi.ErrNotFound) || meta.IsSubagent || meta.Killed || meta.Archived || meta.IsRunning || meta.IsCancelling {
		rollback(true)
		return errors.New("watchdog: keepalive suppressed by host metadata")
	}
	// A transient lookup failure may fall back only to a locally verified primary.
	verified := meta.ID == a.Conv
	if err != nil {
		verified = found && sum.Found && sum.IdentityKnown
	}
	if !verified {
		rollback(false)
		return errors.New("watchdog: keepalive deferred because conversation identity is unavailable")
	}

	if m.deps.DB != nil {
		if err := m.deps.DB.Update(ctx, func(tx *store.Tx) error {
			if !a.Manual {
				cur, ok, err := store.GetMeta(tx.Q, store.KeyWatchdogLease(a.Conv))
				if err != nil || !ok || cur.Phase != lease.Idle || cur.Subphase != "stopped" || cur.IsSubagent ||
					keepalive.ComputeTiming(cur, a.EffectiveTTLSec, nowWall).IdleAnchorTs != a.Anchor {
					return errors.New("watchdog: keepalive aborted because lease changed before send")
				}
			}
			return store.SetMeta(tx.Q, store.KeyKeepaliveSentTs(a.Conv), nowWall)
		}); err != nil {
			rollback(false)
			return err
		}
	}

	if err := m.deps.Host.Send(ctx, a.Conv, keepalivePingPrompt, hostapi.SendOptions{ProjectID: meta.ProjectID}); err != nil {
		if m.deps.DB != nil {
			delCtx, cancelDel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = m.deps.DB.Update(delCtx, func(tx *store.Tx) error {
				return store.DelMeta(tx.Q, store.KeyKeepaliveSentTs(a.Conv))
			})
			cancelDel()
		}
		if m.deps.Log != nil {
			m.deps.Log.Err("watchdog.keepaliveSend", err)
		}
		rollback(false)
		return err
	}

	m.mu.Lock()
	st = m.getOrCreateMemLocked(a.Conv)
	st.Keepalive.InFlight = false
	st.Keepalive.UsedCount++
	st.Keepalive.LastSentTs = nowWall
	st.Keepalive.PendingAck = true
	m.mu.Unlock()
	m.saveKeepaliveState()
	return nil
}

func (m *Monitor) applyDistill(ctx context.Context, a distillArchive) {
	if m.deps.Distiller == nil {
		return
	}
	if err := m.deps.Distiller.Distill(ctx, a.Conv, a.Summary); err != nil {
		if m.deps.Log != nil {
			m.deps.Log.Err("watchdog.distill", err)
		}
		return
	}
	m.mu.Lock()
	st := m.getOrCreateMemLocked(a.Conv)
	st.Distilled = true
	m.mu.Unlock()
}

func (m *Monitor) Act(ctx context.Context, a UserAction) (ActionResult, error) {
	now := m.deps.NowWallMs()
	switch a.Kind {
	case ActionSnooze:
		if m.deps.DB == nil || a.ConversationID.IsDefaultOrEmpty() {
			return ActionResult{OK: false, Error: "Valid conversationId is required"}, errors.New("invalid conversationId")
		}
		sec := a.SnoozeSec
		if sec <= 0 {
			sec = 300
		}
		if sec < 30 {
			sec = 30
		} else if sec > 3600 {
			sec = 3600
		}
		until := now + int64(sec)*1000
		var found bool
		err := m.deps.DB.Update(ctx, func(tx *store.Tx) error {
			cur, ok, err := store.GetMeta(tx.Q, store.KeyWatchdogLease(a.ConversationID))
			if err != nil || !ok {
				return err
			}
			found = true
			cur.AckedUntilTs = until
			return store.SetMeta(tx.Q, store.KeyWatchdogLease(a.ConversationID), cur)
		})
		if err != nil {
			return ActionResult{OK: false, Error: err.Error()}, err
		}
		if !found {
			return ActionResult{OK: false, Error: "No watchdog lease found"}, errors.New("lease not found")
		}
		m.Tick(ctx)
		return ActionResult{OK: true, ConversationID: a.ConversationID, SnoozedUntilTs: until}, nil

	case ActionMarkIdle:
		if m.deps.DB == nil || a.ConversationID.IsDefaultOrEmpty() {
			return ActionResult{OK: false, Error: "Valid conversationId is required"}, errors.New("invalid conversationId")
		}
		err := m.deps.DB.Update(ctx, func(tx *store.Tx) error {
			return store.UpdateLease(tx, a.ConversationID, func(old lease.Lease) (lease.Lease, bool) {
				return lease.Transition(old, lease.UserClear{Disabled: false}, now)
			})
		})
		if err != nil {
			return ActionResult{OK: false, Error: err.Error()}, err
		}
		m.mu.Lock()
		if st, ok := m.convMem[a.ConversationID]; ok {
			st.SleepGraceMs = 0
			st.LastTranscriptGrowthTs = 0
			st.LastNotifyKey = ""
		}
		m.mu.Unlock()
		m.Tick(ctx)
		return ActionResult{OK: true, ConversationID: a.ConversationID, Phase: lease.Idle}, nil

	case ActionClearAllActive:
		if m.deps.DB == nil {
			return ActionResult{OK: false, Error: "Store not configured"}, errors.New("store not configured")
		}
		cleared := 0
		err := m.deps.DB.Update(ctx, func(tx *store.Tx) error {
			active, err := store.ActiveLeases(tx.Q)
			if err != nil {
				return err
			}
			for _, row := range active {
				if err := store.UpdateLease(tx, row.ConvID, func(old lease.Lease) (lease.Lease, bool) {
					return lease.Transition(old, lease.UserClear{Disabled: false}, now)
				}); err != nil {
					return err
				}
				cleared++
			}
			return nil
		})
		if err != nil {
			return ActionResult{OK: false, Error: err.Error()}, err
		}
		m.Tick(ctx)
		return ActionResult{OK: true, ClearedCount: cleared}, nil

	case ActionManualKeepalive:
		if a.ConversationID.IsDefaultOrEmpty() {
			return ActionResult{OK: false, Error: "Valid conversationId is required"}, errors.New("invalid conversationId")
		}
		var anchor int64
		if m.deps.DB != nil {
			if cur, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyWatchdogLease(a.ConversationID)); err == nil && ok {
				if cur.IsSubagent {
					err := errors.New("watchdog: subagent keepalive suppressed")
					return ActionResult{OK: false, ConversationID: a.ConversationID, Error: err.Error()}, err
				}
				anchor = cur.IdleAnchorTs
			}
		}
		if anchor <= 0 {
			anchor = now
		}
		if err := m.applyKeepalive(ctx, fireKeepalive{
			Conv:   a.ConversationID,
			Anchor: anchor,
			Manual: true,
		}, now); err != nil {
			return ActionResult{OK: false, ConversationID: a.ConversationID, Error: err.Error()}, err
		}
		return ActionResult{OK: true, ConversationID: a.ConversationID}, nil

	case ActionSetConvKeepalive:
		if m.deps.DB == nil || a.ConversationID.IsDefaultOrEmpty() {
			return ActionResult{OK: false, Error: "Valid conversationId is required"}, errors.New("invalid conversationId")
		}
		m.kaMu.Lock()
		defer m.kaMu.Unlock()
		st := store.KeepaliveConvState{
			Enabled:     a.Enabled,
			MaxCount:    a.MaxCount,
			IntervalSec: a.IntervalSec,
			UpdatedTs:   now,
		}
		if err := store.SetMeta(m.deps.DB.Q, store.KeyKeepaliveConv(a.ConversationID), st); err != nil {
			return ActionResult{OK: false, Error: err.Error()}, err
		}
		m.mu.Lock()
		m.kaOverrides[a.ConversationID] = st
		m.mu.Unlock()
		return ActionResult{OK: true, ConversationID: a.ConversationID}, nil

	case ActionResetTTLKeepaliveOverride:
		return m.deleteTTLKeepaliveOverride(a.ConversationID)

	case ActionResetTTLKeepalive:
		targetConv := a.ConversationID
		if targetConv.IsDefaultOrEmpty() {
			targetConv = identity.ConvID("__unbound__")
		}
		m.mu.Lock()
		if cm, ok := m.convMem[targetConv]; ok {
			cm.Keepalive.UsedCount = 0
			cm.Keepalive.PendingAck = false
			cm.Keepalive.ColdMissTripped = false
			cm.Keepalive.LastIdleAnchorTs = 0
		}
		m.mu.Unlock()
		m.saveKeepaliveState()
		return ActionResult{OK: true, ConversationID: targetConv}, nil

	case ActionSetTTLKeepalive:
		if a.FollowGlobal {
			return m.deleteTTLKeepaliveOverride(a.ConversationID)
		}
		targetConv := a.ConversationID
		if targetConv.IsDefaultOrEmpty() {
			targetConv = identity.ConvID("__unbound__")
		}
		m.kaMu.Lock()
		defer m.kaMu.Unlock()
		if a.MaxCount != nil && (*a.MaxCount < 1 || *a.MaxCount > 20) {
			return ActionResult{OK: false, Error: "Invalid 'maxCount' value: expected integer between 1 and 20"}, errors.New("invalid maxCount")
		}
		if a.IntervalSec != nil && *a.IntervalSec != 0 && (*a.IntervalSec < 60 || *a.IntervalSec > 3600) {
			return ActionResult{OK: false, Error: "Invalid 'intervalSec' value: expected 0 (auto), integer between 60 and 3600, or null"}, errors.New("invalid intervalSec")
		}
		wasEnabled := m.KeepaliveInfo(targetConv).Enabled
		var st store.KeepaliveConvState
		applyFields := func(existing store.KeepaliveConvState, hasExisting bool) store.KeepaliveConvState {
			if hasExisting {
				st = existing
			}
			if a.MaxCount != nil {
				v := *a.MaxCount
				st.MaxCount = &v
				if a.Enabled == nil && !wasEnabled {
					t := true
					st.Enabled = &t
				}
			}
			if a.IntervalSec != nil {
				v := *a.IntervalSec
				st.IntervalSec = &v
				if a.Enabled == nil && !wasEnabled && v >= 60 {
					t := true
					st.Enabled = &t
				}
			}
			if a.Enabled != nil {
				v := *a.Enabled
				st.Enabled = &v
			} else if a.MaxCount == nil && a.IntervalSec == nil {
				next := !wasEnabled
				st.Enabled = &next
			}
			st.UpdatedTs = now
			return st
		}
		if m.deps.DB != nil {
			key := store.KeyKeepaliveConv(targetConv)
			if err := m.deps.DB.Update(ctx, func(tx *store.Tx) error {
				existing, ok, err := store.GetMeta(tx.Q, key)
				if err != nil {
					return err
				}
				next := applyFields(existing, ok)
				return store.SetMeta(tx.Q, key, next)
			}); err != nil {
				return ActionResult{OK: false, Error: err.Error()}, err
			}
		} else {
			m.mu.RLock()
			existing, ok := m.kaOverrides[targetConv]
			m.mu.RUnlock()
			st = applyFields(existing, ok)
		}
		m.mu.Lock()
		m.kaOverrides[targetConv] = st
		if a.ResetCount {
			if cm, ok := m.convMem[targetConv]; ok {
				cm.Keepalive.UsedCount = 0
				cm.Keepalive.PendingAck = false
				cm.Keepalive.ColdMissTripped = false
			}
		}
		m.mu.Unlock()
		if a.ResetCount {
			m.saveKeepaliveState()
		}
		return ActionResult{OK: true, ConversationID: targetConv}, nil

	case ActionSetGlobalKA:
		updateMax := a.MaxCount != nil || a.Enabled != nil
		updateInterval := a.IntervalSec != nil
		nextVal := 0
		if a.MaxCount != nil {
			nextVal = clampGlobalKeepaliveMax(*a.MaxCount)
		} else if a.Enabled != nil && *a.Enabled {
			nextVal = 1
		}
		nextInterval := 0
		if updateInterval {
			if *a.IntervalSec != 0 && (*a.IntervalSec < 60 || *a.IntervalSec > 3600) {
				return ActionResult{OK: false, Error: "Invalid 'intervalSec' value: expected 0 (auto), integer between 60 and 3600, or null"}, errors.New("invalid intervalSec")
			}
			nextInterval = *a.IntervalSec
		}
		if m.deps.DB != nil && (updateMax || updateInterval) {
			if err := m.deps.DB.Update(ctx, func(tx *store.Tx) error {
				if updateMax {
					if err := store.SetMeta(tx.Q, store.KeyKeepaliveGlobalMax(), int64(nextVal)); err != nil {
						return err
					}
					if nextVal >= 1 {
						if err := store.SetMeta(tx.Q, store.KeyKeepaliveLastNonZeroMax(), int64(nextVal)); err != nil {
							return err
						}
					}
				}
				if updateInterval {
					if err := store.SetMeta(tx.Q, store.KeyKeepaliveGlobalIntervalSec(), int64(nextInterval)); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				return ActionResult{OK: false, Error: err.Error()}, err
			}
		}
		m.mu.Lock()
		if updateMax {
			v := nextVal
			m.globalKAMax = &v
			m.globalKASet = true
		}
		if updateInterval {
			iv := nextInterval
			m.globalKAIntervalSec = &iv
			m.globalKAIntervalSet = true
		}
		m.mu.Unlock()
		return ActionResult{OK: true}, nil

	case ActionSetDesktopNotify:
		return m.setDesktopNotifyPref(a.Enabled, store.KeyWatchdogDesktopNotify(), "true", "false", &m.desktopOver)

	case ActionSetTTLDesktopNotify:
		return m.setDesktopNotifyPref(a.Enabled, store.KeyTTLDesktopNotify(), "true", "false", &m.ttlDesktopOver)

	case ActionSetSafetyDesktopNotify:
		return m.setDesktopNotifyPref(a.Enabled, store.KeySafetyDesktopNotify(), "1", "0", nil)

	case ActionSetUIAppearance:
		if m.deps.DB == nil || a.UIAppearancePatch == nil {
			return ActionResult{OK: false, Error: "Store and UIAppearancePatch required"}, errors.New("invalid uiAppearance action")
		}
		if _, err := store.UpdateUIAppearance(ctx, m.deps.DB, *a.UIAppearancePatch); err != nil {
			return ActionResult{OK: false, Error: err.Error()}, err
		}
		return ActionResult{OK: true}, nil

	case ActionSetUILang:
		var lang string
		if a.UIAppearancePatch != nil && a.UIAppearancePatch.Lang != nil {
			lang = *a.UIAppearancePatch.Lang
		}
		if m.deps.DB == nil || lang == "" {
			return ActionResult{OK: false, Error: "Store and UIAppearance.Lang required"}, errors.New("invalid uiLang action")
		}
		if _, err := store.UpdateUIAppearance(ctx, m.deps.DB, store.UIAppearancePatch{Lang: &lang}); err != nil {
			return ActionResult{OK: false, Error: err.Error()}, err
		}
		return ActionResult{OK: true}, nil

	case ActionFocus:
		if a.ConversationID.IsDefaultOrEmpty() {
			return ActionResult{OK: false, Error: "Valid conversationId is required"}, errors.New("invalid conversationId")
		}
		var cwd, wsLabel, convTitle string
		if m.deps.DB != nil {
			if cur, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyWatchdogLease(a.ConversationID)); err == nil && ok {
				cwd = cur.Cwd
				wsLabel = cur.WorkspaceLabel
				convTitle = cur.ConvTitle
			}
			src := a.Source
			if src == "" {
				src = "sidecar_ui"
			}
			if err := store.SetMeta(m.deps.DB.Q, store.KeyPendingJump(), store.PendingJump{
				ConversationID: string(a.ConversationID),
				RequestedTs:    now,
				Source:         src,
			}); err != nil {
				return ActionResult{OK: false, ConversationID: a.ConversationID, Error: err.Error()}, err
			}
		}
		focused := false
		if !a.SkipOSFocus && m.deps.FocusFn != nil {
			if err := m.deps.FocusFn(ctx, FocusRequest{
				ConversationID: a.ConversationID,
				Cwd:            cwd,
				WorkspaceLabel: wsLabel,
				ConvTitle:      convTitle,
				Source:         a.Source,
			}); err != nil {
				return ActionResult{OK: false, ConversationID: a.ConversationID, Focused: false, Error: err.Error()}, err
			}
			focused = true
		}
		return ActionResult{OK: true, ConversationID: a.ConversationID, Focused: focused}, nil

	default:
		return ActionResult{OK: false, Error: fmt.Sprintf("unknown action %q", a.Kind)}, fmt.Errorf("unknown action %q", a.Kind)
	}
}

func (m *Monitor) setDesktopNotifyPref(enabled *bool, key store.MetaKey[string], trueVal, falseVal string, slot **bool) (ActionResult, error) {
	var nextPtr *bool
	if enabled != nil {
		v := *enabled
		nextPtr = &v
		if m.deps.DB != nil {
			val := falseVal
			if v {
				val = trueVal
			}
			if err := store.SetMeta(m.deps.DB.Q, key, val); err != nil {
				return ActionResult{OK: false, Error: err.Error()}, err
			}
		}
	}
	if slot != nil {
		m.mu.Lock()
		*slot = nextPtr
		m.mu.Unlock()
	}
	return ActionResult{OK: true}, nil
}

func (m *Monitor) deleteTTLKeepaliveOverride(convID identity.ConvID) (ActionResult, error) {
	if convID.IsDefaultOrEmpty() {
		convID = identity.ConvID("__unbound__")
	}
	m.kaMu.Lock()
	defer m.kaMu.Unlock()
	if m.deps.DB != nil {
		if err := store.DelMeta(m.deps.DB.Q, store.KeyKeepaliveConv(convID)); err != nil {
			return ActionResult{OK: false, Error: err.Error()}, err
		}
	}
	m.mu.Lock()
	delete(m.kaOverrides, convID)
	m.mu.Unlock()
	return ActionResult{OK: true, ConversationID: convID}, nil
}

func shouldResetKeepaliveForUserTurn(ka keepalive.State, l lease.Lease) bool {
	if ka.InFlight || l.IsSubagent || l.LastUserTurnTs <= 0 {
		return false
	}
	refTs := max(ka.LastSentTs, ka.LastAttemptTs, ka.LastIdleAnchorTs)
	return refTs > 0 && l.LastUserTurnTs > refTs
}

func (m *Monitor) getOrCreateMemLocked(cid identity.ConvID) *convMemState {
	st, ok := m.convMem[cid]
	if !ok {
		st = &convMemState{
			LastStatSize:      -1,
			LastInspectedSize: -1,
		}
		m.convMem[cid] = st
	}
	return st
}

type persistedKeepaliveState struct {
	UsedCount        int   `json:"usedCount"`
	LastIdleAnchorTs int64 `json:"lastIdleAnchorTs"`
	LastSentTs       int64 `json:"lastSentTs"`
	PendingAck       bool  `json:"pendingAck"`
	ColdMissTripped  bool  `json:"coldMissTripped,omitempty"`
}

func (m *Monitor) keepaliveStatePath() string {
	if m.deps.DB == nil {
		return ""
	}
	dbPath := m.deps.DB.DBPath()
	if dbPath == "" || dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:") {
		return ""
	}
	return dbPath + ".keepalive.json"
}

func (m *Monitor) loadKeepaliveState() {
	path := m.keepaliveStatePath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && m.deps.Log != nil {
			m.deps.Log.Err("watchdog.loadKeepaliveState", err)
		}
		return
	}
	var loaded map[identity.ConvID]persistedKeepaliveState
	if err := json.Unmarshal(raw, &loaded); err != nil {
		if m.deps.Log != nil {
			m.deps.Log.Err("watchdog.loadKeepaliveState", err)
		}
		return
	}
	m.mu.Lock()
	for cid, ks := range loaded {
		if cid == "" || ks == (persistedKeepaliveState{}) {
			continue
		}
		st := m.getOrCreateMemLocked(cid)
		st.Keepalive.UsedCount = ks.UsedCount
		st.Keepalive.LastIdleAnchorTs = ks.LastIdleAnchorTs
		st.Keepalive.LastSentTs = ks.LastSentTs
		st.Keepalive.PendingAck = ks.PendingAck
		st.Keepalive.ColdMissTripped = ks.ColdMissTripped
	}
	m.mu.Unlock()
}

func (m *Monitor) saveKeepaliveState() {
	path := m.keepaliveStatePath()
	if path == "" {
		return
	}
	m.kaPersistMu.Lock()
	defer m.kaPersistMu.Unlock()

	m.mu.RLock()
	snap := make(map[identity.ConvID]persistedKeepaliveState)
	for cid, st := range m.convMem {
		ka := st.Keepalive
		ks := persistedKeepaliveState{
			UsedCount:        ka.UsedCount,
			LastIdleAnchorTs: ka.LastIdleAnchorTs,
			LastSentTs:       ka.LastSentTs,
			PendingAck:       ka.PendingAck,
			ColdMissTripped:  ka.ColdMissTripped,
		}
		if ks != (persistedKeepaliveState{}) {
			snap[cid] = ks
		}
	}
	m.mu.RUnlock()

	raw, err := json.Marshal(snap)
	if err != nil {
		if m.deps.Log != nil {
			m.deps.Log.Err("watchdog.saveKeepaliveState", err)
		}
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".keepalive-*.tmp")
	if err != nil {
		if m.deps.Log != nil {
			m.deps.Log.Err("watchdog.saveKeepaliveState", err)
		}
		return
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		cleanup()
		if m.deps.Log != nil {
			m.deps.Log.Err("watchdog.saveKeepaliveState", err)
		}
		return
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		if m.deps.Log != nil {
			m.deps.Log.Err("watchdog.saveKeepaliveState", err)
		}
		return
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		if m.deps.Log != nil {
			m.deps.Log.Err("watchdog.saveKeepaliveState", err)
		}
	}
}
