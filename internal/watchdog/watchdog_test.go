package watchdog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/notify"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

type fakeHost struct {
	mu       sync.Mutex
	sends    []identity.ConvID
	sendErr  error
	sendHook func()
	summary  map[identity.ConvID]hostapi.Summary
	meta     map[identity.ConvID]hostapi.ConversationMeta
}

func (f *fakeHost) Metadata(_ context.Context, c identity.ConvID) (hostapi.ConversationMeta, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.meta != nil {
		if m, ok := f.meta[c]; ok {
			return m, nil
		}
	}
	return hostapi.ConversationMeta{ID: c}, nil
}

func (f *fakeHost) Summary(c identity.ConvID) (hostapi.Summary, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.summary != nil {
		s, ok := f.summary[c]
		return s, ok
	}
	return hostapi.Summary{}, false
}

func (f *fakeHost) Send(_ context.Context, c identity.ConvID, _ string, _ hostapi.SendOptions) error {
	if f.sendHook != nil {
		f.sendHook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sends = append(f.sends, c)
	return f.sendErr
}

func (f *fakeHost) Start(_ context.Context, _ string, _ hostapi.StartOptions) (identity.ConvID, error) {
	return "", nil
}

type fakeDesktop struct {
	mu   sync.Mutex
	msgs []notify.Message
}

func (d *fakeDesktop) Show(_ context.Context, m notify.Message) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.msgs = append(d.msgs, m)
	return false, nil
}

type fakeRemote struct {
	mu   sync.Mutex
	msgs []notify.Message
}

func (r *fakeRemote) Send(_ context.Context, m notify.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, m)
	return nil
}

func (r *fakeRemote) TestSend(_ context.Context) error { return nil }
func (r *fakeRemote) State() notify.BreakerState {
	var s notify.BreakerState
	return s
}

type fakeDistiller struct {
	mu    sync.Mutex
	calls []identity.ConvID
}

func (d *fakeDistiller) Distill(_ context.Context, convID identity.ConvID, _ string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, convID)
	return nil
}

func openTestDB(t *testing.T) *store.DB {
	t.Helper()
	p := filepath.Join(t.TempDir(), "context.db")
	abs, err := pathutil.Resolve("", p)
	if err != nil {
		t.Fatalf("resolve db path: %v", err)
	}
	db, err := store.Open(abs, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func newTestConfigProvider(t *testing.T, vars map[string]string) *config.Provider {
	t.Helper()
	home := t.TempDir()
	env := config.MapEnv{
		Vars:    vars,
		HomeDir: home,
		CwdDir:  home,
	}
	return config.NewProvider(env)
}

func TestZeroStatIdleFastPath(t *testing.T) {
	db := openTestDB(t)
	now := int64(1_700_000_000_000)
	cid := identity.ConvID("conv-idle-1")
	err := db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
			V:              1,
			ConversationID: cid,
			Phase:          lease.Idle,
			Subphase:       "stopped",
			TranscriptPath: filepath.Join(t.TempDir(), "nonexistent.jsonl"),
			UpdatedTs:      now - 10_000,
			IdleAnchorTs:   now - 10_000,
		})
	})
	if err != nil {
		t.Fatalf("seed idle lease: %v", err)
	}

	var statCalls atomic.Int32
	m := New(Deps{
		DB:        db,
		Config:    newTestConfigProvider(t, nil),
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return 5 * time.Second },
		StatFn: func(p string) (os.FileInfo, error) {
			statCalls.Add(1)
			return os.Stat(p)
		},
	})

	st := m.Tick(context.Background())
	if statCalls.Load() != 0 || st.StatCalls != 0 {
		t.Fatalf("expected 0 stat calls on IDLE fast path, got statCalls=%d status=%d", statCalls.Load(), st.StatCalls)
	}
	if got := st.Sessions[cid].Severity; got != lease.SeverityIdle {
		t.Fatalf("expected SeverityIdle, got %v", got)
	}
}

func TestDriftClockForwardAndBackwardJumps(t *testing.T) {
	var clk driftClock
	if d := clk.Step(1_000_000, 0, 5_000, true); d != 0 {
		t.Fatalf("expected 0 initial drift, got %d", d)
	}
	if d := clk.Step(1_005_000, 5*time.Second, 5_000, true); d != 0 {
		t.Fatalf("expected 0 normal drift, got %d", d)
	}
	fwd := clk.Step(1_125_000, 10*time.Second, 5_000, true)
	if fwd <= 0 || fwd < 100_000 {
		t.Fatalf("expected positive suspend/wake drift >= 100s, got %d", fwd)
	}
	bwd := clk.Step(1_095_000, 15*time.Second, 5_000, true)
	if bwd >= 0 || bwd > -30_000 {
		t.Fatalf("expected negative backward drift <= -30s, got %d", bwd)
	}
	if clk.sleepGuardCount != 2 {
		t.Fatalf("expected sleepGuardCount=2, got %d", clk.sleepGuardCount)
	}
}

func TestCASSidecarHealSuccessAndConflictAbort(t *testing.T) {
	db := openTestDB(t)
	now := int64(1_700_000_000_000)

	txPath := filepath.Join(t.TempDir(), "transcript.jsonl")
	txContent := `{"type":"PLANNER_RESPONSE","plannerResponse":{"response":"done"}}` + "\n"
	if err := os.WriteFile(txPath, []byte(txContent), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}

	cid1 := identity.ConvID("conv-heal-ok")
	err := db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid1), lease.Lease{
			V:               1,
			ConversationID:  cid1,
			Phase:           lease.LLMInflight,
			UpdatedTs:       now - 60_000,
			LastHeartbeatTs: now - 60_000,
			TranscriptPath:  txPath,
		})
	})
	if err != nil {
		t.Fatalf("seed active lease: %v", err)
	}

	m := New(Deps{
		DB:        db,
		Config:    newTestConfigProvider(t, nil),
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return 10 * time.Second },
	})
	m.Tick(context.Background())

	got1, ok, err := store.GetMeta(db.Q, store.KeyWatchdogLease(cid1))
	if err != nil || !ok {
		t.Fatalf("read healed lease: ok=%v err=%v", ok, err)
	}
	if got1.Phase != lease.Idle || got1.HookEvent != "SidecarHeal" {
		t.Fatalf("expected Idle/SidecarHeal, got phase=%s hookEvent=%s", got1.Phase, got1.HookEvent)
	}

	cid2 := identity.ConvID("conv-heal-conflict")
	err = db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid2), lease.Lease{
			V:              1,
			ConversationID: cid2,
			Phase:          lease.LLMInflight,
			UpdatedTs:      now + 5_000,
			HookEvent:      "PreInvocation",
		})
	})
	if err != nil {
		t.Fatalf("seed newer lease: %v", err)
	}
	m.applyCASLease(context.Background(), casLease{
		Conv: cid2,
		Event: lease.SidecarHeal{
			ExpectUpdatedTs: now - 10_000,
			ExpectPhase:     lease.LLMInflight,
			StopReason:      "transcript_terminal_self_heal",
		},
	}, now+10_000, 0)

	got2, ok, err := store.GetMeta(db.Q, store.KeyWatchdogLease(cid2))
	if err != nil || !ok {
		t.Fatalf("read conflict lease: ok=%v err=%v", ok, err)
	}
	if got2.Phase != lease.LLMInflight || got2.UpdatedTs != now+5_000 || got2.HookEvent != "PreInvocation" {
		t.Fatalf("CAS heal overwrote newer hook lease: %+v", got2)
	}
}

func TestStaleAndTurn0OrphanAutoRetire(t *testing.T) {
	db := openTestDB(t)
	now := int64(1_700_000_000_000)
	inv0 := 0

	cidStale := identity.ConvID("conv-stale-2h")
	cidOrphan := identity.ConvID("conv-orphan-15m")

	err := db.Update(context.Background(), func(tx *store.Tx) error {
		if err := store.SetMeta(tx.Q, store.KeyWatchdogLease(cidStale), lease.Lease{
			V:               1,
			ConversationID:  cidStale,
			Phase:           lease.ToolRunning,
			ActiveTool:      "run_command",
			UpdatedTs:       now - (2*60*60*1000 + 10_000),
			LastHeartbeatTs: now - (2*60*60*1000 + 10_000),
		}); err != nil {
			return err
		}
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cidOrphan), lease.Lease{
			V:               1,
			ConversationID:  cidOrphan,
			Phase:           lease.LLMInflight,
			InvocationNum:   &inv0,
			ContextTokens:   0,
			UpdatedTs:       now - (15*60*1000 + 10_000),
			LastHeartbeatTs: now - (15*60*1000 + 10_000),
		})
	})
	if err != nil {
		t.Fatalf("seed stale/orphan leases: %v", err)
	}

	m := New(Deps{
		DB:        db,
		Config:    newTestConfigProvider(t, nil),
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return 10 * time.Second },
	})
	m.Tick(context.Background())

	gotStale, _, _ := store.GetMeta(db.Q, store.KeyWatchdogLease(cidStale))
	if gotStale.Phase != lease.Idle || gotStale.StopReason != "stale_lease_expired" {
		t.Fatalf("expected 2h stale auto-retire, got phase=%s reason=%s", gotStale.Phase, gotStale.StopReason)
	}

	gotOrphan, _, _ := store.GetMeta(db.Q, store.KeyWatchdogLease(cidOrphan))
	if gotOrphan.Phase != lease.Idle || gotOrphan.StopReason != "orphan_turn0_abandoned" {
		t.Fatalf("expected 15m Turn-0 orphan auto-retire, got phase=%s reason=%s", gotOrphan.Phase, gotOrphan.StopReason)
	}
}

func TestKeepaliveSingleFlightSleepJumpColdMissAndRollback(t *testing.T) {
	db := openTestDB(t)
	now := int64(1_700_000_000_000)
	mono := 5 * time.Second
	cid := identity.ConvID("conv-ka-1")
	anchor := now - 260_000

	err := db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
			V:              1,
			ConversationID: cid,
			Phase:          lease.Idle,
			Subphase:       "stopped",
			StopReason:     "end_turn",
			CacheTtlSec:    300,
			ContextTokens:  20_000,
			IdleAnchorTs:   anchor,
			CacheOriginTs:  anchor,
			UpdatedTs:      anchor,
		})
	})
	if err != nil {
		t.Fatalf("seed keepalive lease: %v", err)
	}

	host := &fakeHost{sendErr: errors.New("transient network failure")}
	cfg := newTestConfigProvider(t, map[string]string{
		"AGY_DART_TTL_KEEPALIVE":           "1",
		"AGY_DART_TTL_KEEPALIVE_MAX_COUNT": "3",
		"AGY_DART_TTL_KEEPALIVE_LEAD_SEC":  "60",
	})

	var busyDuringSend bool
	var m *Monitor
	host.sendHook = func() {
		busyDuringSend = m.KeepaliveBusy()
	}

	m = New(Deps{
		DB:        db,
		Config:    cfg,
		Host:      host,
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return mono },
	})

	m.Tick(context.Background())
	if !busyDuringSend {
		t.Fatalf("expected KeepaliveBusy() == true during Host.Send")
	}
	if m.KeepaliveBusy() {
		t.Fatalf("expected KeepaliveBusy() == false after Host.Send returned")
	}
	if len(host.sends) != 1 {
		t.Fatalf("expected 1 send attempt, got %d", len(host.sends))
	}

	host.sendErr = nil
	now += 120_000
	mono += 5 * time.Second
	freshAnchor := now - 260_000
	_ = db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
			V:              1,
			ConversationID: cid,
			Phase:          lease.Idle,
			Subphase:       "stopped",
			StopReason:     "end_turn",
			CacheTtlSec:    300,
			ContextTokens:  20_000,
			IdleAnchorTs:   freshAnchor,
			CacheOriginTs:  freshAnchor,
			UpdatedTs:      freshAnchor,
		})
	})
	m.Tick(context.Background())
	if len(host.sends) != 1 {
		t.Fatalf("expected keepalive suppressed on sleep-jump tick, got %d sends", len(host.sends))
	}

	now += 5_000
	mono += 5 * time.Second
	m.Tick(context.Background())
	if len(host.sends) != 2 {
		t.Fatalf("expected keepalive to fire on normal tick, got %d sends", len(host.sends))
	}
	now += 30_000
	mono += 30 * time.Second
	m.Tick(context.Background())
	if len(host.sends) != 2 {
		t.Fatalf("expected single-flight to block second fire for same anchor, got %d sends", len(host.sends))
	}

	m.mu.Lock()
	m.coldTripGlobal = true
	m.mu.Unlock()
	newAnchor := now - 260_000
	_ = db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
			V:              1,
			ConversationID: cid,
			Phase:          lease.Idle,
			Subphase:       "stopped",
			StopReason:     "end_turn",
			CacheTtlSec:    300,
			ContextTokens:  20_000,
			IdleAnchorTs:   newAnchor,
			CacheOriginTs:  newAnchor,
			UpdatedTs:      newAnchor,
		})
	})
	now += 5_000
	mono += 5 * time.Second
	m.Tick(context.Background())
	if len(host.sends) != 2 {
		t.Fatalf("expected cold-miss breaker to suppress keepalive, got %d sends", len(host.sends))
	}
}

func TestAlertDedupSnoozeAndSubagentSuppression(t *testing.T) {
	db := openTestDB(t)
	now := int64(1_700_000_000_000)
	mono := 5 * time.Second

	cidPrimary := identity.ConvID("conv-stalled-primary")
	cidSub := identity.ConvID("conv-stalled-sub")

	err := db.Update(context.Background(), func(tx *store.Tx) error {
		if err := store.SetMeta(tx.Q, store.KeyWatchdogLease(cidPrimary), lease.Lease{
			V:               1,
			ConversationID:  cidPrimary,
			Phase:           lease.LLMInflight,
			PhaseChangedTs:  now - 200_000,
			UpdatedTs:       now - 200_000,
			LastHeartbeatTs: now - 200_000,
		}); err != nil {
			return err
		}
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cidSub), lease.Lease{
			V:               1,
			ConversationID:  cidSub,
			IsSubagent:      true,
			Phase:           lease.LLMInflight,
			PhaseChangedTs:  now - 1_500_000,
			UpdatedTs:       now - 1_500_000,
			LastHeartbeatTs: now - 1_500_000,
		})
	})
	if err != nil {
		t.Fatalf("seed stalled leases: %v", err)
	}

	desk := &fakeDesktop{}
	rem := &fakeRemote{}
	cfg := newTestConfigProvider(t, map[string]string{
		"AGY_DART_WATCHDOG_DESKTOP_NOTIFY": "1",
		"AGY_DART_REMOTE_NOTIFY":           "1",
	})

	m := New(Deps{
		DB:     db,
		Config: cfg,
		Notifiers: Notifiers{
			Desktop: desk,
			Remote:  rem,
		},
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return mono },
	})

	m.Tick(context.Background())
	if len(desk.msgs) != 1 || len(rem.msgs) != 1 {
		t.Fatalf("expected 1 desktop and 1 remote alert, got desktop=%d remote=%d", len(desk.msgs), len(rem.msgs))
	}
	if desk.msgs[0].Conv != cidPrimary {
		t.Fatalf("expected alert for %s, got %s", cidPrimary, desk.msgs[0].Conv)
	}

	now += 10_000
	mono += 10 * time.Second
	m.Tick(context.Background())
	if len(desk.msgs) != 1 || len(rem.msgs) != 1 {
		t.Fatalf("expected incidentKey dedup to prevent second alert, got desktop=%d remote=%d", len(desk.msgs), len(rem.msgs))
	}

	if res, err := m.Act(context.Background(), UserAction{
		Kind:           ActionSnooze,
		ConversationID: cidPrimary,
		SnoozeSec:      300,
	}); err != nil || !res.OK {
		t.Fatalf("snooze failed: res=%+v err=%v", res, err)
	}
	_ = db.Update(context.Background(), func(tx *store.Tx) error {
		cur, _, _ := store.GetMeta(tx.Q, store.KeyWatchdogLease(cidPrimary))
		cur.PhaseChangedTs = now - 200_000
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cidPrimary), cur)
	})
	now += 150_000
	mono += 150 * time.Second
	st := m.Tick(context.Background())
	if len(desk.msgs) != 1 {
		t.Fatalf("expected snooze to suppress alert, got %d desktop alerts", len(desk.msgs))
	}
	if st.Sessions[cidPrimary].Severity != lease.SeveritySnoozed {
		t.Fatalf("expected SeveritySnoozed, got %v", st.Sessions[cidPrimary].Severity)
	}
}

func TestUserActionsAndArchivedDistill(t *testing.T) {
	db := openTestDB(t)
	now := int64(1_700_000_000_000)
	cid := identity.ConvID("conv-act-1")
	_ = db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
			V:              1,
			ConversationID: cid,
			Phase:          lease.LLMInflight,
			UpdatedTs:      now - 10_000,
			Cwd:            "/repo",
			ConvTitle:      "Test Conv",
		})
	})

	host := &fakeHost{
		summary: map[identity.ConvID]hostapi.Summary{
			cid: {Found: true, Archived: true, Title: "Archived Summary"},
		},
	}
	dist := &fakeDistiller{}
	var focusCalled bool
	m := New(Deps{
		DB:        db,
		Config:    newTestConfigProvider(t, nil),
		Host:      host,
		Distiller: dist,
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return time.Second },
		FocusFn: func(_ context.Context, req FocusRequest) error {
			focusCalled = req.ConversationID == cid
			return nil
		},
	})

	if res, err := m.Act(context.Background(), UserAction{Kind: ActionFocus, ConversationID: cid}); err != nil || !res.Focused || !focusCalled {
		t.Fatalf("focus action failed: res=%+v err=%v", res, err)
	}
	if res, err := m.Act(context.Background(), UserAction{Kind: ActionMarkIdle, ConversationID: cid}); err != nil || res.Phase != lease.Idle {
		t.Fatalf("markIdle failed: res=%+v err=%v", res, err)
	}
	m.Tick(context.Background())
	m.Tick(context.Background())
	if len(dist.calls) != 1 || dist.calls[0] != cid {
		t.Fatalf("expected 1 distill call for archived conv, got %v", dist.calls)
	}
}

func TestResetTTLKeepaliveAndOverride(t *testing.T) {
	db := openTestDB(t)
	host := &fakeHost{
		summary: map[identity.ConvID]hostapi.Summary{
			"conv-ka-1": {Found: true, Title: "KA Conv"},
		},
	}
	m := New(Deps{
		DB:        db,
		Config:    newTestConfigProvider(t, nil),
		Host:      host,
		NowWallMs: func() int64 { return 1_700_000_000_000 },
		NowMono:   func() time.Duration { return time.Second },
	})
	cid := identity.ConvID("conv-ka-1")
	en := true
	maxC := 5
	if _, err := m.Act(context.Background(), UserAction{
		Kind:           ActionSetTTLKeepalive,
		ConversationID: cid,
		Enabled:        &en,
		MaxCount:       &maxC,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Act(context.Background(), UserAction{
		Kind:           ActionManualKeepalive,
		ConversationID: cid,
	}); err != nil {
		t.Fatal(err)
	}
	if info := m.KeepaliveInfo(cid); info.UsedCount != 1 || !info.Enabled || !info.IsCustomOverride {
		t.Fatalf("unexpected pre-reset info: %+v", info)
	}

	if _, err := m.Act(context.Background(), UserAction{
		Kind:           ActionResetTTLKeepalive,
		ConversationID: cid,
	}); err != nil {
		t.Fatal(err)
	}
	if info := m.KeepaliveInfo(cid); info.UsedCount != 0 || !info.Enabled || !info.IsCustomOverride || info.MaxCount != 5 {
		t.Fatalf("resetTtlKeepalive must clear UsedCount without toggling Enabled or override: %+v", info)
	}

	if _, err := m.Act(context.Background(), UserAction{
		Kind:           ActionResetTTLKeepaliveOverride,
		ConversationID: cid,
	}); err != nil {
		t.Fatal(err)
	}
	if info := m.KeepaliveInfo(cid); info.IsCustomOverride {
		t.Fatalf("resetTtlKeepaliveOverride must clear custom override: %+v", info)
	}
}

func TestSetGlobalKeepaliveEnabledFalseOverridesMaxCount(t *testing.T) {
	db := openTestDB(t)
	m := New(Deps{DB: db})
	max5 := 5
	off := false
	if _, err := m.Act(context.Background(), UserAction{Kind: ActionSetGlobalKA, MaxCount: &max5, Enabled: &off}); err != nil {
		t.Fatalf("Act failed: %v", err)
	}
	if got := m.Snapshot().GlobalKeepaliveMax; got != 0 {
		t.Fatalf("expected GlobalKeepaliveMax=0 when Enabled=false even with MaxCount=5, got %d", got)
	}
}
