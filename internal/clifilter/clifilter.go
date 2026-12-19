package clifilter

import (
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
	headCaptureMaxBytes = 2 << 20
	tailCaptureMaxBytes = 64 << 10
	ftsIndexMinBytes    = 2048
	ftsIndexFailBytes   = 1024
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

func decodePayload(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	if strings.HasPrefix(encoded, "b:") {
		raw := strings.TrimPrefix(encoded, "b:")
		b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(raw, "="))
		if err != nil {
			b, err = base64.URLEncoding.DecodeString(raw)
			if err != nil {
				return "", err
			}
		}
		return string(b), nil
	}
	b, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		b, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded, "="))
		if err != nil {
			return "", err
		}
	}
	return string(b), nil
}

func (i Invocation) Argv(bin string) []string {
	rule := i.Rule
	if rule == "" {
		rule = "generic"
	}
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
	start := 0
	if len(args) > 0 && args[0] == "cli-filter" {
		start = 1
	}

	var cmdB64, origB64, sessB64, noteB64 string
	for i := start; i < len(args); i++ {
		if i+1 >= len(args) {
			continue
		}
		switch args[i] {
		case "--rule":
			inv.Rule = args[i+1]
			i++
		case "--b64":
			cmdB64 = args[i+1]
			i++
		case "--orig-b64":
			origB64 = args[i+1]
			i++
		case "--session":
			sessB64 = args[i+1]
			i++
		case "--note":
			noteB64 = args[i+1]
			i++
		}
	}

	var err error
	inv.Command, err = decodePayload(cmdB64)
	if err != nil || inv.Command == "" {
		return Invocation{}, ErrMissingCommand
	}
	if origB64 != "" {
		if orig, decErr := decodePayload(origB64); decErr == nil && orig != "" {
			inv.Original = orig
		}
	}
	if inv.Original == "" {
		inv.Original = inv.Command
	}
	if sessB64 != "" {
		if sess, decErr := decodePayload(sessB64); decErr == nil && sess != "" {
			inv.Session = identity.SessionID(sess)
		}
	}
	if noteB64 != "" {
		if note, decErr := decodePayload(noteB64); decErr == nil {
			inv.Note = note
		}
	}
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

	execCwd := env.Cwd()
	if execCwd == "" {
		execCwd, _ = os.Getwd()
	}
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
				if mergeStderr {
					_, _ = io.WriteString(ioStreams.Out, msg)
				} else {
					_, _ = io.WriteString(ioStreams.Err, msg)
				}
				return 1
			}
			if !info.IsDir() {
				msg := fmt.Sprintf("cd: not a directory: %s\n", cdDir)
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

	ctx, stopSignals := signalContext(context.Background())
	defer stopSignals()

	res, sigCode, runErr := runChild(ctx, execCmd, execCwd, cfg.ExecTimeoutMs)
	if sigCode != 0 {
		return sigCode
	}
	if runErr != nil && res.ExitCode == 0 {
		_, _ = fmt.Fprintf(ioStreams.Err, "agy-dart cli-filter error: %v\n", runErr)
		return 1
	}

	safeOrig, _ := security.Redact(inv.Original)
	safeOut, redOut := redactCaptured(res.Stdout)
	safeErr, redErr := redactCaptured(res.Stderr)

	rawCombined := safeOut
	if mergeStderr {
		if safeErr != "" {
			if rawCombined != "" && !strings.HasSuffix(rawCombined, "\n") {
				rawCombined += "\n"
			}
			rawCombined += safeErr
		}
	} else if safeErr != "" {
		if rawCombined != "" && !strings.HasSuffix(rawCombined, "\n") {
			rawCombined += "\n"
		}
		rawCombined += safeErr
	}
	rawBytes := len(rawCombined)

	rule := resolveRule(inv.Rule, execCwd)
	budget := utf8cap.Budget(utf8cap.MaxWireBytes - 1)
	filtered := filters.Apply(rule, []byte(rawCombined), res.ExitCode, budget)
	if redOut+redErr > 0 && filtered != "" {
		filtered = utf8cap.Truncate(filtered, int(budget))
	}

	recordTelemetry(cfg, inv, safeOrig, execCwd, rawCombined, rawBytes, filtered, res)

	if filtered != "" {
		if !strings.HasSuffix(filtered, "\n") {
			filtered += "\n"
		}
		if len(filtered) > utf8cap.MaxWireBytes {
			filtered = utf8cap.Truncate(filtered, utf8cap.MaxWireBytes-1) + "\n"
		}
		_, _ = io.WriteString(ioStreams.Out, filtered)
	}
	return res.ExitCode
}

func signalContext(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-sigCh:
			cancel()
		case <-done:
		}
	}()
	return ctx, func() {
		close(done)
		signal.Stop(sigCh)
		cancel()
	}
}

func runChild(ctx context.Context, cmdStr, cwd string, timeoutMs int) (proc.Result, int, error) {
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
			return proc.Result{ExitCode: 1}, 0, err
		}
		defer cleanup()
		spec.Dir = cwd
		spec.Capture = capture
		spec.Timeout = timeout
	} else {
		spec = proc.Spec{
			Path:    "/bin/sh",
			Args:    []string{"-c", cmdStr},
			Dir:     cwd,
			Capture: capture,
			Timeout: timeout,
		}
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	res, runErr := proc.Run(ctx, spec)
	select {
	case sig := <-sigCh:
		if sig == syscall.SIGTERM {
			return res, 143, runErr
		}
		return res, 130, runErr
	default:
	}
	if ctx.Err() != nil {
		return res, 130, runErr
	}
	return res, 0, runErr
}

func redactCaptured(c proc.Captured) (string, int) {
	if c.TotalBytes == 0 && len(c.Head) == 0 && len(c.Tail) == 0 {
		return "", 0
	}
	headText, hitsHead := security.Redact(string(c.Head))
	if !c.Truncated {
		return headText, hitsHead
	}
	tailText, hitsTail := security.Redact(string(c.Tail))
	if tailText == "" {
		return headText + "\n[... capture incomplete; trailing window contained no complete line ...]\n", hitsHead + hitsTail
	}
	omitted := c.TotalBytes - int64(len(c.Head)) - int64(len(c.Tail))
	sep := ""
	if headText != "" && !strings.HasSuffix(headText, "\n") {
		sep = "\n"
	}
	marker := fmt.Sprintf("%s[... agy-dart omitted ~%d bytes between captured 2 MiB head and trailing %d B tail (total stream %d B) ...]\n",
		sep, maxInt64(0, omitted), len(c.Tail), c.TotalBytes)
	return headText + marker + tailText, hitsHead + hitsTail
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func resolveRule(ruleID, cwd string) filters.Rule {
	if ruleID == "" {
		return filters.Rule{}
	}
	for _, r := range filters.Builtin() {
		if r.ID == ruleID {
			return r
		}
	}
	if cwd != "" {
		if absCwd, err := pathutil.Resolve("", cwd); err == nil {
			projRules, _ := filters.LoadProject(absCwd)
			for _, r := range projRules {
				if r.ID == ruleID || r.RawID == ruleID {
					return r
				}
			}
		}
	}
	return filters.Rule{ID: ruleID}
}

func isVerificationRule(ruleID string) (kind string, ok bool) {
	switch ruleID {
	case "test-runner", "playwright":
		return "test", true
	case "build-lint", "docker-build":
		return "build", true
	default:
		return "", false
	}
}

func recordTelemetry(
	cfg config.Snapshot,
	inv Invocation,
	safeOrig string,
	cwd string,
	rawCombined string,
	rawBytes int,
	filtered string,
	res proc.Result,
) {
	needFTS := rawBytes >= ftsIndexMinBytes || (res.ExitCode != 0 && rawBytes >= ftsIndexFailBytes)
	needEvent := rawBytes > 0 || filtered != rawCombined
	vKind, needVerify := isVerificationRule(inv.Rule)
	if !needFTS && !needEvent && !needVerify {
		return
	}
	if cfg.DBPath == "" {
		return
	}
	dbPath, err := pathutil.Resolve("", cfg.DBPath)
	if err != nil {
		return
	}
	db, err := store.Open(dbPath, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		return
	}
	defer func() { _ = db.Close() }()

	var sourceID string
	if needFTS {
		label := fmt.Sprintf("cli:%s %s", orDefault(inv.Rule, "cmd"), utf8cap.Truncate(safeOrig, 60))
		if ref, idxErr := db.IndexContent(store.IndexInput{
			SessionID: inv.Session,
			Worktree:  cwd,
			Agent:     "antigravity",
			Kind:      "tool_output",
			Label:     label,
			Content:   rawCombined,
			Dedup:     true,
		}); idxErr == nil {
			sourceID = ref.SourceID
		}
	}

	if needEvent {
		ec := res.ExitCode
		_, _ = db.RecordEvent(store.Event{
			SessionID:     inv.Session,
			Worktree:      cwd,
			Agent:         "antigravity",
			Kind:          "cli_filter",
			Tool:          "run_command",
			Key:           orDefault(inv.Rule, "generic"),
			Path:          utf8cap.Truncate(safeOrig, 120),
			OK:            res.ExitCode == 0,
			ExitCode:      &ec,
			Bytes:         rawBytes,
			Body:          utf8cap.Truncate(filtered, 500),
			SandboxBytes:  rawBytes,
			ReturnedBytes: len(filtered),
			SourceID:      sourceID,
		})
	}

	if needVerify {
		ec := res.ExitCode
		passed := res.ExitCode == 0
		outcome := "failed"
		if passed {
			outcome = "passed"
		}
		summary := compactVerdict(filtered, res.ExitCode)
		var excerpt string
		if !passed {
			if anchored, ok := filters.CompactFailureWithErrorAnchors(rawCombined, 2000); ok {
				excerpt = anchored
			} else {
				excerpt = utf8cap.Truncate(filtered, 1000)
			}
		}
		_, _ = db.RecordVerification(inv.Session, store.Verification{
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
		})
	}
}

func compactVerdict(filtered string, exitCode int) string {
	lines := strings.Split(strings.ReplaceAll(filtered, "\r\n", "\n"), "\n")
	var clean []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "[agy-dart cli-filter:") {
			continue
		}
		clean = append(clean, t)
	}
	if len(clean) == 0 {
		if exitCode == 0 {
			return "passed (exit 0)"
		}
		return fmt.Sprintf("failed (exit %d)", exitCode)
	}
	if exitCode != 0 {
		for i := len(clean) - 1; i >= 0; i-- {
			if filters.IsFailureAnchorLine(clean[i], true) {
				return utf8cap.Truncate(clean[i], 200)
			}
		}
	}
	return utf8cap.Truncate(clean[len(clean)-1], 200)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
