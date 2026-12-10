package cli

import (
	"fmt"
	"strconv"
	"strings"
)

type Role uint8

const (
	RoleUnknown Role = iota
	RoleHook
	RoleCLIFilter
	RoleMCP
	RoleSidecar
	RoleInstall
	RoleUninstall
	RoleDoctor
	RoleStatus
	RoleMode
	RoleToolLoading
	RoleOutline
	RoleVersion
	RoleAudit
	RoleBenchmark
	RoleIsland
)

func (r Role) String() string {
	switch r {
	case RoleHook:
		return "hook"
	case RoleCLIFilter:
		return "cli-filter"
	case RoleMCP:
		return "mcp"
	case RoleSidecar:
		return "sidecar"
	case RoleInstall:
		return "install"
	case RoleUninstall:
		return "uninstall"
	case RoleDoctor:
		return "doctor"
	case RoleStatus:
		return "status"
	case RoleMode:
		return "mode"
	case RoleToolLoading:
		return "tool-loading"
	case RoleOutline:
		return "outline"
	case RoleVersion:
		return "version"
	case RoleAudit:
		return "audit"
	case RoleBenchmark:
		return "benchmark"
	case RoleIsland:
		return "island"
	default:
		return "unknown"
	}
}

// SilentStderr reports whether stderr must be redirected to the null device at
// process startup. Only hook and mcp silence stderr; cli-filter preserves stderr
// for its missing --b64 and error diagnostics (Interrogate F8).
func (r Role) SilentStderr() bool {
	return r == RoleHook || r == RoleMCP
}

type Command struct {
	Role Role

	HookEvent string

	MCPServer        string
	Unified          bool
	SandboxTmp       bool
	SchemaProfile    string
	SchemaProfileSet bool

	Rule    string
	B64     string
	OrigB64 string
	Session string
	Note    string

	Popout  bool
	Pin     bool
	Browser bool

	Target      string
	Profile     string
	MCPOnly     bool
	JSON        bool
	Mode        string
	ToolLoading string
	Project     bool
	Purge       bool

	OutlinePath string
	Depth       int
	Map         bool

	AuditTarget     string
	BenchmarkTarget string
	Workspace       string
	SafetyAudit     bool
	NoLive          bool
	Consolidate     bool
	Local           bool
	Recent          int

	Positionals []string
	RawArgs     []string
}

func Parse(args []string) (Command, error) {
	if len(args) == 0 {
		return Command{Role: RoleUnknown}, fmt.Errorf("missing command")
	}

	var cmd Command
	cmd.RawArgs = append([]string(nil), args...)
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "hook":
		cmd.Role = RoleHook
	case "cli-filter":
		cmd.Role = RoleCLIFilter
	case "mcp":
		cmd.Role = RoleMCP
		cmd.SchemaProfile = "compact"
	case "sidecar", "dashboard":
		cmd.Role = RoleSidecar
	case "popout":
		cmd.Role = RoleSidecar
		cmd.Popout = true
	case "install":
		cmd.Role = RoleInstall
	case "uninstall":
		cmd.Role = RoleUninstall
	case "doctor":
		cmd.Role = RoleDoctor
	case "status":
		cmd.Role = RoleStatus
	case "mode":
		cmd.Role = RoleMode
	case "tool-loading":
		cmd.Role = RoleToolLoading
	case "outline":
		cmd.Role = RoleOutline
		cmd.Depth = 8
	case "version", "--version", "-v":
		cmd.Role = RoleVersion
	case "audit":
		cmd.Role = RoleAudit
	case "benchmark":
		cmd.Role = RoleBenchmark
		cmd.BenchmarkTarget = "cache"
		cmd.Recent = 10
	case "island":
		// The island owns its flags (--dock=...) and ignores unknown ones, so
		// a newer launcher never keeps an older island from starting.
		cmd.Role = RoleIsland
		return cmd, nil
	default:
		return Command{Role: RoleUnknown}, fmt.Errorf("unknown command %q", sub)
	}

	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			cmd.Positionals = append(cmd.Positionals, arg)
			continue
		}

		name, val, hasEq := strings.Cut(arg, "=")
		nextVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(rest) {
				return "", fmt.Errorf("flag %s requires a value", name)
			}
			i++
			return rest[i], nil
		}

		switch name {
		case "--unified":
			cmd.Unified = true
			if cmd.Role == RoleMCP {
				cmd.MCPServer = "unified"
			}
		case "--sandbox-tmp":
			cmd.SandboxTmp = true
		case "--schema-profile":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			if v != "compact" && v != "full" {
				return cmd, fmt.Errorf("invalid --schema-profile %q (want compact|full)", v)
			}
			cmd.SchemaProfile = v
			cmd.SchemaProfileSet = true
		case "--popout":
			cmd.Popout = true
		case "--pin":
			cmd.Pin = true
		case "--browser":
			cmd.Browser = true
		case "--target":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.Target = v
		case "--profile":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.Profile = v
		case "--mcp-only":
			cmd.MCPOnly = true
		case "--json":
			cmd.JSON = true
		case "--mode":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.Mode = v
		case "--tool-loading":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.ToolLoading = v
		case "--project":
			cmd.Project = true
		case "--purge":
			cmd.Purge = true
		case "--depth":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			d, err := strconv.Atoi(v)
			if err != nil || d < 0 {
				return cmd, fmt.Errorf("invalid --depth %q", v)
			}
			cmd.Depth = d
		case "--map":
			cmd.Map = true
		case "--workspace":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.Workspace = v
		case "--safety-audit":
			cmd.SafetyAudit = true
		case "--no-live":
			cmd.NoLive = true
		case "--consolidate":
			cmd.Consolidate = true
		case "--local":
			cmd.Local = true
		case "--recent":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return cmd, fmt.Errorf("invalid --recent %q", v)
			}
			cmd.Recent = n
		case "--rule":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.Rule = v
		case "--b64":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.B64 = v
		case "--orig-b64":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.OrigB64 = v
		case "--session":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.Session = v
		case "--note":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.Note = v
		default:
			return cmd, fmt.Errorf("unknown flag %q", name)
		}
	}

	switch cmd.Role {
	case RoleHook:
		if len(cmd.Positionals) == 0 {
			return cmd, fmt.Errorf("hook requires event name")
		}
		ev := cmd.Positionals[0]
		switch ev {
		case "session-start", "pre-tool-use", "post-tool-use", "pre-invocation", "stop":
			cmd.HookEvent = ev
		default:
			return cmd, fmt.Errorf("unknown hook event %q", ev)
		}
	case RoleMCP:
		if cmd.MCPServer == "" && len(cmd.Positionals) > 0 {
			cmd.MCPServer = cmd.Positionals[0]
		}
		if cmd.MCPServer == "" {
			return cmd, fmt.Errorf("mcp requires server name (fast|context|unified)")
		}
		switch cmd.MCPServer {
		case "fast", "context", "unified":
			if cmd.MCPServer == "unified" {
				cmd.Unified = true
				if !cmd.SchemaProfileSet {
					cmd.SchemaProfile = "full"
				}
			}
		default:
			return cmd, fmt.Errorf("unknown mcp server %q", cmd.MCPServer)
		}
	case RoleMode:
		if cmd.Mode == "" && len(cmd.Positionals) > 0 {
			cmd.Mode = cmd.Positionals[0]
		}
	case RoleToolLoading:
		if cmd.ToolLoading == "" && len(cmd.Positionals) > 0 {
			cmd.ToolLoading = cmd.Positionals[0]
		}
	case RoleOutline:
		if len(cmd.Positionals) > 0 {
			cmd.OutlinePath = cmd.Positionals[0]
		}
	case RoleAudit:
		if len(cmd.Positionals) == 0 {
			return cmd, fmt.Errorf("audit requires target (cache|quota|memory|prefix-budget)")
		}
		target := cmd.Positionals[0]
		switch target {
		case "cache", "quota", "memory", "prefix-budget":
			cmd.AuditTarget = target
		default:
			return cmd, fmt.Errorf("unknown audit target %q", target)
		}
	case RoleBenchmark:
		if len(cmd.Positionals) > 0 {
			target := cmd.Positionals[0]
			if target != "cache" {
				return cmd, fmt.Errorf("unknown benchmark target %q", target)
			}
			cmd.BenchmarkTarget = target
		}
	}

	return cmd, nil
}
