//go:build windows

package sidecar

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	swRestore                      = 9
	processQueryLimitedInformation = 0x1000
)

var (
	user32DLL                    = syscall.NewLazyDLL("user32.dll")
	procEnumWindows              = user32DLL.NewProc("EnumWindows")
	procIsWindowVisible          = user32DLL.NewProc("IsWindowVisible")
	procGetWindowTextW           = user32DLL.NewProc("GetWindowTextW")
	procGetWindowTextLengthW     = user32DLL.NewProc("GetWindowTextLengthW")
	procGetWindowThreadProcessId = user32DLL.NewProc("GetWindowThreadProcessId")
	procIsIconic                 = user32DLL.NewProc("IsIconic")
	procShowWindow               = user32DLL.NewProc("ShowWindow")
	procSetForegroundWindow      = user32DLL.NewProc("SetForegroundWindow")

	kernel32DLL                    = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcess                = kernel32DLL.NewProc("OpenProcess")
	procQueryFullProcessImageNameW = kernel32DLL.NewProc("QueryFullProcessImageNameW")
	procCloseHandle                = kernel32DLL.NewProc("CloseHandle")

	enumWindowsMu    sync.Mutex
	activeEnumState  *enumWindowState
	enumWindowsCbPtr = syscall.NewCallback(enumWindowsCallback)
)

type focusCandidate struct {
	hwnd  uintptr
	title string
}

type enumWindowState struct {
	candidates []focusCandidate
}

func enumWindowsCallback(hwnd, _ uintptr) uintptr {
	st := activeEnumState
	if st == nil {
		return 0
	}
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1
	}
	length, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if length == 0 {
		return 1
	}
	bufLen := int(length) + 1
	if bufLen > 1024 {
		bufLen = 1024
	}
	buf := make([]uint16, bufLen)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return 1
	}
	title := syscall.UTF16ToString(buf[:n])
	st.candidates = append(st.candidates, focusCandidate{hwnd: hwnd, title: title})
	return 1
}

func processBaseNameForHWND(hwnd uintptr) string {
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	h, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer procCloseHandle.Call(h)

	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	ok, _, _ := procQueryFullProcessImageNameW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || size == 0 {
		return ""
	}
	full := syscall.UTF16ToString(buf[:size])
	return strings.ToLower(filepath.Base(full))
}

func focusWindow(ctx context.Context, titleHint string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	hint := strings.TrimSpace(titleHint)
	if hint == "" {
		hint = "Antigravity"
	}

	enumWindowsMu.Lock()
	st := &enumWindowState{}
	activeEnumState = st
	_, _, _ = procEnumWindows.Call(enumWindowsCbPtr, 0)
	activeEnumState = nil
	enumWindowsMu.Unlock()

	var best focusCandidate
	bestScore := 0
	for _, c := range st.candidates {
		procBase := processBaseNameForHWND(c.hwnd)
		sc := scoreFocusWindow(c.title, procBase, hint)
		if sc > bestScore {
			bestScore = sc
			best = c
		}
	}

	if bestScore <= 0 || best.hwnd == 0 {
		return fmt.Errorf("no matching window found for %q", hint)
	}
	if iconic, _, _ := procIsIconic.Call(best.hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(best.hwnd, swRestore)
	}
	ok, _, _ := procSetForegroundWindow.Call(best.hwnd)
	if ok == 0 {
		return fmt.Errorf("SetForegroundWindow denied for %q (hwnd=%#x)", best.title, best.hwnd)
	}
	return nil
}
