package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenCodeRoundTrip(t *testing.T) {
	ctx := context.Background()
	env, bin := testEnvAndSourceBin(t)
	opts := Options{Targets: []TargetName{TargetOpenCode}, SourceBinary: bin}
	dir := filepath.Join(env.Home(), ".config", "opencode")
	cfg := filepath.Join(dir, "opencode.json")
	plugin := filepath.Join(dir, "plugins", "agy-dart.js")
	install := func(mcpOnly bool) Result {
		t.Helper()
		opts.MCPOnly = mcpOnly
		r, err := Install(ctx, env, opts)
		if err != nil || !r.OK {
			t.Fatalf("install: %+v %v", r, err)
		}
		if report, err := Doctor(ctx, env, Options{Targets: opts.Targets, SourceBinary: bin}); err != nil || !report.OK {
			t.Fatalf("doctor: %+v %v", report, err)
		}
		if _, err := os.Stat(plugin); os.IsNotExist(err) != mcpOnly {
			t.Fatalf("unexpected plugin presence: %v", err)
		}
		return r
	}
	runtime := install(true).Runtime
	install(false)
	if r := install(false); r.Changed != 0 {
		t.Fatalf("idempotent install: %+v", r)
	}
	install(true)
	install(false)
	data, err := os.ReadFile(cfg)
	var doc struct {
		MCP struct {
			Servers map[string]struct {
				Type     string
				Command  []string
				Protocol string
				Codemode *bool
			}
		}
	}
	if err != nil || json.Unmarshal(data, &doc) != nil {
		t.Fatal("OpenCode config missing or invalid")
	}
	for _, name := range []string{"fast", "context"} {
		s := doc.MCP.Servers["agy_dart_"+name]
		if s.Type != "local" || len(s.Command) != 3 || s.Command[0] != filepath.Join(runtime, "bin", binaryFileName()) || s.Command[1] != "mcp" || s.Command[2] != name || s.Protocol != "legacy" || s.Codemode == nil || *s.Codemode {
			t.Fatalf("%s registration: %+v", name, s)
		}
	}
	skill := filepath.Join(dir, "skills", "agy-dart", "references", "error-playbook.md")
	if _, err := os.Stat(skill); err != nil {
		t.Fatal(err)
	}
	other := Options{Targets: []TargetName{TargetClaude}, SourceBinary: bin}
	if _, err := Install(ctx, env, other); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(ctx, env, other); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "bin", binaryFileName())); err != nil {
		t.Fatal("lost shared runtime")
	}
	if _, err := Uninstall(ctx, env, opts); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{cfg, plugin, skill, filepath.Join(runtime, "bin", binaryFileName())} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("left %s", p)
		}
	}
}

func TestOpenCodeJSONCPreservesUserEdits(t *testing.T) {
	for _, mcp := range []string{"", `"mcp": null,`, `"mcp":{"other":1,"servers":null},`, `"mcp":{"servers":{ /* note */ "other":{"enabled":true},}},`} {
		t.Run(mcp, func(t *testing.T) {
			ctx := context.Background()
			env, bin := testEnvAndSourceBin(t)
			opts := Options{Targets: []TargetName{TargetOpenCode}, SourceBinary: bin}
			dir := filepath.Join(env.Home(), ".config", "opencode")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "opencode.jsonc")
			raw := []byte("// leading\r\n{\r\n" + mcp + `"model":"a","plugins":["https://local/",],"big":9007199254740999,}`)
			if err := os.WriteFile(file, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Install(ctx, env, opts); err != nil {
				t.Fatal(err)
			}
			installed, err := os.ReadFile(file)
			if err != nil || !bytes.Contains(installed, []byte("agy_dart_context")) {
				t.Fatal("missing config")
			}
			edit := func(doc []byte) []byte {
				return bytes.Replace(doc, []byte(`"model":"a"`), []byte(`"model":"b",/* new */"username":"alice"`), 1)
			}
			if err := os.WriteFile(file, edit(installed), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Uninstall(ctx, env, opts); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(file)
			if err != nil || !bytes.Equal(got, edit(raw)) {
				t.Fatalf("user config changed %s: %v", got, err)
			}
		})
	}
}

func TestOpenCodeRejectsConflictingConfig(t *testing.T) {
	edit := openCodeServers("ours", "alternate")
	for _, text := range []string{
		`{"mcp":{"servers":{"agy_dart_fast":{"command":["user"]}}}}`,
		`{"mcp":{"agy_dart_fast":{"command":["legacy"]}}}`,
		`{"mcp":{},"mcp":{}}`, `{"mcp":{"servers":[]}}`, `{"mcp":{} /*`,
	} {
		if _, _, err := edit([]byte(text), JournalEntry{}, false); err == nil {
			t.Fatalf("accepted %s", text)
		}
	}
	cfg, undo, err := edit([]byte("{}"), JournalEntry{}, false)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(cfg), "ours", "user", 1)
	if _, _, err := edit([]byte(changed), JournalEntry{Path: "opencode.json", BlockUndo: undo}, true); err == nil {
		t.Fatal("removed modified server")
	}
}
