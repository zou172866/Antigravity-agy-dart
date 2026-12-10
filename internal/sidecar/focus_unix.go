//go:build !windows

package sidecar

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"agy-dart/internal/proc"
)

func focusWindow(ctx context.Context, titleHint string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	hint := strings.TrimSpace(titleHint)
	if hint == "" {
		hint = "Antigravity"
	}

	switch runtime.GOOS {
	case "darwin":
		res, err := proc.Run(ctx, proc.Spec{
			Path:    "osascript",
			Args:    []string{"-e", `tell application "Antigravity" to activate`},
			Timeout: 5 * time.Second,
		})
		if err != nil {
			return fmt.Errorf("osascript activate: %w", err)
		}
		if res.ExitCode != 0 {
			return fmt.Errorf("osascript activate exited %d: %s", res.ExitCode, strings.TrimSpace(res.Stderr.String()))
		}
		return nil

	case "linux":
		if wmctrlPath, err := exec.LookPath("wmctrl"); err == nil {
			res, runErr := proc.Run(ctx, proc.Spec{
				Path:    wmctrlPath,
				Args:    []string{"-a", hint},
				Timeout: 5 * time.Second,
			})
			if runErr != nil {
				return fmt.Errorf("wmctrl focus %q: %w", hint, runErr)
			}
			if res.ExitCode != 0 {
				return fmt.Errorf("wmctrl focus %q exited %d: %s", hint, res.ExitCode, strings.TrimSpace(res.Stderr.String()))
			}
			return nil
		}
		if xdotoolPath, err := exec.LookPath("xdotool"); err == nil {
			res, runErr := proc.Run(ctx, proc.Spec{
				Path:    xdotoolPath,
				Args:    []string{"search", "--name", hint, "windowactivate"},
				Timeout: 5 * time.Second,
			})
			if runErr != nil {
				return fmt.Errorf("xdotool focus %q: %w", hint, runErr)
			}
			if res.ExitCode != 0 {
				return fmt.Errorf("xdotool focus %q exited %d: %s", hint, res.ExitCode, strings.TrimSpace(res.Stderr.String()))
			}
			return nil
		}
		return fmt.Errorf("window focus unsupported on %s", runtime.GOOS)

	default:
		return fmt.Errorf("window focus unsupported on %s", runtime.GOOS)
	}
}
