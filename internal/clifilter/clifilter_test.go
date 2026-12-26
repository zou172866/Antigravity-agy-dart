package clifilter

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestInvocationArgvParseRoundTrip(t *testing.T) {
	orig := Invocation{
		Rule:     "test-runner",
		Command:  "go test ./...",
		Original: "cd sub && go test ./...",
		Session:  identity.SessionID("sess-123"),
		Note:     "auto-rewritten",
	}
	argv := orig.Argv("/usr/local/bin/agy-dart")
	if argv[0] != "/usr/local/bin/agy-dart" || argv[1] != "cli-filter" {
		t.Fatalf("unexpected prefix: %v", argv)
	}

	parsed, err := ParseArgv(argv[2:])
	if err != nil {
		t.Fatalf("ParseArgv(flags) failed: %v", err)
	}
	if parsed != orig {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", parsed, orig)
	}

	parsedWithVerb, err := ParseArgv(argv[1:])
	if err != nil {
		t.Fatalf("ParseArgv(with verb) failed: %v", err)
	}
	if parsedWithVerb != orig {
		t.Fatalf("round-trip with verb mismatch:\ngot:  %+v\nwant: %+v", parsedWithVerb, orig)
	}
}

func TestParseArgvStandardBase64AndBase64URL(t *testing.T) {
	cmd := "git status --short"
	std := base64.StdEncoding.EncodeToString([]byte(cmd))
	burl := "b:" + base64.RawURLEncoding.EncodeToString([]byte(cmd))

	for _, enc := range []string{std, burl} {
		inv, err := ParseArgv([]string{"--rule", "git-status", "--b64", enc})
		if err != nil {
			t.Fatalf("ParseArgv(%q) failed: %v", enc, err)
		}
		if inv.Command != cmd || inv.Original != cmd || inv.Rule != "git-status" {
			t.Fatalf("unexpected parsed invocation: %+v", inv)
		}
	}
}

func TestMainMissingB64WritesStderrAndExits2(t *testing.T) {
	var out, errBuf bytes.Buffer
	env := config.MapEnv{Vars: map[string]string{}, HomeDir: t.TempDir(), CwdDir: t.TempDir()}
	code := Main([]string{"--rule", "git-status"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errBuf,
	}, env)

	if code != 2 {
		t.Fatalf("expected exit 2, got %d", code)
	}
	if !strings.Contains(errBuf.String(), "missing --b64 command") {
		t.Fatalf("expected stderr diagnostic, got %q", errBuf.String())
	}
	if out.Len() != 0 {
		t.Fatalf("expected empty stdout, got %q", out.String())
	}
}

func TestMainPreservesExitCodeIndexesFTSAndCheckpoints(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH": dbPath,
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	bigLine := strings.Repeat("A", 2200)
	cmd := "echo " + bigLine + "; echo AKIAIOSFODNN7EXAMPLE; exit 7"
	inv := Invocation{
		Rule:    "test-runner",
		Command: cmd,
		Session: identity.SessionID("sess-verify"),
	}
	var out, errBuf bytes.Buffer
	code := Main(inv.Argv("agy-dart")[2:], proc.Stdio{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errBuf,
	}, env)

	if code != 7 {
		t.Fatalf("expected exit code 7, got %d (stderr: %s)", code, errBuf.String())
	}
	if out.Len() > utf8cap.MaxWireBytes {
		t.Fatalf("stdout exceeded wire cap: %d > %d", out.Len(), utf8cap.MaxWireBytes)
	}
	if strings.Contains(out.String(), "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("secret leaked in stdout: %s", out.String())
	}

	dbAbs, err := pathutil.Resolve("", dbPath)
	if err != nil {
		t.Fatalf("resolve dbPath: %v", err)
	}
	db, err := store.Open(dbAbs, store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	cp, err := db.Checkpoint(inv.Session)
	if err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}
	if cp.LastTest == nil || cp.LastTest.OK || cp.LastTest.ExitCode == nil || *cp.LastTest.ExitCode != 7 {
		t.Fatalf("expected failed LastTest checkpoint with exit 7, got %+v", cp.LastTest)
	}
	sources, err := db.RecentSources(inv.Session, 5)
	if err != nil || len(sources) == 0 {
		t.Fatalf("expected FTS5 source indexed, got len=%d err=%v", len(sources), err)
	}
}

func TestGradleVerificationClassificationAndCompactVerdict(t *testing.T) {
	cases := []struct {
		cmd      string
		wantKind string
	}{
		{"./gradlew test", "test"},
		{"./gradlew :app:testDebugUnitTest", "test"},
		{"./gradlew check", "test"},
		{"./gradlew :core:integrationTest", "test"},
		{"./gradlew compileTestKotlin", "build"},
		{"./gradlew assembleAndroidTest", "build"},
		{"./gradlew kspTestKotlin", "build"},
		{"./gradlew build", "build"},
		{`./gradlew -p test-app build`, "build"},
		{`./gradlew --project-dir="my test dir" assemble`, "build"},
		{`Set-Location C:\repo; ./gradlew :mod:test`, "test"},
	}
	for _, tc := range cases {
		kind, ok := isVerificationRule("gradle", tc.cmd)
		if !ok || kind != tc.wantKind {
			t.Errorf("isVerificationRule(gradle, %q) = (%q, %v), want (%q, true)", tc.cmd, kind, ok, tc.wantKind)
		}
	}

	verdict := compactVerdict("Starting build\nBUILD SUCCESSFUL in 3s\n12 actionable tasks: 2 executed\nsome trailing note\n", 0)
	if !strings.Contains(verdict, "actionable tasks") {
		t.Fatalf("expected passPriorityRE to prefer actionable tasks / build successful, got %q", verdict)
	}
	verdict2 := compactVerdict("Running...\nBUILD SUCCESSFUL in 2s\nextra footer info\n", 0)
	if verdict2 != "BUILD SUCCESSFUL in 2s" {
		t.Fatalf("expected BUILD SUCCESSFUL verdict, got %q", verdict2)
	}
}

func TestResolveRuleProjectGlobalAndPatternPrecedence(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proj, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	globalJSON := `{"rules":[{"id":"shared","match":"^tool\\b","keep":"GLOBAL"},{"id":"gonly","match":"^gonly\\b","keep":"GONLY"},{"id":"shadowed","match":"^sh\\b","keep":"GLOBAL_SH"}]}`
	projJSON := `{"rules":[{"id":"shared","match":"^tool\\b","keep":"PROJ"},{"id":"shadowed","match":"^(a+)+$","keep":"BAD"}]}`
	if err := os.WriteFile(filepath.Join(home, ".agy-dart", "filters.json"), []byte(globalJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".agy-dart", "filters.json"), []byte(projJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	env := config.MapEnv{
		HomeDir: home,
		CwdDir:  proj,
		Vars: map[string]string{
			"HOME":        home,
			"USERPROFILE": home,
		},
	}

	// Built-in rule resolves directly.
	if r := resolveRule("gradle", "./gradlew test", proj, proj, env); r.ID != "gradle" || r.Custom {
		t.Fatalf("expected built-in gradle rule, got %+v", r)
	}
	// Project overrides global.
	if r := resolveRule("custom:shared", "tool run", proj, proj, env); r.KeepPattern == nil || !r.KeepPattern.MatchString("PROJ") {
		t.Fatalf("expected project shared rule, got %+v", r)
	}
	// Global-only resolves.
	if r := resolveRule("custom:gonly", "gonly run", proj, proj, env); r.KeepPattern == nil || !r.KeepPattern.MatchString("GONLY") {
		t.Fatalf("expected global gonly rule, got %+v", r)
	}
	// Rejected project rule does not shadow valid global rule.
	if r := resolveRule("custom:shadowed", "sh run", proj, proj, env); r.KeepPattern == nil || !r.KeepPattern.MatchString("GLOBAL_SH") {
		t.Fatalf("expected valid global rule not shadowed by rejected project rule, got %+v", r)
	}
}

func TestRedactCapturedTrimsCutUTF8AndStripsTruncatedLine(t *testing.T) {
	raw := append([]byte("tail marker 末尾\nERROR: unfinished"), 0xe4, 0xb8)
	got, _ := redactCaptured(proc.Captured{Head: raw, TotalBytes: int64(len(raw))}, true)
	if strings.ContainsRune(got, '\uFFFD') {
		t.Fatalf("expected cut UTF-8 bytes trimmed without U+FFFD, got %q", got)
	}
	if !strings.Contains(got, "tail marker 末尾") {
		t.Fatalf("expected intact valid UTF-8 prefix, got %q", got)
	}
	stripped := stripTrailingTruncatedLine(got, true)
	if strings.Contains(stripped, "unfinished") {
		t.Fatalf("expected incomplete trailing line stripped when cut, got %q", stripped)
	}
	if kept := stripTrailingTruncatedLine("ERROR: valid-final", false); kept != "ERROR: valid-final" {
		t.Fatalf("non-cut stream must keep final line without newline, got %q", kept)
	}
}

func TestWindowsInheritedPipeWarningsAndSeparateStreamVerification(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows inherited pipe clifilter test")
	}
	if os.Getenv("AGY_DART_TEST_CLIFILTER_DAEMON") == "1" {
		mode := os.Getenv("AGY_DART_TEST_CLIFILTER_MODE")
		readyFile := os.Getenv("AGY_DART_TEST_CLIFILTER_READY")
		releaseFile := os.Getenv("AGY_DART_TEST_CLIFILTER_RELEASE")
		tail := "tail marker 末尾\n"
		switch mode {
		case "stdout":
			_, _ = os.Stdout.WriteString(tail)
		case "stderr":
			_, _ = os.Stderr.Write(append([]byte(tail+"ERROR: unfinished"), 0xe4, 0xb8))
		case "partial":
			_, _ = os.Stderr.WriteString("ERROR: partial")
		case "brief":
			_ = os.WriteFile(readyFile, []byte("1"), 0o600)
			time.Sleep(50 * time.Millisecond)
			_, _ = os.Stdout.WriteString(tail)
			os.Exit(0)
		}
		_ = os.WriteFile(readyFile, []byte("1"), 0o600)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(releaseFile); err == nil {
				os.Exit(0)
			}
			time.Sleep(20 * time.Millisecond)
		}
		os.Exit(0)
	}
	if os.Getenv("AGY_DART_TEST_CLIFILTER_PARENT") == "1" {
		mode := os.Getenv("AGY_DART_TEST_CLIFILTER_MODE")
		readyFile := os.Getenv("AGY_DART_TEST_CLIFILTER_READY")
		releaseFile := os.Getenv("AGY_DART_TEST_CLIFILTER_RELEASE")
		devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
		if err != nil {
			os.Exit(2)
		}
		out := mode == "stdout" || mode == "brief"
		if mode == "stdout" || mode == "stderr" || mode == "brief" {
			_, _ = os.Stdout.WriteString("foreground marker\n")
			_, _ = os.Stdout.WriteString(strings.Repeat("x", 2048) + "\n")
			tag := "ERROR: compile failed "
			if out {
				tag = "BUILD SUCCESSFUL "
			}
			_, _ = os.Stdout.WriteString(tag + strings.Repeat("诊断", 40) + "\n")
		}
		var files []*os.File
		if out {
			files = []*os.File{devNull, os.Stdout, devNull}
		} else {
			files = []*os.File{devNull, devNull, os.Stderr}
		}
		p, err := os.StartProcess(os.Args[0], []string{os.Args[0], "-test.run=^TestWindowsInheritedPipeWarningsAndSeparateStreamVerification$"}, &os.ProcAttr{
			Env:   append(os.Environ(), "AGY_DART_TEST_CLIFILTER_DAEMON=1"),
			Files: files,
		})
		if err != nil {
			os.Exit(3)
		}
		_ = p.Release()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, statErr := os.Stat(readyFile); statErr == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if mode == "silent" {
			_, _ = os.Stdout.WriteString("ERROR: valid-final")
		} else if mode == "partial" {
			_, _ = os.Stdout.WriteString("OK\n")
		}
		_ = releaseFile
		if out {
			os.Exit(0)
		}
		os.Exit(7)
	}

	runCase := func(mode string, wantExit int, merge2to1 bool) (stdout string, cp *store.VerificationSlot, indexed string) {
		t.Helper()
		tmp := t.TempDir()
		dbPath := filepath.Join(tmp, "context.db")
		readyFile := filepath.Join(tmp, "ready")
		releaseFile := filepath.Join(tmp, "release")
		t.Cleanup(func() { _ = os.WriteFile(releaseFile, []byte("1"), 0o600) })

		t.Setenv("AGY_DART_TEST_CLIFILTER_PARENT", "1")
		t.Setenv("AGY_DART_TEST_CLIFILTER_MODE", mode)
		t.Setenv("AGY_DART_TEST_CLIFILTER_READY", readyFile)
		t.Setenv("AGY_DART_TEST_CLIFILTER_RELEASE", releaseFile)

		t.Setenv("PATH", filepath.Dir(os.Args[0])+string(os.PathListSeparator)+os.Getenv("PATH"))
		cmd := filepath.Base(os.Args[0]) + " '-test.run=TestWindowsInheritedPipeWarningsAndSeparateStreamVerification'"
		if merge2to1 {
			cmd += " 2>&1"
		}
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH": dbPath,
			},
			HomeDir: tmp,
			CwdDir:  tmp,
		}
		inv := Invocation{
			Rule:    "gradle",
			Command: cmd,
			Session: identity.SessionID("sess-win-pipe-" + mode),
		}
		var outBuf, errBuf bytes.Buffer
		code := Main(inv.Argv("agy-dart")[2:], proc.Stdio{
			In:  strings.NewReader(""),
			Out: &outBuf,
			Err: &errBuf,
		}, env)
		_ = os.WriteFile(releaseFile, []byte("1"), 0o600)
		if code != wantExit {
			t.Fatalf("mode=%s exit=%d want=%d stdout=%q stderr=%q", mode, code, wantExit, outBuf.String(), errBuf.String())
		}

		dbAbs, err := pathutil.Resolve("", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		db, err := store.Open(dbAbs, store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		checkpoint, err := db.Checkpoint(inv.Session)
		if err != nil {
			t.Fatal(err)
		}
		var bodyBuf strings.Builder
		if checkpoint.LastBuild != nil && checkpoint.LastBuild.SourceID != "" {
			if cw, cErr := db.Q.ChunkWindow(store.ChunkWindowQuery{
				SourceID: checkpoint.LastBuild.SourceID,
				Ord:      0,
				Around:   3,
				Scope:    "all",
			}); cErr == nil && cw != nil {
				for _, ch := range cw.Chunks {
					bodyBuf.WriteString(ch.Body)
					bodyBuf.WriteByte('\n')
				}
			}
		}
		return outBuf.String(), checkpoint.LastBuild, bodyBuf.String()
	}

	out1, build1, idx1 := runCase("stdout", 0, false)
	if !strings.Contains(out1, "output pipe still open") || !strings.Contains(out1, "tail marker 末尾") {
		t.Fatalf("stdout mode missing warning/tail:\n%s", out1)
	}
	if !strings.Contains(idx1, "output pipe still open") || !strings.Contains(idx1, "tail marker 末尾") {
		t.Fatalf("stdout mode indexed content missing warning/tail:\n%s", idx1)
	}
	if build1 == nil || !strings.Contains(build1.Summary, "later output may be missing") || !strings.Contains(build1.Summary, "BUILD SUCCESSFUL") {
		t.Fatalf("stdout mode unexpected build summary: %+v", build1)
	}

	out2, build2, idx2 := runCase("stderr", 7, false)
	if !strings.Contains(out2, "tail marker 末尾") || !strings.Contains(out2, "partial output indexed") || strings.Contains(out2, "full output indexed") || strings.ContainsRune(out2, '\uFFFD') {
		t.Fatalf("stderr mode output unexpected:\n%s", out2)
	}
	if build2 == nil || strings.Contains(build2.Summary+build2.FailureExcerpt, "unfinished") || !strings.Contains(build2.Summary, "later output may be missing") {
		t.Fatalf("stderr mode unexpected build checkpoint: %+v", build2)
	}
	if !strings.Contains(idx2, "output pipe still open") {
		t.Fatalf("stderr mode indexed missing pipe warning:\n%s", idx2)
	}

	out3, build3, _ := runCase("silent", 7, true)
	if !strings.Contains(out3, "ERROR: valid-final") || build3 == nil || !strings.Contains(build3.Summary, "ERROR: valid-final") {
		t.Fatalf("silent 2>&1 should preserve valid-final stdout, out=%q build=%+v", out3, build3)
	}

	out4, build4, _ := runCase("partial", 7, true)
	if !strings.Contains(out4, "ERROR: partial") || build4 == nil || strings.Contains(build4.Summary+build4.FailureExcerpt, "partial") {
		t.Fatalf("partial 2>&1 should exclude incomplete stderr from verification, out=%q build=%+v", out4, build4)
	}

	out5, build5, idx5 := runCase("brief", 0, false)
	if !strings.Contains(out5, "tail marker 末尾") || !strings.Contains(idx5, "tail marker 末尾") {
		t.Fatalf("brief mode missing late output:\n%s", out5)
	}
	if strings.Contains(out5+idx5+build5.Summary, "output pipe still open") || strings.Contains(out5+idx5+build5.Summary, "later output may be missing") {
		t.Fatalf("brief mode must not emit incomplete warning: out=%q build=%+v", out5, build5)
	}
}
