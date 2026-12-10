//go:build windows

package sidecar

import "testing"

func TestWindowsIslandCommandHidesConsole(t *testing.T) {
	cmd := windowsIslandCommand(`C:\agy-dart.exe`, nil)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&0x08000000 == 0 {
		t.Fatalf("SysProcAttr = %+v, want CREATE_NO_WINDOW", cmd.SysProcAttr)
	}
}
