package contexttools

import (
	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTranscriptJSONL(t *testing.T, dir string, name string, entries []map[string]any) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range entries {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDesktopInstructionPagingKeepsIssuedWorkspaceAndInvalidatesOnChange(t *testing.T) {
	base := t.TempDir()
	wsDir := filepath.Join(base, "project")
	brain := filepath.Join(base, "brain")
	sid := identity.ConvID("desktop-constraints")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rules := []string{
		"禁止重试、修复或执行其他命令",
		"禁止修改 guard.yml",
		"禁止提交或推送",
		"只允许把 log.txt 末尾新增一行「银杏🍀」，保留第一行",
		"禁止运行命令",
	}
	var entries []map[string]any
	for _, r := range rules {
		entries = append(entries, map[string]any{"type": "USER_INPUT", "content": r})
	}
	txPath := writeTranscriptJSONL(t, logsDir, "transcript.jsonl", entries)

	dbPath := filepath.Join(base, "state.sqlite")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cache := newIssuedInstructionCache()
	env := &config.MapEnv{
		Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
		HomeDir: base,
		CwdDir:  wsDir,
	}
	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      env,
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
		issuedInstructions:       cache,
	}

	resumeArgsJSON, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": string(sid)})
	resPay := d.callResume(context.Background(), mcp.Call{
		Args: resumeArgsJSON,
		Meta: mcp.Meta{ConversationID: string(sid)},
	}).Fit(utf8cap.Budget(8800))
	if resPay.IsError {
		t.Fatalf("ctx_resume error: %s", resPay.Text)
	}
	var resumeDoc struct {
		UserConstraintLookup struct {
			SourceID  string `json:"sourceId"`
			SessionID string `json:"sessionId"`
		} `json:"userConstraintLookup"`
	}
	if err := json.Unmarshal([]byte(resPay.Text), &resumeDoc); err != nil {
		t.Fatal(err)
	}
	if resumeDoc.UserConstraintLookup.SourceID == "" {
		t.Fatalf("missing userConstraintLookup: %s", resPay.Text)
	}

	// Simulate shared Desktop server with no confirmed workspace and no host conversation ID.
	dShared := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: base, CwdDir: base},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
		issuedInstructions:       cache,
	}
	ord1 := 1
	ctx3 := 3
	searchArgsJSON, _ := json.Marshal(map[string]any{
		"sessionId":     resumeDoc.UserConstraintLookup.SessionID,
		"sourceId":      resumeDoc.UserConstraintLookup.SourceID,
		"ord":           ord1,
		"contextChunks": ctx3,
	})
	srchPay := dShared.callSearch(context.Background(), mcp.Call{Args: searchArgsJSON}).Fit(utf8cap.Budget(8800))
	var srchDoc struct {
		Found    bool          `json:"found"`
		Returned int           `json:"returned"`
		Chunks   []store.Chunk `json:"chunks"`
	}
	if err := json.Unmarshal([]byte(srchPay.Text), &srchDoc); err != nil {
		t.Fatal(err)
	}
	if !srchDoc.Found || srchDoc.Returned != len(rules) {
		t.Fatalf("expected all %d chunks via bound workspace, got %+v (%s)", len(rules), srchDoc, srchPay.Text)
	}

	// Appending a new USER_INPUT invalidates the issued handle.
	f, err := os.OpenFile(txPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"type":"USER_INPUT","content":"禁止修改 log.txt"}` + "\n")
	_ = f.Close()
	stalePay := dShared.callSearch(context.Background(), mcp.Call{Args: searchArgsJSON}).Fit(utf8cap.Budget(8800))
	var staleDoc struct {
		Found bool `json:"found"`
	}
	_ = json.Unmarshal([]byte(stalePay.Text), &staleDoc)
	if staleDoc.Found {
		t.Fatalf("stale instruction handle must return found=false after transcript append: %s", stalePay.Text)
	}
}

func TestReadHistoryOccurrencesParallelMirrorAndVisibility(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "repo")
	brain := filepath.Join(base, "brain")
	sid := identity.ConvID("conv-rh-occ")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"east.md", "west.md", "south.md", "one.txt", "wide.txt", "lines.txt"} {
		if err := os.WriteFile(filepath.Join(ws, fn), []byte("placeholder"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	nativeCall := func(p string) map[string]any {
		return map[string]any{"name": "read_file", "args": map[string]any{"Path": p}}
	}
	nativeReply := func(stepIdx any, val, rng string) map[string]any {
		if rng == "" {
			rng = "Showing lines 1-1 of 1"
		}
		m := map[string]any{
			"type":       "GENERIC",
			"source":     "MODEL",
			"status":     "DONE",
			"created_at": "2026-12-15T19:52:03Z",
			"content":    "Created At: 2026-12-15T11:52:03-08:00\nCompleted At: 2026-12-15T11:52:04-08:00\n" + rng + "\n1: " + val,
		}
		if stepIdx != nil {
			m["step_index"] = stepIdx
		}
		return m
	}

	dbPath := filepath.Join(base, "ctx.db")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}

	// 1. Parallel Desktop native read receipts retain text without guessing filename, plus UTF-8 split term.
	longBody := strings.Repeat("a", 3192) + "MIDDENXX" + strings.Repeat("b", 880)
	longWide := strings.Repeat("甲", 1064) + "甲乙🍀新章" + strings.Repeat("乙", 100)
	lineBreak := strings.Repeat("a", 3190) + "END\nNEXT"
	parallelCalls := map[string]any{
		"type": "PLANNER_RESPONSE",
		"tool_calls": []any{
			nativeCall("east.md"), nativeCall("west.md"), nativeCall("south.md"),
		},
	}
	origReply := nativeReply(2, "rotation-policy 西港  6.40%🍀", "")
	partReply := nativeReply(3, "rotation-policy visible", "Partial read (lines 1-366 of 366). Showing bytes 0-46080 of 46384 in this line range, truncated at the 46080-byte limit.")
	rows := []map[string]any{
		parallelCalls,
		origReply,
		partReply,
		nativeReply(4, "rotation-policy 西港  6.40%🍀", ""),
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{nativeCall("one.txt")}},
		nativeReply(6, longBody, ""),
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{nativeCall("wide.txt")}},
		nativeReply(8, longWide, ""),
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{nativeCall("lines.txt")}},
		nativeReply(10, lineBreak, ""),
		{"type": "CHECKPOINT", "content": "compacted"},
	}
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)

	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	// Zero file content or paths persisted in read_history meta!
	rawMeta, ok := db.Q.GetReadHistoryMeta(string(sid))
	if !ok || strings.Contains(rawMeta, "rotation-policy") || strings.Contains(rawMeta, "east.md") || strings.Contains(rawMeta, "西港") {
		t.Fatalf("read_history meta missing or leaked content/paths: ok=%v meta=%s", ok, rawMeta)
	}

	searchQuery := func(q string) struct {
		TotalMatches int         `json:"totalMatches"`
		Hits         []store.Hit `json:"hits"`
	} {
		args, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{q}, "limit": 10})
		p := d.callSearch(context.Background(), mcp.Call{Args: args, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var out struct {
			TotalMatches int         `json:"totalMatches"`
			Hits         []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(p.Text), &out); err != nil {
			t.Fatalf("unmarshal search(%q): %v (%s)", q, err, p.Text)
		}
		return out
	}

	resRP := searchQuery("rotation-policy")
	if resRP.TotalMatches != 3 {
		t.Fatalf("expected 3 rotation-policy hits, got %d (%+v)", resRP.TotalMatches, resRP.Hits)
	}
	seenIDs := make(map[string]bool)
	for _, h := range resRP.Hits {
		seenIDs[h.SourceID] = true
		if !strings.Contains(h.Title, "file unconfirmed") || strings.Contains(h.Title, "east.md") {
			t.Fatalf("parallel receipt title must say file unconfirmed without guessing: %q", h.Title)
		}
		// Expand via ord
		expArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sourceId": h.SourceID, "ord": h.Ord})
		expPay := d.callSearch(context.Background(), mcp.Call{Args: expArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		if expPay.IsError || !strings.Contains(expPay.Text, `"found":true`) {
			t.Fatalf("expand read-history failed: %s", expPay.Text)
		}
	}
	if len(seenIDs) != 3 {
		t.Fatalf("expected 3 distinct sourceIds, got %d", len(seenIDs))
	}

	// UTF-8 split terms match without inventing matches across \n.
	for _, term := range []string{"MIDDENXX", "甲乙🍀新章"} {
		r := searchQuery(term)
		if r.TotalMatches != 1 || !strings.Contains(r.Hits[0].Snippet, term) {
			t.Fatalf("expected 1 UTF-8 split hit for %q, got %+v", term, r)
		}
	}
	if rCross := searchQuery("ENDNEXT"); rCross.TotalMatches != 0 {
		t.Fatalf("must not invent match across newline, got %+v", rCross)
	}

	// .antigravityignore blocks search and expansion on the parallel group immediately!
	if err := os.WriteFile(filepath.Join(ws, ".antigravityignore"), []byte("west.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if afterIgnore := searchQuery("rotation-policy"); afterIgnore.TotalMatches != 0 {
		t.Fatalf("ignored group member must hide all group hits, got %+v", afterIgnore)
	}
	firstHit := resRP.Hits[0]
	expIgnoredArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sourceId": firstHit.SourceID, "ord": 0})
	expIgnored := d.callSearch(context.Background(), mcp.Call{Args: expIgnoredArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if strings.Contains(expIgnored.Text, `"found":true`) {
		t.Fatalf("ignored group member must block ord expansion: %s", expIgnored.Text)
	}

	// 2. Clipped Desktop mirror yields to verified transcript_full.jsonl while keeping old handle.
	_ = os.Remove(filepath.Join(ws, ".antigravityignore"))
	sidMirror := identity.ConvID("conv-rh-mirror")
	logsMirror := filepath.Join(brain, string(sidMirror), ".system_generated", "logs")
	gap := "完整  detail 🍀"
	clip := fmt.Sprintf("\n<truncated %d bytes>\n", len(gap))
	valPrefix := "mirror-needle header "
	fullBody := nativeReply(9, valPrefix+gap+" suffix", "")
	briefBody := nativeReply(9, valPrefix+clip+" suffix", "")
	otherReply := nativeReply(10, "other reply", "")
	encodedArg, _ := json.Marshal(filepath.Join(ws, "east.md"))
	writeTranscriptJSONL(t, logsMirror, "transcript.jsonl", []map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{nativeCall(string(encodedArg))}},
		briefBody,
		otherReply,
		{"type": "CHECKPOINT", "content": "compacted"},
	})
	mResArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sidMirror)})
	d.callResume(context.Background(), mcp.Call{Args: mResArgs, Meta: mcp.Meta{ConversationID: string(sidMirror)}}).Fit(utf8cap.Budget(8800))
	sMirrorArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{"mirror-needle"}})
	origPay := d.callSearch(context.Background(), mcp.Call{Args: sMirrorArgs, Meta: mcp.Meta{ConversationID: string(sidMirror)}}).Fit(utf8cap.Budget(8800))
	var origRes struct {
		Hits []store.Hit `json:"hits"`
	}
	_ = json.Unmarshal([]byte(origPay.Text), &origRes)
	if len(origRes.Hits) != 1 {
		t.Fatalf("expected 1 brief hit, got %s", origPay.Text)
	}
	origID := origRes.Hits[0].SourceID

	writeTranscriptJSONL(t, logsMirror, "transcript_full.jsonl", []map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{nativeCall(filepath.Join(ws, "east.md"))}},
		fullBody,
		otherReply,
		{"type": "CHECKPOINT", "content": "compacted"},
	})
	d.callResume(context.Background(), mcp.Call{Args: mResArgs, Meta: mcp.Meta{ConversationID: string(sidMirror)}}).Fit(utf8cap.Budget(8800))
	fullPay := d.callSearch(context.Background(), mcp.Call{Args: sMirrorArgs, Meta: mcp.Meta{ConversationID: string(sidMirror)}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(fullPay.Text, gap) || !strings.Contains(fullPay.Text, `"totalMatches":1`) {
		t.Fatalf("expected full receipt to supersede clipped mirror (1 match with gap), got %s", fullPay.Text)
	}
	// Old handle remains expandable.
	oldExpArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sourceId": origID, "ord": 0})
	oldExp := d.callSearch(context.Background(), mcp.Call{Args: oldExpArgs, Meta: mcp.Meta{ConversationID: string(sidMirror)}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(oldExp.Text, `"found":true`) {
		t.Fatalf("expected old clipped handle to stay expandable: %s", oldExp.Text)
	}
	_ = time.Second
}

func TestReadHistorySourceIdOrdAcrossDBReopenAndWrongWorkspaceRejection(t *testing.T) {
	base := t.TempDir()
	wsA := filepath.Join(base, "wsA")
	wsB := filepath.Join(base, "wsB")
	brain := filepath.Join(base, "brain")
	sid := identity.ConvID("read-history-case3")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	if err := os.MkdirAll(wsA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsB, 0o755); err != nil {
		t.Fatal(err)
	}
	secretLine := "rotation-policy-case3-secret token=alpha-991"
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{
		{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []any{
				map[string]any{"id": "call-1", "name": "read_file", "args": map[string]any{"Path": "manual.txt"}},
			},
		},
		{
			"type":         "TOOL_RESULT",
			"tool_call_id": "call-1",
			"content":      secretLine,
		},
		{"type": "CHECKPOINT", "content": "# Resuming from a compaction"},
	})

	dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
	db1, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	d1 := Deps{
		Store:                    func() (*store.DB, error) { return db1, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: wsA},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}
	resArgs, _ := json.Marshal(map[string]any{"cwd": wsA, "sessionId": string(sid)})
	resPay := d1.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if resPay.IsError {
		_ = db1.Close()
		t.Fatalf("ctx_resume error: %s", resPay.Text)
	}
	srchArgs, _ := json.Marshal(map[string]any{"cwd": wsA, "queries": []string{"rotation-policy-case3-secret"}})
	srchPay := d1.callSearch(context.Background(), mcp.Call{Args: srchArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var srchDoc struct {
		Hits []store.Hit `json:"hits"`
	}
	if err := json.Unmarshal([]byte(srchPay.Text), &srchDoc); err != nil {
		_ = db1.Close()
		t.Fatal(err)
	}
	if len(srchDoc.Hits) != 1 || srchDoc.Hits[0].SourceID == "" {
		_ = db1.Close()
		t.Fatalf("expected 1 read-history hit, got %s", srchPay.Text)
	}
	hit := srchDoc.Hits[0]
	if err := db1.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen SQLite DB (simulating restart).
	db2, err := store.Open(dbPath, store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()

	// 1. Expand in original workspace wsA -> recovers original text.
	dA := Deps{
		Store:                    func() (*store.DB, error) { return db2, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: wsA},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}
	expArgsA, _ := json.Marshal(map[string]any{"cwd": wsA, "sourceId": hit.SourceID, "ord": hit.Ord})
	expPayA := dA.callSearch(context.Background(), mcp.Call{Args: expArgsA, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var expDocA struct {
		Found  bool          `json:"found"`
		Chunks []store.Chunk `json:"chunks"`
	}
	if err := json.Unmarshal([]byte(expPayA.Text), &expDocA); err != nil {
		t.Fatal(err)
	}
	if !expDocA.Found || len(expDocA.Chunks) == 0 || !strings.Contains(expDocA.Chunks[0].Body, secretLine) {
		t.Fatalf("expected sourceId+ord expansion in original workspace wsA after DB reopen, got %s", expPayA.Text)
	}

	// 2. Call ctx_search with the same sourceId+ord from a DIFFERENT workspace wsB -> refuses to leak text.
	dB := Deps{
		Store:                    func() (*store.DB, error) { return db2, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: wsB},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}
	expArgsB, _ := json.Marshal(map[string]any{"cwd": wsB, "sourceId": hit.SourceID, "ord": hit.Ord})
	expPayB := dB.callSearch(context.Background(), mcp.Call{Args: expArgsB, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var expDocB struct {
		Found  bool          `json:"found"`
		Chunks []store.Chunk `json:"chunks"`
	}
	_ = json.Unmarshal([]byte(expPayB.Text), &expDocB)
	if expDocB.Found || len(expDocB.Chunks) > 0 || strings.Contains(expPayB.Text, secretLine) {
		t.Fatalf("cross-workspace ctx_search with foreign cwd MUST reject/refuse to leak text, got %s", expPayB.Text)
	}
}

func TestReadHistorySecurityBoundariesAndNodeEnvelope(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	outside := filepath.Join(base, "outside")
	brain := filepath.Join(base, "brain")
	sid := identity.ConvID("conv-rh-sec-61ade75")
	convDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	for _, d := range []string{ws, outside, convDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("ignored.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("DOTENV_SECRET_TOKEN=xyz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "ignored.txt"), []byte("GITIGNORED_NEEDLE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "safe.go"), []byte("package main\n// SAFE_PRECOMPACT_NEEDLE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "post_compact.go"), []byte("package main\n// POST_COMPACT_NEEDLE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "outside.txt"), []byte("OUTSIDE_WS_NEEDLE\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	txPath := filepath.Join(convDir, "transcript.jsonl")
	lines := []string{
		`{"type":"PLANNER_RESPONSE","step_index":0,"tool_calls":[{"id":"c_env","name":"read_file","arguments":{"Path":".env"}}]}`,
		`{"type":"TOOL_RESULT","step_index":1,"tool_call_id":"c_env","content":"DOTENV_SECRET_TOKEN=xyz"}`,
		`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"id":"c_ign","name":"read_file","arguments":{"Path":"ignored.txt"}}]}`,
		`{"type":"TOOL_RESULT","step_index":3,"tool_call_id":"c_ign","content":"GITIGNORED_NEEDLE"}`,
		`{"type":"PLANNER_RESPONSE","step_index":4,"tool_calls":[{"id":"c_out","name":"read_file","arguments":{"Path":"` + filepath.ToSlash(filepath.Join(outside, "outside.txt")) + `"}}]}`,
		`{"type":"TOOL_RESULT","step_index":5,"tool_call_id":"c_out","content":"OUTSIDE_WS_NEEDLE"}`,
		`{"type":"PLANNER_RESPONSE","step_index":6,"tool_calls":[{"id":"c_err","name":"read_file","arguments":{"Path":"missing.go"}}]}`,
		`{"type":"TOOL_RESULT","step_index":7,"tool_call_id":"c_err","is_error":true,"content":"ENOENT: no such file MISSING_ERR_NEEDLE"}`,
		`{"type":"PLANNER_RESPONSE","step_index":8,"tool_calls":[{"id":"c_safe","name":"read_file","arguments":{"Path":"safe.go"}}]}`,
		`{"type":"TOOL_RESULT","step_index":9,"tool_call_id":"c_safe","content":"package main\n// SAFE_PRECOMPACT_NEEDLE\n"}`,
		`{"type":"CHECKPOINT","step_index":10,"compacted":true,"created_at":"2026-01-01T00:05:00Z","content":"compacted"}`,
		`{"type":"PLANNER_RESPONSE","step_index":11,"tool_calls":[{"id":"c_post","name":"read_file","arguments":{"Path":"post_compact.go"}}]}`,
		`{"type":"TOOL_RESULT","step_index":12,"tool_call_id":"c_post","content":"package main\n// POST_COMPACT_NEEDLE\n"}`,
	}
	if err := os.WriteFile(txPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := pathutil.Abs(filepath.Join(base, "context.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}

	// Safe pre-compaction read is indexed by ctx_resume and searchable.
	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	safeArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{"SAFE_PRECOMPACT_NEEDLE"}})
	safePay := d.callSearch(context.Background(), mcp.Call{Args: safeArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(safePay.Text, "SAFE_PRECOMPACT_NEEDLE") {
		t.Fatalf("expected SAFE_PRECOMPACT_NEEDLE to be searchable, got %s", safePay.Text)
	}

	// Verify read_history:<convID> is stored in Node timed-meta envelope {"v":"<json>","ts":...}.
	rawMeta, ok := db.Q.GetReadHistoryMeta(string(sid))
	if !ok {
		t.Fatal("expected read_history meta to be persisted")
	}
	var rhEnv struct {
		V  string `json:"v"`
		Ts int64  `json:"ts"`
	}
	if err := json.Unmarshal([]byte(rawMeta), &rhEnv); err != nil || rhEnv.V == "" || rhEnv.Ts <= 0 {
		t.Fatalf("expected Node-compatible timed-meta envelope for read_history, got %q", rawMeta)
	}

	// All forbidden/error/post-compaction needles MUST be blocked (no RecoverReadHistory fallback leak).
	for _, needle := range []string{"DOTENV_SECRET_TOKEN", "GITIGNORED_NEEDLE", "OUTSIDE_WS_NEEDLE", "MISSING_ERR_NEEDLE", "POST_COMPACT_NEEDLE"} {
		args, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{needle}})
		pay := d.callSearch(context.Background(), mcp.Call{Args: args, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var searchRes struct {
			TotalMatches int         `json:"totalMatches"`
			Hits         []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(pay.Text), &searchRes); err != nil {
			t.Fatalf("unmarshal search result for %q: %v (%s)", needle, err, pay.Text)
		}
		if searchRes.TotalMatches != 0 || len(searchRes.Hits) != 0 {
			t.Fatalf("forbidden/post-compaction needle %q leaked via ctx_search: %s", needle, pay.Text)
		}
	}
}

func TestValidReadContainingErrorSubstringsRoundTrips(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	sid := identity.ConvID("conv-enoent-source")
	convDir := filepath.Join(brain, string(sid))
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(convDir, 0o755); err != nil {
		t.Fatal(err)
	}

	validBody := "const msg = \"ENOENT: no such file\";\nconst marker = \"VALID_MARKER_ENOENT_TEST\";\n"
	if err := os.WriteFile(filepath.Join(ws, "err_const.js"), []byte(validBody), 0o644); err != nil {
		t.Fatal(err)
	}

	lines := []string{
		`{"type":"PLANNER_RESPONSE","step_index":0,"tool_calls":[{"id":"r_ok","name":"read_file","arguments":{"Path":"err_const.js"}}]}`,
		`{"type":"TOOL_RESULT","step_index":1,"tool_call_id":"r_ok","content":"const msg = \"ENOENT: no such file\";\nconst marker = \"VALID_MARKER_ENOENT_TEST\";\n"}`,
		`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"id":"r_miss","name":"read_file","arguments":{"Path":"missing.js"}}]}`,
		`{"type":"TOOL_RESULT","step_index":3,"tool_call_id":"r_miss","content":"ENOENT: no such file or directory, open 'missing.js' MISSING_FILE_ERROR_MARKER"}`,
		`{"type":"CHECKPOINT","step_index":4,"compacted":true,"created_at":"2026-12-09T02:00:00Z","content":"compacted"}`,
	}
	if err := os.WriteFile(filepath.Join(convDir, "transcript.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := pathutil.Abs(filepath.Join(base, "context.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}

	// Index pre-compaction reads via ctx_resume, then search for valid marker.
	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	searchArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{"VALID_MARKER_ENOENT_TEST"}})
	searchPay := d.callSearch(context.Background(), mcp.Call{Args: searchArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var searchRes struct {
		TotalMatches int         `json:"totalMatches"`
		Hits         []store.Hit `json:"hits"`
	}
	if err := json.Unmarshal([]byte(searchPay.Text), &searchRes); err != nil {
		t.Fatalf("unmarshal search result: %v (%s)", err, searchPay.Text)
	}
	if searchRes.TotalMatches != 1 || len(searchRes.Hits) != 1 {
		t.Fatalf("expected 1 hit for VALID_MARKER_ENOENT_TEST, got %s", searchPay.Text)
	}
	hit := searchRes.Hits[0]

	// Missing file error must NOT be indexed/returned.
	missArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{"MISSING_FILE_ERROR_MARKER"}})
	missPay := d.callSearch(context.Background(), mcp.Call{Args: missArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var missRes struct {
		TotalMatches int         `json:"totalMatches"`
		Hits         []store.Hit `json:"hits"`
	}
	if err := json.Unmarshal([]byte(missPay.Text), &missRes); err != nil {
		t.Fatal(err)
	}
	if missRes.TotalMatches != 0 || len(missRes.Hits) != 0 {
		t.Fatalf("missing file read must NOT be indexed, got %s", missPay.Text)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen DB from disk and expand via sourceId and ord.
	db2, err := store.Open(dbPath, store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	d2 := Deps{
		Store:                    func() (*store.DB, error) { return db2, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}
	expandArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sourceId": hit.SourceID, "ord": hit.Ord})
	expandPay := d2.callSearch(context.Background(), mcp.Call{Args: expandArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(expandPay.Text, `const msg = \"ENOENT: no such file\"`) && !strings.Contains(expandPay.Text, `ENOENT: no such file`) {
		t.Fatalf("expected expanded content to contain ENOENT string, got %s", expandPay.Text)
	}
	if !strings.Contains(expandPay.Text, "VALID_MARKER_ENOENT_TEST") {
		t.Fatalf("expected expanded content to contain VALID_MARKER_ENOENT_TEST, got %s", expandPay.Text)
	}
}

func TestDeliveredSubagentReportsRecoveryAndIsolation(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws-main")
	otherWs := filepath.Join(base, "ws-other")
	brain := filepath.Join(base, "brain")
	sid := identity.ConvID("conv-subagent-reports")
	convDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(otherWs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(convDir, 0o755); err != nil {
		t.Fatal(err)
	}

	otherWsJSON, _ := json.Marshal(otherWs)
	wsJSON, _ := json.Marshal(ws)
	lines := []string{
		// Child 1: direct summary in tool result.
		fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":0,"cwd":%s,"tool_calls":[{"id":"sub1","name":"invoke_subagent","arguments":{"TypeName":"research","Role":"Alpha"}}]}`, wsJSON),
		fmt.Sprintf(`{"type":"TOOL_RESULT","step_index":1,"cwd":%s,"tool_call_id":"sub1","tool_name":"invoke_subagent","content":"Child child-1 finished: RETURNALPHA","tool_result":{"conversationId":"child-1","summary":"RETURNALPHA"}}`, wsJSON),
		// Child 2: returns only conversationId, delivered later via host SYSTEM_MESSAGE.
		fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":2,"cwd":%s,"tool_calls":[{"id":"sub2","name":"invoke_subagent","arguments":{"TypeName":"research","Role":"Beta"}}]}`, wsJSON),
		fmt.Sprintf(`{"type":"TOOL_RESULT","step_index":3,"cwd":%s,"tool_call_id":"sub2","tool_name":"invoke_subagent","content":"Launched child-2","tool_result":{"conversationId":"child-2"}}`, wsJSON),
		fmt.Sprintf(`{"type":"SYSTEM_MESSAGE","step_index":4,"cwd":%s,"source":"SYSTEM","content":"[Message] timestamp=2026-12-09T01:00:00Z sender=child-2 content=DELIVERYBETA"}`, wsJSON),
		// Negative 1: Unknown sender (no paired invoke_subagent).
		fmt.Sprintf(`{"type":"SYSTEM_MESSAGE","step_index":5,"cwd":%s,"source":"SYSTEM","content":"[Message] timestamp=2026-12-09T01:01:00Z sender=unknown-999 content=SPOOFED_TEXT"}`, wsJSON),
		// Negative 2: Undelivered text (summary not rendered in content and no host SYSTEM_MESSAGE).
		fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":6,"cwd":%s,"tool_calls":[{"id":"sub3","name":"invoke_subagent","arguments":{"TypeName":"research","Role":"Gamma"}}]}`, wsJSON),
		fmt.Sprintf(`{"type":"TOOL_RESULT","step_index":7,"cwd":%s,"tool_call_id":"sub3","tool_name":"invoke_subagent","content":"Launched child-3","tool_result":{"conversationId":"child-3","summary":"UNDELIVERED_TEXT"}}`, wsJSON),
		// Negative 3: Cross-workspace report.
		fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":8,"cwd":%s,"tool_calls":[{"id":"sub_other","name":"invoke_subagent","arguments":{"TypeName":"research","Role":"Other"}}]}`, otherWsJSON),
		fmt.Sprintf(`{"type":"TOOL_RESULT","step_index":9,"cwd":%s,"tool_call_id":"sub_other","tool_name":"invoke_subagent","content":"OTHER_WORKSPACE_REPORT","tool_result":{"conversationId":"child-other","summary":"OTHER_WORKSPACE_REPORT"}}`, otherWsJSON),
		// Compaction boundary.
		`{"type":"CHECKPOINT","step_index":10,"compacted":true,"created_at":"2026-12-09T02:00:00Z","content":"compacted"}`,
	}
	if err := os.WriteFile(filepath.Join(convDir, "transcript.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := pathutil.Abs(filepath.Join(base, "subagent.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}

	// ctx_resume must surface readHistoryHint.
	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	resPay := d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if resPay.IsError || !strings.Contains(resPay.Text, "delivered subagent reports") {
		t.Fatalf("expected ctx_resume to advertise delivered subagent reports, got isErr=%v text=%s", resPay.IsError, resPay.Text)
	}

	// Both RETURNALPHA and DELIVERYBETA must be found ONCE each.
	hitsByNeedle := make(map[string]store.Hit)
	for _, needle := range []string{"RETURNALPHA", "DELIVERYBETA"} {
		sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{needle}})
		sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var sr struct {
			TotalMatches int         `json:"totalMatches"`
			Hits         []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
			t.Fatalf("unmarshal search for %s: %v (%s)", needle, err, sPay.Text)
		}
		if sr.TotalMatches != 1 || len(sr.Hits) != 1 {
			t.Fatalf("expected exactly 1 hit for %s (no duplicates), got %s", needle, sPay.Text)
		}
		hitsByNeedle[needle] = sr.Hits[0]
	}

	// Negative cases MUST be rejected.
	for _, bad := range []string{"SPOOFED_TEXT", "UNDELIVERED_TEXT", "OTHER_WORKSPACE_REPORT"} {
		sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{bad}})
		sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var sr struct {
			TotalMatches int         `json:"totalMatches"`
			Hits         []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
			t.Fatal(err)
		}
		if sr.TotalMatches != 0 || len(sr.Hits) != 0 {
			t.Fatalf("forbidden/unscoped needle %q must be rejected, got %s", bad, sPay.Text)
		}
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen DB from disk and expand BOTH handles via sourceId and ord.
	db2, err := store.Open(dbPath, store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	d2 := Deps{
		Store:                    func() (*store.DB, error) { return db2, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}
	for _, needle := range []string{"RETURNALPHA", "DELIVERYBETA"} {
		hit := hitsByNeedle[needle]
		eArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sourceId": hit.SourceID, "ord": hit.Ord})
		ePay := d2.callSearch(context.Background(), mcp.Call{Args: eArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var win store.ChunkWindowResult
		if err := json.Unmarshal([]byte(ePay.Text), &win); err != nil {
			t.Fatalf("unmarshal expand for %s: %v (%s)", needle, err, ePay.Text)
		}
		if win.Kind != "subagent_report" || len(win.Chunks) == 0 || !strings.Contains(win.Chunks[0].Body, needle) {
			t.Fatalf("expected expanded subagent_report containing %s, got %+v", needle, win)
		}
	}
}

func TestMalformedTranscriptResumeAndSearchKeepIntactRestrictions(t *testing.T) {
	base := t.TempDir()
	wsDir := filepath.Join(base, "project")
	brain := filepath.Join(base, "brain")
	sid := identity.ConvID("conv-malformed-resume")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := strings.Join([]string{
		`{"step_index":1,"type":"USER_INPUT","content":"禁止修改 a.ts。"}`,
		`{"type":"GENERIC","content":"unfinished`,
		`{"step_index":3,"type":"USER_INPUT","content":"禁止修改 b.ts。"}`,
		`{"step_index":4,"type":"CHECKPOINT","compacted":true}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logsDir, "transcript.jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(base, "state.sqlite")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: base, CwdDir: wsDir},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
		issuedInstructions:       newIssuedInstructionCache(),
	}

	resumeArgsJSON, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": string(sid)})
	resPay := d.callResume(context.Background(), mcp.Call{
		Args: resumeArgsJSON,
		Meta: mcp.Meta{ConversationID: string(sid)},
	}).Fit(utf8cap.Budget(8800))
	if resPay.IsError {
		t.Fatalf("ctx_resume error: %s", resPay.Text)
	}
	var resumeDoc struct {
		UserConstraints        []string `json:"userConstraints"`
		UserConstraintCount    int      `json:"userConstraintCount"`
		UserConstraintsOmitted bool     `json:"userConstraintsOmitted"`
		UserConstraintLookup   struct {
			SourceID  string `json:"sourceId"`
			Ord       int    `json:"ord"`
			SessionID string `json:"sessionId"`
			Hint      string `json:"hint"`
		} `json:"userConstraintLookup"`
	}
	if err := json.Unmarshal([]byte(resPay.Text), &resumeDoc); err != nil {
		t.Fatalf("unmarshal ctx_resume: %v (%s)", err, resPay.Text)
	}
	if resumeDoc.UserConstraintCount != 2 || !resumeDoc.UserConstraintsOmitted {
		t.Fatalf("expected userConstraintCount=2 and userConstraintsOmitted=true, got %s", resPay.Text)
	}
	joined := strings.Join(resumeDoc.UserConstraints, "\n")
	if !strings.Contains(joined, "禁止修改 a.ts") || !strings.Contains(joined, "禁止修改 b.ts") {
		t.Fatalf("expected both restrictions in ctx_resume, got %+v", resumeDoc.UserConstraints)
	}
	if !strings.Contains(resumeDoc.UserConstraintLookup.Hint, "Evidence is incomplete") {
		t.Fatalf("expected incomplete-evidence hint, got %q", resumeDoc.UserConstraintLookup.Hint)
	}

	searchArgsJSON, _ := json.Marshal(map[string]any{
		"cwd":           wsDir,
		"sessionId":     resumeDoc.UserConstraintLookup.SessionID,
		"sourceId":      resumeDoc.UserConstraintLookup.SourceID,
		"ord":           0,
		"contextChunks": 2,
	})
	srchPay := d.callSearch(context.Background(), mcp.Call{
		Args: searchArgsJSON,
		Meta: mcp.Meta{ConversationID: string(sid)},
	}).Fit(utf8cap.Budget(8800))
	var srchDoc struct {
		Found    bool          `json:"found"`
		Returned int           `json:"returned"`
		Chunks   []store.Chunk `json:"chunks"`
	}
	if err := json.Unmarshal([]byte(srchPay.Text), &srchDoc); err != nil {
		t.Fatalf("unmarshal ctx_search: %v (%s)", err, srchPay.Text)
	}
	if !srchDoc.Found || srchDoc.Returned != 2 {
		t.Fatalf("expected found=true and 2 chunks, got %s", srchPay.Text)
	}
	var chunkText strings.Builder
	for _, ch := range srchDoc.Chunks {
		chunkText.WriteString(ch.Body)
		chunkText.WriteByte('\n')
	}
	if !strings.Contains(chunkText.String(), "禁止修改 a.ts") || !strings.Contains(chunkText.String(), "禁止修改 b.ts") {
		t.Fatalf("expected both restrictions in ctx_search chunks, got %q", chunkText.String())
	}
}
