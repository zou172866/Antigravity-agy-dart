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
	RoleMCPDaemon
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
	case RoleMCPDaemon:
		return "mcp-daemon"
	default:
		return "unknown"
	}
}

func (r Role) SilentStderr() bool {
	return r == RoleHook || r == RoleMCP || r == RoleMCPDaemon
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
	Direct          bool

	StateDir     string
	StateKey     string
	IdleTimeout  string
	DaemonAction string
	MCPTopology  string

	NoSyncHosts bool
	BinShim     bool
	BinShimDir  string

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
	Discover        bool
	SuggestFilters  bool
	Scope           string
	Iterations      int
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

var fastToolRoles = map[string]Role{
	"search": RoleSearch,
	"slice":  RoleSlice,
	"edit":   RoleEdit,
	"check":  RoleCheck,
}

var simpleStringFlags = map[string]func(*Command, string){
	"--target":       func(c *Command, v string) { c.Target = v },
	"--profile":      func(c *Command, v string) { c.Profile = v },
	"--state-dir":    func(c *Command, v string) { c.StateDir = v },
	"--state-key":    func(c *Command, v string) { c.StateKey = v },
	"--idle-timeout": func(c *Command, v string) { c.IdleTimeout = v },
	"--mode":         func(c *Command, v string) { c.Mode = v },
	"--tool-loading": func(c *Command, v string) { c.ToolLoading = v },
	"--rule":         func(c *Command, v string) { c.Rule = v },
	"--b64":          func(c *Command, v string) { c.B64 = v },
	"--orig-b64":     func(c *Command, v string) { c.OrigB64 = v },
	"--session":      func(c *Command, v string) { c.Session = v },
	"--note":         func(c *Command, v string) { c.Note = v },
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
	case "benchmark", "cache":
		cmd.Role = RoleBenchmark
		cmd.BenchmarkTarget = "cache"
		cmd.Recent = 10
	case "island":
		// The island owns its flags (--dock=...) and ignores unknown ones, so
		// a newer launcher never keeps an older island from starting.
		cmd.Role = RoleIsland
		return cmd, nil
	case "search", "slice", "edit", "check":
		cmd.Role = fastToolRoles[sub]
		err := parseFastToolCLI(&cmd, rest)
		return cmd, err
	case "compare", "session":
		return cmd, fmt.Errorf("%s requires the v1.22.17 benchmark CLI; use benchmark cache for the Go cache report", sub)
	case "memory":
		return cmd, fmt.Errorf("legacy memory operations require v1.22.17; use audit memory for a read-only report")
	case "swarm-brief":
		cmd.Role = RoleSwarmBrief
	case "mcp-config":
		cmd.Role = RoleMCPConfig
		cmd.Host = "generic"
		cmd.MCPConfigServer = "unified"
		cmd.SchemaProfile = "full"
		cmd.SchemaCompat = "standard"
	case "mcp-daemon":
		cmd.Role = RoleMCPDaemon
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
		case "--no-sync-hosts":
			cmd.NoSyncHosts = true
		case "--direct":
			cmd.Direct = true
		case "--mcp-topology":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			norm := strings.ToLower(strings.TrimSpace(v))
			if norm != "split" && norm != "unified" {
				return cmd, fmt.Errorf("invalid --mcp-topology %q (want split|unified)", v)
			}
			cmd.MCPTopology = norm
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
		case "--scope":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			norm := strings.ToLower(strings.TrimSpace(v))
			switch norm {
			case "all", "lifetime", "app", "session", "conversation":
				cmd.Scope = norm
			default:
				return cmd, fmt.Errorf("invalid --scope %q (want all|app|conversation)", v)
			}
		case "--iterations":
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return cmd, fmt.Errorf("invalid --iterations %q", v)
			}
			cmd.Iterations = n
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
		case "--discover":
			cmd.Discover = true
		case "--suggest-filters":
			cmd.SuggestFilters = true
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
		default:
			set, ok := simpleStringFlags[name]
			if !ok {
				return cmd, fmt.Errorf("unknown flag %q", name)
			}
			v, err := nextVal()
			if err != nil {
				return cmd, err
			}
			set(&cmd, v)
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
	case RoleMCPDaemon:
		if len(cmd.Positionals) > 0 {
			action := strings.ToLower(strings.TrimSpace(cmd.Positionals[0]))
			switch action {
			case "serve", "status", "stop", "reload":
				if action != "serve" {
					cmd.DaemonAction = action
				}
			default:
				return cmd, fmt.Errorf("unknown mcp-daemon action %q (want serve|status|stop|reload)", cmd.Positionals[0])
			}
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
			return cmd, fmt.Errorf("audit requires target (cache|cli|quota|memory|prefix-budget|harness|prompt|retro)")
		}
		target := cmd.Positionals[0]
		switch target {
		case "safety", "skills":
			cmd.AuditTarget = "cache"
			if target == "safety" {
				cmd.SafetyAudit = true
			} else {
				cmd.SkillsOnly = true
			}
		case "prefix":
			cmd.AuditTarget = "prefix-budget"
		case "session":
			return cmd, fmt.Errorf("audit %s requires v1.22.17; Go provides audit cache, cli, harness and retro", target)
		case "cache", "cli", "quota", "memory", "prefix-budget", "retro":
			cmd.AuditTarget = target
		case "harness", "prompt":
			cmd.AuditTarget = "harness"
		default:
			return cmd, fmt.Errorf("unknown audit target %q", target)
		}
		if !cmd.Help {
			if cmd.Discover && cmd.AuditTarget != "cli" {
				return cmd, fmt.Errorf("flag --discover is only supported with audit cli")
			}
			if cmd.SuggestFilters && (!cmd.Discover || cmd.AuditTarget != "cli") {
				return cmd, fmt.Errorf("flag --suggest-filters requires audit cli --discover")
			}
		}
	case RoleBenchmark:
		if len(cmd.Positionals) > 0 {
			target := cmd.Positionals[0]
			if target != "cache" && target != "cli" {
				return cmd, fmt.Errorf("unknown benchmark target %q", target)
			}
			cmd.BenchmarkTarget = target
		}
	}

	return cmd, nil
}
