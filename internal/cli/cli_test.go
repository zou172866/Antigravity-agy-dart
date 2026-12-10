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
