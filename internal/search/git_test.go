package search

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/pathutil"
)

func TestRunGitSensitiveFileGuards(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(dir, "safe.txt"), []byte("CUSTOM_FLAG=hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "safe.txt")
	runGit("commit", "-m", "add safe")

	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("CUSTOM_FLAG=secret_env_val\nAPI_KEY=sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "safe.txt"), []byte("CUSTOM_FLAG=hello\nsafe_line=world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "-f", ".env", "safe.txt")
	runGit("commit", "-m", "touch env and safe")

	root := pathutil.Abs(dir)

	blockedCases := []struct {
		name string
		args []string
	}{
		{name: "grep -h", args: []string{"grep", "-h", "CUSTOM_FLAG"}},
		{name: "grep -nh", args: []string{"grep", "-nh", "CUSTOM_FLAG"}},
		{name: "grep --heading", args: []string{"grep", "--heading", "CUSTOM_FLAG"}},
		{name: "grep pathspec .env", args: []string{"grep", "CUSTOM_FLAG", ".env"}},
		{name: "grep -- .env", args: []string{"grep", "-e", "CUSTOM_FLAG", "--", ".env"}},
		{name: "show HEAD:.env", args: []string{"show", "HEAD:.env"}},
		{name: "show :0:.env", args: []string{"show", ":0:.env"}},
		{name: "show HEAD:./.env", args: []string{"show", "HEAD:./.env"}},
		{name: "cat-file -p HEAD:.env", args: []string{"cat-file", "-p", "HEAD:.env"}},
		{name: "blame .env", args: []string{"blame", ".env"}},
		{name: "log -- .env", args: []string{"log", "--", ".env"}},
		{name: "diff HEAD~1 -- .env", args: []string{"diff", "HEAD~1", "--", ".env"}},
	}

	for _, tc := range blockedCases {
		t.Run("blocked_"+tc.name, func(t *testing.T) {
			res, err := RunGit(context.Background(), root, tc.args, 40, true)
			if err == nil {
				t.Fatalf("expected error for %v, got nil (output=%q)", tc.args, res.GitOutput)
			}
		})
	}

	t.Run("show HEAD strips sensitive diff hunk", func(t *testing.T) {
		res, err := RunGit(context.Background(), root, []string{"show", "HEAD"}, 40, true)
		if err != nil {
			t.Fatalf("show HEAD failed: %v", err)
		}
		if strings.Contains(res.GitOutput, ".env") || strings.Contains(res.GitOutput, "secret_env_val") {
			t.Fatalf("expected .env diff section to be stripped, got %q", res.GitOutput)
		}
		if !strings.Contains(res.GitOutput, "safe.txt") || !strings.Contains(res.GitOutput, "safe_line=world") {
			t.Fatalf("expected safe.txt diff section to remain, got %q", res.GitOutput)
		}
	})

	t.Run("diff HEAD~1 HEAD strips sensitive diff hunk", func(t *testing.T) {
		res, err := RunGit(context.Background(), root, []string{"diff", "HEAD~1", "HEAD"}, 40, true)
		if err != nil {
			t.Fatalf("diff HEAD~1 HEAD failed: %v", err)
		}
		if strings.Contains(res.GitOutput, ".env") || strings.Contains(res.GitOutput, "secret_env_val") {
			t.Fatalf("expected .env diff section to be stripped, got %q", res.GitOutput)
		}
		if !strings.Contains(res.GitOutput, "safe.txt") || !strings.Contains(res.GitOutput, "safe_line=world") {
			t.Fatalf("expected safe.txt diff section to remain, got %q", res.GitOutput)
		}
	})

	t.Run("safe grep -n works", func(t *testing.T) {
		res, err := RunGit(context.Background(), root, []string{"grep", "-n", "CUSTOM_FLAG"}, 40, true)
		if err != nil {
			t.Fatalf("grep -n failed: %v", err)
		}
		if strings.Contains(res.GitOutput, ".env:") || strings.Contains(res.GitOutput, "secret_env_val") {
			t.Fatalf("expected .env match to be filtered out, got %q", res.GitOutput)
		}
		if !strings.Contains(res.GitOutput, "safe.txt:1:CUSTOM_FLAG=hello") {
			t.Fatalf("expected safe.txt match, got %q", res.GitOutput)
		}
	})

	t.Run("safe show HEAD:safe.txt works", func(t *testing.T) {
		res, err := RunGit(context.Background(), root, []string{"show", "HEAD:safe.txt"}, 40, true)
		if err != nil {
			t.Fatalf("show HEAD:safe.txt failed: %v", err)
		}
		if !strings.Contains(res.GitOutput, "safe_line=world") {
			t.Fatalf("expected safe.txt contents, got %q", res.GitOutput)
		}
	})
}

func TestRunGitColorAndContextLineHardening(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(dir, "my-safe-file.txt"), []byte("before_safe\nCUSTOM_FLAG=safe\nafter_safe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "my-safe-file.txt")
	runGit("commit", "-m", "add safe hyphenated file")

	envContent := "BEFORE_SECRET=super_secret_before\nCUSTOM_FLAG=env_match\nAFTER_SECRET=super_secret_after\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(envContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-safe-file.txt"), []byte("before_safe\nCUSTOM_FLAG=safe\nafter_safe\nfunc_body_line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "-f", ".env", "my-safe-file.txt")
	runGit("commit", "-m", "add env and update safe file")

	root := pathutil.Abs(dir)

	colorBlocked := [][]string{
		{"grep", "--color=always", "CUSTOM_FLAG"},
		{"grep", "--color", "CUSTOM_FLAG"},
		{"grep", "--color=auto", "CUSTOM_FLAG"},
		{"grep", "--color=true", "CUSTOM_FLAG"},
		{"show", "--color=always", "HEAD"},
		{"diff", "--color=always", "HEAD~1", "HEAD"},
		{"log", "-p", "-n", "1", "--color=always"},
	}
	for _, args := range colorBlocked {
		res, err := RunGit(context.Background(), root, args, 40, true)
		if err == nil {
			t.Fatalf("expected error for %v, got nil (output=%q)", args, res.GitOutput)
		}
	}

	// Repo-level color.ui=always must be neutralized by SafeGitConfigArgs and defense-in-depth ANSI stripping.
	runGit("config", "color.ui", "always")
	runGit("config", "color.grep", "always")
	runGit("config", "color.diff", "always")

	for _, args := range [][]string{
		{"grep", "CUSTOM_FLAG"},
		{"grep", "--color=never", "CUSTOM_FLAG"},
		{"grep", "--no-color", "CUSTOM_FLAG"},
	} {
		res, err := RunGit(context.Background(), root, args, 40, true)
		if err != nil {
			t.Fatalf("%v failed: %v", args, err)
		}
		if strings.Contains(res.GitOutput, ".env") || strings.Contains(res.GitOutput, "env_match") {
			t.Fatalf("%v leaked .env: %q", args, res.GitOutput)
		}
		if !strings.Contains(res.GitOutput, "my-safe-file.txt:CUSTOM_FLAG=safe") {
			t.Fatalf("%v missing safe match: %q", args, res.GitOutput)
		}
	}

	if res, err := RunGit(context.Background(), root, []string{"show", "HEAD"}, 40, true); err != nil {
		t.Fatalf("show HEAD with color.ui=always failed: %v", err)
	} else {
		if strings.Contains(res.GitOutput, ".env") || strings.Contains(res.GitOutput, "BEFORE_SECRET") || strings.Contains(res.GitOutput, "env_match") {
			t.Fatalf("show HEAD leaked .env: %q", res.GitOutput)
		}
		if !strings.Contains(res.GitOutput, "my-safe-file.txt") || !strings.Contains(res.GitOutput, "func_body_line") {
			t.Fatalf("show HEAD missing safe file diff: %q", res.GitOutput)
		}
	}

	// Context/function-context grep without -n must not leak .env context lines, while keeping safe hyphenated file context.
	contextCases := []struct {
		args    []string
		wantSub string
	}{
		{args: []string{"grep", "-C", "2", "CUSTOM_FLAG"}, wantSub: "my-safe-file.txt-before_safe"},
		{args: []string{"grep", "-A", "2", "CUSTOM_FLAG"}, wantSub: "my-safe-file.txt-after_safe"},
		{args: []string{"grep", "-B", "2", "CUSTOM_FLAG"}, wantSub: "my-safe-file.txt-before_safe"},
		{args: []string{"grep", "-p", "CUSTOM_FLAG"}, wantSub: "my-safe-file.txt"},
	}
	for _, tc := range contextCases {
		res, err := RunGit(context.Background(), root, tc.args, 40, true)
		if err != nil {
			t.Fatalf("%v failed: %v", tc.args, err)
		}
		if strings.Contains(res.GitOutput, ".env") || strings.Contains(res.GitOutput, "BEFORE_SECRET") || strings.Contains(res.GitOutput, "AFTER_SECRET") || strings.Contains(res.GitOutput, "env_match") {
			t.Fatalf("%v leaked .env context: %q", tc.args, res.GitOutput)
		}
		if !strings.Contains(res.GitOutput, tc.wantSub) {
			t.Fatalf("%v missing expected safe context %q in %q", tc.args, tc.wantSub, res.GitOutput)
		}
	}

	// Direct defense-in-depth checks on ANSI-colored lines, rev prefixes, and safe hyphenated paths.
	if !gitGrepLineIsSensitive("\x1b[35m.env\x1b[m\x1b[36m-\x1b[mSECRET=1") {
		t.Fatal("expected ANSI-colored .env context line to be detected as sensitive")
	}
	if !gitGrepLineIsSensitive("HEAD:.env-NEXT_SECRET=1") {
		t.Fatal("expected HEAD:.env-NEXT_SECRET=1 to be detected as sensitive")
	}
	if !gitGrepLineIsSensitive("dir/.env=func_header") {
		t.Fatal("expected dir/.env=func_header to be detected as sensitive")
	}
	if gitGrepLineIsSensitive("src/my-app.go-context line") {
		t.Fatal("false positive on safe hyphenated path src/my-app.go-context line")
	}
	filtered := filterSensitiveDiffSections([]string{
		"\x1b[1mdiff --git a/.env b/.env\x1b[m",
		"\x1b[32m+SECRET=1\x1b[m",
		"\x1b[1mdiff --git a/safe.txt b/safe.txt\x1b[m",
		"\x1b[32m+OK=1\x1b[m",
	})
	joined := strings.Join(filtered, "\n")
	if strings.Contains(joined, ".env") || strings.Contains(joined, "SECRET=1") || !strings.Contains(joined, "safe.txt") {
		t.Fatalf("unexpected filterSensitiveDiffSections result: %q", joined)
	}
}
