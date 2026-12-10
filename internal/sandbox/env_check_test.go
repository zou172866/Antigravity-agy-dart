package sandbox

import (
	"strings"
	"testing"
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
