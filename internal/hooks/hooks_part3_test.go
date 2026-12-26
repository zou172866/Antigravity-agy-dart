package hooks

import (
	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPostToolUseRunChecksFailFastSkippedAndCancelled(t *testing.T) {
	tmp := t.TempDir()
	dbAbs := pathutil.Abs(filepath.Join(tmp, "context.db"))
	db, err := store.Open(dbAbs, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	env := config.MapEnv{
		Vars:    map[string]string{"AGY_DART_DB_PATH": string(dbAbs)},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	cases := []struct {
		name     string
		sessID   string
		tailLine string
	}{
		{
			name:     "skipped",
			sessID:   "sess-rc-ff-skipped",
			tailLine: "- [SKIPPED] second (`node second.mjs`): skipped (failFast)",
		},
		{
			name:     "cancelled",
			sessID:   "sess-rc-ff-cancelled",
			tailLine: "- [CANCELLED 12ms] second (`node second.mjs`): cancelled (failFast)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := "Checks: 0/2 passed, 2 failed (wall: 15ms)\n\n" +
				"## [FAIL (exit 4) 10ms] first\n" +
				"$ node first.mjs\n" +
				"FF_FIRST_4\n\n" +
				tc.tailLine
			code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
				"conversationId": tc.sessID,
				"cwd":            tmp,
				"toolCall": map[string]any{
					"name": "run_checks",
					"args": map[string]any{
						"cwd":      tmp,
						"failFast": true,
						"commands": []any{
							map[string]any{"name": "first", "command": "node first.mjs"},
							map[string]any{"name": "second", "command": "node second.mjs"},
						},
					},
				},
				"toolResponse": map[string]any{
					"isError": false,
					"content": []any{
						map[string]any{"type": "text", "text": text},
					},
				},
			}, env)
			assertSingleJSONLineZeroStderr(t, code, out, errStr)

			db, err := store.Open(dbAbs, store.MustExist, store.HookProfile)
			if err != nil {
				t.Fatal(err)
			}
			cp, err := db.Checkpoint(identity.SessionID(tc.sessID))
			_ = db.Close()
			if err != nil {
				t.Fatal(err)
			}
			if cp.LastTest == nil || cp.LastTest.Outcome != "fail" || cp.LastTest.MissingDetails {
				t.Fatalf("expected LastTest outcome=fail with MissingDetails=false, got %+v", cp.LastTest)
			}
			if cp.LastTest.ExitCode == nil || *cp.LastTest.ExitCode != 4 {
				t.Fatalf("expected LastTest.ExitCode=4, got %v", cp.LastTest.ExitCode)
			}
			if !strings.Contains(cp.LastTest.FailureExcerpt, "FF_FIRST_4") {
				t.Fatalf("expected LastTest.FailureExcerpt to contain FF_FIRST_4, got %q", cp.LastTest.FailureExcerpt)
			}
			if cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
				t.Fatalf("expected ONLY 1 unresolved failure (first), got %+v", cp.LastTest)
			}
			uf := cp.LastTest.UnresolvedFailures[0]
			if uf.Name != "first" || uf.Command != "node first.mjs" || uf.MissingDetails {
				t.Fatalf("unexpected unresolved failure: %+v", uf)
			}
			if uf.ExitCode == nil || *uf.ExitCode != 4 {
				t.Fatalf("expected unresolved exitCode=4, got %v", uf.ExitCode)
			}
			if !strings.Contains(uf.FailureExcerpt, "FF_FIRST_4") || strings.Contains(uf.FailureExcerpt, "second") {
				t.Fatalf("expected unresolved FailureExcerpt to contain ONLY FF_FIRST_4, got %q", uf.FailureExcerpt)
			}
		})
	}
}

func TestPreInvocationCompactAnchorNodeEnvelopeInterop(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "context.db")
	txPath := filepath.Join(ws, "transcript.jsonl")

	if err := os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	txLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"content":"<USER_REQUEST>Do not touch go.mod</USER_REQUEST>"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"id":"r1","name":"read_file","arguments":{"Path":"main.go"}}]}`,
		`{"type":"CHECKPOINT","step_index":2,"compacted":true,"created_at":"2026-01-01T00:05:00Z","content":"compacted"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(txLines), 0o644); err != nil {
		t.Fatal(err)
	}

	convID := "conv-node-anchor-interop"
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Update(t.Context(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyCompactAnchorInjected(identity.ConvID(convID)), `{"v":"exp:at:2","ts":1734400000000}`)
	}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH": dbPath,
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"transcriptPath": txPath,
		"invocationNum":  0,
	}, env)
	assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if strings.TrimSpace(out) != "{}" {
		t.Fatalf("expected Node compact_anchor_injected envelope to suppress double injection, got %s", out)
	}

	// Fresh conversation without prior marker writes Node-compatible {"v":"<sig>","ts":...} envelope.
	convFresh := "conv-node-anchor-fresh"
	code, out, errStr = runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": convFresh,
		"cwd":            ws,
		"transcriptPath": txPath,
		"invocationNum":  0,
	}, env)
	assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if !strings.Contains(out, "[agy-dart post-compact anchor]") {
		t.Fatalf("expected post-compact anchor injection for fresh conv, got %s", out)
	}
	db, err = store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rawMeta, ok, err := store.GetMeta(db.Q, store.KeyCompactAnchorInjected(identity.ConvID(convFresh)))
	if err != nil || !ok {
		t.Fatalf("expected compact_anchor_injected meta to be written, ok=%v err=%v", ok, err)
	}
	var envCheck struct {
		V  string `json:"v"`
		Ts int64  `json:"ts"`
	}
	if err := json.Unmarshal([]byte(rawMeta), &envCheck); err != nil || envCheck.V == "" || envCheck.Ts <= 0 {
		t.Fatalf("expected Node-compatible {\"v\":string,\"ts\":int64} envelope, got %q (err=%v)", rawMeta, err)
	}
}

func TestPreToolUseShellDumpLimiterAndPrefixHardening(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "big.txt"), bytes.Repeat([]byte("A"), 20000), 0o644); err != nil {
		t.Fatal(err)
	}
	secretDir := filepath.Join(ws, "real_secret_dir")
	if err := os.MkdirAll(secretDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secretDir, ".env"), []byte("SECRET=123\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_SENSITIVE_FILE_GUARD": "deny",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}

	runDialect := func(dialect, cmd string) (map[string]any, string) {
		t.Helper()
		var payload map[string]any
		if dialect == "agy" {
			payload = map[string]any{
				"conversationId": "c-hardening",
				"cwd":            ws,
				"toolCall": map[string]any{
					"name": "run_command",
					"args": map[string]any{"CommandLine": cmd},
				},
			}
		} else {
			payload = map[string]any{
				"hook_event_name": "PreToolUse",
				"session_id":      "sess-hardening",
				"cwd":             ws,
				"tool_name":       "Bash",
				"tool_input": map[string]any{
					"command": cmd,
				},
			}
		}
		code, out, errStr := runHookJSON(t, PreToolUse, payload, env)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if dialect == "agy" {
			dec, _ := m["decision"].(string)
			return m, dec
		}
		if hso, ok := m["hookSpecificOutput"].(map[string]any); ok {
			dec, _ := hso["permissionDecision"].(string)
			return m, dec
		}
		return m, "allow"
	}

	denyCases := []string{
		`cat big.txt | head --lines=999999`,
		`cat big.txt | tail --lines=+1`,
		`cat big.txt | head -n 500K`,
		`cat big.txt | head -c 10M`,
		`cat big.txt | head -n -0`,
		`cat big.txt | head -n -1`,
		`cat big.txt | head -c -1`,
		`cat big.txt | head --lines -0`,
		`cat big.txt | head --lines=-1`,
		`cat big.txt | head -n-1`,
		`cat big.txt | head -qn -0`,
		`cat big.txt | head -qn 999999`,
		`cat big.txt | head -qc 10M`,
		`cat big.txt | tail -qn +1`,
		`cat big.txt | head -vn 999999`,
		`cat big.txt | head -qzn 999999`,
		`cat big.txt | Select-Object -Skip 0`,
		`cat big.txt | Select-Object -Property *`,
		`\cat real_secret_dir/.env`,
		`c"a"t real_secret_dir/.env`,
		`'c'at real_secret_dir/.env`,
		`c\at real_secret_dir/.env`,
		`g"c" real_secret_dir/.env`,
	}

	allowCases := []string{
		`cat big.txt | head -n 50`,
		`cat big.txt | head -50`,
		`cat big.txt | head --lines=50`,
		`cat big.txt | head -c 4K`,
		`cat big.txt | head -q`,
		`cat big.txt | head -qn 50`,
		`cat big.txt | head -qc 4K`,
		`cat big.txt | tail -qn 20`,
		`cat big.txt | Select-Object -First 50`,
	}

	for _, dialect := range []string{"agy", "cc"} {
		for _, cmd := range denyCases {
			m, dec := runDialect(dialect, cmd)
			if dec != "deny" {
				t.Fatalf("[%s] %q expected deny, got dec=%q full=%v", dialect, cmd, dec, m)
			}
		}
		for _, cmd := range allowCases {
			m, dec := runDialect(dialect, cmd)
			if dec != "allow" {
				t.Fatalf("[%s] %q expected allow, got dec=%q full=%v", dialect, cmd, dec, m)
			}
		}
	}
}
