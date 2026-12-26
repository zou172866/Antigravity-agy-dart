//go:build !windows

package sidecar

import "os/exec"

// hideConsoleWindow is a no-op: only Windows opens a console per process.
func hideConsoleWindow(*exec.Cmd) {}
