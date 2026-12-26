package proc

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agy-dart/internal/diag"
)

func TestSilenceStderrChildProcess(t *testing.T) {
	if os.Getenv("AGY_DART_TEST_SILENCE_STDERR") == "1" {
		SilenceStderr()
		_, _ = os.Stderr.Write([]byte("direct os.Stderr.Write\n"))
		_, _ = fmt.Fprintln(os.Stderr, "fmt.Fprintln to os.Stderr")
		println("go runtime println to fd 2")
		func() {
			defer func() { _ = recover() }()
			panic("recovered panic test")
		}()
		os.Exit(0)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestSilenceStderrChildProcess$")
	cmd.Env = append(os.Environ(), "AGY_DART_TEST_SILENCE_STDERR=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("child failed: %v (stderr=%q)", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected 0 bytes on parent captured stderr, got %d: %q", stderr.Len(), stderr.String())
	}
}

func TestAliveAndSystemBinary(t *testing.T) {
	if !Alive(os.Getpid()) {
		t.Fatalf("expected current pid %d to be alive", os.Getpid())
	}
	if Alive(-1) || Alive(0) {
		t.Fatal("expected non-positive pids to be not alive")
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		sysCmd, err := SystemBinary("cmd.exe")
		if err != nil {
			t.Fatalf("SystemBinary(cmd.exe): %v", err)
		}
		cmd = exec.Command(sysCmd, "/c", "exit", "0")
	} else {
		sh, err := SystemBinary("sh")
		if err != nil {
			t.Fatalf("SystemBinary(sh): %v", err)
		}
		cmd = exec.Command(sh, "-c", "exit 0")
	}
	if err := cmd.Run(); err != nil {
		t.Fatalf("short child failed: %v", err)
	}
	if Alive(cmd.Process.Pid) {
		t.Fatalf("expected exited pid %d to be dead", cmd.Process.Pid)
	}
}

func TestRunTimeoutKillsProcessTree(t *testing.T) {
	if os.Getenv("AGY_DART_TEST_TREE_PARENT") == "1" {
		pidFile := os.Getenv("AGY_DART_TEST_PID_FILE")
		cmd := exec.Command(os.Args[0], "-test.run=^TestRunTimeoutKillsProcessTree$")
		cmd.Env = append(os.Environ(), "AGY_DART_TEST_TREE_PARENT=0", "AGY_DART_TEST_TREE_GRANDCHILD=1")
		if err := cmd.Start(); err != nil {
			os.Exit(2)
		}
		if err := os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
			os.Exit(3)
		}
		_ = cmd.Wait()
		os.Exit(0)
	}
	if os.Getenv("AGY_DART_TEST_TREE_GRANDCHILD") == "1" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}

	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	ctx := context.Background()
	res, err := Run(ctx, Spec{
		Path:    os.Args[0],
		Args:    []string{"-test.run=^TestRunTimeoutKillsProcessTree$"},
		Env:     append(os.Environ(), "AGY_DART_TEST_TREE_PARENT=1", "AGY_DART_TEST_PID_FILE="+pidFile),
		Timeout: 2 * time.Second,
	})
	if err == nil || !res.TimedOut {
		t.Fatalf("expected TimedOut=true and error, got err=%v timedOut=%v", err, res.TimedOut)
	}

	raw, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("grandchild pid file missing: %v", readErr)
	}
	gcPID, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if convErr != nil {
		t.Fatalf("parse grandchild pid %q: %v", string(raw), convErr)
	}

	deadline := time.Now().Add(2 * time.Second)
	for Alive(gcPID) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if Alive(gcPID) {
		t.Fatalf("grandchild pid %d survived process-tree kill", gcPID)
	}
}

func TestCaptureHeadAndTailRing(t *testing.T) {
	w := newCaptureWriter(Capture{HeadMax: 10, TailMax: 6})
	input := "0123456789abcdefghijklmnopqrstuvwxyz"
	if _, err := w.Write([]byte(input)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got := w.snapshot()
	if !got.Truncated {
		t.Fatal("expected Truncated=true")
	}
	if got.TotalBytes != int64(len(input)) {
		t.Fatalf("TotalBytes = %d, want %d", got.TotalBytes, len(input))
	}
	if string(got.Head) != "0123456789" {
		t.Fatalf("Head = %q, want %q", string(got.Head), "0123456789")
	}
	if string(got.Tail) != "uvwxyz" {
		t.Fatalf("Tail = %q, want %q", string(got.Tail), "uvwxyz")
	}
}

func TestGoRecoverLogsToDiag(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "panic.log")
	l := diag.New(logPath)

	var wg sync.WaitGroup
	wg.Add(1)
	Go(l, func() {
		defer wg.Done()
		panic("boom-in-goroutine")
	})
	wg.Wait()

	var raw []byte
	var err error
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		raw, err = os.ReadFile(logPath)
		if err == nil && strings.Contains(string(raw), "boom-in-goroutine") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("diag log missing panic message (err=%v): %q", err, string(raw))
}

func TestStagePowerShellScript(t *testing.T) {
	if runtime.GOOS != "windows" {
		if _, err := exec.LookPath("pwsh"); err != nil {
			t.Skip("pwsh not installed on non-Windows host")
		}
	}

	scratch := t.TempDir()
	code := `param([string]$First, [string]$Second)
Write-Output ("args=" + $First + "|" + $Second + "|leaked=" + $env:__AGY_PS_ARG_0 + "|" + $env:__AGY_PS_FILE)
`
	spec, cleanup, err := StagePowerShellScript(code, []string{"hello world", "café"}, scratch)
	if err != nil {
		t.Fatalf("StagePowerShellScript: %v", err)
	}
	defer cleanup()

	res, err := Run(context.Background(), spec)
	if err != nil {
		t.Fatalf("Run staged ps1: %v (stderr=%s)", err, res.Stderr.String())
	}
	out := strings.TrimSpace(res.Stdout.String())
	if out != "args=hello world|café|leaked=|" {
		t.Fatalf("unexpected ps1 output: %q", out)
	}
	cleanup()
	entries, err := os.ReadDir(scratch)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected scratch dir clean after cleanup, got %d files", len(entries))
	}
}

func TestRunDrainAfterExitUnblocksInheritedPipes(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows inherited pipe drain test")
	}
	if os.Getenv("AGY_DART_TEST_PIPE_DAEMON") == "1" {
		mode := os.Getenv("AGY_DART_TEST_PIPE_MODE")
		readyFile := os.Getenv("AGY_DART_TEST_PIPE_READY")
		releaseFile := os.Getenv("AGY_DART_TEST_PIPE_RELEASE")
		if mode == "stderr" {
			_, _ = os.Stderr.WriteString("daemon-err\n")
		} else {
			_, _ = os.Stdout.WriteString("daemon-out\n")
		}
		_ = os.WriteFile(readyFile, []byte("1"), 0o600)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(releaseFile); err == nil {
				os.Exit(0)
			}
			time.Sleep(20 * time.Millisecond)
		}
		os.Exit(0)
	}
	if os.Getenv("AGY_DART_TEST_PIPE_PARENT") == "1" {
		mode := os.Getenv("AGY_DART_TEST_PIPE_MODE")
		readyFile := os.Getenv("AGY_DART_TEST_PIPE_READY")
		releaseFile := os.Getenv("AGY_DART_TEST_PIPE_RELEASE")
		devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
		if err != nil {
			os.Exit(2)
		}
		var files []*os.File
		if mode == "stderr" {
			_, _ = os.Stdout.WriteString("fg-stdout\n")
			files = []*os.File{devNull, devNull, os.Stderr}
		} else {
			_, _ = os.Stderr.WriteString("fg-stderr\n")
			files = []*os.File{devNull, os.Stdout, devNull}
		}
		procAttr := &os.ProcAttr{
			Env:   append(os.Environ(), "AGY_DART_TEST_PIPE_DAEMON=1", "AGY_DART_TEST_PIPE_READY="+readyFile, "AGY_DART_TEST_PIPE_RELEASE="+releaseFile),
			Files: files,
		}
		p, err := os.StartProcess(os.Args[0], []string{os.Args[0], "-test.run=^TestRunDrainAfterExitUnblocksInheritedPipes$"}, procAttr)
		if err != nil {
			os.Exit(3)
		}
		_ = p.Release()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, statErr := os.Stat(readyFile); statErr == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if mode == "stderr" {
			os.Exit(7)
		}
		os.Exit(0)
	}

	tmp := t.TempDir()
	readyOut := filepath.Join(tmp, "ready-out")
	relOut := filepath.Join(tmp, "rel-out")
	t.Cleanup(func() { _ = os.WriteFile(relOut, []byte("1"), 0o600) })

	t0 := time.Now()
	resOut, err := Run(context.Background(), Spec{
		Path:           os.Args[0],
		Args:           []string{"-test.run=^TestRunDrainAfterExitUnblocksInheritedPipes$"},
		Env:            append(os.Environ(), "AGY_DART_TEST_PIPE_PARENT=1", "AGY_DART_TEST_PIPE_MODE=stdout", "AGY_DART_TEST_PIPE_READY="+readyOut, "AGY_DART_TEST_PIPE_RELEASE="+relOut),
		Timeout:        5 * time.Second,
		DrainAfterExit: 150 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("stdout drain Run err=%v", err)
	}
	if resOut.ExitCode != 0 || !resOut.StdoutCut || resOut.StderrCut {
		t.Fatalf("unexpected stdout cut result: exit=%d stdoutCut=%v stderrCut=%v", resOut.ExitCode, resOut.StdoutCut, resOut.StderrCut)
	}
	if !strings.Contains(resOut.Stdout.String(), "daemon-out") || !strings.Contains(resOut.Stderr.String(), "fg-stderr") {
		t.Fatalf("missing expected output: stdout=%q stderr=%q", resOut.Stdout.String(), resOut.Stderr.String())
	}
	if time.Since(t0) > 2*time.Second {
		t.Fatalf("stdout drain took too long: %v", time.Since(t0))
	}
	_ = os.WriteFile(relOut, []byte("1"), 0o600)

	readyErr := filepath.Join(tmp, "ready-err")
	relErr := filepath.Join(tmp, "rel-err")
	t.Cleanup(func() { _ = os.WriteFile(relErr, []byte("1"), 0o600) })

	resErr, err := Run(context.Background(), Spec{
		Path:           os.Args[0],
		Args:           []string{"-test.run=^TestRunDrainAfterExitUnblocksInheritedPipes$"},
		Env:            append(os.Environ(), "AGY_DART_TEST_PIPE_PARENT=1", "AGY_DART_TEST_PIPE_MODE=stderr", "AGY_DART_TEST_PIPE_READY="+readyErr, "AGY_DART_TEST_PIPE_RELEASE="+relErr),
		Timeout:        5 * time.Second,
		DrainAfterExit: 150 * time.Millisecond,
	})
	if err == nil || resErr.ExitCode != 7 {
		t.Fatalf("expected exit 7 on stderr mode, got exit=%d err=%v", resErr.ExitCode, err)
	}
	if resErr.StdoutCut || !resErr.StderrCut {
		t.Fatalf("unexpected stderr cut result: stdoutCut=%v stderrCut=%v", resErr.StdoutCut, resErr.StderrCut)
	}
	if !strings.Contains(resErr.Stdout.String(), "fg-stdout") || !strings.Contains(resErr.Stderr.String(), "daemon-err") {
		t.Fatalf("missing expected stderr mode output: stdout=%q stderr=%q", resErr.Stdout.String(), resErr.Stderr.String())
	}
	_ = os.WriteFile(relErr, []byte("1"), 0o600)
}
