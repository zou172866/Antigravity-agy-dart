package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	stdlibio "io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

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
	"agy-dart/internal/mcpdaemon"
	"agy-dart/internal/mcpipc"
	"agy-dart/internal/outline"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
	"agy-dart/internal/sidecar"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

func isMCPDaemonServerArgs(args []string) bool {
	if len(args) == 0 || args[0] != "mcp-daemon" {
		return false
	}
	for _, a := range args[1:] {
		if a == "status" || a == "stop" || a == "reload" {
			return false
		}
	}
	return true
}

func main() {
	// Private stdin bridge for the bundled DSH adapter. No DB or MCP server.
	if len(os.Args) == 2 && os.Args[1] == "--dsh-instructions" {
		contexttools.DSHInstructions(os.Stdin, os.Stdout)
		return
	}
	if len(os.Args) > 1 && (os.Args[1] == "mcp" || isMCPDaemonServerArgs(os.Args[1:]) || os.Args[1] == "hook") {
		proc.SilenceStderr()
	}
	os.Exit(run(os.Args[1:], proc.Std()))
}

func run(args []string, io proc.Stdio) int {
	return runWithEnv(args, io, config.OSEnv())
}

func runWithEnv(args []string, io proc.Stdio, env config.Env) int {
	if len(args) > 0 && (args[0] == "mcp" || isMCPDaemonServerArgs(args) || args[0] == "hook") {
		isOSSerr := io.Err == os.Stderr
		proc.SilenceStderr()
		if isOSSerr {
			io.Err = stdlibio.Discard
		}
	}
	cmd, err := cli.Parse(args)
	if cmd.Role.SilentStderr() && !(cmd.Role == cli.RoleMCPDaemon && cmd.DaemonAction != "") {
		isOSSerr := io.Err == os.Stderr
		proc.SilenceStderr()
		if isOSSerr {
			io.Err = stdlibio.Discard
		}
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
	case cli.RoleMCPDaemon:
		return runMCPDaemon(cmd, io, env)
	case cli.RoleSidecar:
		browser := ""
		if cmd.Browser {
			browser = "browser"
		}
		return sidecar.Main(context.Background(), io, env, sidecar.Options{
			Installer: installer.ApplyPanelUpdate,
			Popout:    cmd.Popout,
			Pin:       cmd.Pin,
			Browser:   browser,
		})
	case cli.RoleIsland:
		return islandwin.Main(cmd.RawArgs[1:], io, env)
	case cli.RoleInstall, cli.RoleUninstall, cli.RoleDoctor, cli.RoleStatus, cli.RoleMode, cli.RoleToolLoading:
		return runInstaller(cmd, io, env)
	case cli.RoleOutline:
		return runOutline(cmd, io, env)
	case cli.RoleSearch, cli.RoleSlice, cli.RoleEdit, cli.RoleCheck:
		return runFastToolCLI(cmd, io, env)
	case cli.RoleSwarmBrief:
		return runSwarmBrief(cmd, io)
	case cli.RoleMCPConfig:
		return runMCPConfig(cmd, io, env)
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

type fastRuntime struct {
	cfgProv         *config.Provider
	fastDeps        fasttools.Deps
	existingStoreFn func() (*store.DB, error)
	closeFn         func()
}

func (r *fastRuntime) close() {
	if r != nil && r.closeFn != nil {
		r.closeFn()
	}
}

func newFastRuntime(toolEnv config.Env) *fastRuntime {
	cfgProv := config.NewProvider(toolEnv)
	pool := index.NewPool(0, 0)
	pool.EnableWatch()
	if home := strings.TrimSpace(toolEnv.Home()); home != "" {
		pool.SetSnapshotDir(filepath.Join(home, ".agy-dart", "index-snapshots"))
	}
	ws := workspace.NewResolver(cfgProv, toolEnv)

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
		dbPath := snap.EffectiveDBPath(toolEnv)
		if dbPath == "" {
			return nil, fmt.Errorf("store path is not configured")
		}
		absDB, err := pathutil.Resolve(toolEnv.Cwd(), dbPath)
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
	existingStoreFn := func() (*store.DB, error) {
		return storeOpenFn(store.MustExist)
	}
	ws.SetExistingStore(existingStoreFn)

	type queuedEvent struct {
		ev   store.Event
		done chan struct{}
	}
	var (
		evMu     sync.Mutex
		evClosed bool
		evCh     = make(chan queuedEvent, 64)
		evWG     sync.WaitGroup
	)
	evWG.Add(1)
	go func() {
		defer evWG.Done()
		for item := range evCh {
			if opened, err := storeFn(); err == nil && opened != nil {
				_, _ = opened.RecordEvent(item.ev)
			}
			if item.done != nil {
				close(item.done)
			}
		}
	}()
	const eventFlushWait = 600 * time.Millisecond
	recordEventAsync := func(ev store.Event) {
		var done chan struct{}
		if ev.ClaimFingerprint != "" {
			done = make(chan struct{})
		}
		queued := false
		evMu.Lock()
		if !evClosed {
			select {
			case evCh <- queuedEvent{ev: ev, done: done}:
				queued = true
			default:
			}
		}
		evMu.Unlock()
		if queued && done != nil {
			timer := time.NewTimer(eventFlushWait)
			select {
			case <-done:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			case <-timer.C:
			}
		}
	}

	closeFn := func() {
		evMu.Lock()
		if !evClosed {
			evClosed = true
			close(evCh)
		}
		evMu.Unlock()
		evWG.Wait()
		pool.Close()
		dbMu.Lock()
		opened := db
		db = nil
		dbMu.Unlock()
		if opened != nil {
			_ = opened.Close()
		}
	}
	return &fastRuntime{
		cfgProv: cfgProv,
		fastDeps: fasttools.Deps{
			Config:        cfgProv,
			Pool:          pool,
			Workspace:     ws,
			Store:         storeFn,
			RecordEventFn: recordEventAsync,
		},
		existingStoreFn: existingStoreFn,
		closeFn:         closeFn,
	}
}

func runMCP(cmd cli.Command, io proc.Stdio, env config.Env) int {
	mcpEnv := config.WithSandboxTmp(env, cmd.SandboxTmp)
	allowedNames, _, err := resolveAllowedToolNames(
		cmd.MCPServer,
		cmd.Profile,
		cmd.ToolsRaw,
		cmd.ToolsSet,
		mcpEnv,
		true,
	)
	if err != nil {
		_, _ = fmt.Fprintf(io.Err, "agy-dart mcp: %v\n", err)
		return 2
	}
	schemaCompat, _, err := resolveSchemaCompat(cmd, mcpEnv, true)
	if err != nil {
		_, _ = fmt.Fprintf(io.Err, "agy-dart mcp: %v\n", err)
		return 2
	}

	rt := newFastRuntime(mcpEnv)
	defer rt.close()
	host := hostapi.New(hostapi.Options{})

	profile := mcp.Compact
	if cmd.SchemaProfile == "full" {
		profile = mcp.Full
	}

	ctxDeps := contexttools.Deps{
		Config:    rt.cfgProv,
		Workspace: rt.fastDeps.Workspace,
		Store:     rt.fastDeps.Store,
		Host:      host,
		Profile:   profile,
		Env:       mcpEnv,
	}
	instructions := contexttools.CompactInstructions
	if profile == mcp.Full {
		instructions = contexttools.FullInstructions
	}

	opts := mcp.Options{
		Version:      buildinfo.Version,
		Profile:      profile,
		SchemaCompat: schemaCompat,
	}
	switch cmd.MCPServer {
	case "fast":
		opts.Name = "agy-dart_fast"
		opts.Tools = filterMCPTools(fasttools.Tools(rt.fastDeps), allowedNames)
	case "context":
		opts.Name = "agy-dart_context"
		opts.Instructions = instructions
		opts.Tools = filterMCPTools(contexttools.Tools(ctxDeps), allowedNames)
		opts.Resources = contexttools.Resources(buildinfo.Version)
	case "unified":
		opts.Name = "agy-dart"
		opts.Instructions = instructions
		all := append(fasttools.Tools(rt.fastDeps), contexttools.Tools(ctxDeps)...)
		opts.Tools = filterMCPTools(all, allowedNames)
		opts.Resources = contexttools.Resources(buildinfo.Version)
	default:
		_, _ = fmt.Fprintf(io.Err, "agy-dart: unknown mcp server %q\n", cmd.MCPServer)
		return 2
	}

	if !cmd.SandboxTmp && cmd.MCPServer != "fast" {
		defer installer.StartMCPUpdates(mcpEnv, resolveExecutablePath())()
	}
	return mcp.Serve(context.Background(), io, opts)
}

func runMCPDaemon(cmd cli.Command, io proc.Stdio, env config.Env) int {
	baseEnv := config.WithSandboxTmp(env, cmd.SandboxTmp)

	stateDir := strings.TrimSpace(cmd.StateDir)
	if stateDir == "" {
		stateDir = mcpipc.DefaultStateDir(baseEnv.Home())
	}
	binPath := resolveExecutablePath()
	stateKey := strings.TrimSpace(cmd.StateKey)
	if stateKey == "" {
		dbPath, _ := baseEnv.Lookup("AGY_DART_DB_PATH")
		cfgPath, _ := baseEnv.Lookup("AGY_DART_CONFIG_PATH")
		stateKey = mcpipc.StateKey(baseEnv.Home(), dbPath, cfgPath, cmd.SandboxTmp, binPath)
	}

	switch cmd.DaemonAction {
	case "status":
		st := mcpdaemon.QueryStatus(stateDir, stateKey)
		if cmd.JSON {
			b, _ := json.MarshalIndent(st, "", "  ")
			_, _ = fmt.Fprintln(io.Out, string(b))
		} else if st.Running {
			_, _ = fmt.Fprintf(io.Out, "running pid=%d addr=%s version=%s activeConns=%d\n", st.PID, st.Addr, st.Version, st.ActiveConns)
		} else {
			_, _ = fmt.Fprintf(io.Out, "stopped stateFile=%s\n", st.StateFile)
		}
		return 0
	case "stop":
		oldPID, prevConns, stopped, err := mcpdaemon.StopDaemon(stateDir, stateKey, 0)
		if err != nil {
			_, _ = fmt.Fprintf(io.Err, "agy-dart mcp-daemon stop: %v\n", err)
			return 1
		}
		if cmd.JSON {
			b, _ := json.MarshalIndent(map[string]any{
				"ok":                  true,
				"stopped":             stopped,
				"oldPid":              oldPID,
				"previousActiveConns": prevConns,
			}, "", "  ")
			_, _ = fmt.Fprintln(io.Out, string(b))
		} else if stopped {
			_, _ = fmt.Fprintf(io.Out, "stopped pid=%d previousActiveConns=%d\n", oldPID, prevConns)
		} else {
			_, _ = fmt.Fprintln(io.Out, "not running")
		}
		return 0
	case "reload":
		res, err := mcpdaemon.Reload(mcpdaemon.ReloadOptions{
			StateDir:    stateDir,
			StateKey:    stateKey,
			BinaryPath:  binPath,
			IdleTimeout: cmd.IdleTimeout,
			SandboxTmp:  cmd.SandboxTmp,
		})
		if err != nil {
			_, _ = fmt.Fprintf(io.Err, "agy-dart mcp-daemon reload: %v\n", err)
			return 1
		}
		if cmd.JSON {
			b, _ := json.MarshalIndent(res, "", "  ")
			_, _ = fmt.Fprintln(io.Out, string(b))
		} else {
			_, _ = fmt.Fprintf(io.Out, "reloaded oldPid=%d newPid=%d addr=%s version=%s previousActiveConns=%d\n",
				res.OldPID, res.NewPID, res.Addr, res.Version, res.PreviousActiveConns)
		}
		return 0
	}

	rt := newFastRuntime(baseEnv)
	defer rt.close()
	host := hostapi.New(hostapi.Options{})
	idleTimeout := mcpdaemon.ResolveIdleTimeout(cmd.IdleTimeout, baseEnv.Lookup)

	if !cmd.SandboxTmp {
		defer installer.StartMCPUpdates(baseEnv, binPath)()
	}
	err := mcpdaemon.Serve(context.Background(), mcpdaemon.Options{
		StateDir:    stateDir,
		StateKey:    stateKey,
		BinaryPath:  binPath,
		Version:     buildinfo.Version,
		IdleTimeout: idleTimeout,
		BuildServer: func(req mcpipc.HandshakeRequest) (*mcp.Server, error) {
			server := strings.ToLower(strings.TrimSpace(req.Server))
			if server == "" {
				server = "unified"
			}
			// Missing client settings must not fall back to the shim that launched the daemon.
			connEnv := config.WithSandboxTmp(config.MapEnv{
				HomeDir: baseEnv.Home(),
				CwdDir:  req.Cwd,
				Vars:    req.Env,
			}, req.SandboxTmp || cmd.SandboxTmp)

			allowedNames, _, err := resolveAllowedToolNames(
				server,
				req.Profile,
				req.Tools,
				req.ToolsSet,
				connEnv,
				true,
			)
			if err != nil {
				return nil, err
			}

			fakeCmd := cli.Command{
				SchemaCompat:    req.SchemaCompat,
				SchemaCompatSet: req.SchemaCompatSet,
			}
			schemaCompat, _, err := resolveSchemaCompat(fakeCmd, connEnv, true)
			if err != nil {
				return nil, err
			}

			schemaProf := strings.ToLower(strings.TrimSpace(req.SchemaProfile))
			if !req.SchemaProfileSet && schemaProf == "" {
				if server == "unified" {
					schemaProf = "full"
				} else {
					schemaProf = "compact"
				}
			}
			profile := mcp.Compact
			if schemaProf == "full" {
				profile = mcp.Full
			}

			connCfgProv := config.NewProvider(connEnv)
			connWS := workspace.NewResolver(connCfgProv, connEnv)
			connWS.SetExistingStore(rt.existingStoreFn)

			connFastDeps := fasttools.Deps{
				Config:        connCfgProv,
				Env:           connEnv,
				Pool:          rt.fastDeps.Pool,
				Workspace:     connWS,
				Store:         rt.fastDeps.Store,
				RecordEventFn: rt.fastDeps.RecordEventFn,
			}
			connCtxDeps := contexttools.Deps{
				Config:    connCfgProv,
				Workspace: connWS,
				Store:     rt.fastDeps.Store,
				Host:      host,
				Profile:   profile,
				Env:       connEnv,
			}
			instructions := contexttools.CompactInstructions
			if profile == mcp.Full {
				instructions = contexttools.FullInstructions
			}

			opts := mcp.Options{
				Version:      buildinfo.Version,
				Profile:      profile,
				SchemaCompat: schemaCompat,
			}
			switch server {
			case "fast":
				opts.Name = "agy-dart_fast"
				opts.Tools = filterMCPTools(fasttools.Tools(connFastDeps), allowedNames)
			case "context":
				opts.Name = "agy-dart_context"
				opts.Instructions = instructions
				opts.Tools = filterMCPTools(contexttools.Tools(connCtxDeps), allowedNames)
				opts.Resources = contexttools.Resources(buildinfo.Version)
			case "unified":
				opts.Name = "agy-dart"
				opts.Instructions = instructions
				all := append(fasttools.Tools(connFastDeps), contexttools.Tools(connCtxDeps)...)
				opts.Tools = filterMCPTools(all, allowedNames)
				opts.Resources = contexttools.Resources(buildinfo.Version)
			default:
				return nil, fmt.Errorf("unknown mcp server %q", server)
			}
			return mcp.NewServer(opts), nil
		},
	})
	if err != nil {
		return 1
	}
	return 0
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
		MCPTopology: cmd.MCPTopology,
		Project:     projectAbs,
		JSON:        cmd.JSON,
		Purge:       cmd.Purge,
		NoSyncHosts: cmd.NoSyncHosts,
		BinShim:     cmd.BinShim,
		BinShimDir:  cmd.BinShimDir,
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
	cfg := config.LoadWithWorkspace(env, cwd)
	guard := strings.ToLower(strings.TrimSpace(cfg.SensitiveFileGuard))
	denySensitive := guard != "off" && guard != "allow" && guard != "ignore"
	realAbs := absPath
	if resolved, rErr := filepath.EvalSymlinks(absPath); rErr == nil {
		realAbs = resolved
	}
	if denySensitive && (security.IsSensitivePath(absPath) || security.IsSensitivePath(realAbs)) {
		_, _ = fmt.Fprintf(io.Err, "agy-dart outline: blocked sensitive file %q because %s\n", filepath.Base(absPath), cfg.SensitiveFileGuardReason())
		return 1
	}
	const maxOutlineFileBytes = 10 * 1024 * 1024
	st, err := os.Stat(absPath)
	if err != nil {
		_, _ = fmt.Fprintf(io.Err, "agy-dart outline: %v\n", err)
		return 1
	}
	if !st.Mode().IsRegular() {
		_, _ = fmt.Fprintf(io.Err, "agy-dart outline: not a regular file: %s\n", cmd.OutlinePath)
		return 1
	}
	if st.Size() > maxOutlineFileBytes {
		_, _ = fmt.Fprintf(io.Err, "agy-dart outline: file exceeds 10 MiB outline limit: %s\n", cmd.OutlinePath)
		return 1
	}
	rawBytes, err := os.ReadFile(absPath)
	if err != nil {
		_, _ = fmt.Fprintf(io.Err, "agy-dart outline: %v\n", err)
		return 1
	}
	dec, err := utf8cap.DecodeText(rawBytes)
	if err != nil {
		_, _ = fmt.Fprintf(io.Err, "agy-dart outline: %v\n", err)
		return 1
	}
	src := dec.Data

	lineCount := countLines(src)
	syms := outline.Symbols(cmd.OutlinePath, src, cmd.Depth)
	if cmd.JSON {
		type outlineJSONDoc struct {
			Path      string           `json:"path"`
			Lines     int              `json:"lines"`
			Symbols   []outline.Symbol `json:"symbols"`
			Truncated bool             `json:"truncated,omitempty"`
		}
		encode := func(items []outline.Symbol, truncated bool) ([]byte, error) {
			return json.MarshalIndent(outlineJSONDoc{
				Path:      cmd.OutlinePath,
				Lines:     lineCount,
				Symbols:   items,
				Truncated: truncated,
			}, "", "  ")
		}
		outBytes, mErr := encode(syms, false)
		if mErr != nil {
			_, _ = fmt.Fprintf(io.Err, "agy-dart outline: %v\n", mErr)
			return 1
		}
		if len(outBytes)+1 > utf8cap.MaxWireBytes {
			lo, hi := 0, len(syms)
			best, _ := encode(nil, true)
			for lo <= hi {
				mid := (lo + hi) / 2
				cand, cErr := encode(syms[:mid], true)
				if cErr == nil && len(cand)+1 <= utf8cap.MaxWireBytes {
					best = cand
					lo = mid + 1
				} else {
					hi = mid - 1
				}
			}
			outBytes = best
		}
		_, _ = fmt.Fprintf(io.Out, "%s\n", outBytes)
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
	if cmd.Help {
		switch cmd.AuditTarget {
		case "cli":
			_, _ = fmt.Fprintln(io.Out, devtools.CLIAuditHelp())
			return 0
		case "harness":
			_, _ = fmt.Fprintln(io.Out, devtools.HarnessAuditHelp())
			return 0
		case "retro":
			_, _ = fmt.Fprintln(io.Out, devtools.RetroAuditHelp())
			return 0
		case "":
			_, _ = fmt.Fprintln(io.Out, "Usage: agy-dart audit <cache|cli|quota|memory|prefix-budget|harness|prompt|retro> [options]")
			return 0
		}
	}

	var (
		out string
		err error
	)
	switch cmd.AuditTarget {
	case "cache":
		out, err = devtools.RunCacheAudit(context.Background(), env, devtools.CacheAuditOptions{
			WorkspaceDir:  cmd.Workspace,
			ConfigDir:     cmd.ConfigDir,
			WorkspaceOnly: cmd.WorkspaceOnly,
			SkillsOnly:    cmd.SkillsOnly,
			SafetyAudit:   cmd.SafetyAudit,
			NoLive:        cmd.NoLive,
			JSON:          cmd.JSON,
			Recent:        cmd.Recent,
		})
	case "cli":
		out, err = devtools.RunCLIAudit(context.Background(), env, devtools.CLIAuditOptions{
			Days:           cmd.Days,
			Scope:          cmd.Scope,
			SessionID:      cmd.Session,
			JSON:           cmd.JSON,
			Discover:       cmd.Discover,
			SuggestFilters: cmd.SuggestFilters,
			Recent:         cmd.Recent,
			Workspace:      cmd.Workspace,
			BrainRoots:     cmd.BrainRoots,
		})
	case "quota":
		out, err = devtools.RunQuotaAudit(context.Background(), env, devtools.QuotaAuditOptions{
			NoLive: cmd.NoLive,
			JSON:   cmd.JSON,
		})
	case "memory":
		out, err = devtools.RunMemoryAudit(context.Background(), env, devtools.MemoryAuditOptions{
			WorkspaceDir: cmd.Workspace,
			MemoryDir:    cmd.MemoryDir,
			Consolidate:  cmd.Consolidate,
			JSON:         cmd.JSON,
		})
	case "prefix-budget":
		cfgProv := config.NewProvider(env)
		pool := index.NewPool(0, 0)
		defer pool.Close()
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
	case "harness":
		out, err = devtools.RunHarnessAudit(context.Background(), env, devtools.HarnessAuditOptions{
			Workspace:     cmd.Workspace,
			ConfigDir:     cmd.ConfigDir,
			WorkspaceOnly: cmd.WorkspaceOnly,
			MaxBytes:      cmd.MaxBytes,
			JSON:          cmd.JSON,
			Env:           env,
		})
	case "retro":
		out, err = devtools.RunRetroAudit(context.Background(), env, devtools.RetroAuditOptions{
			Days:            cmd.Days,
			Recent:          cmd.Recent,
			Workspace:       cmd.Workspace,
			Format:          cmd.Format,
			JSON:            cmd.JSON,
			HTMLPath:        cmd.HTMLPath,
			BrainRoots:      cmd.BrainRoots,
			MemoryDir:       cmd.MemoryDir,
			SafetyStatePath: cmd.SafetyState,
			Env:             env,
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
	if cmd.Help {
		if cmd.BenchmarkTarget == "cli" {
			_, _ = fmt.Fprintln(io.Out, devtools.CLIBenchmarkHelp())
			return 0
		}
		_, _ = fmt.Fprintln(io.Out, "Usage: agy-dart benchmark <cache|cli> [options]")
		return 0
	}

	var (
		out string
		err error
	)
	switch cmd.BenchmarkTarget {
	case "cli":
		binPath := ""
		if exe, exeErr := os.Executable(); exeErr == nil && !isGoTestBinary(exe) {
			binPath = exe
		}
		out, err = devtools.RunCLIBenchmark(context.Background(), env, devtools.CLIBenchmarkOptions{
			Iterations: cmd.Iterations,
			JSON:       cmd.JSON,
			BinaryPath: binPath,
			HookRunner: func(_ context.Context, stdin []byte, hEnv config.Env, _ string) ([]byte, int, error) {
				var outBuf, errBuf bytes.Buffer
				code := hooks.Run(hooks.PreToolUse, proc.Stdio{
					In:  bytes.NewReader(stdin),
					Out: &outBuf,
					Err: &errBuf,
				}, hEnv)
				return outBuf.Bytes(), code, nil
			},
		})
	default:
		out, err = devtools.RunBenchmark(context.Background(), env, devtools.BenchmarkOptions{
			Target: cmd.BenchmarkTarget,
			Local:  cmd.Local,
			Recent: cmd.Recent,
			JSON:   cmd.JSON,
		})
	}
	if err != nil {
		_, _ = fmt.Fprintf(io.Err, "agy-dart benchmark: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintln(io.Out, strings.TrimRight(out, "\n"))
	return 0
}

func isGoTestBinary(exe string) bool {
	base := strings.ToLower(filepath.Base(exe))
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}
