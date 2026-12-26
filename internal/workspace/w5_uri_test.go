package workspace

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRootURIOrPathRejectsUnsafeFileURIs(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	dir := filepath.ToSlash(t.TempDir())
	if !strings.HasPrefix(dir, "/") {
		dir = "/" + dir
	}

	valid := []string{
		"file://" + dir,
		"file://localhost" + dir,
		"FILE://LOCALHOST" + dir,
	}
	for _, uri := range valid {
		if got := parseRootURIOrPath(uri, home); got == "" {
			t.Errorf("parseRootURIOrPath(%q) unexpectedly rejected valid local file URI", uri)
		}
	}

	invalid := []string{
		"file://attacker.com" + dir,
		"file://user:pass@localhost" + dir,
		"file://user@" + dir,
		"file://localhost:8080" + dir,
		"file://127.0.0.1" + dir,
		"file://" + dir + "?query=1",
		"file://" + dir + "?",
		"file://" + dir + "#frag",
		"file://" + dir + "#",
	}
	for _, uri := range invalid {
		if got := parseRootURIOrPath(uri, home); got != "" {
			t.Errorf("parseRootURIOrPath(%q) = %q, want empty rejection", uri, got)
		}
	}
}
