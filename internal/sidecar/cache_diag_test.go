package sidecar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
)

func isoAtSec(sec int) string {
	return time.Date(2026, 10, 25, 10, 0, sec, 0, time.UTC).Format(time.RFC3339)
}

func makeCacheDiagTestHandler(t *testing.T, homeDir string) http.Handler {
	t.Helper()
	const tok = "cache-diag-test-token-0123456789"
	env := config.MapEnv{
		HomeDir: homeDir,
		CwdDir:  homeDir,
		Vars:    map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"},
	}
	page, err := NewPageRenderer(agydart.Dashboard(), "9.9.9-test")
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(ServiceDeps{Env: env, Config: config.NewProvider(env)})
	return NewHandler(svc.Routes(), StandaloneFront(tok), agydart.Dashboard(), page, nil)
}

func postCacheDiag(t *testing.T, h http.Handler, convID string) CacheDiagResponse {
	t.Helper()
	const tok = "cache-diag-test-token-0123456789"
	body := fmt.Sprintf(`{"scope":"conversation","conversationId":%q}`, convID)
	req := httptest.NewRequest(http.MethodPost, "/api/cache-diag", strings.NewReader(body))
	req.Host = "127.0.0.1:8765"
	req.Header.Set("X-Agy-Dart-Token", tok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/cache-diag: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp CacheDiagResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal CacheDiagResponse: %v (body=%s)", err, rec.Body.String())
	}
	return resp
}

func writeJSONLRows(t *testing.T, path string, rows []map[string]any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, row := range rows {
		b, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		sb.Write(b)
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func cloneMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func makeTurnRow(home string, toolCalls ...map[string]any) map[string]any {
	m := map[string]any{
		"type":  "PLANNER_RESPONSE",
		"model": "gemini-4-neon",
		"usage": map[string]any{"input_tokens": 4000, "cache_read_tokens": 96000, "output_tokens": 100},
	}
	if home != "" {
		m["cwd"] = home
	}
	if len(toolCalls) > 0 {
		m["tool_calls"] = toolCalls
	}
	return m
}

func TestCacheDiagFullStreamedAndCompactAgreement(t *testing.T) {
	home := t.TempDir()
	h := makeCacheDiagTestHandler(t, home)
	pay := "node --test tests/pay.js"
	check := map[string]any{"id": "pay", "name": "run_command", "args": map[string]any{"CommandLine": pay, "Cwd": home}}
	readCall := func(id string) map[string]any {
		return map[string]any{"id": id, "name": "read_file", "args": map[string]any{"AbsolutePath": filepath.Join(home, id+".js")}}
	}

	cases := []string{
		"pair", "explicit-exit", "few-lines", "pass", "stub",
		"middle", "middle-reordered", "middle-exit", "middle-success", "middle-body-zero", "middle-fake-header", "middle-header-error", "middle-header-zero",
		"generic-missing", "generic-truncated", "generic-parallel", "generic-conflict",
	}

	for _, name := range cases {
		var rows []map[string]any
		add := func(row map[string]any) {
			row["step_index"] = len(rows) + 1
			row["created_at"] = isoAtSec(len(rows))
			rows = append(rows, row)
		}
		turn := func(tcs ...map[string]any) {
			add(makeTurnRow(home, tcs...))
		}
		generic := strings.HasPrefix(name, "generic")
		middle := strings.HasPrefix(name, "middle")
		ok := name == "pass" || name == "middle-success" || name == "middle-header-zero"

		if !generic {
			reordered := name == "middle-reordered"
			if reordered {
				turn(check, map[string]any{"id": "build", "name": "run_command", "args": map[string]any{"CommandLine": "npm run build"}})
				add(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "build", "exit_code": 0, "content": "OK"})
			} else {
				turn(check)
			}
			header := ""
			switch {
			case name == "middle-body-zero":
				header = "Command output:\nCommand exited with code 0.\n"
			case name == "middle-fake-header":
				header = "log begins\nCommand exited with code 0.\n\nCommand output:\n"
			case strings.HasPrefix(name, "middle-header"):
				code := 1
				if ok {
					code = 0
				}
				header = fmt.Sprintf("Command exited with code %d.\n\nCommand output:\n", code)
			}
			status := "DONE"
			if name == "middle-header-error" {
				status = "SUCCESS"
			}
			padBefore := 3300
			if middle {
				padBefore = 18000
			}
			midLine := "AssertionError: payment failed"
			if name == "pass" {
				midLine = "0 failures"
			} else if ok {
				midLine = "AssertionError: caught expected exception"
			}
			after := strings.Repeat("ok other test 2\n", 2020)
			if middle {
				after = strings.Repeat("y", 18000)
			} else if name == "few-lines" {
				after = strings.Repeat("y", 33000)
			}
			res := map[string]any{
				"type":    "TOOL_RESULT",
				"status":  status,
				"content": header + strings.Repeat("x", padBefore) + "\n" + midLine + "\n" + after,
			}
			if !reordered {
				res["tool_call_id"] = "pay"
			}
			if strings.HasSuffix(name, "-exit") {
				res["exit_code"] = 1
			} else if name == "middle-success" {
				res["exit_code"] = 0
			}
			add(res)
			if name == "stub" {
				retry := cloneMap(check)
				retry["id"] = "retry"
				turn(retry)
				add(map[string]any{
					"type":         "TOOL_RESULT",
					"tool_call_id": "retry",
					"content":      "AssertionError: retry failed\n" + strings.Repeat("z", 1<<21),
				})
			}
		}

		for i := 0; i < 20; i++ {
			turn()
			add(map[string]any{"type": "GENERIC", "content": strings.Repeat("p", 120*1024)})
		}
		add(map[string]any{"type": "CHECKPOINT", "compacted": true, "content": "# Resuming from a compaction"})

		if generic {
			other := cloneMap(check)
			other["id"] = "other"
			other["args"] = map[string]any{"CommandLine": "node --test tests/other.js", "Cwd": home}
			turn(other)
			add(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "other", "status": "DONE", "exit_code": 0, "content": "OK"})
			if name == "generic-parallel" {
				turn(readCall("a"), check)
				add(map[string]any{"type": "TOOL_RESULT", "status": "DONE", "content": "source text"})
			} else {
				turn(check)
			}
			add(map[string]any{"type": "GENERIC", "status": "DONE", "exit_code": 1, "content": "Error: payment failed"})
		} else {
			turn(readCall("a"), readCall("b"))
			add(map[string]any{"type": "TOOL_RESULT", "status": "DONE", "content": "read a"})
			add(map[string]any{"type": "TOOL_RESULT", "status": "DONE", "content": "read b"})
		}
		turn()

		rawFull := make([]json.RawMessage, len(rows))
		for i, r := range rows {
			b, _ := json.Marshal(r)
			rawFull[i] = b
		}
		fullCS := transcript.AnalyzeCheckStatus(rawFull, "")
		wantOutcome := "fail"
		if ok {
			wantOutcome = "pass"
		}
		if fullCS.LatestCheck == nil || fullCS.LatestCheck.Outcome != wantOutcome || fullCS.LatestCheck.Command != pay {
			t.Fatalf("%s full baseline mismatch: %+v", name, fullCS.LatestCheck)
		}

		modes := []string{"compact_full", "stream_full"}
		if name == "stub" {
			modes = []string{"stream_full"}
		}
		for _, mode := range modes {
			t.Run(name+"_"+mode, func(t *testing.T) {
				convID := fmt.Sprintf("dashboard-results-%s-%s", name, mode)
				logs := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
				writeJSONLRows(t, filepath.Join(logs, "transcript_full.jsonl"), rows)
				if mode == "compact_full" {
					compact := make([]map[string]any, len(rows))
					for i, r := range rows {
						cp := cloneMap(r)
						if cp["type"] == "GENERIC" {
							cp["content"] = ""
						}
						compact[i] = cp
					}
					switch name {
					case "generic-truncated":
						compact[len(compact)-2] = map[string]any{"type": "GENERIC", "status": "DONE", "content": "truncated"}
					case "generic-conflict":
						c := makeTurnRow(home, readCall("other"))
						c["step_index"] = 999
						c["created_at"] = isoAtSec(999)
						compact[len(compact)-2] = c
					default:
						count := 2
						if generic && name != "generic-parallel" {
							count = 1
						}
						compact = append(compact[:len(compact)-1-count], compact[len(compact)-1:]...)
					}
					writeJSONLRows(t, filepath.Join(logs, "transcript.jsonl"), compact)
				}

				diag := postCacheDiag(t, h, convID)
				if !diag.TranscriptFound || diag.CheckStatus == nil || diag.TranscriptSampling == nil {
					t.Fatalf("missing diag fields: %+v", diag)
				}
				wantMode := mode
				if name == "generic-conflict" {
					wantMode = "stream_full"
				}
				if diag.TranscriptSampling.Mode != wantMode {
					t.Fatalf("sampling mode=%q, want %q", diag.TranscriptSampling.Mode, wantMode)
				}
				lc := diag.CheckStatus.LatestCheck
				if lc == nil || lc.Command != pay || lc.Outcome != wantOutcome {
					t.Fatalf("latestCheck mismatch: got %+v, want cmd=%q outcome=%q", lc, pay, wantOutcome)
				}
				if len(diag.CheckStatus.UnresolvedFailures) != len(fullCS.UnresolvedFailures) {
					t.Fatalf("unresolved count=%d, want %d", len(diag.CheckStatus.UnresolvedFailures), len(fullCS.UnresolvedFailures))
				}
				if !ok && name != "stub" {
					if lc.FirstErrorLine != fullCS.LatestCheck.FirstErrorLine {
						t.Fatalf("firstErrorLine=%q, want %q", lc.FirstErrorLine, fullCS.LatestCheck.FirstErrorLine)
					}
					if !strings.Contains(lc.ErrorExcerpt, "payment failed") {
						t.Fatalf("errorExcerpt missing payment failed: %q", lc.ErrorExcerpt)
					}
				}
			})
		}
	}
}

func TestCacheDiagLargeTranscriptsPreserveSettledScopes(t *testing.T) {
	home := t.TempDir()
	h := makeCacheDiagTestHandler(t, home)
	pay := "node --test tests/pay.js"
	byName := func(n string) string {
		return "node --test --test-name-pattern=" + strings.Repeat("q", 145) + n + " tests/pay.js"
	}

	type pair struct{ dir, cmd string }
	cases := []struct {
		name     string
		failures []pair
		retry    pair
		want     int
	}{
		{"cwd", []pair{{"a", pay}}, pair{"b", pay}, 1},
		{"filter", []pair{{"a", byName("ADMIN")}}, pair{"a", byName("admin")}, 1},
		{"mixed", []pair{{"a", pay}, {"b", pay}}, pair{"b", pay}, 1},
		{"retry", []pair{{"a", byName("ADMIN")}}, pair{"a", byName("ADMIN")}, 0},
		{"sparse", []pair{{"a", pay}}, pair{"a", pay}, 0},
		{"unindexed", nil, pair{"a", pay}, 1},
		{"unindexed-kept", nil, pair{"a", pay}, 1},
		{"time-only", nil, pair{"a", pay}, 1},
		{"raw-time-only", nil, pair{"a", pay}, 1},
		{"iso-format", nil, pair{"a", pay}, 1},
		{"unindexed-sparse", nil, pair{"a", pay}, 1},
		{"idless-sparse", nil, pair{"a", pay}, 1},
		{"idless-truncated", nil, pair{"a", pay}, 1},
		{"idless-parallel-sparse", nil, pair{"a", pay}, 1},
		{"idless-same-step", nil, pair{"a", pay}, 1},
		{"idless-conflict", nil, pair{"a", pay}, 1},
		{"file", []pair{{"a", byName("ADMIN")}, {"a", byName("admin")}}, pair{"a", pay}, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var rows []map[string]any
			add := func(row map[string]any) {
				row["step_index"] = len(rows) + 1
				row["created_at"] = isoAtSec(len(rows))
				rows = append(rows, row)
			}
			run := func(p pair, ok bool) {
				id := fmt.Sprintf("call-%d", len(rows))
				cmds := []any{map[string]any{"name": "pay", "command": p.cmd, "cwd": filepath.Join(home, p.dir)}}
				add(makeTurnRow("", map[string]any{"id": id, "name": "run_checks", "args": map[string]any{"cwd": home, "commands": cmds}}))
				hdr := "Checks: 0/1 passed, 1 failed"
				tag := "FAIL (exit 1)"
				body := "Error: payment failed"
				if ok {
					hdr = "Checks: 1/1 passed"
					tag = "PASS"
					body = "OK"
				}
				add(map[string]any{
					"type":         "TOOL_RESULT",
					"tool_call_id": id,
					"content":      fmt.Sprintf("%s\n\n## [%s] pay\n$ %s\n%s", hdr, tag, p.cmd, body),
				})
			}

			for _, f := range tc.failures {
				run(f, false)
			}
			for i := 0; i < 2; i++ {
				for j := 0; j < 10; j++ {
					add(makeTurnRow(""))
					add(map[string]any{"type": "GENERIC", "content": strings.Repeat("p", 120*1024)})
				}
				add(map[string]any{"type": "CHECKPOINT", "compacted": true, "content": "# Resuming from a compaction"})
			}
			lastFails := len(tc.failures) == 0
			if lastFails {
				run(pair{"a", "node --test tests/other.js"}, true)
			}
			run(tc.retry, !lastFails)
			if strings.HasPrefix(tc.name, "idless-") {
				delete(rows[len(rows)-1], "tool_call_id")
			}
			if tc.name == "idless-parallel-sparse" {
				planner := rows[len(rows)-2]
				result := rows[len(rows)-1]
				rows = rows[:len(rows)-2]
				prevCalls := rows[len(rows)-2]["tool_calls"].([]map[string]any)
				pCalls := planner["tool_calls"].([]map[string]any)
				rows[len(rows)-2]["tool_calls"] = append(prevCalls, pCalls[0])
				add(result)
			}
			if tc.name == "iso-format" || tc.name == "raw-time-only" {
				delete(rows[len(rows)-2], "step_index")
			}
			if tc.name == "iso-format" {
				rows[len(rows)-2]["created_at"] = "2026-10-25T10:00:00.000Z"
			}
			if strings.HasPrefix(tc.name, "unindexed") {
				delete(rows[len(rows)-2], "step_index")
				delete(rows[len(rows)-2], "created_at")
			}
			add(makeTurnRow(""))

			rawFull := make([]json.RawMessage, len(rows))
			for i, r := range rows {
				b, _ := json.Marshal(r)
				rawFull[i] = b
			}
			fullCS := transcript.AnalyzeCheckStatus(rawFull, home)
			if len(fullCS.UnresolvedFailures) != tc.want {
				t.Fatalf("full unresolved=%d, want %d (%+v)", len(fullCS.UnresolvedFailures), tc.want, fullCS.UnresolvedFailures)
			}

			for _, mode := range []string{"stream_full", "compact_full"} {
				convID := fmt.Sprintf("dashboard-scopes-%s-%s", tc.name, mode)
				logs := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
				writeJSONLRows(t, filepath.Join(logs, "transcript_full.jsonl"), rows)
				if mode == "compact_full" {
					compact := make([]map[string]any, len(rows))
					for i, r := range rows {
						cp := cloneMap(r)
						if cp["type"] == "GENERIC" {
							cp["content"] = ""
						}
						compact[i] = cp
					}
					if tc.name != "idless-parallel-sparse" && tc.name != "unindexed-kept" {
						cp := cloneMap(compact[len(compact)-3])
						cp["tool_calls"] = []any{}
						compact[len(compact)-3] = cp
					}
					if tc.name == "time-only" {
						delete(compact[len(compact)-3], "step_index")
					}
					if tc.name == "raw-time-only" {
						compact[len(compact)-3]["step_index"] = len(compact) - 2
					}
					if tc.name == "iso-format" {
						ts, _ := rows[len(rows)-3]["created_at"].(string)
						compact[len(compact)-3]["created_at"] = strings.Replace(ts, ".000Z", "Z", 1)
					}
					if strings.HasSuffix(tc.name, "sparse") {
						compact = append(compact[:len(compact)-2], compact[len(compact)-1:]...)
					} else {
						compact[len(compact)-2]["content"] = "truncated"
					}
					if tc.name == "idless-truncated" {
						delete(compact[len(compact)-2], "step_index")
					}
					if tc.name == "idless-same-step" || tc.name == "idless-conflict" {
						compact[len(compact)-2]["tool_call_id"] = "unrelated"
					}
					if tc.name == "idless-conflict" {
						delete(compact[len(compact)-2], "step_index")
					}
					writeJSONLRows(t, filepath.Join(logs, "transcript.jsonl"), compact)
				}

				diag := postCacheDiag(t, h, convID)
				if diag.TranscriptSampling == nil || diag.CheckStatus == nil {
					t.Fatalf("%s: missing sampling/checkStatus", mode)
				}
				wantMode := mode
				if tc.name == "idless-conflict" {
					wantMode = "stream_full"
				}
				if diag.TranscriptSampling.Mode != wantMode {
					t.Fatalf("%s: sampling mode=%q, want %q", mode, diag.TranscriptSampling.Mode, wantMode)
				}
				wantTurns := 0
				for _, r := range rows {
					if r["type"] == "PLANNER_RESPONSE" {
						wantTurns++
					}
				}
				if diag.TurnsWithUsage != wantTurns {
					t.Fatalf("%s: turnsWithUsage=%d, want %d", mode, diag.TurnsWithUsage, wantTurns)
				}
				if len(diag.CheckStatus.UnresolvedFailures) != tc.want {
					t.Fatalf("%s: unresolved=%d, want %d", mode, len(diag.CheckStatus.UnresolvedFailures), tc.want)
				}
				wantTestOutcome := "pass"
				if tc.want > 0 {
					wantTestOutcome = "fail"
				}
				if diag.CheckStatus.ChecksByKind["test"].Outcome != wantTestOutcome {
					t.Fatalf("%s: checksByKind.test=%q, want %q", mode, diag.CheckStatus.ChecksByKind["test"].Outcome, wantTestOutcome)
				}
				if strings.HasPrefix(tc.name, "idless-") {
					lc := diag.CheckStatus.LatestCheck
					if lc == nil || lc.Command != pay || !strings.Contains(lc.ErrorExcerpt, "payment failed") {
						t.Fatalf("%s: idless latestCheck mismatch: %+v", mode, lc)
					}
				}
				if tc.name == "filter" {
					lrf := diag.CheckStatus.LatestRealFailure
					lc := diag.CheckStatus.LatestCheck
					if lrf == nil || !strings.HasSuffix(lrf.Command, "ADMIN tests/pay.js") {
						t.Fatalf("%s: filter latestRealFailure=%+v", mode, lrf)
					}
					if lc == nil || !strings.HasSuffix(lc.Command, "admin tests/pay.js") {
						t.Fatalf("%s: filter latestCheck=%+v", mode, lc)
					}
					if len(lrf.Command) > 140 {
						t.Fatalf("%s: filter command len=%d > 140", mode, len(lrf.Command))
					}
				}
			}
		})
	}
}

func TestHandleResumeRedactsSeededCheckpointSecrets(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "ctx.db")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	secret := "sk-ant-api03-UISECRET9876543210abcdef12"
	slotJSON, err := json.Marshal(map[string]any{
		"command":        "TOKEN=" + secret + " node --test tests/ui.test.js",
		"name":           "TOKEN=" + secret,
		"ok":             false,
		"outcome":        "fail",
		"exitCode":       nil,
		"summary":        "failed with " + secret,
		"failureExcerpt": "Error: " + secret,
		"at":             "2026-12-19T00:00:00Z",
		"unresolvedFailures": []map[string]any{
			{
				"kind":           "test",
				"name":           "earlier-ui-check",
				"command":        "TOKEN=" + secret + " node --test tests/ui-earlier.test.js",
				"checkKey":       "test:node-test:tests/ui-earlier.test.js",
				"exitCode":       nil,
				"failureExcerpt": "Error: " + secret,
				"at":             "2026-12-19T00:00:00Z",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordModifiedFile(identity.SessionID("conv-resume-redact"), []string{filepath.Join(dir, "a.ts")}, dir, "edit_file"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// Seed unredacted legacy JSON directly into SQLite (simulating pre-upgrade DB rows).
	rawSQL, err := sqlite.Open(dbPath, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawSQL.Exec("UPDATE session_checkpoints SET last_test_json = ? WHERE session_id = ?", string(slotJSON), "conv-resume-redact"); err != nil {
		_ = rawSQL.Close()
		t.Fatal(err)
	}
	_ = rawSQL.Close()

	rawDB, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rawDB.Close() }()
	svc := NewService(ServiceDeps{DB: rawDB})
	resp, err := svc.handleResume(context.Background(), nil, map[string]any{
		"scope":          "conversation",
		"conversationId": "conv-resume-redact",
	})
	if err != nil {
		t.Fatalf("handleResume: %v", err)
	}
	rawJSON, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawJSON), "UISECRET987654") || strings.Contains(string(rawJSON), "sk-ant-api03") {
		t.Fatalf("/api/resume leaked secret from seeded SQLite row: %s", string(rawJSON))
	}

	// Also verify positional / unknown-flag secrets recorded via RecordVerification never leak into checkKey or batchKeys.
	realTok := "sk-ant-api03-REALTOKENFLAG1234567890abcdef"
	realGhp := "ghp_REALGHPFLAG1234567890abcdefghijklmnop"
	passed := false
	code := 1
	batchCmds := []store.BatchCheckItem{
		{Name: "node-token-space", Command: "node --test tests/a.test.js --token " + realTok, ExitCode: &code, FailureExcerpt: "AssertionError: fail"},
		{Name: "go-test-args", Command: "go test ./... -args " + realGhp, ExitCode: &code, FailureExcerpt: "FAIL"},
		{Name: "node-inline-bearer", Command: `node --test tests/b.test.js --header "Bearer ` + realTok + `"`, ExitCode: &code, FailureExcerpt: "AssertionError: fail"},
	}
	if _, err := rawDB.RecordVerification(identity.SessionID("conv-checkkey-redact"), store.Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Command:         batchCmds[0].Command,
		Passed:          &passed,
		Outcome:         "fail",
		ExitCode:        &code,
		Worktree:        dir,
		BatchCommands:   batchCmds,
		FailedCommands:  batchCmds,
		BatchTotalCount: len(batchCmds),
	}); err != nil {
		t.Fatal(err)
	}
	resp2, err := svc.handleResume(context.Background(), nil, map[string]any{
		"scope":          "conversation",
		"conversationId": "conv-checkkey-redact",
	})
	if err != nil {
		t.Fatalf("handleResume checkKey: %v", err)
	}
	rawJSON2, err := json.Marshal(resp2)
	if err != nil {
		t.Fatal(err)
	}
	lower2 := strings.ToLower(string(rawJSON2))
	for _, needle := range []string{"realtokenflag", "realghpflag", "sk-ant-", "ghp_"} {
		if strings.Contains(lower2, needle) {
			t.Fatalf("/api/resume leaked %q in checkKey/batchKeys: %s", needle, string(rawJSON2))
		}
	}
}

func TestCacheDiagMixedOrchestratorKeepsPrimaryWindowAndWatermark(t *testing.T) {
	home := t.TempDir()
	h := makeCacheDiagTestHandler(t, home)
	convID := "conv-mixed-orchestrator"
	logs := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
	rows := []map[string]any{
		{
			"step_index":      0,
			"created_at":      isoAtSec(1),
			"type":            "PLANNER_RESPONSE",
			"model":           "gemini-pro-orchestrator",
			"agent":           "orchestrator",
			"maxTokenLimit":   512000,
			"maxOutputTokens": 8192,
			"input_tokens":    6000,
			"output_tokens":   20,
		},
		{
			"step_index":      1,
			"created_at":      isoAtSec(2),
			"type":            "PLANNER_RESPONSE",
			"source":          "SUBAGENT",
			"model":           "gemini-pro-orchestrator",
			"maxTokenLimit":   1000000,
			"maxOutputTokens": 16384,
			"input_tokens":    477000,
			"output_tokens":   30,
		},
	}
	writeJSONLRows(t, filepath.Join(logs, "transcript.jsonl"), rows)

	diag := postCacheDiag(t, h, convID)
	if !diag.TranscriptFound {
		t.Fatalf("expected transcriptFound=true")
	}
	if diag.ModelProfile.WindowTokens != 512000 {
		t.Fatalf("windowTokens=%d, want 512000", diag.ModelProfile.WindowTokens)
	}
	if diag.Watermark != "ok" {
		t.Fatalf("watermark=%q, want ok", diag.Watermark)
	}
}

func TestCacheDiagWorkerCheckFollowsConversation(t *testing.T) {
	home := t.TempDir()
	h := makeCacheDiagTestHandler(t, home)
	turn := makeTurnRow(home, map[string]any{
		"id": "a", "name": "run_command", "args": map[string]any{"CommandLine": "go test ./..."},
	})
	turn["isSwarmWorker"], turn["conversationId"] = true, "job-a"
	result := map[string]any{
		"type": "TOOL_RESULT", "tool_call_id": "a", "exit_code": 1, "content": "FAIL",
		"isSwarmWorker": true, "conversationId": "job-a",
	}
	for _, id := range []string{"job-a", "job-b"} {
		path := filepath.Join(home, ".gemini", "antigravity", "brain", id, "transcript.jsonl")
		writeJSONLRows(t, path, []map[string]any{turn, result})
	}
	own := postCacheDiag(t, h, "job-a").CheckStatus
	if own == nil || own.LatestCheck == nil || own.LatestCheck.Outcome != "fail" {
		t.Fatal("job-a lost its own failed check")
	}
	other := postCacheDiag(t, h, "job-b").CheckStatus
	if other == nil || other.LatestCheck != nil || len(other.UnresolvedFailures) != 0 {
		t.Fatal("job-b inherited a check from job-a")
	}
}

func TestCacheDiagReturnsKPIsIdleSecTurnsAndComposition(t *testing.T) {
	home := t.TempDir()
	h := makeCacheDiagTestHandler(t, home)
	convID := "conv-kpi-diag-1"
	now := time.Now().UTC()
	t0 := now.Add(-15 * time.Minute).Format(time.RFC3339)
	t1 := now.Add(-14 * time.Minute).Format(time.RFC3339)
	t2 := now.Add(-3 * time.Minute).Format(time.RFC3339)

	rows := []map[string]any{
		{"step_index": 1, "type": "USER_INPUT", "created_at": t0, "content": "<USER_REQUEST>Check cache KPIs</USER_REQUEST>"},
		{
			"step_index": 2, "type": "PLANNER_RESPONSE", "model": "gemini-4-neon", "created_at": t0,
			"content": "reading",
			"tool_calls": []map[string]any{
				{"id": "r1", "name": "read_file", "args": map[string]any{"Path": "a.go"}},
				{"id": "c1", "name": "run_command", "args": map[string]any{"CommandLine": "go test ./..."}},
			},
			"usage": map[string]any{"input_tokens": 50000, "cache_read_tokens": 0, "output_tokens": 100, "thinking_tokens": 800},
		},
		{"step_index": 3, "type": "TOOL_RESULT", "tool_call_id": "r1", "created_at": t0, "content": strings.Repeat("a", 800)},
		{"step_index": 4, "type": "TOOL_RESULT", "tool_call_id": "c1", "created_at": t0, "content": strings.Repeat("b", 400)},
		{
			"step_index": 5, "type": "PLANNER_RESPONSE", "model": "gemini-4-neon", "created_at": t1,
			"content": "warm hit",
			"usage":   map[string]any{"input_tokens": 4000, "cache_read_tokens": 56000, "output_tokens": 100},
		},
		{
			"step_index": 6, "type": "PLANNER_RESPONSE", "model": "gemini-4-neon", "created_at": t2,
			"content": "ttl cold miss",
			"usage":   map[string]any{"input_tokens": 65000, "cache_read_tokens": 0, "output_tokens": 100},
		},
	}
	logs := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
	writeJSONLRows(t, filepath.Join(logs, "transcript_full.jsonl"), rows)

	diag := postCacheDiag(t, h, convID)
	if !diag.TranscriptFound || diag.TurnsWithUsage != 3 {
		t.Fatalf("unexpected transcript status: %+v", diag)
	}
	if diag.CacheHitRatePct == nil || *diag.CacheHitRatePct <= 0 {
		t.Fatalf("expected positive cacheHitRatePct, got %+v", diag.CacheHitRatePct)
	}
	if diag.BustCount == nil || *diag.BustCount != 1 {
		t.Fatalf("expected bustCount=1, got %+v", diag.BustCount)
	}
	if diag.RePrefillWasteTokens == nil || *diag.RePrefillWasteTokens != 60000 {
		t.Fatalf("expected rePrefillWasteTokens=60000, got %+v", diag.RePrefillWasteTokens)
	}
	if diag.LatestBustReason != "ttl_idle_expiry" {
		t.Fatalf("expected latestBustReason=ttl_idle_expiry, got %q", diag.LatestBustReason)
	}
	if diag.IdleSec == nil || *diag.IdleSec < 120 {
		t.Fatalf("expected idleSec >= 120 from last planner timestamp, got %+v", diag.IdleSec)
	}
	if len(diag.RecentTurns) != 3 || !diag.RecentTurns[2].Busted {
		t.Fatalf("unexpected recentTurns: %+v", diag.RecentTurns)
	}
	if diag.CompositionBreakdown["file_reads"] != 200 || diag.CompositionBreakdown["tool_results"] != 100 || diag.CompositionBreakdown["thinking"] != 800 {
		t.Fatalf("unexpected compositionBreakdown: %+v", diag.CompositionBreakdown)
	}
	if _, leaked := diag.CompositionBreakdown["other"]; leaked {
		t.Fatalf("unexpected non-UI key in compositionBreakdown: %+v", diag.CompositionBreakdown)
	}
}
