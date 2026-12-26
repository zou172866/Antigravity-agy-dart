package watchdog

import (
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
	WatchdogEnabled    bool
	LastTickTs         int64
	SleepGuardCount    int
	LastSleepJumpMs    int64
	StatCalls          int64
	KeepaliveBusy      bool
	GlobalKeepaliveMax int
	Sessions           map[identity.ConvID]SessionStatus
}

type KeepaliveSnapshot struct {
	ConversationID   identity.ConvID `json:"conversationId"`
	Enabled          bool            `json:"enabled"`
	UsedCount        int             `json:"usedCount"`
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
	ActionSetUIAppearance           UserActionKind = "setUiAppearance"
	ActionSetUILang                 UserActionKind = "setUiLang"
	ActionFocus                     UserActionKind = "focus"
)

type UserAction struct {
	Kind           UserActionKind
	ConversationID identity.ConvID
	SnoozeSec      int
	Reason         string
	Source         string
	SkipOSFocus    bool
	Enabled        *bool
	MaxCount       *int
	IntervalSec    *int
	FollowGlobal   bool
	ResetCount     bool
	UIAppearance   *store.UIAppearance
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

type shortCliffResult struct {
	blocked     bool
	postCompact bool
}

type shortCliffEntry struct {
	blocked        bool
	postCompact    bool
	checkedAt      int64
	alertCheckedAt int64
	alertOnly      bool
}

const maxShortCliffCacheEntries = 256

const (
	maxIdleLeaseRetentionMs    int64 = 24 * 60 * 60 * 1000
	maxIdleLeaseRetentionCount       = 256
	idleLeaseOverflowMinAgeMs  int64 = 30 * 60 * 1000
	idleLeasePruneIntervalMs   int64 = 5 * 60 * 1000
)

type Monitor struct {
	deps          Deps
	statFn        func(path string) (os.FileInfo, error)
	readTailFn    func(path pathutil.Abs, maxBytes int64) (transcript.Tail, error)
	nowWallMs     func() int64
	nowMono       func() time.Duration
	monoOrigin    time.Time
	staleLeaseMs  int64
	orphanTurn0Ms int64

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
	globalKAMax          *int
	globalKASet          bool
	coldTripGlobal       bool
}

func New(deps Deps) *Monitor {
	statFn := deps.StatFn
	if statFn == nil {
		statFn = os.Stat
	}
	readTailFn := deps.ReadTailFn
	if readTailFn == nil {
		readTailFn = transcript.ReadTail
	}
	nowWall := deps.NowWallMs
	if nowWall == nil {
		nowWall = func() int64 { return time.Now().UnixMilli() }
	}
	origin := time.Now()
	nowMono := deps.NowMono
	if nowMono == nil {
		nowMono = func() time.Duration { return time.Since(origin) }
	}
	staleMs := deps.StaleLeaseMs
	if staleMs <= 0 {
		staleMs = defaultStaleLeaseMs
	}
	orphanMs := deps.OrphanTurn0Ms
	if orphanMs <= 0 {
		orphanMs = defaultOrphanTurn0Ms
	}
	m := &Monitor{
		deps:            deps,
		statFn:          statFn,
		readTailFn:      readTailFn,
		nowWallMs:       nowWall,
		nowMono:         nowMono,
		monoOrigin:      origin,
		staleLeaseMs:    staleMs,
		orphanTurn0Ms:   orphanMs,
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
		pollMs := m.pollIntervalMs()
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

func (m *Monitor) pollIntervalMs() int64 {
	var cfg config.Snapshot
	if m.deps.Config != nil {
		cfg = m.deps.Config.Current()
	}
	ms := int64(cfg.WatchdogPollMs)
	if ms < 1_000 {
		ms = 5_000
	}
	return ms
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

func (m *Monitor) Snapshot() Status {
	var cfg config.Snapshot
	if m.deps.Config != nil {
		cfg = m.deps.Config.Current()
	}
	globalMax, _ := m.resolveGlobalKeepaliveMax(cfg)

	m.mu.RLock()
	defer m.mu.RUnlock()

	cp := m.lastStatus
	cp.StatCalls = m.statCalls.Load()
	cp.KeepaliveBusy = m.KeepaliveBusy()
	cp.GlobalKeepaliveMax = globalMax
	cp.Sessions = make(map[identity.ConvID]SessionStatus, len(m.lastStatus.Sessions))
	for k, v := range m.lastStatus.Sessions {
		cp.Sessions[k] = v
	}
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
	var cfg config.Snapshot
	if m.deps.Config != nil {
		cfg = m.deps.Config.Current()
	}

	var convEnabled *bool
	var convMax *int
	var convInterval *int
	var isSubagent bool
	var hasOverride bool

	if m.deps.DB != nil {
		if ks, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyKeepaliveConv(targetConv)); err == nil && ok {
			convEnabled = ks.Enabled
			convMax = ks.MaxCount
			convInterval = ks.IntervalSec
			hasOverride = ks.Enabled != nil || ks.MaxCount != nil || ks.IntervalSec != nil
		}
		if targetConv != "__unbound__" {
			if l, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyWatchdogLease(targetConv)); err == nil && ok {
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
	usedCount := 0
	if cm, ok := m.convMem[targetConv]; ok {
		usedCount = cm.Keepalive.UsedCount
	}
	if st, ok := m.lastStatus.Sessions[targetConv]; ok && st.IsSubagent {
		isSubagent = true
	}
	m.mu.RUnlock()

	globalMax, globalExplicit := m.resolveGlobalKeepaliveMax(cfg)

	cfgExplicit := false
	if m.deps.Config != nil {
		cfgExplicit = cfg.SourceOf("ttlKeepalive") != config.SourceDefault ||
			cfg.SourceOf("ttlKeepaliveMaxCount") != config.SourceDefault
	}

	policy := keepalive.Resolve(keepalive.Sources{
		IsSubagent:        isSubagent,
		ConvEnabled:       convEnabled,
		ConvMax:           convMax,
		GlobalMax:         globalMax,
		GlobalMaxExplicit: globalExplicit,
		ConfigEnabled:     cfg.TTLKeepalive,
		ConfigMaxCount:    cfg.TTLKeepaliveMaxCount,
		ConfigExplicit:    cfgExplicit,
	})

	intervalSec := cfg.TTLKeepaliveIntervalSec
	if convInterval != nil {
		intervalSec = *convInterval
	}

	return KeepaliveSnapshot{
		ConversationID:   targetConv,
		Enabled:          policy.Enabled,
		UsedCount:        usedCount,
		MaxCount:         policy.MaxCount,
		IntervalSec:      intervalSec,
		IsCustomOverride: !isSubagent && hasOverride,
	}
}

func (m *Monitor) Tick(ctx context.Context) Status {
	m.tickMu.Lock()
	defer m.tickMu.Unlock()

	var cfg config.Snapshot
	if m.deps.Config != nil {
		cfg = m.deps.Config.Current()
	}
	nowWall := m.nowWallMs()
	nowMono := m.nowMono()
	pollMs := int64(cfg.WatchdogPollMs)
	if pollMs < 1_000 {
		pollMs = 5_000
	}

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

	resolvedGlobalMax, globalKASet := m.resolveGlobalKeepaliveMax(cfg)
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
	desktopEnabled := cfg.WatchdogDesktopNotify
	if m.desktopOver != nil {
		desktopEnabled = *m.desktopOver
	}
	sleepGuardCount := m.clock.sleepGuardCount
	lastSleepJumpMs := m.clock.lastSleepJumpMs
	m.mu.Unlock()

	var globalKAMax *int
	if globalKASet {
		v := resolvedGlobalMax
		globalKAMax = &v
	}

	planRes := plan(planInput{
		WatchdogEnabled:      cfg.StallWatchdog,
		Leases:               leases,
		Obs:                  obs,
		Mem:                  memSnap,
		Config:               cfg,
		DesktopNotifyEnabled: desktopEnabled,
		RemoteNotifyEnabled:  cfg.RemoteNotifyEnabled,
		GlobalKeepaliveMax:   globalKAMax,
		GlobalKeepaliveSet:   globalKASet,
		SleepJumpMs:          driftMs,
		NowMs:                nowWall,
		StaleLeaseMs:         m.staleLeaseMs,
		OrphanTurn0Ms:        m.orphanTurn0Ms,
		DistillerEnabled:     m.deps.Distiller != nil,
	})

	m.apply(ctx, planRes.Actions, nowWall)

	status := Status{
		WatchdogEnabled:    cfg.StallWatchdog,
		LastTickTs:         nowWall,
		SleepGuardCount:    sleepGuardCount,
		LastSleepJumpMs:    lastSleepJumpMs,
		StatCalls:          m.statCalls.Load(),
		KeepaliveBusy:      m.KeepaliveBusy(),
		GlobalKeepaliveMax: resolvedGlobalMax,
		Sessions:           planRes.Evaluations,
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
		cid := row.ConvID
		if cid == "" {
			cid = l.ConversationID
		}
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
		cid := row.ConvID
		if cid == "" {
			cid = row.Lease.ConversationID
		}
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
	cfgExplicit := cfg.SourceOf("ttlKeepalive") != config.SourceDefault ||
		cfg.SourceOf("ttlKeepaliveMaxCount") != config.SourceDefault

	out := make(map[identity.ConvID]convObservation, len(leases))
	for _, row := range leases {
		l := row.Lease
		cid := row.ConvID
		if cid == "" {
			cid = l.ConversationID
		}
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
			o.ColdMissTripped = m.coldTripGlobal
			distilled := false
			if cm, ok := m.convMem[cid]; ok {
				distilled = cm.Distilled
			}
			m.mu.RUnlock()

			needDistill := m.deps.Distiller != nil && !distilled
			needKeepaliveSummary := false
			if !l.IsSubagent && l.Subphase == "stopped" {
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
			if st, err := m.statFn(txPath); err == nil && st != nil {
				mtimeMs := st.ModTime().UnixMilli()
				size := st.Size()
				o.TranscriptMtimeMs = mtimeMs
				o.TranscriptSize = size

				m.mu.Lock()
				mem := m.getOrCreateMemLocked(cid)
				if size > mem.LastStatSize || mtimeMs > mem.LastStatMtimeMs {
					if mem.LastStatSize >= 0 || mem.LastStatMtimeMs > 0 {
						o.TranscriptGrowing = true
						mem.LastTranscriptGrowthTs = nowWall
					} else if mtimeMs > 0 {
						mem.LastTranscriptGrowthTs = mtimeMs
					}
					mem.LastStatSize = size
					mem.LastStatMtimeMs = mtimeMs
				}
				needTail := size > 0 && (size != mem.LastInspectedSize || mtimeMs != mem.LastInspectedMtimeMs)
				if !needTail {
					o.Terminal = mem.LastTerminal
					o.HasAssistantSteps = mem.LastHasAssistantSteps
				}
				sleepGrace := mem.SleepGraceMs
				growthTs := mem.LastTranscriptGrowthTs
				m.mu.Unlock()

				o.LeaseObs.SleepGraceMs = sleepGrace
				o.LeaseObs.TranscriptGrowthTs = growthTs

				if needTail {
					if absPath, absErr := pathutil.Resolve("", txPath); absErr == nil {
						if tail, tailErr := transcript.ReadTail(absPath, 0); tailErr == nil {
							o.Terminal = tail.Terminal
							o.HasAssistantSteps = len(tail.Steps) > 0
							if !tail.LastGrowth.IsZero() && tail.LastGrowth.UnixMilli() > o.LeaseObs.TranscriptGrowthTs {
								o.LeaseObs.TranscriptGrowthTs = tail.LastGrowth.UnixMilli()
							}
							m.mu.Lock()
							mem := m.getOrCreateMemLocked(cid)
							mem.LastInspectedSize = size
							mem.LastInspectedMtimeMs = mtimeMs
							mem.LastTerminal = tail.Terminal
							mem.LastHasAssistantSteps = len(tail.Steps) > 0
							m.mu.Unlock()
						}
					}
				}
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

func (m *Monitor) apply(ctx context.Context, acts []action, nowWall int64) {
	for _, act := range acts {
		switch a := act.(type) {
		case casLease:
			m.applyCASLease(ctx, a, nowWall, 0)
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

func (m *Monitor) applyCASLease(ctx context.Context, a casLease, nowWall int64, retryDepth int) {
	if m.deps.DB == nil {
		return
	}
	var updated bool
	var current lease.Lease
	err := m.deps.DB.Update(ctx, func(tx *store.Tx) error {
		return store.UpdateLease(tx, a.Conv, func(old lease.Lease) (lease.Lease, bool) {
			current = old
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
		return
	}

	if sr, ok := shouldRetryActiveCASConflict(current, a.Event, retryDepth, nowWall, m.staleLeaseMs); ok {
		a.Event = sr
		m.applyCASLease(ctx, a, nowWall, retryDepth+1)
	}
}

func shouldRetryActiveCASConflict(current lease.Lease, event lease.Event, retryDepth int, nowWall, staleLeaseMs int64) (lease.StaleRetire, bool) {
	if current.Phase == lease.Idle || retryDepth >= 1 {
		return lease.StaleRetire{}, false
	}
	sr, ok := event.(lease.StaleRetire)
	if !ok || nowWall-current.UpdatedTs < staleLeaseMs {
		return lease.StaleRetire{}, false
	}
	sr.ExpectUpdatedTs = current.UpdatedTs
	sr.ExpectPhase = current.Phase
	return sr, true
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

// /compact does not advance the idle anchor. Persist postCompact and full blocked verdicts
// across ticks; negative results stay scoped to the current tick only, and an alertOnly
// probe never overwrites a cached full analysis.
func (m *Monitor) evaluateShortCliffGuard(convID identity.ConvID, transcriptPath string, idleAnchorTs, nowWall int64, alertOnly bool) shortCliffResult {
	txRaw := strings.TrimSpace(transcriptPath)
	if convID == "" || txRaw == "" {
		return shortCliffResult{}
	}
	key := shortCliffCacheKey(convID, idleAnchorTs)

	m.mu.RLock()
	cached, hasCached := m.shortCliffCache[key]
	m.mu.RUnlock()
	if hasCached {
		hit := cached.postCompact
		if !hit {
			if alertOnly {
				hit = cached.alertCheckedAt == nowWall || cached.checkedAt == nowWall
			} else {
				hit = !cached.alertOnly && (cached.blocked || cached.checkedAt == nowWall)
			}
		}
		if hit {
			if alertOnly && !cached.postCompact {
				return shortCliffResult{}
			}
			return shortCliffResult{blocked: cached.blocked, postCompact: cached.postCompact}
		}
	}

	remember := func(res shortCliffResult) shortCliffResult {
		m.mu.Lock()
		defer m.mu.Unlock()
		if alertOnly && !res.postCompact {
			if existing, ok := m.shortCliffCache[key]; ok && !existing.alertOnly {
				existing.alertCheckedAt = nowWall
				m.shortCliffCache[key] = existing
				return res
			}
		}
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
			blocked:        res.blocked,
			postCompact:    res.postCompact,
			checkedAt:      nowWall,
			alertCheckedAt: nowWall,
			alertOnly:      alertOnly,
		}
		return res
	}

	absPath, err := pathutil.Resolve("", txRaw)
	if err != nil {
		return shortCliffResult{}
	}
	m.tailReadCount.Add(1)
	tail, err := m.readTailFn(absPath, 131072)
	if err != nil || len(tail.Steps) == 0 {
		return remember(shortCliffResult{})
	}
	postCompact := transcript.InspectLatestTurn(tail.Steps).HasCompactionAfterLastPlanner
	return remember(shortCliffResult{postCompact: postCompact})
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
	guard := m.evaluateShortCliffGuard(l.ConversationID, l.TranscriptPath, idleAnchorTs, nowWall, true)
	if !guard.postCompact {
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
		guard := m.evaluateShortCliffGuard(a.Conv, cur.TranscriptPath, a.Anchor, nowWall, false)
		if guard.postCompact {
			m.clearCompactedContext(ctx, a.Conv, cur)
			return nil
		}
		if guard.blocked {
			return nil
		}
	}

	m.mu.Lock()
	st := m.getOrCreateMemLocked(a.Conv)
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

	if sum, ok := m.deps.Host.Summary(a.Conv); ok && sum.Found {
		if sum.IsSubagent || sum.Killed || sum.Archived {
			rollback(true)
			return errors.New("watchdog: keepalive suppressed for subagent/killed/archived conversation")
		}
	}
	if meta, err := m.deps.Host.Metadata(ctx, a.Conv); err == nil {
		if meta.IsSubagent || meta.Archived || meta.IsCancelling {
			rollback(true)
			return errors.New("watchdog: keepalive suppressed by host metadata")
		}
	}

	if !a.Manual && m.deps.DB != nil {
		cur, ok, err := store.GetMeta(m.deps.DB.Q, store.KeyWatchdogLease(a.Conv))
		if err != nil || !ok || cur.Phase != lease.Idle || cur.Subphase != "stopped" || cur.IsSubagent ||
			keepalive.ComputeTiming(cur, a.EffectiveTTLSec, nowWall).IdleAnchorTs != a.Anchor {
			rollback(false)
			return errors.New("watchdog: keepalive aborted because lease changed before send")
		}
	}

	if err := m.deps.Host.Send(ctx, a.Conv, keepalivePingPrompt, hostapi.SendOptions{}); err != nil {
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
	now := m.nowWallMs()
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
		targetConv := a.ConversationID
		if targetConv.IsDefaultOrEmpty() {
			targetConv = identity.ConvID("__unbound__")
		}
		m.kaMu.Lock()
		defer m.kaMu.Unlock()
		if m.deps.DB != nil {
			if err := store.DelMeta(m.deps.DB.Q, store.KeyKeepaliveConv(targetConv)); err != nil {
				return ActionResult{OK: false, Error: err.Error()}, err
			}
		}
		m.mu.Lock()
		delete(m.kaOverrides, targetConv)
		m.mu.Unlock()
		return ActionResult{OK: true, ConversationID: targetConv}, nil

	case ActionResetTTLKeepalive:
		targetConv := a.ConversationID
		if targetConv.IsDefaultOrEmpty() {
			targetConv = identity.ConvID("__unbound__")
		}
		m.mu.Lock()
		if cm, ok := m.convMem[targetConv]; ok {
			cm.Keepalive.UsedCount = 0
			cm.Keepalive.PendingAck = false
			cm.Keepalive.LastIdleAnchorTs = 0
		}
		m.mu.Unlock()
		m.saveKeepaliveState()
		return ActionResult{OK: true, ConversationID: targetConv}, nil

	case ActionSetTTLKeepalive:
		targetConv := a.ConversationID
		if targetConv.IsDefaultOrEmpty() {
			targetConv = identity.ConvID("__unbound__")
		}
		m.kaMu.Lock()
		defer m.kaMu.Unlock()
		if a.FollowGlobal {
			if m.deps.DB != nil {
				if err := store.DelMeta(m.deps.DB.Q, store.KeyKeepaliveConv(targetConv)); err != nil {
					return ActionResult{OK: false, Error: err.Error()}, err
				}
			}
			m.mu.Lock()
			delete(m.kaOverrides, targetConv)
			m.mu.Unlock()
			return ActionResult{OK: true, ConversationID: targetConv}, nil
		}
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
			}
		}
		m.mu.Unlock()
		if a.ResetCount {
			m.saveKeepaliveState()
		}
		return ActionResult{OK: true, ConversationID: targetConv}, nil

	case ActionSetGlobalKA:
		nextVal := 0
		if a.MaxCount != nil {
			nextVal = clampGlobalKeepaliveMax(*a.MaxCount)
		} else if a.Enabled != nil && *a.Enabled {
			nextVal = 1
		}
		if m.deps.DB != nil {
			if err := m.deps.DB.Update(ctx, func(tx *store.Tx) error {
				if err := store.SetMeta(tx.Q, store.KeyKeepaliveGlobalMax(), int64(nextVal)); err != nil {
					return err
				}
				if nextVal >= 1 {
					return store.SetMeta(tx.Q, store.KeyKeepaliveLastNonZeroMax(), int64(nextVal))
				}
				return nil
			}); err != nil {
				return ActionResult{OK: false, Error: err.Error()}, err
			}
		}
		m.mu.Lock()
		v := nextVal
		m.globalKAMax = &v
		m.globalKASet = true
		m.mu.Unlock()
		return ActionResult{OK: true}, nil

	case ActionSetDesktopNotify:
		m.mu.Lock()
		m.desktopOver = a.Enabled
		m.mu.Unlock()
		return ActionResult{OK: true}, nil

	case ActionSetUIAppearance:
		if m.deps.DB == nil || a.UIAppearance == nil {
			return ActionResult{OK: false, Error: "Store and UIAppearance required"}, errors.New("invalid uiAppearance action")
		}
		if err := store.SetMeta(m.deps.DB.Q, store.KeyUIAppearance(), *a.UIAppearance); err != nil {
			return ActionResult{OK: false, Error: err.Error()}, err
		}
		return ActionResult{OK: true}, nil

	case ActionSetUILang:
		if m.deps.DB == nil || a.UIAppearance == nil || a.UIAppearance.Lang == "" {
			return ActionResult{OK: false, Error: "Store and UIAppearance.Lang required"}, errors.New("invalid uiLang action")
		}
		if err := store.SetMeta(m.deps.DB.Q, store.KeyUIAppearance(), *a.UIAppearance); err != nil {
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
		if cid == "" || (ks.UsedCount == 0 && ks.LastIdleAnchorTs == 0 && ks.LastSentTs == 0 && !ks.PendingAck) {
			continue
		}
		st := m.getOrCreateMemLocked(cid)
		st.Keepalive.UsedCount = ks.UsedCount
		st.Keepalive.LastIdleAnchorTs = ks.LastIdleAnchorTs
		st.Keepalive.LastSentTs = ks.LastSentTs
		st.Keepalive.PendingAck = ks.PendingAck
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
		if ka.UsedCount == 0 && ka.LastIdleAnchorTs == 0 && ka.LastSentTs == 0 && !ka.PendingAck {
			continue
		}
		snap[cid] = persistedKeepaliveState{
			UsedCount:        ka.UsedCount,
			LastIdleAnchorTs: ka.LastIdleAnchorTs,
			LastSentTs:       ka.LastSentTs,
			PendingAck:       ka.PendingAck,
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
