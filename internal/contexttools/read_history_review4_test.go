package contexttools

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

type rhReview4Env struct {
	t      *testing.T
	base   string
	ws     string
	brain  string
	db     *store.DB
	deps   Deps
	convID identity.ConvID
}

func newRHReview4Env(t *testing.T, name string) *rhReview4Env {
	t.Helper()
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	convID := identity.ConvID("conv-" + name)
	logsDir := filepath.Join(brain, string(convID), ".system_generated", "logs")
	for _, d := range []string{ws, logsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dbPath := filepath.Join(base, "context.db")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &rhReview4Env{
		t:      t,
		base:   base,
		ws:     ws,
		brain:  brain,
		db:     db,
		convID: convID,
		deps: Deps{
			Store: func() (*store.DB, error) { return db, nil },
			Env: &config.MapEnv{
				Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
				HomeDir: base,
				CwdDir:  ws,
			},
			BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
			DisableDefaultBrainRoots: true,
			issuedInstructions:       newIssuedInstructionCache(),
		},
	}
}

func (e *rhReview4Env) writeTranscript(rows []map[string]any) string {
	e.t.Helper()
	p := filepath.Join(e.brain, string(e.convID), ".system_generated", "logs", "transcript.jsonl")
	var sb strings.Builder
	for i, r := range rows {
		cp := make(map[string]any, len(r)+2)
		for k, v := range r {
			cp[k] = v
		}
		if _, ok := cp["step_index"]; !ok {
			cp["step_index"] = i + 1
		}
		if _, ok := cp["created_at"]; !ok {
			cp["created_at"] = "2026-12-10T01:00:00Z"
		}
		b, err := json.Marshal(cp)
		if err != nil {
			e.t.Fatal(err)
		}
		sb.Write(b)
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(p, []byte(sb.String()), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *rhReview4Env) search(queries []string) map[string]any {
	e.t.Helper()
	args, _ := json.Marshal(map[string]any{
		"cwd":       e.ws,
		"sessionId": string(e.convID),
		"scope":     "session",
		"queries":   queries,
	})
	pay := e.deps.callSearch(context.Background(), mcp.Call{
		Args: args,
		Meta: mcp.Meta{ConversationID: string(e.convID)},
	}).Fit(utf8cap.Budget(8800))
	if pay.IsError {
		e.t.Fatalf("ctx_search error: %s", pay.Text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(pay.Text), &out); err != nil {
		e.t.Fatalf("unmarshal search: %v (%s)", err, pay.Text)
	}
	return out
}

func (e *rhReview4Env) expand(sourceID string, ord int) map[string]any {
	e.t.Helper()
	args, _ := json.Marshal(map[string]any{
		"cwd":       e.ws,
		"sessionId": string(e.convID),
		"sourceId":  sourceID,
		"ord":       ord,
	})
	pay := e.deps.callSearch(context.Background(), mcp.Call{
		Args: args,
		Meta: mcp.Meta{ConversationID: string(e.convID)},
	}).Fit(utf8cap.Budget(8800))
	if pay.IsError {
		e.t.Fatalf("ctx_search expand error: %s", pay.Text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(pay.Text), &out); err != nil {
		e.t.Fatalf("unmarshal expand: %v (%s)", err, pay.Text)
	}
	return out
}

func (e *rhReview4Env) mustFindAndExpand(marker string) string {
	e.t.Helper()
	res := e.search([]string{marker})
	hits, _ := res["hits"].([]any)
	if len(hits) != 1 {
		e.t.Fatalf("marker %q: expected 1 hit, got %v", marker, res)
	}
	h := hits[0].(map[string]any)
	sid := h["sourceId"].(string)
	ord := int(h["ord"].(float64))
	exp := e.expand(sid, ord)
	b, _ := json.Marshal(exp)
	if found, _ := exp["found"].(bool); !found || !strings.Contains(string(b), marker) {
		e.t.Fatalf("marker %q: expand failed: %s", marker, string(b))
	}
	return sid
}

func (e *rhReview4Env) mustNotFind(marker string) {
	e.t.Helper()
	res := e.search([]string{marker})
	if total, _ := res["totalMatches"].(float64); total != 0 {
		e.t.Fatalf("marker %q: expected 0 hits, got %v", marker, res)
	}
}

func TestReadHistoryReview4DuplicateToolResultAndReusedID(t *testing.T) {
	env := newRHReview4Env(t, "p3a")
	aPath := filepath.Join(env.ws, "a.txt")
	bPath := filepath.Join(env.ws, "b.txt")
	_ = os.WriteFile(aPath, []byte("CURRENT_A\n"), 0o644)
	_ = os.WriteFile(bPath, []byte("CURRENT_B\n"), 0o644)

	env.writeTranscript([]map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "a", "name": "read_file", "args": map[string]any{"Path": aPath}},
			map[string]any{"id": "b", "name": "read_file", "args": map[string]any{"Path": bPath}},
		}},
		{"type": "TOOL_RESULT", "tool_call_id": "a", "status": "DONE", "content": "OLD_A77"},
		{"type": "TOOL_RESULT", "tool_call_id": "a", "status": "DONE", "content": "OLD_A77"},
		{"type": "TOOL_RESULT", "tool_call_id": "b", "status": "DONE", "content": "OLD_B98"},
		{"type": "CHECKPOINT", "compacted": true},
	})
	if !prepareReadHistory(env.db, env.convID, env.ws, env.deps.BrainRoots, false) {
		t.Fatal("prepareReadHistory returned false")
	}
	env.mustFindAndExpand("OLD_A77")
	env.mustFindAndExpand("OLD_B98")

	calls := []map[string]any{
		{"id": "dup", "name": "read_file"},
		{"id": "dup", "name": "read_file"},
		{"id": "uniq", "name": "read_file"},
	}
	if _, unique, exists := rhUniqueCallIndex(calls, "dup"); !exists || unique {
		t.Fatalf("expected dup to exist and be non-unique, got unique=%v exists=%v", unique, exists)
	}
	if idx, unique, exists := rhUniqueCallIndex(calls, "uniq"); !exists || !unique || idx != 2 {
		t.Fatalf("expected uniq at 2 unique=true exists=true, got idx=%d unique=%v exists=%v", idx, unique, exists)
	}
	if _, unique, exists := rhUniqueCallIndex(calls, "missing"); exists || unique {
		t.Fatalf("expected missing not to exist, got unique=%v exists=%v", unique, exists)
	}

	b := &rhBatch{
		calls:   calls,
		pending: map[int]bool{1: true, 2: true},
	}
	if _, matched, clear := rhMatchReply(b, map[string]any{"tool_call_id": "dup"}, env.ws); matched || clear {
		t.Fatalf("expected reused ID to be ignored without clearing batch, got matched=%v clear=%v", matched, clear)
	}
	if idx, matched, clear := rhMatchReply(b, map[string]any{"tool_call_id": "uniq"}, env.ws); !matched || clear || idx != 2 {
		t.Fatalf("expected uniq call to match at 2, got idx=%d matched=%v clear=%v", idx, matched, clear)
	}
	if _, matched, clear := rhMatchReply(b, map[string]any{"tool_call_id": "unknown"}, env.ws); matched || !clear {
		t.Fatalf("expected unknown ID to clear batch, got matched=%v clear=%v", matched, clear)
	}
}

func TestReadHistoryReview4InterleavedChildNotificationAndNegativeControls(t *testing.T) {
	env := newRHReview4Env(t, "p3b")
	aPath := filepath.Join(env.ws, "a.txt")
	bPath := filepath.Join(env.ws, "b.txt")
	_ = os.WriteFile(aPath, []byte("CURRENT_A\n"), 0o644)
	_ = os.WriteFile(bPath, []byte("CURRENT_B\n"), 0o644)

	env.writeTranscript([]map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "spawn1", "name": "invoke_subagent", "args": map[string]any{"Prompt": "work"}},
		}},
		{"type": "TOOL_RESULT", "tool_call_id": "spawn1", "status": "DONE", "content": "Started", "tool_result": map[string]any{"conversationId": "child-host"}},
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "a", "name": "read_file", "args": map[string]any{"Path": aPath}},
			map[string]any{"id": "b", "name": "read_file", "args": map[string]any{"Path": bPath}},
		}},
		{"type": "TOOL_RESULT", "tool_call_id": "a", "status": "DONE", "content": "OLD_A77"},
		{"type": "SYSTEM_MESSAGE", "source": "SYSTEM", "content": "[Message] timestamp=2026-12-10T01:00:01Z sender=child-host priority=MESSAGE_PRIORITY_HIGH content=PROGRESSZZ"},
		{"type": "TOOL_RESULT", "status": "DONE", "content": "ANON_MUST_IGNORE"},
		{"type": "TOOL_RESULT", "tool_call_id": "b", "status": "DONE", "content": "OLD_B98"},
		{"type": "CHECKPOINT", "compacted": true},
	})
	if !prepareReadHistory(env.db, env.convID, env.ws, env.deps.BrainRoots, false) {
		t.Fatal("prepareReadHistory returned false")
	}
	env.mustFindAndExpand("PROGRESSZZ")
	env.mustFindAndExpand("OLD_A77")
	env.mustFindAndExpand("OLD_B98")
	env.mustNotFind("ANON_MUST_IGNORE")

	neg := newRHReview4Env(t, "p3b_neg")
	nbPath := filepath.Join(neg.ws, "b.txt")
	_ = os.WriteFile(nbPath, []byte("CURRENT_B\n"), 0o644)
	neg.writeTranscript([]map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "b", "name": "read_file", "args": map[string]any{"Path": nbPath}},
		}},
		{"type": "SYSTEM_MESSAGE", "source": "SYSTEM", "content": "[Message] timestamp=2026-12-10T01:00:01Z sender=unlaunched-spoof content=SPOOFED_999"},
		{"type": "TOOL_RESULT", "tool_call_id": "b", "status": "DONE", "content": "SHOULD_NOT_BRIDGE_B"},
		{"type": "CHECKPOINT", "compacted": true},
	})
	prepareReadHistory(neg.db, neg.convID, neg.ws, neg.deps.BrainRoots, false)
	neg.mustNotFind("SPOOFED_999")
	neg.mustNotFind("SHOULD_NOT_BRIDGE_B")
}

func TestReadHistoryReview4TokenDropWithoutCheckpoint(t *testing.T) {
	env := newRHReview4Env(t, "p5a")
	bPath := filepath.Join(env.ws, "b.txt")
	_ = os.WriteFile(bPath, []byte("DISK_B\n"), 0o644)
	env.writeTranscript([]map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "b", "name": "read_file", "args": map[string]any{"Path": bPath}},
		}},
		{"type": "TOOL_RESULT", "tool_call_id": "b", "status": "DONE", "content": "OLD_B98"},
		{"type": "PLANNER_RESPONSE", "model": "gemini-4-neon", "input_tokens": 155000, "cache_read_tokens": 70000, "output_tokens": 90},
		{"type": "PLANNER_RESPONSE", "model": "gemini-4-neon", "input_tokens": 4500, "cache_read_tokens": 80, "output_tokens": 90},
	})
	if !prepareReadHistory(env.db, env.convID, env.ws, env.deps.BrainRoots, false) {
		t.Fatal("prepareReadHistory returned false for token-drop compaction")
	}
	env.mustFindAndExpand("OLD_B98")

	diffModel := newRHReview4Env(t, "p5a_model_switch")
	dmPath := filepath.Join(diffModel.ws, "b.txt")
	_ = os.WriteFile(dmPath, []byte("DISK_B\n"), 0o644)
	diffModel.writeTranscript([]map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "b", "name": "read_file", "args": map[string]any{"Path": dmPath}},
		}},
		{"type": "TOOL_RESULT", "tool_call_id": "b", "status": "DONE", "content": "NO_COMPACT_CROSS_MODEL"},
		{"type": "PLANNER_RESPONSE", "model": "gemini-4-neon", "input_tokens": 155000, "cache_read_tokens": 70000, "output_tokens": 90},
		{"type": "PLANNER_RESPONSE", "model": "claude-sonnet-4", "input_tokens": 4500, "cache_read_tokens": 80, "output_tokens": 90},
	})
	if prepareReadHistory(diffModel.db, diffModel.convID, diffModel.ws, diffModel.deps.BrainRoots, false) {
		t.Fatal("cross-model token drop must not trigger compaction boundary")
	}
}

func TestReadHistoryReview4MultiNotificationAndConflictInvalidation(t *testing.T) {
	env := newRHReview4Env(t, "p5b")
	env.writeTranscript([]map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "sp", "name": "invoke_subagent", "args": map[string]any{"Prompt": "two msgs"}},
		}},
		{"type": "TOOL_RESULT", "tool_call_id": "sp", "status": "DONE", "content": "Started", "tool_result": map[string]any{"conversationId": "child-multi"}},
		{"type": "SYSTEM_MESSAGE", "source": "SYSTEM", "content": "[Message] timestamp=2026-12-10T01:00:01Z sender=child-multi content=PROGRESS_ALPHA_11"},
		{"type": "SYSTEM_MESSAGE", "source": "SYSTEM", "content": "[Message] timestamp=2026-12-10T01:00:05Z sender=child-multi content=FINAL_BETA_22"},
		{"type": "CHECKPOINT", "compacted": true},
	})
	if !prepareReadHistory(env.db, env.convID, env.ws, env.deps.BrainRoots, false) {
		t.Fatal("prepareReadHistory returned false")
	}
	env.mustFindAndExpand("PROGRESS_ALPHA_11")
	env.mustFindAndExpand("FINAL_BETA_22")

	conflict := newRHReview4Env(t, "p5b_conflict")
	conflict.writeTranscript([]map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "sp1", "name": "invoke_subagent", "args": map[string]any{"Prompt": "one"}},
		}},
		{"type": "TOOL_RESULT", "tool_call_id": "sp1", "status": "DONE", "content": "Started", "tool_result": map[string]any{"conversationId": "child-dup"}},
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "sp2", "name": "invoke_subagent", "args": map[string]any{"Prompt": "two"}},
		}},
		{"type": "TOOL_RESULT", "tool_call_id": "sp2", "status": "DONE", "content": "Started", "tool_result": map[string]any{"conversationId": "child-dup"}},
		{"type": "SYSTEM_MESSAGE", "source": "SYSTEM", "content": "[Message] timestamp=2026-12-10T01:00:09Z sender=child-dup content=AMBIGUOUS_CHILD_MSG"},
		{"type": "CHECKPOINT", "compacted": true},
	})
	prepareReadHistory(conflict.db, conflict.convID, conflict.ws, conflict.deps.BrainRoots, false)
	conflict.mustNotFind("AMBIGUOUS_CHILD_MSG")
}

func TestReadHistoryReview4ExplicitSuccessPrefixHeuristic(t *testing.T) {
	env := newRHReview4Env(t, "p5c")
	faq := filepath.Join(env.ws, "faq.md")
	missing := filepath.Join(env.ws, "missing.md")
	errTxt := filepath.Join(env.ws, "err.txt")
	_ = os.WriteFile(faq, []byte("DISK_FAQ\n"), 0o644)
	_ = os.WriteFile(missing, []byte("DISK_MISSING\n"), 0o644)
	_ = os.WriteFile(errTxt, []byte("DISK_ERR\n"), 0o644)

	env.writeTranscript([]map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "r1", "name": "read_file", "args": map[string]any{"Path": faq}},
			map[string]any{"id": "r2", "name": "read_file", "args": map[string]any{"Path": missing}},
			map[string]any{"id": "r3", "name": "read_file", "args": map[string]any{"Path": errTxt}},
		}},
		{"type": "TOOL_RESULT", "tool_call_id": "r1", "status": "DONE", "success": true, "content": "File not found examples\nMARKER242"},
		{"type": "TOOL_RESULT", "tool_call_id": "r2", "status": "ERROR", "success": false, "content": "File not found: missing.md\nSHOULD_DROP_242"},
		{"type": "TOOL_RESULT", "tool_call_id": "r3", "status": "DONE", "content": "ENOENT: no such file\nSHOULD_DROP_ENOENT"},
		{"type": "CHECKPOINT", "compacted": true},
	})
	if !prepareReadHistory(env.db, env.convID, env.ws, env.deps.BrainRoots, false) {
		t.Fatal("prepareReadHistory returned false")
	}
	env.mustFindAndExpand("MARKER242")
	env.mustNotFind("SHOULD_DROP_242")
	env.mustNotFind("SHOULD_DROP_ENOENT")
}

func TestReadHistoryReview4EncodingHeaderFastPathAndNodeHandleParity(t *testing.T) {
	env := newRHReview4Env(t, "p5d")
	alpha := filepath.Join(env.ws, "alpha.txt")
	_ = os.WriteFile(alpha, []byte("CURRENT_ALPHA\n"), 0o644)

	var fileURI string
	if runtime.GOOS == "windows" {
		fileURI = "file:///" + url.PathEscape(strings.ReplaceAll(alpha, "\\", "/"))
		fileURI = strings.ReplaceAll(fileURI, "%2F", "/")
		fileURI = strings.ReplaceAll(fileURI, "%3A", ":")
	} else {
		fileURI = "file://" + alpha
	}
	if got, ok := rhFastPath(fileURI); !ok || filepath.Clean(got) != filepath.Clean(alpha) {
		t.Fatalf("rhFastPath(%q) = (%q, %v), want %q", fileURI, got, ok, alpha)
	}
	if _, ok := rhFastPath("file://%zz"); ok {
		t.Fatal("expected malformed file URL to be rejected")
	}

	sliceBody := "## Slice: alpha.txt (1 lines) [encoding: utf-16le, read-only]\n--- L1-L1 (of 1) ---\n1: ORIGINALMARK509"
	env.writeTranscript([]map[string]any{
		{"type": "PLANNER_RESPONSE", "tool_calls": []any{
			map[string]any{"id": "rs1", "name": "read_slices", "args": map[string]any{"cwd": env.ws, "lineRanges": []any{"alpha.txt:1-1"}}},
			map[string]any{"id": "sub1", "name": "invoke_subagent", "args": map[string]any{"Prompt": "inspect"}},
		}},
		{"type": "TOOL_RESULT", "tool_call_id": "rs1", "status": "DONE", "content": sliceBody},
		{
			"type":         "TOOL_RESULT",
			"tool_call_id": "sub1",
			"status":       "DONE",
			"content":      "Child finished: DUALREPORT_808",
			"tool_result":  map[string]any{"conversationId": "child-dual", "summary": "Child finished: DUALREPORT_808"},
		},
		{"type": "CHECKPOINT", "compacted": true},
	})
	if !prepareReadHistory(env.db, env.convID, env.ws, env.deps.BrainRoots, false) {
		t.Fatal("prepareReadHistory returned false")
	}

	wsKey := rhWorkspaceKey(env.ws)
	wantSubID := rhSourceID([]any{string(env.convID), wsKey, struct {
		Child string `json:"child"`
		Call  string `json:"call"`
	}{Child: "child-dual", Call: "sub1"}, "Child finished: DUALREPORT_808"})
	gotSubID := env.mustFindAndExpand("DUALREPORT_808")
	if gotSubID != wantSubID {
		t.Fatalf("dual subagent sourceId mismatch: got %s want %s", gotSubID, wantSubID)
	}

	wantSliceBase := rhSourceID([]any{string(env.convID), wsKey, []string{"alpha.txt"}, sliceBody})
	wantSliceGroup := rhDigestJSON([]any{"read_slices", []string{"alpha.txt"}, sliceBody, []any{"call", "rs1"}})
	wantSliceID := rhSourceID([]any{wantSliceBase, wantSliceGroup})
	gotSliceID := env.mustFindAndExpand("ORIGINALMARK509")
	if gotSliceID != wantSliceID {
		t.Fatalf("utf-16le slice sourceId mismatch: got %s want %s", gotSliceID, wantSliceID)
	}

	nodeEnv := `{"v":"{\"ws\":\"` + wsKey + `\",\"fileIdentity\":\"fstat\",\"logs\":[{\"location\":0,\"dev\":123,\"ino\":456,\"birthtimeMs\":1700000000000.25,\"size\":10,\"mtimeMs\":1700000000123.75,\"refs\":[]}]}","ts":1700000000500}`
	meta, ok := decodeReadHistoryMeta(nodeEnv)
	if !ok || meta.Ws != wsKey || len(meta.Logs) != 1 || meta.Logs[0].MtimeMs != 1700000000123.75 {
		t.Fatalf("decodeReadHistoryMeta failed on Node float mtimeMs envelope: ok=%v meta=%+v", ok, meta)
	}
}
