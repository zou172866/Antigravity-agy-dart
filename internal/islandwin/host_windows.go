//go:build windows && (amd64 || arm64)

package islandwin

import (
	"encoding/json"
	"fmt"
	"math"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	hostWndClassName = "AgyDartDynamicIslandHostWnd"
	hostWndTitle     = "agy-dart Companion"
)

// Timer ids of the host window.
const (
	timerAnim uintptr = iota + 1
	timerUITick
	timerHiddenLiveness
	timerExpand
	timerCollapse
	timerExpandedGuard
	timerHostHide
	timerBtnFeedback
	timerSmokeExit
	timerIdleHibernate
	timerCopyDeadline
	timerSettleTrim
	timerLast = timerSettleTrim
)

const (
	wmNull           = 0x0000
	wmDestroy        = 0x0002
	wmActivate       = 0x0006
	wmClose          = 0x0010
	wmSetCursor      = 0x0020
	wmMouseActivate  = 0x0021
	wmNCCreate       = 0x0081
	wmTimer          = 0x0113
	wmMouseMove      = 0x0200
	wmLButtonDown    = 0x0201
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmRButtonDown    = 0x0204
	wmRButtonUp      = 0x0205
	wmCaptureChanged = 0x0215
	wmMouseLeave     = 0x02A3
	wmDpiChanged     = 0x02E0
	wmUser           = 0x0400
	wmApp            = 0x8000

	// Posted to the UI thread by network goroutines and the foreground hook.
	wmAppNetEvent      = wmApp + 0x101
	wmAppHostFgChanged = wmApp + 0x102

	maActivate   = 1
	maNoActivate = 3
	htClient     = 1
	waInactive   = 0
	tmeLeave     = 0x00000002

	csDblClks      = 0x0008
	wsPopup        = 0x80000000
	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080
	wsExLayered    = 0x00080000
	wsExNoActivate = 0x08000000

	swHide   = 0
	swShowNA = 8

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
	swpShowWindow = 0x0040

	hwndTopmost   = ^uintptr(0) // (HWND)-1
	hwndNoTopmost = ^uintptr(1) // (HWND)-2

	idcArrow   = 32512
	idcSizeAll = 32646
	idcHand    = 32649

	logPixelsX              = 88
	spiGetWorkArea          = 0x0030
	monitorDefaultToNearest = 2

	eventSystemForeground    = 0x0003
	eventSystemMinimizeStart = 0x0016
	eventSystemMinimizeEnd   = 0x0017
	wineventSkipOwnProcess   = 0x0002 // WINEVENT_OUTOFCONTEXT is 0

	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
	errorInvalidParameter          = syscall.Errno(87)

	cfUnicodeText      = 13
	gmemMoveable       = 0x0002
	clipboardAttempts  = 5
	clipboardRetryWait = 10 * time.Millisecond

	iccWin95Classes   = 0x000000FF
	ttsAlwaysTip      = 0x01
	ttsNoPrefix       = 0x02
	ttfIDIsHWnd       = 0x0001
	ttfSubclass       = 0x0010
	ttmSetMaxTipWidth = wmUser + 24
	ttmPop            = wmUser + 28
	ttmAddToolW       = wmUser + 50
	ttmUpdateTipTextW = wmUser + 57
	tooltipMaxWidthPx = 340
	cwUseDefault      = 0x80000000
)

var (
	modComctl32 = syscall.NewLazyDLL("comctl32.dll")

	procGetModuleHandleW           = modKernel32.NewProc("GetModuleHandleW")
	procOpenProcess                = modKernel32.NewProc("OpenProcess")
	procCloseHandle                = modKernel32.NewProc("CloseHandle")
	procGetExitCodeProcess         = modKernel32.NewProc("GetExitCodeProcess")
	procQueryFullProcessImageNameW = modKernel32.NewProc("QueryFullProcessImageNameW")
	procGlobalAlloc                = modKernel32.NewProc("GlobalAlloc")
	procGlobalFree                 = modKernel32.NewProc("GlobalFree")
	procGlobalLock                 = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock               = modKernel32.NewProc("GlobalUnlock")

	procRegisterClassExW         = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW          = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow            = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW           = modUser32.NewProc("DefWindowProcW")
	procGetMessageW              = modUser32.NewProc("GetMessageW")
	procTranslateMessage         = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW         = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage          = modUser32.NewProc("PostQuitMessage")
	procPostMessageW             = modUser32.NewProc("PostMessageW")
	procSendMessageW             = modUser32.NewProc("SendMessageW")
	procSetTimer                 = modUser32.NewProc("SetTimer")
	procKillTimer                = modUser32.NewProc("KillTimer")
	procShowWindow               = modUser32.NewProc("ShowWindow")
	procSetWindowPos             = modUser32.NewProc("SetWindowPos")
	procIsWindowVisible          = modUser32.NewProc("IsWindowVisible")
	procIsIconic                 = modUser32.NewProc("IsIconic")
	procGetWindowRect            = modUser32.NewProc("GetWindowRect")
	procGetCursorPos             = modUser32.NewProc("GetCursorPos")
	procScreenToClient           = modUser32.NewProc("ScreenToClient")
	procClientToScreen           = modUser32.NewProc("ClientToScreen")
	procLoadCursorW              = modUser32.NewProc("LoadCursorW")
	procSetCursor                = modUser32.NewProc("SetCursor")
	procSetCapture               = modUser32.NewProc("SetCapture")
	procGetCapture               = modUser32.NewProc("GetCapture")
	procReleaseCapture           = modUser32.NewProc("ReleaseCapture")
	procTrackMouseEvent          = modUser32.NewProc("TrackMouseEvent")
	procGetForegroundWindow      = modUser32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessID = modUser32.NewProc("GetWindowThreadProcessId")
	procMonitorFromWindow        = modUser32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW          = modUser32.NewProc("GetMonitorInfoW")
	procSystemParametersInfoW    = modUser32.NewProc("SystemParametersInfoW")
	procGetDpiForWindow          = modUser32.NewProc("GetDpiForWindow")
	procSetWinEventHook          = modUser32.NewProc("SetWinEventHook")
	procUnhookWinEvent           = modUser32.NewProc("UnhookWinEvent")
	procOpenClipboard            = modUser32.NewProc("OpenClipboard")
	procCloseClipboard           = modUser32.NewProc("CloseClipboard")
	procEmptyClipboard           = modUser32.NewProc("EmptyClipboard")
	procSetClipboardData         = modUser32.NewProc("SetClipboardData")

	procGetDeviceCaps        = modGdi32.NewProc("GetDeviceCaps")
	procInitCommonControlsEx = modComctl32.NewProc("InitCommonControlsEx")
)

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type winMsg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
	Private uint32
}

type monitorInfo struct {
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

type trackMouseEvent struct {
	Size      uint32
	Flags     uint32
	HWndTrack uintptr
	HoverTime uint32
}

type initCommonControlsEx struct {
	Size uint32
	ICC  uint32
}

// toolInfoW is TTTOOLINFOW without the trailing lpReserved field
// (TTTOOLINFOW_V2_SIZE). agy-dart.exe has no Common-Controls v6 manifest, and
// comctl32 v5 rejects TTM_ADDTOOLW when cbSize covers lpReserved.
type toolInfoW struct {
	Size   uint32
	Flags  uint32
	HWnd   uintptr
	ID     uintptr
	Rect   winRect
	Inst   uintptr
	Text   *uint16
	LParam uintptr
}

func postMessage(hwnd uintptr, msg uint32, wParam, lParam uintptr) {
	procPostMessageW.Call(hwnd, uintptr(msg), wParam, lParam)
}

func setWindowPos(hwnd, after uintptr, x, y, w, h int, flags uint32) {
	procSetWindowPos.Call(hwnd, after, uintptr(x), uintptr(y), uintptr(w), uintptr(h), uintptr(flags))
}

// setZOrder moves hwnd to the topmost or normal band without activating it.
func setZOrder(hwnd uintptr, topmost bool) {
	setWindowPos(hwnd, zOrderBand(topmost), 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

func zOrderBand(topmost bool) uintptr {
	if topmost {
		return hwndTopmost
	}
	return hwndNoTopmost
}

func destroyWindow(hwnd uintptr) {
	if hwnd != 0 {
		procDestroyWindow.Call(hwnd)
	}
}

func isWindowVisible(hwnd uintptr) bool {
	r, _, _ := procIsWindowVisible.Call(hwnd)
	return r != 0
}

func getForegroundWindow() uintptr {
	r, _, _ := procGetForegroundWindow.Call()
	return r
}

func windowPID(hwnd uintptr) uint32 {
	var pid uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func cursorPos() (winPoint, bool) {
	var p winPoint
	r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return p, r != 0
}

func lowWord(v uintptr) uint32 { return uint32(v) & 0xFFFF }

func highWord(v uintptr) uint32 { return uint32(v) >> 16 }

// lParamPoint is GET_X_LPARAM/GET_Y_LPARAM: signed 16-bit coordinates.
func lParamPoint(lParam uintptr) winPoint {
	return winPoint{int32(int16(lowWord(lParam))), int32(int16(highWord(lParam)))}
}

// queryWindowDPI returns the DPI of hwnd, falling back to the screen DC on
// Windows versions without GetDpiForWindow.
func queryWindowDPI(hwnd uintptr) uint32 {
	sane := func(d uintptr) bool { return d >= 72 && d <= 480 }
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(hwnd); sane(d) {
			return uint32(d)
		}
	}
	dc := GetDC(hwnd)
	if dc == 0 {
		return 96
	}
	defer ReleaseDC(hwnd, dc)
	if d, _, _ := procGetDeviceCaps.Call(dc, logPixelsX); sane(d) {
		return uint32(d)
	}
	return 96
}

// IsProcessAlive reports whether pid is running. Ids 0 and 1 and processes
// that cannot be inspected count as alive (fail-open).
func IsProcessAlive(pid uint32) bool {
	if pid <= 1 {
		return true
	}
	proc, _, err := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if proc == 0 {
		return err != errorInvalidParameter
	}
	defer procCloseHandle.Call(proc)
	var code uint32
	if ok, _, _ := procGetExitCodeProcess.Call(proc, uintptr(unsafe.Pointer(&code))); ok == 0 {
		return true
	}
	return code == stillActive
}

// MixedDpiDragState tracks the window origin in DIPs and an active drag in
// physical pixels, so a drag across monitors with different DPI follows the
// cursor 1:1 and WM_DPICHANGED never teleports the island.
type MixedDpiDragState struct {
	DPI                 uint32
	WinLeftDip          float64
	WinTopDip           float64
	DragPending         bool
	DragMoved           bool
	DragStartScreenPt   winPoint
	DragStartWinLeftDip float64
	DragStartWinTopDip  float64
}

// DipToPx converts DIPs to physical pixels at the current DPI.
func (s *MixedDpiDragState) DipToPx(dip float64) int {
	return int(math.Round(dip * float64(s.DPI) / 96.0))
}

// PxToDip converts physical pixels to DIPs at the current DPI.
func (s *MixedDpiDragState) PxToDip(px int) float64 {
	return float64(px) * 96.0 / float64(s.DPI)
}

// BeginMixedDpiDrag arms a drag at cursor. rc, when known, re-syncs the
// window origin with what Windows reports.
func BeginMixedDpiDrag(s *MixedDpiDragState, cursor winPoint, rc *winRect) {
	if rc != nil {
		s.WinLeftDip = s.PxToDip(int(rc.Left))
		s.WinTopDip = s.PxToDip(int(rc.Top))
	}
	s.DragPending = true
	s.DragMoved = false
	s.DragStartScreenPt = cursor
	s.DragStartWinLeftDip = s.WinLeftDip
	s.DragStartWinTopDip = s.WinTopDip
}

// StepMixedDpiDragMove advances the drag to cursor and returns the window
// origin in pixels. ok is false until the cursor leaves the 3 DIP threshold.
func StepMixedDpiDragMove(s *MixedDpiDragState, cursor winPoint) (target winPoint, ok bool) {
	if !s.DragPending {
		return winPoint{}, false
	}
	dx := int(cursor.X) - int(s.DragStartScreenPt.X)
	dy := int(cursor.Y) - int(s.DragStartScreenPt.Y)
	if !s.DragMoved && (math.Abs(s.PxToDip(dx)) > 3.0 || math.Abs(s.PxToDip(dy)) > 3.0) {
		s.DragMoved = true
	}
	if !s.DragMoved {
		return winPoint{}, false
	}
	x := s.DipToPx(s.DragStartWinLeftDip) + dx
	y := s.DipToPx(s.DragStartWinTopDip) + dy
	s.WinLeftDip = s.PxToDip(x)
	s.WinTopDip = s.PxToDip(y)
	return winPoint{int32(x), int32(y)}, true
}

// ApplyMixedDpiChange switches to newDPI. A moving drag keeps its physical
// position; otherwise the window takes the rectangle Windows suggested.
func ApplyMixedDpiChange(s *MixedDpiDragState, newDPI uint32, suggested *winRect) bool {
	if newDPI < 72 || newDPI > 480 || newDPI == s.DPI {
		return false
	}
	// Same physical pixels expressed in DIPs of the new DPI.
	rescale := func(dip float64) float64 {
		return dip * float64(s.DPI) / 96.0 * 96.0 / float64(newDPI)
	}
	dragging := s.DragPending && s.DragMoved
	left, top := rescale(s.WinLeftDip), rescale(s.WinTopDip)
	startLeft, startTop := rescale(s.DragStartWinLeftDip), rescale(s.DragStartWinTopDip)
	s.DPI = newDPI
	if suggested != nil && !dragging {
		left, top = s.PxToDip(int(suggested.Left)), s.PxToDip(int(suggested.Top))
	}
	s.WinLeftDip, s.WinTopDip = left, top
	if dragging {
		s.DragStartWinLeftDip, s.DragStartWinTopDip = startLeft, startTop
	} else if s.DragPending {
		s.DragStartWinLeftDip, s.DragStartWinTopDip = left, top
	}
	return true
}

type workAreaDip struct{ Left, Top, Right, Bottom float64 }

func (w workAreaDip) Width() float64 { return w.Right - w.Left }

func (w workAreaDip) Height() float64 { return w.Bottom - w.Top }

// dockTarget returns the window origin for a dock position.
func (w workAreaDip) dockTarget(pos string, stageW float64) (left, top float64) {
	if pos == "top-right" {
		return maxf(w.Left, w.Right-stageW-6.0), w.Top + 4.0
	}
	return w.Left + (w.Width()-stageW)*0.5, w.Top + 2.0
}

// magneticSnapTarget returns the dock position that captures a window
// released at left/top, if any: within 54 DIPs of the top edge and 76 DIPs of
// the top-center or top-right dock.
func (w workAreaDip) magneticSnapTarget(left, top, stageW float64) (tx, ty float64, ok bool) {
	if math.Abs(top-(w.Top+2.0)) > 54.0 {
		return 0, 0, false
	}
	for _, pos := range [...]string{"top-center", "top-right"} {
		if tx, ty = w.dockTarget(pos, stageW); math.Abs(left-tx) <= 76.0 {
			return tx, ty, true
		}
	}
	return 0, 0, false
}

// postCallback receives the decoded JSON object of a POST, or nil.
type postCallback func(res map[string]any)

// IslandHost is the island window. Create it with NewIslandHost and call Run
// once from a locked OS thread with an initialized STA apartment.
type IslandHost struct {
	cfg      IslandConfig
	state    *IslandState
	spring   *SpringEngine
	renderer *IslandRenderer
	net      *NetClient

	hinst       uintptr
	hwnd        uintptr
	tooltipHwnd uintptr
	fgHook      uintptr
	minHook     uintptr

	geo       MixedDpiDragState
	stageDipW int
	stageDipH int

	allowActivation      bool
	animTimerActive      bool
	animTimerPulseMode   bool
	uiTickActive         bool
	hiddenLivenessActive bool
	expandedGuardActive  bool
	collapseTimerActive  bool
	hostHideTimerActive  bool
	trackingMouseLeave   bool
	pointerInsideShell   bool

	hoveredID       HitID
	pressedID       HitID
	lastTooltipHit  HitID
	lastTooltipText string

	copyCtrl          *CopyActionController
	copyDeadlineOpSeq int

	nextPostID    int
	pendingPosts  map[int]postCallback
	legacyPollGen int

	// trimDue is set while the working set still holds pages that only startup,
	// the card or a Direct2D rebuild needed; trimTimerActive guards its timer.
	trimDue         bool
	trimTimerActive bool

	// prewarmed closes over the goroutines of prewarm; nil when it never ran.
	prewarmed *sync.WaitGroup

	paletteDots         []uintptr
	appliedTopmost      bool
	lastRenderedLiveTTL int
	closed              bool

	pathBuf [1024]uint16
}

// NewIslandHost returns a host initialized from cfg. It creates no window.
func NewIslandHost(cfg IslandConfig) *IslandHost {
	h := &IslandHost{
		cfg:                 cfg,
		state:               NewIslandState(),
		spring:              NewSpringEngine(),
		renderer:            NewIslandRenderer(),
		geo:                 MixedDpiDragState{DPI: 96},
		stageDipW:           410,
		stageDipH:           256,
		copyCtrl:            NewCopyActionController(),
		pendingPosts:        map[int]postCallback{},
		appliedTopmost:      true,
		trimDue:             true,
		lastRenderedLiveTTL: -999,
	}
	h.state.InitFromConfig(cfg, NowUTCMs())
	return h
}

// Go never frees syscall.NewCallback slots, so both callbacks are created
// once per process and find the island through activeHost.
var (
	callbackOnce     sync.Once
	wndProcCallback  uintptr
	winEventCallback uintptr

	activeHost     atomic.Pointer[IslandHost]
	fgNotifyQueued atomic.Bool
)

func registerCallbacks() {
	callbackOnce.Do(func() {
		wndProcCallback = syscall.NewCallback(staticWndProc)
		winEventCallback = syscall.NewCallback(staticWinEventProc)
	})
}

func staticWndProc(hwnd, msg, wParam, lParam uintptr) (res uintptr) {
	h := activeHost.Load()
	if h != nil && h.hwnd == 0 && !h.closed && uint32(msg) == wmNCCreate {
		h.hwnd = hwnd
	}
	if h == nil || h.hwnd != hwnd {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return r
	}
	// A panic must not unwind through user32 frames: log it and close.
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		LogCrash("Host.WndProc", fmt.Sprintf("panic in message 0x%04X: %v\n%s", uint32(msg), p, debug.Stack()))
		h.state.CloseReason = "fatal"
		res = 0
		if uint32(msg) == wmDestroy {
			procPostQuitMessage.Call(0)
		} else {
			destroyWindow(hwnd)
		}
	}()
	return h.wndProc(hwnd, uint32(msg), wParam, lParam)
}

// staticWinEventProc coalesces foreground changes into one posted message.
func staticWinEventProc(hook, event, hwnd, idObject, idChild, thread, ms uintptr) uintptr {
	h := activeHost.Load()
	if h != nil && h.hwnd != 0 && !h.closed && fgNotifyQueued.CompareAndSwap(false, true) {
		postMessage(h.hwnd, wmAppHostFgChanged, 0, 0)
	}
	return 0
}

func (h *IslandHost) workArea() workAreaDip {
	toDip := func(rc winRect) workAreaDip {
		return workAreaDip{
			h.geo.PxToDip(int(rc.Left)), h.geo.PxToDip(int(rc.Top)),
			h.geo.PxToDip(int(rc.Right)), h.geo.PxToDip(int(rc.Bottom)),
		}
	}
	mon, _, _ := procMonitorFromWindow.Call(h.hwnd, monitorDefaultToNearest)
	if mon != 0 {
		var mi monitorInfo
		mi.Size = uint32(unsafe.Sizeof(mi))
		if r, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); r != 0 {
			if wa := toDip(mi.Work); wa.Width() > 200.0 && wa.Height() > 150.0 {
				return wa
			}
		}
	}
	var rc winRect
	if r, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&rc)), 0); r != 0 {
		return toDip(rc)
	}
	return workAreaDip{0, 0, 1920, 1040}
}

func (h *IslandHost) setTimer(id uintptr, ms int) {
	if h.hwnd != 0 {
		procSetTimer.Call(h.hwnd, id, uintptr(ms), 0)
	}
}

func (h *IslandHost) killTimer(id uintptr) {
	if h.hwnd != 0 {
		procKillTimer.Call(h.hwnd, id)
	}
}

func (h *IslandHost) ensureAnimTimer() {
	if h.hwnd == 0 || h.closed || h.state.HostHidden {
		return
	}
	if !h.spring.NeedsAnimationLoop() {
		h.stopAnimTimer()
		return
	}
	pulseOnly := h.spring.IsPulseOnlyActive()
	if h.animTimerActive && h.animTimerPulseMode == pulseOnly {
		return
	}
	if !h.animTimerActive {
		h.spring.ResetClock(NowMonotonicSec())
	}
	interval := 15
	if pulseOnly {
		interval = 62
	}
	h.setTimer(timerAnim, interval)
	h.animTimerActive = true
	h.animTimerPulseMode = pulseOnly
}

func (h *IslandHost) stopAnimTimer() {
	if h.animTimerActive {
		h.killTimer(timerAnim)
	}
	h.animTimerActive = false
	h.animTimerPulseMode = false
	if !h.state.Expanded && !h.spring.IsAnySpringActive() {
		if h.renderer.StageDipHeight() > CompactPillStageH {
			h.renderAndPresent() // shrink back to the compact pill surface after collapsing
		}
		h.scheduleIdleHibernate()
	}
}

func (h *IslandHost) startCollapseTimer() {
	if h.hwnd == 0 || h.closed || h.collapseTimerActive {
		return
	}
	h.setTimer(timerCollapse, 260)
	h.collapseTimerActive = true
}

func (h *IslandHost) stopCollapseTimer() {
	if h.collapseTimerActive {
		h.killTimer(timerCollapse)
	}
	h.collapseTimerActive = false
}

func (h *IslandHost) startHostHideTimer() {
	if h.hwnd == 0 || h.closed || h.hostHideTimerActive {
		return
	}
	h.setTimer(timerHostHide, 90)
	h.hostHideTimerActive = true
}

func (h *IslandHost) stopHostHideTimer() {
	if h.hostHideTimerActive {
		h.killTimer(timerHostHide)
	}
	h.hostHideTimerActive = false
}

func (h *IslandHost) startExpandedGuard() {
	if !h.expandedGuardActive {
		h.setTimer(timerExpandedGuard, 120)
		h.expandedGuardActive = true
	}
}

func (h *IslandHost) stopExpandedGuard() {
	if h.expandedGuardActive {
		h.killTimer(timerExpandedGuard)
		h.expandedGuardActive = false
	}
}

// syncUITickTimer runs the 1 s tick while visible and a 5 s liveness check
// while hidden.
func (h *IslandHost) syncUITickTimer() {
	if h.hwnd == 0 || h.closed {
		return
	}
	if h.state.HostHidden {
		if h.uiTickActive {
			h.killTimer(timerUITick)
			h.uiTickActive = false
		}
		if !h.hiddenLivenessActive {
			h.setTimer(timerHiddenLiveness, 5000)
			h.hiddenLivenessActive = true
		}
		return
	}
	if h.hiddenLivenessActive {
		h.killTimer(timerHiddenLiveness)
		h.hiddenLivenessActive = false
	}
	if !h.uiTickActive {
		h.setTimer(timerUITick, 1000)
		h.uiTickActive = true
	}
}

func (h *IslandHost) activeSurfaceHeightDip() int {
	if h.state.Expanded || h.spring.TargetExpanded() || h.spring.Frame().ShellH > 42.0 {
		return h.stageDipH
	}
	return CompactPillStageH
}

func (h *IslandHost) scheduleIdleHibernate() {
	if h.hwnd == 0 || h.closed {
		return
	}
	if !h.state.Expanded && !h.spring.IsAnySpringActive() {
		h.setTimer(timerIdleHibernate, 1500)
		h.scheduleSettleTrim()
	}
}

// scheduleSettleTrim arms one working-set trim for an island that never goes
// idle long enough to hibernate: a running TTL countdown redraws the pill
// every second, and rebuilding Direct2D each time would cost more CPU than
// the memory is worth. Direct2D stays alive, so the next frame only faults
// the pages the pill really uses back in.
func (h *IslandHost) scheduleSettleTrim() {
	if h.trimDue && !h.trimTimerActive {
		h.setTimer(timerSettleTrim, 2500)
		h.trimTimerActive = true
	}
}

func (h *IslandHost) settleTrim() {
	h.killTimer(timerSettleTrim)
	h.trimTimerActive = false
	if h.state.Expanded || h.spring.IsAnySpringActive() {
		return // the next collapsed frame arms it again
	}
	h.trimDue = false
	heapCompact()
	debug.FreeOSMemory()
	trimWorkingSet()
}

func (h *IslandHost) cancelIdleHibernate() {
	h.killTimer(timerIdleHibernate)
}

func (h *IslandHost) present() {
	h.renderer.PresentToLayeredWindow(h.hwnd, h.geo.DipToPx(h.geo.WinLeftDip), h.geo.DipToPx(h.geo.WinTopDip))
}

func (h *IslandHost) renderAndPresent() {
	if h.hwnd == 0 || h.closed {
		return
	}
	h.cancelIdleHibernate()
	if !h.renderer.EnsureSurface(h.stageDipW, h.activeSurfaceHeightDip(), h.geo.DPI) {
		return
	}
	if h.renderer.RenderFrame(h.state, h.spring.Frame(), NowUTCMs(), h.hoveredID, h.pressedID) {
		h.present()
	}
	h.scheduleIdleHibernate()
}

func (h *IslandHost) recalibrateCardHeight(skipRetarget bool) {
	m := h.renderer.ComputeLayoutMetrics(h.state)
	prevCardH := h.spring.CardH()
	if need := int(math.Ceil(m.MinWinH)); need > h.stageDipH {
		h.stageDipH = need
	}
	h.spring.SetDimensions(PillW, PillH, CardW, m.CardH)
	if !skipRetarget && h.state.Expanded && math.Abs(m.CardH-prevCardH) >= 0.5 {
		h.spring.SetExpanded(true)
		h.ensureAnimTimer()
	}
	if h.state.HostHidden {
		// Measuring text woke DirectWrite, and a hidden island renders no
		// frame that would put it back to sleep.
		h.scheduleIdleHibernate()
	}
}

func (h *IslandHost) updateGaugeTargets(snap bool) {
	st := h.state
	if st.HostHidden && !snap {
		return
	}
	pct := float64(clampi(st.ContextPct, 0, 100))
	pillW := 4.0
	if st.HasUsage {
		pillW = maxf(4.0, math.Round(h.renderer.LastPillTubeInnerW()*pct/100.0))
	}
	doSnap := snap || !st.HasGaugeRendered
	if st.Expanded && !st.HostHidden {
		m := h.renderer.ComputeLayoutMetrics(st)
		heroW, ttlW := 6.0, 0.0
		if st.HasUsage {
			heroW = maxf(8.0, math.Round(m.HeroTubeInnerW*pct/100.0))
		}
		if liveTTL := st.ComputeLiveTTL(NowUTCMs()); liveTTL > 0 {
			ttlW = maxf(4.0, math.Round(m.TTLTrackInnerW*ttlFillRatio(liveTTL, st.TTLMax)))
		}
		h.spring.SetGaugeTargets(pillW, heroW, ttlW, doSnap, true)
	} else {
		h.spring.SetGaugeTargets(pillW, 0, 0, doSnap, false)
	}
	st.HasGaugeRendered = true
	if h.spring.NeedsAnimationLoop() {
		h.ensureAnimTimer()
	}
}

// ttlFillRatio is the filled share of the TTL track in [0, 1].
func ttlFillRatio(liveTTL, ttlMax int) float64 {
	if liveTTL <= 0 || ttlMax <= 0 {
		return 0
	}
	return minf(1.0, float64(liveTTL)/float64(ttlMax))
}

func (h *IslandHost) moveWindow() {
	if h.hwnd != 0 {
		setWindowPos(h.hwnd, 0, h.geo.DipToPx(h.geo.WinLeftDip), h.geo.DipToPx(h.geo.WinTopDip), 0, 0,
			swpNoSize|swpNoZOrder|swpNoActivate)
	}
}

func (h *IslandHost) snapWindowTo(tx, ty float64) {
	h.spring.SnapWindowTo(h.geo.WinLeftDip, h.geo.WinTopDip, tx, ty, true)
	h.ensureAnimTimer()
}

func (h *IslandHost) positionWindow(pos string, animate bool) {
	tx, ty := h.workArea().dockTarget(pos, float64(h.stageDipW))
	if animate {
		h.snapWindowTo(tx, ty)
		return
	}
	h.geo.WinLeftDip, h.geo.WinTopDip = tx, ty
	h.spring.SnapWindowTo(tx, ty, tx, ty, false)
	h.moveWindow()
}

func (h *IslandHost) tryMagneticEdgeSnap() {
	if tx, ty, ok := h.workArea().magneticSnapTarget(h.geo.WinLeftDip, h.geo.WinTopDip, float64(h.stageDipW)); ok {
		h.snapWindowTo(tx, ty)
	}
}

func (h *IslandHost) clientCursorDip() (x, y float64, ok bool) {
	pt, ok := cursorPos()
	if !ok {
		return 0, 0, false
	}
	procScreenToClient.Call(h.hwnd, uintptr(unsafe.Pointer(&pt)))
	return h.geo.PxToDip(int(pt.X)), h.geo.PxToDip(int(pt.Y)), true
}

func (h *IslandHost) hitTestDip(x, y float64) HitID {
	return h.renderer.HitTest(float32(x), float32(y), h.spring.Frame())
}

func (h *IslandHost) hitTestLParam(lParam uintptr) HitID {
	pt := lParamPoint(lParam)
	return h.hitTestDip(h.geo.PxToDip(int(pt.X)), h.geo.PxToDip(int(pt.Y)))
}

func (h *IslandHost) cursorInsideShell() bool {
	if h.hwnd == 0 || h.state.HostHidden || !isWindowVisible(h.hwnd) {
		return false
	}
	x, y, ok := h.clientCursorDip()
	return ok && h.spring.IsLocalPointInside(x, y, 8.0)
}

// autoCollapseAllowed reports whether nothing pins the expanded card open.
func (h *IslandHost) autoCollapseAllowed() bool {
	return h.state.ViewMode != ViewModePinned && !h.state.ContextOpen && !h.copyCtrl.IsPending()
}

func (h *IslandHost) scheduleCollapseIfPointerOutside() {
	if !h.state.Expanded || !h.autoCollapseAllowed() || NowUTCMs() < h.state.FocusHoldUntilMs {
		return
	}
	if !h.cursorInsideShell() {
		h.startCollapseTimer()
	}
}

func (h *IslandHost) endPeek() {
	if !h.state.Expanded && h.state.Peeking {
		h.state.Peeking = false
		h.spring.SetPeek(false)
		h.ensureAnimTimer()
	}
}

func (h *IslandHost) setExpanded(expand bool) {
	st := h.state
	if expand && st.ViewMode == ViewModePillOnly {
		return
	}
	if st.Expanded == expand {
		return
	}
	h.clearTooltip()
	st.Expanded = expand
	st.Peeking = false
	if expand {
		h.trimDue = true
		if st.ViewMode != ViewModePinned {
			h.startExpandedGuard()
		}
		h.updateGaugeTargets(true)
		h.recalibrateCardHeight(true)
	} else {
		h.hoveredID = HitNone
		st.FocusHoldUntilMs = 0
		st.EndFocusCollapse()
		h.stopCollapseTimer()
		h.stopExpandedGuard()
	}
	h.spring.SetExpanded(expand)
	h.ensureAnimTimer()
	h.renderAndPresent()
	if expand {
		h.refreshHoverAndTooltip()
	}
}

// toggleLockedOpen flips the pinned-card mode without changing Expanded.
func (h *IslandHost) toggleLockedOpen() {
	h.state.RestorePillOnlyOnCollapse = false
	if h.state.ViewMode != ViewModePinned {
		h.state.ViewMode = ViewModePinned
		h.stopExpandedGuard()
		return
	}
	h.state.ViewMode = ViewModeDynamic
	if h.state.Expanded {
		h.startExpandedGuard()
	}
	h.scheduleCollapseIfPointerOutside()
}

func (h *IslandHost) processImagePath(pid uint32) string {
	proc, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if proc == 0 {
		return ""
	}
	defer procCloseHandle.Call(proc)
	n := uint32(len(h.pathBuf))
	r, _, _ := procQueryFullProcessImageNameW.Call(proc, 0, uintptr(unsafe.Pointer(&h.pathBuf[0])), uintptr(unsafe.Pointer(&n)))
	if r == 0 || int(n) > len(h.pathBuf) {
		return ""
	}
	return syscall.UTF16ToString(h.pathBuf[:n])
}

// isHostForegroundActive reports whether Antigravity or the island itself
// owns the foreground window.
func (h *IslandHost) isHostForegroundActive() bool {
	fg := getForegroundWindow()
	if fg == 0 {
		return false
	}
	if fg == h.hwnd {
		return true
	}
	pid := windowPID(fg)
	if pid == 0 {
		return false
	}
	if pid == uint32(syscall.Getpid()) {
		return true
	}
	if iconic, _, _ := procIsIconic.Call(fg); iconic != 0 {
		return false
	}
	return IsHostProcessImagePath(h.processImagePath(pid))
}

func (h *IslandHost) attachForegroundWatcher() {
	h.detachForegroundWatcher()
	hook := func(first, last uintptr) uintptr {
		r, _, _ := procSetWinEventHook.Call(first, last, 0, winEventCallback, 0, 0, wineventSkipOwnProcess)
		return r
	}
	h.fgHook = hook(eventSystemForeground, eventSystemForeground)
	h.minHook = hook(eventSystemMinimizeStart, eventSystemMinimizeEnd)
}

func (h *IslandHost) detachForegroundWatcher() {
	for _, hook := range [...]*uintptr{&h.fgHook, &h.minHook} {
		if *hook != 0 {
			procUnhookWinEvent.Call(*hook)
			*hook = 0
		}
	}
	fgNotifyQueued.Store(false)
}

func (h *IslandHost) hideForBackground() {
	st := h.state
	if st.IsDemoMode || !st.HostOnly || st.ContextOpen || st.IsDragging || h.isHostForegroundActive() {
		return
	}
	h.killTimer(timerExpand)
	h.stopCollapseTimer()
	h.hoveredID = HitNone
	h.clearTooltip()
	if st.Peeking {
		st.Peeking = false
		h.spring.SetPeek(false)
	}
	if st.Expanded && st.ViewMode != ViewModePinned {
		h.setExpanded(false)
		h.spring.SnapShell(false)
	}
	h.spring.SetBusyPulse(false)
	h.spring.PauseGaugeSprings()
	h.stopAnimTimer()
	h.cancelIdleHibernate()
	h.renderer.HibernateD2D()
	h.trimDue = true
	st.HostHidden = true
	h.syncUITickTimer()
	procShowWindow.Call(h.hwnd, swHide)
}

func (h *IslandHost) applyTopmost(topmost bool) {
	setZOrder(h.hwnd, topmost)
	h.appliedTopmost = topmost
}

// revealFromHidden shows the window without activating it and repaints.
func (h *IslandHost) revealFromHidden(topmost bool) {
	h.state.HostHidden = false
	procShowWindow.Call(h.hwnd, swShowNA)
	h.applyTopmost(topmost)
	h.syncUITickTimer()
	h.updateGaugeTargets(true)
	h.spring.SetBusyPulse(h.state.IsBusy)
	h.renderAndPresent()
	h.ensureAnimTimer()
}

// syncHostVisibility applies the hostOnly rule: the island shows only while
// Antigravity is in the foreground and otherwise hides after 90 ms, or at
// once when immediate.
func (h *IslandHost) syncHostVisibility(immediate bool) {
	st := h.state
	if st.IsDemoMode {
		h.stopHostHideTimer()
		st.HostHidden = false
		h.syncUITickTimer()
		return
	}
	if st.HostOnly && !st.ContextOpen && !st.IsDragging && !h.isHostForegroundActive() {
		if st.HostHidden {
			return
		}
		if immediate {
			h.stopHostHideTimer()
			h.hideForBackground()
		} else {
			h.startHostHideTimer()
		}
		return
	}
	h.stopHostHideTimer()
	wantTop := st.HostOnly || st.Topmost
	if st.HostHidden {
		h.revealFromHidden(wantTop)
	} else if h.appliedTopmost != wantTop {
		h.applyTopmost(wantTop)
	}
}

// parentAlive closes the island after two consecutive checks find the
// launching process gone. It returns false once the window is destroyed.
func (h *IslandHost) parentAlive() bool {
	if h.state.IsDemoMode || h.cfg.ParentPID <= 1 {
		return true
	}
	if IsProcessAlive(h.cfg.ParentPID) {
		h.state.ParentDeadStreak = 0
		return true
	}
	h.state.ParentDeadStreak++
	if h.state.ParentDeadStreak < 2 {
		return true
	}
	h.state.CloseReason = "parent_gone"
	destroyWindow(h.hwnd)
	return false
}

const apiPostTimeoutMs = 2500

// postAPI sends payload to the sidecar. cb, when set, runs later on the UI
// thread (immediately with nil when there is no sidecar).
func (h *IslandHost) postAPI(route string, payload map[string]any, timeoutMs int, cb postCallback) {
	if h.state.IsDemoMode || h.net == nil {
		if cb != nil {
			cb(nil)
		}
		return
	}
	body, err := json.Marshal(payload)
	if err != nil {
		LogCrash("Host.PostAPI", err.Error())
		if cb != nil {
			cb(nil)
		}
		return
	}
	reqID := 0 // untagged: the client reports no result
	if cb != nil {
		h.nextPostID++
		reqID = h.nextPostID
		h.pendingPosts[reqID] = cb
	}
	h.net.PostJSONTaggedAsync(reqID, route, string(body), timeoutMs)
}

// persistBool saves one preference with at most one request in flight.
// onSettled receives the last response once nothing else is queued.
func (h *IslandHost) persistBool(p *SingleFlightBoolPersist, action string, enabled bool, onSettled postCallback) {
	if h.state.IsDemoMode {
		return
	}
	var send func(v bool)
	send = func(v bool) {
		h.postAPI("/api/popout", map[string]any{"action": action, "enabled": v}, apiPostTimeoutMs, func(res map[string]any) {
			if next, ok := p.CompleteAndNext(); ok {
				send(next)
			} else if onSettled != nil {
				onSettled(res)
			}
		})
	}
	if v, now := p.RequestPersist(enabled); now {
		send(v)
	}
}

func (h *IslandHost) nudge(impulse float64) {
	h.spring.PulseNudge(impulse)
	h.ensureAnimTimer()
}

func (h *IslandHost) setShowQuota(enabled bool) {
	changed := h.state.ShowQuota != enabled
	h.state.ShowQuota = enabled
	h.recalibrateCardHeight(false)
	h.persistBool(&h.state.ShowQuotaPersist, "setShowQuota", enabled, nil)
	if changed && !h.state.HostHidden {
		h.nudge(70.0)
	}
	h.renderAndPresent()
}

func (h *IslandHost) setHostOnly(enabled bool) {
	changed := h.state.HostOnly != enabled
	h.state.HostOnly = enabled
	h.syncHostVisibility(true)
	h.persistBool(&h.state.HostOnlyPersist, "setHostOnly", enabled, nil)
	if changed && !h.state.HostHidden {
		h.nudge(70.0)
	}
	h.renderAndPresent()
}

func (h *IslandHost) setAutoLaunch(enabled bool) {
	changed := h.state.AutoLaunch != enabled
	h.state.AutoLaunch = enabled
	h.persistBool(&h.state.AutoLaunchPersist, "setAutoLaunch", enabled, func(res map[string]any) {
		// The sidecar answers with the value it actually saved.
		if jAsBool(res["ok"], false) {
			h.state.AutoLaunch = jAsBool(res["autoLaunch"], h.state.AutoLaunch)
		}
	})
	if changed && !h.state.HostHidden {
		h.nudge(60.0)
	}
}

func (h *IslandHost) selectTheme(palette, mode string) {
	key := palette + ":" + mode
	if !HasThemeKey(key) {
		return
	}
	h.state.ThemeKey = key
	h.recalibrateCardHeight(false)
	h.renderAndPresent()
	h.postAPI("/api/popout", map[string]any{"action": "setTheme", "theme": mode, "palette": palette}, apiPostTimeoutMs, nil)
}

func (h *IslandHost) requestQuotaRefresh(reason string) {
	if h.state.IsDemoMode || h.net == nil || h.state.QuotaRefreshing {
		return
	}
	if reason != "manual" && h.state.QuotaManualOnly {
		return
	}
	h.state.QuotaRefreshing = true
	h.renderAndPresent()
	h.postAPI("/api/quota", map[string]any{"refresh": true, "reason": reason}, 18000, func(res map[string]any) {
		h.state.QuotaRefreshing = false
		if q, present := res["quota"]; present && jAsBool(res["ok"], false) {
			quota, _ := jsonObject(q)
			h.state.ApplyQuotaJSON(quota)
			h.recalibrateCardHeight(false)
		}
		h.renderAndPresent()
	})
}

// pollLegacyTelemetry rebuilds a snapshot from the three older endpoints of
// sidecars without /api/island-state. A newer poll supersedes this one.
func (h *IslandHost) pollLegacyTelemetry() {
	if h.state.IsDemoMode || h.net == nil {
		return
	}
	h.legacyPollGen++
	gen := h.legacyPollGen
	post := func(route string, payload map[string]any, next postCallback) {
		h.postAPI(route, payload, apiPostTimeoutMs, func(res map[string]any) {
			if gen == h.legacyPollGen {
				next(res)
			}
		})
	}
	scoped := func(convID string) map[string]any {
		body := map[string]any{"scope": "conversation"}
		if convID != "" {
			body["conversationId"] = convID
		}
		return body
	}
	post("/api/popout", map[string]any{"action": "status"}, func(status map[string]any) {
		if !jAsBool(status["ok"], false) {
			h.handleNetError()
			return
		}
		post("/api/watchdog", scoped(h.state.ResolveTargetConvID()), func(wd map[string]any) {
			pick := h.state.PickConversationFromWatchdog(wd, status)
			post("/api/cache-diag", scoped(pick.BestID), func(kv map[string]any) {
				merged, err := json.Marshal(h.state.BuildLegacyMergedSnapshot(status, pick, kv))
				if err != nil {
					LogCrash("Host.LegacyPoll", err.Error())
					return
				}
				h.applySnapshot(string(merged))
			})
		})
	})
}

func (h *IslandHost) handleNetError() {
	h.state.ConsecutiveErrors++
	if h.cfg.ParentPID > 1 {
		h.parentAlive()
	} else if h.state.ConsecutiveErrors >= 12 {
		h.state.CloseReason = "net_gone"
		destroyWindow(h.hwnd)
	}
}

func (h *IslandHost) applySnapshot(payload string) {
	st := h.state
	prevSub, prevQuota := st.HasVisibleSubtitle(), st.ShouldShowQuotaRow()
	nowMs := NowUTCMs()
	oc := st.ApplySnapshotJSON(payload, nowMs)
	if !oc.Applied {
		return
	}
	if oc.TargetConvChanged || oc.LangChanged {
		h.applyCopyEffect(h.copyCtrl.OnContextChanged(st))
	}
	if oc.TopmostChanged && !st.HostOnly {
		h.applyTopmost(st.Topmost)
	}
	if oc.HostOnlyChanged {
		h.syncHostVisibility(true)
	}
	if oc.FocusRequested {
		h.raiseForFocusRequest(nowMs)
	}
	rowsChanged := prevSub != st.HasVisibleSubtitle() || prevQuota != st.ShouldShowQuotaRow()
	if oc.ThemeChanged || oc.LangChanged || oc.ShowQuotaChanged || rowsChanged {
		h.recalibrateCardHeight(false)
	}
	if oc.NudgeImpulse > 0.0 {
		h.spring.PulseNudge(oc.NudgeImpulse)
	}
	h.spring.SetBusyPulse(st.IsBusy && !st.HostHidden)
	h.updateGaugeTargets(oc.LangChanged)
	if st.CheckQuotaResetCrossed(nowMs) {
		h.requestQuotaRefresh("reset_crossed")
	}
	if st.HostHidden {
		return
	}
	h.renderAndPresent()
	if oc.TargetConvChanged || oc.TitleChanged || oc.LangChanged || oc.ShowQuotaChanged || rowsChanged {
		h.refreshHoverAndTooltip()
	}
	h.ensureAnimTimer()
}

// raiseForFocusRequest answers "show the island" from the dashboard: raise it
// above other windows without taking focus and hold the card open for 2.5 s.
func (h *IslandHost) raiseForFocusRequest(nowMs int64) {
	h.stopHostHideTimer()
	h.stopCollapseTimer()
	if h.state.HostHidden {
		h.state.HostHidden = false
		procShowWindow.Call(h.hwnd, swShowNA)
		h.syncUITickTimer()
	}
	h.applyTopmost(true)
	if !h.state.HostOnly && !h.state.Topmost {
		h.applyTopmost(false) // back to the normal band, now at its top
	}
	h.state.BeginFocusExpand()
	h.state.FocusHoldUntilMs = nowMs + 2500
	h.setExpanded(true)
}

func (h *IslandHost) handleNetEvents() {
	if h.net == nil || h.closed {
		return
	}
	for _, ev := range h.net.DrainEvents() {
		if h.closed {
			return
		}
		switch ev.Kind {
		case NetEventSnapshot:
			h.applySnapshot(ev.Payload)
		case NetEventLegacyFallback:
			h.pollLegacyTelemetry()
		case NetEventError:
			h.handleNetError()
		case NetEventPostResult:
			cb, ok := h.pendingPosts[ev.ReqID]
			if !ok {
				break
			}
			delete(h.pendingPosts, ev.ReqID)
			var res map[string]any
			if ev.OK {
				res, _ = parseSnapshotObject(ev.Payload)
			}
			cb(res)
		}
	}
}

func (h *IslandHost) applyCopyEffect(eff CopyUIEffect) {
	if h.hwnd == 0 || h.closed {
		return
	}
	if eff.StopDeadlineTimer {
		h.killTimer(timerCopyDeadline)
		h.copyDeadlineOpSeq = 0
	}
	if eff.StopCollapseTimer {
		h.stopCollapseTimer()
	}
	needRender := false
	if eff.ClearFlash {
		h.killTimer(timerBtnFeedback)
		if h.state.FlashedBtn != FlashButtonNone || h.state.FlashText != "" {
			h.state.FlashedBtn = FlashButtonNone
			h.state.FlashText = ""
			needRender = true
		}
	}
	if eff.HasFlash {
		h.state.FlashedBtn = eff.FlashBtn
		h.state.FlashText = eff.FlashText
		if eff.IsBusyFlash {
			h.killTimer(timerBtnFeedback)
		} else {
			h.setTimer(timerBtnFeedback, 1600)
		}
		if eff.FocusHoldMs > 0 {
			h.state.FocusHoldUntilMs = max(h.state.FocusHoldUntilMs, NowUTCMs()+eff.FocusHoldMs)
		}
		needRender = true
	}
	if needRender {
		h.renderAndPresent()
	}
	if eff.StartDeadlineTimer && eff.Request.OpSeq > 0 {
		h.copyDeadlineOpSeq = eff.Request.OpSeq
		h.setTimer(timerCopyDeadline, max(500, eff.DeadlineMs))
	}
	if eff.StartRequest {
		opSeq := eff.Request.OpSeq
		h.postAPI(eff.Request.Route, eff.Request.Payload, eff.Request.TimeoutMs, func(res map[string]any) {
			if !h.closed {
				h.applyCopyEffect(h.copyCtrl.OnHTTPResponse(opSeq, res, h.state, h.copyToClipboard))
			}
		})
	}
	if eff.ScheduleCollapseCheck {
		h.scheduleCollapseIfPointerOutside()
	}
}
