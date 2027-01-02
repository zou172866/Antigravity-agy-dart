package watchdog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	metaErr  error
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
	return hostapi.ConversationMeta{ID: c}, f.metaErr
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
	}, now+10_000)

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
	m.getOrCreateMemLocked(cid).Keepalive.ColdMissTripped = true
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

func TestKeepaliveUnknownIdentityDoesNotSpendOrClaim(t *testing.T) {
	const cid identity.ConvID = "ka-identity"
	for _, manual := range []bool{false, true} {
		host := &fakeHost{metaErr: errors.New("metadata unavailable")}
		m := New(Deps{Host: host, Config: newTestConfigProvider(t, nil)})
		send := func() error {
			return m.applyKeepalive(context.Background(), fireKeepalive{Conv: cid, Anchor: 1234, Manual: manual}, 2000)
		}
		if err := send(); err == nil || len(host.sends) != 0 || m.KeepaliveInfo(cid).UsedCount != 0 {
			t.Errorf("manual=%t unknown identity must defer: err=%v sends=%d", manual, err, len(host.sends))
		}
		host.metaErr = nil
		if err := send(); err != nil || len(host.sends) != 1 {
			t.Errorf("manual=%t verified retry: err=%v sends=%d", manual, err, len(host.sends))
		}
	}
}

func TestManualKeepaliveRejectsActiveRun(t *testing.T) {
	const cid identity.ConvID = "active-run"
	host := &fakeHost{meta: map[identity.ConvID]hostapi.ConversationMeta{cid: {ID: cid, IsRunning: true}}}
	m := New(Deps{Host: host, Config: newTestConfigProvider(t, nil)})
	_, err := m.Act(context.Background(), UserAction{Kind: ActionManualKeepalive, ConversationID: cid})
	if err == nil || len(host.sends) != 0 {
		t.Fatalf("manual keepalive during active run: err=%v sends=%d", err, len(host.sends))
	}
}

func TestManualKeepaliveRechecksHostAfterPanelLookup(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"conversation":{"id":"conv-active","annotations":{"archived":%t}}}`, calls.Add(1) > 1)
	}))
	defer srv.Close()
	host := hostapi.New(hostapi.Options{
		LSAddress:   strings.TrimPrefix(srv.URL, "http://"),
		CSRFToken:   "fixture",
		AgentAPIExe: filepath.Join(t.TempDir(), "no-real-send"),
	})
	ctx := context.Background()
	if meta, err := host.Metadata(ctx, "conv-active"); err != nil || meta.Archived {
		t.Fatalf("initial lookup: %+v %v", meta, err)
	}
	m := New(Deps{Host: host, Config: newTestConfigProvider(t, nil)})
	_, err := m.Act(ctx, UserAction{Kind: ActionManualKeepalive, ConversationID: "conv-active"})
	if err == nil || !strings.Contains(err.Error(), "suppressed") || calls.Load() != 2 {
		t.Fatalf("expected fresh archive check: calls=%d err=%v", calls.Load(), err)
	}
}

func TestKeepaliveLocalIdentityFallback(t *testing.T) {
	const cid identity.ConvID = "conv-local"
	for _, tc := range []struct {
		name    string
		summary hostapi.Summary
		want    int
	}{
		{"primary", hostapi.Summary{Found: true, IdentityKnown: true}, 1},
		{"legacy title only", hostapi.Summary{Found: true}, 0},
		{"child", hostapi.Summary{Found: true, IdentityKnown: true, IsSubagent: true}, 0},
		{"archived", hostapi.Summary{Found: true, IdentityKnown: true, Archived: true}, 0},
	} {
		host := &fakeHost{metaErr: errors.New("offline"), summary: map[identity.ConvID]hostapi.Summary{cid: tc.summary}}
		m := New(Deps{Host: host, Config: newTestConfigProvider(t, nil)})
		_, err := m.Act(context.Background(), UserAction{Kind: ActionManualKeepalive, ConversationID: cid})
		if len(host.sends) != tc.want || (err == nil) != (tc.want > 0) {
			t.Errorf("%s: sends=%d err=%v", tc.name, len(host.sends), err)
		}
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

func TestKeepaliveStatePersistsAcrossRestart(t *testing.T) {
	db := openTestDB(t)
	now := int64(1_700_000_000_000)
	cid := identity.ConvID("conv-ka-restart")
	anchor1 := now - 260_000

	seedLease := func(anchor int64) {
		if err := db.Update(context.Background(), func(tx *store.Tx) error {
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
		}); err != nil {
			t.Fatal(err)
		}
	}
	seedLease(anchor1)

	cfg := newTestConfigProvider(t, map[string]string{
		"AGY_DART_TTL_KEEPALIVE":           "1",
		"AGY_DART_TTL_KEEPALIVE_MAX_COUNT": "1",
		"AGY_DART_TTL_KEEPALIVE_LEAD_SEC":  "60",
	})
	host1 := &fakeHost{}
	m1 := New(Deps{
		DB:        db,
		Config:    cfg,
		Host:      host1,
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return time.Second },
	})
	m1.Tick(context.Background())
	if len(host1.sends) != 1 {
		t.Fatalf("expected 1 send before restart, got %d", len(host1.sends))
	}

	// Simulate Sidecar restart with a brand-new Monitor on the same DB.
	host2 := &fakeHost{}
	m2 := New(Deps{
		DB:        db,
		Config:    cfg,
		Host:      host2,
		NowWallMs: func() int64 { return now + 5_000 },
		NowMono:   func() time.Duration { return time.Second },
	})
	if info := m2.KeepaliveInfo(cid); info.UsedCount != 1 {
		t.Fatalf("expected UsedCount=1 after restart, got %+v", info)
	}
	m2.Tick(context.Background())
	if len(host2.sends) != 0 {
		t.Fatalf("expected duplicate ping blocked after restart for anchor1, got %d sends", len(host2.sends))
	}

	// Advance to a fresh unexpired anchor: MaxCount=1 must still prevent overruns after restart.
	seedLease(now + 70_000 - 260_000)
	m2.deps.NowWallMs = func() int64 { return now + 70_000 }
	m2.Tick(context.Background())
	if len(host2.sends) != 0 {
		t.Fatalf("expected MaxCount=1 honored after restart, got %d sends", len(host2.sends))
	}

	// Verify persisted PendingAck and LastSentTs survive restart.
	if st := m2.convMem[cid].Keepalive; !st.PendingAck || st.LastSentTs != now || st.LastIdleAnchorTs != anchor1 {
		t.Fatalf("expected persisted PendingAck/LastSentTs/LastIdleAnchorTs, got %+v", st)
	}

	// Explicit reset must persist across another restart.
	if _, err := m2.Act(context.Background(), UserAction{Kind: ActionResetTTLKeepalive, ConversationID: cid}); err != nil {
		t.Fatal(err)
	}
	m3 := New(Deps{
		DB:        db,
		Config:    cfg,
		Host:      &fakeHost{},
		NowWallMs: func() int64 { return now + 80_000 },
		NowMono:   func() time.Duration { return time.Second },
	})
	if info := m3.KeepaliveInfo(cid); info.UsedCount != 0 {
		t.Fatalf("expected UsedCount=0 persisted after reset, got %+v", info)
	}
}

func TestActionFocusSurfacesFocusFnError(t *testing.T) {
	db := openTestDB(t)
	cid := identity.ConvID("conv-focus-err")
	wantErr := errors.New("focus failed")
	m := New(Deps{
		DB:        db,
		Config:    newTestConfigProvider(t, nil),
		NowWallMs: func() int64 { return 1_700_000_000_000 },
		NowMono:   func() time.Duration { return time.Second },
		FocusFn: func(context.Context, FocusRequest) error {
			return wantErr
		},
	})
	res, err := m.Act(context.Background(), UserAction{Kind: ActionFocus, ConversationID: cid})
	if !errors.Is(err, wantErr) || res.OK || res.Focused || res.Error != wantErr.Error() {
		t.Fatalf("expected ActionFocus to surface FocusFn error, got res=%+v err=%v", res, err)
	}
}

func TestActionFocusSurfacesPendingJumpWriteError(t *testing.T) {
	db := openTestDB(t)
	_ = db.Close()
	cid := identity.ConvID("conv-focus-dberr")
	m := New(Deps{
		DB:        db,
		Config:    newTestConfigProvider(t, nil),
		NowWallMs: func() int64 { return 1_700_000_000_000 },
		NowMono:   func() time.Duration { return time.Second },
		FocusFn: func(context.Context, FocusRequest) error {
			return nil
		},
	})
	res, err := m.Act(context.Background(), UserAction{Kind: ActionFocus, ConversationID: cid})
	if err == nil || res.OK || res.Focused {
		t.Fatalf("expected ActionFocus to surface KeyPendingJump write error, got res=%+v err=%v", res, err)
	}
}

func TestIdleLeaseOverflowCapAgeExpiryAndCASSafety(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := int64(1_798_000_000_000)

	err := db.Update(ctx, func(tx *store.Tx) error {
		// 3 active leases
		for i := 0; i < 3; i++ {
			cid := identity.ConvID(fmt.Sprintf("active-%d", i))
			if err := store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
				V:              1,
				ConversationID: cid,
				Phase:          lease.LLMInflight,
				Subphase:       "normal",
				UpdatedTs:      now - 5_000,
			}); err != nil {
				return err
			}
		}
		// 2 stopped_bg_pending idle leases (2h old — must survive)
		for i := 0; i < 2; i++ {
			cid := identity.ConvID(fmt.Sprintf("bg-pending-%d", i))
			if err := store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
				V:              1,
				ConversationID: cid,
				Phase:          lease.Idle,
				Subphase:       "stopped_bg_pending",
				UpdatedTs:      now - 2*60*60*1000,
			}); err != nil {
				return err
			}
		}
		// 3 expired idle leases (>24h old — must be pruned by age expiry)
		for i := 0; i < 3; i++ {
			cid := identity.ConvID(fmt.Sprintf("expired-idle-%d", i))
			if err := store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
				V:              1,
				ConversationID: cid,
				Phase:          lease.Idle,
				Subphase:       "stopped",
				UpdatedTs:      now - (25*60*60*1000 + int64(i)*1000),
			}); err != nil {
				return err
			}
		}
		// 20 recent idle leases (10m old — protected by 30m grace window)
		for i := 0; i < 20; i++ {
			cid := identity.ConvID(fmt.Sprintf("recent-idle-%02d", i))
			if err := store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
				V:              1,
				ConversationID: cid,
				Phase:          lease.Idle,
				Subphase:       "stopped",
				UpdatedTs:      now - (10*60*1000 + int64(i)*1000),
			}); err != nil {
				return err
			}
		}
		// 320 older idle leases (1h..6.3h old, <24h retention)
		for i := 0; i < 320; i++ {
			cid := identity.ConvID(fmt.Sprintf("old-idle-%03d", i))
			if err := store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
				V:              1,
				ConversationID: cid,
				Phase:          lease.Idle,
				Subphase:       "stopped",
				UpdatedTs:      now - (60*60*1000 + int64(i)*60*1000),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed leases: %v", err)
	}

	snapshot, err := store.AllLeases(db.Q)
	if err != nil {
		t.Fatalf("AllLeases: %v", err)
	}

	// Simulate concurrent resume of the very oldest IDLE lease before prune runs.
	if err := db.Update(ctx, func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease("old-idle-319"), lease.Lease{
			V:              1,
			ConversationID: "old-idle-319",
			Phase:          lease.ToolRunning,
			Subphase:       "sync_cmd",
			UpdatedTs:      now - 1_000,
		})
	}); err != nil {
		t.Fatalf("concurrent resume write: %v", err)
	}

	m := New(Deps{
		DB:        db,
		Config:    newTestConfigProvider(t, nil),
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return time.Second },
	})
	m.mu.Lock()
	m.getOrCreateMemLocked("old-idle-236")
	m.mu.Unlock()

	kept := m.pruneExpiredIdleLeases(ctx, snapshot, now)
	keptMap := make(map[identity.ConvID]lease.Lease, len(kept))
	for _, r := range kept {
		keptMap[r.ConvID] = r.Lease
	}

	for i := 0; i < 3; i++ {
		if _, ok := keptMap[identity.ConvID(fmt.Sprintf("active-%d", i))]; !ok {
			t.Fatalf("active-%d must be kept", i)
		}
	}
	for i := 0; i < 2; i++ {
		if _, ok := keptMap[identity.ConvID(fmt.Sprintf("bg-pending-%d", i))]; !ok {
			t.Fatalf("bg-pending-%d must be kept", i)
		}
	}
	for i := 0; i < 3; i++ {
		cid := identity.ConvID(fmt.Sprintf("expired-idle-%d", i))
		if _, ok := keptMap[cid]; ok {
			t.Fatalf("%s (>24h) must be pruned", cid)
		}
		if _, exists, _ := store.GetMeta(db.Q, store.KeyWatchdogLease(cid)); exists {
			t.Fatalf("%s must be deleted from SQLite", cid)
		}
	}
	for i := 0; i < 20; i++ {
		if _, ok := keptMap[identity.ConvID(fmt.Sprintf("recent-idle-%02d", i))]; !ok {
			t.Fatalf("recent-idle-%02d (<30m) must be kept", i)
		}
	}
	if got, ok := keptMap["old-idle-319"]; !ok || got.Phase != lease.ToolRunning {
		t.Fatalf("concurrently resumed old-idle-319 must survive CAS prune as ToolRunning, got ok=%v lease=%+v", ok, got)
	}
	if _, ok := keptMap["old-idle-000"]; !ok {
		t.Fatal("newest old-idle-000 must be kept")
	}
	if _, ok := keptMap["old-idle-235"]; !ok {
		t.Fatal("256th newest IDLE lease old-idle-235 must be kept")
	}
	if _, ok := keptMap["old-idle-236"]; ok {
		t.Fatal("257th oldest (>30m) IDLE lease old-idle-236 must be pruned")
	}
	if _, exists, _ := store.GetMeta(db.Q, store.KeyWatchdogLease("old-idle-236")); exists {
		t.Fatal("old-idle-236 must be deleted from SQLite")
	}
	if _, exists, _ := store.GetMeta(db.Q, store.KeyWatchdogLease("old-idle-318")); exists {
		t.Fatal("old-idle-318 must be deleted from SQLite")
	}
	m.mu.RLock()
	_, memStillPresent := m.convMem["old-idle-236"]
	m.mu.RUnlock()
	if memStillPresent {
		t.Fatal("pruned idle lease convMem entry must be evicted")
	}
}

type countingSummaryHost struct {
	*fakeHost
	mu    sync.Mutex
	calls map[identity.ConvID]int
}

func (h *countingSummaryHost) Summary(c identity.ConvID) (hostapi.Summary, bool) {
	h.mu.Lock()
	if h.calls == nil {
		h.calls = make(map[identity.ConvID]int)
	}
	h.calls[c]++
	h.mu.Unlock()
	return h.fakeHost.Summary(c)
}

func TestObserveSkipsSummaryForSubagentsAndIneligibleIdleLeases(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := int64(1_798_000_000_000)

	cidPrimary := identity.ConvID("conv-primary-idle")
	cidSub := identity.ConvID("conv-subagent-idle")
	if err := db.Update(ctx, func(tx *store.Tx) error {
		if err := store.SetMeta(tx.Q, store.KeyWatchdogLease(cidPrimary), lease.Lease{
			V:              1,
			ConversationID: cidPrimary,
			Phase:          lease.Idle,
			Subphase:       "stopped",
			UpdatedTs:      now - 60_000,
			IdleAnchorTs:   now - 60_000,
		}); err != nil {
			return err
		}
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cidSub), lease.Lease{
			V:              1,
			ConversationID: cidSub,
			IsSubagent:     true,
			Phase:          lease.Idle,
			Subphase:       "stopped",
			UpdatedTs:      now - 60_000,
			IdleAnchorTs:   now - 60_000,
		})
	}); err != nil {
		t.Fatal(err)
	}

	host := &countingSummaryHost{fakeHost: &fakeHost{}}
	m := New(Deps{
		DB:        db,
		Config:    newTestConfigProvider(t, nil),
		Host:      host,
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return time.Second },
	})

	// With keepalive disabled and no distiller, neither idle lease needs Host.Summary.
	m.Tick(ctx)
	if host.calls[cidPrimary] != 0 || host.calls[cidSub] != 0 {
		t.Fatalf("expected 0 Summary calls when keepalive disabled & distiller nil, got %+v", host.calls)
	}

	// Enable global keepalive: primary idle lease queries Summary, subagent stays skipped.
	maxCount := 2
	if _, err := m.Act(ctx, UserAction{Kind: ActionSetGlobalKA, MaxCount: &maxCount}); err != nil {
		t.Fatal(err)
	}
	m.Tick(ctx)
	if host.calls[cidPrimary] != 1 || host.calls[cidSub] != 0 {
		t.Fatalf("expected Summary called for primary (1) and skipped for subagent (0), got %+v", host.calls)
	}
}

func TestApplyKeepalivePersistsAndCleansSentMarker(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	const cid identity.ConvID = "conv-ka-marker"
	now := int64(1_798_100_000_000)

	var seenDuringSend int64
	var okDuringSend bool
	host := &fakeHost{
		sendHook: func() {
			seenDuringSend, okDuringSend, _ = store.GetMeta(db.Q, store.KeyKeepaliveSentTs(cid))
		},
	}
	m := New(Deps{
		DB:     db,
		Host:   host,
		Config: newTestConfigProvider(t, nil),
	})
	if err := m.applyKeepalive(ctx, fireKeepalive{Conv: cid, Anchor: 1000, Manual: true}, now); err != nil {
		t.Fatalf("applyKeepalive failed: %v", err)
	}
	if !okDuringSend || seenDuringSend != now {
		t.Fatalf("expected KeyKeepaliveSentTs=%d committed before Host.Send, got ok=%v val=%d", now, okDuringSend, seenDuringSend)
	}

	host.sendErr = errors.New("send failed")
	if err := m.applyKeepalive(ctx, fireKeepalive{Conv: cid, Anchor: 2000, Manual: true}, now+5000); err == nil {
		t.Fatal("expected send failure")
	}
	if _, ok, _ := store.GetMeta(db.Q, store.KeyKeepaliveSentTs(cid)); ok {
		t.Fatal("failed keepalive send must remove KeyKeepaliveSentTs marker")
	}

	// PurgeAll and PurgeStale both remove orphaned KeyKeepaliveSentTs markers.
	if err := store.SetMeta(db.Q, store.KeyKeepaliveSentTs(cid), now); err != nil {
		t.Fatal(err)
	}
	if err := db.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.Purge(store.PurgeSpec{Scope: store.PurgeStale, OlderThanDays: 14, NowMs: now + 20*24*3600*1000})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.GetMeta(db.Q, store.KeyKeepaliveSentTs(cid)); ok {
		t.Fatal("PurgeStale must prune orphaned KeyKeepaliveSentTs")
	}
	if err := store.SetMeta(db.Q, store.KeyKeepaliveSentTs(cid), now); err != nil {
		t.Fatal(err)
	}
	if err := db.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.Purge(store.PurgeSpec{Scope: store.PurgeAll})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.GetMeta(db.Q, store.KeyKeepaliveSentTs(cid)); ok {
		t.Fatal("PurgeAll must remove KeyKeepaliveSentTs")
	}
}

func TestKeepaliveResetsOnRealUserTurnOnly(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := int64(1_700_000_000_000)
	mono := time.Second
	cid := identity.ConvID("conv-ka-reset-user-turn")
	cfg := newTestConfigProvider(t, map[string]string{
		"AGY_DART_TTL_KEEPALIVE":           "1",
		"AGY_DART_TTL_KEEPALIVE_MAX_COUNT": "2",
		"AGY_DART_TTL_KEEPALIVE_LEAD_SEC":  "60",
	})
	host := &fakeHost{}
	m := New(Deps{
		DB:        db,
		Config:    cfg,
		Host:      host,
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return mono },
	})

	putLease := func(l lease.Lease) {
		t.Helper()
		if err := db.Update(ctx, func(tx *store.Tx) error {
			return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), l)
		}); err != nil {
			t.Fatal(err)
		}
	}
	advance := func(ms int64) {
		now += ms
		mono += time.Duration(ms) * time.Millisecond
	}

	// Real user turn 1 -> stops and expires twice, exhausting maxCount=2.
	l := lease.Lease{
		V: 1, ConversationID: cid, Phase: lease.Idle, Subphase: "stopped",
		StopReason: "end_turn", CacheTtlSec: 300, ContextTokens: 20_000,
		LastUserTurnTs: now - 300_000, IdleAnchorTs: now - 260_000,
		CacheOriginTs: now - 260_000, UpdatedTs: now - 260_000,
	}
	putLease(l)
	m.Tick(ctx)
	if info := m.KeepaliveInfo(cid); info.UsedCount != 1 || len(host.sends) != 1 {
		t.Fatalf("expected first keepalive ping, got info=%+v sends=%d", info, len(host.sends))
	}

	// 2nd keepalive on a fresh idle anchor -> Exhausted (2/2).
	advance(65_000)
	l, _ = lease.Transition(l, lease.PreInvocation{Synthetic: true}, now-265_000)
	l, _ = lease.Transition(l, lease.Stop{Reason: "end_turn"}, now-260_000)
	putLease(l)
	m.Tick(ctx)
	if info := m.KeepaliveInfo(cid); info.UsedCount != 2 || len(host.sends) != 2 {
		t.Fatalf("expected second keepalive ping (exhausted), got info=%+v sends=%d", info, len(host.sends))
	}

	// Another keepalive turn (synthetic) must NOT reset UsedCount.
	advance(10_000)
	l, _ = lease.Transition(l, lease.PreInvocation{Synthetic: true}, now-2_000)
	l, _ = lease.Transition(l, lease.Stop{Reason: "end_turn"}, now-1_000)
	putLease(l)
	m.Tick(ctx)
	if info := m.KeepaliveInfo(cid); info.UsedCount != 2 {
		t.Fatalf("synthetic keepalive turn must not reset UsedCount, got %+v", info)
	}

	// Background wakeup (synthetic) must NOT reset UsedCount.
	advance(10_000)
	fullyIdleFalse := false
	l, _ = lease.Transition(l, lease.Stop{Reason: "end_turn", FullyIdle: &fullyIdleFalse}, now-3_000)
	l, _ = lease.Transition(l, lease.PreInvocation{Synthetic: true}, now-2_000)
	l, _ = lease.Transition(l, lease.Stop{Reason: "end_turn"}, now-1_000)
	putLease(l)
	m.Tick(ctx)
	if info := m.KeepaliveInfo(cid); info.UsedCount != 2 {
		t.Fatalf("background wakeup must not reset UsedCount, got %+v", info)
	}

	// Mid-turn continuation (invocationNum >= 1) must NOT reset UsedCount.
	advance(10_000)
	one := 1
	l, _ = lease.Transition(l, lease.PreInvocation{InvocationNum: &one}, now-2_000)
	l, _ = lease.Transition(l, lease.Stop{Reason: "end_turn"}, now-1_000)
	putLease(l)
	m.Tick(ctx)
	if info := m.KeepaliveInfo(cid); info.UsedCount != 2 {
		t.Fatalf("mid-turn continuation must not reset UsedCount, got %+v", info)
	}

	// Even with a fresh expiring anchor, still exhausted before a real user turn.
	advance(260_000)
	m.Tick(ctx)
	if len(host.sends) != 2 {
		t.Fatalf("expected exhausted keepalive to skip firing before real user turn, got %d sends", len(host.sends))
	}

	// Trip ColdMissTripped as well, and verify InFlight blocks reset.
	m.mu.Lock()
	m.getOrCreateMemLocked(cid).Keepalive.ColdMissTripped = true
	m.getOrCreateMemLocked(cid).Keepalive.InFlight = true
	m.mu.Unlock()

	zero := 0
	advance(10_000)
	l, _ = lease.Transition(l, lease.PreInvocation{InvocationNum: &zero, Synthetic: false}, now-2_000)
	l, _ = lease.Transition(l, lease.Stop{Reason: "end_turn"}, now-1_000)
	putLease(l)
	m.Tick(ctx)
	if info := m.KeepaliveInfo(cid); info.UsedCount != 2 || !info.ColdMissTripped {
		t.Fatalf("in-flight keepalive must not reset on user turn tick, got %+v", info)
	}

	// Clear InFlight: KeepaliveInfo immediately reflects reset, and Tick persists it.
	m.mu.Lock()
	m.getOrCreateMemLocked(cid).Keepalive.InFlight = false
	m.mu.Unlock()
	if info := m.KeepaliveInfo(cid); info.UsedCount != 0 || info.ColdMissTripped {
		t.Fatalf("expected KeepaliveInfo to immediately reflect reset after real user turn, got %+v", info)
	}
	m.Tick(ctx)

	// Restart sidecar: reset must be persisted in keepalive.json.
	host2 := &fakeHost{}
	m2 := New(Deps{
		DB:        db,
		Config:    cfg,
		Host:      host2,
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return mono },
	})
	if info := m2.KeepaliveInfo(cid); info.UsedCount != 0 || info.ColdMissTripped {
		t.Fatalf("expected reset persisted across restart, got %+v", info)
	}

	// Next expiring idle anchor fires automatically again!
	advance(260_000)
	m2.Tick(ctx)
	if len(host2.sends) != 1 || m2.KeepaliveInfo(cid).UsedCount != 1 {
		t.Fatalf("expected keepalive to fire again after real user turn reset, got sends=%d info=%+v", len(host2.sends), m2.KeepaliveInfo(cid))
	}
}
