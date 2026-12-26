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
	"unicode/utf8"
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

var daemonCmdRE = lazyre.New(`(?i)\b(?:npm\s+run\s+(?:dev|start|serve)|vite|next\s+dev|webpack\s+serve|nodemon|air|uvicorn|flask\s+run|rails\s+server|cargo\s+watch)\b`)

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
			if sens, _ := detectSensitiveResolved(string(abs)); sens {
				return Continue[PreToolVerdict]()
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
			return Continue[PreToolVerdict]()
		} else if res.blocked {
			if !rt.Config.StallWatchdog || !rt.DBExists() {
				return Done(res.verdict)
			}
			return Continue[PreToolVerdict]()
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
	stderrRedirRE           = lazyre.New(`(?:^|\s)2>>?\s*(?:&\d+|"[^"]*"|'[^']*'|[^\s;|&]+)`)
	fileDumpVerbRE          = lazyre.New(`(?i)^\s*(cat|type|Get-Content|gc)(?:\.exe)?(?:\s|$|[<>|;&"'])`)
	psFlagLimiterRE         = lazyre.New(`(?i)(?:^|\s)(?:-Head|-TotalCount|-First|-Tail|-Last)(?:\s+|:)(\d+)\b`)
	pipeLimiterRE           = lazyre.New(`(?i)\|\s*(head|tail|Select-Object|select\b[^|;\r\n]*-(?:First|Last|Index)|Measure-Object|measure|Group-Object|group|Out-Null|Set-Content|Add-Content|Out-File)\b`)
	outerSummaryLimiterRE   = lazyre.New(`(?i)\|\s*(?:Measure-Object|measure|Group-Object|group|Select-Object\s+[^|;\r\n]*-(?:First|Last|Index)|select\s+[^|;\r\n]*-(?:First|Last|Index)|Out-Null|Set-Content|Out-File)\b`)
	filteredLoopPipeRE      = lazyre.New(`(?i)\|\s*(?:Select-String|sls)\b`)
	scalarOutputAfterRE     = lazyre.New(`(?i)^\s*\.(?:Count|Length|Lines|LongLength)\b`)
	outerLimitedPipeAfterRE = lazyre.New(`(?i)^\s*\|\s*(?:head|tail|Select-Object|select\b[^|;\r\n]*-(?:First|Last|Index)|Measure-Object|measure|Group-Object|group|Out-Null|Set-Content|Add-Content|Out-File)\b`)
	headTailCountRE         = lazyre.New(`(?i)(?:^|\s)(?:(-[qvfzr]*[nc]|--(?:lines|bytes))(?:\s*|=)?([+-]?\d+[A-Za-z]*)|(-)([+]?\d+[A-Za-z]*))\b`)
	headTailExplicitFlagRE  = lazyre.New(`(?i)(?:^|\s)(?:-[qvfzr]*[nc](?:$|\s|=|\S)|--(?:lines|bytes)(?:$|\s|=)|-[+]?\d)`)
	selectCountRE           = lazyre.New(`(?i)(?:^|\s)-(?:First|Last)(?:\s+|:)(\d+)\b`)
	posixEnvAssignPrefixRE  = lazyre.New(`^(?:[A-Za-z_][A-Za-z0-9_]*=(?:"(?:\\.|[^"\\])*"|'[^']*'|(?:\$'(?:\\.|[^'\\])*')|[^\s"';|&<>]*)\s+)`)
	quotedDumpVerbRE        = lazyre.New(`(?i)^(?:"((?:cat|type|Get-Content|gc)(?:\.exe)?)"|'((?:cat|type|Get-Content|gc)(?:\.exe)?)')(?:$|\s|[<>|;&])`)
	bareDumpVerbTokenRE     = lazyre.New(`(?i)^(?:cat|type|Get-Content|gc)(?:\.exe)?$`)
	psBraceCaptureRE        = lazyre.New(`(?i)(?:^|[;{])\s*\$[A-Za-z_][A-Za-z0-9_]*\s*=\s*(?:\[[^\]]+\])?\s*@?\s*$`)
	psParenCaptureRE        = lazyre.New(`(?:^|[;{])\s*\$[A-Za-z_][A-Za-z0-9_]*\s*=\s*@?\s*$`)
	psMethodCallBeforeRE    = lazyre.New(`(?:::[A-Za-z_][A-Za-z0-9_]*|\.[A-Za-z_][A-Za-z0-9_]*)\s*\([^()]*$`)
	psMethodOrOpAfterRE     = lazyre.New(`(?i)^\s*(?:\.[A-Za-z_][A-Za-z0-9_]*\s*\(|\[|-(?:c|i)?(?:match|notmatch|like|notlike|eq|ne|contains|in)\b)`)
	psLoopVarTargetRE       = lazyre.New(`(?i)^\$(?:env:[A-Za-z_][A-Za-z0-9_]*|_|[A-Za-z_][A-Za-z0-9_]*|\([^()]*\)|\{[^{}]+\})(?:\.[A-Za-z_][A-Za-z0-9_]*)*(?:[\\/][^\s"'` + "`" + `<>|*?]+)*$`)
	psHashEqRE              = lazyre.New(`^\s*=`)
	psHashBareKeyRE         = lazyre.New(`^([A-Za-z0-9_.$:-]+)\s*=`)
	psHashDumpVerbRE        = lazyre.New(`(?i)^(?:cat|type|get-content|gc)$`)
	psHashValLeadRE         = lazyre.New(`(?i)^(?:['"$@({[\d]|-\d|-not\b)`)
	psHashKwLeadRE          = lazyre.New(`(?i)^(?:true|false|null|if|for|foreach|while|switch|try)\b`)
	psHashCmdletLeadRE      = lazyre.New(`^[A-Za-z]+-[A-Za-z]+\b`)
	envAutoHomeRE           = lazyre.New(`(?i)^(?:\$\{HOME\}|\$HOME)(?:[\\/](.*))?$`)
	envNamedPathRE          = lazyre.New(`(?i)^(?:\$\{(env:)?(TMPDIR|TEMP|TMP|HOME|USERPROFILE|LOCALAPPDATA|APPDATA)\}|\$(env:)?(TMPDIR|TEMP|TMP|HOME|USERPROFILE|LOCALAPPDATA|APPDATA)|%(TMPDIR|TEMP|TMP|HOME|USERPROFILE|LOCALAPPDATA|APPDATA)%)(?:[\\/](.*))?$`)
	psEnvPrefixRE           = lazyre.New(`(?i)^\$(?:env:(\w+)|\{env:(\w+)\})([\\/])`)
	stdoutRedirectRE        = lazyre.New(`>\s*[^>]*`)
	psActionPrefRE          = lazyre.New(`(?i)^(?:silentlycontinue|continue|stop|inquire|ignore|suspend|break|[0-6]|\$[A-Za-z_][A-Za-z0-9_]*)$`)
	cdSegmentRE             = lazyre.New(`(?i)^(?:cd(?:\s+\/d)?|Set-Location|sl)\s+("[^"]+"|'[^']+'|\S+)\s*$`)
	cmdExeSlashCRE          = lazyre.New(`(?i)^(?:.*[\\/])?cmd(?:\.exe)?\s+(?:\/[dDsSqQ]\s+)*\/[cC]\s+([\s\S]+)$`)
	shellLeadRE             = lazyre.New(`(?i)^(?:(?:"[^"]+"|'[^']+'|\S+)[\\/])?(powershell|pwsh|bash|sh|zsh|dash)(?:\.exe)?["']?\s`)
	agentPluginInstRE       = lazyre.New(`(?:^|/)(?:\.gemini/config|\.agents)/plugins/[^/]+/(?:skills|rules|agents)/`)
	legacyAgentInstRE       = lazyre.New(`(?:^|/)\.agent/(?:skills|rules|agents)/`)
)

const (
	maxShellDumpInspectDepth   = 6
	maxLinearWrapperStripSteps = 512
	maxSensitiveFallbackTexts  = 64
	maxBoundedLimiterLines     = 200
)

type shellDumpContext struct {
	isScalarOutput         bool
	isOuterLimitedPipe     bool
	isCapturedExpr         bool
	hasOuterSummaryLimiter bool
}

type nestedShellCmd struct {
	command   string
	ctx       shellDumpContext
	baseDepth int
}

type wrapperMeta struct {
	usedEnvSplitString bool
	hitCap             bool
	envSplitSteps      int
	decodedPayloads    []string
	chdirDirs          []string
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

type shellDumpResult struct {
	blocked       bool
	verdict       PreToolVerdict
	needDBForWarn bool
	warnAbs       pathutil.Abs
	warnReason    string
}

func maybeShellDumpDeny(rt *Runtime, c Call, cmd string) (PreToolVerdict, bool) {
	res := inspectShellDump(rt, c, cmd, nil)
	return res.verdict, res.blocked
}

func inspectShellDump(rt *Runtime, c Call, cmd string, db *store.DB) shellDumpResult {
	sum := sha256.Sum256([]byte(c.CwdRaw + "\x00" + strings.TrimSpace(cmd)))
	confirmScope := pathutil.Abs("cmd-warn:" + hex.EncodeToString(sum[:]))
	return inspectShellDumpRecursive(rt, c.CwdRaw, string(c.ID.Session), confirmScope, cmd, 0, shellDumpContext{}, db)
}

func inspectShellDumpRecursive(rt *Runtime, cwdRaw, sessionID string, confirmScope pathutil.Abs, cmd string, depth int, parentCtx shellDumpContext, db *store.DB) shellDumpResult {
	if depth >= maxShellDumpInspectDepth {
		return wrapperCapExceededResult(rt, sessionID, confirmScope, db)
	}
	cleanCmd := strings.TrimSpace(cmd)
	if cleanCmd == "" {
		return shellDumpResult{}
	}

	segments := splitTopLevelCommandSegments(cleanCmd)
	if len(segments) == 0 {
		return shellDumpResult{}
	}

	activeCwd := cwdRaw
	for _, seg := range segments {
		if m := cdSegmentRE.FindStringSubmatch(seg); m != nil {
			rawDir := m[1]
			if len(rawDir) >= 2 && ((rawDir[0] == '"' && rawDir[len(rawDir)-1] == '"') || (rawDir[0] == '\'' && rawDir[len(rawDir)-1] == '\'')) {
				rawDir = rawDir[1 : len(rawDir)-1]
			}
			if rawDir != "" && !strings.HasPrefix(rawDir, "-") {
				if resolved, err := pathutil.Resolve(activeCwd, rawDir); err == nil {
					activeCwd = string(resolved)
				}
			}
			continue
		}

		pipeStages := splitTopLevelPipeStages(seg)
		for idx, stage := range pipeStages {
			downstreamTail := ""
			hasDownstreamSummaryLimiter := false
			stageTailLimited := false
			if idx+1 < len(pipeStages) {
				downstreamTail = " | " + strings.Join(pipeStages[idx+1:], " | ")
				tailUnquoted := stripQuotedLiterals("| " + strings.Join(pipeStages[idx+1:], " | "))
				stageTailLimited = hasBoundedPipeLimiter(tailUnquoted)
				for _, down := range pipeStages[idx+1:] {
					if hasBoundedOuterSummaryLimiter("| " + stripQuotedLiterals(down)) {
						hasDownstreamSummaryLimiter = true
						break
					}
				}
			}
			stageCtx := parentCtx
			stageCtx.hasOuterSummaryLimiter = parentCtx.hasOuterSummaryLimiter || hasDownstreamSummaryLimiter
			standalone := depth == 0 && len(segments) == 1 && len(pipeStages) == 1

			stageAndRest := strings.Join(pipeStages[idx:], " | ")
			if res := inspectSingleShellDumpSegment(rt, activeCwd, sessionID, confirmScope, stageAndRest, depth, standalone, stageCtx, db); res.blocked || res.needDBForWarn {
				return res
			}

			nestedItems, nmeta := extractNestedShellCommandsWithMeta(stage, downstreamTail, depth)
			if nmeta.hitCap {
				if res := wrapperCapExceededResult(rt, sessionID, confirmScope, db); res.blocked || res.needDBForWarn {
					return res
				}
				continue
			}
			nestedCwd := applyChdirDirs(activeCwd, nmeta.chdirDirs)
			if nmeta.usedEnvSplitString {
				texts := make([]string, 0, 1+len(nmeta.decodedPayloads))
				texts = append(texts, stage)
				texts = append(texts, nmeta.decodedPayloads...)
				if res := checkSensitiveFallback(rt, nestedCwd, sessionID, confirmScope, texts, "env split-string", db); res.blocked || res.needDBForWarn {
					return res
				}
			}
			if len(nestedItems) > 0 {
				for _, nestedItem := range nestedItems {
					nextDepth := max(depth, nestedItem.baseDepth) + 1
					if nextDepth >= maxShellDumpInspectDepth {
						if res := wrapperCapExceededResult(rt, sessionID, confirmScope, db); res.blocked || res.needDBForWarn {
							return res
						}
						continue
					}
					mergedCtx := shellDumpContext{
						isScalarOutput:         nestedItem.ctx.isScalarOutput || stageCtx.isScalarOutput,
						isOuterLimitedPipe:     nestedItem.ctx.isOuterLimitedPipe || stageCtx.isOuterLimitedPipe || stageTailLimited,
						isCapturedExpr:         nestedItem.ctx.isCapturedExpr || stageCtx.isCapturedExpr,
						hasOuterSummaryLimiter: stageCtx.hasOuterSummaryLimiter || nestedItem.ctx.isOuterLimitedPipe,
					}
					if res := inspectShellDumpRecursive(rt, nestedCwd, sessionID, confirmScope, nestedItem.command, nextDepth, mergedCtx, db); res.blocked || res.needDBForWarn {
						return res
					}
				}
			}
		}
	}

	return shellDumpResult{}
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

func inspectSingleShellDumpSegment(rt *Runtime, cwdRaw, sessionID string, confirmScope pathutil.Abs, seg string, depth int, standalone bool, parentCtx shellDumpContext, db *store.DB) shellDumpResult {
	cleanCmd := strings.TrimSpace(seg)
	if cleanCmd == "" {
		return shellDumpResult{}
	}

	cmdNoStderr := cleanCmd
	if strings.Contains(cleanCmd, "2>") {
		cmdNoStderr = stderrRedirRE.ReplaceAllString(cleanCmd, " ")
	}
	cmdNormalized, meta := normalizeShellDumpCommandPrefixWithMeta(cmdNoStderr, depth)
	if meta.hitCap {
		return wrapperCapExceededResult(rt, sessionID, confirmScope, db)
	}
	effectiveCwd := applyChdirDirs(cwdRaw, meta.chdirDirs)
	runFallback := func() shellDumpResult {
		if !meta.usedEnvSplitString {
			return shellDumpResult{}
		}
		texts := make([]string, 0, 2+len(meta.decodedPayloads))
		texts = append(texts, cleanCmd, cmdNormalized)
		texts = append(texts, meta.decodedPayloads...)
		return checkSensitiveFallback(rt, effectiveCwd, sessionID, confirmScope, texts, "env split-string", db)
	}

	m := fileDumpVerbRE.FindStringSubmatchIndex(cmdNormalized)
	if m == nil {
		return runFallback()
	}
	verb := strings.ToLower(cmdNormalized[m[2]:m[3]])
	if verb == "type" && runtime.GOOS != "windows" {
		return runFallback()
	}

	verbEnd := m[3]
	if verbEnd+4 <= len(cmdNormalized) && strings.EqualFold(cmdNormalized[verbEnd:verbEnd+4], ".exe") {
		verbEnd += 4
	}
	restAfterVerb := cmdNormalized[verbEnd:]
	rawTargets := extractFileDumpTargets(restAfterVerb, verb)
	if len(rawTargets) == 0 {
		return runFallback()
	}

	if guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard)); guard == "deny" || guard == "warn" {
		for _, rawTarget := range rawTargets {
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
	}

	if res := runFallback(); res.blocked || res.needDBForWarn {
		return res
	}

	unquotedNoStderr := stripQuotedLiterals(cmdNormalized)
	hasLimiter := parentCtx.isScalarOutput ||
		parentCtx.isOuterLimitedPipe ||
		hasBoundedPSFlagLimiter(unquotedNoStderr) ||
		hasBoundedPipeLimiter(unquotedNoStderr) ||
		stdoutRedirectRE.MatchString(unquotedNoStderr)
	if hasLimiter {
		return shellDumpResult{}
	}

	hasFilteredLoopPipe := filteredLoopPipeRE.MatchString(unquotedNoStderr) || parentCtx.hasOuterSummaryLimiter

	isPowerShellDumpVerb := verb == "get-content" || verb == "gc"
	maxBytes := int64(rt.Config.ShellDumpMaxBytes)
	var cumulativeNonExemptBytes int64
	for _, rawTarget := range rawTargets {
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
						len(rawTargets) == 1 && len(cands) == 1 &&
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

func hasClosingBacktickBeforeQuote(s string, start int) bool {
	for k := start; k < len(s); k++ {
		if s[k] == '\\' && k+1 < len(s) {
			k++
			continue
		}
		if s[k] == '`' {
			return true
		}
		if s[k] == '"' {
			return false
		}
	}
	return false
}

func isPOSIXDoubleQuoteEscape(b byte) bool {
	return b == '"' || b == '\\' || b == '`' || b == '$' || b == '\n'
}

func parseHexDigit(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func scanANSICQuotedEndClosed(s string, start int) (int, bool) {
	i := start + 2
	for i < len(s) {
		if s[i] == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if s[i] == '\'' {
			return i + 1, true
		}
		i++
	}
	return len(s), false
}

func scanANSICQuotedEnd(s string, start int) int {
	end, _ := scanANSICQuotedEndClosed(s, start)
	return end
}

func decodeANSICQuoted(s string, start int) (string, int, bool) {
	var b strings.Builder
	i := start + 2
	for i < len(s) {
		ch := s[i]
		if ch == '\'' {
			return b.String(), i + 1, true
		}
		if ch != '\\' || i+1 >= len(s) {
			b.WriteByte(ch)
			i++
			continue
		}
		esc := s[i+1]
		switch esc {
		case 'a':
			b.WriteByte('\a')
			i += 2
		case 'b':
			b.WriteByte('\b')
			i += 2
		case 'e', 'E':
			b.WriteByte(0x1b)
			i += 2
		case 'f':
			b.WriteByte('\f')
			i += 2
		case 'n':
			b.WriteByte('\n')
			i += 2
		case 'r':
			b.WriteByte('\r')
			i += 2
		case 't':
			b.WriteByte('\t')
			i += 2
		case 'v':
			b.WriteByte('\v')
			i += 2
		case '\\', '\'', '"', '?':
			b.WriteByte(esc)
			i += 2
		case 'x':
			val := 0
			digits := 0
			j := i + 2
			for j < len(s) && digits < 2 {
				d, ok := parseHexDigit(s[j])
				if !ok {
					break
				}
				val = val*16 + int(d)
				digits++
				j++
			}
			if digits == 0 {
				b.WriteString(`\x`)
				i += 2
			} else {
				b.WriteByte(byte(val))
				i = j
			}
		case 'u', 'U':
			maxDigits := 4
			if esc == 'U' {
				maxDigits = 8
			}
			var val uint64
			digits := 0
			j := i + 2
			for j < len(s) && digits < maxDigits {
				d, ok := parseHexDigit(s[j])
				if !ok {
					break
				}
				val = val*16 + uint64(d)
				digits++
				j++
			}
			if digits > 0 && val <= utf8.MaxRune && utf8.ValidRune(rune(val)) {
				b.WriteRune(rune(val))
				i = j
			} else if digits == 0 {
				b.WriteByte('\\')
				b.WriteByte(esc)
				i += 2
			} else {
				b.WriteString(s[i:j])
				i = j
			}
		case '0', '1', '2', '3', '4', '5', '6', '7':
			val := int(esc - '0')
			digits := 1
			j := i + 2
			for j < len(s) && digits < 3 && s[j] >= '0' && s[j] <= '7' {
				val = val*8 + int(s[j]-'0')
				digits++
				j++
			}
			b.WriteByte(byte(val & 0xff))
			i = j
		case 'c':
			if i+2 < len(s) && s[i+2] != '\'' {
				next := s[i+2]
				if next == '?' {
					b.WriteByte(0x7f)
				} else {
					b.WriteByte(next & 0x1f)
				}
				i += 3
			} else {
				b.WriteString(`\c`)
				i += 2
			}
		default:
			b.WriteByte('\\')
			b.WriteByte(esc)
			i += 2
		}
	}
	return b.String(), len(s), false
}

func decodeEnvSplitString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSingle := false
	inDouble := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inSingle {
			if ch == '\\' && i+1 < len(s) && (s[i+1] == '\\' || s[i+1] == '\'') {
				b.WriteByte('\\')
				b.WriteByte(s[i+1])
				i++
				continue
			}
			if ch == '\'' {
				inSingle = false
			}
			b.WriteByte(ch)
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = true
			b.WriteByte(ch)
			continue
		}
		if ch == '"' {
			inDouble = !inDouble
			b.WriteByte(ch)
			continue
		}
		if ch == '\\' && i+1 < len(s) {
			next := s[i+1]
			switch next {
			case '_', 't', 'n', 'r', 'v', 'f':
				b.WriteByte(' ')
				i++
				continue
			case 'c':
				return b.String()
			case '\\', '"', '\'', '$', '#':
				if !inDouble || next == '\\' || next == '"' || next == '$' {
					b.WriteByte('\\')
				}
				b.WriteByte(next)
				i++
				continue
			}
		}
		if ch == '\t' || ch == '\n' || ch == '\r' || ch == '\v' || ch == '\f' {
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func scanDoubleQuotedEnd(s string, start int) int {
	i := start + 1
	inBacktick := false
	for i < len(s) {
		if inBacktick {
			if s[i] == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if s[i] == '`' {
				inBacktick = false
			}
			i++
			continue
		}
		if s[i] == '\\' && i+1 < len(s) {
			if isPOSIXDoubleQuoteEscape(s[i+1]) {
				i += 2
				continue
			}
			i++
			continue
		}
		if s[i] == '`' && i+1 < len(s) {
			if s[i+1] == '"' || s[i+1] == '`' || s[i+1] == '$' {
				i += 2
				continue
			}
			if hasClosingBacktickBeforeQuote(s, i+1) {
				inBacktick = true
				i++
				continue
			}
			i += 2
			continue
		}
		if s[i] == '"' {
			return i + 1
		}
		i++
	}
	return len(s)
}

func scanSingleQuotedEnd(s string, start int) int {
	i := start + 1
	for i < len(s) {
		if s[i] == '\'' {
			if i+1 < len(s) && s[i+1] == '\'' {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return len(s)
}

func findBalancedDelimiterEnd(s string, start int, open, close byte) int {
	depth := 0
	i := start
	for i < len(s) {
		ch := s[i]
		if ch == '"' {
			i = scanDoubleQuotedEnd(s, i)
			continue
		}
		if ch == '$' && i+1 < len(s) && s[i+1] == '\'' {
			i = scanANSICQuotedEnd(s, i)
			continue
		}
		if ch == '\'' {
			i = scanSingleQuotedEnd(s, i)
			continue
		}
		if ch == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if ch == open {
			depth++
		} else if ch == close {
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return -1
}

func splitTopLevelCommandSegments(cmd string) []string {
	if !strings.ContainsAny(cmd, ";\n\r&|") {
		if t := strings.TrimSpace(cmd); t != "" {
			return []string{t}
		}
		return nil
	}
	var segments []string
	start := 0
	n := len(cmd)
	prevWasEscaped := false
	for i := 0; i < n; {
		ch := cmd[i]
		if ch == '"' {
			prevWasEscaped = false
			i = scanDoubleQuotedEnd(cmd, i)
			continue
		}
		if ch == '$' && i+1 < n && cmd[i+1] == '\'' {
			prevWasEscaped = false
			i = scanANSICQuotedEnd(cmd, i)
			continue
		}
		if ch == '\'' {
			prevWasEscaped = false
			i = scanSingleQuotedEnd(cmd, i)
			continue
		}
		if ch == '\\' && i+1 < n {
			prevWasEscaped = true
			i += 2
			continue
		}
		if ch == '`' {
			end := i + 1
			for end < n && cmd[end] != '`' {
				if cmd[end] == '\\' && end+1 < n {
					end += 2
					continue
				}
				end++
			}
			if end < n {
				prevWasEscaped = false
				i = end + 1
				continue
			}
		}
		if ch == '(' {
			prevWasEscaped = false
			if closeEnd := findBalancedDelimiterEnd(cmd, i, '(', ')'); closeEnd != -1 {
				i = closeEnd
				continue
			}
			i++
			continue
		}
		if ch == '{' {
			prevWasEscaped = false
			if closeEnd := findBalancedDelimiterEnd(cmd, i, '{', '}'); closeEnd != -1 {
				i = closeEnd
				continue
			}
			i++
			continue
		}
		if ch == ';' || ch == '\n' || ch == '\r' {
			prevWasEscaped = false
			if seg := strings.TrimSpace(cmd[start:i]); seg != "" {
				segments = append(segments, seg)
			}
			if ch == '\r' && i+1 < n && cmd[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
			start = i
			continue
		}
		if i+1 < n && ((ch == '&' && cmd[i+1] == '&') || (ch == '|' && cmd[i+1] == '|')) {
			prevWasEscaped = false
			if seg := strings.TrimSpace(cmd[start:i]); seg != "" {
				segments = append(segments, seg)
			}
			i += 2
			start = i
			continue
		}
		if ch == '&' && (i == 0 || prevWasEscaped || (cmd[i-1] != '>' && cmd[i-1] != '<' && cmd[i-1] != '|')) && (i+1 >= n || (cmd[i+1] != '&' && cmd[i+1] != '>')) {
			prevWasEscaped = false
			if seg := strings.TrimSpace(cmd[start:i]); seg != "" {
				segments = append(segments, seg)
			}
			i++
			start = i
			continue
		}
		prevWasEscaped = false
		i++
	}
	if tail := strings.TrimSpace(cmd[start:]); tail != "" {
		segments = append(segments, tail)
	}
	return segments
}

func splitTopLevelPipeStages(cmd string) []string {
	if !strings.ContainsRune(cmd, '|') {
		if t := strings.TrimSpace(cmd); t != "" {
			return []string{t}
		}
		return nil
	}
	var stages []string
	start := 0
	n := len(cmd)
	for i := 0; i < n; {
		ch := cmd[i]
		if ch == '"' {
			i = scanDoubleQuotedEnd(cmd, i)
			continue
		}
		if ch == '$' && i+1 < n && cmd[i+1] == '\'' {
			i = scanANSICQuotedEnd(cmd, i)
			continue
		}
		if ch == '\'' {
			i = scanSingleQuotedEnd(cmd, i)
			continue
		}
		if ch == '\\' && i+1 < n {
			i += 2
			continue
		}
		if ch == '`' {
			end := i + 1
			for end < n && cmd[end] != '`' {
				if cmd[end] == '\\' && end+1 < n {
					end += 2
					continue
				}
				end++
			}
			if end < n {
				i = end + 1
				continue
			}
		}
		if ch == '(' {
			if closeEnd := findBalancedDelimiterEnd(cmd, i, '(', ')'); closeEnd != -1 {
				i = closeEnd
				continue
			}
			i++
			continue
		}
		if ch == '{' {
			if closeEnd := findBalancedDelimiterEnd(cmd, i, '{', '}'); closeEnd != -1 {
				i = closeEnd
				continue
			}
			i++
			continue
		}
		if ch == '|' {
			if i+1 < n && cmd[i+1] == '|' {
				i += 2
				continue
			}
			if stage := strings.TrimSpace(cmd[start:i]); stage != "" {
				stages = append(stages, stage)
			}
			if i+1 < n && cmd[i+1] == '&' {
				i += 2
			} else {
				i++
			}
			start = i
			continue
		}
		i++
	}
	if tail := strings.TrimSpace(cmd[start:]); tail != "" {
		stages = append(stages, tail)
	}
	return stages
}

func leadingShellToken(s string) (rawTok string, deobf string, rest string, ok bool) {
	return leadingShellTokenMode(s, false)
}

func leadingShellTokenMode(s string, envSplit bool) (rawTok string, deobf string, rest string, ok bool) {
	if s == "" {
		return "", "", "", false
	}
	n := len(s)
	i := 0
	var quote byte
	var b strings.Builder
	b.Grow(min(n, 64))
	for i < n {
		ch := s[i]
		if quote == '\'' {
			if envSplit && ch == '\\' && i+1 < n && (s[i+1] == '\\' || s[i+1] == '\'') {
				b.WriteByte(s[i+1])
				i += 2
				continue
			}
			if ch == '\'' {
				quote = 0
				i++
				continue
			}
			b.WriteByte(ch)
			i++
			continue
		}
		if quote == '"' {
			if ch == '\\' && i+1 < n && isPOSIXDoubleQuoteEscape(s[i+1]) {
				if s[i+1] != '\n' {
					b.WriteByte(s[i+1])
				}
				i += 2
				continue
			}
			if ch == '"' {
				quote = 0
				i++
				continue
			}
			b.WriteByte(ch)
			i++
			continue
		}
		if ch == '$' && i+1 < n && s[i+1] == '\'' {
			dec, end, closed := decodeANSICQuoted(s, i)
			if !closed {
				return "", "", "", false
			}
			b.WriteString(dec)
			i = end
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			i++
			continue
		}
		if ch == '\\' && i+1 < n {
			next := s[i+1]
			if next != ' ' && next != '\t' && next != '\r' && next != '\n' && isWinPathBackslashContext(b.String()) {
				b.WriteByte(ch)
				i++
				continue
			}
			if next != '\n' {
				b.WriteByte(next)
			}
			i += 2
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == '<' || ch == '>' || ch == '|' || ch == ';' || ch == '&' {
			break
		}
		b.WriteByte(ch)
		i++
	}
	if i == 0 || quote != 0 {
		return "", "", "", false
	}
	return s[:i], b.String(), s[i:], true
}

func isWinDrivePathPrefix(s string) bool {
	if len(s) < 2 {
		return false
	}
	c := s[0]
	if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) || s[1] != ':' {
		return false
	}
	return len(s) == 2 || s[2] == '\\' || s[2] == '/'
}

func isWinPathBackslashContext(prefix string) bool {
	if isWinDrivePathPrefix(prefix) {
		return true
	}
	if len(prefix) >= 5 && strings.EqualFold(prefix[:5], "$env:") {
		return true
	}
	if len(prefix) >= 3 && prefix[0] == '%' && strings.IndexByte(prefix[1:], '%') >= 0 {
		return true
	}
	if _, val, ok := strings.Cut(prefix, "="); ok && isWinDrivePathPrefix(val) {
		return true
	}
	if len(prefix) >= 4 && prefix[0] == '-' && prefix[1] != '-' {
		if idx := strings.IndexByte(prefix[1:], 'C'); idx >= 0 {
			if isWinDrivePathPrefix(prefix[1+idx+1:]) {
				return true
			}
		}
	}
	return false
}

func shellTokenBase(tok string) string {
	idx := strings.LastIndexAny(tok, `/\`)
	if idx >= 0 {
		return tok[idx+1:]
	}
	return tok
}

func matchGNUEnvLongOpt(name, full, minPrefix string) bool {
	return len(name) >= len(minPrefix) && strings.HasPrefix(full, name) && strings.HasPrefix(name, minPrefix)
}

type envSplitState struct {
	steps        int
	splicedBytes int
}

func (st *envSplitState) active() bool {
	return st != nil && st.splicedBytes > 0
}

func (st *envSplitState) advance(before, after string) string {
	if st != nil && st.splicedBytes > 0 {
		if consumed := len(before) - len(after); consumed > 0 {
			if consumed >= st.splicedBytes {
				st.splicedBytes = 0
			} else {
				st.splicedBytes -= consumed
			}
		}
	}
	return after
}

func stripShellWrapperPrefixWithMeta(s string, splitState *envSplitState) (string, wrapperMeta, bool) {
	var meta wrapperMeta
	savedSpliced := 0
	if splitState != nil {
		savedSpliced = splitState.splicedBytes
	}
	restoreSpliced := func() {
		if splitState != nil {
			splitState.splicedBytes = savedSpliced
		}
	}
	_, deobf, rest, ok := leadingShellTokenMode(s, splitState.active())
	if !ok {
		return s, meta, false
	}
	base := strings.ToLower(shellTokenBase(deobf))
	after := splitState.advance(s, strings.TrimLeft(rest, " \t\r\n"))
	switch base {
	case "env", "env.exe":
		lastChdir := ""
		flushChdir := func() {
			if lastChdir != "" {
				meta.chdirDirs = append(meta.chdirDirs, lastChdir)
			}
		}
		spliceSplit := func(payload, trailing string) bool {
			splitState.steps++
			if splitState.steps >= maxShellDumpInspectDepth {
				meta.hitCap = true
				return false
			}
			unwrapped := decodeEnvSplitString(payload)
			meta.decodedPayloads = append(meta.decodedPayloads, unwrapped)
			decoded := strings.TrimLeft(unwrapped, " \t\r\n")
			remTrailing := 0
			if splitState.splicedBytes > 0 {
				remTrailing = min(splitState.splicedBytes, len(trailing))
			}
			switch {
			case decoded == "":
				after = trailing
				splitState.splicedBytes = remTrailing
			case trailing == "":
				after = decoded
				splitState.splicedBytes = len(decoded)
			default:
				after = decoded + " " + trailing
				if remTrailing > 0 {
					splitState.splicedBytes = len(decoded) + 1 + remTrailing
				} else {
					splitState.splicedBytes = len(decoded)
				}
			}
			return true
		}
		endOfOpts := false
		optSteps := 0
		for after != "" {
			if optSteps >= maxLinearWrapperStripSteps {
				meta.hitCap = true
				flushChdir()
				return after, meta, true
			}
			optSteps++
			_, opt, optRest, ok := leadingShellTokenMode(after, splitState.active())
			if !ok {
				break
			}
			if !endOfOpts && opt == "--" {
				flushChdir()
				return splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n")), meta, true
			}
			if !endOfOpts && opt == "-" {
				endOfOpts = true
				after = splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
				continue
			}
			if !endOfOpts && strings.HasPrefix(opt, "--") && len(opt) > 2 {
				optName, val, hasEq := strings.Cut(opt[2:], "=")
				isUnset := matchGNUEnvLongOpt(optName, "unset", "u")
				isChdir := matchGNUEnvLongOpt(optName, "chdir", "c")
				if isUnset || isChdir {
					if hasEq {
						if isChdir && val != "" {
							lastChdir = val
						}
						after = splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
						continue
					}
					next := splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
					_, nextVal, nextRest, ok2 := leadingShellTokenMode(next, splitState.active())
					if !ok2 {
						flushChdir()
						restoreSpliced()
						return s, meta, false
					}
					if isChdir && nextVal != "" {
						lastChdir = nextVal
					}
					after = splitState.advance(next, strings.TrimLeft(nextRest, " \t\r\n"))
					continue
				}
				if matchGNUEnvLongOpt(optName, "split-string", "s") {
					meta.usedEnvSplitString = true
					trailing := splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
					payload := val
					if !hasEq {
						_, deobfPayload, payloadRest, ok2 := leadingShellTokenMode(trailing, splitState.active())
						if !ok2 {
							flushChdir()
							restoreSpliced()
							return s, meta, false
						}
						payload = deobfPayload
						trailing = splitState.advance(trailing, strings.TrimLeft(payloadRest, " \t\r\n"))
					}
					if !spliceSplit(payload, trailing) {
						flushChdir()
						return after, meta, true
					}
					continue
				}
				if !hasEq && (matchGNUEnvLongOpt(optName, "ignore-environment", "ignore-e") ||
					matchGNUEnvLongOpt(optName, "null", "n") ||
					matchGNUEnvLongOpt(optName, "debug", "deb") ||
					matchGNUEnvLongOpt(optName, "list-signal-handling", "l")) {
					after = splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
					continue
				}
				if matchGNUEnvLongOpt(optName, "block-signal", "b") ||
					matchGNUEnvLongOpt(optName, "default-signal", "def") ||
					matchGNUEnvLongOpt(optName, "ignore-signal", "ignore-s") {
					after = splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
					continue
				}
				break
			}
			if !endOfOpts && strings.HasPrefix(opt, "-") && len(opt) > 1 {
				chars := opt[1:]
				consumedNext := false
				for j := 0; j < len(chars); j++ {
					ch := chars[j]
					if ch == 'S' {
						meta.usedEnvSplitString = true
						trailing := splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
						payload := chars[j+1:]
						if payload == "" {
							_, deobfPayload, payloadRest, ok2 := leadingShellTokenMode(trailing, splitState.active())
							if !ok2 {
								flushChdir()
								restoreSpliced()
								return s, meta, false
							}
							payload = deobfPayload
							trailing = splitState.advance(trailing, strings.TrimLeft(payloadRest, " \t\r\n"))
						}
						if !spliceSplit(payload, trailing) {
							flushChdir()
							return after, meta, true
						}
						consumedNext = true
						break
					}
					if ch == 'u' || ch == 'C' {
						if j == len(chars)-1 {
							next := splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
							_, nextVal, nextRest, ok2 := leadingShellTokenMode(next, splitState.active())
							if !ok2 {
								flushChdir()
								restoreSpliced()
								return s, meta, false
							}
							if ch == 'C' && nextVal != "" {
								lastChdir = nextVal
							}
							after = splitState.advance(next, strings.TrimLeft(nextRest, " \t\r\n"))
							consumedNext = true
						} else if ch == 'C' {
							lastChdir = chars[j+1:]
						}
						break
					}
				}
				if !consumedNext {
					after = splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
				}
				continue
			}
			if posixEnvAssignPrefixRE.MatchString(after) {
				after = splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
				continue
			}
			break
		}
		flushChdir()
		if (after != "" || meta.usedEnvSplitString) && after != s {
			return after, meta, true
		}
	case "command":
		for after != "" {
			_, opt, optRest, ok := leadingShellTokenMode(after, splitState.active())
			if !ok {
				break
			}
			if opt == "-v" || opt == "-V" {
				restoreSpliced()
				return s, meta, false
			}
			if opt == "--" {
				return splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n")), meta, true
			}
			if opt == "-p" {
				after = splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
				continue
			}
			break
		}
		if after != "" && after != s {
			return after, meta, true
		}
	case "exec":
		for after != "" {
			_, opt, optRest, ok := leadingShellTokenMode(after, splitState.active())
			if !ok {
				break
			}
			if opt == "--" {
				return splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n")), meta, true
			}
			if opt == "-a" {
				next := splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
				_, _, nextRest, ok2 := leadingShellTokenMode(next, splitState.active())
				if !ok2 {
					restoreSpliced()
					return s, meta, false
				}
				after = splitState.advance(next, strings.TrimLeft(nextRest, " \t\r\n"))
				continue
			}
			if opt == "-c" || opt == "-l" || opt == "-cl" || opt == "-lc" {
				after = splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
				continue
			}
			break
		}
		if after != "" && after != s {
			return after, meta, true
		}
	case "nohup":
		if after != "" {
			if _, opt, optRest, ok := leadingShellTokenMode(after, splitState.active()); ok && opt == "--" {
				after = splitState.advance(after, strings.TrimLeft(optRest, " \t\r\n"))
			}
		}
		if after == "" {
			restoreSpliced()
			return s, meta, false
		}
		return after, meta, true
	}
	restoreSpliced()
	return s, meta, false
}

func deobfuscateLeadingDumpVerb(s string) string {
	rawTok, deobf, rest, ok := leadingShellToken(s)
	if !ok {
		return s
	}
	base := shellTokenBase(deobf)
	if base != rawTok && bareDumpVerbTokenRE.MatchString(base) {
		return base + rest
	}
	return s
}

func normalizeShellDumpCommandPrefixWithMeta(cmd string, baseDepth int) (string, wrapperMeta) {
	s := strings.TrimSpace(cmd)
	var meta wrapperMeta
	splitState := envSplitState{steps: baseDepth}
	iter := 0
	for ; s != "" && iter < maxLinearWrapperStripSteps; iter++ {
		prev := s
		if s[0] == '&' && len(s) > 1 && s[1] != '&' {
			s = splitState.advance(s, strings.TrimLeft(s[1:], " \t\r\n"))
		}
		if loc := posixEnvAssignPrefixRE.FindStringIndex(s); loc != nil {
			s = splitState.advance(s, strings.TrimLeft(s[loc[1]:], " \t\r\n"))
		}
		unwrapped, wmeta, changed := stripShellWrapperPrefixWithMeta(s, &splitState)
		if wmeta.hitCap {
			meta.hitCap = true
		}
		if len(wmeta.chdirDirs) > 0 {
			meta.chdirDirs = append(meta.chdirDirs, wmeta.chdirDirs...)
		}
		if wmeta.usedEnvSplitString {
			meta.usedEnvSplitString = true
			meta.decodedPayloads = append(meta.decodedPayloads, wmeta.decodedPayloads...)
		}
		if wmeta.hitCap {
			if changed {
				s = unwrapped
			}
			break
		}
		if changed {
			s = unwrapped
			if s == prev {
				break
			}
			continue
		}
		if wmeta.usedEnvSplitString {
			break
		}
		if m := quotedDumpVerbRE.FindStringSubmatchIndex(s); m != nil {
			verbStart, verbEnd := m[2], m[3]
			quoteEnd := m[3] + 1
			if verbStart < 0 {
				verbStart, verbEnd = m[4], m[5]
				quoteEnd = m[5] + 1
			}
			s = s[verbStart:verbEnd] + s[quoteEnd:]
		}
		s = deobfuscateLeadingDumpVerb(s)
		if s == prev {
			break
		}
		splitState.splicedBytes = 0
	}
	if iter >= maxLinearWrapperStripSteps && s != "" {
		meta.hitCap = true
	}
	meta.envSplitSteps = splitState.steps
	return s, meta
}

func normalizeShellDumpCommandPrefix(cmd string) string {
	s, _ := normalizeShellDumpCommandPrefixWithMeta(cmd, 0)
	return s
}

func decodeNestedQuotedText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	changed := false
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\'' || s[i+1] == '\\') {
			b.WriteByte(s[i+1])
			i++
			changed = true
			continue
		}
		b.WriteByte(s[i])
	}
	if !changed {
		return s
	}
	return b.String()
}

func expandANSICSubstrings(s string) string {
	if !strings.Contains(s, "$'") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '$' && i+1 < len(s) && s[i+1] == '\'' {
			dec, end, closed := decodeANSICQuoted(s, i)
			if closed {
				b.WriteString(dec)
				i = end
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isFallbackDelimiterByte(ch byte) bool {
	switch ch {
	case ' ', '\t', '\r', '\n', '\v', '\f', '"', '\'', ';', '|', '&', '<', '>', '(', ')', '{', '}', '=', ',':
		return true
	default:
		return false
	}
}

func isEnvSplitEscDelim(b byte) bool {
	switch b {
	case '_', 't', 'n', 'r', 'v', 'f', 'c':
		return true
	default:
		return false
	}
}

func expandFallbackTexts(texts []string) []string {
	seenText := make(map[string]bool, len(texts))
	queue := make([]string, 0, len(texts))
	enqueue := func(t string) {
		if t == "" || seenText[t] || len(seenText) >= maxSensitiveFallbackTexts {
			return
		}
		seenText[t] = true
		queue = append(queue, t)
	}
	for _, t := range texts {
		enqueue(t)
	}
	for qi := 0; qi < len(queue); qi++ {
		t := queue[qi]
		if dec := expandANSICSubstrings(t); dec != t {
			enqueue(dec)
		}
		if dec := decodeEnvSplitString(t); dec != t {
			enqueue(dec)
		}
		if dec := decodeNestedQuotedText(t); dec != t {
			enqueue(dec)
		}
	}
	return queue
}

func collectSensitiveFallbackCandidatesFromExpanded(expandedTexts []string) []string {
	seenCand := make(map[string]bool)
	var cands []string
	addCand := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			return
		}
		if strings.HasPrefix(tok, "-") && !strings.ContainsAny(tok, "/\\.") {
			return
		}
		if !seenCand[tok] {
			seenCand[tok] = true
			cands = append(cands, tok)
		}
	}

	for _, t := range expandedTexts {
		start := -1
		for i := 0; i < len(t); {
			if t[i] == '\\' && i+1 < len(t) && isEnvSplitEscDelim(t[i+1]) {
				if start >= 0 {
					addCand(t[start:i])
					start = -1
				}
				i += 2
				continue
			}
			if isFallbackDelimiterByte(t[i]) {
				if start >= 0 {
					addCand(t[start:i])
					start = -1
				}
				i++
				continue
			}
			if start < 0 {
				start = i
			}
			i++
		}
		if start >= 0 {
			addCand(t[start:])
		}

		start = -1
		for i := 0; i < len(t); i++ {
			if isFallbackDelimiterByte(t[i]) {
				if start >= 0 {
					tok := t[start:i]
					addCand(tok)
					if strings.ContainsRune(tok, '\\') {
						addCand(unescapePOSIXBackslash(tok))
					}
					start = -1
				}
				continue
			}
			if start < 0 {
				start = i
			}
		}
		if start >= 0 {
			tok := t[start:]
			addCand(tok)
			if strings.ContainsRune(tok, '\\') {
				addCand(unescapePOSIXBackslash(tok))
			}
		}
	}

	return cands
}

func collectSensitiveFallbackCandidates(texts []string) []string {
	return collectSensitiveFallbackCandidatesFromExpanded(expandFallbackTexts(texts))
}

func sensitiveGuardVerdict(rt *Runtime, sessionID string, confirmScope pathutil.Abs, db *store.DB, absPath pathutil.Abs, displayTarget, reason, trigger string) (shellDumpResult, bool) {
	guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
	if guard == "warn" {
		if db == nil {
			return shellDumpResult{needDBForWarn: true, warnAbs: absPath, warnReason: reason}, true
		}
		confirmKey := store.KeySensitiveReadConfirm(sessionID, confirmScope)
		if prev, ok, _ := store.GetMeta(db.Q, confirmKey); !ok || rt.Now()-prev.Ts > defaultConfirmTTLMs {
			_ = store.SetMeta(db.Q, confirmKey, store.Timed[int]{V: 1, Ts: rt.Now()})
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
				warnReason:    "Command exceeds wrapper/shell inspection depth limit and cannot be verified",
			}
		}
		confirmKey := store.KeySensitiveReadConfirm(sessionID, confirmScope)
		if prev, ok, _ := store.GetMeta(db.Q, confirmKey); !ok || rt.Now()-prev.Ts > defaultConfirmTTLMs {
			_ = store.SetMeta(db.Q, confirmKey, store.Timed[int]{V: 1, Ts: rt.Now()})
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

func checkSensitiveFallback(rt *Runtime, cwdRaw, sessionID string, confirmScope pathutil.Abs, texts []string, trigger string, db *store.DB) shellDumpResult {
	guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
	if guard != "deny" && guard != "warn" {
		return shellDumpResult{}
	}
	expandedTexts := expandFallbackTexts(texts)
	for _, rawCand := range collectSensitiveFallbackCandidatesFromExpanded(expandedTexts) {
		expanded := expandShellDumpPath(rt, rawCand)
		if expanded == "" {
			continue
		}
		for _, absPath := range resolveDumpTargetCandidates(cwdRaw, expanded, "cat") {
			if strings.ContainsAny(rawCand, "*?") {
				if sens, reason := security.DetectSensitiveFile(string(absPath)); sens {
					if res, decided := sensitiveGuardVerdict(rt, sessionID, confirmScope, db, absPath, rawCand, reason, trigger); decided {
						return res
					}
				}
				if matches, gErr := filepath.Glob(string(absPath)); gErr == nil {
					for _, match := range matches {
						if sens, reason := detectSensitiveResolved(match); sens {
							matchAbs := pathutil.Abs(match)
							if mp, mErr := pathutil.Resolve(cwdRaw, match); mErr == nil {
								matchAbs = mp
							}
							if res, decided := sensitiveGuardVerdict(rt, sessionID, confirmScope, db, matchAbs, rawCand, reason, trigger); decided {
								return res
							}
						}
					}
				}
				continue
			}
			if sens, reason := detectSensitiveResolved(string(absPath)); sens {
				if res, decided := sensitiveGuardVerdict(rt, sessionID, confirmScope, db, absPath, expanded, reason, trigger); decided {
					return res
				}
			}
		}
	}
	return shellDumpResult{}
}

func hasBoundedPSFlagLimiter(cmd string) bool {
	for _, m := range psFlagLimiterRE.FindAllStringSubmatch(cmd, -1) {
		if len(m) < 2 {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err == nil && n >= 0 && n <= maxBoundedLimiterLines {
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

func unquoteShellScriptArg(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) < 2 {
		return s
	}
	if strings.HasPrefix(s, "$'") {
		if dec, end, closed := decodeANSICQuoted(s, 0); closed && end == len(s) {
			return dec
		}
	}
	if s[0] == '\'' && s[len(s)-1] == '\'' && scanSingleQuotedEnd(s, 0) == len(s) {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	if s[0] == '"' && s[len(s)-1] == '"' && scanDoubleQuotedEnd(s, 0) == len(s) {
		inner := s[1 : len(s)-1]
		var b strings.Builder
		b.Grow(len(inner))
		for i := 0; i < len(inner); i++ {
			ch := inner[i]
			if ch == '\\' && i+1 < len(inner) && isPOSIXDoubleQuoteEscape(inner[i+1]) {
				if inner[i+1] != '\n' {
					b.WriteByte(inner[i+1])
				}
				i++
				continue
			}
			if ch == '`' && i+1 < len(inner) && (inner[i+1] == '"' || inner[i+1] == '`' || inner[i+1] == '$') {
				b.WriteByte(inner[i+1])
				i++
				continue
			}
			if ch == '"' && i+1 < len(inner) && inner[i+1] == '"' {
				b.WriteByte('"')
				i++
				continue
			}
			b.WriteByte(ch)
		}
		return b.String()
	}
	return s
}

func classifyBraceBlockStart(cmd string, idx int) string {
	if idx < 0 || idx >= len(cmd) || cmd[idx] != '{' {
		return ""
	}
	if idx > 0 && cmd[idx-1] == '@' {
		if idx == 1 {
			return "hashtable"
		}
		prev := cmd[idx-2]
		isIdent := (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '_'
		if !isIdent {
			return "hashtable"
		}
		return ""
	}
	if idx > 0 && cmd[idx-1] == '$' {
		return ""
	}
	if idx == 0 {
		return "scriptblock"
	}
	prev := cmd[idx-1]
	switch prev {
	case ' ', '\t', '\r', '\n', '|', ';', '&', '(', '{', '=', ',', ':', ')', '?', '%':
		return "scriptblock"
	case '.':
		if idx == 1 {
			return "scriptblock"
		}
		p2 := cmd[idx-2]
		if p2 == ' ' || p2 == '\t' || p2 == '\r' || p2 == '\n' || p2 == ';' || p2 == '|' || p2 == '&' || p2 == '(' || p2 == '{' {
			return "scriptblock"
		}
	}
	return ""
}

func parsePowerShellHashtableEntries(inner string) ([]string, bool) {
	if strings.TrimSpace(inner) == "" {
		return nil, true
	}
	rawEntries := splitTopLevelCommandSegments(inner)
	var values []string
	for _, rawEntry := range rawEntries {
		entry := strings.TrimSpace(rawEntry)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		eqIdx := -1
		keyWasQuoted := false
		keyRaw := ""
		switch entry[0] {
		case '\'':
			endQ := scanSingleQuotedEnd(entry, 0)
			if endQ <= 1 || entry[endQ-1] != '\'' {
				return nil, false
			}
			keyWasQuoted = true
			keyRaw = entry[1 : endQ-1]
			rest := entry[endQ:]
			loc := psHashEqRE.FindStringIndex(rest)
			if loc == nil || (loc[1] < len(rest) && rest[loc[1]] == '=') {
				return nil, false
			}
			eqIdx = endQ + loc[1]
		case '"':
			endQ := scanDoubleQuotedEnd(entry, 0)
			if endQ <= 1 || entry[endQ-1] != '"' {
				return nil, false
			}
			keyWasQuoted = true
			keyRaw = entry[1 : endQ-1]
			rest := entry[endQ:]
			loc := psHashEqRE.FindStringIndex(rest)
			if loc == nil || (loc[1] < len(rest) && rest[loc[1]] == '=') {
				return nil, false
			}
			eqIdx = endQ + loc[1]
		default:
			m := psHashBareKeyRE.FindStringSubmatchIndex(entry)
			if m == nil || (m[1] < len(entry) && entry[m[1]] == '=') {
				return nil, false
			}
			keyRaw = entry[m[2]:m[3]]
			eqIdx = m[1]
		}
		rhs := strings.TrimSpace(entry[eqIdx:])
		if rhs == "" {
			return nil, false
		}
		if !keyWasQuoted &&
			psHashDumpVerbRE.MatchString(keyRaw) &&
			!psHashValLeadRE.MatchString(rhs) &&
			!psHashKwLeadRE.MatchString(rhs) &&
			!psHashCmdletLeadRE.MatchString(rhs) {
			return nil, false
		}
		values = append(values, rhs)
	}
	return values, true
}

func extractNestedShellCommands(seg string) []nestedShellCmd {
	nested, _ := extractNestedShellCommandsWithMeta(seg, "", 0)
	return nested
}

func extractNestedShellCommandsWithMeta(seg, downstreamTail string, baseDepth int) ([]nestedShellCmd, wrapperMeta) {
	var nested []nestedShellCmd
	var meta wrapperMeta
	pushNested := func(inner string, ctx shellDumpContext, itemBaseDepth int) {
		trimmed := strings.TrimSpace(inner)
		if trimmed != "" && trimmed != seg && len(trimmed) < len(seg) {
			nested = append(nested, nestedShellCmd{command: trimmed, ctx: ctx, baseDepth: itemBaseDepth})
		}
	}

	if m := cmdExeSlashCRE.FindStringSubmatch(seg); m != nil {
		pushNested(unquoteShellScriptArg(m[1]), shellDumpContext{}, baseDepth)
	}

	shellSeg := seg
	splitState := envSplitState{steps: baseDepth}
	iter := 0
	for ; iter < maxLinearWrapperStripSteps; iter++ {
		trimmedSeg := splitState.advance(shellSeg, strings.TrimLeft(shellSeg, " \t\r\n"))
		if loc := posixEnvAssignPrefixRE.FindStringIndex(trimmedSeg); loc != nil {
			shellSeg = splitState.advance(trimmedSeg, trimmedSeg[loc[1]:])
			continue
		}
		next, wmeta, changed := stripShellWrapperPrefixWithMeta(trimmedSeg, &splitState)
		if wmeta.hitCap {
			meta.hitCap = true
		}
		if len(wmeta.chdirDirs) > 0 {
			meta.chdirDirs = append(meta.chdirDirs, wmeta.chdirDirs...)
		}
		if wmeta.usedEnvSplitString {
			meta.usedEnvSplitString = true
			meta.decodedPayloads = append(meta.decodedPayloads, wmeta.decodedPayloads...)
		}
		if wmeta.hitCap {
			if changed {
				shellSeg = next
			}
			break
		}
		if changed && next != trimmedSeg {
			shellSeg = next
			continue
		}
		break
	}
	if iter >= maxLinearWrapperStripSteps && strings.TrimSpace(shellSeg) != "" {
		meta.hitCap = true
	}
	if m := shellLeadRE.FindStringSubmatchIndex(shellSeg); m != nil {
		shellName := strings.ToLower(shellSeg[m[2]:m[3]])
		isPs := shellName == "powershell" || shellName == "pwsh"
		psValFlags := map[string]bool{
			"-executionpolicy": true, "-ep": true, "-windowstyle": true, "-w": true,
			"-outputformat": true, "-of": true, "-inputformat": true, "-if": true,
		}
		posixValFlags := map[string]bool{
			"-o": true, "+o": true, "-O": true, "+O": true, "--rcfile": true, "--init-file": true,
		}
		pos := m[1]
		for pos < len(shellSeg) {
			for pos < len(shellSeg) && (shellSeg[pos] == ' ' || shellSeg[pos] == '\t' || shellSeg[pos] == '\r' || shellSeg[pos] == '\n') {
				pos++
			}
			if pos >= len(shellSeg) {
				break
			}
			tokStart := pos
			for pos < len(shellSeg) && shellSeg[pos] != ' ' && shellSeg[pos] != '\t' && shellSeg[pos] != '\r' && shellSeg[pos] != '\n' {
				if shellSeg[pos] == '"' {
					pos = scanDoubleQuotedEnd(shellSeg, pos)
				} else if shellSeg[pos] == '$' && pos+1 < len(shellSeg) && shellSeg[pos+1] == '\'' {
					pos = scanANSICQuotedEnd(shellSeg, pos)
				} else if shellSeg[pos] == '\'' {
					pos = scanSingleQuotedEnd(shellSeg, pos)
				} else {
					pos++
				}
			}
			tok := shellSeg[tokStart:pos]
			lowerTok := strings.ToLower(tok)
			if (isPs && (lowerTok == "-command" || lowerTok == "-c")) || (!isPs && isPosixShellCFlag(tok)) {
				cmdTail := strings.TrimLeft(shellSeg[pos:], " \t\r\n")
				if !isPs {
					if _, optAfter, restAfter, okAfter := leadingShellToken(cmdTail); okAfter && optAfter == "--" {
						cmdTail = strings.TrimLeft(restAfter, " \t\r\n")
					}
					if rawCmd, deobfCmd, _, okCmd := leadingShellToken(cmdTail); okCmd && (strings.HasPrefix(rawCmd, "'") || strings.HasPrefix(rawCmd, "\"") || strings.HasPrefix(rawCmd, "$'")) {
						pushNested(deobfCmd, shellDumpContext{}, splitState.steps)
						break
					}
				}
				pushNested(unquoteShellScriptArg(cmdTail), shellDumpContext{}, splitState.steps)
				break
			}
			if (isPs && psValFlags[lowerTok]) || (!isPs && posixValFlags[tok]) {
				for pos < len(shellSeg) && (shellSeg[pos] == ' ' || shellSeg[pos] == '\t') {
					pos++
				}
				for pos < len(shellSeg) && shellSeg[pos] != ' ' && shellSeg[pos] != '\t' && shellSeg[pos] != '\r' && shellSeg[pos] != '\n' {
					if shellSeg[pos] == '"' {
						pos = scanDoubleQuotedEnd(shellSeg, pos)
					} else if shellSeg[pos] == '$' && pos+1 < len(shellSeg) && shellSeg[pos+1] == '\'' {
						pos = scanANSICQuotedEnd(shellSeg, pos)
					} else if shellSeg[pos] == '\'' {
						pos = scanSingleQuotedEnd(shellSeg, pos)
					} else {
						pos++
					}
				}
				continue
			}
			if !strings.HasPrefix(tok, "-") && (isPs || !strings.HasPrefix(tok, "+")) {
				break
			}
		}
	}

	n := len(seg)
	for i := 0; i < n; {
		ch := seg[i]
		if ch == '$' && i+1 < n && seg[i+1] == '\'' {
			i = scanANSICQuotedEnd(seg, i)
			continue
		}
		if ch == '\'' {
			i = scanSingleQuotedEnd(seg, i)
			continue
		}
		if ch == '"' {
			closeIdx := scanDoubleQuotedEnd(seg, i)
			innerEnd := closeIdx
			if closeIdx > i+1 && seg[closeIdx-1] == '"' {
				innerEnd = closeIdx - 1
			}
			for j := i + 1; j < innerEnd; {
				if seg[j] == '\\' && j+1 < innerEnd {
					j += 2
					continue
				}
				if seg[j] == '$' && j+1 < innerEnd && seg[j+1] == '(' {
					if closeParen := findBalancedDelimiterEnd(seg, j+1, '(', ')'); closeParen != -1 && closeParen <= innerEnd {
						pushNested(seg[j+2:closeParen-1], shellDumpContext{}, baseDepth)
						j = closeParen
						continue
					}
				}
				if seg[j] == '`' {
					endTick := j + 1
					for endTick < innerEnd && seg[endTick] != '`' {
						if seg[endTick] == '\\' && endTick+1 < innerEnd {
							endTick += 2
							continue
						}
						endTick++
					}
					if endTick < innerEnd {
						pushNested(seg[j+1:endTick], shellDumpContext{}, baseDepth)
						j = endTick + 1
						continue
					}
					if j+1 < innerEnd {
						j += 2
						continue
					}
				}
				j++
			}
			i = closeIdx
			continue
		}
		if ch == '$' && i+1 < n && seg[i+1] == '(' {
			if closeParen := findBalancedDelimiterEnd(seg, i+1, '(', ')'); closeParen != -1 {
				pushNested(seg[i+2:closeParen-1], shellDumpContext{}, baseDepth)
				i = closeParen
				continue
			}
		}
		if ch == '`' {
			endTick := i + 1
			for endTick < n && seg[endTick] != '`' {
				if seg[endTick] == '\\' && endTick+1 < n {
					endTick += 2
					continue
				}
				endTick++
			}
			if endTick < n {
				pushNested(seg[i+1:endTick], shellDumpContext{}, baseDepth)
				i = endTick + 1
				continue
			}
		}
		if ch == '{' {
			if braceKind := classifyBraceBlockStart(seg, i); braceKind != "" {
				if closeBrace := findBalancedDelimiterEnd(seg, i, '{', '}'); closeBrace != -1 {
					inner := strings.TrimSpace(seg[i+1 : closeBrace-1])
					if inner != "" {
						beforeBrace := seg[:i]
						if braceKind == "hashtable" {
							beforeBrace = seg[:i-1]
						}
						afterBrace := seg[closeBrace:] + downstreamTail
						isScalarOutput := scalarOutputAfterRE.MatchString(afterBrace)
						isOuterLimitedPipe := outerLimitedPipeAfterRE.MatchString(afterBrace) && hasBoundedPipeLimiter(afterBrace)
						isCapturedExpr := isScalarOutput || isOuterLimitedPipe || psBraceCaptureRE.MatchString(beforeBrace)
						braceCtx := shellDumpContext{
							isScalarOutput:     isScalarOutput,
							isOuterLimitedPipe: isOuterLimitedPipe,
							isCapturedExpr:     isCapturedExpr,
						}
						if braceKind == "hashtable" {
							if values, valid := parsePowerShellHashtableEntries(inner); valid {
								for _, rhs := range values {
									pushNested(rhs, braceCtx, baseDepth)
								}
							} else {
								pushNested(inner, braceCtx, baseDepth)
							}
						} else {
							pushNested(inner, braceCtx, baseDepth)
						}
					}
					i = closeBrace
					continue
				}
			}
		}
		if ch == '(' {
			if closeParen := findBalancedDelimiterEnd(seg, i, '(', ')'); closeParen != -1 {
				inner := strings.TrimSpace(seg[i+1 : closeParen-1])
				if inner != "" {
					beforeParen := seg[:i]
					afterParen := seg[closeParen:] + downstreamTail
					isScalarOutput := scalarOutputAfterRE.MatchString(afterParen)
					isOuterLimitedPipe := outerLimitedPipeAfterRE.MatchString(afterParen) && hasBoundedPipeLimiter(afterParen)
					isCapturedExpr := isScalarOutput ||
						isOuterLimitedPipe ||
						psParenCaptureRE.MatchString(beforeParen) ||
						psMethodCallBeforeRE.MatchString(beforeParen) ||
						psMethodOrOpAfterRE.MatchString(afterParen)
					pushNested(inner, shellDumpContext{
						isScalarOutput:     isScalarOutput,
						isOuterLimitedPipe: isOuterLimitedPipe,
						isCapturedExpr:     isCapturedExpr,
					}, baseDepth)
				}
				i = closeParen
				continue
			}
		}
		i++
	}

	meta.envSplitSteps = splitState.steps
	return nested, meta
}

func isPosixShellCFlag(tok string) bool {
	return tok == "-c" || (strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && strings.ContainsRune(tok[1:], 'c'))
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
