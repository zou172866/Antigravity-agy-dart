package sidecar

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func envSliceToMap(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

func TestBuildWindowsIslandEnv_MatchesNativeCppContract(t *testing.T) {
	cppPath := filepath.Join("..", "..", "native", "island-win", "src", "config.cpp")
	raw, err := os.ReadFile(cppPath)
	if err != nil {
		t.Fatalf("read %s: %v", cppPath, err)
	}
	re := regexp.MustCompile(`GetEnvWide\(L"(AGY_DART_ISLAND_[A-Z0-9_]+)"\)`)
	matches := re.FindAllStringSubmatch(string(raw), -1)
	cppKeys := make(map[string]bool, len(matches))
	for _, m := range matches {
		cppKeys[m[1]] = true
	}
	if len(cppKeys) == 0 {
		t.Fatalf("failed to extract AGY_DART_ISLAND_* keys from %s", cppPath)
	}

	st := PopoutStatus{
		AlwaysOnTop: true,
		Theme:       "mocha",
		Palette:     "sakura",
		Lang:        "zh",
		ShowQuota:   true,
		HostOnly:    true,
		AutoLaunch:  false,
	}
	env := buildWindowsIslandEnv("http://127.0.0.1:43210/", "tok-secret-123", st, PopoutRequest{}, 4242)
	emitted := envSliceToMap(env)

	for k := range emitted {
		if !cppKeys[k] {
			t.Errorf("buildWindowsIslandEnv emitted key %q not read by native/island-win/src/config.cpp", k)
		}
	}
	if emitted["AGY_DART_ISLAND_API_BASE"] != "http://127.0.0.1:43210" {
		t.Errorf("AGY_DART_ISLAND_API_BASE = %q, want http://127.0.0.1:43210", emitted["AGY_DART_ISLAND_API_BASE"])
	}
	if emitted["AGY_DART_ISLAND_TOKEN"] != "tok-secret-123" {
		t.Errorf("AGY_DART_ISLAND_TOKEN = %q", emitted["AGY_DART_ISLAND_TOKEN"])
	}
	if _, bad := emitted["AGY_DART_ISLAND_URL"]; bad {
		t.Errorf("Windows native island must not use AGY_DART_ISLAND_URL; config.cpp reads AGY_DART_ISLAND_API_BASE")
	}
	if emitted["AGY_DART_ISLAND_PARENT_PID"] != "4242" {
		t.Errorf("AGY_DART_ISLAND_PARENT_PID = %q, want 4242", emitted["AGY_DART_ISLAND_PARENT_PID"])
	}
}

func TestBuildMacOSIslandEnv_MatchesJXAContract(t *testing.T) {
	jxaPath := filepath.Join("..", "..", "sidecars", "dashboard", "popout-island-mac.js")
	raw, err := os.ReadFile(jxaPath)
	if err != nil {
		t.Fatalf("read %s: %v", jxaPath, err)
	}
	re := regexp.MustCompile(`readEnv\("(AGY_DART_ISLAND_[A-Z0-9_]+)"`)
	matches := re.FindAllStringSubmatch(string(raw), -1)
	jxaKeys := make(map[string]bool, len(matches))
	for _, m := range matches {
		jxaKeys[m[1]] = true
	}
	if len(jxaKeys) == 0 {
		t.Fatalf("failed to extract AGY_DART_ISLAND_* keys from %s", jxaPath)
	}

	st := PopoutStatus{
		AlwaysOnTop: true,
		Theme:       "light",
		Palette:     "macaron",
		Lang:        "en",
		HostOnly:    false,
	}
	env := buildMacOSIslandEnv("http://127.0.0.1:54321/", "tok-mac-999", st, PopoutRequest{}, 7777)
	emitted := envSliceToMap(env)

	for k := range emitted {
		if !jxaKeys[k] {
			t.Errorf("buildMacOSIslandEnv emitted key %q not read by sidecars/dashboard/popout-island-mac.js", k)
		}
	}
	u := emitted["AGY_DART_ISLAND_URL"]
	if !strings.HasPrefix(u, "http://127.0.0.1:54321/?") || !strings.Contains(u, "frameless=1") || !strings.Contains(u, "popout=1") {
		t.Errorf("unexpected macOS AGY_DART_ISLAND_URL = %q", u)
	}
	if strings.Contains(u, "token=") {
		t.Errorf("macOS standalone AGY_DART_ISLAND_URL must not leak token query param: %q", u)
	}
	if emitted["AGY_DART_ISLAND_HOST_ONLY"] != "0" {
		t.Errorf("AGY_DART_ISLAND_HOST_ONLY = %q, want 0", emitted["AGY_DART_ISLAND_HOST_ONLY"])
	}
	if emitted["AGY_DART_ISLAND_PARENT_PID"] != "7777" {
		t.Errorf("AGY_DART_ISLAND_PARENT_PID = %q, want 7777", emitted["AGY_DART_ISLAND_PARENT_PID"])
	}
}
