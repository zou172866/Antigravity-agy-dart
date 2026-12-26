package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
)

func TestInferWorkspaceFromStoreMetaFallbackAndHardening(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	ws1 := filepath.Join(tmp, "proj-session-ws")
	ws2 := filepath.Join(tmp, "proj-lease")
	ws3 := filepath.Join(tmp, "proj-app-old")
	for _, d := range []string{home, ws1, ws2, ws3} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	dbPath := pathutil.Abs(filepath.Join(tmp, "context.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	sidA := identity.ConvID("11111111-1111-4111-8111-111111111111")
	sidB := identity.ConvID("22222222-2222-4222-8222-222222222222")
	sidBad := identity.ConvID("33333333-3333-4333-8333-333333333333")
	sidNullTs := "44444444-4444-4444-8444-444444444444"

	// Both session_workspace and watchdog_lease exist for sidA -> prefer session_workspace
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(sidA), store.SessionWorkspace{
		Cwd:       ws1,
		UpdatedTs: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease(sidA), lease.Lease{
		V:              1,
		ConversationID: sidA,
		Cwd:            ws2,
		UpdatedTs:      2000,
	}); err != nil {
		t.Fatal(err)
	}
	if got := InferWorkspaceFromStore(db.Q, string(sidA), nil, home); got != ws1 {
		t.Fatalf("sidA inferred=%q, want %q", got, ws1)
	}

	// Only watchdog_lease exists for sidB -> fall back to watchdog_lease
	if err := store.SetMeta(db.Q, store.KeyWatchdogLease(sidB), lease.Lease{
		V:              1,
		ConversationID: sidB,
		Cwd:            ws2,
		UpdatedTs:      5000,
	}); err != nil {
		t.Fatal(err)
	}
	if got := InferWorkspaceFromStore(db.Q, string(sidB), nil, home); got != ws2 {
		t.Fatalf("sidB inferred=%q, want %q", got, ws2)
	}

	// Scope "all" picks most recently updated meta workspace
	if got := InferWorkspaceFromStore(db.Q, "all", nil, home); got != ws2 {
		t.Fatalf("scope=all inferred=%q, want %q", got, ws2)
	}

	// Scope "app" respects sinceTs
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("old-sess"), store.SessionWorkspace{
		Cwd:       ws3,
		UpdatedTs: 100,
	}); err != nil {
		t.Fatal(err)
	}
	since4k := int64(4000)
	if got := InferWorkspaceFromStore(db.Q, "app", &since4k, home); got != ws2 {
		t.Fatalf("app since 4000=%q, want %q", got, ws2)
	}
	since6k := int64(6000)
	if got := InferWorkspaceFromStore(db.Q, "app", &since6k, home); got != "" {
		t.Fatalf("app since 6000=%q, want empty", got)
	}

	// Raw SQLite writes for null/empty updatedTs, lastHeartbeatTs, malformed JSON, UNC, relative, homedir
	rawDB, err := sqlite.Open(string(dbPath), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	putRawMeta := func(k, v string) {
		t.Helper()
		if _, err := rawDB.Exec("INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", k, v); err != nil {
			t.Fatal(err)
		}
	}

	// null updatedTs must fall back to ts instead of coercing to 0
	putRawMeta("watchdog_lease:"+sidNullTs, `{"v":1,"cwd":"`+filepath.ToSlash(ws3)+`","updatedTs":null,"ts":7500}`)
	since7k := int64(7000)
	cands := ListMetaWorkspaceCandidates(db.Q, "app", &since7k)
	if len(cands) != 1 || cands[0].Ts != 7500 {
		t.Fatalf("expected 1 candidate with ts=7500, got %+v", cands)
	}
	if got := InferWorkspaceFromStore(db.Q, "app", &since7k, home); got != ws3 {
		t.Fatalf("app since 7000=%q, want %q", got, ws3)
	}

	// lastHeartbeatTs beats older updatedTs
	putRawMeta("watchdog_lease:"+sidNullTs, `{"v":1,"cwd":"`+filepath.ToSlash(ws1)+`","updatedTs":1000,"lastHeartbeatTs":8500}`)
	since8k := int64(8000)
	if got := InferWorkspaceFromStore(db.Q, "app", &since8k, home); got != ws1 {
		t.Fatalf("app since 8000=%q, want %q", got, ws1)
	}

	// Security: reject home, relative path, UNC, malformed JSON
	putRawMeta("session_workspace:"+string(sidBad), `{"cwd":"`+filepath.ToSlash(home)+`","updatedTs":9000}`)
	putRawMeta("watchdog_lease:"+string(sidBad), `{"cwd":"../relative/path","updatedTs":9001}`)
	if got := InferWorkspaceFromStore(db.Q, string(sidBad), nil, home); got != "" {
		t.Fatalf("expected home/relative rejected, got %q", got)
	}
	putRawMeta("session_workspace:"+string(sidBad), "{not-json")
	putRawMeta("watchdog_lease:"+string(sidBad), `{"cwd":"\\\\evil-host\\share","updatedTs":9002}`)
	if got := InferWorkspaceFromStore(db.Q, string(sidBad), nil, home); got != "" {
		t.Fatalf("expected malformed/UNC rejected, got %q", got)
	}

	// ResolveAllowedHandoffCwd validates against known worktrees and rejects external/UNC/home
	known := CollectKnownWorktrees(db.Q, string(sidA), nil, home)
	subDir := filepath.Join(ws1, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ResolveAllowedHandoffCwd(subDir, known, home); got != subDir {
		t.Fatalf("expected subDir allowed, got %q", got)
	}
	if got := ResolveAllowedHandoffCwd(ws3, known, home); got != "" {
		t.Fatalf("expected unrelated ws3 rejected, got %q", got)
	}
	if got := ResolveAllowedHandoffCwd(`\\evil\share\dir`, known, home); got != "" {
		t.Fatalf("expected UNC rejected, got %q", got)
	}
}
