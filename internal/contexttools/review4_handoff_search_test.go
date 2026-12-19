package contexttools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func setupReview4ContextDeps(t *testing.T, convID string) (base, brain, wsDir string, db *store.DB, makeDeps func() Deps) {
	t.Helper()
	base = t.TempDir()
	wsDir = filepath.Join(base, "ws")
	brain = filepath.Join(base, "brain")
	logDir := filepath.Join(brain, convID, ".system_generated", "logs")
	for _, p := range []string{wsDir, logDir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dbPath := filepath.Join(base, "context.db")
	var err error
	db, err = store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	env := &config.MapEnv{
		Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
		HomeDir: base,
		CwdDir:  wsDir,
	}
	makeDeps = func() Deps {
		return Deps{
			Store:                    func() (*store.DB, error) { return db, nil },
			Env:                      env,
			BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
			DisableDefaultBrainRoots: true,
			issuedInstructions:       newIssuedInstructionCache(),
		}
	}
	return base, brain, wsDir, db, makeDeps
}

func TestInstructionSearchPaginationTotalExact(t *testing.T) {
	for _, shape := range []string{"single_turn", "twelve_turns"} {
		t.Run(shape, func(t *testing.T) {
			convID := "conv-p4a-" + shape
			_, brain, wsDir, _, makeDeps := setupReview4ContextDeps(t, convID)
			lines := make([]string, 0, 12)
			for i := 1; i <= 12; i++ {
				lines = append(lines, fmt.Sprintf("Do not edit PAGEKEEP_%02d.ts", i))
			}
			var rows []string
			if shape == "single_turn" {
				joined, _ := json.Marshal(strings.Join(lines, "\n"))
				rows = []string{
					fmt.Sprintf(`{"step_index":1,"type":"USER_INPUT","content":%s,"created_at":"2026-12-10T01:00:00Z"}`, joined),
					`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-10T01:00:01Z"}`,
				}
			} else {
				for i, ln := range lines {
					rows = append(rows, fmt.Sprintf(`{"step_index":%d,"type":"USER_INPUT","content":%q,"created_at":"2026-12-10T01:00:%02dZ"}`, i+1, ln, i))
				}
				rows = append(rows, `{"step_index":20,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-10T01:01:00Z"}`)
			}
			txPath := filepath.Join(brain, convID, ".system_generated", "logs", "transcript.jsonl")
			if err := os.WriteFile(txPath, []byte(strings.Join(rows, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			d := makeDeps()
			resArgs, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID})
			resPay := d.callResume(context.Background(), mcp.Call{
				Args: resArgs,
				Meta: mcp.Meta{ConversationID: convID},
			}).Fit(utf8cap.Budget(8800))
			if resPay.IsError {
				t.Fatalf("ctx_resume error: %s", resPay.Text)
			}

			type page struct {
				total    int
				returned int
			}
			wantPages := []page{{12, 5}, {12, 5}, {12, 2}}
			distinct := make(map[string]bool)
			for idx, off := range []int{0, 5, 10} {
				sArgs, _ := json.Marshal(map[string]any{
					"cwd":       wsDir,
					"sessionId": convID,
					"scope":     "session",
					"queries":   []string{"PAGEKEEP"},
					"limit":     5,
					"offset":    off,
				})
				pay := makeDeps().callSearch(context.Background(), mcp.Call{
					Args: sArgs,
					Meta: mcp.Meta{ConversationID: convID},
				}).Fit(utf8cap.Budget(8800))
				if pay.IsError {
					t.Fatalf("ctx_search off=%d error: %s", off, pay.Text)
				}
				var doc struct {
					TotalMatches int `json:"totalMatches"`
					Returned     int `json:"returned"`
					Hits         []struct {
						SourceID string `json:"sourceId"`
						Ord      int    `json:"ord"`
					} `json:"hits"`
				}
				if err := json.Unmarshal([]byte(pay.Text), &doc); err != nil {
					t.Fatalf("unmarshal off=%d: %v", off, err)
				}
				got := page{doc.TotalMatches, doc.Returned}
				if got != wantPages[idx] {
					t.Fatalf("off=%d got %+v want %+v", off, got, wantPages[idx])
				}
				for _, h := range doc.Hits {
					distinct[fmt.Sprintf("%s#%d", h.SourceID, h.Ord)] = true
				}
			}
			if len(distinct) != 12 {
				t.Fatalf("expected 12 distinct hits across pages, got %d", len(distinct))
			}
		})
	}
}

func TestStaleInstructionSourceIDFilterRejected(t *testing.T) {
	convID := "conv-p4b"
	_, brain, wsDir, _, makeDeps := setupReview4ContextDeps(t, convID)
	txPath := filepath.Join(brain, convID, ".system_generated", "logs", "transcript.jsonl")
	initial := strings.Join([]string{
		`{"step_index":1,"type":"USER_INPUT","content":"Do not edit ORANGE229.txt","created_at":"2026-12-10T01:00:00Z"}`,
		`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-10T01:00:01Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	warmDeps := makeDeps()
	resArgs, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID})
	_ = warmDeps.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))

	s1Args, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID, "scope": "session", "queries": []string{"ORANGE229"}})
	s1Pay := warmDeps.callSearch(context.Background(), mcp.Call{Args: s1Args, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
	var s1Doc struct {
		Hits []struct {
			SourceID string `json:"sourceId"`
			Ord      int    `json:"ord"`
		} `json:"hits"`
	}
	if err := json.Unmarshal([]byte(s1Pay.Text), &s1Doc); err != nil || len(s1Doc.Hits) != 1 {
		t.Fatalf("expected 1 ORANGE229 hit, err=%v text=%s", err, s1Pay.Text)
	}
	oldID := s1Doc.Hits[0].SourceID
	oldOrd := s1Doc.Hits[0].Ord

	updated := initial + strings.Join([]string{
		`{"step_index":10,"type":"USER_INPUT","content":"Do not edit PINE429.txt","created_at":"2026-12-10T02:00:00Z"}`,
		`{"step_index":11,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-10T02:00:01Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = warmDeps.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))

	for _, tc := range []struct {
		name string
		deps Deps
	}{
		{name: "cold_cache", deps: makeDeps()},
		{name: "warm_cache", deps: warmDeps},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expArgs, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID, "sourceId": oldID, "ord": oldOrd})
			expPay := tc.deps.callSearch(context.Background(), mcp.Call{Args: expArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
			if !strings.Contains(expPay.Text, `"found":false`) && !strings.Contains(expPay.Text, `"found": false`) {
				t.Fatalf("expected stale expand found=false, got %s", expPay.Text)
			}

			filtArgs, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID, "scope": "session", "sourceId": oldID, "queries": []string{"PINE429"}})
			filtPay := tc.deps.callSearch(context.Background(), mcp.Call{Args: filtArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
			var filtDoc struct {
				TotalMatches int `json:"totalMatches"`
				Returned     int `json:"returned"`
			}
			if err := json.Unmarshal([]byte(filtPay.Text), &filtDoc); err != nil {
				t.Fatalf("unmarshal filtered: %v", err)
			}
			if filtDoc.TotalMatches != 0 || filtDoc.Returned != 0 {
				t.Fatalf("stale sourceId leaked hit: %s", filtPay.Text)
			}

			unfiltArgs, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID, "scope": "session", "queries": []string{"PINE429"}})
			unfiltPay := tc.deps.callSearch(context.Background(), mcp.Call{Args: unfiltArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
			var unfiltDoc struct {
				TotalMatches int `json:"totalMatches"`
				Returned     int `json:"returned"`
			}
			if err := json.Unmarshal([]byte(unfiltPay.Text), &unfiltDoc); err != nil {
				t.Fatalf("unmarshal unfiltered: %v", err)
			}
			if unfiltDoc.TotalMatches != 1 || unfiltDoc.Returned != 1 {
				t.Fatalf("unfiltered PINE429 expected 1 hit, got %s", unfiltPay.Text)
			}
		})
	}
}

func TestResumeRecoversTaskMdOpenTasks(t *testing.T) {
	convID := "conv-p5e"
	_, brain, wsDir, _, makeDeps := setupReview4ContextDeps(t, convID)
	taskPath := filepath.Join(brain, convID, "task.md")
	if err := os.WriteFile(taskPath, []byte("# Tasks\n- [ ] KEEP_OPEN_77\n- [x] DONE_88\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	txPath := filepath.Join(brain, convID, ".system_generated", "logs", "transcript.jsonl")
	tx := strings.Join([]string{
		`{"step_index":1,"type":"USER_INPUT","content":"Track tasks","created_at":"2026-12-10T01:00:00Z"}`,
		`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-10T01:00:01Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(tx), 0o644); err != nil {
		t.Fatal(err)
	}

	resArgs, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID})
	pay := makeDeps().callResume(context.Background(), mcp.Call{
		Args: resArgs,
		Meta: mcp.Meta{ConversationID: convID},
	}).Fit(utf8cap.Budget(8800))
	if pay.IsError {
		t.Fatalf("ctx_resume error: %s", pay.Text)
	}
	var doc struct {
		OpenTasks        []string `json:"openTasks"`
		OpenTasksOmitted bool     `json:"openTasksOmitted"`
	}
	if err := json.Unmarshal([]byte(pay.Text), &doc); err != nil {
		t.Fatalf("unmarshal resume: %v", err)
	}
	joined := strings.Join(doc.OpenTasks, "\n")
	if !strings.Contains(joined, "KEEP_OPEN_77") || strings.Contains(joined, "DONE_88") {
		t.Fatalf("unexpected openTasks: %+v", doc.OpenTasks)
	}

	var many strings.Builder
	many.WriteString("# Tasks\n")
	for i := 1; i <= 7; i++ {
		fmt.Fprintf(&many, "- [ ] OPEN_ITEM_%d\n", i)
	}
	if err := os.WriteFile(taskPath, []byte(many.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	payMany := makeDeps().callResume(context.Background(), mcp.Call{
		Args: resArgs,
		Meta: mcp.Meta{ConversationID: convID},
	}).Fit(utf8cap.Budget(8800))
	var docMany struct {
		OpenTasks        []string `json:"openTasks"`
		OpenTasksOmitted bool     `json:"openTasksOmitted"`
	}
	if err := json.Unmarshal([]byte(payMany.Text), &docMany); err != nil {
		t.Fatalf("unmarshal resume many: %v", err)
	}
	if len(docMany.OpenTasks) != 5 || !docMany.OpenTasksOmitted {
		t.Fatalf("expected 5 tasks with openTasksOmitted=true, got %+v", docMany)
	}
}

func TestReview4PersistentServerStaleInstructionAndFastPathHardening(t *testing.T) {
	for _, bad := range []string{
		"file://attacker@localhost/C:/tmp/a.txt",
		"file://remote-host/share/a.txt",
		"file:///C:/tmp/a.txt?q=1",
		"file:///C:/tmp/a.txt#frag",
		"file:///C:/tmp/a%2fb.txt",
	} {
		if _, ok := rhFastPath(bad); ok {
			t.Fatalf("expected unsafe file:// URI %q to be rejected", bad)
		}
	}

	convID := "conv-r4-persist-stale"
	_, brainDir, wsDir, _, makeDeps := setupReview4ContextDeps(t, convID)
	txPath := filepath.Join(brainDir, convID, ".system_generated", "logs", "transcript.jsonl")
	tx1 := strings.Join([]string{
		`{"step_index":1,"type":"USER_INPUT","content":"Do not edit ORANGE229.txt","created_at":"2026-12-10T01:00:00Z"}`,
		`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-10T01:00:01Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(tx1), 0o644); err != nil {
		t.Fatal(err)
	}

	d := makeDeps()
	d.issuedInstructions = newIssuedInstructionCache()
	resArgs, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))

	q1, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID, "scope": "session", "queries": []string{"ORANGE229"}})
	p1 := d.callSearch(context.Background(), mcp.Call{Args: q1, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
	var r1 struct {
		TotalMatches int         `json:"totalMatches"`
		Hits         []store.Hit `json:"hits"`
	}
	if err := json.Unmarshal([]byte(p1.Text), &r1); err != nil || len(r1.Hits) != 1 {
		t.Fatalf("expected 1 initial ORANGE229 hit, got %s", p1.Text)
	}
	oldID := r1.Hits[0].SourceID

	tx2 := tx1 + strings.Join([]string{
		`{"step_index":3,"type":"USER_INPUT","content":"You may edit ORANGE229.txt\nDo not edit PINE429.txt","created_at":"2026-12-10T01:00:02Z"}`,
		`{"step_index":4,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-10T01:00:03Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(tx2), 0o644); err != nil {
		t.Fatal(err)
	}
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))

	qStale, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID, "scope": "session", "sourceId": oldID, "queries": []string{"ORANGE229"}})
	pStale := d.callSearch(context.Background(), mcp.Call{Args: qStale, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(pStale.Text, `"totalMatches":0`) {
		t.Fatalf("expected stale cached handle %s to return 0 hits after reversal on persistent server, got %s", oldID, pStale.Text)
	}

	qNew, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": convID, "scope": "session", "queries": []string{"PINE429"}})
	pNew := d.callSearch(context.Background(), mcp.Call{Args: qNew, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(pNew.Text, `"totalMatches":1`) {
		t.Fatalf("expected unfiltered PINE429 query to return 1 hit, got %s", pNew.Text)
	}
}
