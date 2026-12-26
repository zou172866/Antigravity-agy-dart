package contexttools

import (
	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNodeV1224DirectDBUpgradeWithoutRebuildIntegerAndFloatMtime(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mtimeFrac float64
	}{
		{name: "integer_mtimeMs", mtimeFrac: 0},
		{name: "float_mtimeMs", mtimeFrac: 0.375},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			ws := filepath.Join(base, "ws")
			brain := filepath.Join(base, "brain")
			if err := os.MkdirAll(ws, 0o755); err != nil {
				t.Fatal(err)
			}
			sid := identity.ConvID("conv-node-direct-" + tc.name)
			logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")

			body1 := "DIRECT_NODE_REPORT"
			body2 := "HOST_NODE_REPORT"
			rows := []map[string]any{
				{
					"type":       "PLANNER_RESPONSE",
					"step_index": 1,
					"created_at": "2026-06-01T10:00:00Z",
					"tool_calls": []any{
						map[string]any{"id": "call-node-1", "name": "invoke_subagent", "args": map[string]any{"Prompt": "run"}},
					},
				},
				{
					"type":         "TOOL_RESULT",
					"step_index":   2,
					"tool_call_id": "call-node-1",
					"created_at":   "2026-06-01T10:00:01Z",
					"content":      "Direct result: " + body1,
					"tool_result":  map[string]any{"conversationId": "child-node", "summary": body1},
				},
				{
					"type":       "SYSTEM_MESSAGE",
					"source":     "SYSTEM",
					"step_index": 3,
					"created_at": "2026-06-01T10:00:02Z",
					"content":    "[Message] timestamp=2026-06-01T10:00:02Z sender=child-node priority=HIGH content=" + body2,
				},
				{
					"type":       "CHECKPOINT",
					"step_index": 4,
					"created_at": "2026-06-01T10:01:00Z",
				},
			}
			txPath := writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)
			rawBytes, err := os.ReadFile(txPath)
			if err != nil {
				t.Fatal(err)
			}
			st, err := os.Stat(txPath)
			if err != nil {
				t.Fatal(err)
			}

			// Compute exact byte offsets & sha256 proofs matching Node e78b37d2 refs.
			var lineOffsets []int64
			var lineLens []int
			pos := 0
			for pos < len(rawBytes) {
				nl := strings.IndexByte(string(rawBytes[pos:]), '\n')
				var lineLen int
				if nl < 0 {
					lineLen = len(rawBytes) - pos
				} else {
					lineLen = nl
				}
				lineOffsets = append(lineOffsets, int64(pos))
				lineLens = append(lineLens, lineLen)
				if nl < 0 {
					break
				}
				pos += nl + 1
			}
			if len(lineOffsets) != 4 {
				t.Fatalf("expected 4 transcript lines, got %d", len(lineOffsets))
			}

			sliceAt := func(idx int) []byte {
				return rawBytes[lineOffsets[idx] : lineOffsets[idx]+int64(lineLens[idx])]
			}
			shaHex := func(parts ...[]byte) string {
				h := sha256.New()
				for _, p := range parts {
					h.Write(p)
				}
				return hex.EncodeToString(h.Sum(nil))
			}

			wsKey := rhWorkspaceKey(ws)
			nodeID := func(body string) string {
				raw := fmt.Sprintf(`[%q,%q,{"child":%q,"call":%q},%q]`, string(sid), wsKey, "child-node", "call-node-1", body)
				sum := sha256.Sum256([]byte(raw))
				return "read-history:" + hex.EncodeToString(sum[:])
			}
			wantID1 := nodeID(body1)
			wantID2 := nodeID(body2)

			ref1 := []any{lineOffsets[0], lineLens[0], lineOffsets[1], lineLens[1], 0, shaHex(sliceAt(0), sliceAt(1))}
			ref2 := []any{lineOffsets[0], lineLens[0], lineOffsets[1], lineLens[1], 0, shaHex(sliceAt(0), sliceAt(1)), lineOffsets[2], lineLens[2], shaHex(sliceAt(2))}

			// Seed Node v1.22.4-format read_history:<convID> meta directly without calling ctx_resume.
			metaObj := map[string]any{
				"ws":                 wsKey,
				"ambiguousWorkspace": false,
				"logs": []any{
					map[string]any{
						"location":    0,
						"size":        st.Size(),
						"mtimeMs":     float64(st.ModTime().UnixMilli()) + tc.mtimeFrac,
						"order":       [][]any{{1780308001000, 2}, {1780308002000, 3}},
						"handles":     [][]string{{wantID1}, {wantID2}},
						"refs":        [][]any{ref1, ref2},
						"occurrences": []any{nil, nil},
					},
				},
			}
			innerBytes, err := json.Marshal(metaObj)
			if err != nil {
				t.Fatal(err)
			}
			envBytes, err := json.Marshal(map[string]any{"v": string(innerBytes), "ts": time.Now().UnixMilli()})
			if err != nil {
				t.Fatal(err)
			}
			seededMeta := string(envBytes)

			dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
			db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := db.Q.SetReadHistoryMeta(string(sid), seededMeta); err != nil {
				t.Fatal(err)
			}

			d := Deps{
				Store:                    func() (*store.DB, error) { return db, nil },
				Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
				BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
				DisableDefaultBrainRoots: true,
			}

			for _, item := range []struct {
				query  string
				wantID string
			}{
				{query: body1, wantID: wantID1},
				{query: body2, wantID: wantID2},
			} {
				sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{item.query}})
				sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
				var sr struct {
					TotalMatches int `json:"totalMatches"`
					Hits         []struct {
						SourceID string `json:"sourceId"`
						Ord      int    `json:"ord"`
						Title    string `json:"title"`
					} `json:"hits"`
				}
				if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
					t.Fatalf("unmarshal search %s: %v (%s)", item.query, err, sPay.Text)
				}
				if sr.TotalMatches != 1 || len(sr.Hits) != 1 {
					t.Fatalf("expected 1 hit for %s, got %s", item.query, sPay.Text)
				}
				if sr.Hits[0].SourceID != item.wantID {
					t.Fatalf("expected exact Node sourceId %s, got %s", item.wantID, sr.Hits[0].SourceID)
				}
				if strings.Contains(sr.Hits[0].Title, "occurrence unspecified") {
					t.Fatalf("unexpected occurrence unspecified degradation in title: %s", sr.Hits[0].Title)
				}

				expArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sourceId": item.wantID, "ord": sr.Hits[0].Ord})
				expPay := d.callSearch(context.Background(), mcp.Call{Args: expArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
				var er struct {
					Found  bool `json:"found"`
					Chunks []struct {
						Title string `json:"title"`
						Body  string `json:"body"`
					} `json:"chunks"`
				}
				if err := json.Unmarshal([]byte(expPay.Text), &er); err != nil {
					t.Fatalf("unmarshal expand %s: %v (%s)", item.query, err, expPay.Text)
				}
				if !er.Found || len(er.Chunks) == 0 || er.Chunks[0].Body != item.query {
					t.Fatalf("expected expanded body %q, got %s", item.query, expPay.Text)
				}
				if strings.Contains(er.Chunks[0].Title, "occurrence unspecified") {
					t.Fatalf("unexpected occurrence unspecified degradation on expand: %s", er.Chunks[0].Title)
				}
			}

			// Verify Go did not force a rebuild of the seeded Node meta row.
			afterMeta, ok := db.Q.GetReadHistoryMeta(string(sid))
			if !ok || afterMeta != seededMeta {
				t.Fatalf("expected seeded Node meta to remain un-rebuilt; got ok=%v", ok)
			}
		})
	}
}
