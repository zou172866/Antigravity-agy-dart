package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const (
	DefaultTimeout = 120 * time.Second
	MinTimeout     = 1 * time.Second
	MaxTimeout     = 300 * time.Second
	DefaultMaxCap  = 10 << 20
	maxTailCap     = 32 << 10
)

type Language uint8

const (
	Shell Language = iota
	JavaScript
	NodeJS
	Python
	PowerShell
	Pwsh
	Cmd
)

func (l Language) String() string {
	switch l {
	case Shell:
		return "shell"
	case JavaScript:
		return "javascript"
	case NodeJS:
		return "nodejs"
	case Python:
		return "python"
	case PowerShell:
		return "powershell"
	case Pwsh:
		return "pwsh"
	case Cmd:
		return "cmd"
	default:
		return "shell"
	}
}

func ParseLanguage(raw string) (Language, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "shell", "sh", "bash":
		return Shell, true
	case "javascript", "js":
		return JavaScript, true
	case "nodejs", "node":
		return NodeJS, true
	case "python", "python3", "py":
		return Python, true
	case "powershell":
		return PowerShell, true
	case "pwsh":
		return Pwsh, true
	case "cmd", "bat":
		return Cmd, true
	default:
		return Shell, false
	}
}

func InferLanguageFromFile(filePath string) (Language, bool) {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filePath)))
	switch ext {
	case ".py", ".pyw":
		return Python, true
	case ".js", ".mjs", ".cjs", ".ts", ".mts", ".cts":
		return JavaScript, true
	case ".ps1":
		return PowerShell, true
	case ".bat", ".cmd":
		if runtime.GOOS == "windows" {
			return Cmd, true
		}
		return Shell, true
	case ".sh", ".bash":
		return Shell, true
	default:
		return Shell, false
	}
}

type Job struct {
	Language     Language
	Code         string
	File         string
	Args         []string
	Dir          pathutil.Abs
	Timeout      time.Duration
	MaxBytes     int
	Env          []string
	EnvAllowlist []string
	Stdin        io.Reader
	Archive      *LargeOutputArchive
	Snapshot     *ExecutionSnapshot
	SourceID     string
}

type Output struct {
	OK            bool
	ExitCode      int
	Signal        string
	TimedOut      bool
	Stdout        string
	Stderr        string
	StdoutTail    string
	StderrTail    string
	StdoutBytes   int64
	StderrBytes   int64
	Truncated     bool
	PEMRedactions int
	Elapsed       time.Duration
	SourceID      string
}

type RuntimeInfo struct {
	Available bool   `json:"available"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
}

func ShellExec(ctx context.Context, command string, dir pathutil.Abs, timeout time.Duration) (Output, error) {
	return Run(ctx, Job{
		Language: Shell,
		Code:     command,
		Dir:      dir,
		Timeout:  timeout,
	})
}

func ShellExecWithEnv(ctx context.Context, command string, dir pathutil.Abs, timeout time.Duration, env []string) (Output, error) {
	return Run(ctx, Job{
		Language: Shell,
		Code:     command,
		Dir:      dir,
		Timeout:  timeout,
		Env:      env,
	})
}

func resolveTimeout(t time.Duration) time.Duration {
	if t <= 0 {
		return DefaultTimeout
	}
	if t < MinTimeout {
		return MinTimeout
	}
	if t > MaxTimeout {
		return MaxTimeout
	}
	return t
}

func resolveWorkdir(dir pathutil.Abs) string {
	if dir != "" {
		return string(dir)
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return os.TempDir()
}

func Run(ctx context.Context, j Job) (Output, error) {
	if j.Language == Shell && strings.TrimSpace(j.File) != "" {
		if inferred, ok := InferLanguageFromFile(j.File); ok {
			j.Language = inferred
		}
	}

	timeout := resolveTimeout(j.Timeout)
	maxBytes := j.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxCap
	}
	captureHeadMax := maxBytes
	if j.Archive != nil {
		if rem := j.Archive.Remaining(); rem > int64(captureHeadMax) {
			if rem > DefaultArchiveMaxBytes {
				captureHeadMax = int(DefaultArchiveMaxBytes)
			} else {
				captureHeadMax = int(rem)
			}
		}
	}
	tailMax := maxBytes / 2
	if tailMax > maxTailCap {
		tailMax = maxTailCap
	}
	if tailMax <= 0 {
		tailMax = 1024
	}

	workdir := resolveWorkdir(j.Dir)
	childEnv := j.Env
	if childEnv == nil {
		childEnv = BuildSafeChildEnv(nil, j.EnvAllowlist, nil)
	}

	// Fast paths for inline Windows shell / PowerShell commands:
	// 1. Direct native .exe/.com invocation when no shell syntax is present (zero shell startup).
	// 2. Resident PowerShell worker pool (Microsoft agent-framework-go / go-powershell sentinel framing)
	//    for commands that require PowerShell without custom stdin/positional args.
	if runtime.GOOS == "windows" && strings.TrimSpace(j.File) == "" && j.Stdin == nil && len(j.Args) == 0 &&
		(j.Language == Shell || j.Language == Pwsh || j.Language == PowerShell) {
		if j.Language == Shell {
			if directSpec, ok := tryDirectWindowsExecSpec(j.Code, workdir, childEnv, proc.Capture{HeadMax: captureHeadMax, TailMax: tailMax}, timeout); ok {
				return runSpecWithSnapshot(ctx, directSpec, j, maxBytes)
			}
		}
		preferPwsh := j.Language == Shell || j.Language == Pwsh
		if !leadingParamOrExitHost(j.Code) {
			poolOpts := proc.PowerShellPoolOptions{
				Code:       j.Code,
				Dir:        workdir,
				Env:        childEnv,
				PreferPwsh: preferPwsh,
				Capture:    proc.Capture{HeadMax: captureHeadMax, TailMax: tailMax},
				Timeout:    timeout,
			}
			return runPooledWithSnapshot(ctx, poolOpts, j, maxBytes)
		}
	}

	spec, cleanup, err := buildSpec(j, workdir, childEnv, timeout, captureHeadMax, tailMax)
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil {
		redactedErr, _ := security.Redact(err.Error())
		return Output{
			OK:       false,
			ExitCode: 1,
			Stderr:   redactedErr,
		}, err
	}

	return runSpecWithSnapshot(ctx, spec, j, maxBytes)
}

func runSpecWithSnapshot(ctx context.Context, spec proc.Spec, j Job, maxBytes int) (Output, error) {
	if j.Snapshot != nil {
		outPem := security.NewPEMStreamFilter()
		errPem := security.NewPEMStreamFilter()
		var outMu, errMu sync.Mutex
		spec.OnStdout = func(chunk []byte) {
			outMu.Lock()
			filtered := outPem.Write(chunk)
			outMu.Unlock()
			if len(filtered) > 0 {
				j.Snapshot.Push("stdout", filtered)
			}
		}
		spec.OnStderr = func(chunk []byte) {
			errMu.Lock()
			filtered := errPem.Write(chunk)
			errMu.Unlock()
			if len(filtered) > 0 {
				j.Snapshot.Push("stderr", filtered)
			}
		}
		res, runErr := proc.Run(ctx, spec)
		outMu.Lock()
		if rem := outPem.Flush(); len(rem) > 0 {
			j.Snapshot.Push("stdout", rem)
		}
		outMu.Unlock()
		errMu.Lock()
		if rem := errPem.Flush(); len(rem) > 0 {
			j.Snapshot.Push("stderr", rem)
		}
		errMu.Unlock()
		return finalizeOutput(res, runErr, maxBytes, j.Archive, j.SourceID)
	}

	res, runErr := proc.Run(ctx, spec)
	return finalizeOutput(res, runErr, maxBytes, j.Archive, j.SourceID)
}

func runPooledWithSnapshot(ctx context.Context, opts proc.PowerShellPoolOptions, j Job, maxBytes int) (Output, error) {
	if j.Snapshot != nil {
		outPem := security.NewPEMStreamFilter()
		errPem := security.NewPEMStreamFilter()
		var outMu, errMu sync.Mutex
		opts.OnStdout = func(chunk []byte) {
			outMu.Lock()
			filtered := outPem.Write(chunk)
			outMu.Unlock()
			if len(filtered) > 0 {
				j.Snapshot.Push("stdout", filtered)
			}
		}
		opts.OnStderr = func(chunk []byte) {
			errMu.Lock()
			filtered := errPem.Write(chunk)
			errMu.Unlock()
			if len(filtered) > 0 {
				j.Snapshot.Push("stderr", filtered)
			}
		}
		res, runErr := proc.RunPowerShellPooled(ctx, opts)
		outMu.Lock()
		if rem := outPem.Flush(); len(rem) > 0 {
			j.Snapshot.Push("stdout", rem)
		}
		outMu.Unlock()
		errMu.Lock()
		if rem := errPem.Flush(); len(rem) > 0 {
			j.Snapshot.Push("stderr", rem)
		}
		errMu.Unlock()
		return finalizeOutput(res, runErr, maxBytes, j.Archive, j.SourceID)
	}

	res, runErr := proc.RunPowerShellPooled(ctx, opts)
	return finalizeOutput(res, runErr, maxBytes, j.Archive, j.SourceID)
}

func leadingParamOrExitHost(code string) bool {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)
	return strings.Contains(lower, "[environment]::exit")
}

func tryDirectWindowsExecSpec(command, workdir string, childEnv []string, capture proc.Capture, timeout time.Duration) (proc.Spec, bool) {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return proc.Spec{}, false
	}
	// Any shell/PowerShell/cmd metacharacter, quoting subtlety, pipeline, glob, or env expansion
	// routes to the persistent PowerShell pool instead. Ordinary Windows path backslashes and
	// mid-segment 8.3 short-path tildes (e.g. RUNNER~1) are allowed, while leading tilde home
	// expansion (~, ~/..., =~/...) and \" are rejected so execution semantics cannot diverge.
	if strings.ContainsAny(trimmed, "|&;><`$(){}*?\r\n%'^#@,") || strings.Contains(trimmed, `\"`) {
		return proc.Spec{}, false
	}
	tokens, ok := splitSimpleWindowsTokens(trimmed)
	if !ok || len(tokens) == 0 {
		return proc.Spec{}, false
	}
	for _, tok := range tokens {
		if strings.HasPrefix(tok, "~") || strings.Contains(tok, "=~") {
			return proc.Spec{}, false
		}
	}
	bin := tokens[0]
	// PowerShell cmdlets (Verb-Noun) and common built-ins/aliases must stay in PowerShell.
	if strings.Contains(bin, "-") {
		return proc.Spec{}, false
	}
	// Relative-path executables must resolve against workdir rather than the server's CWD.
	if strings.ContainsAny(bin, `\/`) && !filepath.IsAbs(bin) {
		return proc.Spec{}, false
	}
	switch strings.ToLower(bin) {
	case "echo", "cd", "dir", "ls", "cat", "gc", "type", "set", "exit", "cls", "clear",
		"pwd", "copy", "cp", "move", "mv", "del", "rm", "mkdir", "md", "rmdir", "rd",
		"sleep", "start", "kill", "ps", "env", "which", "where", "true", "false":
		return proc.Spec{}, false
	}
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return proc.Spec{}, false
	}
	ext := strings.ToLower(filepath.Ext(resolved))
	if ext != ".exe" && ext != ".com" {
		return proc.Spec{}, false
	}
	return proc.Spec{
		Path:    resolved,
		Args:    tokens[1:],
		Dir:     workdir,
		Env:     childEnv,
		Capture: capture,
		Timeout: timeout,
	}, true
}

func splitSimpleWindowsTokens(s string) ([]string, bool) {
	var out []string
	var cur strings.Builder
	inQuote := false
	hasToken := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '"' {
			if i > 0 && s[i-1] == '\\' {
				return nil, false
			}
			inQuote = !inQuote
			hasToken = true
			continue
		}
		if !inQuote && (ch == ' ' || ch == '\t') {
			if hasToken {
				out = append(out, cur.String())
				cur.Reset()
				hasToken = false
			}
			continue
		}
		cur.WriteByte(ch)
		hasToken = true
	}
	if inQuote {
		return nil, false
	}
	if hasToken {
		out = append(out, cur.String())
	}
	return out, true
}

func finalizeOutput(res proc.Result, runErr error, maxBytes int, archive *LargeOutputArchive, sourceID string) (Output, error) {
	if sourceID == "" && archive != nil {
		sourceID = fmt.Sprintf("exec-%d", time.Now().UnixNano())
	}
	outFiltered, outRedactions := filterAndSpill(res.Stdout, maxBytes, archive, sourceID, "stdout")
	errFiltered, errRedactions := filterAndSpill(res.Stderr, maxBytes, archive, sourceID, "stderr")

	exitCode := res.ExitCode
	if res.TimedOut {
		exitCode = 124
	} else if runErr != nil && exitCode == 0 {
		exitCode = 1
	}

	stderrText := errFiltered.head
	if runErr != nil && !res.TimedOut && res.ExitCode < 0 && stderrText == "" {
		redacted, _ := security.Redact(runErr.Error())
		stderrText = redacted
	}

	return Output{
		OK:            exitCode == 0 && !res.TimedOut && runErr == nil,
		ExitCode:      exitCode,
		Signal:        res.Signal,
		TimedOut:      res.TimedOut,
		Stdout:        outFiltered.head,
		Stderr:        stderrText,
		StdoutTail:    outFiltered.tail,
		StderrTail:    errFiltered.tail,
		StdoutBytes:   res.Stdout.TotalBytes,
		StderrBytes:   res.Stderr.TotalBytes,
		Truncated:     outFiltered.truncated || errFiltered.truncated,
		PEMRedactions: outRedactions + errRedactions,
		Elapsed:       res.Elapsed,
		SourceID:      sourceID,
	}, runErr
}

type filteredStream struct {
	head      string
	tail      string
	truncated bool
}

func filterAndSpill(c proc.Captured, maxBytes int, archive *LargeOutputArchive, sourceID, streamName string) (filteredStream, int) {
	f := security.NewPEMStreamFilter()
	var buf bytes.Buffer
	const chunkSize = 4096
	for off := 0; off < len(c.Head); off += chunkSize {
		end := off + chunkSize
		if end > len(c.Head) {
			end = len(c.Head)
		}
		buf.Write(f.Write(c.Head[off:end]))
	}
	buf.Write(f.Flush())
	filtered := buf.Bytes()

	if archive != nil && len(filtered) > maxBytes {
		streamKey := sourceID
		if streamName != "stdout" {
			streamKey = sourceID + ":" + streamName
		}
		if st, err := archive.StartStream(streamKey); err == nil {
			_, _ = st.Write(filtered)
			_ = st.Finish()
		}
	}

	truncated := c.Truncated || len(filtered) > maxBytes
	headBytes := filtered
	if len(headBytes) > maxBytes {
		headBytes = headBytes[:maxBytes]
	}
	head := utf8cap.Truncate(string(headBytes), maxBytes)

	var tail string
	if len(c.Tail) > 0 {
		tf := security.NewPEMStreamFilter()
		var tb bytes.Buffer
		tb.Write(tf.Write(c.Tail))
		tb.Write(tf.Flush())
		rawTail := utf8cap.WellFormed(tb.String())
		tail = SafeArchiveTail(rawTail)
		if tail == "" {
			if strings.Contains(strings.TrimRight(rawTail, " \t\r\n"), "\n") {
				tail = ""
			} else {
				tail = RetainedOutputEdges("", rawTail, "")
			}
		}
	}

	return filteredStream{
		head:      head,
		tail:      tail,
		truncated: truncated,
	}, f.RedactedCount()
}

func buildSpec(j Job, workdir string, childEnv []string, timeout time.Duration, headMax, tailMax int) (proc.Spec, func(), error) {
	capture := proc.Capture{HeadMax: headMax, TailMax: tailMax}
	trimmedFile := strings.TrimSpace(j.File)
	scriptPath := trimmedFile
	if trimmedFile != "" && !filepath.IsAbs(trimmedFile) {
		scriptPath = filepath.Join(workdir, trimmedFile)
	}

	switch j.Language {
	case JavaScript, NodeJS:
		nodeBin, err := exec.LookPath("node")
		if err != nil {
			return proc.Spec{}, nil, fmt.Errorf("node runtime not found: %w", err)
		}
		var args []string
		if trimmedFile != "" {
			args = buildNodeFileExecArgs(nodeBin, scriptPath, j.Args)
		} else {
			if IsLikelyESMCode(j.Code) {
				args = append(args, "--input-type=module", "-e", j.Code)
			} else {
				args = append(args, "-e", j.Code)
			}
			if len(j.Args) > 0 {
				args = append(args, "--", "[eval]")
				args = append(args, j.Args...)
			}
		}
		return proc.Spec{
			Path:    nodeBin,
			Args:    args,
			Dir:     workdir,
			Env:     childEnv,
			Stdin:   j.Stdin,
			Capture: capture,
			Timeout: timeout,
		}, nil, nil

	case Python:
		pyBin, err := resolvePythonBinary()
		if err != nil {
			return proc.Spec{}, nil, err
		}
		pyEnv := BuildSafeChildEnv(childEnv, j.EnvAllowlist, map[string]string{
			"PYTHONIOENCODING": "utf-8",
			"PYTHONUTF8":       "1",
		})
		var args []string
		if trimmedFile != "" {
			args = append([]string{scriptPath}, j.Args...)
		} else {
			args = append([]string{"-c", j.Code}, j.Args...)
		}
		return proc.Spec{
			Path:    pyBin,
			Args:    args,
			Dir:     workdir,
			Env:     pyEnv,
			Stdin:   j.Stdin,
			Capture: capture,
			Timeout: timeout,
		}, nil, nil

	case PowerShell, Pwsh:
		preferPwsh := j.Language == Pwsh
		if trimmedFile != "" {
			if runtime.GOOS == "windows" && isBatchExt(scriptPath) {
				return buildCmdBatchSpec(scriptPath, j.Args, workdir, childEnv, j.Stdin, capture, timeout)
			}
			return buildPowerShellFileSpec(scriptPath, j.Args, workdir, childEnv, j.Stdin, capture, timeout, preferPwsh)
		}
		return buildPowerShellInlineSpec(j.Code, j.Args, workdir, childEnv, j.Stdin, capture, timeout, preferPwsh)

	case Cmd:
		if trimmedFile != "" {
			return buildCmdBatchSpec(scriptPath, j.Args, workdir, childEnv, j.Stdin, capture, timeout)
		}
		return buildCmdInlineSpec(j.Code, j.Args, workdir, childEnv, j.Stdin, capture, timeout)

	default:
		if runtime.GOOS == "windows" {
			if trimmedFile != "" {
				if isBatchExt(scriptPath) {
					return buildCmdBatchSpec(scriptPath, j.Args, workdir, childEnv, j.Stdin, capture, timeout)
				}
				return buildPowerShellFileSpec(scriptPath, j.Args, workdir, childEnv, j.Stdin, capture, timeout, true)
			}
			return buildPowerShellInlineSpec(j.Code, j.Args, workdir, childEnv, j.Stdin, capture, timeout, true)
		}
		sh := "/bin/sh"
		for _, kv := range childEnv {
			if strings.HasPrefix(kv, "SHELL=") && len(kv) > 6 {
				cand := kv[6:]
				if isPOSIXCompatibleShell(cand) {
					sh = cand
				}
				break
			}
		}
		var args []string
		if trimmedFile != "" {
			args = append([]string{scriptPath}, j.Args...)
		} else if len(j.Args) > 0 {
			args = append([]string{"-c", j.Code, "--"}, j.Args...)
		} else {
			args = []string{"-c", j.Code}
		}
		return proc.Spec{
			Path:    sh,
			Args:    args,
			Dir:     workdir,
			Env:     childEnv,
			Stdin:   j.Stdin,
			Capture: capture,
			Timeout: timeout,
		}, nil, nil
	}
}

func isPOSIXCompatibleShell(p string) bool {
	switch strings.ToLower(filepath.Base(strings.TrimSpace(p))) {
	case "sh", "dash", "bash", "zsh", "ash", "ksh", "mksh", "yash", "oksh":
		return true
	default:
		return false
	}
}

func isBatchExt(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return ext == ".bat" || ext == ".cmd"
}

func resolvePythonBinary() (string, error) {
	candidates := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		candidates = []string{"python", "python3"}
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", errors.New("python runtime not found")
}

func buildPowerShellInlineSpec(code string, args []string, workdir string, childEnv []string, stdin io.Reader, capture proc.Capture, timeout time.Duration, preferPwsh bool) (proc.Spec, func(), error) {
	spec, cleanup, err := proc.StagePowerShellScriptWithOptions(code, args, "", preferPwsh, childEnv)
	if err != nil {
		return proc.Spec{}, nil, err
	}
	psVars := make(map[string]string)
	for _, kv := range spec.Env {
		if strings.HasPrefix(kv, "__AGY_PS_") {
			if eq := strings.IndexByte(kv, '='); eq > 0 {
				psVars[kv[:eq]] = kv[eq+1:]
			}
		}
	}
	spec.Env = mergeEnv(childEnv, psVars)
	spec.Dir = workdir
	spec.Stdin = stdin
	if stdin != nil {
		filtered := make([]string, 0, len(spec.Args))
		for i := 0; i < len(spec.Args); i++ {
			if spec.Args[i] == "-InputFormat" && i+1 < len(spec.Args) {
				i++
				continue
			}
			filtered = append(filtered, spec.Args[i])
		}
		spec.Args = filtered
	}
	spec.Capture = capture
	spec.Timeout = timeout
	return spec, cleanup, nil
}

func buildPowerShellFileSpec(scriptPath string, args []string, workdir string, childEnv []string, stdin io.Reader, capture proc.Capture, timeout time.Duration, preferPwsh bool) (proc.Spec, func(), error) {
	raw, err := os.ReadFile(scriptPath)
	if err == nil && needsUTF8BomStaging(raw) {
		f, tmpErr := os.CreateTemp("", "agy-dart-psfile-*.ps1")
		if tmpErr == nil {
			tmpPath := f.Name()
			cleanup := func() { _ = os.Remove(tmpPath) }
			_, wErr := f.Write(append([]byte{0xef, 0xbb, 0xbf}, raw...))
			_ = f.Chmod(0o600)
			_ = f.Close()
			if wErr == nil {
				spec, c2, err2 := invokePowerShellFileSpec(tmpPath, args, workdir, childEnv, stdin, capture, timeout, preferPwsh)
				return spec, func() {
					cleanup()
					if c2 != nil {
						c2()
					}
				}, err2
			}
			cleanup()
		}
	}
	return invokePowerShellFileSpec(scriptPath, args, workdir, childEnv, stdin, capture, timeout, preferPwsh)
}

func invokePowerShellFileSpec(targetPath string, args []string, workdir string, childEnv []string, stdin io.Reader, capture proc.Capture, timeout time.Duration, preferPwsh bool) (proc.Spec, func(), error) {
	psBin, err := proc.ResolvePowerShellBinary(preferPwsh, childEnv)
	if err != nil {
		return proc.Spec{}, nil, err
	}
	psVars := map[string]string{"__AGY_PS_FILE": targetPath}
	clearTargets := []string{"Env:__AGY_PS_FILE"}
	psArgItems := make([]string, len(args))
	for i, arg := range args {
		key := fmt.Sprintf("__AGY_PS_ARG_%d", i)
		psVars[key] = arg
		clearTargets = append(clearTargets, "Env:"+key)
		psArgItems[i] = "$env:" + key
	}
	const prelude = "try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch {}; $OutputEncoding = [System.Text.Encoding]::UTF8;"
	wrapper := fmt.Sprintf(
		"%s $__agyFile = $env:__AGY_PS_FILE; $__agyArgs = @(%s); Remove-Item %s -ErrorAction SilentlyContinue; $global:LASTEXITCODE = $null; & $__agyFile @__agyArgs; if ($null -ne $LASTEXITCODE -and $LASTEXITCODE -ne 0) { exit $LASTEXITCODE }; if (-not $?) { exit 1 }",
		prelude,
		strings.Join(psArgItems, ", "),
		strings.Join(clearTargets, ", "),
	)
	psArgs := []string{"-NoLogo", "-NoProfile", "-NonInteractive"}
	if stdin == nil {
		psArgs = append(psArgs, "-InputFormat", "None")
	}
	psArgs = append(psArgs, "-ExecutionPolicy", "Bypass", "-Command", wrapper)
	return proc.Spec{
		Path:    psBin,
		Args:    psArgs,
		Dir:     workdir,
		Env:     mergeEnv(childEnv, psVars),
		Stdin:   stdin,
		Capture: capture,
		Timeout: timeout,
	}, nil, nil
}

func resolvePowerShellBinary() (string, error) {
	return proc.ResolvePowerShellBinary(true, nil)
}

func needsUTF8BomStaging(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	if len(raw) >= 3 && raw[0] == 0xef && raw[1] == 0xbb && raw[2] == 0xbf {
		return false
	}
	if len(raw) >= 2 && ((raw[0] == 0xff && raw[1] == 0xfe) || (raw[0] == 0xfe && raw[1] == 0xff)) {
		return false
	}
	hasNonASCII := false
	for _, b := range raw {
		if b >= 0x80 {
			hasNonASCII = true
			break
		}
	}
	return hasNonASCII && utf8.Valid(raw)
}

func buildCmdBatchSpec(scriptPath string, args []string, workdir string, childEnv []string, stdin io.Reader, capture proc.Capture, timeout time.Duration) (proc.Spec, func(), error) {
	if strings.ContainsAny(scriptPath, "\"\r\n\x00") {
		return proc.Spec{}, nil, errors.New("invalid script path for cmd execution")
	}
	for _, a := range args {
		if strings.ContainsAny(a, "\"\r\n\x00") {
			return proc.Spec{}, nil, errors.New("invalid argument for cmd execution")
		}
	}
	cmdBin, err := resolveCmdBinary()
	if err != nil {
		return proc.Spec{}, nil, err
	}
	cmdVars := map[string]string{"__AGY_CMD_FILE": scriptPath}
	refs := make([]string, 0, len(args)+1)
	refs = append(refs, `"%__AGY_CMD_FILE%"`)
	for i, arg := range args {
		key := fmt.Sprintf("__AGY_CMD_ARG_%d", i)
		cmdVars[key] = arg
		refs = append(refs, fmt.Sprintf(`"%%%s%%"`, key))
	}
	cmdLine := fmt.Sprintf(`"%s"`, strings.Join(refs, " "))
	return proc.Spec{
		Path:            cmdBin,
		Args:            []string{"/d", "/s", "/c", cmdLine},
		Dir:             workdir,
		Env:             mergeEnv(childEnv, cmdVars),
		Stdin:           stdin,
		Capture:         capture,
		Timeout:         timeout,
		WindowsVerbatim: true,
	}, nil, nil
}

func buildCmdInlineSpec(code string, args []string, workdir string, childEnv []string, stdin io.Reader, capture proc.Capture, timeout time.Duration) (proc.Spec, func(), error) {
	if strings.ContainsRune(code, 0) {
		return proc.Spec{}, nil, errors.New("invalid inline cmd script: NUL byte is not allowed")
	}
	for _, a := range args {
		if strings.ContainsAny(a, "\"\r\n\x00") {
			return proc.Spec{}, nil, errors.New("invalid argument for cmd execution")
		}
	}
	cmdBin, err := resolveCmdBinary()
	if err != nil {
		return proc.Spec{}, nil, err
	}
	trimmed := strings.TrimRight(code, "\r\n")
	if len(args) == 0 && !strings.ContainsAny(trimmed, "\r\n") {
		return proc.Spec{
			Path:            cmdBin,
			Args:            []string{"/d", "/s", "/c", fmt.Sprintf(`"%s"`, trimmed)},
			Dir:             workdir,
			Env:             childEnv,
			Stdin:           stdin,
			Capture:         capture,
			Timeout:         timeout,
			WindowsVerbatim: true,
		}, nil, nil
	}

	f, err := os.CreateTemp("", "agy-dart-cmd-*.cmd")
	if err != nil {
		return proc.Spec{}, nil, fmt.Errorf("create temp cmd: %w", err)
	}
	tmpPath := f.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	normalized := strings.ReplaceAll(strings.ReplaceAll(code, "\r\n", "\n"), "\r", "\n")
	normalized = strings.ReplaceAll(normalized, "\n", "\r\n")
	body := "@echo off\r\n"
	if normalized != "" {
		body += normalized + "\r\n"
	}
	if _, err := f.WriteString(body); err != nil {
		_ = f.Close()
		cleanup()
		return proc.Spec{}, nil, err
	}
	_ = f.Chmod(0o600)
	_ = f.Close()
	spec, c2, err := buildCmdBatchSpec(tmpPath, args, workdir, childEnv, stdin, capture, timeout)
	return spec, func() {
		cleanup()
		if c2 != nil {
			c2()
		}
	}, err
}

func resolveCmdBinary() (string, error) {
	if runtime.GOOS == "windows" {
		if p, err := proc.SystemBinary("cmd.exe"); err == nil {
			return p, nil
		}
	}
	return exec.LookPath("cmd.exe")
}

func mergeEnv(base []string, extra map[string]string) []string {
	out := make([]string, len(base), len(base)+len(extra))
	copy(out, base)
	for k, v := range extra {
		out = append(out, k+"="+v)
	}
	return out
}

var (
	nodeVersionMu     sync.Mutex
	nodeVersionCached = make(map[string][2]int)
)

func detectNodeMajorMinor(nodeBin string) (int, int) {
	nodeVersionMu.Lock()
	if v, ok := nodeVersionCached[nodeBin]; ok {
		nodeVersionMu.Unlock()
		return v[0], v[1]
	}
	nodeVersionMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := proc.Run(ctx, proc.Spec{
		Path:    nodeBin,
		Args:    []string{"-v"},
		Capture: proc.Capture{HeadMax: 128, TailMax: 64},
	})
	if err != nil || res.ExitCode != 0 {
		return 0, 0
	}
	ver := strings.TrimPrefix(strings.TrimSpace(res.Stdout.String()), "v")
	parts := strings.Split(ver, ".")
	if len(parts) < 2 {
		return 0, 0
	}
	maj, _ := strconv.Atoi(parts[0])
	min, _ := strconv.Atoi(parts[1])

	nodeVersionMu.Lock()
	nodeVersionCached[nodeBin] = [2]int{maj, min}
	nodeVersionMu.Unlock()
	return maj, min
}

func buildNodeFileExecArgs(nodeBin, scriptPath string, safeArgs []string) []string {
	ext := strings.ToLower(filepath.Ext(scriptPath))
	maj, min := detectNodeMajorMinor(nodeBin)
	var flags []string
	switch ext {
	case ".ts", ".mts", ".cts":
		if (maj == 22 && min >= 6 && min < 18) || (maj == 23 && min < 6) {
			flags = append(flags, "--experimental-strip-types")
		}
	case ".js":
		if maj == 22 && min < 12 {
			flags = append(flags, "--experimental-detect-module")
		}
	}
	args := make([]string, 0, len(flags)+1+len(safeArgs))
	args = append(args, flags...)
	args = append(args, scriptPath)
	args = append(args, safeArgs...)
	return args
}

var esmRegexPrefixKW = map[string]bool{
	"return": true, "case": true, "throw": true, "in": true, "of": true,
	"typeof": true, "void": true, "delete": true, "new": true, "yield": true,
	"await": true, "else": true, "do": true,
}

func IsLikelyESMCode(src string) bool {
	if src == "" {
		return false
	}
	i := 0
	if strings.HasPrefix(src, "\uFEFF") {
		i = len("\uFEFF")
	}
	n := len(src)
	if strings.HasPrefix(src[i:], "#!") {
		nl := strings.IndexByte(src[i:], '\n')
		if nl == -1 {
			return false
		}
		i += nl + 1
	}

	braceDepth := 0
	parenDepth := 0
	var templateReturnDepths []int
	lastSigChar := byte(0)
	lastIdent := ""

	consumeTemplateBody := func() {
		for i < n {
			c := src[i]
			if c == '\\' {
				i += 2
				continue
			}
			if c == '`' {
				i++
				lastSigChar = '`'
				lastIdent = ""
				return
			}
			if c == '$' && i+1 < n && src[i+1] == '{' {
				templateReturnDepths = append(templateReturnDepths, braceDepth)
				braceDepth++
				lastSigChar = '{'
				lastIdent = ""
				i += 2
				return
			}
			i++
		}
		lastSigChar = '`'
		lastIdent = ""
	}

	for i < n {
		ch := src[i]
		if ch <= ' ' {
			i++
			continue
		}
		if ch == '/' && i+1 < n && src[i+1] == '/' {
			nl := strings.IndexByte(src[i+2:], '\n')
			if nl == -1 {
				break
			}
			i += 2 + nl + 1
			continue
		}
		if ch == '/' && i+1 < n && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end == -1 {
				break
			}
			i += 2 + end + 2
			continue
		}
		if ch == '\'' || ch == '"' {
			q := ch
			i++
			for i < n {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == q {
					i++
					break
				}
				i++
			}
			lastSigChar = q
			lastIdent = ""
			continue
		}
		if ch == '`' {
			i++
			consumeTemplateBody()
			continue
		}
		if ch == '/' {
			canStartRegex := lastSigChar == 0 ||
				strings.IndexByte("=(,:![&|?{};~+-*%^<>", lastSigChar) >= 0 ||
				(lastIdent != "" && esmRegexPrefixKW[lastIdent])
			if canStartRegex {
				i++
				inClass := false
				for i < n {
					rc := src[i]
					if rc == '\\' {
						i += 2
						continue
					}
					if rc == '\n' || rc == '\r' {
						break
					}
					if rc == '[' {
						inClass = true
					} else if rc == ']' {
						inClass = false
					} else if !inClass && rc == '/' {
						i++
						for i < n && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z')) {
							i++
						}
						break
					}
					i++
				}
				lastSigChar = '/'
				lastIdent = ""
				continue
			}
		}
		if ch == '{' {
			braceDepth++
			lastSigChar = '{'
			lastIdent = ""
			i++
			continue
		}
		if ch == '}' {
			if braceDepth > 0 {
				braceDepth--
			}
			i++
			if len(templateReturnDepths) > 0 && braceDepth == templateReturnDepths[len(templateReturnDepths)-1] {
				templateReturnDepths = templateReturnDepths[:len(templateReturnDepths)-1]
				consumeTemplateBody()
				continue
			}
			lastSigChar = '}'
			lastIdent = ""
			continue
		}
		if ch == '(' {
			parenDepth++
			lastSigChar = '('
			lastIdent = ""
			i++
			continue
		}
		if ch == ')' {
			if parenDepth > 0 {
				parenDepth--
			}
			lastSigChar = ')'
			lastIdent = ""
			i++
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == '$' {
			start := i
			i++
			for i < n {
				c := src[i]
				if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '$' {
					i++
				} else {
					break
				}
			}
			word := src[start:i]
			beforeChar := byte(0)
			if start > 0 {
				beforeChar = src[start-1]
			}
			if beforeChar != '.' && lastSigChar != '.' {
				if word == "import" {
					k := i
					for k < n && src[k] <= ' ' {
						k++
					}
					if k < n && src[k] == '.' {
						return true
					}
					if braceDepth == 0 && parenDepth == 0 && (k >= n || src[k] != '(') {
						return true
					}
				} else if word == "export" && braceDepth == 0 && parenDepth == 0 {
					return true
				}
			}
			lastSigChar = word[len(word)-1]
			lastIdent = word
			continue
		}
		lastSigChar = ch
		lastIdent = ""
		i++
	}
	return false
}

var (
	runtimeCacheMu   sync.Mutex
	runtimeCachePath string
	runtimeCacheAt   time.Time
	runtimeCacheVal  map[string]RuntimeInfo
)

const runtimeCacheTTL = 60 * time.Second

func cloneRuntimeMap(src map[string]RuntimeInfo) map[string]RuntimeInfo {
	dst := make(map[string]RuntimeInfo, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func DetectRuntimes() map[string]RuntimeInfo {
	pathKey := os.Getenv("PATH")
	now := time.Now()
	runtimeCacheMu.Lock()
	if runtimeCacheVal != nil && runtimeCachePath == pathKey && now.Sub(runtimeCacheAt) < runtimeCacheTTL {
		cached := cloneRuntimeMap(runtimeCacheVal)
		runtimeCacheMu.Unlock()
		return cached
	}
	runtimeCacheMu.Unlock()

	out := make(map[string]RuntimeInfo, 6)
	var outMu sync.Mutex
	set := func(k string, v RuntimeInfo) {
		outMu.Lock()
		out[k] = v
		outMu.Unlock()
	}

	probe := func(bin string, verArgs ...string) RuntimeInfo {
		if bin == "" {
			return RuntimeInfo{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		res, err := proc.Run(ctx, proc.Spec{
			Path:    bin,
			Args:    verArgs,
			Capture: proc.Capture{HeadMax: 512, TailMax: 128},
		})
		if err != nil {
			return RuntimeInfo{Available: true, Path: bin}
		}
		ver := strings.TrimSpace(res.Stdout.String())
		if ver == "" {
			ver = strings.TrimSpace(res.Stderr.String())
		}
		if nl := strings.IndexAny(ver, "\r\n"); nl >= 0 {
			ver = strings.TrimSpace(ver[:nl])
		}
		return RuntimeInfo{Available: true, Path: bin, Version: ver}
	}

	var wg sync.WaitGroup
	runProbe := func(key string, fn func() RuntimeInfo) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			set(key, fn())
		}()
	}

	runProbe("node", func() RuntimeInfo {
		if p, err := exec.LookPath("node"); err == nil {
			return probe(p, "-v")
		}
		return RuntimeInfo{}
	})

	runProbe("python", func() RuntimeInfo {
		if p, err := resolvePythonBinary(); err == nil {
			return probe(p, "--version")
		}
		return RuntimeInfo{}
	})

	runProbe("powershell", func() RuntimeInfo {
		p, err := proc.ResolvePowerShellBinary(true, nil)
		if err != nil {
			return RuntimeInfo{}
		}
		base := strings.ToLower(filepath.Base(p))
		if base == "pwsh" || base == "pwsh.exe" {
			info := probe(p, "--version")
			info.Version = strings.TrimPrefix(info.Version, "PowerShell ")
			return info
		}
		return probe(p, "-NoLogo", "-NoProfile", "-Command", "$PSVersionTable.PSVersion.ToString()")
	})

	runProbe("rg", func() RuntimeInfo {
		if p, err := exec.LookPath("rg"); err == nil {
			return probe(p, "--version")
		}
		return RuntimeInfo{}
	})

	runProbe("git", func() RuntimeInfo {
		if p, err := exec.LookPath("git"); err == nil {
			return probe(p, "--version")
		}
		return RuntimeInfo{}
	})

	if runtime.GOOS == "windows" {
		if p, err := resolveCmdBinary(); err == nil {
			set("cmd", RuntimeInfo{Available: true, Path: p})
		} else {
			set("cmd", RuntimeInfo{})
		}
	} else {
		if p, err := exec.LookPath("sh"); err == nil {
			set("shell", RuntimeInfo{Available: true, Path: p})
		} else {
			set("shell", RuntimeInfo{})
		}
	}

	wg.Wait()

	runtimeCacheMu.Lock()
	runtimeCachePath = pathKey
	runtimeCacheAt = time.Now()
	runtimeCacheVal = cloneRuntimeMap(out)
	runtimeCacheMu.Unlock()

	return out
}
