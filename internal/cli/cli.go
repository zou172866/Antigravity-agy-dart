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
	RoleSearch
	RoleSlice
	RoleEdit
	RoleCheck
	RoleSwarmBrief
	RoleMCPConfig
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
	case RoleSearch:
		return "search"
	case RoleSlice:
		return "slice"
	case RoleEdit:
		return "edit"
	case RoleCheck:
		return "check"
	case RoleSwarmBrief:
		return "swarm-brief"
	case RoleMCPConfig:
		return "mcp-config"
	default:
		return "unknown"
	}
}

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
	ToolsRaw         string
	ToolsSet         bool
	SchemaCompat     string
	SchemaCompatSet  bool

	Host            string
	MCPConfigServer string
	Rules           bool
	RulesOnly       bool

	BinShim    bool
	BinShimDir string

	Cwd         string
	MaxChars    int
	HasMaxChars bool
	JSONRaw     string
	JSONRawSet  bool
	JSONB64     string
	JSONB64Set  bool
	FromFile    string
	FromFileSet bool
	Stdin       bool

	SearchType          string
	SearchPath          string
	SearchGlob          string
	SearchFileType      string
	SearchOutputMode    string
	SearchSortBy        string
	SearchContext       int
	SearchHasContext    bool
	SearchMaxResults    int
	SearchHasMaxResults bool
	SearchIgnoreCase    bool
	SearchCaseSensitive bool
	SearchMultiline     bool
	SearchEnclosing     bool

	SliceOutlines []string
	SliceSymbols  []string
	SliceMode     string

	EditSpecs          []EditFileSpec
	EditDiff           bool
	EditDiffSet        bool
	EditDryRun         bool
	EditDryRunSet      bool
	EditBestEffort     bool
	EditBestEffortSet  bool
	EditVerify         string
	EditVerifySet      bool
	EditVerifyTimeout  int
	EditMaxVerifyChars int

	CheckFailFast    bool
	CheckFailFastSet bool
	CheckOutputMode  string
	CheckConcurrency int
	CheckTimeoutSec  int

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
	ConfigDir       string
	WorkspaceOnly   bool
	SkillsOnly      bool
	MaxBytes        int
	Days            int
	Format          string
	HTMLPath        string
	BrainRoots      []string
	MemoryDir       string
	SafetyState     string
	Help            bool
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
	case "search":
		cmd.Role = RoleSearch
		if err := parseFastToolCLI(&cmd, rest); err != nil {
			return cmd, err
		}
		return cmd, nil
	case "slice":
		cmd.Role = RoleSlice
		if err := parseFastToolCLI(&cmd, rest); err != nil {
			return cmd, err
		}
		return cmd, nil
	case "edit":
		cmd.Role = RoleEdit
		if err := parseFastToolCLI(&cmd, rest); err != nil {
			return cmd, err
		}
		return cmd, nil
	case "check":
		cmd.Role = RoleCheck
		if err := parseFastToolCLI(&cmd, rest); err != nil {
			return cmd, err
		}
		return cmd, nil
	case "swarm-brief":
		cmd.Role = RoleSwarmBrief
	case "mcp-config":
		cmd.Role = RoleMCPConfig
		cmd.Host = "generic"
		cmd.MCPConfigServer = "unified"
		cmd.SchemaProfile = "full"
		cmd.SchemaCompat = "standard"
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
		case "--tools":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.ToolsRaw = v
			cmd.ToolsSet = true
		case "--schema-compat":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			norm := strings.ToLower(strings.TrimSpace(v))
			if norm != "standard" && norm != "minimal" {
				return cmd, fmt.Errorf("invalid --schema-compat %q (want standard|minimal)", v)
			}
			cmd.SchemaCompat = norm
			cmd.SchemaCompatSet = true
		case "--host":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.Host = strings.ToLower(strings.TrimSpace(v))
		case "--server":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			cmd.MCPConfigServer = strings.ToLower(strings.TrimSpace(v))
		case "--rules":
			cmd.Rules = true
		case "--rules-only":
			cmd.RulesOnly = true
		case "--bin-shim":
			cmd.BinShim = true
		case "--bin-shim-dir":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			if strings.TrimSpace(v) == "" {
				return cmd, fmt.Errorf("flag --bin-shim-dir requires a non-empty directory path")
			}
			cmd.BinShimDir = v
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
		case "--workspace", "-w":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			if strings.TrimSpace(v) == "" {
				return cmd, fmt.Errorf("flag %s requires a non-empty directory path", name)
			}
			cmd.Workspace = v
		case "--config-dir":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			if strings.TrimSpace(v) == "" {
				return cmd, fmt.Errorf("flag --config-dir requires a non-empty directory path")
			}
			cmd.ConfigDir = v
		case "--workspace-only":
			cmd.WorkspaceOnly = true
		case "--skills-only":
			cmd.SkillsOnly = true
		case "--max-bytes":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1024 {
				return cmd, fmt.Errorf("invalid --max-bytes %q (must be integer >= 1024)", v)
			}
			if n > 32768 {
				n = 32768
			}
			cmd.MaxBytes = n
		case "--days":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return cmd, fmt.Errorf("invalid --days %q", v)
			}
			cmd.Days = n
		case "--format":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			norm := strings.ToLower(strings.TrimSpace(v))
			if norm != "md" && norm != "json" {
				return cmd, fmt.Errorf("invalid --format %q (want md|json)", v)
			}
			cmd.Format = norm
			if norm == "json" {
				cmd.JSON = true
			}
		case "--html":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			if strings.TrimSpace(v) == "" {
				return cmd, fmt.Errorf("flag --html requires a non-empty path")
			}
			cmd.HTMLPath = v
		case "--brain-root":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			if strings.TrimSpace(v) == "" {
				return cmd, fmt.Errorf("flag --brain-root requires a non-empty directory path")
			}
			cmd.BrainRoots = append(cmd.BrainRoots, v)
		case "--memory-dir":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			if strings.TrimSpace(v) == "" {
				return cmd, fmt.Errorf("flag --memory-dir requires a non-empty directory path")
			}
			cmd.MemoryDir = v
		case "--safety-state":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			if strings.TrimSpace(v) == "" {
				return cmd, fmt.Errorf("flag --safety-state requires a non-empty path")
			}
			cmd.SafetyState = v
		case "-h", "--help":
			cmd.Help = true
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
		if cmd.Profile != "" {
			p := strings.ToLower(strings.TrimSpace(cmd.Profile))
			if p != "full" && p != "readonly" && p != "minimal" {
				return cmd, fmt.Errorf("invalid --profile %q (want full|readonly|minimal)", cmd.Profile)
			}
			cmd.Profile = p
		}
	case RoleMCPConfig:
		if len(cmd.Positionals) > 0 {
			return cmd, fmt.Errorf("unexpected positional argument %q for mcp-config (use --server)", cmd.Positionals[0])
		}
		switch cmd.Host {
		case "generic", "claude", "codex", "cursor", "agy":
		default:
			return cmd, fmt.Errorf("invalid --host %q (want generic|claude|codex|cursor|agy)", cmd.Host)
		}
		switch cmd.MCPConfigServer {
		case "unified", "fast", "context":
			if cmd.MCPConfigServer != "unified" && !cmd.SchemaProfileSet {
				cmd.SchemaProfile = "compact"
			}
		default:
			return cmd, fmt.Errorf("invalid --server %q (want unified|fast|context)", cmd.MCPConfigServer)
		}
		if cmd.Profile != "" {
			p := strings.ToLower(strings.TrimSpace(cmd.Profile))
			if p != "full" && p != "readonly" && p != "minimal" {
				return cmd, fmt.Errorf("invalid --profile %q (want full|readonly|minimal)", cmd.Profile)
			}
			cmd.Profile = p
		}
	case RoleSwarmBrief:
		if len(cmd.Positionals) > 0 {
			return cmd, fmt.Errorf("unexpected positional argument %q for swarm-brief", cmd.Positionals[0])
		}
		if cmd.Profile != "" {
			p := strings.ToLower(strings.TrimSpace(cmd.Profile))
			if p != "full" && p != "readonly" && p != "minimal" {
				return cmd, fmt.Errorf("invalid --profile %q (want full|readonly|minimal)", cmd.Profile)
			}
			cmd.Profile = p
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
			if cmd.Help {
				return cmd, nil
			}
			return cmd, fmt.Errorf("audit requires target (cache|quota|memory|prefix-budget|harness|prompt|retro)")
		}
		target := cmd.Positionals[0]
		switch target {
		case "cache", "quota", "memory", "prefix-budget", "retro":
			cmd.AuditTarget = target
		case "harness", "prompt":
			cmd.AuditTarget = "harness"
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
