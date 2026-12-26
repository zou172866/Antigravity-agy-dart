package sandbox

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/pathutil"
)

func TestBuildNonInteractiveCheckEnvDefaultsAndOverrides(t *testing.T) {
	// Default: CI absent -> CI=1 added.
	envDefault := BuildNonInteractiveCheckEnv([]string{"PATH=/usr/bin"})
	if !hasExactEnv(envDefault, "CI=1") {
		t.Fatalf("expected default CI=1 in %v", envDefault)
	}

	// Explicit empty CI="" -> preserved, NOT overwritten with CI=1.
	envEmpty := BuildNonInteractiveCheckEnv([]string{"PATH=/usr/bin", "CI="})
	if !hasExactEnv(envEmpty, "CI=") {
		t.Fatalf("expected explicit empty CI= to be preserved in %v", envEmpty)
	}
	if hasExactEnv(envEmpty, "CI=1") {
		t.Fatalf("did not expect CI=1 override when CI= was set in %v", envEmpty)
	}

	// Explicit CI=0 -> preserved.
	envZero := BuildNonInteractiveCheckEnv([]string{"PATH=/usr/bin", "CI=0"})
	if !hasExactEnv(envZero, "CI=0") || hasExactEnv(envZero, "CI=1") {
		t.Fatalf("expected CI=0 preserved in %v", envZero)
	}
}

func TestPythonExecHonorsEnvAllowlistAndStripsSecrets(t *testing.T) {
	if _, err := resolvePythonBinary(); err != nil {
		t.Skipf("python runtime unavailable: %v", err)
	}
	baseEnv := append(os.Environ(),
		"VFOO=v-foo-ok",
		"VBAR=v-bar-blocked",
		"VX_API_KEY=must-strip-secret",
	)
	out, err := Run(context.Background(), Job{
		Language:     Python,
		Code:         "import os; print(os.environ.get('VFOO'), os.environ.get('VBAR'), os.environ.get('VX_API_KEY'), os.environ.get('PYTHONUTF8'))",
		Dir:          pathutil.Abs(t.TempDir()),
		Timeout:      15 * time.Second,
		Env:          baseEnv,
		EnvAllowlist: []string{"VFOO", "VX_API_KEY"},
	})
	if err != nil {
		t.Fatalf("python Run error: %v", err)
	}
	if !out.OK {
		t.Fatalf("python Run failed: exit=%d stderr=%q stdout=%q", out.ExitCode, out.Stderr, out.Stdout)
	}
	got := strings.TrimSpace(out.Stdout)
	want := "v-foo-ok None None 1"
	if got != want {
		t.Fatalf("python env = %q, want %q", got, want)
	}
}

func hasExactEnv(env []string, want string) bool {
	for _, entry := range env {
		if strings.EqualFold(want, entry) && strings.HasPrefix(entry, "CI=") {
			return entry == want
		}
		if entry == want {
			return true
		}
	}
	return false
}
