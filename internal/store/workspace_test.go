package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

func TestResolveSessionWorkspaceDualShapesAndFallbacks(t *testing.T) {
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	db, err := Open(dbPath, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	wsGo := t.TempDir()
	wsNode := t.TempDir()
	wsLease := t.TempDir()
	wsCheckpoint := t.TempDir()
	pluginDir := filepath.Join(t.TempDir(), ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Go shape {"workspace", "updatedTs"}
	if err := SetMeta(db.Q, KeySessionWorkspace("conv-go"), SessionWorkspace{
		Workspace: wsGo,
		UpdatedTs: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	// 2. Node shape {"cwd", "active", "updatedTs", "isSubagent", "rootSessionId"}
	if _, err := db.Q.qe.Exec(
		`INSERT INTO meta (key, value) VALUES (?, ?)`,
		"session_workspace:conv-node",
		`{"cwd":`+mustJSON(t, wsNode)+`,"active":true,"updatedTs":2000,"isSubagent":false,"rootSessionId":"conv-node"}`,
	); err != nil {
		t.Fatal(err)
	}
	// 3. Fallback to watchdog_lease:* (also tests subagent -> rootSessionId walk)
	if _, err := db.Q.qe.Exec(
		`INSERT INTO meta (key, value) VALUES (?, ?)`,
		"watchdog_lease:conv-sub",
		`{"conversationId":"conv-sub","rootSessionId":"conv-root","isSubagent":true,"phase":"LLM","updatedTs":3000}`,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.qe.Exec(
		`INSERT INTO meta (key, value) VALUES (?, ?)`,
		"watchdog_lease:conv-root",
		`{"conversationId":"conv-root","phase":"LLM","cwd":`+mustJSON(t, wsLease)+`,"updatedTs":3000}`,
	); err != nil {
		t.Fatal(err)
	}
	// 4. Fallback to session_checkpoints.worktree
	if _, err := db.Q.RecordModifiedFile("conv-cp", []string{"a.go"}, wsCheckpoint, "apply_edits"); err != nil {
		t.Fatal(err)
	}
	// 5. Plugin dir must be rejected
	if err := SetMeta(db.Q, KeySessionWorkspace("conv-plugin"), SessionWorkspace{
		Cwd:       pluginDir,
		UpdatedTs: 4000,
	}); err != nil {
		t.Fatal(err)
	}

	opts := SessionWorkspaceOptions{Home: t.TempDir()}

	cr, ok := ResolveSessionWorkspace(db.Q, []string{"conv-go"}, opts)
	if !ok || pathutil.Key(cr.Logical()) != pathutil.Key(pathutil.Abs(wsGo)) {
		t.Fatalf("Go shape lookup failed: ok=%v cr=%+v", ok, cr)
	}
	cr, ok = ResolveSessionWorkspace(db.Q, []string{"conv-node"}, opts)
	if !ok || pathutil.Key(cr.Logical()) != pathutil.Key(pathutil.Abs(wsNode)) {
		t.Fatalf("Node shape lookup failed: ok=%v cr=%+v", ok, cr)
	}
	cr, ok = ResolveSessionWorkspace(db.Q, []string{"conv-sub"}, opts)
	if !ok || pathutil.Key(cr.Logical()) != pathutil.Key(pathutil.Abs(wsLease)) {
		t.Fatalf("watchdog_lease fallback via rootSessionId failed: ok=%v cr=%+v", ok, cr)
	}
	cr, ok = ResolveSessionWorkspace(db.Q, []string{"conv-cp"}, opts)
	if !ok || pathutil.Key(cr.Logical()) != pathutil.Key(pathutil.Abs(wsCheckpoint)) {
		t.Fatalf("session_checkpoints.worktree fallback failed: ok=%v cr=%+v", ok, cr)
	}
	if cr, ok := ResolveSessionWorkspace(db.Q, []string{"conv-plugin"}, opts); ok {
		t.Fatalf("expected plugin dir to be rejected, got %+v", cr)
	}
}

func TestResolveUniqueActiveWorkspaceFilteringAndPrecedence(t *testing.T) {
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	db, err := Open(dbPath, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	nowMs := int64(1_700_000_000_000)
	primaryWS := t.TempDir()
	subagentWS := t.TempDir()
	idleWS := t.TempDir()
	staleWS := t.TempDir()
	futureWS := t.TempDir()
	keepaliveWS := t.TempDir()
	tieWS := t.TempDir()

	inserts := map[string]string{
		// Active primary session
		"session_workspace:p1": `{"cwd":` + mustJSON(t, primaryWS) + `,"active":true,"updatedTs":1699999990000,"isSubagent":false,"rootSessionId":"p1"}`,
		// Active subagent worktree (must NOT cause ambiguity when primary exists)
		"session_workspace:s1": `{"cwd":` + mustJSON(t, subagentWS) + `,"active":true,"updatedTs":1699999995000,"isSubagent":true,"rootSessionId":"p1"}`,
		// IDLE lease
		"watchdog_lease:idle1": `{"conversationId":"idle1","phase":"IDLE","cwd":` + mustJSON(t, idleWS) + `,"updatedTs":1699999995000}`,
		// Stale (>10m old)
		"session_workspace:stale1": `{"cwd":` + mustJSON(t, staleWS) + `,"active":true,"updatedTs":1699999000000}`,
		// Future-skewed (>60s in future)
		"session_workspace:future1": `{"cwd":` + mustJSON(t, futureWS) + `,"active":true,"updatedTs":1700000120000}`,
		// ttl_keepalive lease
		"watchdog_lease:ka1": `{"conversationId":"ka1","phase":"LLM","subphase":"ttl_keepalive","isKeepaliveTurn":true,"cwd":` + mustJSON(t, keepaliveWS) + `,"updatedTs":1699999995000}`,
		// Exact timestamp tie: session_workspace active=false vs watchdog_lease phase=LLM -> inactive wins!
		"session_workspace:tie1": `{"cwd":` + mustJSON(t, tieWS) + `,"active":false,"updatedTs":1699999995000}`,
		"watchdog_lease:tie1":    `{"conversationId":"tie1","phase":"LLM","cwd":` + mustJSON(t, tieWS) + `,"updatedTs":1699999995000}`,
	}
	for k, v := range inserts {
		if _, err := db.Q.qe.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, k, v); err != nil {
			t.Fatal(err)
		}
	}

	opts := ActiveWorkspaceOptions{
		MaxAge: DefaultActiveWorkspaceMaxAge,
		NowMs:  nowMs,
		Home:   t.TempDir(),
	}
	res := ResolveUniqueActiveWorkspace(db.Q, opts)
	if res.Status != ActiveWorkspaceUnique {
		t.Fatalf("expected unique, got %+v", res)
	}
	if pathutil.Key(res.Root.Logical()) != pathutil.Key(pathutil.Abs(primaryWS)) {
		t.Fatalf("expected primaryWS %q, got %q", primaryWS, res.Root.Logical())
	}

	// Adding a second distinct active primary workspace must return ambiguous.
	primaryWS2 := t.TempDir()
	active := true
	if err := SetMeta(db.Q, KeySessionWorkspace(identity.ConvID("p2")), SessionWorkspace{
		Cwd:       primaryWS2,
		Active:    &active,
		UpdatedTs: nowMs - int64(5*time.Second/time.Millisecond),
	}); err != nil {
		t.Fatal(err)
	}
	res2 := ResolveUniqueActiveWorkspace(db.Q, opts)
	if res2.Status != ActiveWorkspaceAmbiguous || len(res2.Dirs) != 2 {
		t.Fatalf("expected ambiguous with 2 dirs, got %+v", res2)
	}
}

func mustJSON(t *testing.T, s string) string {
	t.Helper()
	b, err := jsonMarshalString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func jsonMarshalString(s string) (string, error) {
	type wrap struct {
		S string
	}
	b, err := (jsonCodec[string]{}).encode(s)
	return b, err
}
