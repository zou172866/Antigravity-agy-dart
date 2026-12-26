package fasttools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/mcp"
	"agy-dart/internal/workspace"
)

func TestFasttoolsWorkspaceTightenOnlyConfig(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(filepath.Join(ws, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Put a sensitive .env file inside workspace.
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("API_KEY=secret_value_123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Tighten sensitiveFileGuard to "deny" in repo-local config while user config is default "off".
	if err := os.WriteFile(filepath.Join(ws, ".agy-dart", "config.json"), []byte(`{"sensitiveFileGuard":"deny"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{HomeDir: tmp, CwdDir: ws}
	prov := config.NewProvider(env)
	d := Deps{
		Config:    prov,
		Workspace: workspace.NewResolver(prov, env),
	}
	var readTool mcp.Tool
	for _, tl := range Tools(d) {
		if tl.Name == "read_slices" {
			readTool = tl
			break
		}
	}

	args, _ := json.Marshal(map[string]any{
		"cwd":        ws,
		"lineRanges": []string{".env:1-5"},
	})
	rep := readTool.Call(context.Background(), mcp.Call{Args: args})
	payload := rep.Fit(defaultInlineCap)
	if !strings.Contains(strings.ToLower(payload.Text), "sensitive") && !strings.Contains(strings.ToLower(payload.Text), "blocked") && !strings.Contains(strings.ToLower(payload.Text), "denied") {
		t.Fatalf("expected repo-local sensitiveFileGuard=deny to block .env read, got: %s", payload.Text)
	}

	// Now user/env sets sensitiveFileGuard=deny and repo-local tries to weaken it to "off".
	envStrict := config.MapEnv{
		HomeDir: tmp,
		CwdDir:  ws,
		Vars:    map[string]string{"AGY_DART_SENSITIVE_FILE_GUARD": "deny"},
	}
	if err := os.WriteFile(filepath.Join(ws, ".agy-dart", "config.json"), []byte(`{"sensitiveFileGuard":"off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	provStrict := config.NewProvider(envStrict)
	dStrict := Deps{
		Config:    provStrict,
		Workspace: workspace.NewResolver(provStrict, envStrict),
	}
	for _, tl := range Tools(dStrict) {
		if tl.Name == "read_slices" {
			readTool = tl
			break
		}
	}
	rep2 := readTool.Call(context.Background(), mcp.Call{Args: args})
	payload2 := rep2.Fit(defaultInlineCap)
	if strings.Contains(payload2.Text, "secret_value_123456") {
		t.Fatalf("repo-local config weakened sensitiveFileGuard=deny and leaked .env: %s", payload2.Text)
	}
}
