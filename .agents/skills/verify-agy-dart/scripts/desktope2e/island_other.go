//go:build !windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

func configureHiddenCmd(_ *exec.Cmd)         {}
func configureDetachedHiddenCmd(_ *exec.Cmd) {}

func hasInteractiveDisplay() bool {
	if runtime.GOOS == "darwin" {
		// On macOS SSH/CI without a WindowServer login session, GUI checks cannot run.
		if os.Getenv("TERM_PROGRAM") != "" || os.Getenv("DISPLAY") != "" {
			return true
		}
		cmd := exec.Command("launchctl", "print", fmt.Sprintf("gui/%d", os.Getuid()))
		return cmd.Run() == nil
	}
	return strings.TrimSpace(os.Getenv("DISPLAY")) != "" || strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
}

func detectMonitors() []MonitorRect {
	return []MonitorRect{
		{
			Name:       "default",
			Primary:    true,
			Left:       0,
			Top:        0,
			Right:      1440,
			Bottom:     900,
			WorkLeft:   0,
			WorkTop:    0,
			WorkRight:  1440,
			WorkBottom: 860,
		},
	}
}

func runIslandE2E(ctx context.Context, opts options, binPath, sidecarURL, sidecarToken, tmpDir string, baseEnv []string, sidecarProc *sidecarProc, cua *cuaClient, targetMon MonitorRect) (*IslandE2EResult, []StepResult) {
	res := &IslandE2EResult{
		DriverUsed: "non-windows-contract",
		Platform:   runtime.GOOS + "/" + runtime.GOARCH,
	}
	var steps []StepResult

	_, stderr, code, _ := runCmd(ctx, binPath, []string{"island"}, tmpDir, baseEnv)
	if code == 2 {
		steps = append(steps, StepResult{Name: "island_unsupported_exit2", Status: "pass", Detail: fmt.Sprintf("exit=2 (%s)", truncateStr(strings.TrimSpace(stderr), 140))})
	} else {
		steps = append(steps, StepResult{Name: "island_unsupported_exit2", Status: "fail", Error: fmt.Sprintf("expected exit=2, got %d (%s)", code, strings.TrimSpace(stderr))})
	}

	if !hasInteractiveDisplay() {
		msg := fmt.Sprintf("no interactive display on %s (DISPLAY/WAYLAND_DISPLAY unset or no macOS gui session); desktop companion window checks are verified-unreachable", runtime.GOOS)
		steps = append(steps, StepResult{Name: "island_companion_window", Status: "verified-unreachable", Detail: msg})
		return res, steps
	}

	if runtime.GOOS == "darwin" {
		status, err := postPopout(sidecarURL, sidecarToken, map[string]any{"action": "status"})
		if err != nil {
			steps = append(steps, StepResult{Name: "macos_popout_status", Status: "fail", Error: err.Error()})
		} else {
			steps = append(steps, StepResult{Name: "macos_popout_status", Status: "pass", Detail: fmt.Sprintf("alwaysOnTopSupported=%v", status["alwaysOnTopSupported"])})
		}
		steps = append(steps, StepResult{Name: "macos_wkwebview_capture", Status: "verified-unreachable", Detail: "macOS Accessibility/Screen Recording TCC grants required for OS-level input/capture"})
		return res, steps
	}

	status, err := postPopout(sidecarURL, sidecarToken, map[string]any{"action": "status"})
	if err != nil {
		steps = append(steps, StepResult{Name: "linux_popout_status", Status: "fail", Error: err.Error()})
	} else {
		steps = append(steps, StepResult{Name: "linux_popout_status", Status: "pass", Detail: fmt.Sprintf("alwaysOnTopSupported=%v", status["alwaysOnTopSupported"])})
	}
	steps = append(steps, StepResult{Name: "linux_native_island", Status: "verified-unreachable", Detail: "native Dynamic Island window is Windows-only; Linux uses browser --app= fallback"})
	return res, steps
}
