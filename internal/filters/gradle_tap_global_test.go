package filters

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

func TestGradleWarningBurstKeepsTaskBoundaries(t *testing.T) {
	var b strings.Builder
	b.WriteString("> Task :app:compileKotlin\n")
	for i := 0; i < 24000; i++ {
		fmt.Fprintf(&b, "w: src/Project%d.kt: sample warning\n", i)
	}
	b.WriteString("BUILD SUCCESSFUL in 1s")
	compact := func(s string) string { return CompactPassingGradleOutput(s, 8192, 8192, "gradlew assemble") }
	got := compact(b.String())
	if len(got) > 8192 || !strings.HasPrefix(got, "> Task :app:compileKotlin\nw: src/Project0.kt") ||
		!strings.HasSuffix(got, "Project23999.kt: sample warning\nBUILD SUCCESSFUL in 1s") {
		t.Fatalf("lost task or warning boundaries: %q", got)
	}
	got = compact("> Task :old\n" + strings.Repeat("info ", 2000) + "\n1 actionable task: 1 executed\nw: independent warning\nBUILD SUCCESSFUL")
	if strings.Contains(got, ":old") || !strings.Contains(got, "independent warning") {
		t.Fatalf("warning attributed past a task boundary: %q", got)
	}
}

func TestKotlinFailureAnchor(t *testing.T) {
	if !IsFailureAnchorLine("e: file:///src/Main.kt:12:5 Unresolved reference: foo", false) {
		t.Fatal("expected Kotlin file:/// error line to be failure anchor")
	}
	if !IsFailureAnchorLine("  e: App.kt:42:10 Type mismatch", false) {
		t.Fatal("expected Kotlin .kt:line error to be failure anchor")
	}
	if !IsFailureAnchorLine("e: build.gradle.kts: (12, 5): Unresolved reference", false) {
		t.Fatal("expected Kotlin .kts:(line, col) error to be failure anchor")
	}
	if IsFailureAnchorLine("w: App.kt:12:5 Variable is never used", false) {
		t.Fatal("Kotlin warning w: must not be treated as failure anchor")
	}
}

func TestTapDirectiveDetectionAndStripping(t *testing.T) {
	yes := []string{
		"ok 1 - auth flow # SKIP requires token",
		"not ok 2 - flaky case # TODO tracked in #99",
		"ok # SKIP no desc",
		"not ok# TODO immediate",
		`ok 3 - escaped \\# still real # SKIP reason`,
		"  ok 4 - nested # skip lowercase",
	}
	for _, line := range yes {
		if !IsTapDirectiveResultLine(line) {
			t.Errorf("IsTapDirectiveResultLine(%q) = false, want true", line)
		}
	}

	no := []string{
		`ok 1 - literal \# SKIP in description`,
		"ok: true # SKIP not tap",
		"ok = 1 # TODO not tap",
		"ok : foo # SKIP not tap",
		"ok , foo # SKIP not tap",
		"ok 1 - normal pass",
		"not ok 2 - real failure",
		"some random text # SKIP",
	}
	for _, line := range no {
		if IsTapDirectiveResultLine(line) {
			t.Errorf("IsTapDirectiveResultLine(%q) = true, want false", line)
		}
	}

	tap := strings.Join([]string{
		"TAP version 13",
		"# Subtest: skipped suite",
		"    ok 1 - child a",
		"    not ok 2 - child b",
		"      ---",
		"      error: 'ignored inside todo parent'",
		"      ...",
		"not ok 1 - skipped suite # TODO known issue",
		"  ---",
		"  duration_ms: 1.2",
		"  ...",
		"ok 2 - skip single # SKIP no creds",
		"  ---",
		"  duration_ms: 0.1",
		"  ...",
		"not ok 3 - real crash",
		"  ---",
		"  error: 'boom'",
		"  ...",
	}, "\n")

	stripped := StripTapDirectiveBlocks(tap)
	if strings.Contains(stripped, "skipped suite") || strings.Contains(stripped, "ignored inside todo parent") || strings.Contains(stripped, "skip single") {
		t.Fatalf("StripTapDirectiveBlocks left directive block:\n%s", stripped)
	}
	if !strings.Contains(stripped, "not ok 3 - real crash") || !strings.Contains(stripped, "error: 'boom'") {
		t.Fatalf("StripTapDirectiveBlocks dropped real failure:\n%s", stripped)
	}
}

func TestTestRunnerAndPlaywrightTapDirectivePreservation(t *testing.T) {
	// Passing run with many repeated lines + TAP directive.
	var passLines []string
	passLines = append(passLines, "TAP version 13")
	for i := 1; i <= 40; i++ {
		passLines = append(passLines, fmt.Sprintf("diagnostic step %02d running verbose check output padding padding", i))
	}
	passLines = append(passLines, "ok 41 - oauth login # SKIP missing CI secret")
	passLines = append(passLines, "# tests 41", "# pass 40", "# skipped 1")
	compacted := CompactPassingTestOutput(strings.Join(passLines, "\n"), 700, 700)
	if !strings.Contains(compacted, "repeated lines omitted") {
		t.Fatalf("expected repeated lines folded, got:\n%s", compacted)
	}
	if !strings.Contains(compacted, "# SKIP missing CI secret") {
		t.Fatalf("expected TAP SKIP directive preserved on passing run, got:\n%s", compacted)
	}

	// Failing test-runner with huge TODO/SKIP flood + real failure: real failure + directive sample preserved.
	var failLines []string
	failLines = append(failLines, "TAP version 13")
	for i := 1; i <= 50; i++ {
		failLines = append(failLines, fmt.Sprintf("not ok %d - pending todo case %02d # TODO tracked in issue %02d with long description padding", i, i, i))
		failLines = append(failLines, "  ---", "  error: 'AssertionError: noise from todo'", "  ...")
	}
	failLines = append(failLines, "not ok 51 - real database regression")
	failLines = append(failLines, "  ---", "  error: 'FATAL: real root cause in db.go:99'", "  ...")
	rule, ok := Match(Builtin(), "node --test", security.ShellAuto)
	if !ok {
		t.Fatal("expected test-runner match")
	}
	applied := ApplyWithOptions(rule, []byte(strings.Join(failLines, "\n")), 1, utf8cap.Budget(1400), FilterOptions{Command: "node --test"})
	if utf8cap.EscapedLen(applied) > 1400 {
		t.Fatalf("exceeded budget: %d > 1400", utf8cap.EscapedLen(applied))
	}
	if !strings.Contains(applied, "real root cause in db.go:99") {
		t.Fatalf("real failure evicted by TAP directive flood:\n%s", applied)
	}
	if !strings.Contains(applied, "# TODO tracked in issue 01") {
		t.Fatalf("expected TAP directive sample preserved:\n%s", applied)
	}
	if !strings.Contains(applied, "... [TAP directives omitted] ...") {
		t.Fatalf("expected TAP directives omitted marker when truncated:\n%s", applied)
	}

	// Playwright failing run must keep TAP directive line even if it starts with `ok 1 1 [chromium]`.
	pwRule, ok := Match(Builtin(), "npx playwright test", security.ShellAuto)
	if !ok {
		t.Fatal("expected playwright match")
	}
	pwOut := "ok 1 1 [chromium] pass line\nok 2 2 [chromium] skipped login # SKIP no flag\nError: login failed\n"
	pwFiltered := ApplyWithOptions(pwRule, []byte(pwOut), 1, utf8cap.Budget(2000), FilterOptions{Command: "npx playwright test"})
	if !strings.Contains(pwFiltered, "# SKIP no flag") {
		t.Fatalf("playwright dropped TAP directive line:\n%s", pwFiltered)
	}
}

func TestGradleRuleMatchingPassingReportAndFailureOverflow(t *testing.T) {
	// Matching & skip flags.
	for _, cmd := range []string{
		"./gradlew test",
		`.\gradlew.bat build -i -s`,
		"gradle :app:compileKotlin",
		`Set-Location C:\proj; ./gradlew check`,
	} {
		r, ok := Match(Builtin(), cmd, security.ShellAuto)
		if !ok || r.ID != "gradle" {
			t.Fatalf("Match(%q) = (%q, %v), want (gradle, true)", cmd, r.ID, ok)
		}
	}
	for _, skipCmd := range []string{
		"./gradlew -v",
		"./gradlew -t test",
		"./gradlew --continuous build",
		"./gradlew --status",
		"./gradlew --stop",
		"./gradlew --scan build",
		"gradle init",
	} {
		if r, ok := Match(Builtin(), skipCmd, security.ShellAuto); ok {
			t.Fatalf("expected %q to be skipped, matched %q", skipCmd, r.ID)
		}
	}

	gradleRule, _ := Match(Builtin(), "./gradlew build", security.ShellAuto)

	// Passing output strips UP-TO-DATE / FROM-CACHE / progress / bare empty tasks.
	passOut := strings.Join([]string{
		"Starting a Gradle Daemon, 1 busy Daemon could not be reused",
		"> Configure project :app",
		"> Task :core:compileKotlin UP-TO-DATE",
		"> Task :core:processResources NO-SOURCE",
		"> Task :app:emptyTask",
		"<=====> 40% EXECUTING [2s]",
		"> IDLE",
		"Downloading https://repo.maven.apache.org/foo.jar",
		"> Task :app:compileKotlin",
		"w: Main.kt:10:5 Unused variable x",
		"BUILD SUCCESSFUL in 4s",
		"12 actionable tasks: 1 executed, 11 up-to-date",
	}, "\n")
	filteredPass := ApplyWithOptions(gradleRule, []byte(passOut), 0, utf8cap.Budget(4000), FilterOptions{Command: "./gradlew build"})
	if strings.Contains(filteredPass, "UP-TO-DATE") || strings.Contains(filteredPass, "NO-SOURCE") || strings.Contains(filteredPass, ":app:emptyTask") || strings.Contains(filteredPass, "Downloading https://") {
		t.Fatalf("gradle pass filter leaked noise:\n%s", filteredPass)
	}
	if !strings.Contains(filteredPass, "w: Main.kt:10:5 Unused variable x") || !strings.Contains(filteredPass, "BUILD SUCCESSFUL in 4s") {
		t.Fatalf("gradle pass filter dropped warning or milestone:\n%s", filteredPass)
	}

	// Report task (e.g. `:app:dependencies`) preserves head+tail ends rather than stripping to milestones.
	var depLines []string
	depLines = append(depLines, "compileClasspath - Compile classpath for source set 'main'.")
	for i := 0; i < 60; i++ {
		depLines = append(depLines, fmt.Sprintf("+--- com.example:lib-%02d:1.0.%d padding dependency tree line", i, i))
	}
	depLines = append(depLines, `\--- org.jetbrains.kotlin:kotlin-stdlib:2.0.0`)
	depCompact := CompactPassingGradleOutput(strings.Join(depLines, "\n"), 600, 600, "./gradlew :app:dependencies")
	if !strings.Contains(depCompact, "compileClasspath") || !strings.Contains(depCompact, "kotlin-stdlib:2.0.0") || !strings.Contains(depCompact, "middle build output omitted") {
		t.Fatalf("expected report task head/tail preservation, got:\n%s", depCompact)
	}

	// Failure overflow strips `* Try:` advice and folds >=4 internal Gradle/JDK frames.
	var failLines []string
	failLines = append(failLines,
		"> Task :app:compileKotlin UP-TO-DATE",
		"> Task :app:test FAILED",
		"e: file:///src/App.kt:42:9 Unresolved reference: missingFn",
		"* What went wrong:",
		"Execution failed for task ':app:test'.",
		"* Try:",
		"> Run with --stacktrace option to get the stack trace.",
		"> Run with --info or --debug option to get more log output.",
		"> Get more help at https://help.gradle.org.",
		"Caused by: java.lang.IllegalStateException: broken",
		"    at com.myapp.Service.run(Service.kt:15)",
		"    at org.gradle.internal.dispatch.ProxyDispatchAdapter.dispatch(Proxy.java:1)",
		"    at org.gradle.execution.TaskExecutor.exec(TaskExecutor.java:2)",
		"    at org.gradle.process.internal.WorkerMain.run(WorkerMain.java:3)",
		"    at org.gradle.api.internal.tasks.ExecAction.execute(ExecAction.java:4)",
		"    at java.base/jdk.internal.reflect.NativeMethodAccessorImpl.invoke0(Native Method)",
		"    at com.myapp.Main.main(Main.kt:3)",
	)
	for i := 0; i < 20; i++ {
		failLines = append(failLines, fmt.Sprintf("detail context line %02d with extra padding to exceed small failure budget", i))
	}
	failLines = append(failLines, "BUILD FAILED in 5s")
	failOut := filterGradle(strings.Join(failLines, "\n"), 1, &FilterOptions{MaxBytes: 900, Command: "./gradlew test"})
	if strings.Contains(failOut, "Run with --stacktrace") {
		t.Fatalf("expected * Try: advice stripped on overflow:\n%s", failOut)
	}
	if !strings.Contains(failOut, "internal gradle/jdk frames omitted") {
		t.Fatalf("expected internal frames folded:\n%s", failOut)
	}
	if !strings.Contains(failOut, "com.myapp.Service.run") || !strings.Contains(failOut, "Unresolved reference: missingFn") {
		t.Fatalf("expected user frame and kotlin error preserved:\n%s", failOut)
	}
}

func TestGlobalAndProjectFiltersPrecedenceAndDiagnostics(t *testing.T) {
	homeDir := t.TempDir()
	projDir := t.TempDir()
	subDir := filepath.Join(projDir, "sub")
	if err := os.MkdirAll(filepath.Join(homeDir, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(projDir, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(subDir, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Global defines:
	// - "git-status" (trying to override built-in -> built-in MUST win!)
	// - "shared-tool" (overridden by valid project rule)
	// - "broken-in-proj" (project has INVALID rule with same ID -> must NOT shadow valid global rule!)
	// - "global-only"
	globalJSON := `{
  "rules": [
    {"id": "git-status", "match": "^git\\s+status", "keep": "GLOBAL_GIT"},
    {"id": "shared-tool", "match": "^mytool\\b", "keep": "GLOBAL_SHARED"},
    {"id": "broken-in-proj", "match": "^brokencli\\b", "keep": "GLOBAL_FALLBACK"},
    {"id": "global-only", "match": "^gtool\\b", "keep": "GLOBAL_ONLY"}
  ]
}`
	if err := os.WriteFile(filepath.Join(homeDir, ".agy-dart", "filters.json"), []byte(globalJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	projJSON := `{
  "rules": [
    {"id": "shared-tool", "match": "^mytool\\b", "keep": "PROJ_SHARED"},
    {"id": "broken-in-proj", "match": "^(a+)+$", "keep": "INVALID_REDOS"}
  ]
}`
	if err := os.WriteFile(filepath.Join(projDir, ".agy-dart", "filters.json"), []byte(projJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	subJSON := `{
  "rules": [
    {"id": "sub-tool", "match": "^mytool\\b", "keep": "SUB_OVERRIDE"}
  ]
}`
	if err := os.WriteFile(filepath.Join(subDir, ".agy-dart", "filters.json"), []byte(subJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		HomeDir: homeDir,
		CwdDir:  projDir,
		Vars: map[string]string{
			"HOME":        homeDir,
			"USERPROFILE": homeDir,
		},
	}

	// 1. Built-in beats project & global.
	r, ok := MatchWithConfig("git status", MatchOptions{Cwd: projDir, Env: env})
	if !ok || r.ID != "git-status" || r.Custom {
		t.Fatalf("expected built-in git-status to win, got %+v ok=%v", r, ok)
	}

	// 2. Valid project rule overrides global rule with same RawID.
	r, ok = MatchWithConfig("mytool run", MatchOptions{Cwd: projDir, Env: env})
	if !ok || r.ID != "custom:shared-tool" || !r.KeepPattern.MatchString("PROJ_SHARED") {
		t.Fatalf("expected project shared-tool to override global, got %+v ok=%v", r, ok)
	}

	// 3. Unwrapped Set-Location target dir takes precedence over caller cwd.
	r, ok = MatchWithConfig(`Set-Location sub; mytool run`, MatchOptions{Cwd: projDir, Env: env})
	if !ok || r.ID != "custom:sub-tool" || !r.KeepPattern.MatchString("SUB_OVERRIDE") {
		t.Fatalf("expected Set-Location target dir rule to win, got %+v ok=%v", r, ok)
	}

	// 4. Invalid/rejected project rule MUST NOT shadow valid global rule.
	r, ok = MatchWithConfig("brokencli check", MatchOptions{Cwd: projDir, Env: env})
	if !ok || r.ID != "custom:broken-in-proj" || !r.KeepPattern.MatchString("GLOBAL_FALLBACK") {
		t.Fatalf("expected valid global rule not shadowed by rejected project rule, got %+v ok=%v", r, ok)
	}

	// 5. Global-only rule matches when project doesn't define it.
	r, ok = MatchWithConfig("gtool exec", MatchOptions{Cwd: projDir, Env: env})
	if !ok || r.ID != "custom:global-only" {
		t.Fatalf("expected global-only rule, got %+v ok=%v", r, ok)
	}

	// 6. Custom rules reject -i / -s flags.
	if _, ok := MatchWithConfig("gtool exec -s", MatchOptions{Cwd: projDir, Env: env}); ok {
		t.Fatal("expected custom rule with -s to be skipped")
	}

	// 7. Dedup when cwd == HOME (should not duplicate rules in ResolveRulesForCommand).
	resolvedAtHome := ResolveRulesForCommand("gtool exec", MatchOptions{Cwd: homeDir, Env: env})
	countGlobalOnly := 0
	for _, rr := range resolvedAtHome {
		if rr.RawID == "global-only" {
			countGlobalOnly++
		}
	}
	if countGlobalOnly != 1 {
		t.Fatalf("expected deduped global-only rule at HOME, got count=%d", countGlobalOnly)
	}

	// 8. AGY_DART_FILTERS_PATH override + InspectGlobal / LoadGlobal.
	customGlobal := filepath.Join(t.TempDir(), "alt-filters.json")
	if err := os.WriteFile(customGlobal, []byte(`{"rules":[{"id":"alt","match":"^alttool\\b"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	envAlt := config.MapEnv{
		HomeDir: homeDir,
		CwdDir:  projDir,
		Vars: map[string]string{
			"HOME":                  homeDir,
			"USERPROFILE":           homeDir,
			"AGY_DART_FILTERS_PATH": customGlobal,
		},
	}
	if gotPath := GlobalFilterRulesPath(envAlt, ""); NormalizeFilterPathKey(gotPath) != NormalizeFilterPathKey(customGlobal) {
		t.Fatalf("GlobalFilterRulesPath = %q, want %q", gotPath, customGlobal)
	}
	gDiag := InspectGlobal(envAlt, "")
	if !gDiag.Exists || gDiag.Error != "" || gDiag.LoadedCount != 1 || len(gDiag.LoadedIDs) != 1 || gDiag.LoadedIDs[0] != "alt" {
		t.Fatalf("unexpected InspectGlobal: %+v", gDiag)
	}
	gRules, gRej := LoadGlobal(envAlt, "")
	if len(gRules) != 1 || len(gRej) != 0 {
		t.Fatalf("unexpected LoadGlobal: rules=%d rej=%d", len(gRules), len(gRej))
	}

	// 9. InspectProject reports file-level error cleanly.
	badDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(badDir, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, ".agy-dart", "filters.json"), []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	badDiag := InspectProject(pathutil.Abs(badDir))
	if !badDiag.Exists || badDiag.Error != "invalid_json" || badDiag.LoadedCount != 0 {
		t.Fatalf("expected invalid_json diagnostics, got %+v", badDiag)
	}
}

func TestTestRunnerDiagGroupingPreservesTAPDirectives(t *testing.T) {
	rule, ok := Match(Builtin(), "node --test", security.ShellAuto)
	if !ok {
		t.Fatal("expected test-runner match")
	}

	var lines []string
	lines = append(lines, "TAP version 13")
	for i := 1; i <= 25; i++ {
		lines = append(lines, fmt.Sprintf("src/spec_%02d.ts(%d,4): error TS2322: Type 'string' is not assignable to type 'number'.", i, i*2))
	}
	for i := 1; i <= 40; i++ {
		lines = append(lines, fmt.Sprintf("ok %d - skipped check %02d # SKIP requires live cluster credentials padding text", i, i))
	}

	// Tight budget: grouped diagnostics + TAP directive sample + existing CLI omitted marker.
	applied := ApplyStringWithOptions(rule, strings.Join(lines, "\n"), 1, utf8cap.Budget(1400), FilterOptions{
		Command:  "node --test",
		SourceID: "src-tap-dg-001",
	})
	if utf8cap.EscapedLen(applied) > 1400 {
		t.Fatalf("exceeded budget: %d > 1400", utf8cap.EscapedLen(applied))
	}
	for _, want := range []string{
		"diag-grouped",
		"25x (25 files) [TS2322]",
		"# SKIP requires live cluster credentials",
		"... [TAP directives omitted] ...",
	} {
		if !strings.Contains(applied, want) {
			t.Fatalf("missing expected %q in:\n%s", want, applied)
		}
	}
}
