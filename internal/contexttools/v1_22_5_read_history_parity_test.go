package contexttools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

type v1225Fixture struct {
	t      *testing.T
	dir    string
	cwd    string
	brain  string
	logs   string
	sid    identity.ConvID
	dbPath string
	db     *store.DB
	deps   Deps
}

func newV1225Fixture(t *testing.T, sid string) *v1225Fixture {
	t.Helper()
	dir := t.TempDir()
	cwd := filepath.Join(dir, "work")
	brain := filepath.Join(dir, "brain")
	logs := filepath.Join(brain, sid, ".system_generated", "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	fx := &v1225Fixture{
		t:      t,
		dir:    dir,
		cwd:    cwd,
		brain:  brain,
		logs:   logs,
		sid:    identity.ConvID(sid),
		dbPath: filepath.Join(dir, "store.sqlite"),
	}
	fx.reopen()
	t.Cleanup(func() {
		if fx.db != nil {
			_ = fx.db.Close()
		}
	})
	return fx
}

func (fx *v1225Fixture) reopen() {
	fx.t.Helper()
	if fx.db != nil {
		_ = fx.db.Close()
		fx.db = nil
	}
	db, err := store.Open(pathutil.Abs(fx.dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.db = db
	fx.deps = Deps{
		Store:                    func() (*store.DB, error) { return fx.db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": fx.dbPath}, HomeDir: fx.dir, CwdDir: fx.cwd},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(fx.brain)},
		DisableDefaultBrainRoots: true,
	}
}

func (fx *v1225Fixture) write(name string, rows []map[string]any) {
	fx.t.Helper()
	var sb strings.Builder
	for _, r := range rows {
		b, err := json.Marshal(r)
		if err != nil {
			fx.t.Fatal(err)
		}
		sb.Write(b)
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(fx.logs, name), []byte(sb.String()), 0o644); err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *v1225Fixture) resume() {
	fx.t.Helper()
	args, _ := json.Marshal(map[string]any{"cwd": fx.cwd, "sessionId": string(fx.sid)})
	pay := fx.deps.callResume(context.Background(), mcp.Call{
		Args: args,
		Meta: mcp.Meta{ConversationID: string(fx.sid)},
	}).Fit(utf8cap.Budget(8800))
	if pay.IsError {
		fx.t.Fatalf("ctx_resume error: %s", pay.Text)
	}
}

type v1225SearchResp struct {
	TotalMatches int           `json:"totalMatches"`
	Hits         []store.Hit   `json:"hits"`
	Found        *bool         `json:"found"`
	Label        string        `json:"label"`
	Chunks       []store.Chunk `json:"chunks"`
}

func (fx *v1225Fixture) search(payload map[string]any) v1225SearchResp {
	fx.t.Helper()
	p := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		p[k] = v
	}
	p["cwd"] = fx.cwd
	args, _ := json.Marshal(p)
	pay := fx.deps.callSearch(context.Background(), mcp.Call{
		Args: args,
		Meta: mcp.Meta{ConversationID: string(fx.sid)},
	}).Fit(utf8cap.Budget(8800))
	if pay.IsError {
		fx.t.Fatalf("ctx_search error: %s", pay.Text)
	}
	var out v1225SearchResp
	if err := json.Unmarshal([]byte(pay.Text), &out); err != nil {
		fx.t.Fatalf("decode ctx_search json %q: %v", pay.Text, err)
	}
	return out
}

func v1225Planner(calls ...map[string]any) map[string]any {
	arr := make([]any, 0, len(calls))
	for _, c := range calls {
		arr = append(arr, c)
	}
	return map[string]any{"type": "PLANNER_RESPONSE", "tool_calls": arr}
}

func v1225Reply(content any, extra map[string]any) map[string]any {
	m := map[string]any{"type": "TOOL_RESULT", "content": content}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func v1225Slice(file, suffix string) map[string]any {
	return map[string]any{
		"name": "read_slices",
		"args": map[string]any{"lineRanges": []any{file + suffix}},
	}
}

func v1225Header(file, value string) string {
	return "## Slice: " + file + " (2 lines)\n--- L1-L1 (of 2) ---\n1: " + value
}

func v1225EncodedSlice(file, value, encoding string) string {
	return strings.Replace(v1225Header(file, value), "(2 lines)", "(2 lines) [encoding: "+encoding+", read-only]", 1)
}

// Ports the 6 tests added in upstream Node commit 646655e (tests/read-history-occurrences.test.mjs).
func TestV1225ReadHistoryEncodedSlicesParity(t *testing.T) {
	checkpoint := map[string]any{"type": "CHECKPOINT"}
	query := map[string]any{"queries": []string{"rotation-policy"}, "limit": 20}

	t.Run("encoded_fast_slices_survive_measured_compaction_and_reopen_with_exact_text_and_no_error_sections", func(t *testing.T) {
		fx := newV1225Fixture(t, "v1225-encoded-measured")
		file := "图纸 (1 lines) 副本.txt"
		text := v1225EncodedSlice(file, "rotation-policy 中文📘", "utf-16le") +
			"\n... [truncated] ...\n--- L2-L2 (of 2) ---\n2: SECOND_RANGE"
		batch := map[string]any{
			"id":   "read",
			"name": "read_slices",
			"args": map[string]any{"lineRanges": []any{file + ":1-2", "missing.txt:1"}},
		}
		turn := func(stepIdx, inTok, cacheTok int) map[string]any {
			return map[string]any{
				"type":              "PLANNER_RESPONSE",
				"step_index":        stepIdx,
				"model":             "same",
				"input_tokens":      inTok,
				"cache_read_tokens": cacheTok,
				"output_tokens":     90,
			}
		}
		crlfContent := strings.ReplaceAll(text+"\n\n## Slice: missing.txt\nERROR: ENOENT", "\n", "\r\n")
		fx.write("transcript.jsonl", []map[string]any{
			v1225Planner(batch),
			v1225Reply([]any{map[string]any{"type": "text", "text": crlfContent}}, map[string]any{"tool_call_id": "read"}),
			turn(2, 155000, 70000),
			turn(3, 4500, 80),
		})
		if err := os.WriteFile(filepath.Join(fx.cwd, file), []byte("CURRENT DISK CONTENT"), 0o644); err != nil {
			t.Fatal(err)
		}
		fx.resume()
		res := fx.search(query)
		if len(res.Hits) != 1 {
			t.Fatalf("expected 1 hit, got %d (%+v)", len(res.Hits), res.Hits)
		}
		hit := res.Hits[0]
		if !strings.Contains(hit.Title, file) {
			t.Fatalf("expected title to contain %q, got %q", file, hit.Title)
		}
		if strings.Contains(hit.Title, "encoding:") || strings.Contains(hit.Title, "missing.txt") {
			t.Fatalf("unexpected title leak: %q", hit.Title)
		}
		rawMeta, ok := fx.db.Q.GetReadHistoryMeta(string(fx.sid))
		if !ok {
			t.Fatal("missing read_history meta")
		}
		if strings.Contains(rawMeta, "rotation-policy") || strings.Contains(rawMeta, "图纸") || strings.Contains(rawMeta, "SECOND_RANGE") {
			t.Fatalf("meta leaked transcript content: %s", rawMeta)
		}

		fx.reopen()
		exp := fx.search(map[string]any{"sourceId": hit.SourceID, "ord": hit.Ord})
		if len(exp.Chunks) != 1 || exp.Chunks[0].Body != text {
			t.Fatalf("expected exact body %q, got %+v", text, exp.Chunks)
		}
		second := fx.search(map[string]any{"queries": []string{"SECOND_RANGE"}})
		if second.TotalMatches != 1 {
			t.Fatalf("expected SECOND_RANGE totalMatches=1, got %d", second.TotalMatches)
		}
		if err := os.WriteFile(filepath.Join(fx.cwd, ".antigravityignore"), []byte(file+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		expIgnored := fx.search(map[string]any{"sourceId": hit.SourceID, "ord": hit.Ord})
		if expIgnored.Found == nil || *expIgnored.Found {
			t.Fatalf("expected ignored file expansion to report found=false, got %+v", expIgnored)
		}
	})

	t.Run("anonymous_encoded_fast_replies_pair_by_exact_paths_and_keep_range_and_visibility_guards", func(t *testing.T) {
		fx := newV1225Fixture(t, "v1225-encoded-anon")
		a := v1225Slice("one.txt", ":1-1")
		b := v1225Slice("two.txt", ":1-1")
		east := v1225EncodedSlice("one.txt", "rotation-policy east", "utf-16be")
		west := v1225EncodedSlice("two.txt", "rotation-policy west", "gb18030")
		fx.write("transcript.jsonl", []map[string]any{
			v1225Planner(a, b), v1225Reply(strings.ReplaceAll(west, "\n", "\r\n"), nil), v1225Reply(east, nil),
			v1225Planner(a, v1225Slice("one.txt", ":2-2")), v1225Reply(strings.Replace(east, "east", "ambiguous", 1), nil),
			v1225Planner(a, b), v1225Reply(strings.Replace(strings.Replace(east, "(of 2)", "(of 9)", 1), "east", "mismatched", 1), nil),
			v1225Planner(a, b), v1225Reply(strings.Replace(strings.Replace(west, "two.txt", "other.txt", 1), "west", "undeclared", 1), nil),
			v1225Planner(a, b), v1225Reply(strings.Replace(west, "west", "cancelled", 1), map[string]any{"cancelled": true}),
			v1225Planner(v1225Slice(".env", ":1-1")), v1225Reply(strings.Replace(east, "one.txt", ".env", 1), nil),
			v1225Planner(a), v1225Reply(strings.Replace(east, "read-only]", "read-only", 1), nil),
			v1225Planner(a), v1225Reply(strings.Replace(east, "utf-16be", "unknown", 1), nil),
			v1225Planner(a), v1225Reply(strings.Replace(east, "read-only]", "read-only] trailing", 1), nil),
			v1225Planner(a), v1225Reply(strings.Split(east, "\n")[0]+"\nERROR: rotation-policy unavailable", nil),
			checkpoint,
		})
		fx.resume()
		res := fx.search(query)
		if res.TotalMatches != 2 || len(res.Hits) != 2 {
			t.Fatalf("expected exactly 2 valid hits, got totalMatches=%d hits=%+v", res.TotalMatches, res.Hits)
		}
		for _, want := range []struct {
			file string
			body string
		}{
			{"one.txt", east},
			{"two.txt", west},
		} {
			var found *store.Hit
			for i := range res.Hits {
				if strings.Contains(res.Hits[i].Title, want.file) {
					found = &res.Hits[i]
					break
				}
			}
			if found == nil {
				t.Fatalf("missing hit for %s in %+v", want.file, res.Hits)
			}
			exp := fx.search(map[string]any{"sourceId": found.SourceID, "ord": found.Ord})
			if len(exp.Chunks) != 1 || exp.Chunks[0].Body != want.body {
				t.Fatalf("body mismatch for %s: want %q, got %+v", want.file, want.body, exp.Chunks)
			}
		}
	})

	t.Run("mixed_fast_batch_keeps_old_plain_only_handle_after_encoding_support_is_enabled", func(t *testing.T) {
		fx := newV1225Fixture(t, "v1225-mixed-batch")
		batch := map[string]any{
			"id":   "mixed",
			"name": "read_slices",
			"args": map[string]any{"lineRanges": []any{"enc.txt:1", "plain.txt:1"}},
		}
		plain := v1225Header("plain.txt", "rotation-policy original")
		tagged := v1225EncodedSlice("enc.txt", "ENCODED_FIRST", "gb18030")
		mixed := tagged + "\n\n" + plain
		fx.write("transcript.jsonl", []map[string]any{
			v1225Planner(batch),
			v1225Reply(mixed, map[string]any{"tool_call_id": "mixed"}),
			checkpoint,
		})
		fx.resume()

		base := rhSourceID([]any{string(fx.sid), rhWorkspaceKey(fx.cwd), []string{"plain.txt"}, plain})
		group := rhDigestJSON([]any{"read_slices", []string{"plain.txt"}, plain, []any{"call", "mixed"}})
		old := rhSourceID([]any{base, group})

		rawMeta, ok := fx.db.Q.GetReadHistoryMeta(string(fx.sid))
		if !ok {
			t.Fatal("missing read_history meta")
		}
		marker, ok := decodeReadHistoryMeta(rawMeta)
		if !ok || len(marker.Logs) == 0 {
			t.Fatalf("invalid read_history meta: %s", rawMeta)
		}
		// Simulate a pre-upgrade plain-only index pointing at the single mixed reply.
		marker.Logs[0].Refs = marker.Logs[0].Refs[:1]
		marker.Logs[0].Order = marker.Logs[0].Order[:1]
		marker.Logs[0].Preferred = nil
		marker.Logs[0].Handles = [][]string{{base, old, old}}
		marker.Logs[0].Occurrences = []string{group}
		encoded, err := encodeReadHistoryMeta(marker, time.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		if err := fx.db.Q.SetReadHistoryMeta(string(fx.sid), encoded); err != nil {
			t.Fatal(err)
		}

		prev := fx.search(map[string]any{"sourceId": old, "ord": 0})
		if len(prev.Chunks) != 1 || prev.Chunks[0].Body != plain {
			t.Fatalf("pre-upgrade old handle failed: %+v", prev)
		}
		if got := fx.search(query); len(got.Hits) != 1 || got.Hits[0].SourceID != old {
			t.Fatalf("expected pre-upgrade search to return old handle %q, got %+v", old, got.Hits)
		}

		fx.resume()

		prevAfter := fx.search(map[string]any{"sourceId": old, "ord": 0})
		if len(prevAfter.Chunks) != 1 || prevAfter.Chunks[0].Body != plain {
			t.Fatalf("post-resume old handle failed: %+v", prevAfter)
		}
		baseRes := fx.search(map[string]any{"sourceId": base, "ord": 0})
		if !strings.Contains(baseRes.Label, "occurrence unspecified") {
			t.Fatalf("expected base handle label to mention occurrence unspecified, got %q", baseRes.Label)
		}

		gotAfter := fx.search(query)
		if len(gotAfter.Hits) != 1 || gotAfter.Hits[0].SourceID == old {
			t.Fatalf("expected single new combined hit distinct from %q, got %+v", old, gotAfter.Hits)
		}
		firstRes := fx.search(map[string]any{"queries": []string{"ENCODED_FIRST"}})
		if len(firstRes.Hits) != 1 {
			t.Fatalf("expected 1 hit for ENCODED_FIRST, got %+v", firstRes.Hits)
		}
		first := firstRes.Hits[0]
		if first.SourceID != gotAfter.Hits[0].SourceID {
			t.Fatalf("expected combined sourceId %q, got %q", gotAfter.Hits[0].SourceID, first.SourceID)
		}
		if first.Ord != 0 || gotAfter.Hits[0].Ord != 1 {
			t.Fatalf("expected ords [0, 1], got [%d, %d]", first.Ord, gotAfter.Hits[0].Ord)
		}
		restored := fx.search(map[string]any{"sourceId": first.SourceID, "ord": first.Ord, "contextChunks": 1})
		gotBodies := make([]string, len(restored.Chunks))
		for i, c := range restored.Chunks {
			gotBodies[i] = c.Body
		}
		wantBodies := []string{tagged, plain}
		if !reflect.DeepEqual(gotBodies, wantBodies) {
			t.Fatalf("expected chunks %q, got %q", wantBodies, gotBodies)
		}

		if err := os.WriteFile(filepath.Join(fx.cwd, ".antigravityignore"), []byte("enc.txt\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		ignoredPrev := fx.search(map[string]any{"sourceId": old, "ord": 0})
		if ignoredPrev.Found == nil || *ignoredPrev.Found {
			t.Fatalf("expected ignored enc.txt to hide old mixed-batch handle, got %+v", ignoredPrev)
		}
	})

	t.Run("error_path_ending_in_line_count_cannot_hide_successful_sibling", func(t *testing.T) {
		fx := newV1225Fixture(t, "v1225-error-linecount")
		batch := map[string]any{
			"name": "read_slices",
			"args": map[string]any{"lineRanges": []any{"ok.txt:1", "missing.txt (2 lines):1"}},
		}
		text := v1225Header("ok.txt", "rotation-policy success")
		fx.write("transcript.jsonl", []map[string]any{
			v1225Planner(batch, v1225Slice("other.txt", ":1-1")),
			v1225Reply(text+"\n\n## Slice: missing.txt (2 lines)\nERROR: ENOENT", nil),
			checkpoint,
		})
		fx.resume()
		res := fx.search(query)
		if len(res.Hits) != 1 || res.Hits[0].Snippet != text {
			t.Fatalf("expected single snippet %q, got %+v", text, res.Hits)
		}
	})

	t.Run("old_repeated_batch_handles_keep_step_when_only_one_reply_gains_encoded_section", func(t *testing.T) {
		fx := newV1225Fixture(t, "v1225-repeated-batch")
		batch := map[string]any{
			"id":   "same",
			"name": "read_slices",
			"args": map[string]any{"lineRanges": []any{"plain.txt:1", "extra.txt:1"}},
		}
		plain := v1225Header("plain.txt", "rotation-policy duplicate")
		fx.write("transcript.jsonl", []map[string]any{
			v1225Planner(batch), v1225Reply(plain+"\n\n"+v1225EncodedSlice("extra.txt", "NEWPART", "utf-16be"), map[string]any{"tool_call_id": "same", "step_index": 1}),
			v1225Planner(batch), v1225Reply(plain+"\n\n## Slice: extra.txt\nERROR: ENOENT", map[string]any{"tool_call_id": "same", "step_index": 3}),
			checkpoint,
		})
		fx.resume()
		base := rhSourceID([]any{string(fx.sid), rhWorkspaceKey(fx.cwd), []string{"plain.txt"}, plain})
		group := rhDigestJSON([]any{"read_slices", []string{"plain.txt"}, plain, []any{"call", "same"}})
		for _, step := range []int{1, 3} {
			sid := rhSourceID([]any{base, rhDigestJSON([]any{group, nil, step})})
			old := fx.search(map[string]any{"sourceId": sid, "ord": 0})
			if old.Found == nil || !*old.Found {
				t.Fatalf("expected old handle for step %d to be found, got %+v", step, old)
			}
			if len(old.Chunks) != 1 || old.Chunks[0].Body != plain {
				t.Fatalf("expected plain body for step %d, got %+v", step, old.Chunks)
			}
			wantStep := "step " + string(rune('0'+step))
			if !strings.Contains(old.Label, wantStep) {
				t.Fatalf("expected label to contain %q, got %q", wantStep, old.Label)
			}
		}
		if res := fx.search(query); res.TotalMatches != 2 {
			t.Fatalf("expected totalMatches=2, got %d", res.TotalMatches)
		}
	})

	t.Run("shortened_plain_mirror_neither_duplicates_encoded_batch_nor_disappears_if_full_log_rotates", func(t *testing.T) {
		fx := newV1225Fixture(t, "v1225-mirror-suppression")
		batch := map[string]any{
			"id":   "one",
			"name": "read_slices",
			"args": map[string]any{"lineRanges": []any{"plain.txt:1", "extra.txt:1"}},
		}
		plain := v1225Header("plain.txt", "rotation-policy same")
		extra := v1225EncodedSlice("extra.txt", "ONLYFULL", "gb18030")
		rows := func(text string) []map[string]any {
			return []map[string]any{
				v1225Planner(batch),
				v1225Reply(text, map[string]any{"tool_call_id": "one", "step_index": 8}),
				checkpoint,
			}
		}
		fx.write("transcript.jsonl", rows(plain))
		fx.resume()
		first := fx.search(query)
		if len(first.Hits) != 1 {
			t.Fatalf("expected 1 initial hit, got %+v", first.Hits)
		}
		old := first.Hits[0]

		fx.write("transcript_full.jsonl", rows(plain+"\n\n"+extra))
		fx.resume()
		full := fx.search(map[string]any{"queries": []string{"ONLYFULL"}})
		if full.TotalMatches != 1 || len(full.Hits) != 1 {
			t.Fatalf("expected 1 ONLYFULL hit, got %+v", full)
		}
		plainSources := func() []string {
			r := fx.search(query)
			out := make([]string, len(r.Hits))
			for i, h := range r.Hits {
				out[i] = h.SourceID
			}
			return out
		}
		if got := plainSources(); !reflect.DeepEqual(got, []string{full.Hits[0].SourceID}) {
			t.Fatalf("expected mirror suppressed to [%s], got %v", full.Hits[0].SourceID, got)
		}
		oldExp := fx.search(map[string]any{"sourceId": old.SourceID, "ord": old.Ord})
		if len(oldExp.Chunks) != 1 || oldExp.Chunks[0].Body != plain {
			t.Fatalf("expected old plain handle still expandable, got %+v", oldExp)
		}

		// Rotate transcript_full.jsonl away -> shortened plain mirror must reappear.
		if err := os.WriteFile(filepath.Join(fx.logs, "transcript_full.jsonl"), []byte{}, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := plainSources(); !reflect.DeepEqual(got, []string{old.SourceID}) {
			t.Fatalf("expected mirror restored to [%s] after full log rotation, got %v", old.SourceID, got)
		}
		if fullAfter := fx.search(map[string]any{"queries": []string{"ONLYFULL"}}); fullAfter.TotalMatches != 0 {
			t.Fatalf("expected ONLYFULL totalMatches=0 after rotation, got %d", fullAfter.TotalMatches)
		}
	})
}
