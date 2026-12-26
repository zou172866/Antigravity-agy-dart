package proc

import (
	"agy-dart/internal/lazyre"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/diag"
)

const (
	DefaultHeadMax = 2 << 20
	DefaultTailMax = 64 << 10
)

type Stdio struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

func Std() Stdio {
	return Stdio{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}
}

type Capture struct {
	HeadMax int
	TailMax int
}

func (c Capture) withDefaults() Capture {
	if c.HeadMax <= 0 {
		c.HeadMax = DefaultHeadMax
	}
	if c.TailMax <= 0 {
		c.TailMax = DefaultTailMax
	}
	return c
}

type Captured struct {
	Head       []byte
	Tail       []byte
	TotalBytes int64
	Truncated  bool
}

func (c Captured) Bytes() []byte {
	if !c.Truncated {
		return c.Head
	}
	omitted := c.TotalBytes - int64(len(c.Head)) - int64(len(c.Tail))
	if omitted <= 0 {
		out := make([]byte, 0, len(c.Head)+len(c.Tail))
		out = append(out, c.Head...)
		out = append(out, c.Tail...)
		return out
	}
	marker := fmt.Sprintf("\n... [truncated %d bytes] ...\n", omitted)
	out := make([]byte, 0, len(c.Head)+len(marker)+len(c.Tail))
	out = append(out, c.Head...)
	out = append(out, marker...)
	out = append(out, c.Tail...)
	return out
}

func (c Captured) String() string {
	return string(c.Bytes())
}

type captureWriter = CaptureBuffer

type CaptureBuffer struct {
	mu      sync.Mutex
	headMax int
	tailMax int
	head    []byte
	ring    []byte
	ringPos int
	ringLen int
	total   int64
	onWrite func([]byte)
}

func NewCaptureBuffer(c Capture) *CaptureBuffer {
	return newCaptureWriterWithHook(c, nil)
}

func newCaptureWriter(c Capture) *CaptureBuffer {
	return newCaptureWriterWithHook(c, nil)
}

func newCaptureWriterWithHook(c Capture, onWrite func([]byte)) *CaptureBuffer {
	c = c.withDefaults()
	return &CaptureBuffer{
		headMax: c.HeadMax,
		tailMax: c.TailMax,
		onWrite: onWrite,
	}
}

func (w *CaptureBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()

	n := len(p)
	w.total += int64(n)

	rem := p
	if len(w.head) < w.headMax {
		take := w.headMax - len(w.head)
		if take > len(rem) {
			take = len(rem)
		}
		w.head = append(w.head, rem[:take]...)
		rem = rem[take:]
	}

	if len(rem) > 0 && w.tailMax > 0 {
		if w.ring == nil {
			w.ring = make([]byte, w.tailMax)
		}
		if len(rem) >= w.tailMax {
			copy(w.ring, rem[len(rem)-w.tailMax:])
			w.ringPos = 0
			w.ringLen = w.tailMax
		} else {
			for _, b := range rem {
				w.ring[w.ringPos] = b
				w.ringPos = (w.ringPos + 1) % w.tailMax
				if w.ringLen < w.tailMax {
					w.ringLen++
				}
			}
		}
	}
	cb := w.onWrite
	w.mu.Unlock()
	if cb != nil && n > 0 {
		cb(bytes.Clone(p))
	}
	return n, nil
}

func (w *CaptureBuffer) snapshot() Captured {
	return w.Snapshot()
}

func (w *CaptureBuffer) Snapshot() Captured {
	w.mu.Lock()
	defer w.mu.Unlock()

	head := bytes.Clone(w.head)
	var tail []byte
	if w.ringLen > 0 {
		tail = make([]byte, w.ringLen)
		if w.ringLen < w.tailMax {
			copy(tail, w.ring[:w.ringLen])
		} else {
			first := w.tailMax - w.ringPos
			copy(tail, w.ring[w.ringPos:])
			copy(tail[first:], w.ring[:w.ringPos])
		}
	}
	return Captured{
		Head:       head,
		Tail:       tail,
		TotalBytes: w.total,
		Truncated:  w.total > int64(w.headMax),
	}
}

type Spec struct {
	Path            string
	Args            []string
	Dir             string
	Env             []string
	Stdin           io.Reader
	Capture         Capture
	Timeout         time.Duration
	DrainAfterExit  time.Duration
	WindowsVerbatim bool
	OnStdout        func([]byte)
	OnStderr        func([]byte)
}

type Result struct {
	ExitCode  int
	Signal    string
	TimedOut  bool
	StdoutCut bool
	StderrCut bool
	Stdout    Captured
	Stderr    Captured
	Elapsed   time.Duration
}

func Run(ctx context.Context, s Spec) (Result, error) {
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}

	outCap := newCaptureWriterWithHook(s.Capture, s.OnStdout)
	errCap := newCaptureWriterWithHook(s.Capture, s.OnStderr)

	start := time.Now()
	exitCode, timedOut, stdoutCut, stderrCut, err := runCmd(ctx, s, outCap, errCap)
	elapsed := time.Since(start)

	return Result{
		ExitCode:  exitCode,
		Signal:    exitSignalFromErr(err),
		TimedOut:  timedOut,
		StdoutCut: stdoutCut,
		StderrCut: stderrCut,
		Stdout:    outCap.Snapshot(),
		Stderr:    errCap.Snapshot(),
		Elapsed:   elapsed,
	}, err
}

func Go(l *diag.Log, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				l.Printf("goroutine panic: %v", r)
			}
		}()
		fn()
	}()
}

const (
	psUTF8Prelude  = "try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch {}; $OutputEncoding = [System.Text.Encoding]::UTF8;"
	psExitEpilogue = "$__agyOk = $?; if ($null -ne $LASTEXITCODE -and $LASTEXITCODE -ne 0) { exit $LASTEXITCODE }; if (-not $__agyOk) { exit 1 }"
)

var leadingPsParamRe = lazyre.New(`(?is)^\s*(?:<#[\s\S]*?#>|\s|#[^\r\n]*)*param\s*\(`)

func withPsUtf8Prelude(code string) string {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" || leadingPsParamRe.MatchString(code) {
		return code
	}
	return psUTF8Prelude + "\n" + code
}

func StagePowerShellScript(code string, args []string, scratchDir string) (Spec, func(), error) {
	return StagePowerShellScriptWithOptions(code, args, scratchDir, false, nil)
}

func StagePowerShellScriptWithOptions(code string, args []string, scratchDir string, preferPwsh bool, childEnv []string) (Spec, func(), error) {
	psBin, err := ResolvePowerShellBinary(preferPwsh, childEnv)
	if err != nil {
		return Spec{}, nil, err
	}

	if scratchDir == "" {
		scratchDir = os.TempDir()
	}
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		return Spec{}, nil, fmt.Errorf("proc: mkdir scratchDir: %w", err)
	}

	f, err := os.CreateTemp(scratchDir, "agy-dart-ps-*.ps1")
	if err != nil {
		return Spec{}, nil, fmt.Errorf("proc: create temp ps1: %w", err)
	}
	tmpPath := f.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	staged := withPsUtf8Prelude(code)
	if strings.TrimSpace(code) != "" {
		staged += "\n" + psExitEpilogue
	}
	content := "\uFEFF" + staged
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		cleanup()
		return Spec{}, nil, fmt.Errorf("proc: write temp ps1: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		cleanup()
		return Spec{}, nil, fmt.Errorf("proc: chmod temp ps1: %w", err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return Spec{}, nil, fmt.Errorf("proc: close temp ps1: %w", err)
	}

	var env []string
	if childEnv != nil {
		env = append([]string(nil), childEnv...)
	} else {
		env = os.Environ()
	}
	env = append(env, "__AGY_PS_FILE="+tmpPath)
	clearTargets := []string{"Env:__AGY_PS_FILE"}
	psArgItems := make([]string, len(args))
	for i, arg := range args {
		key := fmt.Sprintf("__AGY_PS_ARG_%d", i)
		env = append(env, key+"="+arg)
		clearTargets = append(clearTargets, "Env:"+key)
		psArgItems[i] = "$env:" + key
	}

	wrapper := fmt.Sprintf(
		"%s $__agyFile = $env:__AGY_PS_FILE; $__agyArgs = @(%s); Remove-Item %s -ErrorAction SilentlyContinue; $global:LASTEXITCODE = $null; & $__agyFile @__agyArgs; if ($null -ne $LASTEXITCODE -and $LASTEXITCODE -ne 0) { exit $LASTEXITCODE }; if (-not $?) { exit 1 }",
		psUTF8Prelude,
		strings.Join(psArgItems, ", "),
		strings.Join(clearTargets, ", "),
	)

	return Spec{
		Path: psBin,
		Args: []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-InputFormat", "None", "-ExecutionPolicy", "Bypass", "-Command", wrapper},
		Env:  env,
	}, cleanup, nil
}

func sanitizeWindowsRoot(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, `\\`) || strings.HasPrefix(s, `//`) {
		return ""
	}
	if strings.Contains(s, "..") || strings.ContainsAny(s, ";\"\x00\r\n") {
		return ""
	}
	if len(s) < 3 || !((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) || s[1] != ':' || (s[2] != '\\' && s[2] != '/') {
		return ""
	}
	return strings.ReplaceAll(s, "/", `\`)
}

// ResolveWindowsPwshBinary resolves PowerShell 7 (pwsh.exe) from sanitized
// absolute Program Files roots first, then falls back to sanitized absolute,
// non-CWD PATH directories (immune to CWD and relative-PATH planting).
func ResolveWindowsPwshBinary(env []string, statFn func(string) (os.FileInfo, error)) string {
	if runtime.GOOS != "windows" && statFn == nil {
		return ""
	}
	if statFn == nil {
		statFn = os.Stat
	}
	envMap := make(map[string]string, len(env))
	for _, kv := range env {
		if eq := strings.IndexByte(kv, '='); eq > 0 {
			envMap[kv[:eq]] = kv[eq+1:]
		}
	}
	var roots []string
	pushRoot := func(raw string) {
		clean := sanitizeWindowsRoot(raw)
		if clean == "" {
			return
		}
		for _, existing := range roots {
			if strings.EqualFold(existing, clean) {
				return
			}
		}
		roots = append(roots, clean)
	}
	pushRoot(envMap["ProgramW6432"])
	pushRoot(envMap["PROGRAMW6432"])
	pushRoot(envMap["ProgramFiles"])
	pushRoot(envMap["PROGRAMFILES"])
	pushRoot(os.Getenv("ProgramW6432"))
	pushRoot(os.Getenv("ProgramFiles"))
	pushRoot(`C:\Program Files`)

	for _, root := range roots {
		candidate := strings.TrimRight(root, `\`) + `\PowerShell\7\pwsh.exe`
		if info, err := statFn(candidate); err == nil && info != nil && !info.IsDir() {
			return candidate
		}
	}

	// Fall back to scanning absolute, non-CWD PATH entries so PowerShell 7 installed
	// in a non-default drive/directory (e.g. D:\Program Files\PowerShell\7\7 or Scoop)
	// is discovered without opening CWD or relative-PATH planting hazards.
	var pathVal string
	for _, kv := range env {
		if eq := strings.IndexByte(kv, '='); eq > 0 && strings.EqualFold(kv[:eq], "PATH") {
			pathVal = kv[eq+1:]
			break
		}
	}
	if pathVal == "" && len(env) == 0 {
		pathVal = os.Getenv("PATH")
	}
	if pathVal != "" {
		var cleanCwd string
		if wd, wdErr := os.Getwd(); wdErr == nil {
			cleanCwd = strings.TrimRight(sanitizeWindowsRoot(wd), `\`)
		}
		seenDirs := make(map[string]struct{})
		for _, entry := range filepath.SplitList(pathVal) {
			clean := strings.TrimRight(sanitizeWindowsRoot(entry), `\`)
			if clean == "" {
				continue
			}
			if cleanCwd != "" && strings.EqualFold(clean, cleanCwd) {
				continue
			}
			low := strings.ToLower(clean)
			if _, ok := seenDirs[low]; ok {
				continue
			}
			seenDirs[low] = struct{}{}
			candidate := clean + `\pwsh.exe`
			if info, err := statFn(candidate); err == nil && info != nil && !info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func ResolvePowerShellBinary(preferPwsh bool, env []string) (string, error) {
	if runtime.GOOS == "windows" {
		if preferPwsh {
			if p := ResolveWindowsPwshBinary(env, nil); p != "" {
				return p, nil
			}
		}
		if p, err := SystemBinary(`WindowsPowerShell\v1.0\powershell.exe`); err == nil {
			return p, nil
		}
		return exec.LookPath("powershell.exe")
	}
	return exec.LookPath("pwsh")
}
