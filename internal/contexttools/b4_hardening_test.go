package contexttools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestCtxResumeTwelveLongFailuresValidJSONUnderBudget(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "state.sqlite")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}

	sess := identity.SessionID("conv-twelve-long-failures")
	failCode := 1
	passedFalse := false
	excerpt500 := strings.Repeat("E", 500)
	var batchCmds []store.BatchCheckItem
	var failedCmds []store.BatchCheckItem
	for i := 1; i <= 12; i++ {
		scriptName := fmt.Sprintf("scripts/long_verification_script_%02d_aaaaaaaaaaaaa.mjs", i)
		cmd := "node " + scriptName
		name := fmt.Sprintf("check-%02d", i)
		batchCmds = append(batchCmds, store.BatchCheckItem{Name: name, Command: cmd, Cwd: ws})
		failedCmds = append(failedCmds, store.BatchCheckItem{
			Name:           name,
			Command:        cmd,
			Cwd:            ws,
			ExitCode:       &failCode,
			FailureExcerpt: excerpt500,
		})
	}

	if _, err := db.RecordVerification(sess, store.Verification{
		Kind:            "test",
		Command:         batchCmds[0].Command,
		RuleID:          "run_checks",
		ExitCode:        &failCode,
		Passed:          &passedFalse,
		Outcome:         "fail",
		Summary:         "Checks: 0/12 passed, 12 failed",
		FailureExcerpt:  excerpt500,
		Worktree:        ws,
		Cwd:             ws,
		BatchCommands:   batchCmds,
		FailedCommands:  failedCmds,
		BatchTotalCount: 12,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db2, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()

	d := Deps{
		Store: func() (*store.DB, error) { return db2, nil },
		Env: &config.MapEnv{
			Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
			HomeDir: ws,
			CwdDir:  ws,
		},
		DisableDefaultBrainRoots: true,
	}
	argsJSON, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sess)})
	pay := d.callResume(context.Background(), mcp.Call{
		Args: argsJSON,
		Meta: mcp.Meta{ConversationID: string(sess)},
	}).Fit(utf8cap.Budget(8800))
	if pay.IsError {
		t.Fatalf("ctx_resume returned error: %s", pay.Text)
	}
	if utf8cap.EscapedLen(pay.Text) > 8800 || len(pay.Text) > 8800 {
		t.Fatalf("ctx_resume exceeded 8800 byte budget: len=%d escaped=%d", len(pay.Text), utf8cap.EscapedLen(pay.Text))
	}

	var doc struct {
		SessionCheckpoint struct {
			LastTest struct {
				UnresolvedCount           int                       `json:"unresolvedCount"`
				UnresolvedFailuresOmitted int                       `json:"unresolvedFailuresOmitted"`
				UnresolvedFailures        []store.UnresolvedFailure `json:"unresolvedFailures"`
				SourceID                  string                    `json:"sourceId"`
			} `json:"lastTest"`
		} `json:"sessionCheckpoint"`
	}
	if err := json.Unmarshal([]byte(pay.Text), &doc); err != nil {
		t.Fatalf("ctx_resume output must be valid JSON: %v\npayload=%s", err, pay.Text)
	}
	lt := doc.SessionCheckpoint.LastTest
	if lt.UnresolvedCount != 12 {
		t.Fatalf("expected unresolvedCount=12, got %d (payload=%s)", lt.UnresolvedCount, pay.Text)
	}
	if len(lt.UnresolvedFailures)+lt.UnresolvedFailuresOmitted != 12 {
		t.Fatalf("expected kept(%d)+omitted(%d)==12", len(lt.UnresolvedFailures), lt.UnresolvedFailuresOmitted)
	}
	if lt.SourceID == "" {
		t.Fatalf("expected sourceId for retrieving omitted failure details, got empty")
	}

	// Under a tighter budget (e.g. 2500B), items must be trimmed structurally with explicit omission count.
	tightPay := d.callResume(context.Background(), mcp.Call{
		Args: argsJSON,
		Meta: mcp.Meta{ConversationID: string(sess)},
	}).Fit(utf8cap.Budget(2500))
	if utf8cap.EscapedLen(tightPay.Text) > 2500 || len(tightPay.Text) > 2500 {
		t.Fatalf("tight ctx_resume exceeded 2500 byte budget: len=%d", len(tightPay.Text))
	}
	var tightDoc struct {
		SessionCheckpoint struct {
			LastTest struct {
				UnresolvedCount           int                       `json:"unresolvedCount"`
				UnresolvedFailuresOmitted int                       `json:"unresolvedFailuresOmitted"`
				UnresolvedFailures        []store.UnresolvedFailure `json:"unresolvedFailures"`
			} `json:"lastTest"`
		} `json:"sessionCheckpoint"`
	}
	if err := json.Unmarshal([]byte(tightPay.Text), &tightDoc); err != nil {
		t.Fatalf("tight ctx_resume output must be valid JSON: %v\npayload=%s", err, tightPay.Text)
	}
	if tightDoc.SessionCheckpoint.LastTest.UnresolvedCount != 12 || tightDoc.SessionCheckpoint.LastTest.UnresolvedFailuresOmitted <= 0 {
		t.Fatalf("expected unresolvedCount=12 and unresolvedFailuresOmitted>0 under tight budget, got %+v", tightDoc.SessionCheckpoint.LastTest)
	}
	if len(tightDoc.SessionCheckpoint.LastTest.UnresolvedFailures)+tightDoc.SessionCheckpoint.LastTest.UnresolvedFailuresOmitted != 12 {
		t.Fatalf("expected tight kept+omitted==12, got %+v", tightDoc.SessionCheckpoint.LastTest)
	}

	srchArgs, _ := json.Marshal(map[string]any{
		"cwd":       ws,
		"sessionId": string(sess),
		"sourceId":  lt.SourceID,
		"queries":   []string{"script_12"},
	})
	srchPay := d.callSearch(context.Background(), mcp.Call{Args: srchArgs}).Fit(utf8cap.Budget(8800))
	if srchPay.IsError {
		t.Fatalf("expected ctx_search(sourceId=%q) to succeed, got err=%s", lt.SourceID, srchPay.Text)
	}
	var srchDoc struct {
		Returned int         `json:"returned"`
		Hits     []store.Hit `json:"hits"`
	}
	if err := json.Unmarshal([]byte(srchPay.Text), &srchDoc); err != nil {
		t.Fatalf("decode ctx_search response: %v (%s)", err, srchPay.Text)
	}
	if srchDoc.Returned < 1 || len(srchDoc.Hits) < 1 {
		t.Fatalf("expected ctx_search(sourceId=%q) to return >=1 hit, got %s", lt.SourceID, srchPay.Text)
	}
	expArgs, _ := json.Marshal(map[string]any{
		"cwd":       ws,
		"sessionId": string(sess),
		"sourceId":  srchDoc.Hits[0].SourceID,
		"ord":       srchDoc.Hits[0].Ord,
	})
	expPay := d.callSearch(context.Background(), mcp.Call{Args: expArgs}).Fit(utf8cap.Budget(8800))
	var expDoc struct {
		Found  bool          `json:"found"`
		Chunks []store.Chunk `json:"chunks"`
	}
	if err := json.Unmarshal([]byte(expPay.Text), &expDoc); err != nil {
		t.Fatalf("decode expanded ctx_search response: %v (%s)", err, expPay.Text)
	}
	if !expDoc.Found || len(expDoc.Chunks) == 0 || !strings.Contains(expDoc.Chunks[0].Body, "script_12") {
		t.Fatalf("expected expanded chunk body to contain script_12, got %s", expPay.Text)
	}
}

func TestReview3ContextToolsRegressions(t *testing.T) {
	t.Run("pagination_limit_and_offset_across_read_history_and_instructions", func(t *testing.T) {
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		brain := filepath.Join(tmp, "brain")
		cid := identity.ConvID("r3-pag")
		logs := filepath.Join(brain, string(cid), ".system_generated", "logs")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(logs, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		tx := filepath.Join(logs, "transcript.jsonl")
		lines := []string{
			fmt.Sprintf(`{"step_index":1,"type":"PLANNER_RESPONSE","cwd":%q,"tool_calls":[{"id":"r1","name":"read_file","arguments":{"Path":%q}}]}`, ws, filepath.Join(ws, "a.txt")),
			fmt.Sprintf(`{"step_index":2,"type":"TOOL_RESULT","cwd":%q,"tool_call_id":"r1","content":"PAGINATE_MARKER_R3 body"}`, ws),
			fmt.Sprintf(`{"step_index":3,"type":"USER_INPUT","cwd":%q,"content":"Do not edit PAGINATE_MARKER_R3.txt"}`, ws),
			`{"step_index":4,"type":"CHECKPOINT","compacted":true}`,
		}
		if err := os.WriteFile(tx, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		db, err := store.Open(pathutil.Abs(filepath.Join(tmp, "s.db")), store.CreateIfMissing, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		d := Deps{
			Store:                    func() (*store.DB, error) { return db, nil },
			Env:                      &config.MapEnv{Vars: map[string]string{}, HomeDir: tmp, CwdDir: ws},
			BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
			DisableDefaultBrainRoots: true,
		}
		resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(cid)})
		_ = d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(cid)}})

		page0Args, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(cid), "scope": "session", "queries": []string{"PAGINATE_MARKER_R3"}, "limit": 1, "offset": 0})
		p0Pay := d.callSearch(context.Background(), mcp.Call{Args: page0Args, Meta: mcp.Meta{ConversationID: string(cid)}}).Fit(utf8cap.Budget(8800))
		var p0 struct {
			TotalMatches int         `json:"totalMatches"`
			Returned     int         `json:"returned"`
			Hits         []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(p0Pay.Text), &p0); err != nil {
			t.Fatal(err)
		}
		if p0.TotalMatches != 2 || p0.Returned != 1 || len(p0.Hits) != 1 {
			t.Fatalf("page 0 expected totalMatches=2 returned=1 len=1, got %s", p0Pay.Text)
		}

		page1Args, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(cid), "scope": "session", "queries": []string{"PAGINATE_MARKER_R3"}, "limit": 1, "offset": 1})
		p1Pay := d.callSearch(context.Background(), mcp.Call{Args: page1Args, Meta: mcp.Meta{ConversationID: string(cid)}}).Fit(utf8cap.Budget(8800))
		var p1 struct {
			TotalMatches int         `json:"totalMatches"`
			Returned     int         `json:"returned"`
			Hits         []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(p1Pay.Text), &p1); err != nil {
			t.Fatal(err)
		}
		if p1.TotalMatches != 2 || p1.Returned != 1 || len(p1.Hits) != 1 || p1.Hits[0].SourceID == p0.Hits[0].SourceID {
			t.Fatalf("page 1 expected distinct 2nd hit, got %s (p0=%s)", p1Pay.Text, p0.Hits[0].SourceID)
		}
	})

	t.Run("omitted_failure_retrievable_after_unrelated_pass", func(t *testing.T) {
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := store.Open(pathutil.Abs(filepath.Join(tmp, "s.db")), store.CreateIfMissing, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		sess := identity.SessionID("r3-faildetail")
		one := 1
		zero := 0
		passedFalse := false
		passedTrue := true

		var failed []store.BatchCheckItem
		for i := 1; i <= 36; i++ {
			failed = append(failed, store.BatchCheckItem{
				Name:           fmt.Sprintf("suite_%02d", i),
				Command:        fmt.Sprintf("node --test suite_%02d.test.js", i),
				ExitCode:       &one,
				FailureExcerpt: fmt.Sprintf("FAILDETAIL%02d_%s", i, strings.Repeat("Z", 120)),
			})
		}
		if _, err := db.RecordVerification(sess, store.Verification{
			Kind:           "test",
			RuleID:         "run_checks",
			ExitCode:       &one,
			Passed:         &passedFalse,
			Outcome:        "fail",
			FailedCommands: failed,
			Worktree:       ws,
		}); err != nil {
			t.Fatal(err)
		}

		var passSrcID string
		if err := db.Update(context.Background(), func(tx *store.Tx) error {
			ref, iErr := tx.IndexContent(store.IndexInput{
				SessionID: sess,
				Worktree:  ws,
				Agent:     "antigravity",
				Kind:      "test",
				Label:     "unrelated pass",
				Content:   "1..1\nok 1 - unrelated pass\n",
				Dedup:     true,
			})
			passSrcID = ref.SourceID
			return iErr
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.RecordVerification(sess, store.Verification{
			Kind:     "test",
			Command:  "node --test unrelated.test.js",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			SourceID: passSrcID,
			Worktree: ws,
		}); err != nil {
			t.Fatal(err)
		}

		d := Deps{
			Store:                    func() (*store.DB, error) { return db, nil },
			Env:                      &config.MapEnv{Vars: map[string]string{}, HomeDir: tmp, CwdDir: ws},
			BrainRoots:               []pathutil.Abs{pathutil.Abs(filepath.Join(tmp, "brain"))},
			DisableDefaultBrainRoots: true,
		}
		resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sess)})
		resPay := d.callResume(context.Background(), mcp.Call{Args: resArgs}).Fit(utf8cap.Budget(8800))
		var resDoc struct {
			SessionCheckpoint struct {
				LastTest struct {
					SourceID string `json:"sourceId"`
				} `json:"lastTest"`
			} `json:"sessionCheckpoint"`
		}
		if err := json.Unmarshal([]byte(resPay.Text), &resDoc); err != nil {
			t.Fatal(err)
		}
		sid := resDoc.SessionCheckpoint.LastTest.SourceID
		if sid == "" || sid == passSrcID {
			t.Fatalf("expected lastTest.sourceId to point to unresolved failures snapshot, got %q (passSrcID=%q)", sid, passSrcID)
		}
		srchArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sess), "sourceId": sid, "queries": []string{"FAILDETAIL36"}})
		srchPay := d.callSearch(context.Background(), mcp.Call{Args: srchArgs}).Fit(utf8cap.Budget(8800))
		var srchDoc struct {
			Returned int         `json:"returned"`
			Hits     []store.Hit `json:"hits"`
		}
		if err := json.Unmarshal([]byte(srchPay.Text), &srchDoc); err != nil {
			t.Fatal(err)
		}
		if srchDoc.Returned < 1 || len(srchDoc.Hits) < 1 {
			t.Fatalf("expected >=1 hit for FAILDETAIL36 via sourceId=%q, got %s", sid, srchPay.Text)
		}
		expArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sess), "sourceId": srchDoc.Hits[0].SourceID, "ord": srchDoc.Hits[0].Ord})
		expPay := d.callSearch(context.Background(), mcp.Call{Args: expArgs}).Fit(utf8cap.Budget(8800))
		if !strings.Contains(expPay.Text, "FAILDETAIL36") {
			t.Fatalf("expected expanded chunk to contain FAILDETAIL36, got %s", expPay.Text)
		}
	})

	t.Run("symlinked_workspace_root_recovers_inside_and_blocks_escape", func(t *testing.T) {
		tmp := t.TempDir()
		wsReal := filepath.Join(tmp, "Real Workspace LongName")
		outside := filepath.Join(tmp, "outside")
		if err := os.MkdirAll(wsReal, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wsReal, "manual.txt"), []byte("inside\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		wsLink := filepath.Join(tmp, "ws_link")
		if err := os.Symlink(wsReal, wsLink); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		escapeLink := filepath.Join(wsReal, "escape_dir")
		if err := os.Symlink(outside, escapeLink); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		if got := rhVisibleTargets([]string{filepath.Join(wsLink, "manual.txt")}, wsLink, nil); len(got) != 1 || got[0] != "manual.txt" {
			t.Fatalf("expected [manual.txt] via symlinked root, got %v", got)
		}
		if got := rhVisibleTargets([]string{filepath.Join(wsLink, "escape_dir", "secret.txt")}, wsLink, nil); len(got) != 0 {
			t.Fatalf("expected escaping symlink to be blocked, got %v", got)
		}
	})
}

func TestWindowsJunctionBlocksEscapeAndAllowsJunctionRoot(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows NTFS junction test")
	}
	tmp := t.TempDir()
	wsReal := filepath.Join(tmp, "ws-real")
	outside := filepath.Join(tmp, "outside")
	if err := os.MkdirAll(filepath.Join(wsReal, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsReal, "manual.txt"), []byte("inside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mkJunction := func(link, target string) {
		t.Helper()
		cmd := exec.Command("cmd", "/c", "mklink", "/J", link, target)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("mklink /J %s -> %s failed: %v (%s)", link, target, err, strings.TrimSpace(string(out)))
		}
	}
	wsJunc := filepath.Join(tmp, "ws-junc")
	mkJunction(wsJunc, wsReal)
	mkJunction(filepath.Join(wsReal, "top-junc"), outside)
	mkJunction(filepath.Join(wsReal, "sub", "nested-junc"), outside)

	if got := rhVisibleTargets([]string{filepath.Join(wsJunc, "manual.txt")}, wsJunc, nil); len(got) != 1 || got[0] != "manual.txt" {
		t.Fatalf("expected junction workspace root to recover [manual.txt], got %v", got)
	}
	for _, escaped := range []string{
		filepath.Join(wsJunc, "top-junc", "secret.txt"),
		filepath.Join(wsJunc, "sub", "nested-junc", "secret.txt"),
		filepath.Join(wsJunc, "sub", "nested-junc", "deleted.txt"),
	} {
		if got := rhVisibleTargets([]string{escaped}, wsJunc, nil); len(got) != 0 {
			t.Fatalf("expected junction escape %q to return 0 hits, got %v", escaped, got)
		}
	}
}

func TestOversizedUserInputSuppressesEarlierPermissionGrantAcrossAllSurfaces(t *testing.T) {
	huge := strings.Repeat("X", 307200)
	cases := []struct {
		name      string
		step1Text string
	}{
		{name: "pure_300kib", step1Text: huge},
		{name: "300kib_plus_ban", step1Text: huge + " Do not edit a.ts"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			cwd := filepath.Join(tmp, "work")
			brain := filepath.Join(tmp, "brain")
			sid := identity.ConvID("oversized-" + tc.name)
			logs := filepath.Join(brain, string(sid), ".system_generated", "logs")
			if err := os.MkdirAll(cwd, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(logs, 0o755); err != nil {
				t.Fatal(err)
			}
			step1JSON, _ := json.Marshal(map[string]any{
				"step_index": 1,
				"type":       "USER_INPUT",
				"content":    tc.step1Text,
			})
			lines := []string{
				`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts"}`,
				string(step1JSON),
				`{"step_index":2,"type":"CHECKPOINT","compacted":true}`,
			}
			if err := os.WriteFile(filepath.Join(logs, "transcript.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			rec := handoff.RecoverSession(handoff.RecoverSessionOptions{
				ConvID:              sid,
				BrainRoots:          []pathutil.Abs{pathutil.Abs(brain)},
				IncludeDefaultRoots: false,
			})
			if !rec.AuthorityUnverified {
				t.Fatalf("expected AuthorityUnverified=true, got false")
			}
			if strings.Contains(strings.Join(rec.UserConstraints, "\n"), "You may edit a.ts") {
				t.Fatalf("anchor/recovery UserConstraints must not include earlier grant: %+v", rec.UserConstraints)
			}
			if strings.Contains(strings.Join(rec.FullUserConstraints, "\n"), "You may edit a.ts") {
				t.Fatalf("FullUserConstraints must not include earlier grant: %+v", rec.FullUserConstraints)
			}

			dbPath := filepath.Join(tmp, "store.sqlite")
			db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			d := Deps{
				Store: func() (*store.DB, error) { return db, nil },
				Env: &config.MapEnv{
					Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
					HomeDir: tmp,
					CwdDir:  cwd,
				},
				BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
				DisableDefaultBrainRoots: true,
			}

			resArgs, _ := json.Marshal(map[string]any{"cwd": cwd, "sessionId": string(sid)})
			resPay := d.callResume(context.Background(), mcp.Call{
				Args: resArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800))
			if resPay.IsError {
				t.Fatalf("ctx_resume error: %s", resPay.Text)
			}
			if strings.Contains(resPay.Text, "You may edit a.ts") {
				t.Fatalf("ctx_resume must not include earlier grant: %s", resPay.Text)
			}

			srchArgs, _ := json.Marshal(map[string]any{
				"cwd":       cwd,
				"sessionId": string(sid),
				"sourceId":  "user-instructions:" + string(sid),
				"queries":   []string{"edit"},
			})
			srchPay := d.callSearch(context.Background(), mcp.Call{
				Args: srchArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800))
			if strings.Contains(srchPay.Text, "You may edit a.ts") {
				t.Fatalf("expanded user-instructions lookup must not include earlier grant: %s", srchPay.Text)
			}
		})
	}
}

func TestReadHistoryGroupedBatchPreservesValidReceiptsOnNilReply(t *testing.T) {
	cwd, _, db, d, writeLog := newHistoryGapFixture(t, "conv-rh-grp-nil-1")
	pub := filepath.Join(cwd, "pub.md")
	sec := filepath.Join(cwd, ".env")
	if err := os.WriteFile(pub, []byte("public-text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sec, []byte("SECRET=123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeLog("transcript.jsonl", []map[string]any{
		{"type": "PLANNER_RESPONSE", "source": "MODEL", "status": "DONE", "step_index": 1, "timestamp": "2026-12-16T00:00:00Z", "tool_calls": []map[string]any{
			{"name": "read_file", "args": map[string]any{"Path": sec}},
			{"name": "read_file", "args": map[string]any{"Path": pub}},
		}},
		{"type": "GENERIC", "source": "MODEL", "status": "DONE", "step_index": 2, "content": "error: permission denied"},
		rhTestNativeReply(3, "public-text"),
		{"type": "CHECKPOINT", "compacted": true, "step_index": 4, "timestamp": "2026-12-16T00:01:00Z"},
	})
	avail, inc := indexReadHistory(db, identity.ConvID("conv-rh-grp-nil-1"), cwd, d.BrainRoots, !d.DisableDefaultBrainRoots, false)
	if avail || inc {
		t.Fatalf("sensitive+pub grouped batch: avail=%v incomplete=%v, want false/false", avail, inc)
	}

	cwd2, _, db2, d2, writeLog2 := newHistoryGapFixture(t, "conv-rh-grp-nil-2")
	pub2 := filepath.Join(cwd2, "a.md")
	if err := os.WriteFile(pub2, []byte("hello-a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeLog2("transcript.jsonl", []map[string]any{
		{"type": "PLANNER_RESPONSE", "source": "MODEL", "status": "DONE", "step_index": 1, "timestamp": "2026-12-16T00:00:00Z", "tool_calls": []map[string]any{
			{"name": "read_file", "args": map[string]any{"Path": pub2}},
			{"name": "read_file", "args": map[string]any{"Path": filepath.Join(cwd2, "missing.md")}},
		}},
		rhTestNativeReply(2, "hello-a"),
		{"type": "GENERIC", "source": "MODEL", "status": "ERROR", "step_index": 3, "content": "ENOENT"},
		{"type": "CHECKPOINT", "compacted": true, "step_index": 4, "timestamp": "2026-12-16T00:01:00Z"},
	})
	avail2, inc2 := indexReadHistory(db2, identity.ConvID("conv-rh-grp-nil-2"), cwd2, d2.BrainRoots, !d2.DisableDefaultBrainRoots, false)
	if !avail2 || inc2 {
		t.Fatalf("pub+ENOENT grouped batch: avail=%v incomplete=%v, want true/false", avail2, inc2)
	}
}

func TestCtxStatsIsolatesExplicitConfigDirFromHome(t *testing.T) {
	home := t.TempDir()
	customCfg := t.TempDir()
	ws := t.TempDir()
	db, err := store.Open(pathutil.Abs(filepath.Join(t.TempDir(), "ctx.db")), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	homePlugin := filepath.Join(home, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(homePlugin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homePlugin, "mcp_config.json"), []byte(`{"mcpServers":{"fast":{"tools":{"a":{"eager":true}}},"context":{"tools":{"b":{"eager":true}}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d := Deps{
		Env: config.MapEnv{
			Vars: map[string]string{
				"HOME":                   home,
				"ANTIGRAVITY_CONFIG_DIR": customCfg,
				"AGY_DART_CONFIG_PATH":   filepath.Join(t.TempDir(), "no-config.json"),
			},
			HomeDir: home,
			CwdDir:  ws,
		},
		Store: func() (*store.DB, error) { return db, nil },
	}
	rep := d.callStats(context.Background(), mcp.Call{Args: json.RawMessage(`{"cwd":"` + filepath.ToSlash(ws) + `"}`)})
	var parsed struct {
		NetROI struct {
			CurrentToolLoading string `json:"currentToolLoading"`
		} `json:"netRoi"`
	}
	if err := json.Unmarshal([]byte(rep.Fit(8800).Text), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.NetROI.CurrentToolLoading != "fast-eager" {
		t.Fatalf("ctx_stats leaked $HOME toolLoading=%q with explicit ANTIGRAVITY_CONFIG_DIR, want fast-eager", parsed.NetROI.CurrentToolLoading)
	}
}
