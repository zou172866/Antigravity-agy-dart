package cli

import "testing"

func TestSilentStderrContract(t *testing.T) {
	silent := []Role{RoleHook, RoleMCP}
	for _, r := range silent {
		if !r.SilentStderr() {
			t.Fatalf("role %s must silence stderr", r)
		}
	}
	loud := []Role{
		RoleCLIFilter,
		RoleSidecar,
		RoleInstall,
		RoleUninstall,
		RoleDoctor,
		RoleStatus,
		RoleMode,
		RoleToolLoading,
		RoleOutline,
		RoleVersion,
		RoleAudit,
		RoleBenchmark,
		RoleIsland,
		RoleSearch,
		RoleSlice,
		RoleEdit,
		RoleCheck,
		RoleSwarmBrief,
		RoleMCPConfig,
		RoleUnknown,
	}
	for _, r := range loud {
		if r.SilentStderr() {
			t.Fatalf("role %s must NOT silence stderr (Interrogate F8)", r)
		}
	}
}

func TestParseRolesAndFlags(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
		check   func(t *testing.T, c Command)
	}{
		{
			name: "hook stop",
			args: []string{"hook", "stop"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleHook || c.HookEvent != "stop" || !c.Role.SilentStderr() {
					t.Fatalf("unexpected hook cmd: %+v", c)
				}
			},
		},
		{
			name: "mcp unified with flags",
			args: []string{"mcp", "--unified", "--sandbox-tmp", "--schema-profile", "full"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleMCP || !c.Unified || c.MCPServer != "unified" || !c.SandboxTmp || c.SchemaProfile != "full" {
					t.Fatalf("unexpected mcp cmd: %+v", c)
				}
			},
		},
		{
			name: "cli-filter",
			args: []string{"cli-filter", "--rule", "git-status", "--b64", "abc", "--orig-b64", "def", "--session", "s1", "--note", "n1"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleCLIFilter || c.Rule != "git-status" || c.B64 != "abc" || c.OrigB64 != "def" || c.Session != "s1" || c.Note != "n1" {
					t.Fatalf("unexpected cli-filter cmd: %+v", c)
				}
				if c.Role.SilentStderr() {
					t.Fatal("cli-filter must never silence stderr")
				}
			},
		},
		{
			name: "popout alias",
			args: []string{"popout", "--pin", "--browser"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleSidecar || !c.Popout || !c.Pin || !c.Browser {
					t.Fatalf("unexpected popout cmd: %+v", c)
				}
			},
		},
		{
			name: "install flags",
			args: []string{"install", "--target", "codex", "--profile", "strict", "--mcp-only", "--json", "--purge"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleInstall || c.Target != "codex" || c.Profile != "strict" || !c.MCPOnly || !c.JSON || !c.Purge {
					t.Fatalf("unexpected install cmd: %+v", c)
				}
			},
		},
		{
			name: "mode and tool-loading",
			args: []string{"mode", "--mode", "strict-8k", "--project"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleMode || c.Mode != "strict-8k" || !c.Project {
					t.Fatalf("unexpected mode cmd: %+v", c)
				}
			},
		},
		{
			name: "tool-loading flag",
			args: []string{"tool-loading", "--tool-loading", "lazy"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleToolLoading || c.ToolLoading != "lazy" {
					t.Fatalf("unexpected tool-loading cmd: %+v", c)
				}
			},
		},
		{
			name: "outline",
			args: []string{"outline", "pkg/foo.go", "--depth", "3", "--map", "--json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleOutline || c.OutlinePath != "pkg/foo.go" || c.Depth != 3 || !c.Map || !c.JSON {
					t.Fatalf("unexpected outline cmd: %+v", c)
				}
			},
		},
		{
			name: "version",
			args: []string{"version"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleVersion {
					t.Fatalf("unexpected version cmd: %+v", c)
				}
			},
		},
		{
			name: "audit cache with flags",
			args: []string{"audit", "cache", "--workspace", "/tmp/ws", "--safety-audit", "--no-live", "--json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "cache" || c.Workspace != "/tmp/ws" || !c.SafetyAudit || !c.NoLive || !c.JSON {
					t.Fatalf("unexpected audit cache cmd: %+v", c)
				}
			},
		},
		{
			name: "audit memory with consolidate",
			args: []string{"audit", "memory", "--workspace", ".", "--consolidate", "--json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "memory" || c.Workspace != "." || !c.Consolidate || !c.JSON {
					t.Fatalf("unexpected audit memory cmd: %+v", c)
				}
			},
		},
		{
			name: "audit prefix-budget",
			args: []string{"audit", "prefix-budget", "--json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "prefix-budget" || !c.JSON {
					t.Fatalf("unexpected audit prefix-budget cmd: %+v", c)
				}
			},
		},
		{
			name: "audit quota",
			args: []string{"audit", "quota"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "quota" {
					t.Fatalf("unexpected audit quota cmd: %+v", c)
				}
			},
		},
		{
			name:    "audit missing target",
			args:    []string{"audit"},
			wantErr: true,
		},
		{
			name:    "audit unknown target",
			args:    []string{"audit", "bogus"},
			wantErr: true,
		},
		{
			name: "benchmark default",
			args: []string{"benchmark", "--local", "--recent", "5", "--json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleBenchmark || c.BenchmarkTarget != "cache" || !c.Local || c.Recent != 5 || !c.JSON {
					t.Fatalf("unexpected benchmark cmd: %+v", c)
				}
			},
		},
		{
			name: "benchmark cache explicit",
			args: []string{"benchmark", "cache"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleBenchmark || c.BenchmarkTarget != "cache" || c.Recent != 10 {
					t.Fatalf("unexpected benchmark cache cmd: %+v", c)
				}
			},
		},
		{
			name:    "benchmark invalid recent",
			args:    []string{"benchmark", "--recent", "0"},
			wantErr: true,
		},
		{
			name:    "benchmark unknown target",
			args:    []string{"benchmark", "bogus"},
			wantErr: true,
		},
		{
			name: "island",
			args: []string{"island"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleIsland || c.Role.String() != "island" || len(c.RawArgs) != 1 {
					t.Fatalf("unexpected island cmd: %+v", c)
				}
			},
		},
		{
			name: "island passes its own flags through",
			args: []string{"island", "--dock=top-right", "--future-flag", "x"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleIsland || len(c.RawArgs) != 4 || c.RawArgs[1] != "--dock=top-right" {
					t.Fatalf("unexpected island cmd: %+v", c)
				}
			},
		},
		{
			name:    "invalid schema-profile",
			args:    []string{"mcp", "fast", "--schema-profile", "bogus"},
			wantErr: true,
		},
		{
			name:    "unknown command",
			args:    []string{"nope"},
			wantErr: true,
		},
		{
			name: "search inline",
			args: []string{"search", "foo", "--type", "regex", "--path", "internal", "--glob", "*.go"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleSearch || len(c.Positionals) != 1 || c.Positionals[0] != "foo" || c.SearchType != "regex" || c.SearchPath != "internal" || c.SearchGlob != "*.go" {
					t.Fatalf("unexpected search cmd: %+v", c)
				}
			},
		},
		{
			name: "edit inline",
			args: []string{"edit", "--path", "a.go", "--old", "v1", "--new", "", "--replace-all", "--start-line", "2", "--end-line", "9", "--diff", "--dry-run", "--verify", "go test ./..."},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleEdit || len(c.EditSpecs) != 1 || c.EditSpecs[0].Path != "a.go" || len(c.EditSpecs[0].Hunks) != 1 {
					t.Fatalf("unexpected edit cmd: %+v", c)
				}
				h := c.EditSpecs[0].Hunks[0]
				if h.Target != "v1" || h.Replacement != "" || !h.HasRepl || !h.ReplaceAll || h.StartLine != 2 || h.EndLine != 9 {
					t.Fatalf("unexpected edit hunk: %+v", h)
				}
				if !c.EditDiff || !c.EditDryRun || c.EditVerify != "go test ./..." {
					t.Fatalf("unexpected edit flags: %+v", c)
				}
			},
		},
		{
			name:    "edit rejects mixing --path/--old with --json",
			args:    []string{"edit", "--json", `{"edits":[]}`, "--path", "a.go", "--old", "a", "--new", "b"},
			wantErr: true,
		},
		{
			name: "mcp filtering and schema compat",
			args: []string{"mcp", "unified", "--profile", "readonly", "--tools", "batch_search,ctx_search", "--schema-compat", "minimal"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleMCP || c.MCPServer != "unified" || c.Profile != "readonly" || c.ToolsRaw != "batch_search,ctx_search" || !c.ToolsSet || c.SchemaCompat != "minimal" {
					t.Fatalf("unexpected mcp cmd: %+v", c)
				}
			},
		},
		{
			name: "mcp empty --tools preserves ToolsSet",
			args: []string{"mcp", "unified", "--tools", ""},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleMCP || !c.ToolsSet || c.ToolsRaw != "" {
					t.Fatalf("unexpected mcp empty tools cmd: %+v", c)
				}
			},
		},
		{
			name: "slice inline",
			args: []string{"slice", "--outline", "a.go"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleSlice || len(c.SliceOutlines) != 1 || c.SliceOutlines[0] != "a.go" {
					t.Fatalf("unexpected slice cmd: %+v", c)
				}
			},
		},
		{
			name: "check inline",
			args: []string{"check", "go test ./..."},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleCheck || len(c.Positionals) != 1 || c.Positionals[0] != "go test ./..." {
					t.Fatalf("unexpected check cmd: %+v", c)
				}
			},
		},
		{
			name: "mcp-config defaults and flags",
			args: []string{"mcp-config", "--host", "claude", "--server", "fast", "--profile", "minimal", "--schema-compat", "minimal", "--rules"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleMCPConfig || c.Host != "claude" || c.MCPConfigServer != "fast" || c.Profile != "minimal" || c.SchemaCompat != "minimal" || !c.Rules {
					t.Fatalf("unexpected mcp-config cmd: %+v", c)
				}
			},
		},
		{
			name: "install bin-shim flags",
			args: []string{"install", "--bin-shim", "--bin-shim-dir", "/tmp/bin"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleInstall || !c.BinShim || c.BinShimDir != "/tmp/bin" {
					t.Fatalf("unexpected install bin-shim cmd: %+v", c)
				}
			},
		},
		{
			name: "audit cache v1.21.17 flags",
			args: []string{"audit", "cache", "--config-dir", "/tmp/cfg", "--workspace-only", "--skills-only", "--json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "cache" || c.ConfigDir != "/tmp/cfg" || !c.WorkspaceOnly || !c.SkillsOnly || !c.JSON {
					t.Fatalf("unexpected audit cache cmd: %+v", c)
				}
			},
		},
		{
			name: "audit harness with flags",
			args: []string{"audit", "harness", "--workspace", "/tmp/ws", "--config-dir", "/tmp/cfg", "--workspace-only", "--max-bytes", "4096", "--json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "harness" || c.Workspace != "/tmp/ws" || c.ConfigDir != "/tmp/cfg" || !c.WorkspaceOnly || c.MaxBytes != 4096 || !c.JSON {
					t.Fatalf("unexpected audit harness cmd: %+v", c)
				}
			},
		},
		{
			name: "audit prompt alias maps to harness",
			args: []string{"audit", "prompt", "--help"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "harness" || !c.Help {
					t.Fatalf("unexpected audit prompt cmd: %+v", c)
				}
			},
		},
		{
			name:    "audit harness rejects small --max-bytes",
			args:    []string{"audit", "harness", "--max-bytes", "100"},
			wantErr: true,
		},
		{
			name: "audit retro with all flags",
			args: []string{"audit", "retro", "--days", "7", "--recent", "15", "-w", "/tmp/ws", "--format", "json", "--html", "/tmp/retro.html", "--brain-root", "/tmp/b1", "--brain-root", "/tmp/b2", "--memory-dir", "/tmp/mem", "--safety-state", "/tmp/safety.json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "retro" || c.Days != 7 || c.Recent != 15 || c.Workspace != "/tmp/ws" || c.Format != "json" || !c.JSON || c.HTMLPath != "/tmp/retro.html" || len(c.BrainRoots) != 2 || c.BrainRoots[0] != "/tmp/b1" || c.BrainRoots[1] != "/tmp/b2" || c.MemoryDir != "/tmp/mem" || c.SafetyState != "/tmp/safety.json" {
					t.Fatalf("unexpected audit retro cmd: %+v", c)
				}
			},
		},
		{
			name:    "audit retro rejects bad --format",
			args:    []string{"audit", "retro", "--format", "yaml"},
			wantErr: true,
		},
		{
			name:    "audit retro rejects bad --days",
			args:    []string{"audit", "retro", "--days", "0"},
			wantErr: true,
		},
		{
			name: "audit cli with flags",
			args: []string{"audit", "cli", "--days", "7", "--scope", "conversation", "--session", "conv-1", "--json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "cli" || c.Days != 7 || c.Scope != "conversation" || c.Session != "conv-1" || !c.JSON {
					t.Fatalf("unexpected audit cli cmd: %+v", c)
				}
			},
		},
		{
			name: "audit cli help",
			args: []string{"audit", "cli", "--help"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "cli" || !c.Help {
					t.Fatalf("unexpected audit cli --help cmd: %+v", c)
				}
			},
		},
		{
			name:    "audit cli rejects bad --scope",
			args:    []string{"audit", "cli", "--scope", "invalid"},
			wantErr: true,
		},
		{
			name: "audit cli --discover with flags",
			args: []string{"audit", "cli", "--discover", "--days", "7", "--recent", "25", "--workspace", "/repo", "--suggest-filters", "--json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleAudit || c.AuditTarget != "cli" || !c.Discover || !c.SuggestFilters || c.Days != 7 || c.Recent != 25 || c.Workspace != "/repo" || !c.JSON {
					t.Fatalf("unexpected audit cli --discover cmd: %+v", c)
				}
			},
		},
		{
			name:    "audit cli rejects --suggest-filters without --discover",
			args:    []string{"audit", "cli", "--suggest-filters"},
			wantErr: true,
		},
		{
			name:    "audit retro rejects --discover",
			args:    []string{"audit", "retro", "--discover"},
			wantErr: true,
		},
		{
			name: "benchmark cli with flags",
			args: []string{"benchmark", "cli", "--iterations", "5", "--json"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleBenchmark || c.BenchmarkTarget != "cli" || c.Iterations != 5 || !c.JSON {
					t.Fatalf("unexpected benchmark cli cmd: %+v", c)
				}
			},
		},
		{
			name: "benchmark cli help",
			args: []string{"benchmark", "cli", "--help"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleBenchmark || c.BenchmarkTarget != "cli" || !c.Help {
					t.Fatalf("unexpected benchmark cli --help cmd: %+v", c)
				}
			},
		},
		{
			name:    "benchmark cli rejects zero --iterations",
			args:    []string{"benchmark", "cli", "--iterations", "0"},
			wantErr: true,
		},
		{
			name: "mcp-daemon flags and silent stderr",
			args: []string{"mcp-daemon", "--state-dir", "/tmp/d", "--state-key", "abc", "--idle-timeout", "30s", "--sandbox-tmp"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleMCPDaemon || !c.Role.SilentStderr() || c.StateDir != "/tmp/d" || c.StateKey != "abc" || c.IdleTimeout != "30s" || !c.SandboxTmp {
					t.Fatalf("unexpected mcp-daemon cmd: %+v", c)
				}
			},
		},
		{
			name: "install mcp-topology and mcp-config direct",
			args: []string{"install", "--mcp-topology", "unified"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleInstall || c.MCPTopology != "unified" {
					t.Fatalf("unexpected install cmd: %+v", c)
				}
			},
		},
		{
			name: "mcp-config direct flag",
			args: []string{"mcp-config", "--direct"},
			check: func(t *testing.T, c Command) {
				if c.Role != RoleMCPConfig || !c.Direct || c.MCPConfigServer != "unified" {
					t.Fatalf("unexpected mcp-config cmd: %+v", c)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := Parse(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (%+v)", cmd)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			tc.check(t, cmd)
		})
	}
}

func TestParseFlagErrorMessages(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "missing simple string flag value",
			args: []string{"install", "--target"},
			want: "flag --target requires a value",
		},
		{
			name: "unknown flag without value",
			args: []string{"install", "--bogus"},
			want: `unknown flag "--bogus"`,
		},
		{
			name: "unknown flag with equals",
			args: []string{"install", "--bogus=1"},
			want: `unknown flag "--bogus"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.args)
			if err == nil {
				t.Fatalf("expected error %q, got nil", tc.want)
			}
			if err.Error() != tc.want {
				t.Fatalf("got error %q, want %q", err.Error(), tc.want)
			}
		})
	}
}
