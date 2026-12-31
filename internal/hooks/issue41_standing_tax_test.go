package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/outline"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
)

func TestIssue41ReadSizeGuardCapsEventButKeepsGhostFileSize(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(tmp, "context.db")
	bigFile := filepath.Join(ws, "big.go")
	content := strings.Repeat("func exampleLongName(arg int) int { return arg + 12345678901234567890123456 }\n", 1500)
	if err := os.WriteFile(bigFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	realSize := int64(len(content))
	if realSize <= store.DefaultCutoffBytes {
		t.Fatalf("expected file > %d bytes, got %d", store.DefaultCutoffBytes, realSize)
	}

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_MAX_READ_BYTES":         "16384",
			"AGY_DART_SENSITIVE_FILE_GUARD":   "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: tmp,
		CwdDir:  ws,
	}

	code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "c-i41-size",
		"cwd":            ws,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": bigFile},
		},
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "deny" {
		t.Fatalf("expected deny from read_size_guard, got %v", m)
	}

	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	evs, err := db.RecentEvents(identity.SessionID("c-i41-size"), 10)
	if err != nil || len(evs) != 1 {
		t.Fatalf("expected 1 event, got %d (err=%v)", len(evs), err)
	}
	ev := evs[0]
	if ev.Kind != "interception" || ev.Key != "read_size_guard" {
		t.Fatalf("unexpected event kind/key: %+v", ev)
	}
	if ev.Bytes != store.DefaultCutoffBytes || ev.SandboxBytes != store.DefaultCutoffBytes {
		t.Fatalf("expected capped bytes=%d, got bytes=%d sandbox_bytes=%d", store.DefaultCutoffBytes, ev.Bytes, ev.SandboxBytes)
	}

	rawDB, err := sqlite.Open(dbPath, sqlite.Options{})
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	var ghostCount int
	var ghostFileSize int64
	if err := rawDB.QueryRow(`SELECT COUNT(*), COALESCE(MAX(file_size), 0) FROM ghost_interceptions WHERE session_id = ?`, "c-i41-size").Scan(&ghostCount, &ghostFileSize); err != nil {
		t.Fatalf("query ghost_interceptions: %v", err)
	}
	if ghostCount != 1 {
		t.Fatalf("expected 1 ghost interception, got %d", ghostCount)
	}
	if ghostFileSize != realSize {
		t.Fatalf("expected ghost FileSize=%d (uncapped), got %d", realSize, ghostFileSize)
	}
}

func TestIssue41ReadDedupRangeSliceCJKAndBypass(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(tmp, "context.db")
	target := filepath.Join(ws, "notes.txt")
	line1 := "header line\n"
	line2 := "你好，世界！\n"
	line3 := "第二行測試資料\n"
	pad := strings.Repeat("padding line for large file test\n", 1600)
	if err := os.WriteFile(target, []byte(line1+line2+line3+pad), 0o644); err != nil {
		t.Fatal(err)
	}
	wantSliceBytes := len(line2) + len(line3)

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_ENABLE_READ_DEDUP":      "1",
			"AGY_DART_READ_DEDUP_MIN_BYTES":   "1",
			"AGY_DART_SENSITIVE_FILE_GUARD":   "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: tmp,
		CwdDir:  ws,
	}
	call := map[string]any{
		"conversationId": "c-i41-dedup-cjk",
		"cwd":            ws,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{
				"Path":      target,
				"StartLine": 2,
				"EndLine":   3,
			},
		},
	}

	c1, o1, e1 := runHookJSON(t, PreToolUse, call, env)
	m1 := assertSingleJSONLineZeroStderr(t, c1, o1, e1)
	if m1["decision"] != "allow" {
		t.Fatalf("1st read expected allow, got %v", m1)
	}
	c2, o2, e2 := runHookJSON(t, PreToolUse, call, env)
	m2 := assertSingleJSONLineZeroStderr(t, c2, o2, e2)
	if m2["decision"] != "deny" {
		t.Fatalf("2nd read expected deny (read_dedup), got %v", m2)
	}
	c3, o3, e3 := runHookJSON(t, PreToolUse, call, env)
	m3 := assertSingleJSONLineZeroStderr(t, c3, o3, e3)
	if m3["decision"] != "allow" {
		t.Fatalf("3rd read expected allow (dedup_bypass), got %v", m3)
	}

	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	sess := identity.SessionID("c-i41-dedup-cjk")
	evs, err := db.RecentEvents(sess, 10)
	if err != nil || len(evs) != 2 {
		t.Fatalf("expected 2 events (read_dedup + dedup_bypass), got %d (err=%v): %+v", len(evs), err, evs)
	}

	var dedupEv, bypassEv *store.EventRow
	for i := range evs {
		switch evs[i].Key {
		case "read_dedup":
			dedupEv = &evs[i]
		case "dedup_bypass":
			bypassEv = &evs[i]
		}
	}
	if dedupEv == nil {
		t.Fatalf("missing read_dedup event in %+v", evs)
	}
	if dedupEv.Bytes != wantSliceBytes || dedupEv.SandboxBytes != wantSliceBytes {
		t.Fatalf("expected CJK slice bytes=%d, got bytes=%d sandbox_bytes=%d", wantSliceBytes, dedupEv.Bytes, dedupEv.SandboxBytes)
	}
	if bypassEv == nil {
		t.Fatalf("missing dedup_bypass event in %+v", evs)
	}
	if bypassEv.Kind != "dedup" || bypassEv.Bytes != 0 || bypassEv.SandboxBytes != 0 || bypassEv.ReturnedBytes != 0 {
		t.Fatalf("unexpected dedup_bypass event: %+v", bypassEv)
	}

	roi, err := db.FeatureROI(sess, 0)
	if err != nil {
		t.Fatalf("FeatureROI: %v", err)
	}
	rd := roi.Features["read_dedup"]
	if rd.Calls != 1 || rd.Bypasses != 1 || rd.BypassRate != 1.0 {
		t.Fatalf("expected read_dedup calls=1 bypasses=1 bypassRate=1.0, got %+v", rd)
	}
	if rd.SavedBytes > int64(wantSliceBytes) {
		t.Fatalf("read_dedup SavedBytes=%d inflated beyond slice bytes %d", rd.SavedBytes, wantSliceBytes)
	}
}

func TestIssue41ReadDedupLargeRangeCapsAt46080(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(tmp, "context.db")
	target := filepath.Join(ws, "huge.txt")
	content := strings.Repeat("0123456789012345678901234567890123456789012345678901234567890123456789012345678\n", 3200)
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_ENABLE_READ_DEDUP":      "1",
			"AGY_DART_READ_DEDUP_MIN_BYTES":   "1",
			"AGY_DART_SENSITIVE_FILE_GUARD":   "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: tmp,
		CwdDir:  ws,
	}
	call := map[string]any{
		"conversationId": "c-i41-dedup-cap",
		"cwd":            ws,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{
				"Path":      target,
				"StartLine": 1,
				"EndLine":   2500,
			},
		},
	}

	c1, o1, e1 := runHookJSON(t, PreToolUse, call, env)
	assertSingleJSONLineZeroStderr(t, c1, o1, e1)
	c2, o2, e2 := runHookJSON(t, PreToolUse, call, env)
	m2 := assertSingleJSONLineZeroStderr(t, c2, o2, e2)
	if m2["decision"] != "deny" {
		t.Fatalf("expected deny on large duplicate ranged read, got %v", m2)
	}

	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	evs, err := db.RecentEvents(identity.SessionID("c-i41-dedup-cap"), 10)
	if err != nil || len(evs) != 1 {
		t.Fatalf("expected 1 event, got %d (err=%v)", len(evs), err)
	}
	if evs[0].Bytes != store.DefaultCutoffBytes || evs[0].SandboxBytes != store.DefaultCutoffBytes {
		t.Fatalf("expected capped bytes=%d, got bytes=%d sandbox_bytes=%d", store.DefaultCutoffBytes, evs[0].Bytes, evs[0].SandboxBytes)
	}
}

func TestIssue41DiffReadRecordsModifiedDiffKeyAndCapsBytes(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(tmp, "context.db")
	target := filepath.Join(ws, "source.go")
	baseLine := "var x = \"012345678901234567890123456789012345678901234567890123456\"\n"
	base := strings.Repeat(baseLine, 900)
	if err := os.WriteFile(target, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_ENABLE_DIFF_READ":       "1",
			"AGY_DART_MAX_READ_BYTES":         "65536",
			"AGY_DART_SENSITIVE_FILE_GUARD":   "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: tmp,
		CwdDir:  ws,
	}
	call := map[string]any{
		"conversationId": "c-i41-diff",
		"cwd":            ws,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{
				"Path": target,
			},
		},
	}

	c1, o1, e1 := runHookJSON(t, PreToolUse, call, env)
	m1 := assertSingleJSONLineZeroStderr(t, c1, o1, e1)
	if m1["decision"] != "allow" {
		t.Fatalf("1st read expected allow, got %v", m1)
	}

	updated := "var y = \"012345678901234567890123456789012345678901234567890123456\"\n" + base[len(baseLine):]
	if err := os.WriteFile(target, []byte(updated+"// touch\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c2, o2, e2 := runHookJSON(t, PreToolUse, call, env)
	m2 := assertSingleJSONLineZeroStderr(t, c2, o2, e2)
	if m2["decision"] != "deny" {
		t.Fatalf("2nd read expected deny (diff_read), got %v", m2)
	}

	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	sess := identity.SessionID("c-i41-diff")
	evs, err := db.RecentEvents(sess, 10)
	if err != nil || len(evs) != 1 {
		t.Fatalf("expected 1 event, got %d (err=%v)", len(evs), err)
	}
	ev := evs[0]
	if ev.Kind != "dedup" || ev.Key != "modified_diff" {
		t.Fatalf("expected kind=dedup key=modified_diff, got %+v", ev)
	}
	if ev.Bytes != store.DefaultCutoffBytes || ev.SandboxBytes != store.DefaultCutoffBytes {
		t.Fatalf("expected capped bytes=%d, got bytes=%d sandbox_bytes=%d", store.DefaultCutoffBytes, ev.Bytes, ev.SandboxBytes)
	}

	roi, err := db.FeatureROI(sess, 0)
	if err != nil {
		t.Fatalf("FeatureROI: %v", err)
	}
	if roi.Features["diff_read"].Calls != 1 {
		t.Fatalf("expected diff_read Calls=1, got %+v", roi.Features["diff_read"])
	}
}

func TestSessionStartNonCodeWorkspaceNoOpAndSignals(t *testing.T) {
	noteNames := []string{
		"chapter-01.md", "chapter-02.md", "chapter-03.md", "chapter-04.md", "chapter-05.md",
		"chapter-06.md", "chapter-07.md", "chapter-08.md", "chapter-09.md", "chapter-10.md",
		"notes-a.txt", "notes-b.txt", "notes-c.txt", "outline.md", "README.md",
	}
	populateNotes := func(t *testing.T, dir string) {
		t.Helper()
		for _, name := range noteNames {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("prose\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	runStart := func(t *testing.T, ws, dbPath, convID string) map[string]any {
		t.Helper()
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":            dbPath,
				"AGY_DART_STABLE_PREFIX_ONLY": "1",
			},
			HomeDir: t.TempDir(),
			CwdDir:  ws,
		}
		code, out, errStr := runHookJSON(t, SessionStart, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
		}, env)
		return assertSingleJSONLineZeroStderr(t, code, out, errStr)
	}

	t.Run("pure_writing_dir_noop_and_records_workspace", func(t *testing.T) {
		ws := t.TempDir()
		populateNotes(t, ws)
		dbPath := filepath.Join(t.TempDir(), "context.db")
		m := runStart(t, ws, dbPath, "conv-notes")
		if len(m) != 0 {
			raw, _ := json.Marshal(m)
			t.Fatalf("expected {} (0B injection) for pure writing dir, got %dB: %s", len(raw), raw)
		}
		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		sw, ok, err := store.GetMeta(db.Q, store.KeySessionWorkspace(identity.ConvID("conv-notes")))
		if err != nil || !ok || !sw.IsActive() {
			t.Fatalf("expected active SessionWorkspace recorded, got ok=%v sw=%+v err=%v", ok, sw, err)
		}
	})

	for _, tc := range []struct {
		name     string
		setup    func(t *testing.T, ws string)
		wantText string
	}{
		{
			name: "go_file_restores_snapshot",
			setup: func(t *testing.T, ws string) {
				if err := os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantText: "[agy-dart startup snapshot]",
		},
		{
			name: "oversized_rule_restores_warning",
			setup: func(t *testing.T, ws string) {
				if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), bytes.Repeat([]byte("r"), 24001), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantText: "Rule size warning: AGENTS.md (24001B",
		},
		{
			name: "code_subdir_restores_snapshot",
			setup: func(t *testing.T, ws string) {
				if err := os.MkdirAll(filepath.Join(ws, "src"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			wantText: "[agy-dart startup snapshot]",
		},
		{
			name: "makefile_restores_snapshot",
			setup: func(t *testing.T, ws string) {
				if err := os.WriteFile(filepath.Join(ws, "Makefile"), []byte("all:\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantText: "[agy-dart startup snapshot]",
		},
		{
			name: "java_pom_without_git_restores_snapshot",
			setup: func(t *testing.T, ws string) {
				if err := os.WriteFile(filepath.Join(ws, "pom.xml"), []byte("<project/>"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantText: "[agy-dart startup snapshot]",
		},
		{
			name: "dotnet_csproj_without_git_restores_snapshot",
			setup: func(t *testing.T, ws string) {
				if err := os.WriteFile(filepath.Join(ws, "App.csproj"), []byte("<Project/>"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantText: "[agy-dart startup snapshot]",
		},
		{
			name: "ruby_gemfile_without_git_restores_snapshot",
			setup: func(t *testing.T, ws string) {
				if err := os.WriteFile(filepath.Join(ws, "Gemfile"), []byte("source 'https://rubygems.org'\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantText: "[agy-dart startup snapshot]",
		},
		{
			name: "xcodeproj_dir_without_git_restores_snapshot",
			setup: func(t *testing.T, ws string) {
				if err := os.MkdirAll(filepath.Join(ws, "MyApp.xcodeproj"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			wantText: "[agy-dart startup snapshot]",
		},
		{
			name: "monorepo_depth2_go_without_git_restores_snapshot",
			setup: func(t *testing.T, ws string) {
				p := filepath.Join(ws, "domain", "billing", "invoice.go")
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte("package billing\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantText: "[agy-dart startup snapshot]",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := t.TempDir()
			populateNotes(t, ws)
			tc.setup(t, ws)
			dbPath := filepath.Join(t.TempDir(), "context.db")
			m := runStart(t, ws, dbPath, "conv-"+tc.name)
			steps, _ := m["injectSteps"].([]any)
			if len(steps) != 1 {
				t.Fatalf("expected 1 injectStep, got %v", m)
			}
			msg := steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)
			if !strings.Contains(msg, tc.wantText) {
				t.Fatalf("expected %q in message, got %q", tc.wantText, msg)
			}
			if strings.Contains(msg, "agy-dart active: workspace context") {
				t.Fatalf("redundant coop header should be removed, got %q", msg)
			}
		})
	}

	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, ws string)
	}{
		{
			name: "git_only_writing_vault_stays_noop",
			setup: func(t *testing.T, ws string) {
				if err := os.WriteFile(filepath.Join(ws, ".git"), []byte("gitdir: /nowhere\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "obsidian_vault_with_git_and_hidden_plugin_js_stays_noop",
			setup: func(t *testing.T, ws string) {
				for rel, body := range map[string]string{
					".git":                          "gitdir: /nowhere\n",
					".obsidian/plugins/foo/main.js": "module.exports = {}\n",
					"2026/12/note.md":               "# daily note\n",
					"assets/helper.js":              "// skipped media dir\n",
				} {
					full := filepath.Join(ws, filepath.FromSlash(rel))
					if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := t.TempDir()
			populateNotes(t, ws)
			tc.setup(t, ws)
			dbPath := filepath.Join(t.TempDir(), "context.db")
			m := runStart(t, ws, dbPath, "conv-"+tc.name)
			if len(m) != 0 {
				raw, _ := json.Marshal(m)
				t.Fatalf("expected {} (0B injection) for %s, got %dB: %s", tc.name, len(raw), raw)
			}
		})
	}
}

func TestLayoutSharesLimitedSpaceAcrossSiblingProjects(t *testing.T) {
	dir := t.TempDir()
	add := func(name string) {
		t.Helper()
		if err := os.Mkdir(filepath.Join(dir, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"tool", "tool-dev", "toolbox", "util", "util.fix", "web"} {
		add(name)
	}
	if got := topLevelLayout(dir); got != "tool-dev/, tool/, toolbox/, util.fix/, util/, web/" {
		t.Fatalf("small layout changed: %s", got)
	}
	for i := 0; i < 24; i++ {
		add("tool-task-" + string(rune('a'+i)))
	}
	got := topLevelLayout(dir)
	if !strings.HasPrefix(got, "tool/, toolbox/, util/, web/, tool-dev/, util.fix/") ||
		len(layoutLabel+got) > layoutMaxLineLen || !strings.Contains(got, " more)") {
		t.Fatalf("siblings crowded out distinct projects: %s", got)
	}
	dir = t.TempDir()
	add("app")
	add("zoo")
	for i := 0; i < 6; i++ {
		add("app-" + strings.Repeat("x", 25) + string(rune('a'+i)))
	}
	if got := topLevelLayout(dir); !strings.HasPrefix(got, "app/, zoo/") {
		t.Fatalf("long sibling names crowded out a project: %s", got)
	}
}

func TestSessionStartCodeWorkspaceCompactSnapshot(t *testing.T) {
	ws := t.TempDir()
	for _, d := range []string{"assets", "cmd", "internal", "native", "rules", "scripts", "sidecars", "skills", "web"} {
		if err := os.MkdirAll(filepath.Join(ws, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{
		".gitattributes", ".gitignore", "AGENTS.md", "AI_REVIEW_BRIEF.md",
		"CHANGELOG-archive.md", "CHANGELOG-archive.zh-CN.md", "CHANGELOG.md",
		"CHANGELOG.zh-CN.md", "README.md", "README.zh-CN.md", "SECURITY.md",
		"THIRD_PARTY_NOTICES.md",
	} {
		if err := os.WriteFile(filepath.Join(ws, f), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "go.mod"), []byte("module example.com/bigproj\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "internal", "a.go"), []byte("package internal\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	client := filepath.Join(ws, "cmd", "main.go")
	if err := os.WriteFile(client, []byte("package main\nimport _ \"example.com/bigproj/internal\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(pathutil.Abs(filepath.Join(t.TempDir(), "context.db")), store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := pathutil.Abs(ws)
	snap := buildStartupSnapshot(context.Background(), root, true)
	msg := assemblePrefixStableStartup(snap, buildHotspotsLine(root, db), true)

	for _, want := range []string{"[agy-dart startup snapshot]", "Project:", "Layout:", "Core hubs: internal/a.go (1)", "... (+"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("expected %q in compact snapshot, got:\n%s", want, msg)
		}
	}
	if err := os.WriteFile(client, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := buildHotspotsLine(root, db); got != "" {
		t.Fatalf("stale hubs after removing the only import: %q", got)
	}
	key := hubCacheKey(outline.CollectHubSources(ws, nil))
	if line, ok, err := db.GetRepoCache(root, key, "core_hubs", 0); err != nil || !ok || line != "" {
		t.Fatalf("expected a cached empty ranking, got %q, ok=%v err=%v", line, ok, err)
	}
	for _, forbid := range []string{"agy-dart active: workspace context", ".gitattributes", "CHANGELOG-archive.zh-CN.md"} {
		if strings.Contains(msg, forbid) {
			t.Fatalf("unexpected %q in compact snapshot, got:\n%s", forbid, msg)
		}
	}

	var layoutLine string
	for _, line := range strings.Split(msg, "\n") {
		if strings.HasPrefix(line, "Layout:") {
			layoutLine = line
			break
		}
	}
	if layoutLine == "" {
		t.Fatalf("missing Layout: line in:\n%s", msg)
	}
	if len(layoutLine) > 160 {
		t.Fatalf("Layout: line exceeded 160 bytes (%d): %q", len(layoutLine), layoutLine)
	}
	if !strings.Contains(layoutLine, "assets/") || !strings.Contains(layoutLine, "web/") {
		t.Fatalf("expected directories prioritized in Layout:, got %q", layoutLine)
	}
	body := strings.TrimPrefix(layoutLine, "Layout: ")
	parts := strings.Split(body, ", ")
	itemCount := 0
	for _, p := range parts {
		if strings.HasPrefix(p, "... (+") {
			continue
		}
		itemCount++
	}
	if itemCount > 12 {
		t.Fatalf("expected at most 12 entries in Layout:, got %d: %q", itemCount, layoutLine)
	}

	longDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(longDir, strings.Repeat("项目资料", 13)+"末尾"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(longDir, "go.mod"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	longLine := layoutLabel + topLevelLayout(longDir)
	if len(longLine) > layoutMaxLineLen || !utf8.ValidString(longLine) || !strings.HasPrefix(longLine, layoutLabel+"项目") || !strings.HasSuffix(longLine, "末尾/, ... (+1 more)") {
		t.Fatalf("long layout should retain both ends and omitted count within budget: %q", longLine)
	}

	if got := assemblePrefixStableStartup("", "Core hubs: internal/a.go (3)", true); got != "Core hubs: internal/a.go (3)" {
		t.Fatalf("expected no redundant header when snapshot is empty, got %q", got)
	}
}
