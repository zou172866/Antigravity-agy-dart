//go:build !windows

package proc

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"syscall"
)

func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func SystemBinary(name string) (string, error) {
	return exec.LookPath(name)
}

func runCmd(ctx context.Context, s Spec, stdout, stderr io.Writer) (int, bool, error) {
	if err := ctx.Err(); err != nil {
		return -1, errors.Is(err, context.DeadlineExceeded), err
	}

	cmd := exec.Command(s.Path, s.Args...)
	cmd.Dir = s.Dir
	if len(s.Env) > 0 {
		cmd.Env = s.Env
	}
	cmd.Stdin = s.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		return -1, false, err
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		return exitCodeFromErr(err), false, err
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		waitErr := <-done
		code := exitCodeFromErr(waitErr)
		if code == 0 {
			code = 1
		}
		return code, errors.Is(ctx.Err(), context.DeadlineExceeded), ctx.Err()
	}
}

func exitCodeFromErr(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}
