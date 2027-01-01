package hooks

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
)

// TestShellSecurityMatrix12Combinations covers all 12 combinations of:
//
//	{SensitiveFileGuard: off, warn, deny} × {Inspectable: true, false} × {sensitive target hit, large dump hit}
//
// verifying both decision semantics and the 0-SQLite invariant for off/deny/dump-protection paths.
func TestShellSecurityMatrix12Combinations(t *testing.T) {
	ws := t.TempDir()
	envPath := filepath.Join(ws, ".env")
	if err := os.WriteFile(envPath, []byte("SECRET_KEY=topsecret123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bigPath := filepath.Join(ws, "big.log")
	if err := os.WriteFile(bigPath, bytes.Repeat([]byte("0123456789abcdef\n"), 4500), 0o644); err != nil {
		t.Fatal(err)
	}

	type matrixCase struct {
		name           string
		guard          string
		inspectable    bool
		targetKind     string
		cmd            string
		wantStrike1    string
		wantStrike2    string // optional: checked when non-empty (warn mode)
		wantZeroSQLite bool
		wantReasonSub  string
		wantStrike2Sub string
	}

	cases := []matrixCase{
		// SensitiveFileGuard = off (4 cases)
		{
			name:           "off_inspectable_true_sensitive",
			guard:          "off",
			inspectable:    true,
			targetKind:     "sensitive",
			cmd:            `cat .env`,
			wantStrike1:    "allow",
			wantZeroSQLite: true,
		},
		{
			name:           "off_inspectable_true_large_dump",
			guard:          "off",
			inspectable:    true,
			targetKind:     "large_dump",
			cmd:            `cat big.log`,
			wantStrike1:    "deny",
			wantZeroSQLite: true,
			wantReasonSub:  "[agy-dart protection]",
		},
		{
			name:           "off_inspectable_false_sensitive",
			guard:          "off",
			inspectable:    false,
			targetKind:     "sensitive",
			cmd:            `cat $(printf .env) | head -n 5`,
			wantStrike1:    "allow",
			wantZeroSQLite: true,
		},
		{
			name:           "off_inspectable_false_large_dump",
			guard:          "off",
			inspectable:    false,
			targetKind:     "large_dump",
			cmd:            `cat $'big.log'`,
			wantStrike1:    "deny",
			wantZeroSQLite: true,
			wantReasonSub:  "[agy-dart protection]",
		},

		// SensitiveFileGuard = warn (4 cases)
		{
			name:           "warn_inspectable_true_sensitive",
			guard:          "warn",
			inspectable:    true,
			targetKind:     "sensitive",
			cmd:            `cat .env`,
			wantStrike1:    "deny",
			wantStrike2:    "allow",
			wantZeroSQLite: false,
			wantReasonSub:  "warning",
		},
		{
			name:           "warn_inspectable_true_large_dump",
			guard:          "warn",
			inspectable:    true,
			targetKind:     "large_dump",
			cmd:            `cat big.log`,
			wantStrike1:    "deny",
			wantZeroSQLite: true,
			wantReasonSub:  "[agy-dart protection]",
		},
		{
			name:           "warn_inspectable_false_sensitive",
			guard:          "warn",
			inspectable:    false,
			targetKind:     "sensitive",
			cmd:            `cat $(printf .env) | head -n 5`,
			wantStrike1:    "deny",
			wantStrike2:    "allow",
			wantZeroSQLite: false,
			wantReasonSub:  "warning",
		},
		{
			name:           "warn_inspectable_false_large_dump",
			guard:          "warn",
			inspectable:    false,
			targetKind:     "large_dump",
			cmd:            `cat $'big.log'`,
			wantStrike1:    "deny",
			wantStrike2:    "deny",
			wantZeroSQLite: true,
			wantReasonSub:  "[agy-dart protection]",
			wantStrike2Sub: "[agy-dart protection]",
		},

		// SensitiveFileGuard = deny (4 cases)
		{
			name:           "deny_inspectable_true_sensitive",
			guard:          "deny",
			inspectable:    true,
			targetKind:     "sensitive",
			cmd:            `cat .env`,
			wantStrike1:    "deny",
			wantZeroSQLite: true,
			wantReasonSub:  "[agy-dart sensitive-file]",
		},
		{
			name:           "deny_inspectable_true_large_dump",
			guard:          "deny",
			inspectable:    true,
			targetKind:     "large_dump",
			cmd:            `cat big.log`,
			wantStrike1:    "deny",
			wantZeroSQLite: true,
			wantReasonSub:  "[agy-dart protection]",
		},
		{
			name:           "deny_inspectable_false_sensitive",
			guard:          "deny",
			inspectable:    false,
			targetKind:     "sensitive",
			cmd:            `cat $(printf .env)`,
			wantStrike1:    "deny",
			wantZeroSQLite: true,
			wantReasonSub:  "[agy-dart sensitive-file]",
		},
		{
			name:           "deny_inspectable_false_large_dump",
			guard:          "deny",
			inspectable:    false,
			targetKind:     "large_dump",
			cmd:            `cat $'big.log'`,
			wantStrike1:    "deny",
			wantZeroSQLite: true,
		},
	}

	if len(cases) != 12 {
		t.Fatalf("expected 12 matrix combinations, got %d", len(cases))
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Verify parser Inspectable classification matches the test cell.
			analysis := security.AnalyzeShell(tc.cmd, security.ShellAuto)
			if analysis.Inspectable != tc.inspectable {
				t.Fatalf("AnalyzeShell(%q).Inspectable = %v, want %v", tc.cmd, analysis.Inspectable, tc.inspectable)
			}

			dbPath := filepath.Join(t.TempDir(), "ctx.db")
			env := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   tc.guard,
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
					"AGY_DART_DISABLE_CLI_FILTER":     "1",
				},
				HomeDir: ws,
				CwdDir:  ws,
			}
			payload := map[string]any{
				"conversationId": "conv-matrix-" + tc.name,
				"cwd":            ws,
				"toolCall": map[string]any{
					"name": "run_command",
					"args": map[string]any{"CommandLine": tc.cmd},
				},
			}

			code, out, errStr := runHookJSON(t, PreToolUse, payload, env)
			m1 := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m1["decision"] != tc.wantStrike1 {
				t.Fatalf("strike 1 decision=%v, want %q (full=%v)", m1["decision"], tc.wantStrike1, m1)
			}
			if tc.wantReasonSub != "" {
				reason, _ := m1["reason"].(string)
				if !strings.Contains(reason, tc.wantReasonSub) {
					t.Fatalf("strike 1 reason=%q, want substring %q", reason, tc.wantReasonSub)
				}
			}

			if tc.wantStrike2 != "" {
				code, out, errStr = runHookJSON(t, PreToolUse, payload, env)
				m2 := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				if m2["decision"] != tc.wantStrike2 {
					t.Fatalf("strike 2 decision=%v, want %q (full=%v)", m2["decision"], tc.wantStrike2, m2)
				}
				if tc.wantStrike2Sub != "" {
					reason, _ := m2["reason"].(string)
					if !strings.Contains(reason, tc.wantStrike2Sub) {
						t.Fatalf("strike 2 reason=%q, want substring %q", reason, tc.wantStrike2Sub)
					}
				}
			}

			if tc.wantZeroSQLite {
				if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
					t.Fatalf("expected 0-SQLite for %s, but DB %s exists", tc.name, dbPath)
				}
			}
		})
	}
}

func TestP0SecurityVectorsAndBenignComplexDevCommands(t *testing.T) {
	ws := t.TempDir()
	subDir := filepath.Join(ws, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("SECRET_TOKEN=supersecret123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, ".env"), []byte("SUB_SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "big.log"), bytes.Repeat([]byte("x"), 70*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("# README\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := func(guard, cmd string) (map[string]any, string) {
		t.Helper()
		dbPath := filepath.Join(t.TempDir(), "ctx.db")
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                dbPath,
				"AGY_DART_SENSITIVE_FILE_GUARD":   guard,
				"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				"AGY_DART_DISABLE_CLI_FILTER":     "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-p0",
			"cwd":            ws,
			"toolCall": map[string]any{
				"name": "run_command",
				"args": map[string]any{"CommandLine": cmd},
			},
		}, env)
		return assertSingleJSONLineZeroStderr(t, code, out, errStr), dbPath
	}

	// P0 #1, #2, #3 + PowerShell cd/Set-Location + backtick quotes: all MUST deny with 0-SQLite.
	denyCases := []struct {
		name  string
		guard string
		cmd   string
	}{
		{"p0_1_time_empty_cat_env", "deny", `time; cat .env`},
		{"p0_1_coproc_empty_cat_env", "deny", `coproc; cat .env`},
		{"p0_1_coproc_empty_cat_big_off", "off", `coproc; cat big.log`},
		{"p0_2_ansic_big_log_guard_off", "off", `cat $'big.log'`},
		{"p0_2_env_s_cat_big_log_guard_off", "off", `env -S 'cat big.log'`},
		{"p0_2_cmd_subst_cat_big_log_guard_off", "off", `cat $(printf big.log)`},
		{"p0_3_cmd_subst_cat_env_guard_deny", "deny", `cat $(printf .env)`},
		{"p0_3_cmd_subst_cat_env_headed_guard_deny", "deny", `cat $(printf .env) | head -n 5`},
		{"p0_3_proc_subst_cat_env_guard_deny", "deny", `cat <(cat .env)`},
		{"ps_set_location_trailing_backslash_quote", "deny", `Set-Location "` + subDir + `\"; Get-Content .env`},
		{"ps_cd_trailing_backslash_quote", "deny", `cd "` + subDir + `\"; cat .env`},
		{"ps_set_location_nested_subexpr", "deny", `Set-Location $(Get-Content .env)`},
		{"ps_cd_nested_paren", "deny", `cd (Get-Content .env)`},
		{"ps_backtick_double_quote_chain", "deny", "Get-Content \"foo`\"bar\"; Get-Content .env"},
	}
	for _, tc := range denyCases {
		t.Run(tc.name, func(t *testing.T) {
			m, dbPath := run(tc.guard, tc.cmd)
			if m["decision"] != "deny" {
				t.Fatalf("guard=%s cmd=%q: expected deny, got %v", tc.guard, tc.cmd, m)
			}
			if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
				t.Fatalf("guard=%s cmd=%q: expected 0-SQLite, found %s", tc.guard, tc.cmd, dbPath)
			}
		})
	}

	// Common benign complex dev commands without sensitive targets or huge dumps MUST pass cleanly.
	benignComplex := []string{
		`echo $(git rev-parse --short HEAD)`,
		`diff <(git show HEAD:a.go) <(git show HEAD~1:a.go)`,
		`cat $(git rev-parse --show-toplevel)/README.md | head -n 5`,
		`time; echo ok`,
		`Set-Location "` + subDir + `\"; echo ok`,
	}
	for _, guard := range []string{"off", "warn", "deny"} {
		for _, cmd := range benignComplex {
			t.Run("benign_"+guard+"_"+cmd[:min(len(cmd), 20)], func(t *testing.T) {
				m, dbPath := run(guard, cmd)
				if m["decision"] != "allow" {
					t.Fatalf("guard=%s benign cmd=%q: expected allow, got %v", guard, cmd, m)
				}
				if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
					t.Fatalf("guard=%s benign cmd=%q: unexpectedly created SQLite DB %s", guard, cmd, dbPath)
				}
			})
		}
	}
}

func TestShellInspectPanicRecoveryDegradesFailClosed(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "big.log"), bytes.Repeat([]byte("y"), 70*1024), 0o644); err != nil {
		t.Fatal(err)
	}

	orig := shellAnalyzeFn
	shellAnalyzeFn = func(string, security.Shell) security.ShellAnalysis {
		panic("simulated nil AST panic")
	}
	t.Cleanup(func() { shellAnalyzeFn = orig })

	for _, tc := range []struct {
		name  string
		guard string
		cmd   string
		want  string
	}{
		{"panic_fallback_sensitive_deny", "deny", `cat .env`, "deny"},
		{"panic_fallback_cmd_subst_sensitive_deny", "deny", `cat $(printf .env)`, "deny"},
		{"panic_fallback_large_dump_guard_off", "off", `cat $'big.log'`, "deny"},
		{"panic_fallback_benign_allows", "deny", `echo hello`, "allow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "ctx.db")
			env := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   tc.guard,
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
					"AGY_DART_DISABLE_CLI_FILTER":     "1",
				},
				HomeDir: ws,
				CwdDir:  ws,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-panic-" + tc.name,
				"cwd":            ws,
				"toolCall": map[string]any{
					"name": "run_command",
					"args": map[string]any{"CommandLine": tc.cmd},
				},
			}, env)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != tc.want {
				t.Fatalf("%s: expected decision=%q (never fail-open {}), got %v", tc.name, tc.want, m)
			}
			if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
				t.Fatalf("%s: expected 0-SQLite on panic fallback, found %s", tc.name, dbPath)
			}
		})
	}
}

func TestWarnModeFailClosedOnDBOpenOrQueryFailure(t *testing.T) {
	ws := t.TempDir()
	envPath := filepath.Join(ws, ".env")
	if err := os.WriteFile(envPath, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Unopenable DB path (a directory cannot be opened as a SQLite file):
	//    warn mode MUST return decision=deny (Fail-Closed), never Fail-Open `{}`.
	unopenableDBDir := t.TempDir()
	envBadDB := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                unopenableDBDir,
			"AGY_DART_SENSITIVE_FILE_GUARD":   "warn",
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
			"AGY_DART_DISABLE_CLI_FILTER":     "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}

	for _, tc := range []struct {
		name    string
		payload map[string]any
	}{
		{
			name: "run_command_cat_env",
			payload: map[string]any{
				"conversationId": "conv-warn-bad-db-cmd",
				"cwd":            ws,
				"toolCall": map[string]any{
					"name": "run_command",
					"args": map[string]any{"CommandLine": `cat .env`},
				},
			},
		},
		{
			name: "run_command_cmd_subst_env",
			payload: map[string]any{
				"conversationId": "conv-warn-bad-db-subst",
				"cwd":            ws,
				"toolCall": map[string]any{
					"name": "run_command",
					"args": map[string]any{"CommandLine": `cat $(printf .env) | head -n 5`},
				},
			},
		},
		{
			name: "read_file_env",
			payload: map[string]any{
				"conversationId": "conv-warn-bad-db-read",
				"cwd":            ws,
				"toolCall": map[string]any{
					"name": "read_file",
					"args": map[string]any{"Path": envPath},
				},
			},
		},
	} {
		t.Run("open_error_"+tc.name, func(t *testing.T) {
			code, out, errStr := runHookJSON(t, PreToolUse, tc.payload, envBadDB)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "deny" {
				t.Fatalf("warn mode with unopenable DB must fail closed (deny), got %v", m)
			}
		})
	}

	// 2. Query failure on an already-closed DB handle in Slow path MUST fail closed (deny).
	dbPath := filepath.Join(t.TempDir(), "closed.db")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	rt := &Runtime{
		Config: config.Snapshot{
			SensitiveFileGuard: "warn",
			ReadHook:           true,
			ShellDumpMaxBytes:  defaultShellDumpMaxBytes,
		},
		Env: config.MapEnv{HomeDir: ws, CwdDir: ws},
		Now: func() int64 { return 1000 },
	}
	cmdCall := Call{
		CwdRaw: ws,
		Cwd:    pathutil.Abs(ws),
		Tool:   &ToolCall{Name: "run_command", Args: map[string]any{"CommandLine": `cat .env`}},
	}
	cmdCall.ID.Session = "sess-closed-db"
	if v := handleCommandSlow(rt, cmdCall, db); v.decision != "deny" {
		t.Fatalf("handleCommandSlow with closed DB in warn mode must fail closed (deny), got %+v", v)
	}

	readCall := Call{
		CwdRaw: ws,
		Cwd:    pathutil.Abs(ws),
		Tool:   &ToolCall{Name: "read_file", Args: map[string]any{"Path": envPath}},
	}
	readCall.ID.Session = "sess-closed-db"
	if v := handleReadSlow(rt, readCall, db); v.decision != "deny" {
		t.Fatalf("handleReadSlow with closed DB in warn mode must fail closed (deny), got %+v", v)
	}
}
