//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	islandWndClassName = "AgyDartDynamicIslandHostWnd"

	createNoWindow      = 0x08000000
	detachedProcess     = 0x00000008
	createNewProcessGrp = 0x00000200

	wsPopup        = 0x80000000
	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080
	wsExNoActivate = 0x08000000
	wsExLayered    = 0x00080000

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoActivate = 0x0010
	swpShowWindow = 0x0040

	wmLButtonDown   = 0x0201
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmCancelMode    = 0x001F
	wmKeyDown       = 0x0100
	wmKeyUp         = 0x0101
	vkEscape        = 0x1B

	srccopy    = 0x00CC0020
	captureblt = 0x40000000
	dibRGB     = 0

	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	processQueryLimitedInfo = 0x1000
	synchronizeAccess       = 0x00100000
	waitObject0             = 0
	waitTimeout             = 0x00000102
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	pEnumDisplayMonitors   = modUser32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfoW       = modUser32.NewProc("GetMonitorInfoW")
	pEnumWindows           = modUser32.NewProc("EnumWindows")
	pFindWindowExW         = modUser32.NewProc("FindWindowExW")
	pGetClassNameW         = modUser32.NewProc("GetClassNameW")
	pGetWindowRect         = modUser32.NewProc("GetWindowRect")
	pGetClientRect         = modUser32.NewProc("GetClientRect")
	pFillRect              = modUser32.NewProc("FillRect")
	pGetWindowLongPtrW     = modUser32.NewProc("GetWindowLongPtrW")
	pGetWindowThreadProcID = modUser32.NewProc("GetWindowThreadProcessId")
	pIsWindowVisible       = modUser32.NewProc("IsWindowVisible")
	pGetForegroundWindow   = modUser32.NewProc("GetForegroundWindow")
	pSetForegroundWindow   = modUser32.NewProc("SetForegroundWindow")
	pPostMessageW          = modUser32.NewProc("PostMessageW")
	pGetDpiForWindow       = modUser32.NewProc("GetDpiForWindow")
	pOpenInputDesktop      = modUser32.NewProc("OpenInputDesktop")
	pCloseDesktop          = modUser32.NewProc("CloseDesktop")
	pGetLastInputInfo      = modUser32.NewProc("GetLastInputInfo")
	pRegisterClassExW      = modUser32.NewProc("RegisterClassExW")
	pCreateWindowExW       = modUser32.NewProc("CreateWindowExW")
	pDestroyWindow         = modUser32.NewProc("DestroyWindow")
	pDefWindowProcW        = modUser32.NewProc("DefWindowProcW")
	pSetWindowPos          = modUser32.NewProc("SetWindowPos")
	pRedrawWindow          = modUser32.NewProc("RedrawWindow")
	pUpdateWindow          = modUser32.NewProc("UpdateWindow")
	pPeekMessageW          = modUser32.NewProc("PeekMessageW")
	pTranslateMessage      = modUser32.NewProc("TranslateMessage")
	pDispatchMessageW      = modUser32.NewProc("DispatchMessageW")
	pGetDC                 = modUser32.NewProc("GetDC")
	pReleaseDC             = modUser32.NewProc("ReleaseDC")
	pOpenClipboard         = modUser32.NewProc("OpenClipboard")
	pCloseClipboard        = modUser32.NewProc("CloseClipboard")
	pEmptyClipboard        = modUser32.NewProc("EmptyClipboard")
	pGetClipboardData      = modUser32.NewProc("GetClipboardData")
	pSetClipboardData      = modUser32.NewProc("SetClipboardData")
	pEnumClipboardFormats  = modUser32.NewProc("EnumClipboardFormats")
	pGetClipboardSeqNo     = modUser32.NewProc("GetClipboardSequenceNumber")

	pCreateCompatibleDC     = modGdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBitmap = modGdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject           = modGdi32.NewProc("SelectObject")
	pDeleteObject           = modGdi32.NewProc("DeleteObject")
	pDeleteDC               = modGdi32.NewProc("DeleteDC")
	pBitBlt                 = modGdi32.NewProc("BitBlt")
	pGetDIBits              = modGdi32.NewProc("GetDIBits")
	pCreateSolidBrush       = modGdi32.NewProc("CreateSolidBrush")

	pGetModuleHandleW      = modKernel32.NewProc("GetModuleHandleW")
	pGetCurrentProcessId   = modKernel32.NewProc("GetCurrentProcessId")
	pProcessIdToSessionId  = modKernel32.NewProc("ProcessIdToSessionId")
	pGetTickCount          = modKernel32.NewProc("GetTickCount")
	pOpenProcess           = modKernel32.NewProc("OpenProcess")
	pCloseHandle           = modKernel32.NewProc("CloseHandle")
	pWaitForSingleObject   = modKernel32.NewProc("WaitForSingleObject")
	pGetExitCodeProcess    = modKernel32.NewProc("GetExitCodeProcess")
	pGlobalAlloc           = modKernel32.NewProc("GlobalAlloc")
	pGlobalFree            = modKernel32.NewProc("GlobalFree")
	pGlobalLock            = modKernel32.NewProc("GlobalLock")
	pGlobalUnlock          = modKernel32.NewProc("GlobalUnlock")
	pSetProcessDpiAwareCtx = modUser32.NewProc("SetProcessDpiAwarenessContext")
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

type monitorInfoExW struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
	SzDevice  [32]uint16
}

type lastInputInfo struct {
	CbSize uint32
	DwTime uint32
}

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	BmiHeader bitmapInfoHeader
	BmiColors [1]uint32
}

var (
	backdropMu              sync.Mutex
	backdropClassRegistered bool
	backdropActiveBrush     uintptr
	backdropClassName       = "AgyDartE2EBackdropWnd"
	backdropWndProcCB       = syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		const wmEraseBkgnd = 0x0014
		if msg == wmEraseBkgnd && backdropActiveBrush != 0 {
			var cr winRect
			if ok, _, _ := pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ok != 0 {
				_, _, _ = pFillRect.Call(wParam, uintptr(unsafe.Pointer(&cr)), backdropActiveBrush)
				return 1
			}
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r
	})

	enumWinMu sync.Mutex
	enumWinFn func(hwnd uintptr) bool
	enumWinCB = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if enumWinFn != nil && !enumWinFn(hwnd) {
			return 0
		}
		return 1
	})

	enumMonMu sync.Mutex
	enumMons  []MonitorRect
	enumMonCB = syscall.NewCallback(func(hMon, _, _, _ uintptr) uintptr {
		var mi monitorInfoExW
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		if r, _, _ := pGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); r != 0 {
			enumMons = append(enumMons, MonitorRect{
				Name:       syscall.UTF16ToString(mi.SzDevice[:]),
				Primary:    (mi.DwFlags & 1) != 0,
				Left:       int(mi.RcMonitor.Left),
				Top:        int(mi.RcMonitor.Top),
				Right:      int(mi.RcMonitor.Right),
				Bottom:     int(mi.RcMonitor.Bottom),
				WorkLeft:   int(mi.RcWork.Left),
				WorkTop:    int(mi.RcWork.Top),
				WorkRight:  int(mi.RcWork.Right),
				WorkBottom: int(mi.RcWork.Bottom),
			})
		}
		return 1
	})
)

func forEachWindow(fn func(hwnd uintptr) bool) {
	enumWinMu.Lock()
	defer enumWinMu.Unlock()
	enumWinFn = fn
	defer func() { enumWinFn = nil }()
	_, _, _ = pEnumWindows.Call(enumWinCB, 0)
}

func init() {
	if pSetProcessDpiAwareCtx.Find() == nil {
		const perMonitorV2 = ^uintptr(3)
		_, _, _ = pSetProcessDpiAwareCtx.Call(perMonitorV2)
	}
}

func configureHiddenCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}

func configureDetachedHiddenCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow | detachedProcess | createNewProcessGrp,
	}
}

func hasInteractiveDisplay() bool {
	pid, _, _ := pGetCurrentProcessId.Call()
	var sessID uint32
	r, _, _ := pProcessIdToSessionId.Call(pid, uintptr(unsafe.Pointer(&sessID)))
	if r != 0 && sessID == 0 {
		return false // Windows Session 0 service isolation
	}
	desk, _, _ := pOpenInputDesktop.Call(0, 0, 0x0001)
	if desk == 0 {
		return false
	}
	_, _, _ = pCloseDesktop.Call(desk)
	return true
}

func detectMonitors() []MonitorRect {
	enumMonMu.Lock()
	enumMons = nil
	_, _, _ = pEnumDisplayMonitors.Call(0, 0, enumMonCB, 0)
	mons := append([]MonitorRect(nil), enumMons...)
	enumMons = nil
	enumMonMu.Unlock()
	if len(mons) == 0 {
		return []MonitorRect{{Name: "primary-fallback", Primary: true, Right: 1280, Bottom: 800, WorkRight: 1280, WorkBottom: 760}}
	}
	return mons
}

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func getWindowClass(hwnd uintptr) string {
	var buf [128]uint16
	n, _, _ := pGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func getWindowPID(hwnd uintptr) uint32 {
	var pid uint32
	_, _, _ = pGetWindowThreadProcID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func getWindowRectWin(hwnd uintptr) (winRect, bool) {
	var rc winRect
	r, _, _ := pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	return rc, r != 0
}

func findIslandHWNDByMutexOrPID(exclude map[uintptr]bool) uintptr {
	var found uintptr
	forEachWindow(func(hwnd uintptr) bool {
		if exclude[hwnd] {
			return true
		}
		if getWindowClass(hwnd) == islandWndClassName {
			found = hwnd
			return false
		}
		return true
	})
	return found
}

func snapshotExistingIslandHWNDs() map[uintptr]bool {
	m := map[uintptr]bool{}
	forEachWindow(func(hwnd uintptr) bool {
		if getWindowClass(hwnd) == islandWndClassName {
			m[hwnd] = true
		}
		return true
	})
	return m
}

func findVisibleMenuHWND(pid uint32) uintptr {
	var found uintptr
	forEachWindow(func(hwnd uintptr) bool {
		if pid != 0 && getWindowPID(hwnd) != pid {
			return true
		}
		if v, _, _ := pIsWindowVisible.Call(hwnd); v == 0 {
			return true
		}
		if getWindowClass(hwnd) == "#32768" {
			found = hwnd
			return false
		}
		return true
	})
	return found
}

func hasConsoleWindowForPID(pid uint32) bool {
	if pid == 0 {
		return false
	}
	found := false
	forEachWindow(func(hwnd uintptr) bool {
		if getWindowPID(hwnd) != pid {
			return true
		}
		if v, _, _ := pIsWindowVisible.Call(hwnd); v == 0 {
			return true
		}
		if getWindowClass(hwnd) == "ConsoleWindowClass" {
			found = true
			return false
		}
		return true
	})
	return found
}

func waitForUserIdle(minIdle time.Duration, maxWait time.Duration) (bool, uint32) {
	deadline := time.Now().Add(maxWait)
	for {
		var lii lastInputInfo
		lii.CbSize = uint32(unsafe.Sizeof(lii))
		r, _, _ := pGetLastInputInfo.Call(uintptr(unsafe.Pointer(&lii)))
		if r == 0 {
			return true, 0
		}
		tick, _, _ := pGetTickCount.Call()
		idleMs := uint32(tick) - lii.DwTime
		if time.Duration(idleMs)*time.Millisecond >= minIdle {
			return true, idleMs
		}
		if time.Now().After(deadline) {
			return false, idleMs
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func captureWithNeutralBackdrop(targetHwnd uintptr, pad int, bg color.RGBA, outPath string) (winRect, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	rc, ok := getWindowRectWin(targetHwnd)
	if !ok {
		return rc, fmt.Errorf("GetWindowRect failed")
	}
	bx := int(rc.Left) - pad
	by := int(rc.Top) - pad
	bw := int(rc.Right-rc.Left) + pad*2
	bh := int(rc.Bottom-rc.Top) + pad*2
	if bw <= 0 || bh <= 0 {
		return rc, fmt.Errorf("empty target window rect %+v", rc)
	}

	backdropMu.Lock()
	defer backdropMu.Unlock()

	hinst, _, _ := pGetModuleHandleW.Call(0)
	if !backdropClassRegistered {
		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   backdropWndProcCB,
			HInstance:     hinst,
			HbrBackground: 0,
			LpszClassName: utf16Ptr(backdropClassName),
		}
		_, _, _ = pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		backdropClassRegistered = true
	}
	brushColor := uintptr(bg.R) | uintptr(bg.G)<<8 | uintptr(bg.B)<<16
	brush, _, _ := pCreateSolidBrush.Call(brushColor)
	backdropActiveBrush = brush
	defer func() {
		backdropActiveBrush = 0
		if brush != 0 {
			_, _, _ = pDeleteObject.Call(brush)
		}
	}()

	backdrop, _, _ := pCreateWindowExW.Call(
		wsExToolWindow|wsExNoActivate|wsExTopmost,
		uintptr(unsafe.Pointer(utf16Ptr(backdropClassName))),
		0,
		wsPopup,
		uintptr(bx), uintptr(by), uintptr(bw), uintptr(bh),
		0, 0, hinst, 0,
	)
	if backdrop != 0 {
		defer pDestroyWindow.Call(backdrop)
		const hwndTopmost = ^uintptr(0)
		// Place backdrop topmost first, then explicitly stack directly behind targetHwnd
		// and pump paint messages so the solid neutral fill actually draws before BitBlt.
		_, _, _ = pSetWindowPos.Call(backdrop, hwndTopmost, uintptr(bx), uintptr(by), uintptr(bw), uintptr(bh), swpNoActivate|swpShowWindow)
		_, _, _ = pSetWindowPos.Call(targetHwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		_, _, _ = pSetWindowPos.Call(backdrop, targetHwnd, uintptr(bx), uintptr(by), uintptr(bw), uintptr(bh), swpNoActivate|swpShowWindow)
		_, _, _ = pRedrawWindow.Call(backdrop, 0, 0, 0x0001|0x0004|0x0100)
		_, _, _ = pUpdateWindow.Call(backdrop)
		var msg struct {
			HWnd   uintptr
			Msg    uint32
			WParam uintptr
			LParam uintptr
			Time   uint32
			PtX    int32
			PtY    int32
		}
		for i := 0; i < 16; i++ {
			r, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), backdrop, 0, 0, 1)
			if r == 0 {
				break
			}
			_, _, _ = pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			_, _, _ = pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
		time.Sleep(100 * time.Millisecond)
	}

	if err := captureScreenRectPNG(bx, by, bw, bh, outPath); err != nil {
		return rc, err
	}
	return rc, nil
}

func captureScreenRectPNG(x, y, w, h int, outPath string) error {
	hdcScreen, _, _ := pGetDC.Call(0)
	if hdcScreen == 0 {
		return fmt.Errorf("GetDC(0) failed")
	}
	defer pReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := pCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return fmt.Errorf("CreateCompatibleDC failed")
	}
	defer pDeleteDC.Call(hdcMem)

	hbmp, _, _ := pCreateCompatibleBitmap.Call(hdcScreen, uintptr(w), uintptr(h))
	if hbmp == 0 {
		return fmt.Errorf("CreateCompatibleBitmap failed")
	}
	defer pDeleteObject.Call(hbmp)

	old, _, _ := pSelectObject.Call(hdcMem, hbmp)
	defer pSelectObject.Call(hdcMem, old)

	r, _, _ := pBitBlt.Call(hdcMem, 0, 0, uintptr(w), uintptr(h), hdcScreen, uintptr(x), uintptr(y), srccopy|captureblt)
	if r == 0 {
		return fmt.Errorf("BitBlt failed")
	}

	bi := bitmapInfo{
		BmiHeader: bitmapInfoHeader{
			BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			BiWidth:       int32(w),
			BiHeight:      -int32(h), // top-down
			BiPlanes:      1,
			BiBitCount:    32,
			BiCompression: dibRGB,
		},
	}
	buf := make([]byte, w*h*4)
	lines, _, _ := pGetDIBits.Call(hdcMem, hbmp, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), dibRGB)
	if lines == 0 {
		return fmt.Errorf("GetDIBits failed")
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(buf); i += 4 {
		img.Pix[i] = buf[i+2]
		img.Pix[i+1] = buf[i+1]
		img.Pix[i+2] = buf[i]
		img.Pix[i+3] = 255
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func readWinClipboardText() (seq uint32, text string, hadText bool, hasNonText bool, err error) {
	s, _, _ := pGetClipboardSeqNo.Call()
	seq = uint32(s)
	var opened bool
	for i := 0; i < 6; i++ {
		if r, _, _ := pOpenClipboard.Call(0); r != 0 {
			opened = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !opened {
		return seq, "", false, false, fmt.Errorf("OpenClipboard failed")
	}
	defer pCloseClipboard.Call()
	for fmtID := uintptr(0); ; {
		fmtID, _, _ = pEnumClipboardFormats.Call(fmtID)
		if fmtID == 0 {
			break
		}
		if fmtID != cfUnicodeText && fmtID != 1 && fmtID != 7 && fmtID != 16 {
			hasNonText = true
		}
	}
	h, _, _ := pGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return seq, "", false, hasNonText, nil
	}
	ptr, _, _ := pGlobalLock.Call(h)
	if ptr == 0 {
		return seq, "", false, hasNonText, nil
	}
	defer pGlobalUnlock.Call(h)
	var u16 []uint16
	base := (*uint16)(winPtrToUnsafe(ptr))
	for i := 0; i < 1<<18; i++ {
		ch := *(*uint16)(unsafe.Add(unsafe.Pointer(base), uintptr(i)*2))
		if ch == 0 {
			break
		}
		u16 = append(u16, ch)
	}
	return seq, syscall.UTF16ToString(u16), true, hasNonText, nil
}

func winPtrToUnsafe(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

func writeWinClipboardText(text string) error {
	u16, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	var opened bool
	for i := 0; i < 6; i++ {
		if r, _, _ := pOpenClipboard.Call(0); r != 0 {
			opened = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !opened {
		return fmt.Errorf("OpenClipboard failed")
	}
	defer pCloseClipboard.Call()
	_, _, _ = pEmptyClipboard.Call()
	if text == "" {
		return nil
	}
	mem, _, _ := pGlobalAlloc.Call(gmemMoveable, uintptr(len(u16)*2))
	if mem == 0 {
		return fmt.Errorf("GlobalAlloc failed")
	}
	dst, _, _ := pGlobalLock.Call(mem)
	if dst == 0 {
		_, _, _ = pGlobalFree.Call(mem)
		return fmt.Errorf("GlobalLock failed")
	}
	copy(unsafe.Slice((*uint16)(winPtrToUnsafe(dst)), len(u16)), u16)
	_, _, _ = pGlobalUnlock.Call(mem)
	if r, _, _ := pSetClipboardData.Call(cfUnicodeText, mem); r == 0 {
		_, _, _ = pGlobalFree.Call(mem)
		return fmt.Errorf("SetClipboardData failed")
	}
	return nil
}

func inspectProcessCmdLineAndPath(ctx context.Context, pid uint32) (exePath, cmdLine string, err error) {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	psScript := fmt.Sprintf(`$p = Get-CimInstance Win32_Process -Filter "ProcessId = %d"; if ($p) { @{ ExecutablePath=$p.ExecutablePath; CommandLine=$p.CommandLine } | ConvertTo-Json -Compress }`, pid)
	cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", psScript)
	configureHiddenCmd(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", "", err
	}
	var parsed struct {
		ExecutablePath string `json:"ExecutablePath"`
		CommandLine    string `json:"CommandLine"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return "", "", err
	}
	return parsed.ExecutablePath, parsed.CommandLine, nil
}

func makeLParam(x, y int) uintptr {
	return uintptr(uint32(uint16(y))<<16 | uint32(uint16(x)))
}

func runIslandE2E(ctx context.Context, opts options, binPath, sidecarURL, sidecarToken, tmpDir string, baseEnv []string, sidecarProc *sidecarProc, cua *cuaClient, targetMon MonitorRect) (*IslandE2EResult, []StepResult) {
	res := &IslandE2EResult{
		DriverUsed: "builtin-win32",
		Platform:   runtime.GOOS + "/" + runtime.GOARCH,
	}
	if cua != nil && cua.available && (cua.startedByUs || cua.wasRunning) {
		res.DriverUsed = "cua-driver+win32-backdrop"
	}
	var steps []StepResult

	if !hasInteractiveDisplay() {
		msg := "Windows Session 0 or non-interactive desktop; real island GUI checks are verified-unreachable"
		steps = append(steps, StepResult{Name: "island_desktop_available", Status: "verified-unreachable", Detail: msg})
		return res, steps
	}

	mutexSuffix := envValue(baseEnv, "AGY_DART_ISLAND_MUTEX_SUFFIX")
	if mutexSuffix == "" {
		mutexSuffix = fmt.Sprintf("e2e_%d", time.Now().UnixNano()%1_000_000_000)
	}
	crashLog := envValue(baseEnv, "AGY_DART_ISLAND_LOG_PATH")
	if crashLog == "" {
		crashLog = filepath.Join(tmpDir, "island-crash.log")
	}
	res.MutexSuffix = mutexSuffix
	res.CrashLogPath = crashLog

	existingHWNDs := snapshotExistingIslandHWNDs()

	if _, err := postPopout(sidecarURL, sidecarToken, map[string]any{"action": "setHostOnly", "enabled": false}); err != nil {
		steps = append(steps, StepResult{Name: "island_disable_host_only", Status: "fail", Error: err.Error()})
		return res, steps
	}
	if _, err := postPopout(sidecarURL, sidecarToken, map[string]any{"action": "setAlwaysOnTop", "enabled": true}); err != nil {
		steps = append(steps, StepResult{Name: "island_enable_topmost", Status: "fail", Error: err.Error()})
		return res, steps
	}

	convID := "desktop-e2e-conv"
	seed1 := fmt.Sprintf(`{"conversationId":%q,"contextTokens":86400,"windowTokens":200000,"workspaceDir":%q}`, convID, tmpDir)
	if _, hErr, hCode, err := runCmdWithStdin(ctx, binPath, []string{"hook", "pre-invocation"}, tmpDir, baseEnv, seed1); err != nil || hCode != 0 || len(hErr) != 0 {
		steps = append(steps, StepResult{Name: "island_seed_hook_1", Status: "fail", Error: fmt.Sprintf("exit=%d stderr=%dB err=%v", hCode, len(hErr), err)})
		return res, steps
	}
	steps = append(steps, StepResult{Name: "island_seed_hook_1", Status: "pass", Detail: "contextTokens=86400 stderr=0B"})

	if err := waitSSEContains(ctx, sidecarURL, sidecarToken, convID, 8*time.Second); err != nil {
		steps = append(steps, StepResult{Name: "island_sse_1", Status: "fail", Error: err.Error()})
		return res, steps
	}
	steps = append(steps, StepResult{Name: "island_sse_1", Status: "pass", Detail: "received snapshot with " + convID})

	fgBefore, _, _ := pGetForegroundWindow.Call()
	res.FocusGuard.ForegroundBefore = uint64(fgBefore)

	popRes, err := postPopout(sidecarURL, sidecarToken, map[string]any{"action": "open"})
	if err != nil || popRes["ok"] != true {
		steps = append(steps, StepResult{Name: "island_popout_open", Status: "fail", Error: fmt.Sprintf("err=%v resp=%v", err, popRes)})
		return res, steps
	}
	steps = append(steps, StepResult{Name: "island_popout_open", Status: "pass", Detail: fmt.Sprintf("mode=%v browser=%v", popRes["mode"], popRes["browser"])})

	var hwnd uintptr
	var islandPID uint32
	consoleFlash := false
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if hwnd == 0 {
			hwnd = findIslandHWNDByMutexOrPID(existingHWNDs)
			if hwnd != 0 {
				islandPID = getWindowPID(hwnd)
			}
		}
		if islandPID != 0 && hasConsoleWindowForPID(islandPID) {
			consoleFlash = true
		}
		if hwnd != 0 && time.Now().After(deadline.Add(-6*time.Second)) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if hwnd == 0 {
		steps = append(steps, StepResult{Name: "island_window_found", Status: "fail", Error: "AgyDartDynamicIslandHostWnd did not appear within 8s"})
		return res, steps
	}
	flashEnd := time.Now().Add(1 * time.Second)
	for time.Now().Before(flashEnd) {
		if hasConsoleWindowForPID(islandPID) {
			consoleFlash = true
		}
		time.Sleep(100 * time.Millisecond)
	}
	hIslandProc, _, _ := pOpenProcess.Call(processQueryLimitedInfo|synchronizeAccess, 0, uintptr(islandPID))
	if hIslandProc != 0 {
		defer pCloseHandle.Call(hIslandProc)
	}

	fgAfterLaunch, _, _ := pGetForegroundWindow.Call()
	res.FocusGuard.ForegroundAfterLaunch = uint64(fgAfterLaunch)
	res.FocusGuard.FocusStolenOnLaunch = fgAfterLaunch != fgBefore && (fgAfterLaunch == hwnd || getWindowPID(fgAfterLaunch) == islandPID)
	res.IslandPID = int(islandPID)
	res.IslandHWND = uint64(hwnd)

	rc, _ := getWindowRectWin(hwnd)
	exStyle, _, _ := pGetWindowLongPtrW.Call(hwnd, ^uintptr(19))
	dpi, _, _ := pGetDpiForWindow.Call(hwnd)
	res.Bounds = [4]int{int(rc.Left), int(rc.Top), int(rc.Right), int(rc.Bottom)}
	res.DPI = int(dpi)
	res.ConsoleFlash = consoleFlash
	hasNoActivate := (exStyle & wsExNoActivate) != 0

	if consoleFlash {
		steps = append(steps, StepResult{Name: "island_zero_console_flash", Status: "fail", Error: "ConsoleWindowClass flashed for island PID"})
	} else {
		steps = append(steps, StepResult{Name: "island_zero_console_flash", Status: "pass", Detail: "0 console flashes over launch + 1s"})
	}
	if !hasNoActivate || res.FocusGuard.FocusStolenOnLaunch {
		steps = append(steps, StepResult{Name: "island_no_focus_theft", Status: "fail", Error: fmt.Sprintf("WS_EX_NOACTIVATE=%v fgBefore=%d fgAfter=%d", hasNoActivate, fgBefore, fgAfterLaunch)})
	} else {
		steps = append(steps, StepResult{Name: "island_no_focus_theft", Status: "pass", Detail: fmt.Sprintf("WS_EX_NOACTIVATE=true dpi=%d bounds=%v", dpi, res.Bounds)})
	}

	exePath, cmdLine, err := inspectProcessCmdLineAndPath(ctx, islandPID)
	if err != nil {
		steps = append(steps, StepResult{Name: "island_cmdline_env_only", Status: "fail", Error: err.Error()})
	} else {
		res.ExecutablePath = exePath
		hasLeak := strings.Contains(cmdLine, sidecarToken) || strings.Contains(cmdLine, "127.0.0.1") || strings.Contains(cmdLine, "http://")
		exeMatches := strings.EqualFold(filepath.Clean(exePath), filepath.Clean(binPath))
		if hasLeak || !exeMatches {
			steps = append(steps, StepResult{Name: "island_cmdline_env_only", Status: "fail", Error: fmt.Sprintf("hasLeak=%v exeMatches=%v exe=%q cmd=%q", hasLeak, exeMatches, exePath, cmdLine)})
		} else {
			steps = append(steps, StepResult{Name: "island_cmdline_env_only", Status: "pass", Detail: "no token/port in argv; exe matches temp binary"})
		}
	}

	var cuaWinID int64
	if cua != nil && cua.available && (cua.startedByUs || cua.wasRunning) {
		if wid, _, err := cua.findWindowForPID(ctx, int(islandPID), ""); err == nil {
			cuaWinID = wid
			steps = append(steps, StepResult{Name: "island_cua_discover", Status: "pass", Detail: fmt.Sprintf("window_id=%d pid=%d", wid, islandPID)})
			if dbg, err := cua.call(ctx, "debug_window_info", map[string]any{"pid": islandPID}, ""); err == nil {
				res.CUADebugSummary = truncateStr(dbg, 400)
			}
		} else {
			steps = append(steps, StepResult{Name: "island_cua_discover", Status: "pass", Detail: "fallback to Win32 HWND (" + err.Error() + ")"})
		}
	}

	neutralBG := color.RGBA{48, 52, 60, 255}
	pillPNG := filepath.Join(opts.evidenceDir, opts.prefix+"--island-pill.png")
	if _, err := captureWithNeutralBackdrop(hwnd, 16, neutralBG, pillPNG); err != nil {
		steps = append(steps, StepResult{Name: "island_capture_pill", Status: "fail", Error: err.Error()})
		return res, steps
	}
	res.Screenshots = append(res.Screenshots, pillPNG)
	steps = append(steps, StepResult{Name: "island_capture_pill", Status: "pass", Detail: filepath.Base(pillPNG)})

	pillW := int(rc.Right - rc.Left)
	pillH := int(rc.Bottom - rc.Top)
	cx, cy := pillW/2, minInt(pillH/2, int(float64(dpi)/96.0*30.0))
	expandedVia := "win32-WM_LBUTTONDBLCLK"
	if cuaWinID != 0 {
		if _, err := cua.call(ctx, "double_click", map[string]any{"session": cua.session, "pid": islandPID, "window_id": cuaWinID, "x": cx, "y": cy, "delivery_mode": "background"}, ""); err == nil {
			expandedVia = "cua-driver-double_click"
		}
	}
	if expandedVia == "win32-WM_LBUTTONDBLCLK" {
		lp := makeLParam(cx, cy)
		_, _, _ = pPostMessageW.Call(hwnd, wmLButtonDblClk, 1, lp)
		_, _, _ = pPostMessageW.Call(hwnd, wmLButtonUp, 0, lp)
	}
	time.Sleep(650 * time.Millisecond)

	rcExp, _ := getWindowRectWin(hwnd)
	res.ExpandedBounds = [4]int{int(rcExp.Left), int(rcExp.Top), int(rcExp.Right), int(rcExp.Bottom)}
	exp1PNG := filepath.Join(opts.evidenceDir, opts.prefix+"--island-expanded-1.png")
	if _, err := captureWithNeutralBackdrop(hwnd, 16, neutralBG, exp1PNG); err != nil {
		steps = append(steps, StepResult{Name: "island_capture_expanded_1", Status: "fail", Error: err.Error()})
		return res, steps
	}
	res.Screenshots = append(res.Screenshots, exp1PNG)
	expDiff, expDiffPx, _, err := pngDiffRatio(pillPNG, exp1PNG)
	if err == nil && (expDiff > 0.01 || rcExp.Bottom-rcExp.Top > rc.Bottom-rc.Top) {
		steps = append(steps, StepResult{Name: "island_expand", Status: "pass", Detail: fmt.Sprintf("via=%s diff=%.4f (%d px) h:%d->%d", expandedVia, expDiff, expDiffPx, rc.Bottom-rc.Top, rcExp.Bottom-rcExp.Top)})
	} else {
		steps = append(steps, StepResult{Name: "island_expand", Status: "fail", Error: fmt.Sprintf("via=%s diff=%.4f h:%d->%d err=%v", expandedVia, expDiff, rc.Bottom-rc.Top, rcExp.Bottom-rcExp.Top, err)})
	}

	seed2 := fmt.Sprintf(`{"conversationId":%q,"contextTokens":141200,"windowTokens":200000,"workspaceDir":%q}`, convID, tmpDir)
	if _, hErr, hCode, err := runCmdWithStdin(ctx, binPath, []string{"hook", "pre-invocation"}, tmpDir, baseEnv, seed2); err != nil || hCode != 0 || len(hErr) != 0 {
		steps = append(steps, StepResult{Name: "island_seed_hook_2", Status: "fail", Error: fmt.Sprintf("exit=%d stderr=%dB err=%v", hCode, len(hErr), err)})
	} else {
		steps = append(steps, StepResult{Name: "island_seed_hook_2", Status: "pass", Detail: "contextTokens=141200 stderr=0B"})
	}
	if err := waitSSEContains(ctx, sidecarURL, sidecarToken, "141200", 8*time.Second); err != nil {
		steps = append(steps, StepResult{Name: "island_sse_2", Status: "fail", Error: err.Error()})
	} else {
		steps = append(steps, StepResult{Name: "island_sse_2", Status: "pass", Detail: "received snapshot with 141200"})
	}
	time.Sleep(650 * time.Millisecond)

	exp2PNG := filepath.Join(opts.evidenceDir, opts.prefix+"--island-expanded-2.png")
	if _, err := captureWithNeutralBackdrop(hwnd, 16, neutralBG, exp2PNG); err != nil {
		steps = append(steps, StepResult{Name: "island_capture_expanded_2", Status: "fail", Error: err.Error()})
	} else {
		res.Screenshots = append(res.Screenshots, exp2PNG)
		d, px, _, err := pngDiffRatio(exp1PNG, exp2PNG)
		if err == nil && px > 0 {
			steps = append(steps, StepResult{Name: "island_live_telemetry_diff", Status: "pass", Detail: fmt.Sprintf("pixelDiff=%.5f (%d px)", d, px)})
		} else {
			steps = append(steps, StepResult{Name: "island_live_telemetry_diff", Status: "fail", Error: fmt.Sprintf("expected >0 differing pixels after 86.4k->141.2k update (diff=%.5f px=%d err=%v)", d, px, err)})
		}
	}

	if opts.noClipboard {
		res.ClipboardGuard.Status = "skipped-by-flag"
		steps = append(steps, StepResult{Name: "island_clipboard_copy", Status: "skipped-by-flag", Detail: "--no-clipboard set"})
	} else {
		origSeq, origText, hadText, hasNonText, readErr := readWinClipboardText()
		res.ClipboardGuard.OriginalSeq = origSeq
		res.ClipboardGuard.HadOriginalText = hadText
		if readErr != nil {
			res.ClipboardGuard.Status = "skipped-busy"
			steps = append(steps, StepResult{Name: "island_clipboard_copy", Status: "verified-unreachable", Detail: readErr.Error()})
		} else if hasNonText {
			res.ClipboardGuard.Status = "skipped-non-text"
			res.ClipboardGuard.Restored = true
			steps = append(steps, StepResult{Name: "island_clipboard_copy", Status: "verified-unreachable", Detail: "non-text clipboard format present; refusing to overwrite maintainer clipboard"})
		} else {
			targetX := int(float64(rcExp.Right-rcExp.Left) * (95.6 / 410.0))
			targetY := int(float64(dpi) / 96.0 * 170.0)
			if cardRect, ok, err := detectCardBounds(exp2PNG, neutralBG); err == nil && ok {
				btnCenterFromBottom := int(float64(dpi) / 96.0 * 29.0)
				targetY = (cardRect.Max.Y - 16) - btnCenterFromBottom
				if targetY < 20 {
					targetY = int(float64(dpi) / 96.0 * 170.0)
				}
			}
			lp := makeLParam(targetX, targetY)
			_, _, _ = pPostMessageW.Call(hwnd, wmLButtonDown, 1, lp)
			time.Sleep(40 * time.Millisecond)
			_, _, _ = pPostMessageW.Call(hwnd, wmLButtonUp, 0, lp)

			var afterSeq uint32
			var afterText string
			var changed bool
			cpDeadline := time.Now().Add(4 * time.Second)
			for time.Now().Before(cpDeadline) {
				afterSeq, afterText, _, _, _ = readWinClipboardText()
				if afterSeq != origSeq && strings.TrimSpace(afterText) != "" && afterText != origText {
					changed = true
					break
				}
				time.Sleep(150 * time.Millisecond)
			}
			res.ClipboardGuard.AfterSeq = afterSeq
			res.ClipboardGuard.Changed = changed
			res.ClipboardGuard.CopiedLen = len(afterText)

			if afterSeq != origSeq {
				if hadText {
					res.ClipboardGuard.Restored = writeWinClipboardText(origText) == nil
				} else {
					res.ClipboardGuard.Restored = writeWinClipboardText("") == nil
				}
			} else {
				res.ClipboardGuard.Restored = true
			}

			if changed && res.ClipboardGuard.Restored {
				res.ClipboardGuard.Status = "pass"
				steps = append(steps, StepResult{Name: "island_clipboard_copy", Status: "pass", Detail: fmt.Sprintf("copied=%d chars click=(%d,%d) seq=%d->%d restored=true", len(afterText), targetX, targetY, origSeq, afterSeq)})
			} else {
				res.ClipboardGuard.Status = "fail"
				steps = append(steps, StepResult{Name: "island_clipboard_copy", Status: "fail", Error: fmt.Sprintf("changed=%v restored=%v copiedLen=%d click=(%d,%d) seq=%d->%d", changed, res.ClipboardGuard.Restored, len(afterText), targetX, targetY, origSeq, afterSeq)})
			}
		}
	}

	if opts.noForeground {
		steps = append(steps, StepResult{Name: "island_context_menu", Status: "skipped-by-flag", Detail: "--no-foreground set"})
	} else {
		idle, idleMs := waitForUserIdle(1200*time.Millisecond, 5*time.Second)
		if !idle {
			steps = append(steps, StepResult{Name: "island_context_menu", Status: "verified-unreachable", Detail: fmt.Sprintf("user actively using keyboard/mouse (idle=%dms)", idleMs)})
		} else {
			savedFG, _, _ := pGetForegroundWindow.Call()
			menuVia := "win32-WM_RBUTTONUP"
			rcCur, _ := getWindowRectWin(hwnd)
			mx, my := int(rcCur.Right-rcCur.Left)/2, int(float64(dpi)/96.0*36.0)
			// Post asynchronously because TrackPopupMenuEx runs a modal loop on the island UI thread.
			if cuaWinID != 0 {
				if _, err := cua.call(ctx, "right_click", map[string]any{"session": cua.session, "pid": islandPID, "window_id": cuaWinID, "x": mx, "y": my, "delivery_mode": "background"}, ""); err == nil {
					menuVia = "cua-driver-right_click"
				}
			}
			if menuVia == "win32-WM_RBUTTONUP" {
				_, _, _ = pPostMessageW.Call(hwnd, wmRButtonUp, 0, makeLParam(mx, my))
			}

			var menuHwnd uintptr
			mDeadline := time.Now().Add(2500 * time.Millisecond)
			for time.Now().Before(mDeadline) {
				menuHwnd = findVisibleMenuHWND(islandPID)
				if menuHwnd != 0 {
					break
				}
				time.Sleep(80 * time.Millisecond)
			}
			if menuHwnd == 0 {
				steps = append(steps, StepResult{Name: "island_context_menu", Status: "fail", Error: fmt.Sprintf("via=%s #32768 native menu did not appear", menuVia)})
			} else {
				menuPNG := filepath.Join(opts.evidenceDir, opts.prefix+"--island-context-menu.png")
				if _, err := captureWithNeutralBackdrop(menuHwnd, 8, neutralBG, menuPNG); err == nil {
					res.Screenshots = append(res.Screenshots, menuPNG)
				}
				_, _, _ = pPostMessageW.Call(menuHwnd, wmKeyDown, vkEscape, 0)
				_, _, _ = pPostMessageW.Call(menuHwnd, wmKeyUp, vkEscape, 0)
				_, _, _ = pPostMessageW.Call(hwnd, wmCancelMode, 0, 0)
				time.Sleep(150 * time.Millisecond)
				if savedFG != 0 {
					r, _, _ := pSetForegroundWindow.Call(savedFG)
					res.FocusGuard.ForegroundRestored = r != 0
				}
				steps = append(steps, StepResult{Name: "island_context_menu", Status: "pass", Detail: fmt.Sprintf("via=%s #32768 captured & dismissed, focus restored=%v", menuVia, res.FocusGuard.ForegroundRestored)})
			}
		}
	}

	dupEnv := append(append([]string(nil), baseEnv...),
		"AGY_DART_ISLAND_API_BASE="+sidecarURL,
		"AGY_DART_ISLAND_TOKEN="+sidecarToken,
		"AGY_DART_ISLAND_MUTEX_SUFFIX="+mutexSuffix,
		"AGY_DART_ISLAND_LOG_PATH="+crashLog,
	)
	_, _, dupCode, _ := runCmd(ctx, binPath, []string{"island"}, tmpDir, dupEnv)
	if dupCode == 11 {
		steps = append(steps, StepResult{Name: "island_single_instance_mutex", Status: "pass", Detail: "second instance exited 11 (exitAlreadyRunning)"})
	} else {
		steps = append(steps, StepResult{Name: "island_single_instance_mutex", Status: "fail", Error: fmt.Sprintf("expected exit 11, got %d", dupCode)})
	}

	sidecarProc.stop()
	var orphanExit uint32
	if hIslandProc != 0 {
		wRes, _, _ := pWaitForSingleObject.Call(hIslandProc, 12000)
		if wRes == waitObject0 {
			_, _, _ = pGetExitCodeProcess.Call(hIslandProc, uintptr(unsafe.Pointer(&orphanExit)))
			if orphanExit == 10 {
				steps = append(steps, StepResult{Name: "island_orphan_exit", Status: "pass", Detail: "island exited cleanly with code 10 (exitParentGone)"})
			} else {
				steps = append(steps, StepResult{Name: "island_orphan_exit", Status: "fail", Error: fmt.Sprintf("expected exit 10, got %d", orphanExit)})
			}
		} else if wRes == waitTimeout {
			if p, err := os.FindProcess(int(islandPID)); err == nil {
				_ = p.Kill()
			}
			steps = append(steps, StepResult{Name: "island_orphan_exit", Status: "fail", Error: "island did not exit within 12s after sidecar death"})
		}
	} else {
		steps = append(steps, StepResult{Name: "island_orphan_exit", Status: "fail", Error: "could not open island process handle"})
	}
	res.OrphanExitCode = int(orphanExit)

	if fi, err := os.Stat(crashLog); err == nil && fi.Size() > 0 {
		steps = append(steps, StepResult{Name: "island_crash_log_empty", Status: "fail", Error: fmt.Sprintf("crash log non-empty (%d bytes)", fi.Size())})
	} else {
		steps = append(steps, StepResult{Name: "island_crash_log_empty", Status: "pass", Detail: "0 bytes"})
	}

	dumpDir := filepath.Join(tmpDir, "theme-dump")
	dumpEnv := append(append([]string(nil), baseEnv...),
		"AGY_DART_ISLAND_DEMO=1",
		"AGY_DART_ISLAND_DEMO_DUMP_DIR="+dumpDir,
		"AGY_DART_ISLAND_MUTEX_SUFFIX="+mutexSuffix+"_dump",
		"AGY_DART_ISLAND_LOG_PATH="+crashLog,
	)
	_, dErr, dCode, err := runCmd(ctx, binPath, []string{"island"}, tmpDir, dumpEnv)
	if err != nil || dCode != 0 {
		steps = append(steps, StepResult{Name: "island_theme_dump_32", Status: "fail", Error: fmt.Sprintf("exit=%d err=%v stderr=%s", dCode, err, dErr)})
	} else {
		entries, _ := os.ReadDir(dumpDir)
		pngCount, badCount := 0, 0
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
				pngCount++
				m := inspectPNG(e.Name(), filepath.Join(dumpDir, e.Name()))
				if m.Blank || m.Blurry || m.Error != "" {
					badCount++
				}
			}
		}
		res.ThemeDumpCount = pngCount
		res.ThemeDumpBad = badCount
		if pngCount == 32 && badCount == 0 {
			steps = append(steps, StepResult{Name: "island_theme_dump_32", Status: "pass", Detail: "32/32 PNGs non-blank & non-blurry"})
		} else {
			steps = append(steps, StepResult{Name: "island_theme_dump_32", Status: "fail", Error: fmt.Sprintf("pngCount=%d badCount=%d (want 32/0)", pngCount, badCount)})
		}
	}

	return res, steps
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
