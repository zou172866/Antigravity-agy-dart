package sidecar

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
)

func TestSidecarStatsIncludesNetROIAndAppScope(t *testing.T) {
	writeMCP := func(t *testing.T, home, body string) {
		t.Helper()
		p := filepath.Join(home, ".gemini", "config", "plugins", "agy-dart", "mcp_config.json")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	makeSvc := func(t *testing.T, home string, vars map[string]string) (*Service, *store.DB) {
		t.Helper()
		dbPath := filepath.Join(home, "context.db")
		db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		allVars := map[string]string{"AGY_DART_CONFIG_PATH": filepath.Join(home, "missing.json")}
		for k, v := range vars {
			allVars[k] = v
		}
		env := config.MapEnv{HomeDir: home, Vars: allVars}
		svc := NewService(ServiceDeps{
			DB:     db,
			Config: config.NewProvider(env),
			Env:    env,
		})
		return svc, db
	}

	t.Run("app_scope_and_lazy_mcp_config", func(t *testing.T) {
		home := t.TempDir()
		writeMCP(t, home, `{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`)
		svc, db := makeSvc(t, home, nil)
		oldTs := time.Now().Add(-10 * time.Minute).UTC()
		newTs := time.Now().Add(1 * time.Second).UTC()

		oldSeq, err := db.RecordEvent(store.Event{
			SessionID:     identity.SessionID("sess-old"),
			Kind:          "cli_filter",
			Tool:          "run_command",
			OK:            true,
			Bytes:         12000,
			SandboxBytes:  12000,
			ReturnedBytes: 500,
		})
		if err != nil {
			t.Fatal(err)
		}
		newSeq, err := db.RecordEvent(store.Event{
			SessionID:     identity.SessionID("sess-new"),
			Kind:          "cli_filter",
			Tool:          "run_command",
			OK:            true,
			Bytes:         4000,
			SandboxBytes:  4000,
			ReturnedBytes: 800,
		})
		if err != nil {
			t.Fatal(err)
		}
		rawSQL, err := sqlite.Open(db.DBPath(), sqlite.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rawSQL.Close() }()
		if _, err := rawSQL.Exec(`UPDATE events SET created_at = ? WHERE seq = ?`, oldTs.Format(time.RFC3339Nano), oldSeq); err != nil {
			t.Fatal(err)
		}
		if _, err := rawSQL.Exec(`UPDATE events SET created_at = ? WHERE seq = ?`, newTs.Format(time.RFC3339Nano), newSeq); err != nil {
			t.Fatal(err)
		}
		if err := store.SetMeta(db.Q, store.KeyTurnSeq(identity.ConvID("idle-old")), store.Timed[int64]{V: 1, Ts: oldTs.UnixMilli()}); err != nil {
			t.Fatal(err)
		}
		if err := store.SetMeta(db.Q, store.KeyTurnSeq(identity.ConvID("idle-new")), store.Timed[int64]{V: 1, Ts: newTs.UnixMilli()}); err != nil {
			t.Fatal(err)
		}

		resAny, err := svc.handleStats(t.Context(), nil, map[string]any{"scope": "app"})
		if err != nil {
			t.Fatalf("handleStats(app): %v", err)
		}
		resp := resAny.(StatsResponse)
		if resp.Scope != "app" || resp.SessionID != "app" {
			t.Fatalf("unexpected scope/session: %+v", resp)
		}
		if resp.Stats.Calls != 1 || resp.Stats.KeptOutBytes != 3200 {
			t.Fatalf("app stats leaked pre-start rows: %+v", resp.Stats)
		}
		if resp.FeatureROI.Features["cli_filter"].Calls != 1 {
			t.Fatalf("app featureRoi leaked pre-start rows: %+v", resp.FeatureROI)
		}
		if resp.NetROI.CurrentToolLoading != "lazy" {
			t.Fatalf("NetROI.CurrentToolLoading=%q, want lazy", resp.NetROI.CurrentToolLoading)
		}
		if resp.NetROI.TrackedSessions != 2 || resp.NetROI.ActiveSessions != 1 || resp.NetROI.ZeroTriggerSessions != 1 {
			t.Fatalf("unexpected app NetROI counts: %+v", resp.NetROI)
		}
		if resp.NetROI.StandingTaxTokensPerSession != store.DefaultLazyStandingTaxTokens {
			t.Fatalf("StandingTaxTokensPerSession=%d, want %d", resp.NetROI.StandingTaxTokensPerSession, store.DefaultLazyStandingTaxTokens)
		}
	})

	t.Run("explicit_override_wins_over_mcp_config", func(t *testing.T) {
		home := t.TempDir()
		writeMCP(t, home, `{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`)
		svc, db := makeSvc(t, home, map[string]string{"AGY_DART_TOOL_LOADING": "eager"})
		if err := store.SetMeta(db.Q, store.KeyTurnSeq(identity.ConvID("ov-1")), store.Timed[int64]{V: 1, Ts: time.Now().UnixMilli()}); err != nil {
			t.Fatal(err)
		}
		resAny, err := svc.handleStats(t.Context(), nil, map[string]any{"scope": "all"})
		if err != nil {
			t.Fatal(err)
		}
		resp := resAny.(StatsResponse)
		if resp.NetROI.CurrentToolLoading != "eager" || resp.NetROI.StandingTaxTokensPerSession != store.DefaultEagerStandingTaxTokens {
			t.Fatalf("expected explicit eager override, got %+v", resp.NetROI)
		}
	})

	t.Run("project_scoped_workspace_mcp_config", func(t *testing.T) {
		home := t.TempDir()
		ws := filepath.Join(t.TempDir(), "proj")
		mcpPath := filepath.Join(ws, ".agents", "plugins", "agy-dart", "mcp_config.json")
		if err := os.MkdirAll(filepath.Dir(mcpPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mcpPath, []byte(`{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		svc, db := makeSvc(t, home, nil)
		if err := store.SetMeta(db.Q, store.KeyTurnSeq(identity.ConvID("proj-1")), store.Timed[int64]{V: 1, Ts: time.Now().UnixMilli()}); err != nil {
			t.Fatal(err)
		}
		resAny, err := svc.handleStats(t.Context(), nil, map[string]any{"scope": "all", "cwd": ws})
		if err != nil {
			t.Fatal(err)
		}
		resp := resAny.(StatsResponse)
		if resp.NetROI.CurrentToolLoading != "lazy" {
			t.Fatalf("project-scoped mcp_config.json: CurrentToolLoading=%q, want lazy", resp.NetROI.CurrentToolLoading)
		}
		if resp.NetROI.StandingTaxTokensPerSession != store.DefaultLazyStandingTaxTokens {
			t.Fatalf("StandingTaxTokensPerSession=%d, want %d", resp.NetROI.StandingTaxTokensPerSession, store.DefaultLazyStandingTaxTokens)
		}
	})

	t.Run("scope_normalization_and_nil_db_defaults", func(t *testing.T) {
		home := t.TempDir()
		svc, db := makeSvc(t, home, nil)
		if _, err := db.RecordEvent(store.Event{
			SessionID:     identity.SessionID("sess-case"),
			Kind:          "cli_filter",
			Tool:          "run_command",
			OK:            true,
			Bytes:         4000,
			SandboxBytes:  4000,
			ReturnedBytes: 500,
		}); err != nil {
			t.Fatal(err)
		}

		cases := []struct {
			name      string
			data      map[string]any
			wantScope string
			wantSess  string
		}{
			{"scope_APP", map[string]any{"scope": "APP"}, "app", "app"},
			{"sessionId_APP", map[string]any{"sessionId": "APP"}, "app", "app"},
			{"sessionId_lifetime", map[string]any{"sessionId": "lifetime"}, "lifetime", "all"},
			{"scope_conversation_sessionId_all", map[string]any{"scope": "conversation", "sessionId": "all"}, "conversation", "default"},
			{"preserve_non_reserved_case", map[string]any{"conversationId": "Conv-MixedCase"}, "conversation", "Conv-MixedCase"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				scope, sess, err := resolveSessionScope(tc.data)
				if err != nil {
					t.Fatalf("resolveSessionScope(%v) unexpected err: %v", tc.data, err)
				}
				if scope != tc.wantScope || string(sess) != tc.wantSess {
					t.Fatalf("resolveSessionScope(%v) = (%q, %q), want (%q, %q)", tc.data, scope, sess, tc.wantScope, tc.wantSess)
				}
			})
		}

		if _, _, err := resolveSessionScope(map[string]any{"scope": "unknown-scope"}); err == nil {
			t.Fatal("resolveSessionScope must reject unknown scope")
		}

		resAny, err := svc.handleStats(t.Context(), nil, map[string]any{"scope": "conversation", "sessionId": "all"})
		if err != nil {
			t.Fatal(err)
		}
		resp := resAny.(StatsResponse)
		if resp.Scope != "conversation" || resp.SessionID != "default" || resp.Stats.Calls != 0 {
			t.Fatalf("scope=conversation sessionId=all must not return lifetime aggregate, got %+v", resp)
		}

		env := config.MapEnv{
			HomeDir: home,
			Vars:    map[string]string{"AGY_DART_CONFIG_PATH": filepath.Join(home, "missing.json")},
		}
		nilSvc := NewService(ServiceDeps{Config: config.NewProvider(env), Env: env})
		nilAny, err := nilSvc.handleStats(t.Context(), nil, map[string]any{"scope": "all"})
		if err != nil {
			t.Fatal(err)
		}
		nilResp := nilAny.(StatsResponse)
		if nilResp.NetROI.StandingTaxTokensPerSession != store.DefaultStandingTaxTokens ||
			nilResp.NetROI.LazyStandingTaxTokensPerSession != store.DefaultLazyStandingTaxTokens ||
			nilResp.NetROI.RecommendedToolLoading != "fast-eager" {
			t.Fatalf("nil DB NetROI missing defaults: %+v", nilResp.NetROI)
		}

		if _, err := nilSvc.handleMaintenance(t.Context(), nil, map[string]any{"action": "uiAppearance", "theme": "mocha", "palette": "sakura", "lang": "en"}); err == nil {
			t.Fatal("handleMaintenance(uiAppearance) with nil DB must return 503 error")
		} else if apiErr, ok := err.(*apiError); !ok || apiErr.status != 503 {
			t.Fatalf("expected 503 apiError on nil DB uiAppearance, got %T (%v)", err, err)
		}
		if _, err := nilSvc.handleMaintenance(t.Context(), nil, map[string]any{"action": "optimize"}); err == nil {
			t.Fatal("handleMaintenance(optimize) with nil DB must return 503 error")
		} else if apiErr, ok := err.(*apiError); !ok || apiErr.status != 503 {
			t.Fatalf("expected 503 apiError on nil DB optimize, got %T (%v)", err, err)
		}

		for _, invalid := range []string{"bogus", "app", "session"} {
			if _, err := nilSvc.handlePurge(t.Context(), nil, map[string]any{"scope": invalid}); err == nil {
				t.Fatalf("handlePurge must reject invalid scope %q even when DB is nil", invalid)
			} else if apiErr, ok := err.(*apiError); !ok || apiErr.status != 400 {
				t.Fatalf("expected 400 apiError for invalid scope %q, got %T (%v)", invalid, err, err)
			} else if _, expected, found := strings.Cut(apiErr.message, "expected "); !found || strings.Contains(expected, "app") || strings.Contains(expected, "session") {
				t.Fatalf("handlePurge error for scope %q must not advertise app or session, got %q", invalid, apiErr.message)
			}
		}
		for _, tc := range []struct {
			raw  string
			want string
		}{
			{"app", "app"},
			{"session", "session"},
			{" APP ", "app"},
			{"\tSession\n", "session"},
			{"all", "all"},
			{"lifetime", "lifetime"},
			{" ALL ", "all"},
			{"\tLifetime\n", "lifetime"},
		} {
			if _, err := nilSvc.handlePurge(t.Context(), nil, map[string]any{"scope": "", "sessionId": tc.raw}); err == nil {
				t.Fatalf("handlePurge must reject empty scope with sessionId=%q even when DB is nil", tc.raw)
			} else if apiErr, ok := err.(*apiError); !ok || apiErr.status != 400 {
				t.Fatalf("expected 400 apiError for scope=\"\" sessionId=%q, got %T (%v)", tc.raw, err, err)
			} else if wantMsg := `Invalid 'scope' value "` + tc.want + `": expected conversation, stale, worktree, lifetime, or all`; apiErr.message != wantMsg {
				t.Fatalf("unexpected error message for scope=\"\" sessionId=%q: got %q, want %q", tc.raw, apiErr.message, wantMsg)
			}
		}
		for _, invalid := range []struct {
			data map[string]any
			want string
		}{
			{map[string]any{"scope": "conversation", "sessionId": "app"}, "app"},
			{map[string]any{"scope": "conversation", "sessionId": "all"}, "all"},
			{map[string]any{"scope": "conversation", "sessionId": "session"}, "session"},
			{map[string]any{"scope": "conversation", "sessionId": "lifetime"}, "lifetime"},
			{map[string]any{"scope": "worktree", "worktree": "/tmp/ws", "sessionId": "all"}, "all"},
			{map[string]any{"scope": "", "conversationId": "conv-1", "sessionId": "all"}, "all"},
			{map[string]any{"scope": "conversation", "conversationId": "conv-1", "sessionId": "all"}, "all"},
			{map[string]any{"scope": "worktree", "worktree": "/tmp/ws", "conversationId": "conv-1", "sessionId": "app"}, "app"},
			{map[string]any{"scope": "conversation", "conversationId": "conv-1", "sessionId": " SESSION "}, "session"},
		} {
			if _, err := nilSvc.handlePurge(t.Context(), nil, invalid.data); err == nil {
				t.Fatalf("handlePurge(%v) must return 400 error", invalid.data)
			} else if apiErr, ok := err.(*apiError); !ok || apiErr.status != 400 {
				t.Fatalf("expected 400 apiError for purge %v, got %T (%v)", invalid.data, err, err)
			} else if wantMsg := `Invalid 'scope' value "` + invalid.want + `": expected conversation, stale, worktree, lifetime, or all`; apiErr.message != wantMsg {
				t.Fatalf("unexpected error message for purge %v: got %q, want %q", invalid.data, apiErr.message, wantMsg)
			}
		}
		for _, valid := range []map[string]any{
			{"scope": "", "conversationId": "conv-1"},
			{"scope": "conversation", "conversationId": "conv-1", "sessionId": "sess-1"},
			{"scope": "all"},
			{"scope": "lifetime"},
		} {
			if _, err := nilSvc.handlePurge(t.Context(), nil, valid); err == nil {
				t.Fatalf("handlePurge(%v) with nil DB must return 503 error", valid)
			} else if apiErr, ok := err.(*apiError); !ok || apiErr.status != 503 {
				t.Fatalf("expected 503 apiError on nil DB purge %v, got %T (%v)", valid, err, err)
			}
		}
		if _, err := nilSvc.handlePurge(t.Context(), nil, map[string]any{"scope": "worktree"}); err == nil {
			t.Fatal("handlePurge(worktree) must reject missing worktree with 400")
		} else if apiErr, ok := err.(*apiError); !ok || apiErr.status != 400 {
			t.Fatalf("expected 400 apiError for missing worktree, got %T (%v)", err, err)
		}
		if _, err := nilSvc.handlePurge(t.Context(), nil, map[string]any{"scope": "worktree", "worktree": "/tmp/ws"}); err == nil {
			t.Fatal("handlePurge(worktree) with nil DB must return 503 error")
		} else if apiErr, ok := err.(*apiError); !ok || apiErr.status != 503 {
			t.Fatalf("expected 503 apiError on nil DB worktree purge, got %T (%v)", err, err)
		}
		if _, err := nilSvc.handlePurge(t.Context(), nil, map[string]any{"scope": "stale"}); err == nil {
			t.Fatal("handlePurge(stale) with nil DB must return 503 error")
		} else if apiErr, ok := err.(*apiError); !ok || apiErr.status != 503 {
			t.Fatalf("expected 503 apiError on nil DB stale purge, got %T (%v)", err, err)
		}
		for _, staleData := range []map[string]any{
			{"scope": "stale", "sessionId": "all"},
			{"scope": "stale", "conversationId": "all"},
		} {
			gotScope, gotSess, gotWT, err := resolvePurgeTarget(staleData)
			if err != nil || gotScope != store.PurgeStale || gotSess != "" || gotWT != "" {
				t.Fatalf("resolvePurgeTarget(%v) = (%q, %q, %q, %v), want (%q, \"\", \"\", nil)", staleData, gotScope, gotSess, gotWT, err, store.PurgeStale)
			}
		}
	})

	t.Run("db_read_errors_surface_instead_of_zeroed_ok", func(t *testing.T) {
		home := t.TempDir()
		svc, db := makeSvc(t, home, nil)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if res, err := svc.handleStats(t.Context(), nil, map[string]any{"scope": "all"}); err == nil {
			t.Fatalf("expected handleStats to fail on closed DB, got %+v", res)
		}
		if res, err := svc.handleResume(t.Context(), nil, map[string]any{"conversationId": "conv-1"}); err == nil {
			t.Fatalf("expected handleResume to fail on closed DB, got %+v", res)
		}
	})

	t.Run("overridden_config_dir_does_not_fallback_to_home_mcp_config", func(t *testing.T) {
		home := t.TempDir()
		writeMCP(t, home, `{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`)
		emptyCfg := filepath.Join(t.TempDir(), "empty-cfg")
		if err := os.MkdirAll(emptyCfg, 0o755); err != nil {
			t.Fatal(err)
		}
		svc, _ := makeSvc(t, home, map[string]string{"ANTIGRAVITY_CONFIG_DIR": emptyCfg})
		if got := svc.resolveToolLoading(""); got != "fast-eager" {
			t.Fatalf("resolveToolLoading leaked HOME mcp_config.json: got %q, want fast-eager", got)
		}
	})
}
