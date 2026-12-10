package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	agydart "agy-dart"
	"agy-dart/internal/buildinfo"
	"agy-dart/internal/cli"
	"agy-dart/internal/clifilter"
	"agy-dart/internal/config"
	"agy-dart/internal/contexttools"
	"agy-dart/internal/devtools"
	"agy-dart/internal/fasttools"
	"agy-dart/internal/hooks"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/index"
	"agy-dart/internal/installer"
	"agy-dart/internal/islandwin"
	"agy-dart/internal/mcp"
	"agy-dart/internal/outline"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/sidecar"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

func main() {
	os.Exit(run(os.Args[1:], proc.Std()))
}

func run(args []string, io proc.Stdio) int {
	return runWithEnv(args, io, config.OSEnv())
}

func runWithEnv(args []string, io proc.Stdio, env config.Env) int {
	cmd, err := cli.Parse(args)
	if cmd.Role.SilentStderr() {
		proc.SilenceStderr()
	}
	if err != nil {
		if cmd.Role == cli.RoleHook {
			_, _ = fmt.Fprintln(io.Out, "{}")
			return 0
		}
		_, _ = fmt.Fprintf(io.Err, "agy-dart: %v\n", err)
		return 2
	}

	switch cmd.Role {
	case cli.RoleVersion:
		_, _ = fmt.Fprintln(io.Out, buildinfo.Version)
		return 0
	case cli.RoleHook:
		return runHook(cmd, io, env)
	case cli.RoleCLIFilter:
		return clifilter.Main(cmd.RawArgs, io, env)
	case cli.RoleMCP:
		return runMCP(cmd, io, env)
	case cli.RoleSidecar:
		browser := ""
		if cmd.Browser {
			browser = "browser"
		}
		return sidecar.Main(context.Background(), io, env, sidecar.Options{
			Popout:  cmd.Popout,
			Pin:     cmd.Pin,
			Browser: browser,
		})
	case cli.RoleIsland:
		return islandwin.Main(cmd.RawArgs[1:], io, env)
	case cli.RoleInstall, cli.RoleUninstall, cli.RoleDoctor, cli.RoleStatus, cli.RoleMode, cli.RoleToolLoading:
		return runInstaller(cmd, io, env)
	case cli.RoleOutline:
		return runOutline(cmd, io, env)
	case cli.RoleAudit:
		return runAudit(cmd, io, env)
	case cli.RoleBenchmark:
		return runBenchmark(cmd, io, env)
	default:
		_, _ = fmt.Fprintf(io.Err, "agy-dart: unknown role %s\n", cmd.Role)
		return 2
	}
}

func runHook(cmd cli.Command, io proc.Stdio, env config.Env) int {
	var ev hooks.Event
	switch cmd.HookEvent {
	case "session-start":
		ev = hooks.SessionStart
	case "pre-tool-use":
		ev = hooks.PreToolUse
	case "post-tool-use":
		ev = hooks.PostToolUse
	case "pre-invocation":
		ev = hooks.PreInvocation
	case "stop":
		ev = hooks.Stop
	default:
		_, _ = fmt.Fprintln(io.Out, "{}")
		return 0
	}
	return hooks.Run(ev, io, env)
}

func runMCP(cmd cli.Command, io proc.Stdio, env config.Env) int {
	mcpEnv := config.WithSandboxTmp(env, cmd.SandboxTmp)
	cfgProv := config.NewProvider(mcpEnv)
	pool := index.NewPool(0, 0)
	ws := workspace.NewResolver(cfgProv, mcpEnv)
	host := hostapi.New(hostapi.Options{})

	var (
		dbMu sync.Mutex
		db   *store.DB
	)
	storeOpenFn := func(pres store.Presence) (*store.DB, error) {
		dbMu.Lock()
		defer dbMu.Unlock()
		if db != nil {
			return db, nil
		}
		snap := cfgProv.Current()
		if snap.DBPath == "" {
			return nil, fmt.Errorf("store path is not configured")
		}
		absDB, err := pathutil.Resolve(mcpEnv.Cwd(), snap.DBPath)
		if err != nil {
			return nil, err
		}
		opened, err := store.Open(absDB, pres, store.ServerProfile)
		if err != nil {
			return nil, err
		}
		db = opened
		return db, nil
	}
	storeFn := func() (*store.DB, error) {
		return storeOpenFn(store.CreateIfMissing)
	}
	ws.SetExistingStore(func() (*store.DB, error) {
		return storeOpenFn(store.MustExist)
	})
	defer func() {
		dbMu.Lock()
		opened := db
		db = nil
		dbMu.Unlock()
		if opened != nil {
			_ = opened.Close()
		}
	}()

	profile := mcp.Compact
	if cmd.SchemaProfile == "full" {
		profile = mcp.Full
	}

	fastDeps := fasttools.Deps{
		Config:    cfgProv,
		Pool:      pool,
		Workspace: ws,
		Store:     storeFn,
	}
	ctxDeps := contexttools.Deps{
		Config:    cfgProv,
		Workspace: ws,
		Store:     storeFn,
		Host:      host,
		Profile:   profile,
		Env:       mcpEnv,
	}
	instructions := contexttools.CompactInstructions
	if profile == mcp.Full {
		instructions = contexttools.FullInstructions
	}

	opts := mcp.Options{
		Version: buildinfo.Version,
		Profile: profile,
	}
	switch cmd.MCPServer {
	case "fast":
		opts.Name = "agy-dart_fast"
		opts.Tools = fasttools.Tools(fastDeps)
	case "context":
		opts.Name = "agy-dart_context"
		opts.Instructions = instructions
		opts.Tools = contexttools.Tools(ctxDeps)
		opts.Resources = contexttools.Resources(buildinfo.Version)
	case "unified":
		opts.Name = "agy-dart"
		opts.Instructions = instructions
		opts.Tools = append(fasttools.Tools(fastDeps), contexttools.Tools(ctxDeps)...)
		opts.Resources = contexttools.Resources(buildinfo.Version)
	default:
		_, _ = fmt.Fprintf(io.Err, "agy-dart: unknown mcp server %q\n", cmd.MCPServer)
		return 2
	}

	return mcp.Serve(context.Background(), io, opts)
}

func runInstaller(cmd cli.Command, io proc.Stdio, env config.Env) int {
	var action installer.Action
	switch cmd.Role {
	case cli.RoleInstall:
		action = installer.ActionInstall
	case cli.RoleUninstall:
		action = installer.ActionUninstall
	case cli.RoleDoctor:
		action = installer.ActionDoctor
	case cli.RoleStatus:
		action = installer.ActionStatus
	case cli.RoleMode:
		action = installer.ActionMode
	case cli.RoleToolLoading:
		action = installer.ActionToolLoading
	}

	var targets []installer.TargetName
	if cmd.Target != "" {
		for _, part := range strings.Split(cmd.Target, ",") {
			if t := strings.TrimSpace(part); t != "" {
				targets = append(targets, installer.TargetName(t))
			}
		}
	}

	tl := installer.ToolLoading(cmd.ToolLoading)
	if norm := installer.NormalizeToolLoading(cmd.ToolLoading); norm != "" {
		tl = norm
	}

	var projectAbs pathutil.Abs
	if cmd.Project {
		cwd := env.Cwd()
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		if abs, err := pathutil.Resolve("", cwd); err == nil {
			projectAbs = abs
		}
	}

	return installer.Main(io, env, installer.Options{
		Action:      action,
		Targets:     targets,
		Profile:     cmd.Profile,
		MCPOnly:     cmd.MCPOnly,
		Mode:        installer.ReadMode(cmd.Mode),
		ToolLoading: tl,
		Project:     projectAbs,
		JSON:        cmd.JSON,
		Purge:       cmd.Purge,
	})
}

func runOutline(cmd cli.Command, io proc.Stdio, env config.Env) int {
	cwd := env.Cwd()
	if cwd == "" {
		cwd, _ = os.Getwd()
	}

	if cmd.Map {
		root := cmd.OutlinePath
		if root == "" {
			root = cwd
		}
		if root == "" {
			root = "."
		}
		tree, err := outline.RepoMap(root, nil, cmd.Depth)
		if err != nil {
			_, _ = fmt.Fprintf(io.Err, "agy-dart outline: %v\n", err)
			return 1
		}
		if cmd.JSON {
			enc := json.NewEncoder(io.Out)
			enc.SetIndent("", "  ")
			_ = enc.Encode(tree)
			return 0
		}
		writeTree(io, tree.Nodes, "")
		return 0
	}

	if cmd.OutlinePath == "" {
		_, _ = fmt.Fprintln(io.Err, "agy-dart outline: path required (or pass --map)")
		return 2
	}

	absPath := cmd.OutlinePath
	if !filepath.IsAbs(absPath) && cwd != "" {
		absPath = filepath.Join(cwd, absPath)
	}
	src, err := os.ReadFile(absPath)
	if err != nil {
		_, _ = fmt.Fprintf(io.Err, "agy-dart outline: %v\n", err)
		return 1
	}

	lineCount := countLines(src)
	syms := outline.Symbols(cmd.OutlinePath, src, cmd.Depth)
	if cmd.JSON {
		enc := json.NewEncoder(io.Out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(struct {
			Path    string           `json:"path"`
			Lines   int              `json:"lines"`
			Symbols []outline.Symbol `json:"symbols"`
		}{
			Path:    cmd.OutlinePath,
			Lines:   lineCount,
			Symbols: syms,
		})
		return 0
	}

	rendered := outline.Render(cmd.OutlinePath, lineCount, syms, utf8cap.Budget(utf8cap.MaxWireBytes))
	_, _ = fmt.Fprintln(io.Out, rendered)
	return 0
}

func countLines(src []byte) int {
	if len(src) == 0 {
		return 0
	}
	n := bytes.Count(src, []byte{'\n'})
	if src[len(src)-1] != '\n' {
		n++
	}
	return n
}

func writeTree(io proc.Stdio, nodes []outline.TreeNode, indent string) {
	for _, n := range nodes {
		suffix := ""
		if n.IsDir {
			suffix = "/"
		}
		_, _ = fmt.Fprintf(io.Out, "%s%s%s\n", indent, n.Name, suffix)
		if len(n.Children) > 0 {
			writeTree(io, n.Children, indent+"  ")
		}
	}
}

func runAudit(cmd cli.Command, io proc.Stdio, env config.Env) int {
	var (
		out string
		err error
	)
	switch cmd.AuditTarget {
	case "cache":
		out, err = devtools.RunCacheAudit(context.Background(), env, devtools.CacheAuditOptions{
			WorkspaceDir: cmd.Workspace,
			SafetyAudit:  cmd.SafetyAudit,
			NoLive:       cmd.NoLive,
			JSON:         cmd.JSON,
			Recent:       cmd.Recent,
		})
	case "quota":
		out, err = devtools.RunQuotaAudit(context.Background(), env, devtools.QuotaAuditOptions{
			NoLive: cmd.NoLive,
			JSON:   cmd.JSON,
		})
	case "memory":
		out, err = devtools.RunMemoryAudit(context.Background(), env, devtools.MemoryAuditOptions{
			WorkspaceDir: cmd.Workspace,
			Consolidate:  cmd.Consolidate,
			JSON:         cmd.JSON,
		})
	case "prefix-budget":
		cfgProv := config.NewProvider(env)
		pool := index.NewPool(0, 0)
		ws := workspace.NewResolver(cfgProv, env)
		host := hostapi.New(hostapi.Options{})
		fastTools := fasttools.Tools(fasttools.Deps{
			Config:    cfgProv,
			Pool:      pool,
			Workspace: ws,
		})
		ctxTools := contexttools.Tools(contexttools.Deps{
			Config:    cfgProv,
			Workspace: ws,
			Host:      host,
			Profile:   mcp.Compact,
			Env:       env,
		})
		rulesMD, _ := fs.ReadFile(agydart.Bundle(), "rules/AGENTS.md")
		skillMD, _ := fs.ReadFile(agydart.Bundle(), "skills/agy-dart/SKILL.md")
		out, err = devtools.RunPrefixBudget(devtools.PrefixBudgetInput{
			FastTools:           fastTools,
			ContextTools:        ctxTools,
			RulesMarkdown:       rulesMD,
			SkillMarkdown:       skillMD,
			ContextInstructions: contexttools.CompactInstructions,
			JSON:                cmd.JSON,
		})
	default:
		_, _ = fmt.Fprintf(io.Err, "agy-dart audit: unknown target %q\n", cmd.AuditTarget)
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintf(io.Err, "agy-dart audit %s: %v\n", cmd.AuditTarget, err)
		return 1
	}
	_, _ = fmt.Fprintln(io.Out, strings.TrimRight(out, "\n"))
	return 0
}

func runBenchmark(cmd cli.Command, io proc.Stdio, env config.Env) int {
	out, err := devtools.RunBenchmark(context.Background(), env, devtools.BenchmarkOptions{
		Target: cmd.BenchmarkTarget,
		Local:  cmd.Local,
		Recent: cmd.Recent,
		JSON:   cmd.JSON,
	})
	if err != nil {
		_, _ = fmt.Fprintf(io.Err, "agy-dart benchmark: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintln(io.Out, strings.TrimRight(out, "\n"))
	return 0
}
