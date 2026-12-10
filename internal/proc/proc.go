package proc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

type captureWriter struct {
	mu      sync.Mutex
	headMax int
	tailMax int
	head    []byte
	ring    []byte
	ringPos int
	ringLen int
	total   int64
}

func newCaptureWriter(c Capture) *captureWriter {
	c = c.withDefaults()
	return &captureWriter{
		headMax: c.HeadMax,
		tailMax: c.TailMax,
	}
}

func (w *captureWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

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
	return n, nil
}

func (w *captureWriter) snapshot() Captured {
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
	WindowsVerbatim bool
}

type Result struct {
	ExitCode int
	Signal   string
	TimedOut bool
	Stdout   Captured
	Stderr   Captured
	Elapsed  time.Duration
}

// Run executes the command described by s, enforcing Timeout / ctx cancellation
// by terminating the entire process tree atomically.
func Run(ctx context.Context, s Spec) (Result, error) {
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}

	outCap := newCaptureWriter(s.Capture)
	errCap := newCaptureWriter(s.Capture)

	start := time.Now()
	exitCode, timedOut, err := runCmd(ctx, s, outCap, errCap)
	elapsed := time.Since(start)

	return Result{
		ExitCode: exitCode,
		Signal:   exitSignalFromErr(err),
		TimedOut: timedOut,
		Stdout:   outCap.snapshot(),
		Stderr:   errCap.snapshot(),
		Elapsed:  elapsed,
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

const psUTF8Prelude = "try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch {}; $OutputEncoding = [System.Text.Encoding]::UTF8;"

var leadingPsParamRe = regexp.MustCompile(`(?is)^\s*(?:<#[\s\S]*?#>|\s|#[^\r\n]*)*param\s*\(`)

func withPsUtf8Prelude(code string) string {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" || leadingPsParamRe.MatchString(code) {
		return code
	}
	return psUTF8Prelude + "\n" + code
}

// StagePowerShellScript writes code to a UTF-8 BOM .ps1 file in scratchDir,
// preserving any leading param(...) prelude, and returns a Spec that passes
// positional args via __AGY_PS_ARG_N environment variables that immediately
// Remove-Item themselves before invoking the script.
func StagePowerShellScript(code string, args []string, scratchDir string) (Spec, func(), error) {
	psBin, err := resolvePowerShellBinary()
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

	content := "\uFEFF" + withPsUtf8Prelude(code)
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

	env := os.Environ()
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

	absPath, err := filepath.Abs(tmpPath)
	if err == nil {
		_ = absPath
	}

	return Spec{
		Path: psBin,
		Args: []string{"-NoProfile", "-NonInteractive", "-InputFormat", "None", "-ExecutionPolicy", "Bypass", "-Command", wrapper},
		Env:  env,
	}, cleanup, nil
}

func resolvePowerShellBinary() (string, error) {
	if runtime.GOOS == "windows" {
		if p, err := SystemBinary("WindowsPowerShell\\v1.0\\powershell.exe"); err == nil {
			return p, nil
		}
		return exec.LookPath("powershell.exe")
	}
	return exec.LookPath("pwsh")
}
