package sidecar

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/lease"
	"agy-dart/internal/store"
	"agy-dart/internal/watchdog"
)

func TestIslandSnapshotHealsBeta5NeonLeasesAndMatchesSSE(t *testing.T) {
	db := newTestDB(t)
	now := time.Now().UnixMilli()

	// Seed empirical calibration matching production gemini-4-512k.
	if err := store.SetMeta(db.Q, store.KeyTTLCalibration("gemini-4-512k"), store.TTLCalibrationRecord{
		V:         1,
		ProfileID: "gemini-4-512k",
		Warm: []store.TTLSample{
			{GapSec: 2665, AtMs: now - 3600*1000, Conv: "c1"},
			{GapSec: 2700, AtMs: now - 1800*1000, Conv: "c2"},
		},
		Cold: []store.TTLSample{
			{GapSec: 1318, AtMs: now - 30*3600*1000, Conv: "old"},
			{GapSec: 9088, AtMs: now - 1200*1000, Conv: "c3"},
		},
		UpdatedTs: now - 1200*1000,
	}); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{HomeDir: t.TempDir(), Vars: map[string]string{}}
	cfg := config.NewProvider(env)
	wd := watchdog.New(watchdog.Deps{DB: db, Config: cfg})
	svc := NewService(ServiceDeps{DB: db, Watchdog: wd, Config: cfg, Env: env, StreamPoll: 200 * time.Millisecond})

	cases := []struct {
		name      string
		ctxTokens int
		wantPct   int
		wantWM    string
	}{
		{"beta5_186k_healed", 186540, 36, "ok"},
		{"beta5_254k_healed", 254275, 50, "ok"},
		{"neon_warn_exact", 332800, 65, "warn"},
		{"neon_crit_exact", 409600, 80, "critical"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Simulate beta.5 lease: WindowTokens=0, CacheTtlSec=0, bogus Watermark="critical".
			if err := store.SetMeta(db.Q, store.KeyWatchdogLease("conv-neon"), lease.Lease{
				ConversationID: "conv-neon",
				Phase:          lease.Idle,
				Model:          "gemini-4-neon-xhigh",
				ContextTokens:  tc.ctxTokens,
				WindowTokens:   0,
				CacheTtlSec:    0,
				Watermark:      "critical",
				UpdatedTs:      now - 10_000,
				IdleAnchorTs:   now - 10_000,
				CacheOriginTs:  now - 10_000,
			}); err != nil {
				t.Fatal(err)
			}
			wd.Tick(t.Context())

			got := svc.buildIslandSnapshot(t.Context(), "conv-neon", false)
			if !got.HasUsage || got.WindowTokens != 512000 || got.ContextPct != tc.wantPct || got.Watermark != tc.wantWM || got.TTLMaxSec != 3600 {
				t.Fatalf("snapshot mismatch: hasUsage=%v win=%d pct=%d wm=%q ttlMax=%d",
					got.HasUsage, got.WindowTokens, got.ContextPct, got.Watermark, got.TTLMaxSec)
			}
			if got.TTLRemainingSec < 3500 || got.TTLRemainingSec > 3600 {
				t.Fatalf("ttlRemainingSec=%d, want near 3590", got.TTLRemainingSec)
			}
		})
	}

	// Verify GET /api/island-state and SSE /api/island-stream return identical context & TTL metrics.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/island-state":
			WriteJSON(w, http.StatusOK, svc.buildIslandSnapshot(r.Context(), "conv-neon", false))
		case "/api/island-stream":
			svc.handleIslandStream(r.Context(), w, r, Front{})
		}
	}))
	defer srv.Close()

	respGet, err := srv.Client().Get(srv.URL + "/api/island-state")
	if err != nil {
		t.Fatal(err)
	}
	defer respGet.Body.Close()
	var getSnap IslandSnapshotResponse
	if err := json.NewDecoder(respGet.Body).Decode(&getSnap); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/island-stream?autoFollow=0&conversationId=conv-neon", nil)
	respSSE, err := srv.Client().Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer respSSE.Body.Close()

	sc := bufio.NewScanner(respSSE.Body)
	var sseSnap IslandSnapshotResponse
	for sc.Scan() {
		if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			if err := json.Unmarshal([]byte(data), &sseSnap); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if getSnap.WindowTokens != sseSnap.WindowTokens || getSnap.ContextPct != sseSnap.ContextPct ||
		getSnap.Watermark != sseSnap.Watermark || getSnap.TTLMaxSec != sseSnap.TTLMaxSec {
		t.Fatalf("GET vs SSE mismatch: get=(%d,%d,%q,%d) sse=(%d,%d,%q,%d)",
			getSnap.WindowTokens, getSnap.ContextPct, getSnap.Watermark, getSnap.TTLMaxSec,
			sseSnap.WindowTokens, sseSnap.ContextPct, sseSnap.Watermark, sseSnap.TTLMaxSec)
	}
}

func TestIslandSnapshotCompactionZeroNotResurrectedAndConfigOverrideLifecycle(t *testing.T) {
	db := newTestDB(t)
	now := time.Now().UnixMilli()
	home := t.TempDir()
	cfgPath := filepath.Join(home, ".agy-dart", "config.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}

	// Seed lease with 445k tokens + matching conv_ctx_tokens, tick watchdog, then simulate clearCompactedContext
	// which zeroes lease.ContextTokens WITHOUT changing UpdatedTs.
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease("conv-comp"), lease.Lease{
		ConversationID: "conv-comp",
		Phase:          lease.Idle,
		Model:          "gemini-4-neon-xhigh",
		ContextTokens:  445235,
		UpdatedTs:      now - 5000,
		IdleAnchorTs:   now - 5000,
		CacheOriginTs:  now - 5000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMeta(db.Q, store.KeyCtxTokens("conv-comp"), store.Timed[int64]{V: 445235, Ts: now - 5000}); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{HomeDir: home, Vars: map[string]string{}}
	cfg := config.NewProvider(env)
	wd := watchdog.New(watchdog.Deps{DB: db, Config: cfg})
	wd.Tick(t.Context())

	// Zero lease ContextTokens in DB at the SAME UpdatedTs (just like watchdog.clearCompactedContext).
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease("conv-comp"), lease.Lease{
		ConversationID: "conv-comp",
		Phase:          lease.Idle,
		Model:          "gemini-4-neon-xhigh",
		ContextTokens:  0,
		UpdatedTs:      now - 5000,
		IdleAnchorTs:   now - 5000,
		CacheOriginTs:  now - 5000,
	}); err != nil {
		t.Fatal(err)
	}

	svc := NewService(ServiceDeps{DB: db, Watchdog: wd, Config: cfg, Env: env})
	snap := svc.buildIslandSnapshot(t.Context(), "conv-comp", false)
	if snap.HasUsage || snap.ContextTokens != 0 {
		t.Fatalf("compacted zero context was resurrected: hasUsage=%v ctx=%d", snap.HasUsage, snap.ContextTokens)
	}

	// Config override applied and subsequently removed must recompute immediately without stale lease override.
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease("conv-cfg"), lease.Lease{
		ConversationID: "conv-cfg",
		Phase:          lease.Idle,
		Model:          "gemini-4-neon-xhigh",
		ContextTokens:  160000,
		WindowTokens:   512000,
		CacheTtlSec:    300,
		UpdatedTs:      now - 2000,
		IdleAnchorTs:   now - 2000,
		CacheOriginTs:  now - 2000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"windowTokens":200000,"cacheTtlSec":120}`), 0o600); err != nil {
		t.Fatal(err)
	}
	over := svc.buildIslandSnapshot(t.Context(), "conv-cfg", false)
	if over.WindowTokens != 200000 || over.ContextPct != 80 || over.Watermark != "critical" || over.TTLMaxSec != 120 {
		t.Fatalf("config override not applied: %+v", over)
	}

	if err := os.WriteFile(cfgPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	restored := svc.buildIslandSnapshot(t.Context(), "conv-cfg", false)
	if restored.WindowTokens != 512000 || restored.ContextPct != 31 || restored.Watermark != "ok" || restored.TTLMaxSec != 300 {
		t.Fatalf("removing config override did not restore Neon profile: %+v", restored)
	}

	// /api/cache-diag without transcript still resolves model window, TTL & idleSec from DB lease.
	diagRes, err := svc.handleCacheDiag(t.Context(), nil, map[string]any{"scope": "conversation", "conversationId": "conv-cfg"})
	if err != nil {
		t.Fatal(err)
	}
	diag := diagRes.(CacheDiagResponse)
	if diag.ModelProfile.WindowTokens != 512000 || diag.CacheTTLSec != 300 || diag.EstimatedTTLSec != 300 || diag.Watermark != "ok" {
		t.Fatalf("cache-diag lease fallback mismatch: %+v", diag)
	}
	if diag.IdleSec == nil || *diag.IdleSec < 1 {
		t.Fatalf("expected non-nil idleSec from idle lease fallback, got %+v", diag.IdleSec)
	}
	// Active lease phase reports idleSec=0 without changing total TTL fields.
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease("conv-cfg"), lease.Lease{
		ConversationID: "conv-cfg",
		Phase:          lease.LLMInflight,
		Model:          "gemini-4-neon-xhigh",
		ContextTokens:  160000,
		WindowTokens:   512000,
		CacheTtlSec:    300,
		UpdatedTs:      now - 2000,
	}); err != nil {
		t.Fatal(err)
	}
	activeRes, err := svc.handleCacheDiag(t.Context(), nil, map[string]any{"scope": "conversation", "conversationId": "conv-cfg"})
	if err != nil {
		t.Fatal(err)
	}
	activeDiag := activeRes.(CacheDiagResponse)
	if activeDiag.IdleSec == nil || *activeDiag.IdleSec != 0 || activeDiag.EstimatedTTLSec != 300 {
		t.Fatalf("active lease cache-diag mismatch: idle=%v estTTL=%d", activeDiag.IdleSec, activeDiag.EstimatedTTLSec)
	}
}
