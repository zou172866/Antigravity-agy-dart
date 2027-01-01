package clifilter

import (
	"agy-dart/internal/lazyre"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/filters"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

const (
	headCaptureMaxBytes = 4 << 20
	tailCaptureMaxBytes = 64 << 10
	ftsIndexMinBytes    = 2048
	ftsIndexFailBytes   = 1024
	windowsStdioDrain   = 500 * time.Millisecond
)

var ErrMissingCommand = errors.New("agy-dart cli-filter: missing --b64 command")

type Invocation struct {
	Rule     string
	Command  string
	Original string
	Session  identity.SessionID
	Note     string
}

func encodePayload(s string) string {
	return "b:" + base64.RawURLEncoding.EncodeToString([]byte(s))
}

// Missing and malformed payloads both mean absent. Never use a partial decode.
func decodePayload(encoded string) string {
	if encoded == "" {
		return ""
	}
	var b []byte
	var err error
	if raw, ok := strings.CutPrefix(encoded, "b:"); ok {
		b, err = base64.RawURLEncoding.DecodeString(strings.TrimRight(raw, "="))
		if err != nil {
			b, err = base64.URLEncoding.DecodeString(raw)
		}
	} else {
		b, err = base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			b, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded, "="))
		}
	}
	if err != nil {
		return ""
	}
	return string(b)
}

func (i Invocation) Argv(bin string) []string {
	rule := orDefault(i.Rule, "generic")
	args := []string{bin, "cli-filter", "--rule", rule, "--b64", encodePayload(i.Command)}
	if i.Original != "" && i.Original != i.Command {
		args = append(args, "--orig-b64", encodePayload(i.Original))
	}
	if i.Session != "" {
		args = append(args, "--session", encodePayload(string(i.Session)))
	}
	if i.Note != "" {
		args = append(args, "--note", encodePayload(i.Note))
	}
	return args
}

func ParseArgv(args []string) (Invocation, error) {
	var inv Invocation
	var cmdB64, origB64, sessB64, noteB64 string
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--rule":
			inv.Rule = args[i+1]
		case "--b64":
			cmdB64 = args[i+1]
		case "--orig-b64":
			origB64 = args[i+1]
		case "--session":
			sessB64 = args[i+1]
		case "--note":
			noteB64 = args[i+1]
		default:
			continue
		}
		i++
	}

	inv.Command = decodePayload(cmdB64)
	if inv.Command == "" {
		return Invocation{}, ErrMissingCommand
	}
	inv.Original = orDefault(decodePayload(origB64), inv.Command)
	inv.Session = identity.SessionID(decodePayload(sessB64))
	inv.Note = decodePayload(noteB64)
	return inv, nil
}

func IsSelfInvocation(cmd string) bool {
	return filters.IsSelfInvocation(cmd)
}

func Main(args []string, ioStreams proc.Stdio, env config.Env) int {
	if env == nil {
		env = config.OSEnv()
	}
	if ioStreams.Out == nil {
		ioStreams.Out = io.Discard
	}
	if ioStreams.Err == nil {
		ioStreams.Err = io.Discard
	}

	inv, err := ParseArgv(args)
	if err != nil {
		_, _ = io.WriteString(ioStreams.Err, ErrMissingCommand.Error()+"\n")
		return 2
	}

	if inv.Session == "" {
		if cid, ok := env.Lookup("ANTIGRAVITY_CONVERSATION_ID"); ok && strings.TrimSpace(cid) != "" {
			inv.Session = identity.SessionID(strings.TrimSpace(cid))
		} else {
			inv.Session = "default"
		}
	}

	cfg := config.Load(env)

	callerCwd := env.Cwd()
	if callerCwd == "" {
		callerCwd, _ = os.Getwd()
	}
	execCwd := callerCwd
	execCmd := inv.Command
	mergeStderr := false

	if cdDir, inner, hasRedirect, ok := security.UnwrapSafeCompoundCommand(inv.Command); ok {
		execCmd = inner
		mergeStderr = hasRedirect
		if cdDir != "" {
			expanded := pathutil.ExpandHome(cdDir, env.Home())
			if !filepath.IsAbs(expanded) {
				expanded = filepath.Join(execCwd, expanded)
			}
			info, statErr := os.Stat(expanded)
			if statErr != nil {
				msg := fmt.Sprintf("cd: no such file or directory: %s\n", cdDir)
				recordStartupFailure(cfg, env, inv, execCwd, msg)
				if mergeStderr {
					_, _ = io.WriteString(ioStreams.Out, msg)
				} else {
					_, _ = io.WriteString(ioStreams.Err, msg)
				}
				return 1
			}
			if !info.IsDir() {
				msg := fmt.Sprintf("cd: not a directory: %s\n", cdDir)
				recordStartupFailure(cfg, env, inv, execCwd, msg)
				if mergeStderr {
					_, _ = io.WriteString(ioStreams.Out, msg)
				} else {
					_, _ = io.WriteString(ioStreams.Err, msg)
				}
				return 1
			}
			execCwd = expanded
		}
	}

	ctx, lastSig, stopSignals := signalContext(context.Background())
	defer stopSignals()

	res, log, sigCode, runErr := runChild(ctx, execCmd, execCwd, cfg.ExecTimeoutMs, mergeStderr, lastSig)
	if sigCode != 0 {
		return sigCode
	}
	if runErr != nil && res.ExitCode == 0 {
		_, _ = fmt.Fprintf(ioStreams.Err, "agy-dart cli-filter error: %v\n", runErr)
		return 1
	}

	var drainNote, capturePrefix string
	if res.StdoutCut || res.StderrCut {
		drainNote = "output pipe still open after command exit, later output may be missing"
		capturePrefix = "[later output may be missing] "
	} else if log.gap {
		capturePrefix = "[partial output] "
	}

	safeOrig, _ := security.Redact(inv.Original)
	rule := resolveRule(inv.Rule, inv.Command, execCwd, callerCwd, env)

	needFTS := len(log.text) >= ftsIndexMinBytes || (res.ExitCode != 0 && len(log.text) >= ftsIndexFailBytes)
	db, sourceID := indexRawBeforeFilter(cfg, env, inv, safeOrig, execCwd, log.text, needFTS, capturePrefix, drainNote)
	if db != nil {
		defer func() { _ = db.Close() }()
	}

	partial := log.gap || drainNote != ""
	indexFailed := needFTS && sourceID == ""
	var notes []string
	if inv.Note != "" {
		notes = append(notes, inv.Note)
	}
	if drainNote != "" {
		notes = append(notes, drainNote)
	}
	if log.gap {
		notes = append(notes, "capture incomplete; rerun with output to a file for the omitted bytes")
	}
	if indexFailed && !partial {
		notes = append(notes, "output not indexed")
	}
	if log.redactions > 0 {
		notes = append(notes, fmt.Sprintf("redacted %d secret(s)", log.redactions))
	}

	budget := utf8cap.Budget(utf8cap.MaxWireBytes - 1)
	output := filters.ApplyStringWithOptions(rule, log.text, res.ExitCode, budget, filters.FilterOptions{
		Command:       inv.Command,
		SourceID:      sourceID,
		PartialOutput: partial,
		Notes:         notes,
	})
	if output != "" && !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	if len(output) > utf8cap.MaxWireBytes {
		output = utf8cap.Truncate(output, utf8cap.MaxWireBytes-1) + "\n"
	}

	recordTelemetry(db, cfg, env, inv, safeOrig, execCwd, log.text, output, res, sourceID, capturePrefix, partial || indexFailed)

	if output != "" {
		_, _ = io.WriteString(ioStreams.Out, output)
	}
	return res.ExitCode
}

func signalContext(parent context.Context) (context.Context, func() int, func()) {
	ctx, cancel := context.WithCancel(parent)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	var caughtCode atomic.Int64
	done := make(chan struct{})
	go func() {
		select {
		case sig := <-sigCh:
			if sig == syscall.SIGTERM {
				caughtCode.Store(143)
			} else {
				caughtCode.Store(130)
			}
			cancel()
		case <-done:
		}
	}()
	lastSig := func() int { return int(caughtCode.Load()) }
	return ctx, lastSig, func() {
		close(done)
		signal.Stop(sigCh)
		cancel()
	}
}

func runChild(ctx context.Context, cmdStr, cwd string, timeoutMs int, mergeStderr bool, lastSig func() int) (proc.Result, capturedLog, int, error) {
	capture := proc.Capture{
		HeadMax: headCaptureMaxBytes,
		TailMax: tailCaptureMaxBytes,
	}
	var timeout time.Duration
	if timeoutMs > 0 {
		timeout = time.Duration(timeoutMs) * time.Millisecond
	}

	var spec proc.Spec
	var cleanup func()
	var err error
	if runtime.GOOS == "windows" {
		spec, cleanup, err = proc.StagePowerShellScript(cmdStr, nil, "")
		if err != nil {
			return proc.Result{ExitCode: 1}, capturedLog{}, 0, err
		}
		defer cleanup()
		spec.Dir = cwd
		spec.Capture = capture
		spec.Timeout = timeout
		spec.DrainAfterExit = windowsStdioDrain
	} else {
		spec = proc.Spec{
			Path:    "/bin/sh",
			Args:    []string{"-c", cmdStr},
			Dir:     cwd,
			Capture: capture,
			Timeout: timeout,
		}
	}

	var mergedBuf *proc.CaptureBuffer
	var outErrors, errErrors errorSample
	if mergeStderr {
		mergedBuf = proc.NewCaptureBuffer(capture)
		var mergedMu sync.Mutex
		appendMerged := func(p []byte) {
			mergedMu.Lock()
			_, _ = mergedBuf.Write(p)
			outErrors.observe(p)
			mergedMu.Unlock()
		}
		spec.OnStdout = appendMerged
		spec.OnStderr = appendMerged
	} else {
		spec.OnStdout = outErrors.observe
		spec.OnStderr = errErrors.observe
	}

	res, runErr := proc.Run(ctx, spec)
	if ctx.Err() != nil {
		if lastSig != nil {
			if code := lastSig(); code != 0 {
				return res, capturedLog{}, code, runErr
			}
		}
		return res, capturedLog{}, 130, runErr
	}
	if mergedBuf != nil {
		return res, outErrors.render(mergedBuf.Snapshot(), res.StdoutCut || res.StderrCut), 0, runErr
	}
	out := outErrors.render(res.Stdout, res.StdoutCut)
	stderr := errErrors.render(res.Stderr, res.StderrCut)
	out.text = combineStreams(out.text, stderr.text)
	out.redactions += stderr.redactions
	out.gap = out.gap || stderr.gap
	return res, out, 0, runErr
}

func combineStreams(outText, errText string) string {
	if errText == "" {
		return outText
	}
	if outText == "" {
		return errText
	}
	if !strings.HasSuffix(outText, "\n") {
		return outText + "\n" + errText
	}
	return outText + errText
}

func stripTrailingTruncatedLine(text string, truncated bool) string {
	if !truncated || text == "" || strings.HasSuffix(text, "\n") {
		return text
	}
	if idx := strings.LastIndexByte(text, '\n'); idx >= 0 {
		return text[:idx+1]
	}
	return ""
}

func resolveRule(ruleID, cmd, execCwd, callerCwd string, env config.Env) filters.Rule {
	if ruleID == "" {
		return filters.Rule{}
	}
	return filters.ResolveRuleByID(ruleID, cmd, filters.MatchOptions{
		Cwd:         execCwd,
		FallbackCwd: callerCwd,
		Env:         env,
	})
}

var (
	gradleProjectDirRE  = lazyre.New(`(?i)(?:^|\s)(?:-p|--project-dir)(?:=|\s+)(?:"[^"]*"|'[^']*'|\S+)`)
	gradleTestSegmentRE = lazyre.New(`^[a-z0-9_-]*tests?[a-z0-9_-]*$`)
	passPriorityRE      = lazyre.New(`(?i)(?:pass|passed|tests\s+\d+|ok\b|built|compiled|0\s+errors|succeeded|build\s+successful|actionable\s+tasks|done)`)
)

var gradleNonTestTaskPrefixes = []string{
	"compile", "assemble", "bundle", "package", "process", "generate", "merge", "kapt", "ksp",
}

func isGradleTestCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return false
	}
	inner := trimmed
	if _, unwrappedInner, _, ok := security.UnwrapSafeCompoundCommand(trimmed); ok && unwrappedInner != "" {
		inner = unwrappedInner
	}
	args := filters.StripGradleCommandPrefix(inner)
	args = gradleProjectDirRE.ReplaceAllString(args, " ")
	for _, tok := range strings.Fields(args) {
		seg := tok
		if idx := strings.LastIndexByte(tok, ':'); idx >= 0 {
			seg = tok[idx+1:]
		}
		low := strings.ToLower(seg)
		if low == "check" {
			return true
		}
		if !gradleTestSegmentRE.MatchString(low) {
			continue
		}
		blocked := false
		for _, pref := range gradleNonTestTaskPrefixes {
			if strings.HasPrefix(low, pref) {
				blocked = true
				break
			}
		}
		if !blocked {
			return true
		}
	}
	return false
}

func isVerificationRule(ruleID, cmd string) (kind string, ok bool) {
	switch ruleID {
	case "test-runner", "playwright":
		return "test", true
	case "build-lint", "docker-build":
		return "build", true
	case "gradle":
		if isGradleTestCommand(cmd) {
			return "test", true
		}
		return "build", true
	default:
		return "", false
	}
}

func indexRawBeforeFilter(
	cfg config.Snapshot,
	env config.Env,
	inv Invocation,
	safeOrig string,
	cwd string,
	rawCombined string,
	needFTS bool,
	capturePrefix string,
	drainNote string,
) (*store.DB, string) {
	_, needVerify := isVerificationRule(inv.Rule, safeOrig)
	if !needFTS && rawCombined == "" && !needVerify {
		return nil, ""
	}
	rawDB := cfg.EffectiveDBPath(env)
	if rawDB == "" {
		return nil, ""
	}
	dbPath, err := pathutil.Resolve("", rawDB)
	if err != nil {
		return nil, ""
	}
	db, err := store.Open(dbPath, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		return nil, ""
	}
	var sourceID string
	if needFTS {
		label := fmt.Sprintf("cli:%s %s%s", orDefault(inv.Rule, "cmd"), capturePrefix, utf8cap.Truncate(safeOrig, 60))
		content := rawCombined
		if drainNote != "" {
			content = rawCombined + "\n[agy-dart cli-filter: " + drainNote + "]"
		}
		if ref, idxErr := db.IndexContent(store.IndexInput{
			SessionID: inv.Session,
			Worktree:  cwd,
			Agent:     "antigravity",
			Kind:      "tool_output",
			Label:     label,
			Content:   content,
			Dedup:     true,
		}); idxErr == nil {
			sourceID = ref.SourceID
		}
	}
	return db, sourceID
}

func recordStartupFailure(cfg config.Snapshot, env config.Env, inv Invocation, cwd, msg string) {
	safeOrig, _ := security.Redact(inv.Original)
	res := proc.Result{
		ExitCode: 1,
		Stderr:   proc.Captured{Head: []byte(msg)},
	}
	recordTelemetry(nil, cfg, env, inv, safeOrig, cwd, msg, msg, res, "", "", true)
}

func recordTelemetry(
	db *store.DB,
	cfg config.Snapshot,
	env config.Env,
	inv Invocation,
	safeOrig string,
	cwd string,
	rawCombined string,
	filtered string,
	res proc.Result,
	sourceID string,
	capturePrefix string,
	incomplete bool,
) {
	vKind, needVerify := isVerificationRule(inv.Rule, safeOrig)
	if db == nil {
		rawDB := cfg.EffectiveDBPath(env)
		if rawDB == "" {
			return
		}
		dbPath, err := pathutil.Resolve("", rawDB)
		if err != nil {
			return
		}
		opened, err := store.Open(dbPath, store.CreateIfMissing, store.HookProfile)
		if err != nil {
			return
		}
		defer func() { _ = opened.Close() }()
		db = opened
	}

	ec := res.ExitCode
	emittedBytes := int(res.Stdout.TotalBytes + res.Stderr.TotalBytes)
	sandboxBytes := emittedBytes
	if incomplete {
		// A missing middle, cut pipe, or startup error is not a recoverable reduction.
		sandboxBytes = 0
	}
	ev := store.Event{
		SessionID:     inv.Session,
		Worktree:      cwd,
		Agent:         "antigravity",
		Kind:          "cli_filter",
		Tool:          "run_command",
		Key:           orDefault(inv.Rule, "generic"),
		Path:          utf8cap.Truncate(safeOrig, 120),
		OK:            res.ExitCode == 0,
		ExitCode:      &ec,
		Bytes:         emittedBytes,
		Body:          utf8cap.Truncate(filtered, 500),
		SandboxBytes:  sandboxBytes,
		ReturnedBytes: len(filtered),
		SourceID:      sourceID,
	}

	trackRecallWatermark := sourceID != "" && !incomplete
	if !needVerify {
		if trackRecallWatermark {
			_ = db.Update(context.Background(), func(tx *store.Tx) error {
				seq, errEv := tx.RecordEvent(ev)
				if errEv != nil {
					return errEv
				}
				_ = tx.EnsureCLIRecallTrackingSinceSeq(seq)
				return nil
			})
		} else {
			_, _ = db.RecordEvent(ev)
		}
		return
	}
	// A merged write can join an unterminated stdout line to a stderr
	// diagnostic. Keep stream boundaries for verification and discard only
	// unfinished lines from a cut pipe. Retain sampled errors on overflow.
	if res.StdoutCut || res.StderrCut || (!incomplete && res.Stdout.TotalBytes > 0 && res.Stderr.TotalBytes > 0) {
		var noSample errorSample
		out := noSample.render(res.Stdout, res.StdoutCut)
		stderr := noSample.render(res.Stderr, res.StderrCut)
		rawCombined = combineStreams(stripTrailingTruncatedLine(out.text, res.StdoutCut), stripTrailingTruncatedLine(stderr.text, res.StderrCut))
	}
	passed := res.ExitCode == 0
	outcome := "failed"
	if passed {
		outcome = "passed"
	}
	verdictSource := filters.StripANSIAndProgress(rawCombined)
	summary := compactVerdict(verdictSource, res.ExitCode)
	if capturePrefix != "" {
		summary = utf8cap.Truncate(capturePrefix+summary, 200)
	}
	var excerpt string
	if !passed {
		if anchored, ok := filters.CompactFailureWithErrorAnchors(verdictSource, 2000); ok {
			excerpt = anchored
		} else {
			excerpt = utf8cap.Truncate(verdictSource, 1000)
		}
	}
	ver := store.Verification{
		Kind:           vKind,
		Command:        safeOrig,
		RuleID:         inv.Rule,
		ExitCode:       &ec,
		Passed:         &passed,
		Outcome:        outcome,
		TimedOut:       res.TimedOut,
		Summary:        summary,
		FailureExcerpt: excerpt,
		SourceID:       sourceID,
		Worktree:       cwd,
	}
	_ = db.Update(context.Background(), func(tx *store.Tx) error {
		seq, errEv := tx.RecordEvent(ev)
		if errEv == nil && trackRecallWatermark {
			_ = tx.EnsureCLIRecallTrackingSinceSeq(seq)
		}
		_, errVer := tx.RecordVerification(inv.Session, ver)
		if errEv != nil {
			return errEv
		}
		return errVer
	})
}

func compactVerdict(filtered string, exitCode int) string {
	lastClean := ""
	end := len(filtered)
	for end > 0 {
		idx := strings.LastIndexByte(filtered[:end], '\n')
		line := filtered[idx+1 : end]
		if idx < 0 {
			end = 0
		} else {
			end = idx
		}
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "[agy-dart cli-filter:") {
			continue
		}
		if lastClean == "" {
			lastClean = t
		}
		if exitCode != 0 {
			if filters.IsFailureAnchorLine(t, true) {
				return utf8cap.Truncate(t, 200)
			}
		} else if passPriorityRE.MatchString(t) {
			return utf8cap.Truncate(t, 200)
		}
	}
	if lastClean == "" {
		if exitCode == 0 {
			return "passed (exit 0)"
		}
		return fmt.Sprintf("failed (exit %d)", exitCode)
	}
	return utf8cap.Truncate(lastClean, 200)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
