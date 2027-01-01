package hooks

import (
	"agy-dart/internal/clifilter"
	"agy-dart/internal/filters"
	"agy-dart/internal/lazyre"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	defaultNoiseMaxBytes               = 16 * 1024
	defaultSourceMaxBytes              = 45 * 1024
	defaultPatchMaxBytes               = 128 * 1024
	defaultShellDumpMaxBytes           = 16 * 1024
	defaultConfirmTTLMs                = 5 * 60 * 1000
	defaultDiffReadMaxAgeMs            = 30 * 60 * 1000
	defaultLongCmdAutoAsyncMinNotifSec = 180
)

var (
	daemonCmdRE = lazyre.New(`(?i)\b(?:npm\s+run\s+(?:dev|start|serve)|vite|next\s+dev|webpack\s+serve|nodemon|air|uvicorn|flask\s+run|rails\s+server|cargo\s+watch)\b`)

	// shellAnalyzeFn allows unit tests to inject a panicking analyzer to verify
	// local fail-closed panic recovery without altering production behavior.
	shellAnalyzeFn = security.AnalyzeShell
)

type preToolUseHandler struct{}

func (preToolUseHandler) Gate(_ *Runtime) Step[PreToolVerdict] {
	return Continue[PreToolVerdict]()
}

func (preToolUseHandler) Fast(rt *Runtime, c Call) Step[PreToolVerdict] {
	if c.Tool == nil {
		return Done(Allow())
	}

	switch c.Tool.Name {
	case "read_file", "view_file":
		if !rt.Config.ReadHook || strings.EqualFold(rt.Config.ReadGuardMode, "no-read-hook") {
			return Done(Allow())
		}
		rawPath := firstNonEmptyStr(c.Tool.Args, "Path", "path", "file_path", "filePath", "AbsolutePath", "absolutePath")
		cleaned := cleanHookPath(rawPath)
		if cleaned == "" {
			return Done(Allow())
		}
		abs, err := pathutil.Resolve(c.CwdRaw, cleaned)
		if err != nil {
			return Done(Allow())
		}
		guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
		if guard == "warn" || guard == "deny" {
			if sens, reason := detectSensitiveResolved(string(abs)); sens {
				if guard == "deny" {
					denyV := Deny(fmt.Sprintf("Sensitive file guard blocked read of %s (%s).", filepath.Base(string(abs)), reason))
					if !rt.Config.StallWatchdog || !rt.DBExists() {
						return Done(denyV)
					}
					return ContinueFailClosed(denyV)
				}
				return ContinueFailClosed(Deny(fmt.Sprintf("Sensitive file guard warning could not be verified (database unavailable) for %s (%s); failing closed.", filepath.Base(string(abs)), reason)))
			}
		}
		if c.Tool.Name == "view_file" && hasPageRange(c.Tool.Args) {
			return Done(Allow())
		}
		if isBenignZeroSQLiteRead(abs) {
			return Done(Allow())
		}
		return Continue[PreToolVerdict]()

	case "run_command":
		cmd := firstNonEmptyStr(c.Tool.Args, "CommandLine", "command", "cmd")
		if cmd == "" {
			return Done(Allow())
		}
		if clifilter.IsSelfInvocation(cmd) {
			if !rt.Config.StallWatchdog || !rt.DBExists() {
				return Done(Allow())
			}
			return Continue[PreToolVerdict]()
		}
		if res := inspectShellDump(rt, c, cmd, nil); res.needDBForWarn {
			display := res.warnDisplay
			if display == "" {
				display = string(res.warnAbs)
			}
			return ContinueFailClosed(Deny(fmt.Sprintf("[agy-dart sensitive-file] Sensitive file guard warning could not be verified (database unavailable) for '%s' (%s); failing closed.", display, res.warnReason)))
		} else if res.blocked {
			if !rt.Config.StallWatchdog || !rt.DBExists() {
				return Done(res.verdict)
			}
			return ContinueFailClosed(res.verdict)
		}
		if v, ok := maybeRunCommandAsyncRewrite(rt, c, cmd); ok {
			if !rt.Config.StallWatchdog || !rt.DBExists() {
				return Done(v)
			}
			return Continue[PreToolVerdict]()
		}
		if !rt.Config.CLIFilter && !rt.Config.StallWatchdog {
			return Done(Allow())
		}
		if rt.Config.CLIFilter && !rt.Config.StallWatchdog {
			if v, ok := maybeCLIRewrite(rt, c, cmd); ok {
				if rt.DBExists() {
					return Continue[PreToolVerdict]()
				}
				return Done(v)
			}
			return Done(Allow())
		}
		return Continue[PreToolVerdict]()

	default:
		return Done(Allow())
	}
}

func (preToolUseHandler) Slow(rt *Runtime, c Call, db *store.DB) Outcome[PreToolVerdict] {
	if c.Tool == nil {
		return Emit(Allow())
	}

	// Apply dashboard overrides only after the zero-SQLite gates.
	if p, err := db.Preferences(c.ID.Session, rt.Config); err == nil {
		local := *rt
		local.Config = p.Config
		if p.Paused {
			local.Config.ReadHook = false
		}
		if p.Config.MaxReadBytes == 0 && p.CutoffSource == "sqlite" {
			local.Config.MaxReadBytes = math.MaxInt
		}
		rt = &local
	}
	var v PreToolVerdict
	switch c.Tool.Name {
	case "read_file", "view_file":
		v = handleReadSlow(rt, c, db)
	case "run_command":
		v = handleCommandSlow(rt, c, db)
	default:
		v = Allow()
	}

	if rt.Config.StallWatchdog && c.ID.Direct != "" && c.ID.Direct != "default" {
		effectiveArgs := c.Tool.Args
		if len(v.overwrite) > 0 {
			merged := make(map[string]any, len(c.Tool.Args)+len(v.overwrite))
			for k, val := range c.Tool.Args {
				merged[k] = val
			}
			for k, val := range v.overwrite {
				merged[k] = val
			}
			effectiveArgs = merged
		}
		nowMs := rt.Now()
		_ = db.Update(rt.Ctx, func(tx *store.Tx) error {
			return store.UpdateLease(tx, c.ID.Direct, func(old lease.Lease) (lease.Lease, bool) {
				tc := lease.ClassifyToolWithBypass(c.Tool.RawName, lease.ToolArgs(effectiveArgs), rt.Config.CLIFilterAsyncBypassMs)
				return lease.Transition(old, lease.PreToolUse{
					Allowed:    v.decision != "deny",
					ToolCallID: c.Tool.ToolUseID,
					Tool:       tc,
				}, nowMs)
			})
		})
	}

	return Emit(v)
}

func handleCommandSlow(rt *Runtime, c Call, db *store.DB) PreToolVerdict {
	cmd := firstNonEmptyStr(c.Tool.Args, "CommandLine", "command", "cmd")
	if cmd == "" || clifilter.IsSelfInvocation(cmd) {
		return Allow()
	}
	if res := inspectShellDump(rt, c, cmd, db); res.blocked {
		recordHookEvent(db, c, "interception", "run_command", "command_guard", "", false, 0, int64(len(res.verdict.reason)))
		return res.verdict
	} else if res.needDBForWarn {
		// Defensive fail-closed: Slow always has db, so needDBForWarn should never remain unresolved.
		return Deny(fmt.Sprintf("[agy-dart sensitive-file] Sensitive file guard warning could not be verified (database unavailable) for '%s' (%s); failing closed.", res.warnDisplay, res.warnReason))
	}
	if v, ok := maybeRunCommandAsyncRewrite(rt, c, cmd); ok {
		return v
	}
	if rt.Config.CLIFilter {
		if v, ok := maybeCLIRewrite(rt, c, cmd); ok {
			return v
		}
	}
	return Allow()
}

func hookAgentName(d Dialect) string {
	if d == ClaudeCode {
		return "claude-code"
	}
	return "antigravity"
}

func recordHookEvent(db *store.DB, c Call, kind, tool, key, filePath string, ok bool, rawBytes, retBytes int64) {
	if db == nil {
		return
	}
	_, _ = db.RecordEvent(store.Event{
		SessionID:     c.ID.Session,
		Worktree:      string(c.Cwd),
		Agent:         hookAgentName(c.Dialect),
		Kind:          kind,
		Tool:          tool,
		Key:           key,
		Path:          filePath,
		OK:            ok,
		Bytes:         int(rawBytes),
		SandboxBytes:  int(rawBytes),
		ReturnedBytes: int(retBytes),
	})
}

func hasHelpOrVersionFlag(cmd string) bool {
	for _, tok := range strings.Fields(cmd) {
		switch tok {
		case "--help", "-h", "--version", "-V", "-v":
			return true
		}
	}
	return false
}

func shouldBypassCLIFilter(rt *Runtime, args map[string]any) bool {
	if isDaemon, ok := firstBoolVal(args, "IsDaemon", "isDaemon", "run_in_background", "runInBackground"); ok && isDaemon {
		return true
	}
	bypassMs := rt.Config.CLIFilterAsyncBypassMs
	if bypassMs > 0 {
		if waitMs, hasWait := firstIntVal(args, "WaitMsBeforeAsync", "waitMsBeforeAsync"); hasWait && waitMs >= 0 && waitMs <= bypassMs {
			return true
		}
	}
	return false
}

func maybeRunCommandAsyncRewrite(rt *Runtime, c Call, cmd string) (PreToolVerdict, bool) {
	if c.Dialect != Antigravity {
		return PreToolVerdict{}, false
	}
	args := c.Tool.Args
	isDaemon, explicitDaemon := firstBoolVal(args, "IsDaemon", "isDaemon", "run_in_background", "runInBackground")
	waitMs, hasWait := firstIntVal(args, "WaitMsBeforeAsync", "waitMsBeforeAsync")
	notifSec, hasNotif := firstIntVal(args, "NotificationTimeoutSeconds", "notificationTimeoutSeconds")

	if isDaemon {
		if hasWait && waitMs > 500 {
			return RewriteDaemon(), true
		}
		return PreToolVerdict{}, false
	}

	minSec := rt.Config.DaemonAutoPromoteMinTimeoutSec
	if !explicitDaemon && minSec > 0 && hasNotif && notifSec >= minSec {
		fields := map[string]any{"IsDaemon": true}
		if hasWait && waitMs > 500 {
			fields["WaitMsBeforeAsync"] = 500
		}
		return RewriteRunCommandFields(fields), true
	}

	if !explicitDaemon && minSec > 0 && hasWait && waitMs > 500 && daemonCmdRE.MatchString(cmd) && !hasHelpOrVersionFlag(cmd) {
		return RewriteDaemon(), true
	}

	asyncBypassMs := rt.Config.CLIFilterAsyncBypassMs
	if asyncBypassMs > 0 && hasNotif && notifSec >= defaultLongCmdAutoAsyncMinNotifSec && hasWait && waitMs > asyncBypassMs {
		return RewriteRunCommandFields(map[string]any{"WaitMsBeforeAsync": asyncBypassMs}), true
	}

	return PreToolVerdict{}, false
}

func maybeCLIRewrite(rt *Runtime, c Call, cmd string) (PreToolVerdict, bool) {
	if shouldBypassCLIFilter(rt, c.Tool.Args) {
		return PreToolVerdict{}, false
	}
	rule, matched := filters.MatchWithConfig(cmd, filters.MatchOptions{
		Cwd:   string(c.Cwd),
		Env:   rt.Env,
		Shell: security.ShellAuto,
	})
	if !matched {
		return PreToolVerdict{}, false
	}
	bin := "agy-dart"
	if exe, err := os.Executable(); err == nil && exe != "" {
		bin = exe
	}
	inv := clifilter.Invocation{
		Rule:     rule.ID,
		Command:  cmd,
		Original: cmd,
		Session:  c.ID.Session,
	}
	isClaudeBash := c.Dialect == ClaudeCode && (strings.EqualFold(c.Tool.RawName, "bash") || strings.EqualFold(c.Tool.RawName, "pwsh"))
	return RewriteCommand(inv, bin, nil, isClaudeBash), true
}

var (
	pipeLimiterRE          = lazyre.New(`(?i)\|\s*(head|tail|Select-Object|select\b[^|;\r\n]*-(?:First|Last|Index)|Measure-Object|measure|Group-Object|group|Out-Null|Set-Content|Add-Content|Out-File)\b`)
	outerSummaryLimiterRE  = lazyre.New(`(?i)\|\s*(?:Measure-Object|measure|Group-Object|group|Select-Object\s+[^|;\r\n]*-(?:First|Last|Index)|select\s+[^|;\r\n]*-(?:First|Last|Index)|Out-Null|Set-Content|Out-File)\b`)
	filteredLoopPipeRE     = lazyre.New(`(?i)\|\s*(?:Select-String|sls)\b`)
	headTailCountRE        = lazyre.New(`(?i)(?:^|\s)(?:(-[qvfzr]*[nc]|--(?:lines|bytes))(?:\s*|=)?([+-]?\d+[A-Za-z]*)|(-)([+]?\d+[A-Za-z]*))\b`)
	headTailExplicitFlagRE = lazyre.New(`(?i)(?:^|\s)(?:-[qvfzr]*[nc](?:$|\s|=|\S)|--(?:lines|bytes)(?:$|\s|=)|-[+]?\d)`)
	selectCountRE          = lazyre.New(`(?i)(?:^|\s)-(?:First|Last)(?:\s+|:)(\d+)\b`)
	psLoopVarTargetRE      = lazyre.New(`(?i)^\$(?:env:[A-Za-z_][A-Za-z0-9_]*|_|[A-Za-z_][A-Za-z0-9_]*|\([^()]*\)|\{[^{}]+\})(?:\.[A-Za-z_][A-Za-z0-9_]*)*(?:[\\/][^\s"'` + "`" + `<>|*?]+)*$`)
	envAutoHomeRE          = lazyre.New(`(?i)^(?:\$\{HOME\}|\$HOME)(?:[\\/](.*))?$`)
	envNamedPathRE         = lazyre.New(`(?i)^(?:\$\{(env:)?(TMPDIR|TEMP|TMP|HOME|USERPROFILE|LOCALAPPDATA|APPDATA)\}|\$(env:)?(TMPDIR|TEMP|TMP|HOME|USERPROFILE|LOCALAPPDATA|APPDATA)|%(TMPDIR|TEMP|TMP|HOME|USERPROFILE|LOCALAPPDATA|APPDATA)%)(?:[\\/](.*))?$`)
	psEnvPrefixRE          = lazyre.New(`(?i)^\$(?:env:(\w+)|\{env:(\w+)\})([\\/])`)
	psActionPrefRE         = lazyre.New(`(?i)^(?:silentlycontinue|continue|stop|inquire|ignore|suspend|break|[0-6]|\$[A-Za-z_][A-Za-z0-9_]*)$`)
	agentPluginInstRE      = lazyre.New(`(?:^|/)(?:\.gemini/config|\.agents)/plugins/[^/]+/(?:skills|rules|agents)/`)
	legacyAgentInstRE      = lazyre.New(`(?:^|/)\.agent/(?:skills|rules|agents)/`)
)

const (
	maxShellDumpInspectDepth   = 6
	maxLinearWrapperStripSteps = 16
	maxBoundedLimiterLines     = 200
)

type shellDumpContext struct {
	isScalarOutput         bool
	isOuterLimitedPipe     bool
	isCapturedExpr         bool
	hasOuterSummaryLimiter bool
}

type shellDumpResult struct {
	blocked       bool
	verdict       PreToolVerdict
	needDBForWarn bool
	warnAbs       pathutil.Abs
	warnDisplay   string
	warnReason    string
}

type dumpTarget struct {
	raw         string
	value       string
	inspectable bool
}

func applyChdirDirs(base string, dirs []string) string {
	cur := base
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if resolved, err := pathutil.Resolve(cur, d); err == nil {
			cur = string(resolved)
		}
	}
	return cur
}

func maybeShellDumpDeny(rt *Runtime, c Call, cmd string) (PreToolVerdict, bool) {
	res := inspectShellDump(rt, c, cmd, nil)
	return res.verdict, res.blocked
}

func inspectShellDump(rt *Runtime, c Call, cmd string, db *store.DB) (res shellDumpResult) {
	sum := sha256.Sum256([]byte(c.CwdRaw + "\x00" + strings.TrimSpace(cmd)))
	confirmScope := pathutil.Abs("cmd-warn:" + hex.EncodeToString(sum[:]))
	// Local panic recovery: degrade fail-closed to conservative raw-text sensitive/dump
	// inspection instead of letting an unexpected parser panic fall through to runner.go Fail-Open `{}`.
	defer func() {
		if r := recover(); r != nil {
			if rt != nil && rt.Diag != nil {
				rt.Diag.Err("shell_inspect_panic", errPanic{val: r})
			}
			res = conservativeFallbackCheck(rt, c.CwdRaw, string(c.ID.Session), confirmScope, cmd, db)
		}
	}()
	return inspectShellDumpRecursive(rt, c.CwdRaw, string(c.ID.Session), confirmScope, cmd, security.ShellAuto, 0, shellDumpContext{}, db)
}

func inspectShellDumpRecursive(
	rt *Runtime,
	cwdRaw, sessionID string,
	confirmScope pathutil.Abs,
	cmd string,
	shellHint security.Shell,
	depth int,
	parentCtx shellDumpContext,
	db *store.DB,
) shellDumpResult {
	cleanCmd := strings.TrimSpace(cmd)
	if cleanCmd == "" {
		return shellDumpResult{}
	}
	if depth >= maxShellDumpInspectDepth {
		guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
		if guard == "warn" {
			if dumpRes := conservativeDumpCheck(rt, cwdRaw, cleanCmd, parentCtx, false); dumpRes.blocked {
				return dumpRes
			}
		}
		if res := wrapperCapExceededResult(rt, sessionID, confirmScope, db); res.blocked || res.needDBForWarn {
			return res
		}
		return conservativeDumpCheck(rt, cwdRaw, cleanCmd, parentCtx, false)
	}

	analysis := shellAnalyzeFn(cleanCmd, shellHint)

	activeCwd := cwdRaw
	for _, stage := range analysis.Stages {
		if res := inspectShellStage(rt, &activeCwd, sessionID, confirmScope, stage, depth, parentCtx, db); res.blocked || res.needDBForWarn {
			return res
		}
	}

	// If parsing reported a syntax error (e.g. unclosed quote `env -S 'cat\_.env` or malformed
	// command), never fail open: run both conservative dump protection (all guard modes) and
	// conservative sensitive/fail-closed guard (deny/warn).
	if analysis.ParseError != "" {
		guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
		if guard == "deny" || guard == "warn" {
			if res := conservativeSensitiveCheck(rt, activeCwd, sessionID, confirmScope, cleanCmd, "unparseable command", db); res.blocked || res.needDBForWarn {
				return res
			}
		}
		if dumpRes := conservativeDumpCheck(rt, activeCwd, cleanCmd, parentCtx, false); dumpRes.blocked {
			return dumpRes
		}
		if res := wrapperCapExceededResult(rt, sessionID, confirmScope, db); res.blocked || res.needDBForWarn {
			return res
		}
	}

	return shellDumpResult{}
}

func inspectShellStage(
	rt *Runtime,
	activeCwd *string,
	sessionID string,
	confirmScope pathutil.Abs,
	stage security.ShellStage,
	depth int,
	parentCtx shellDumpContext,
	db *store.DB,
) shellDumpResult {
	guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))

	stageTailLimited := hasBoundedPipeStages(stage.PipeStages)
	hasDownstreamSummary := stage.HasOuterSummaryLimiter || hasBoundedSummaryPipeStages(stage.PipeStages)
	stageCtx := parentCtx
	stageCtx.hasOuterSummaryLimiter = parentCtx.hasOuterSummaryLimiter || hasDownstreamSummary
	standalone := depth == 0 && stage.Standalone

	// Strip linear wrappers (env, command, exec, nohup) and compute stage-scoped cwd.
	wres := security.StripShellWrappers(stage.Args, maxLinearWrapperStripSteps)
	stageCwd := applyChdirDirs(*activeCwd, wres.ChdirDirs)

	// Handle cd / Set-Location / sl: NEVER drop nested commands with bare continue!
	if stage.IsCD {
		if !stage.Inspectable {
			if res := inspectUninspectableStage(rt, stageCwd, sessionID, confirmScope, stage, stageCtx, stageTailLimited, db); res.blocked || res.needDBForWarn {
				return res
			}
		}
		if res := inspectStageNested(rt, stageCwd, sessionID, confirmScope, stage.Nested, nil, depth, stageCtx, stageTailLimited, db); res.blocked || res.needDBForWarn {
			return res
		}
		if stage.CDInspectable && stage.CDTarget != "" && !stage.InPipeline {
			expanded := expandShellDumpPath(rt, stage.CDTarget)
			if expanded != "" && !strings.HasPrefix(expanded, "-") {
				if resolved, err := pathutil.Resolve(*activeCwd, expanded); err == nil {
					*activeCwd = string(resolved)
				}
			}
		}
		return shellDumpResult{}
	}

	// Hard fail-closed for uninspectable wrapper caps (`env -S`, unknown env flags, >=16 wrappers)
	// and ANSI-C `$'...'` quoting — DECOUPLED from dump protection (P0 #2):
	// When guard=="off" (or warn strike-2 confirmed), NEVER return early; continue into dump checks!
	if stage.HasANSIC || wres.HitCap {
		if guard == "deny" {
			if res := wrapperCapExceededResult(rt, sessionID, confirmScope, db); res.blocked {
				return res
			}
		} else if guard == "warn" {
			// If un-paged dump protection already hard-denies (0-SQLite), enforce it immediately.
			if dumpRes := inspectStageDumpOnly(rt, stageCwd, stage, wres, standalone, stageCtx, stageTailLimited); dumpRes.blocked {
				return dumpRes
			}
			if res := wrapperCapExceededResult(rt, sessionID, confirmScope, db); res.blocked || res.needDBForWarn {
				return res
			}
		}
		// guard == "off" (or warn strike-2 confirmed): fall through to dump + nested inspection!
	}

	// Skip direct dump/sensitive evaluation for lookup-only `command -v` / `command -V`
	// when the stage itself is statically inspectable (still inspect any nested commands).
	if wres.IsLookupOnly && stage.Inspectable {
		return inspectStageNested(rt, stageCwd, sessionID, confirmScope, stage.Nested, nil, depth, stageCtx, stageTailLimited, db)
	}

	// Extract dump verb & targets from unwrapped args + input redirects.
	verb, isDumpVerb := dumpVerbFromArgs(wres.Args)
	var targets []dumpTarget
	if isDumpVerb {
		targets = extractDumpTargetsFromStage(wres.Args[1:], stage.Redirs, verb)
	}

	// 1. Explicit sensitive-file check on parsed dump targets (deny/warn).
	if isDumpVerb && len(targets) > 0 && (guard == "deny" || guard == "warn") {
		if res := checkExplicitDumpSensitive(rt, stageCwd, sessionID, confirmScope, verb, targets, db); res.blocked || res.needDBForWarn {
			return res
		}
	}

	// 2. Conservative raw-text sensitive-target check on any !Inspectable stage (P0 #3, e.g. `cat $(printf .env)`).
	if !stage.Inspectable && (guard == "deny" || guard == "warn") {
		if res := conservativeSensitiveCheck(rt, stageCwd, sessionID, confirmScope, stage.Raw, "dynamic shell expression", db); res.blocked || res.needDBForWarn {
			return res
		}
	}

	// 3. File-dump size protection (ALWAYS runs regardless of SensitiveFileGuard, strictly 0-SQLite — P0 #2!).
	if dumpRes := inspectStageDumpOnly(rt, stageCwd, stage, wres, standalone, stageCtx, stageTailLimited); dumpRes.blocked {
		return dumpRes
	}

	// 4. Recurse into subshell invocations (`bash -c`, `sh -c`, `powershell -Command`, `cmd /c`)
	//    and AST/lexer nested commands (`$(...)`, `<(...)`, `(...)`, `{...}`, `@{...}`).
	var subCmd *security.NestedCmd
	if sc, ok := security.ExtractSubshellCommand(wres.Args); ok {
		subCmd = &sc
	}
	return inspectStageNested(rt, stageCwd, sessionID, confirmScope, stage.Nested, subCmd, depth, stageCtx, stageTailLimited, db)
}

func inspectUninspectableStage(
	rt *Runtime,
	stageCwd, sessionID string,
	confirmScope pathutil.Abs,
	stage security.ShellStage,
	stageCtx shellDumpContext,
	stageTailLimited bool,
	db *store.DB,
) shellDumpResult {
	guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
	if stage.HasANSIC {
		if guard == "deny" {
			if res := wrapperCapExceededResult(rt, sessionID, confirmScope, db); res.blocked {
				return res
			}
		} else if guard == "warn" {
			if dumpRes := conservativeDumpCheck(rt, stageCwd, stage.Raw, stageCtx, stageTailLimited); dumpRes.blocked {
				return dumpRes
			}
			if res := wrapperCapExceededResult(rt, sessionID, confirmScope, db); res.blocked || res.needDBForWarn {
				return res
			}
		}
	}
	if guard == "deny" || guard == "warn" {
		if res := conservativeSensitiveCheck(rt, stageCwd, sessionID, confirmScope, stage.Raw, "dynamic shell expression", db); res.blocked || res.needDBForWarn {
			return res
		}
	}
	return conservativeDumpCheck(rt, stageCwd, stage.Raw, stageCtx, stageTailLimited)
}

func inspectStageNested(
	rt *Runtime,
	stageCwd, sessionID string,
	confirmScope pathutil.Abs,
	nested []security.NestedCmd,
	subCmd *security.NestedCmd,
	depth int,
	stageCtx shellDumpContext,
	stageTailLimited bool,
	db *store.DB,
) shellDumpResult {
	items := make([]security.NestedCmd, 0, len(nested)+1)
	if subCmd != nil {
		items = append(items, *subCmd)
	}
	items = append(items, nested...)

	for _, item := range items {
		nextDepth := depth + 1
		mergedCtx := shellDumpContext{
			isScalarOutput:         item.IsScalarOutput || stageCtx.isScalarOutput,
			isOuterLimitedPipe:     item.IsOuterLimitedPipe || stageCtx.isOuterLimitedPipe || stageTailLimited,
			isCapturedExpr:         item.IsCapturedExpr || stageCtx.isCapturedExpr,
			hasOuterSummaryLimiter: stageCtx.hasOuterSummaryLimiter || item.HasOuterSummaryLimiter || item.IsOuterLimitedPipe,
		}
		if nextDepth >= maxShellDumpInspectDepth {
			guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
			if guard == "warn" {
				if dumpRes := conservativeDumpCheck(rt, stageCwd, item.Command, mergedCtx, false); dumpRes.blocked {
					return dumpRes
				}
			}
			if res := wrapperCapExceededResult(rt, sessionID, confirmScope, db); res.blocked || res.needDBForWarn {
				return res
			}
			if dumpRes := conservativeDumpCheck(rt, stageCwd, item.Command, mergedCtx, false); dumpRes.blocked {
				return dumpRes
			}
			continue
		}
		if res := inspectShellDumpRecursive(rt, stageCwd, sessionID, confirmScope, item.Command, item.Shell, nextDepth, mergedCtx, db); res.blocked || res.needDBForWarn {
			return res
		}
	}
	return shellDumpResult{}
}

func dumpVerbFromArgs(args []security.ShellWord) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	base := strings.ToLower(security.ShellTokenBase(args[0].Value))
	base = strings.TrimSuffix(base, ".exe")
	switch base {
	case "cat", "get-content", "gc":
		return base, true
	case "type":
		if runtime.GOOS == "windows" {
			return base, true
		}
	}
	return "", false
}

func extractDumpTargetsFromStage(args []security.ShellWord, redirs []security.ShellRedir, verb string) []dumpTarget {
	var targets []dumpTarget
	lowerVerb := strings.ToLower(verb)
	afterDoubleDash := false
	skipMode := ""

	psPathFlags := map[string]bool{"-path": true, "-literalpath": true, "-lp": true, "-pspath": true}
	psCommonValueFlags := map[string]bool{
		"-encoding": true, "-delimiter": true, "-readcount": true, "-filter": true,
		"-include": true, "-exclude": true, "-erroraction": true, "-warningaction": true,
		"-informationaction": true, "-progressaction": true, "-errorvariable": true,
		"-warningvariable": true, "-informationvariable": true, "-outvariable": true,
		"-outbuffer": true, "-pipelinevariable": true, "-totalcount": true,
		"-head": true, "-first": true, "-tail": true, "-last": true,
	}
	psShortValueFlags := map[string]bool{
		"-ea": true, "-wa": true, "-infa": true, "-proga": true,
		"-ev": true, "-wv": true, "-iv": true, "-ov": true, "-ob": true, "-pv": true,
	}
	psActionShortFlags := map[string]bool{"-ea": true, "-wa": true, "-infa": true, "-proga": true}

	for _, w := range args {
		t := w.Value
		if skipMode != "" {
			if skipMode == "action-only" {
				skipMode = ""
				if (t != "" || w.Quoted) && psActionPrefRE.MatchString(t) {
					continue
				}
			} else if t != "" || w.Quoted {
				skipMode = ""
				continue
			}
		}
		if t == "" && w.Raw == "" {
			continue
		}
		if !afterDoubleDash && !w.StartsQuote {
			if t == "--" {
				afterDoubleDash = true
				continue
			}
			if strings.HasPrefix(t, "-") {
				lowerTok := strings.ToLower(t)
				if colonIdx := strings.IndexByte(lowerTok, ':'); colonIdx > 1 {
					flagName := lowerTok[:colonIdx]
					inlineVal := t[colonIdx+1:]
					if psPathFlags[flagName] && inlineVal != "" {
						targets = append(targets, dumpTarget{
							raw:         inlineVal,
							value:       inlineVal,
							inspectable: w.Inspectable,
						})
					}
					continue
				}
				if psPathFlags[lowerTok] {
					continue
				}
				if psCommonValueFlags[lowerTok] {
					skipMode = "value"
					continue
				}
				if psShortValueFlags[lowerTok] {
					if lowerVerb == "cat" {
						if psActionShortFlags[lowerTok] {
							skipMode = "action-only"
						}
						continue
					}
					skipMode = "value"
					continue
				}
				continue
			}
		}
		rawVal := w.Value
		if rawVal == "" {
			rawVal = w.Raw
		}
		targets = append(targets, dumpTarget{
			raw:         rawVal,
			value:       w.Value,
			inspectable: w.Inspectable,
		})
	}

	for _, r := range redirs {
		if r.IsInputFile && (r.Target.Value != "" || r.Target.Raw != "") {
			rawVal := r.Target.Value
			if rawVal == "" {
				rawVal = r.Target.Raw
			}
			targets = append(targets, dumpTarget{
				raw:         rawVal,
				value:       r.Target.Value,
				inspectable: r.Target.Inspectable,
			})
		}
	}

	return targets
}

func checkExplicitDumpSensitive(
	rt *Runtime,
	effectiveCwd, sessionID string,
	confirmScope pathutil.Abs,
	verb string,
	targets []dumpTarget,
	db *store.DB,
) shellDumpResult {
	guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
	for _, tgt := range targets {
		rawTarget := tgt.raw
		cleanTarget := expandShellDumpPath(rt, rawTarget)
		if cleanTarget == "" {
			continue
		}
		cands := resolveDumpTargetCandidates(effectiveCwd, cleanTarget, verb)
		if strings.ContainsAny(rawTarget, "*?") {
			for _, absPat := range cands {
				if sens, reason := security.DetectSensitiveFile(string(absPat)); sens {
					if guard == "deny" {
						return shellDumpResult{blocked: true, verdict: Deny(fmt.Sprintf("[agy-dart sensitive-file] Command attempts to dump sensitive file '%s' (%s), blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny.", rawTarget, reason))}
					}
					if res, decided := sensitiveGuardVerdict(rt, sessionID, confirmScope, db, absPat, rawTarget, reason, "file dump"); decided && (res.blocked || res.needDBForWarn) {
						return res
					}
				}
				if matches, gErr := filepath.Glob(string(absPat)); gErr == nil {
					for _, match := range matches {
						if sens, reason := detectSensitiveResolved(match); sens {
							if guard == "deny" {
								return shellDumpResult{blocked: true, verdict: Deny(fmt.Sprintf("[agy-dart sensitive-file] Command attempts to dump sensitive file '%s' (%s), blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny.", rawTarget, reason))}
							}
							matchAbs := pathutil.Abs(match)
							if mp, mErr := pathutil.Resolve(effectiveCwd, match); mErr == nil {
								matchAbs = mp
							}
							if res, decided := sensitiveGuardVerdict(rt, sessionID, confirmScope, db, matchAbs, rawTarget, reason, "file dump"); decided && (res.blocked || res.needDBForWarn) {
								return res
							}
						}
					}
				}
			}
			continue
		}
		for _, absPath := range cands {
			if sens, reason := detectSensitiveResolved(string(absPath)); sens {
				if guard == "deny" {
					return shellDumpResult{blocked: true, verdict: Deny(fmt.Sprintf("[agy-dart sensitive-file] Command attempts to dump sensitive file '%s' (%s), blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny.", cleanTarget, reason))}
				}
				if res, decided := sensitiveGuardVerdict(rt, sessionID, confirmScope, db, absPath, cleanTarget, reason, "file dump"); decided && (res.blocked || res.needDBForWarn) {
					return res
				}
			}
		}
	}
	return shellDumpResult{}
}

func inspectStageDumpOnly(
	rt *Runtime,
	stageCwd string,
	stage security.ShellStage,
	wres security.WrapperStripResult,
	standalone bool,
	stageCtx shellDumpContext,
	stageTailLimited bool,
) shellDumpResult {
	hasLimiter := stageCtx.isScalarOutput ||
		stageCtx.isOuterLimitedPipe ||
		hasBoundedPSFlagLimiterArgs(wres.Args) ||
		stageTailLimited ||
		hasStdoutFileRedir(stage.Redirs)
	if hasLimiter {
		return shellDumpResult{}
	}

	verb, isDumpVerb := dumpVerbFromArgs(wres.Args)
	if isDumpVerb {
		targets := extractDumpTargetsFromStage(wres.Args[1:], stage.Redirs, verb)
		if len(targets) > 0 {
			hasFilteredLoopPipe := hasFilteredLoopPipeStages(stage.PipeStages) || stageCtx.hasOuterSummaryLimiter
			if res := checkDumpTargetsSize(rt, stageCwd, verb, targets, standalone, stageCtx, hasFilteredLoopPipe); res.blocked {
				return res
			}
		}
	}

	// P0 #2: When a stage is !Inspectable or hit a wrapper cap (e.g. `env -S 'cat big.log'`,
	// `cat $'big.log'`, `cat $(printf big.log)`), ALWAYS run conservative raw-token dump protection
	// regardless of SensitiveFileGuard.
	if !stage.Inspectable || wres.HitCap {
		if res := conservativeDumpCheck(rt, stageCwd, stage.Raw, stageCtx, stageTailLimited); res.blocked {
			return res
		}
	}

	return shellDumpResult{}
}

func checkDumpTargetsSize(
	rt *Runtime,
	effectiveCwd, verb string,
	targets []dumpTarget,
	standalone bool,
	parentCtx shellDumpContext,
	hasFilteredLoopPipe bool,
) shellDumpResult {
	isPowerShellDumpVerb := verb == "get-content" || verb == "gc"
	maxBytes := int64(rt.Config.ShellDumpMaxBytes)
	var cumulativeNonExemptBytes int64
	for _, tgt := range targets {
		rawTarget := tgt.raw
		if strings.ContainsAny(rawTarget, "*?") {
			return shellDumpResult{blocked: true, verdict: Deny(fmt.Sprintf("[agy-dart protection] Wildcard file dump ('%s') risks flooding the context window. Use ctx_execute or append '| Select-Object -First 50'.", rawTarget))}
		}
		cleanTarget := expandShellDumpPath(rt, rawTarget)
		checked := false
		var maxNonExemptSize int64
		sawNonExempt := false
		if cleanTarget != "" {
			cands := resolveDumpTargetCandidates(effectiveCwd, cleanTarget, verb)
			for _, absPath := range cands {
				info, sErr := os.Stat(string(absPath))
				if sErr != nil {
					if errors.Is(sErr, os.ErrNotExist) && standalone && isPowerShellDumpVerb &&
						len(targets) == 1 && len(cands) == 1 && tgt.inspectable &&
						isConcretePowerShellPath(rt, rawTarget, cleanTarget) {
						return shellDumpResult{}
					}
					continue
				}
				checked = true
				if isAgentInstructionFile(rawTarget, string(absPath)) {
					if realPath, rErr := filepath.EvalSymlinks(string(absPath)); rErr != nil || isAgentInstructionFile(realPath, realPath) {
						continue
					}
				}
				if !info.IsDir() {
					sawNonExempt = true
					if info.Size() > maxNonExemptSize {
						maxNonExemptSize = info.Size()
					}
				}
			}
		}
		if sawNonExempt {
			cumulativeNonExemptBytes += maxNonExemptSize
			if maxBytes > 0 && (maxNonExemptSize > maxBytes || cumulativeNonExemptBytes > maxBytes) {
				reportSize := max(maxNonExemptSize, cumulativeNonExemptBytes)
				return shellDumpResult{blocked: true, verdict: Deny(fmt.Sprintf("[agy-dart protection] Command attempts an un-paged dump of '%s' (%d bytes), exceeding the %d-byte shell dump limit. Use ctx_execute or append '| Select-Object -First 50' / '-Head 50'.", cleanTarget, reportSize, maxBytes))}
			}
		}
		if !checked {
			candidateVar := strings.TrimSpace(cleanTarget)
			if candidateVar == "" {
				candidateVar = strings.TrimSpace(rawTarget)
			}
			if psLoopVarTargetRE.MatchString(candidateVar) && (parentCtx.isCapturedExpr || hasFilteredLoopPipe) {
				continue
			}
			return shellDumpResult{blocked: true, verdict: Deny(fmt.Sprintf("[agy-dart protection] Command matches an un-paged file dump ('%s') that could flood the context window. Use ctx_execute or append '| Select-Object -First 50' / '| head -n 50'.", rawTarget))}
		}
	}
	return shellDumpResult{}
}

// conservativeFallbackCheck is invoked on unexpected parser panics to degrade fail-closed
// to raw-text sensitive-target and large-dump detection instead of returning Fail-Open `{}`.
func conservativeFallbackCheck(
	rt *Runtime,
	cwdRaw, sessionID string,
	confirmScope pathutil.Abs,
	cmd string,
	db *store.DB,
) shellDumpResult {
	guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
	if guard == "deny" || guard == "warn" {
		if res := conservativeSensitiveCheck(rt, cwdRaw, sessionID, confirmScope, cmd, "parser fallback", db); res.blocked || res.needDBForWarn {
			return res
		}
	}
	if res := conservativeDumpCheck(rt, cwdRaw, cmd, shellDumpContext{}, false); res.blocked {
		return res
	}
	return shellDumpResult{}
}

func conservativeSensitiveCheck(
	rt *Runtime,
	effectiveCwd, sessionID string,
	confirmScope pathutil.Abs,
	rawText, trigger string,
	db *store.DB,
) shellDumpResult {
	guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
	if guard != "deny" && guard != "warn" {
		return shellDumpResult{}
	}
	tokens := expandConservativeEnvSplitTokens(security.ExtractConservativeTokens(rawText))
	for _, tok := range tokens {
		if tok == "" || strings.HasPrefix(tok, "-") {
			continue
		}
		clean := expandShellDumpPath(rt, tok)
		if clean == "" {
			continue
		}
		cands := resolveDumpTargetCandidates(effectiveCwd, clean, "cat")
		if strings.ContainsAny(tok, "*?") {
			for _, absPat := range cands {
				if sens, reason := security.DetectSensitiveFile(string(absPat)); sens {
					if res, decided := sensitiveGuardVerdict(rt, sessionID, confirmScope, db, absPat, tok, reason, trigger); decided && (res.blocked || res.needDBForWarn) {
						return res
					}
				}
				if matches, gErr := filepath.Glob(string(absPat)); gErr == nil {
					for _, match := range matches {
						if sens, reason := detectSensitiveResolved(match); sens {
							matchAbs := pathutil.Abs(match)
							if mp, mErr := pathutil.Resolve(effectiveCwd, match); mErr == nil {
								matchAbs = mp
							}
							if res, decided := sensitiveGuardVerdict(rt, sessionID, confirmScope, db, matchAbs, tok, reason, trigger); decided && (res.blocked || res.needDBForWarn) {
								return res
							}
						}
					}
				}
			}
			continue
		}
		if sens, reason := security.DetectSensitiveFile(clean); sens {
			absPath := pathutil.Abs(clean)
			if len(cands) > 0 {
				absPath = cands[0]
			}
			if res, decided := sensitiveGuardVerdict(rt, sessionID, confirmScope, db, absPath, clean, reason, trigger); decided && (res.blocked || res.needDBForWarn) {
				return res
			}
		}
		for _, absPath := range cands {
			if sens, reason := detectSensitiveResolved(string(absPath)); sens {
				if res, decided := sensitiveGuardVerdict(rt, sessionID, confirmScope, db, absPath, clean, reason, trigger); decided && (res.blocked || res.needDBForWarn) {
					return res
				}
			}
		}
	}
	return shellDumpResult{}
}

func conservativeDumpCheck(
	rt *Runtime,
	effectiveCwd, rawText string,
	parentCtx shellDumpContext,
	stageTailLimited bool,
) shellDumpResult {
	if parentCtx.isScalarOutput || parentCtx.isOuterLimitedPipe || stageTailLimited {
		return shellDumpResult{}
	}
	unquoted := stripQuotedLiterals(rawText)
	if hasBoundedPipeLimiter(unquoted) {
		return shellDumpResult{}
	}
	tokens := expandConservativeEnvSplitTokens(security.ExtractConservativeTokens(rawText))
	if len(tokens) == 0 {
		return shellDumpResult{}
	}
	dumpIdx := -1
	dumpVerb := ""
	for i, tok := range tokens {
		base := strings.ToLower(security.ShellTokenBase(tok))
		base = strings.TrimSuffix(base, ".exe")
		if base == "cat" || base == "get-content" || base == "gc" || (base == "type" && runtime.GOOS == "windows") {
			dumpIdx = i
			dumpVerb = base
			break
		}
	}
	if dumpIdx < 0 {
		return shellDumpResult{}
	}
	// Check for bounded PowerShell flag limiters (-Head N, -TotalCount N, etc.) in raw tokens.
	for i := dumpIdx + 1; i < len(tokens); i++ {
		low := strings.ToLower(tokens[i])
		for _, flag := range []string{"-head", "-totalcount", "-first", "-tail", "-last"} {
			if low == flag && i+1 < len(tokens) {
				if n, err := strconv.Atoi(tokens[i+1]); err == nil && n >= 0 && n <= maxBoundedLimiterLines {
					return shellDumpResult{}
				}
			}
			if strings.HasPrefix(low, flag+":") {
				if n, err := strconv.Atoi(tokens[i][len(flag)+1:]); err == nil && n >= 0 && n <= maxBoundedLimiterLines {
					return shellDumpResult{}
				}
			}
		}
	}

	maxBytes := int64(rt.Config.ShellDumpMaxBytes)
	var cumulativeNonExemptBytes int64
	for _, tok := range tokens[dumpIdx+1:] {
		if tok == "" || strings.HasPrefix(tok, "-") {
			continue
		}
		if strings.ContainsAny(tok, "*?") {
			return shellDumpResult{blocked: true, verdict: Deny(fmt.Sprintf("[agy-dart protection] Wildcard file dump ('%s') risks flooding the context window. Use ctx_execute or append '| Select-Object -First 50'.", tok))}
		}
		clean := expandShellDumpPath(rt, tok)
		if clean == "" {
			continue
		}
		cands := resolveDumpTargetCandidates(effectiveCwd, clean, dumpVerb)
		var maxSize int64
		sawNonExempt := false
		for _, absPath := range cands {
			info, err := os.Stat(string(absPath))
			if err != nil || info.IsDir() {
				continue
			}
			if isAgentInstructionFile(tok, string(absPath)) {
				if realPath, rErr := filepath.EvalSymlinks(string(absPath)); rErr != nil || isAgentInstructionFile(realPath, realPath) {
					continue
				}
			}
			sawNonExempt = true
			if info.Size() > maxSize {
				maxSize = info.Size()
			}
		}
		if sawNonExempt {
			cumulativeNonExemptBytes += maxSize
			if maxBytes > 0 && (maxSize > maxBytes || cumulativeNonExemptBytes > maxBytes) {
				reportSize := max(maxSize, cumulativeNonExemptBytes)
				return shellDumpResult{blocked: true, verdict: Deny(fmt.Sprintf("[agy-dart protection] Command attempts an un-paged dump of '%s' (%d bytes), exceeding the %d-byte shell dump limit. Use ctx_execute or append '| Select-Object -First 50' / '-Head 50'.", clean, reportSize, maxBytes))}
			}
		}
	}
	return shellDumpResult{}
}

// expandConservativeEnvSplitTokens also splits GNU `env -S` `\_` space escapes so
// conservative scanning sees individual tokens inside `env -S 'cat\_big.log'`.
func expandConservativeEnvSplitTokens(tokens []string) []string {
	var out []string
	seen := make(map[string]bool, len(tokens))
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, tok := range tokens {
		add(tok)
		if strings.Contains(tok, `\_`) {
			for _, part := range strings.Split(tok, `\_`) {
				add(part)
			}
		}
	}
	return out
}

func lookupShellEnvVar(rt *Runtime, varName string, caseInsensitive bool) string {
	lookup := os.LookupEnv
	if rt != nil && rt.Env != nil {
		lookup = rt.Env.Lookup
	}
	if v, ok := lookup(varName); ok && v != "" {
		return v
	}
	if caseInsensitive {
		if v, ok := lookup(strings.ToUpper(varName)); ok && v != "" {
			return v
		}
	}
	return ""
}

func expandShellDumpPath(rt *Runtime, raw string) string {
	p := cleanHookPath(raw)
	if p == "" {
		return ""
	}
	homeDir := func() string {
		if rt != nil && rt.Env != nil {
			if h := rt.Env.Home(); h != "" {
				return h
			}
		}
		if h, err := os.UserHomeDir(); err == nil && h != "" {
			return h
		}
		return ""
	}
	joinExpandedTail := func(base, tail string) string {
		if base == "" {
			return p
		}
		parts := strings.FieldsFunc(tail, func(r rune) bool { return r == '/' || r == '\\' })
		if len(parts) == 0 {
			return filepath.Clean(base)
		}
		args := make([]string, 0, 1+len(parts))
		args = append(args, base)
		args = append(args, parts...)
		return filepath.Join(args...)
	}

	if p == "~" {
		if h := homeDir(); h != "" {
			return filepath.Clean(h)
		}
		return p
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return joinExpandedTail(homeDir(), p[2:])
	}
	if m := envAutoHomeRE.FindStringSubmatch(p); m != nil {
		return joinExpandedTail(homeDir(), m[1])
	}
	// Expand explicit env vars strictly by referenced name (fail-closed when unset).
	if m := envNamedPathRE.FindStringSubmatch(p); m != nil {
		isCaseInsensitiveSyntax := m[1] != "" || m[3] != "" || m[5] != ""
		varName := m[2]
		if varName == "" {
			varName = m[4]
		}
		if varName == "" {
			varName = m[5]
		}
		if base := lookupShellEnvVar(rt, varName, runtime.GOOS == "windows" || isCaseInsensitiveSyntax); base != "" {
			return joinExpandedTail(base, m[6])
		}
	}
	return p
}

// Missing files produce no dump only when the target is known before execution.
func isConcretePowerShellPath(rt *Runtime, raw, expanded string) bool {
	if !filepath.IsAbs(expanded) || strings.HasPrefix(expanded, "//") || strings.HasPrefix(expanded, `\\`) {
		return false
	}
	literal := psEnvPrefixRE.ReplaceAllStringFunc(strings.TrimSpace(raw), func(ref string) string {
		m := psEnvPrefixRE.FindStringSubmatch(ref)
		name := m[1]
		if name == "" {
			name = m[2]
		}
		if base := lookupShellEnvVar(rt, name, true); base != "" {
			return base + m[3]
		}
		return ref
	})
	if strings.ContainsAny(literal, "$%`,?#*[]") {
		return false
	}
	normLit := filepath.Clean(strings.ReplaceAll(literal, `\`, string(filepath.Separator)))
	normExp := filepath.Clean(expanded)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(normLit, normExp)
	}
	return normLit == normExp
}

func unescapePOSIXBackslash(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			b.WriteByte(s[i+1])
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func resolveDumpTargetCandidates(cwdRaw, cleanTarget, verb string) []pathutil.Abs {
	var out []pathutil.Abs
	addUnique := func(candidate string) {
		if resolved, err := pathutil.Resolve(cwdRaw, candidate); err == nil {
			for _, existing := range out {
				if existing == resolved {
					return
				}
			}
			out = append(out, resolved)
		}
	}
	addUnique(cleanTarget)
	if strings.Contains(cleanTarget, `\`) {
		if runtime.GOOS != "windows" && (verb == "get-content" || verb == "gc") {
			alt := strings.ReplaceAll(cleanTarget, `\`, "/")
			for strings.Contains(alt, "//") {
				alt = strings.ReplaceAll(alt, "//", "/")
			}
			addUnique(alt)
		}
		if runtime.GOOS != "windows" || verb == "cat" {
			addUnique(unescapePOSIXBackslash(cleanTarget))
		}
	}
	return out
}

func sensitiveGuardVerdict(rt *Runtime, sessionID string, confirmScope pathutil.Abs, db *store.DB, absPath pathutil.Abs, displayTarget, reason, trigger string) (shellDumpResult, bool) {
	guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
	if guard == "warn" {
		if db == nil {
			return shellDumpResult{needDBForWarn: true, warnAbs: absPath, warnDisplay: displayTarget, warnReason: reason}, true
		}
		confirmKey := store.KeySensitiveReadConfirm(sessionID, confirmScope)
		prev, ok, err := store.GetMeta(db.Q, confirmKey)
		if err != nil {
			return shellDumpResult{
				blocked: true,
				verdict: Deny(fmt.Sprintf("[agy-dart sensitive-file] Sensitive file guard warning could not be verified (database error) for '%s' (%s) via %s; failing closed.", displayTarget, reason, trigger)),
			}, true
		}
		if !ok || rt.Now()-prev.Ts > defaultConfirmTTLMs {
			if setErr := store.SetMeta(db.Q, confirmKey, store.Timed[int]{V: 1, Ts: rt.Now()}); setErr != nil {
				return shellDumpResult{
					blocked: true,
					verdict: Deny(fmt.Sprintf("[agy-dart sensitive-file] Sensitive file guard warning could not be persisted (database error) for '%s' (%s) via %s; failing closed.", displayTarget, reason, trigger)),
				}, true
			}
			return shellDumpResult{
				blocked: true,
				verdict: Deny(fmt.Sprintf("[agy-dart sensitive-file] Sensitive file guard warning for '%s' (%s) via %s. Re-run the exact same command to confirm.", displayTarget, reason, trigger)),
			}, true
		}
		return shellDumpResult{}, true
	}
	return shellDumpResult{
		blocked: true,
		verdict: Deny(fmt.Sprintf("[agy-dart sensitive-file] Command references sensitive file '%s' (%s) via %s, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny.", displayTarget, reason, trigger)),
	}, true
}

func wrapperCapExceededResult(rt *Runtime, sessionID string, confirmScope pathutil.Abs, db *store.DB) shellDumpResult {
	guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
	if guard != "deny" && guard != "warn" {
		return shellDumpResult{}
	}
	if guard == "warn" {
		if db == nil {
			return shellDumpResult{
				needDBForWarn: true,
				warnAbs:       pathutil.Abs("<wrapper-inspection-cap>"),
				warnDisplay:   "<wrapper-inspection-cap>",
				warnReason:    "Command exceeds wrapper/shell inspection depth limit and cannot be verified",
			}
		}
		confirmKey := store.KeySensitiveReadConfirm(sessionID, confirmScope)
		prev, ok, err := store.GetMeta(db.Q, confirmKey)
		if err != nil {
			return shellDumpResult{
				blocked: true,
				verdict: Deny("[agy-dart sensitive-file] Sensitive file guard warning could not be verified (database error) for uninspectable command; failing closed."),
			}
		}
		if !ok || rt.Now()-prev.Ts > defaultConfirmTTLMs {
			if setErr := store.SetMeta(db.Q, confirmKey, store.Timed[int]{V: 1, Ts: rt.Now()}); setErr != nil {
				return shellDumpResult{
					blocked: true,
					verdict: Deny("[agy-dart sensitive-file] Sensitive file guard warning could not be persisted (database error) for uninspectable command; failing closed."),
				}
			}
			return shellDumpResult{
				blocked: true,
				verdict: Deny("[agy-dart sensitive-file] Sensitive file guard warning: Command exceeds wrapper/shell inspection depth limit and cannot be verified. Re-run the exact same command to confirm."),
			}
		}
		return shellDumpResult{}
	}
	return shellDumpResult{
		blocked: true,
		verdict: Deny("[agy-dart sensitive-file] Command exceeds wrapper/shell inspection depth limit and cannot be verified, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."),
	}
}

func hasBoundedPSFlagLimiterArgs(args []security.ShellWord) bool {
	for i := 1; i < len(args); i++ {
		if args[i].StartsQuote {
			continue
		}
		low := strings.ToLower(args[i].Value)
		for _, flag := range []string{"-head", "-totalcount", "-first", "-tail", "-last"} {
			if low == flag && i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1].Value); err == nil && n >= 0 && n <= maxBoundedLimiterLines {
					return true
				}
			}
			if strings.HasPrefix(low, flag+":") {
				if n, err := strconv.Atoi(args[i].Value[len(flag)+1:]); err == nil && n >= 0 && n <= maxBoundedLimiterLines {
					return true
				}
			}
		}
	}
	return false
}

func hasStdoutFileRedir(redirs []security.ShellRedir) bool {
	for _, r := range redirs {
		if r.IsStdout {
			return true
		}
	}
	return false
}

func hasBoundedPipeStages(pipeStages []string) bool {
	if len(pipeStages) == 0 {
		return false
	}
	tailUnquoted := stripQuotedLiterals("| " + strings.Join(pipeStages, " | "))
	return hasBoundedPipeLimiter(tailUnquoted)
}

func hasBoundedSummaryPipeStages(pipeStages []string) bool {
	for _, down := range pipeStages {
		if hasBoundedOuterSummaryLimiter("| " + stripQuotedLiterals(down)) {
			return true
		}
	}
	return false
}

func hasFilteredLoopPipeStages(pipeStages []string) bool {
	for _, down := range pipeStages {
		if filteredLoopPipeRE.MatchString("| " + stripQuotedLiterals(down)) {
			return true
		}
	}
	return false
}

func parseHeadTailCount(raw string) (int64, error) {
	if raw == "" || strings.HasPrefix(raw, "+") || strings.HasPrefix(raw, "-") {
		return 0, fmt.Errorf("unbounded head/tail count %q", raw)
	}
	digitEnd := 0
	for digitEnd < len(raw) && raw[digitEnd] >= '0' && raw[digitEnd] <= '9' {
		digitEnd++
	}
	if digitEnd == 0 {
		return 0, fmt.Errorf("invalid head/tail count %q", raw)
	}
	n, err := strconv.ParseInt(raw[:digitEnd], 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid head/tail integer %q", raw)
	}
	suffix := raw[digitEnd:]
	var mult int64 = 1
	switch suffix {
	case "", "c":
		mult = 1
	case "b":
		mult = 512
	case "kB", "KB":
		mult = 1000
	case "k", "K", "KiB":
		mult = 1024
	case "MB":
		mult = 1000 * 1000
	case "m", "M", "MiB":
		mult = 1024 * 1024
	case "GB":
		mult = 1000 * 1000 * 1000
	case "g", "G", "GiB":
		mult = 1024 * 1024 * 1024
	default:
		return 0, fmt.Errorf("unsupported head/tail suffix %q", suffix)
	}
	if mult > 1 && n > math.MaxInt64/mult {
		return 0, fmt.Errorf("head/tail count overflow %q", raw)
	}
	return n * mult, nil
}

func isBoundedHeadTailStage(stage string) bool {
	matches := headTailCountRE.FindAllStringSubmatch(stage, -1)
	if len(matches) == 0 {
		return !headTailExplicitFlagRE.MatchString(stage)
	}
	for _, m := range matches {
		flag := m[1]
		raw := m[2]
		if flag == "" {
			flag = m[3]
			raw = m[4]
		}
		total, err := parseHeadTailCount(raw)
		if err != nil || total < 0 {
			return false
		}
		limit := int64(maxBoundedLimiterLines)
		if strings.HasSuffix(strings.ToLower(flag), "c") || strings.EqualFold(flag, "--bytes") {
			limit = int64(defaultShellDumpMaxBytes)
		}
		if total > limit {
			return false
		}
	}
	return true
}

func isBoundedSelectStage(stage string) bool {
	matches := selectCountRE.FindAllStringSubmatch(stage, -1)
	if len(matches) == 0 {
		return false
	}
	for _, m := range matches {
		n, err := strconv.Atoi(m[1])
		if err != nil || n < 0 || n > maxBoundedLimiterLines {
			return false
		}
	}
	return true
}

func hasBoundedPipeLimiter(cmd string) bool {
	locs := pipeLimiterRE.FindAllStringSubmatchIndex(cmd, -1)
	for _, loc := range locs {
		if len(loc) < 4 {
			continue
		}
		stageStart := loc[2]
		stageEnd := len(cmd)
		for i := stageStart; i < len(cmd); i++ {
			if cmd[i] == '|' || cmd[i] == ';' || cmd[i] == '\r' || cmd[i] == '\n' {
				stageEnd = i
				break
			}
		}
		stage := cmd[stageStart:stageEnd]
		verbLower := strings.ToLower(cmd[loc[2]:loc[3]])
		switch {
		case verbLower == "head" || verbLower == "tail":
			if isBoundedHeadTailStage(stage) {
				return true
			}
		case verbLower == "select-object" || strings.HasPrefix(verbLower, "select"):
			if isBoundedSelectStage(stage) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func hasBoundedOuterSummaryLimiter(cmd string) bool {
	if !outerSummaryLimiterRE.MatchString(cmd) {
		return false
	}
	return hasBoundedPipeLimiter(cmd)
}

func detectSensitiveResolved(absPath string) (bool, string) {
	if sens, reason := security.DetectSensitiveFile(absPath); sens {
		return true, reason
	}
	if realPath, err := filepath.EvalSymlinks(absPath); err == nil && realPath != absPath {
		if sens, reason := security.DetectSensitiveFile(realPath); sens {
			return true, reason
		}
	}
	return false, ""
}
