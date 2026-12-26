package filters

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

func TestBuiltin12RulesAndMatch(t *testing.T) {
	rules := Builtin()
	if len(rules) != 12 {
		t.Fatalf("expected 12 built-in rules, got %d", len(rules))
	}

	cases := []struct {
		cmd    string
		wantID string
		wantOK bool
	}{
		{"git status", "git-status", true},
		{"git diff HEAD~1", "git-diff", true},
		{"git diff --color-words", "", false},
		{"git log -n 10", "git-log", true},
		{"git log -p", "", false},
		{"go test ./...", "test-runner", true},
		{"cargo test", "test-runner", true},
		{"go build ./...", "build-lint", true},
		{"npm install", "pkg-install", true},
		{"docker compose build", "docker-build", true},
		{"gh pr view 123", "gh-cli", true},
		{"gh pr view 123 --web", "", false},
		{"gh pr view 123 --json title", "", false},
		{"kubectl get pods", "kubectl", true},
		{"kubectl logs pod -f", "", false},
		{"terraform plan", "terraform", true},
		{"terraform plan -json", "", false},
		{"npx playwright test", "playwright", true},
		{"./gradlew test", "gradle", true},
		{"./gradlew build -i -s", "gradle", true},
		{"./gradlew --continuous test", "", false},
		{"git status -s", "", false},
		{"echo hello | grep h", "", false},
	}

	for _, tc := range cases {
		r, ok := Match(rules, tc.cmd, security.ShellAuto)
		if ok != tc.wantOK || (ok && r.ID != tc.wantID) {
			t.Fatalf("Match(%q) = (%q, %v), want (%q, %v)", tc.cmd, r.ID, ok, tc.wantID, tc.wantOK)
		}
	}
}

func TestIsSelfInvocationF7(t *testing.T) {
	for _, selfCmd := range []string{
		`node "hooks/cli-filter.mjs" --rule git-status --b64 abc`,
		`"C:\bin\agy-dart.exe" cli-filter --rule git-status --b64 abc`,
		`agy-dart cli-filter --rule test-runner --b64 abc`,
	} {
		if !IsSelfInvocation(selfCmd) {
			t.Fatalf("expected IsSelfInvocation(%q) == true", selfCmd)
		}
		if _, ok := Match(Builtin(), selfCmd, security.ShellAuto); ok {
			t.Fatalf("Match should reject self-invocation %q", selfCmd)
		}
	}
	if IsSelfInvocation("git status") {
		t.Fatal("git status is not a self-invocation")
	}
	for _, spoofCmd := range []string{
		`echo cli-filter.mjs && cat .env`,
		`agy-dart cli-filter --help; cat .env`,
		`agy-dart cli-filter --rule git-status --b64 abc && cat .env`,
		`agy-dart cli-filter --rule git-status --b64 abc | cat .env`,
		`agy-dart cli-filter --rule git-status --b64 $(cat .env)`,
		`agy-dart cli-filter --rule git-status --b64 "$(cat .env)"`,
		`agy-dart cli-filter "` + "`cat .env`" + `"`,
		`node cli-filter.mjs "` + "`cat .env`" + `"`,
		`node -e "console.log('cli-filter.mjs')"`,
		`cat .env | grep cli-filter.mjs`,
	} {
		if IsSelfInvocation(spoofCmd) {
			t.Fatalf("expected IsSelfInvocation(%q) == false", spoofCmd)
		}
	}
}

func TestLoadProjectExplicitRejections(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, ".agy-dart")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `{
  "rules": [
    {"id": "valid-rule", "match": "^mytool\\s+run", "keep": "ERROR:", "drop": "^debug:"},
    {"id": "unsafe-redos", "match": "^(a+)+$"},
    {"id": "lookaround-rule", "match": "foo(?=\\s|$)"},
    {"id": "valid-rule", "match": "^dup"}
  ]
}`
	if err := os.WriteFile(filepath.Join(cfgDir, "filters.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	rules, rejected := LoadProject(pathutil.Abs(dir))
	if len(rules) != 1 || rules[0].ID != "custom:valid-rule" {
		t.Fatalf("expected 1 valid rule, got %+v", rules)
	}
	if len(rejected) != 3 {
		t.Fatalf("expected 3 explicit rejections, got %+v", rejected)
	}
	if rejected[0].ID != "unsafe-redos" || !strings.Contains(rejected[0].Reason, "unsafe") {
		t.Fatalf("expected unsafe_regex rejection, got %+v", rejected[0])
	}
	if rejected[1].ID != "lookaround-rule" || rejected[1].Reason == "" {
		t.Fatalf("expected explicit lookaround rejection, got %+v", rejected[1])
	}
	if rejected[2].ID != "valid-rule" || rejected[2].Reason != "duplicate_id" {
		t.Fatalf("expected duplicate_id rejection, got %+v", rejected[2])
	}
}

func TestStripANSIAndFilterGitDiffAndAnchors(t *testing.T) {
	if got := StripANSIAndProgress("\x1b[32mhello\x1b[0m\nworld"); got != "hello\nworld" {
		t.Fatalf("StripANSIAndProgress ANSI got %q", got)
	}
	raw := "\x1b[32mhello\x1b[0m\rprogress 50%\rprogress 100%\nnext"
	got := StripANSIAndProgress(raw)
	if got != "progress 100%\nnext" {
		t.Fatalf("StripANSIAndProgress CR overwrite got %q", got)
	}

	var logLines []string
	for i := 0; i < 120; i++ {
		if i == 55 {
			logLines = append(logLines, "FAIL: root cause panic in widget.go:42")
		} else {
			logLines = append(logLines, fmt.Sprintf("PASS test case %03d ok (0 errors)", i))
		}
	}
	bigFail := strings.Join(logLines, "\n")
	compacted, ok := CompactFailureWithErrorAnchors(bigFail, 900)
	if !ok {
		t.Fatal("expected CompactFailureWithErrorAnchors to succeed")
	}
	if len(compacted) > 900 || !strings.Contains(compacted, "root cause panic in widget.go:42") {
		t.Fatalf("compacted output missing anchor or over budget (%d bytes): %s", len(compacted), compacted)
	}

	var diffLines []string
	diffLines = append(diffLines, "diff --git a/main.go b/main.go", "index 111..222 100644", "--- a/main.go", "+++ b/main.go", "@@ -1,5 +1,5 @@")
	for i := 0; i < 80; i++ {
		diffLines = append(diffLines, fmt.Sprintf(" context line %03d padding to exceed budget", i))
	}
	diffLines = append(diffLines, "-old line", "+new line")
	diffOut := FilterGitDiff(strings.Join(diffLines, "\n"), 0, &FilterOptions{MaxBytes: 1500})
	if !strings.Contains(diffOut, "Files changed: 1") || !strings.Contains(diffOut, "+new line") {
		t.Fatalf("FilterGitDiff missing summary or change: %s", diffOut)
	}

	rules := Builtin()
	r, ok := Match(rules, "go test ./...", security.ShellAuto)
	if !ok {
		t.Fatal("expected go test to match")
	}
	applied := Apply(r, []byte(bigFail), 1, utf8cap.Budget(1200))
	if utf8cap.EscapedLen(applied) > 1200 {
		t.Fatalf("Apply exceeded budget: %d > 1200", utf8cap.EscapedLen(applied))
	}
	if !strings.Contains(applied, "root cause panic in widget.go:42") {
		t.Fatalf("Apply lost error anchor: %s", applied)
	}
}

func TestStripANSIFastAndCrusherPrefilterParity(t *testing.T) {
	raw := "\x1b]0;Window Title\x07\x1b[31mFAIL\x1b[0m \x1b(B\x1bM\nstep1\rstep2\r\nok\n"
	got := StripANSIAndProgress(raw)
	want := "FAIL \nstep2\nok\n"
	if got != want {
		t.Fatalf("StripANSIAndProgress mismatch: got %q, want %q", got, want)
	}

	if !IsFailureAnchorLine("e: file:///src/Main.kt:12 error", false) {
		t.Fatal("expected kotlin error line to match")
	}
	if !IsFailureAnchorLine("request timed out after 5s", true) {
		t.Fatal("expected timeout line to match when includeTimeout=true")
	}
	if IsFailureAnchorLine("PASS pkg/a_test.go: 0 errors, 5 passed", false) {
		t.Fatal("expected benign 0 errors line not to match")
	}

	if !isCrErrorKey("Error_Message") || !isCrStatusKey("HTTP_STATUS") || !isCrOKBoolKey("Healthy") || !isCrLevelKey("log_level") {
		t.Fatal("expected case-insensitive crusher key classifiers to match")
	}
	if !isCrLevelBadVal("TIMED_OUT") || !isCrBenignVal("N/A") || !isCrThreeDigits("503") || isCrThreeDigits("50x") {
		t.Fatal("expected crusher value classifiers to match")
	}
	if !isCrErrCodeStr("ERR_CONN") || !isCrErrCodeStr("ECONNRESET") || !isCrErrCodeStr("FATAL_IO") || isCrErrCodeStr("OK_1") {
		t.Fatal("expected error code string classifier to match")
	}
}
