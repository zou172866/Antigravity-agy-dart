//go:build windows && (amd64 || arm64)

package islandwin

import (
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// copyToClipboard writes text as CF_UNICODETEXT, retrying briefly while
// another process holds the clipboard.
func (h *IslandHost) copyToClipboard(text string) bool {
	if text == "" {
		return false
	}
	for attempt := 0; attempt < clipboardAttempts; attempt++ {
		if r, _, _ := procOpenClipboard.Call(h.hwnd); r != 0 {
			defer procCloseClipboard.Call()
			return setClipboardText(text)
		}
		time.Sleep(clipboardRetryWait)
	}
	return false
}

// setClipboardText replaces the contents of the already opened clipboard.
func setClipboardText(text string) bool {
	u16, err := syscall.UTF16FromString(text)
	if err != nil {
		return false // embedded NUL
	}
	procEmptyClipboard.Call()
	mem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(u16)*2))
	if mem == 0 {
		return false
	}
	dst, _, _ := procGlobalLock.Call(mem)
	if dst == 0 {
		procGlobalFree.Call(mem)
		return false
	}
	copy(unsafe.Slice((*uint16)(uptr(dst)), len(u16)), u16)
	procGlobalUnlock.Call(mem)
	if r, _, _ := procSetClipboardData.Call(cfUnicodeText, mem); r == 0 {
		procGlobalFree.Call(mem) // Windows owns the memory only on success
		return false
	}
	return true
}

func (h *IslandHost) postKeepalive(fields map[string]any) {
	h.renderAndPresent()
	fields["action"] = "setTtlKeepalive"
	if cid := h.state.ResolveTargetConvID(); cid != "" {
		fields["conversationId"] = cid
	}
	h.postAPI("/api/watchdog/action", fields, apiPostTimeoutMs, nil)
}

func (h *IslandHost) stepKeepaliveMax(delta int) {
	next := h.state.KeepaliveMax + delta
	if next < 1 || next > 20 {
		return
	}
	h.state.KeepaliveMax = next
	h.state.KeepaliveOn = true
	h.postKeepalive(map[string]any{"maxCount": next})
}

func (h *IslandHost) toggleAutoFollow() {
	st := h.state
	prev := st.ResolveTargetConvID()
	st.AutoFollow = !st.AutoFollow
	st.LockedConvID = ""
	if !st.AutoFollow && IsValidTargetConvID(st.ActiveConvID) {
		st.LockedConvID = trimASCII(st.ActiveConvID)
	}
	if st.ResolveTargetConvID() != prev {
		h.applyCopyEffect(h.copyCtrl.OnContextChanged(st))
	}
	h.renderAndPresent()
	h.refreshHoverAndTooltip()
	if !st.IsDemoMode && h.net != nil {
		h.net.UpdateStreamTarget(st.AutoFollow, st.LockedConvID)
	}
}

func (h *IslandHost) triggerCopy(btn FlashButtonID) {
	h.applyCopyEffect(h.copyCtrl.Trigger(btn, h.state, h.net != nil, h.copyToClipboard))
}

func (h *IslandHost) handleControlClick(id HitID) {
	st := h.state
	switch id {
	case HitAutoFollowBtn:
		h.toggleAutoFollow()
	case HitKeepaliveToggleBtn:
		st.KeepaliveOn = !st.KeepaliveOn
		h.postKeepalive(map[string]any{"enabled": st.KeepaliveOn})
	case HitKeepaliveMinusBtn:
		h.stepKeepaliveMax(-1)
	case HitKeepalivePlusBtn:
		h.stepKeepaliveMax(1)
	case HitQuotaToggleBtn:
		h.setShowQuota(!st.ShowQuota)
	case HitHostOnlyBtn:
		h.setHostOnly(!st.HostOnly)
	case HitLockExpandBtn:
		h.toggleLockedOpen()
		h.renderAndPresent()
	case HitThemeBtn:
		h.showThemeMenu()
	case HitRefreshBtn:
		if !st.IsDemoMode && h.net != nil {
			h.net.FetchSnapshotNowAsync(false)
			if st.ShowQuota && st.QuotaAvailable {
				h.requestQuotaRefresh("manual")
			}
		}
		h.nudge(120.0)
	case HitCloseBtn:
		destroyWindow(h.hwnd)
	case HitQuotaRow:
		h.requestQuotaRefresh("manual")
		h.nudge(90.0)
	case HitCopyPromptBtn:
		h.triggerCopy(FlashButtonCopyPrompt)
	case HitCopyBriefBtn:
		h.triggerCopy(FlashButtonCopyBrief)
	case HitCopyCompactBtn:
		h.triggerCopy(FlashButtonCopyCompact)
	}
}

// createTooltipWindow runs on the first hover, so comctl32 is never loaded
// for an island nobody points at.
func (h *IslandHost) createTooltipWindow() bool {
	if h.hwnd == 0 || procInitCommonControlsEx.Find() != nil {
		return false
	}
	icc := initCommonControlsEx{ICC: iccWin95Classes}
	icc.Size = uint32(unsafe.Sizeof(icc))
	procInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		wsExTopmost|wsExNoActivate,
		uintptr(unsafe.Pointer(mustUTF16Ptr("tooltips_class32"))), 0,
		wsPopup|ttsNoPrefix|ttsAlwaysTip,
		cwUseDefault, cwUseDefault, cwUseDefault, cwUseDefault,
		h.hwnd, 0, h.hinst, 0)
	if hwnd == 0 {
		return false
	}
	setZOrder(hwnd, true)
	procSendMessageW.Call(hwnd, ttmSetMaxTipWidth, 0, tooltipMaxWidthPx)
	if r, _, _ := procSendMessageW.Call(hwnd, ttmAddToolW, 0, uintptr(unsafe.Pointer(h.toolInfo("")))); r == 0 {
		destroyWindow(hwnd)
		return false
	}
	h.tooltipHwnd = hwnd
	return true
}

func (h *IslandHost) toolInfo(text string) *toolInfoW {
	text, _, _ = strings.Cut(text, "\x00") // conversation titles are untrusted
	ti := &toolInfoW{Flags: ttfIDIsHWnd | ttfSubclass, HWnd: h.hwnd, ID: h.hwnd, Text: mustUTF16Ptr(text)}
	ti.Size = uint32(unsafe.Sizeof(*ti))
	return ti
}

func (h *IslandHost) setTooltipText(text string) {
	procSendMessageW.Call(h.tooltipHwnd, ttmUpdateTipTextW, 0, uintptr(unsafe.Pointer(h.toolInfo(text))))
}

func (h *IslandHost) popTooltip() {
	procSendMessageW.Call(h.tooltipHwnd, ttmPop, 0, 0)
}

func (h *IslandHost) clearTooltip() {
	hadAny := h.lastTooltipHit != HitNone || h.lastTooltipText != ""
	h.lastTooltipHit = HitNone
	h.lastTooltipText = ""
	if h.tooltipHwnd != 0 && hadAny {
		h.popTooltip()
		h.setTooltipText("")
	}
}

func (h *IslandHost) updateTooltip(hit HitID) {
	next := h.renderer.GetTooltipText(hit, h.state)
	if hit == h.lastTooltipHit && next == h.lastTooltipText {
		return
	}
	if h.tooltipHwnd == 0 {
		if next == "" {
			h.lastTooltipHit = hit
			h.lastTooltipText = ""
			return
		}
		if !h.createTooltipWindow() {
			return
		}
	}
	if next == "" || (hit != h.lastTooltipHit && h.lastTooltipText != "") {
		h.popTooltip()
	}
	h.lastTooltipHit = hit
	h.lastTooltipText = next
	h.setTooltipText(next)
}

func (h *IslandHost) refreshHoverAndTooltip() {
	if h.hwnd == 0 || h.closed || h.state.HostHidden || !isWindowVisible(h.hwnd) {
		h.hoveredID = HitNone
		h.clearTooltip()
		return
	}
	x, y, ok := h.clientCursorDip()
	if !ok {
		return
	}
	hit := h.hitTestDip(x, y)
	changed := hit != h.hoveredID
	h.hoveredID = hit
	if hit == HitNone {
		h.clearTooltip()
	} else {
		h.updateTooltip(hit)
	}
	if changed {
		h.renderAndPresent()
	}
}

func (h *IslandHost) createHostWindow() bool {
	registerCallbacks()
	h.hinst, _, _ = procGetModuleHandleW.Call(0)
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	wc := wndClassExW{
		Style:     csDblClks,
		WndProc:   wndProcCallback,
		Instance:  h.hinst,
		Cursor:    cursor,
		ClassName: mustUTF16Ptr(hostWndClassName),
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	// Fails harmlessly when an earlier host of this process registered it.
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	ex := uintptr(wsExLayered | wsExToolWindow | wsExNoActivate)
	if h.state.HostOnly || h.state.Topmost {
		ex |= wsExTopmost
	}
	if !activeHost.CompareAndSwap(nil, h) {
		return false // one island window per process
	}
	hwnd, _, _ := procCreateWindowExW.Call(ex,
		uintptr(unsafe.Pointer(wc.ClassName)),
		uintptr(unsafe.Pointer(mustUTF16Ptr(hostWndTitle))),
		wsPopup,
		0, 0, uintptr(h.stageDipW), uintptr(h.stageDipH),
		0, 0, h.hinst, 0)
	h.hwnd = hwnd
	if hwnd == 0 {
		activeHost.CompareAndSwap(h, nil)
		return false
	}
	h.geo.DPI = queryWindowDPI(hwnd)
	return true
}

func (h *IslandHost) wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmMouseActivate:
		if m := highWord(lParam); h.allowActivation || m == wmRButtonDown || m == wmRButtonUp {
			return maActivate
		}
		return maNoActivate

	case wmSetCursor:
		if lowWord(lParam) == htClient {
			id := uintptr(idcSizeAll)
			if h.renderer.IsHandCursorHit(h.hoveredID) {
				id = idcHand
			}
			cur, _, _ := procLoadCursorW.Call(0, id)
			procSetCursor.Call(cur)
			return 1
		}

	case wmMouseMove:
		h.onMouseMove(lParam)
		return 0

	case wmMouseLeave:
		h.onMouseLeave()
		return 0

	case wmLButtonDown:
		h.onLeftDown(h.hitTestLParam(lParam))
		return 0

	case wmLButtonDblClk:
		h.onDoubleClick(h.hitTestLParam(lParam))
		return 0

	case wmLButtonUp:
		h.onLeftUp(lParam)
		return 0

	case wmCaptureChanged:
		if h.geo.DragPending {
			h.geo.DragPending = false
			h.geo.DragMoved = false
			h.state.IsDragging = false
			h.syncHostVisibility(false)
		}
		if h.pressedID != HitNone {
			h.pressedID = HitNone
			h.renderAndPresent()
		}
		return 0

	case wmRButtonUp:
		if h.hitTestLParam(lParam) != HitNone {
			pt := lParamPoint(lParam)
			procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
			h.showContextMenu(pt)
		}
		return 0

	case wmActivate:
		if lowWord(wParam) == waInactive {
			h.killTimer(timerExpand)
			h.endPeek()
			h.scheduleCollapseIfPointerOutside()
		}
		return 0

	case wmDpiChanged:
		var suggested *winRect
		if lParam != 0 {
			suggested = (*winRect)(uptr(lParam))
		}
		if ApplyMixedDpiChange(&h.geo, highWord(wParam), suggested) {
			h.spring.SetWindowPositionImmediate(h.geo.WinLeftDip, h.geo.WinTopDip)
			h.destroyPaletteDots() // the next menu rebuilds them at the new size
			h.trimDue = true
			h.renderAndPresent()
		}
		return 0

	case wmTimer:
		h.onTimer(wParam)
		return 0

	case wmAppNetEvent:
		h.handleNetEvents()
		return 0

	case wmAppHostFgChanged:
		fgNotifyQueued.Store(false)
		h.syncHostVisibility(false)
		return 0

	case wmClose:
		destroyWindow(hwnd)
		return 0

	case wmDestroy:
		h.shutdown(true)
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func (h *IslandHost) onMouseMove(lParam uintptr) {
	if !h.trackingMouseLeave {
		tme := trackMouseEvent{Flags: tmeLeave, HWndTrack: h.hwnd}
		tme.Size = uint32(unsafe.Sizeof(tme))
		procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
		h.trackingMouseLeave = true
	}
	if h.geo.DragPending {
		cur, ok := cursorPos()
		if !ok {
			return
		}
		if target, moved := StepMixedDpiDragMove(&h.geo, cur); moved {
			h.state.IsDragging = true
			h.spring.SetWindowPositionImmediate(h.geo.WinLeftDip, h.geo.WinTopDip)
			setWindowPos(h.hwnd, 0, int(target.X), int(target.Y), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
		}
		return
	}

	st := h.state
	hit := h.hitTestLParam(lParam)
	inside := hit != HitNone
	if inside && !h.pointerInsideShell {
		h.pointerInsideShell = true
		h.stopCollapseTimer()
		st.FocusHoldUntilMs = 0
		if !st.Expanded && st.ViewMode != ViewModePillOnly {
			st.Peeking = true
			h.spring.SetPeek(true)
			h.ensureAnimTimer()
			h.setTimer(timerExpand, 115)
		}
	} else if !inside && h.pointerInsideShell {
		h.onPointerLeftShell()
	}
	if hit != h.hoveredID {
		h.hoveredID = hit
		h.updateTooltip(hit)
		h.renderAndPresent()
	}
}

func (h *IslandHost) onPointerLeftShell() {
	h.pointerInsideShell = false
	h.killTimer(timerExpand)
	h.endPeek()
	if h.state.Expanded && h.autoCollapseAllowed() {
		h.startCollapseTimer()
	}
}

func (h *IslandHost) onMouseLeave() {
	h.trackingMouseLeave = false
	h.onPointerLeftShell()
	hadHover := h.hoveredID != HitNone
	h.hoveredID = HitNone
	h.clearTooltip()
	if hadHover {
		h.renderAndPresent()
	}
}

func (h *IslandHost) pressControl(hit HitID) {
	procSetCapture.Call(h.hwnd)
	h.pressedID = hit
	h.renderAndPresent()
}

func (h *IslandHost) onLeftDown(hit HitID) {
	if hit == HitNone {
		return
	}
	if hit != HitShell && hit != HitSubtitle {
		h.pressControl(hit)
		return
	}
	procSetCapture.Call(h.hwnd)
	h.clearTooltip()
	h.killTimer(timerExpand)
	h.stopCollapseTimer()
	h.endPeek()
	h.spring.CancelWindowSnap()
	start, _ := cursorPos()
	var rc winRect
	if r, _, _ := procGetWindowRect.Call(h.hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 {
		BeginMixedDpiDrag(&h.geo, start, &rc)
		h.spring.SetWindowPositionImmediate(h.geo.WinLeftDip, h.geo.WinTopDip)
	} else {
		BeginMixedDpiDrag(&h.geo, start, nil)
	}
}

func (h *IslandHost) onDoubleClick(hit HitID) {
	switch hit {
	case HitShell, HitSubtitle:
		h.killTimer(timerExpand)
		h.stopCollapseTimer()
		h.toggleLockedOpen()
		if h.state.ViewMode == ViewModePinned {
			h.setExpanded(true)
		}
		h.renderAndPresent()
	case HitKeepaliveMinusBtn, HitKeepalivePlusBtn, HitCopyPromptBtn, HitCopyBriefBtn,
		HitCopyCompactBtn, HitRefreshBtn, HitQuotaRow:
		// Repeatable controls honor rapid clicks; toggle, menu and close
		// controls ignore the second click so it cannot undo the first.
		h.pressControl(hit)
	}
}

func (h *IslandHost) onLeftUp(lParam uintptr) {
	clicked := h.pressedID
	wasDrag, moved := h.geo.DragPending, h.geo.DragMoved
	h.pressedID = HitNone
	h.geo.DragPending = false
	h.geo.DragMoved = false
	if wasDrag {
		h.state.IsDragging = false
	}
	if c, _, _ := procGetCapture.Call(); c == h.hwnd {
		procReleaseCapture.Call()
	}
	if clicked != HitNone {
		released := h.hitTestLParam(lParam)
		h.renderAndPresent()
		if released == clicked {
			h.handleControlClick(clicked)
		}
		return
	}
	if !wasDrag {
		return
	}
	h.syncHostVisibility(false)
	if moved {
		h.tryMagneticEdgeSnap()
	}
	if !moved && !h.state.Expanded {
		if h.state.ViewMode == ViewModePillOnly {
			h.state.ViewMode = ViewModeDynamic
		}
		h.setExpanded(true)
	} else {
		h.scheduleCollapseIfPointerOutside()
	}
}

func (h *IslandHost) onTimer(id uintptr) {
	switch id {
	case timerAnim:
		h.onAnimTick()
	case timerUITick:
		h.onUITick()
	case timerHiddenLiveness:
		if h.parentAlive() {
			h.syncHostVisibility(false)
		}
	case timerExpand:
		h.killTimer(timerExpand)
		if h.cursorInsideShell() && h.state.ViewMode != ViewModePillOnly {
			h.setExpanded(true)
		} else {
			h.endPeek()
		}
	case timerCollapse:
		h.stopCollapseTimer()
		if h.autoCollapseAllowed() && !h.cursorInsideShell() {
			h.setExpanded(false)
		}
	case timerExpandedGuard:
		if !h.state.Expanded || h.state.ViewMode == ViewModePinned {
			h.stopExpandedGuard()
		} else {
			h.scheduleCollapseIfPointerOutside()
		}
	case timerHostHide:
		h.stopHostHideTimer()
		h.hideForBackground()
	case timerBtnFeedback:
		h.killTimer(timerBtnFeedback)
		if !h.copyCtrl.IsPending() {
			h.state.FlashedBtn = FlashButtonNone
			h.state.FlashText = ""
			h.renderAndPresent()
			h.scheduleCollapseIfPointerOutside()
		}
	case timerCopyDeadline:
		h.killTimer(timerCopyDeadline)
		opSeq := h.copyDeadlineOpSeq
		h.copyDeadlineOpSeq = 0
		h.applyCopyEffect(h.copyCtrl.OnDeadlineTimeout(opSeq, h.state, h.copyToClipboard))
	case timerSmokeExit:
		h.killTimer(timerSmokeExit)
		postMessage(h.hwnd, wmClose, 0, 0)
	case timerIdleHibernate:
		h.killTimer(timerIdleHibernate)
		if !h.state.Expanded && !h.spring.IsAnySpringActive() {
			h.renderer.HibernateD2D()
			h.trimDue = true // the next frame rebuilds Direct2D
		}
	case timerSettleTrim:
		h.settleTrim()
	}
}

func (h *IslandHost) onAnimTick() {
	step := h.spring.Step(NowMonotonicSec())
	mf := h.spring.Frame()
	if step.WindowMoved {
		h.geo.WinLeftDip, h.geo.WinTopDip = mf.WinLeft, mf.WinTop
		if !step.VisualChanged {
			h.moveWindow()
		}
	}
	if step.VisualChanged {
		haloOnly := step.PulseOnlyMode && !step.WindowMoved && !h.state.Expanded &&
			mf.PillOpacity >= 0.995 && mf.ExpOpacity <= 0.005 &&
			h.renderer.CanRenderBusyHaloOnly(h.stageDipW, CompactPillStageH, h.geo.DPI)
		if !haloOnly {
			h.renderAndPresent()
		} else if h.renderer.RenderBusyHaloOnly(h.state, mf) {
			h.present()
		}
	}
	if !step.StillActive {
		h.stopAnimTimer()
		if h.state.Expanded {
			h.refreshHoverAndTooltip()
		}
	} else if step.PulseOnlyMode != h.animTimerPulseMode {
		h.ensureAnimTimer()
		if step.PulseOnlyMode {
			h.scheduleIdleHibernate()
		}
	}
}

func (h *IslandHost) onUITick() {
	if !h.parentAlive() {
		return
	}
	st := h.state
	if st.HostHidden {
		h.syncUITickTimer()
		return
	}
	if st.IsDemoMode && st.TTLRem > 0 {
		st.TTLRem--
		if st.TTLRem <= 0 {
			st.TTLRem = st.TTLMax
		}
	}
	nowMs := NowUTCMs()
	liveTTL := st.ComputeLiveTTL(nowMs)
	ttlChanged := liveTTL != h.lastRenderedLiveTTL
	if ttlChanged {
		h.lastRenderedLiveTTL = liveTTL
		h.updateGaugeTargets(false)
	}
	quotaTick := st.Expanded && st.ShouldShowQuotaRow()
	if quotaTick && st.CheckQuotaResetCrossed(nowMs) {
		h.requestQuotaRefresh("reset_crossed")
	}
	if ttlChanged || quotaTick {
		h.renderAndPresent()
	}
	h.scheduleCollapseIfPointerOutside()
	h.syncHostVisibility(false)
}

// shutdown releases everything the host owns. It is idempotent.
func (h *IslandHost) shutdown(fromWmDestroy bool) {
	if h.closed {
		return
	}
	h.closed = true
	h.copyCtrl.CancelAll()
	h.copyDeadlineOpSeq = 0
	clear(h.pendingPosts)
	h.detachForegroundWatcher()
	for id := timerAnim; id <= timerLast; id++ {
		h.killTimer(id)
	}
	if h.net != nil {
		h.net.Stop()
		h.net = nil
	}
	destroyWindow(h.tooltipHwnd)
	h.tooltipHwnd = 0
	h.destroyPaletteDots()
	if h.prewarmed != nil {
		h.prewarmed.Wait()
		h.prewarmed = nil
	}
	h.renderer.Shutdown()
	activeHost.CompareAndSwap(h, nil)
	hwnd := h.hwnd
	h.hwnd = 0
	if !fromWmDestroy {
		destroyWindow(hwnd)
	}
}

// prewarm loads DirectWrite and Direct2D on two helper threads while the UI
// thread enters COM and creates the window; Run waits for both. Creating the
// first software render target takes ~25 ms (it starts WARP), and the factory
// keeps that device, so the throwaway target here makes the real one free.
// Each helper touches only its own renderer fields, and the UI thread none of
// them before Wait, so the single-threaded Direct2D factory is safe here.
func (h *IslandHost) prewarm() {
	r := h.renderer
	h.prewarmed = &sync.WaitGroup{}
	warm := func(f func()) {
		h.prewarmed.Add(1)
		go func() {
			defer h.prewarmed.Done()
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			f()
		}()
	}
	warm(func() {
		if f, hr := d2dCreateFactory(); hr == 0 && f != 0 {
			r.d2dFactory = f
			r.sc.rtProps = d2d1RenderTargetProps{
				Type:        d2d1RenderTargetTypeSoftware,
				PixelFormat: d2d1PixelFormat{Format: dxgiFormatB8G8R8A8Unorm, AlphaMode: d2d1AlphaModePremultiplied},
				DpiX:        96,
				DpiY:        96,
			}
			rt, _ := f.CreateDCRenderTarget(&r.sc.rtProps)
			rt.Release()
		}
	})
	warm(func() {
		if f, hr := dwriteCreateFactory(); hr == 0 && f != 0 {
			r.dwriteFactory = f
			r.fontMetricsLoaded = true
			r.loadFontMetrics()
		}
	})
}

// Run creates the window, pumps messages until it closes and returns the
// process exit code.
func (h *IslandHost) Run() int {
	defer h.shutdown(false)
	windowOK := h.createHostWindow()
	if h.prewarmed != nil {
		h.prewarmed.Wait()
		h.prewarmed = nil
	}
	// Initialize fills in whatever prewarm could not create and records why.
	if !h.renderer.Initialize() {
		LogCrash("Host.Init", "Direct2D/DirectWrite initialization failed")
		return exitFatal
	}
	if !windowOK {
		LogCrash("Host.Init", "CreateWindowExW failed")
		return exitFatal
	}

	// Start with the compact pill surface: the card surface is only allocated
	// on the first expansion.
	h.spring.SnapShell(false)
	h.positionWindow(h.cfg.DockPosition, false)
	if !h.renderer.EnsureSurface(h.stageDipW, CompactPillStageH, h.geo.DPI) {
		LogCrash("Host.Init", "EnsureSurface failed")
		return exitFatal
	}
	// The gauge width is only known after one render, so render twice before
	// the window becomes visible.
	h.updateGaugeTargets(true)
	h.renderAndPresent()
	h.updateGaugeTargets(true)
	h.renderAndPresent()

	// SWP_SHOWWINDOW instead of ShowWindow: launchers that pass
	// STARTF_USESHOWWINDOW with SW_HIDE would swallow the first ShowWindow.
	h.appliedTopmost = h.state.HostOnly || h.state.Topmost
	setWindowPos(h.hwnd, zOrderBand(h.appliedTopmost),
		h.geo.DipToPx(h.geo.WinLeftDip), h.geo.DipToPx(h.geo.WinTopDip),
		h.renderer.PixelWidth(), h.renderer.PixelHeight(),
		swpShowWindow|swpNoActivate)
	if !isWindowVisible(h.hwnd) {
		procShowWindow.Call(h.hwnd, swShowNA)
	}

	if h.state.IsDemoMode {
		h.spring.SetBusyPulse(h.state.IsBusy)
		h.ensureAnimTimer()
		if h.cfg.SmokeExitMs > 0 {
			h.setTimer(timerSmokeExit, h.cfg.SmokeExitMs)
		}
	} else {
		h.attachForegroundWatcher()
		h.syncHostVisibility(true)
		hwnd := h.hwnd
		h.net = NewNetClient(h.cfg.APIHost, h.cfg.APIPort, h.cfg.APIToken, func() {
			postMessage(hwnd, wmAppNetEvent, 0, 0)
		})
		h.net.StartStream(h.state.AutoFollow, h.state.LockedConvID)
	}
	h.syncUITickTimer()

	pumpMessages()

	switch h.state.CloseReason {
	case "parent_gone":
		return exitParentGone
	case "fatal":
		return exitFatal
	}
	return exitOK
}

// pumpMessages dispatches messages until WM_QUIT.
func pumpMessages() {
	var msg winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}
