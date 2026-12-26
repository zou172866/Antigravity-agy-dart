//go:build windows && (amd64 || arm64)

package islandwin

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"agy-dart/internal/config"
	"agy-dart/internal/proc"
)

var (
	procFindWindowExW     = modUser32.NewProc("FindWindowExW")
	procGetWindowLongPtrW = modUser32.NewProc("GetWindowLongPtrW")
	procGetMenuItemCount  = modUser32.NewProc("GetMenuItemCount")
	procGetMenuItemInfoW  = modUser32.NewProc("GetMenuItemInfoW")
	procGetGuiResources   = modUser32.NewProc("GetGuiResources")
)

// gdiObjectCount is the number of GDI handles this process holds.
func gdiObjectCount() uint32 {
	self, _, _ := procGetCurrentProcess.Call()
	n, _, _ := procGetGuiResources.Call(self, 0)
	return uint32(n)
}

// TestMixedDpiDragContinuity ports the C++ test of the same name.
func TestMixedDpiDragContinuity(t *testing.T) {
	wantWindow := func(t *testing.T, s *MixedDpiDragState, x, y int) {
		t.Helper()
		if gx, gy := s.DipToPx(s.WinLeftDip), s.DipToPx(s.WinTopDip); gx != x || gy != y {
			t.Fatalf("window origin = (%d, %d), want (%d, %d)", gx, gy, x, y)
		}
	}
	wantStart := func(t *testing.T, s *MixedDpiDragState, x, y int) {
		t.Helper()
		if gx, gy := s.DipToPx(s.DragStartWinLeftDip), s.DipToPx(s.DragStartWinTopDip); gx != x || gy != y {
			t.Fatalf("drag start origin = (%d, %d), want (%d, %d)", gx, gy, x, y)
		}
	}
	step := func(t *testing.T, s *MixedDpiDragState, cx, cy, x, y int32) {
		t.Helper()
		if got, ok := StepMixedDpiDragMove(s, winPoint{cx, cy}); !ok || got != (winPoint{x, y}) {
			t.Fatalf("drag to cursor (%d, %d) = %v ok=%v, want (%d, %d)", cx, cy, got, ok, x, y)
		}
	}
	applyDPI := func(t *testing.T, s *MixedDpiDragState, dpi uint32, suggested *winRect) {
		t.Helper()
		if !ApplyMixedDpiChange(s, dpi, suggested) || s.DPI != dpi {
			t.Fatalf("ApplyMixedDpiChange(%d) rejected, DPI = %d", dpi, s.DPI)
		}
	}

	t.Run("seam 96 to 144 to 96", func(t *testing.T) {
		s := &MixedDpiDragState{DPI: 96}
		BeginMixedDpiDrag(s, winPoint{1850, 50}, &winRect{1700, 20, 2110, 88})
		if !s.DragPending || s.DragMoved {
			t.Fatalf("after Begin: pending=%v moved=%v", s.DragPending, s.DragMoved)
		}
		wantWindow(t, s, 1700, 20)
		if _, ok := StepMixedDpiDragMove(s, winPoint{1852, 51}); ok || s.DragMoved {
			t.Fatal("2 px of jitter started a drag")
		}
		step(t, s, 2050, 50, 1900, 20)

		// A moving drag ignores the rectangle Windows suggests.
		applyDPI(t, s, 144, &winRect{1840, 20, 2455, 122})
		wantWindow(t, s, 1900, 20)
		wantStart(t, s, 1700, 20)
		step(t, s, 2051, 50, 1901, 20) // +1 px of cursor is +1 px of window
		wantWindow(t, s, 1901, 20)
		step(t, s, 2500, 80, 2350, 50)
		step(t, s, 1950, 60, 1800, 30)

		applyDPI(t, s, 96, &winRect{1800, 30, 2210, 98})
		wantWindow(t, s, 1800, 30)
		wantStart(t, s, 1700, 20)
		step(t, s, 1850, 50, 1700, 20) // round trip without drift
	})

	t.Run("hops with negative coordinates", func(t *testing.T) {
		s := &MixedDpiDragState{DPI: 96}
		BeginMixedDpiDrag(s, winPoint{-1350, -15}, &winRect{-1501, -45, -1091, 23})
		step(t, s, -1250, -5, -1401, -35)
		x, y := int32(-1250), int32(-5)
		for _, dpi := range []uint32{120, 144, 192, 96} {
			applyDPI(t, s, dpi, nil)
			x, y = x+17, y-3
			step(t, s, x, y, -1501+(x+1350), -45+(y+15))
		}
	})

	t.Run("DPI change before the drag threshold", func(t *testing.T) {
		s := &MixedDpiDragState{DPI: 96}
		BeginMixedDpiDrag(s, winPoint{650, 120}, &winRect{500, 100, 910, 168})
		applyDPI(t, s, 144, &winRect{510, 105, 1125, 207})
		wantWindow(t, s, 510, 105)
		wantStart(t, s, 510, 105)
		step(t, s, 670, 130, 530, 115)
	})

	t.Run("no drag", func(t *testing.T) {
		s := &MixedDpiDragState{DPI: 96, WinLeftDip: 400, WinTopDip: 50}
		suggested := &winRect{420, 60, 1035, 162}
		applyDPI(t, s, 144, suggested)
		wantWindow(t, s, 420, 60)
		applyDPI(t, s, 96, nil)
		wantWindow(t, s, 420, 60)
		for _, dpi := range []uint32{96, 48, 600} {
			if ApplyMixedDpiChange(s, dpi, suggested) {
				t.Errorf("ApplyMixedDpiChange accepted DPI %d at DPI 96", dpi)
			}
		}
		if _, ok := StepMixedDpiDragMove(s, winPoint{900, 900}); ok {
			t.Error("moved without a pending drag")
		}
	})
}

func TestDockAndMagneticSnap(t *testing.T) {
	const stageW = 410.0
	w := workAreaDip{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	centerX, centerY := w.dockTarget("top-center", stageW)
	rightX, rightY := w.dockTarget("top-right", stageW)
	if centerX != 755 || centerY != 2 || rightX != 1504 || rightY != 4 {
		t.Fatalf("docks = (%v, %v) and (%v, %v)", centerX, centerY, rightX, rightY)
	}
	for _, tc := range []struct {
		name         string
		left, top    float64
		wantX, wantY float64
		wantSnap     bool
	}{
		{name: "near center", left: centerX - 70, top: 40, wantSnap: true, wantX: centerX, wantY: centerY},
		{name: "near right", left: rightX + 60, top: 0, wantSnap: true, wantX: rightX, wantY: rightY},
		{name: "between docks", left: 1200, top: 2},
		{name: "too low", left: centerX, top: 57},
	} {
		x, y, ok := w.magneticSnapTarget(tc.left, tc.top, stageW)
		if ok != tc.wantSnap || (ok && (x != tc.wantX || y != tc.wantY)) {
			t.Errorf("%s: snap = (%v, %v, %v), want (%v, %v, %v)", tc.name, x, y, ok, tc.wantX, tc.wantY, tc.wantSnap)
		}
	}
	// A screen narrower than the stage keeps the island reachable.
	if x, _ := (workAreaDip{Left: 100, Right: 400}).dockTarget("top-right", stageW); x != 100 {
		t.Errorf("narrow work area docks at %v, want 100", x)
	}
}

func TestHostHelpers(t *testing.T) {
	if p := lParamPoint(uintptr(0xFFF6_FFEC)); p != (winPoint{-20, -10}) {
		t.Errorf("lParamPoint = %v, want signed coordinates (-20, -10)", p)
	}
	for _, tc := range []struct {
		ttl, max int
		want     float64
	}{{150, 300, 0.5}, {600, 300, 1}, {-5, 300, 0}, {10, 0, 0}} {
		if got := ttlFillRatio(tc.ttl, tc.max); tc.max > 0 && !near(got, tc.want) {
			t.Errorf("ttlFillRatio(%d, %d) = %v, want %v", tc.ttl, tc.max, got, tc.want)
		} else if got < 0 || got > 1 {
			t.Errorf("ttlFillRatio(%d, %d) = %v is outside 0..1", tc.ttl, tc.max, got)
		}
	}
	if !IsProcessAlive(uint32(os.Getpid())) {
		t.Error("IsProcessAlive is false for this process")
	}
	if pid := exitedPID(t); IsProcessAlive(pid) {
		t.Errorf("IsProcessAlive is true for exited process %d", pid)
	}
}

// exitedPID returns the id of a process that has already exited.
func exitedPID(t *testing.T) uint32 {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return uint32(cmd.Process.Pid)
}

// newTestHost returns a demo host whose window exists but is never shown.
func newTestHost(t *testing.T) *IslandHost {
	t.Helper()
	withCOM(t)
	cfg := defaultConfig()
	cfg.IsDemoMode = true
	h := NewIslandHost(cfg)
	t.Cleanup(func() { h.shutdown(false) })
	h.prewarm()
	h.prewarmed.Wait()
	if !h.renderer.Initialize() || !h.createHostWindow() {
		t.Fatal("cannot create the host window")
	}
	h.spring.SnapShell(false)
	h.positionWindow("top-center", false)
	h.renderAndPresent()
	if n, hr := h.renderer.ComErrorCount(); n != 0 {
		t.Fatalf("%d COM errors after the first frame, last 0x%08X", n, hr)
	}
	return h
}

// shellCenter is the client point of the pill center as an LPARAM.
func (h *IslandHost) shellCenter() uintptr {
	return uintptr(h.geo.DipToPx(float64(h.stageDipW)/2)) | uintptr(h.geo.DipToPx(22))<<16
}

func TestHostPointerAndCardStates(t *testing.T) {
	h := newTestHost(t)
	st := h.state
	if hit := h.hitTestLParam(h.shellCenter()); hit != HitShell {
		t.Fatalf("pill center hits %v, want the shell", hit)
	}
	if r := h.wndProc(h.hwnd, wmMouseActivate, 0, uintptr(wmLButtonDown)<<16|htClient); r != maNoActivate {
		t.Errorf("WM_MOUSEACTIVATE = %d, want MA_NOACTIVATE", r)
	}

	// Click: press and release without movement opens the card.
	h.wndProc(h.hwnd, wmLButtonDown, 0, h.shellCenter())
	if !h.geo.DragPending {
		t.Fatal("pressing the shell did not arm a drag")
	}
	h.wndProc(h.hwnd, wmLButtonUp, 0, h.shellCenter())
	if !st.Expanded || h.geo.DragPending {
		t.Fatalf("after a click: expanded=%v dragPending=%v", st.Expanded, h.geo.DragPending)
	}
	if h.renderer.StageDipHeight() <= CompactPillStageH {
		t.Errorf("expanded surface is %d DIP high", h.renderer.StageDipHeight())
	}

	// Double click: pins the card open, and again releases the pin.
	h.wndProc(h.hwnd, wmLButtonDblClk, 0, h.shellCenter())
	if st.ViewMode != ViewModePinned || !st.Expanded || h.autoCollapseAllowed() {
		t.Fatalf("after a double click: mode=%v expanded=%v", st.ViewMode, st.Expanded)
	}
	h.wndProc(h.hwnd, wmLButtonDblClk, 0, h.shellCenter())
	if st.ViewMode != ViewModeDynamic {
		t.Fatalf("second double click kept mode=%v, want ViewModeDynamic", st.ViewMode)
	}

	h.handleMenuCommand(cmdModePillOnly)
	if st.Expanded || st.ViewMode != ViewModePillOnly {
		t.Fatalf("pill-only mode: expanded=%v mode=%v", st.Expanded, st.ViewMode)
	}
	h.setExpanded(true)
	if st.Expanded {
		t.Error("hover expanded a pill-only island")
	}
	h.raiseForFocusRequest(NowUTCMs())
	if st.ViewMode != ViewModeDynamic || !st.Expanded {
		t.Fatalf("raiseForFocusRequest from pill-only: mode=%v expanded=%v, want ViewModeDynamic/true", st.ViewMode, st.Expanded)
	}
	h.setExpanded(false)
	if st.ViewMode != ViewModePillOnly || st.Expanded {
		t.Fatalf("collapse after focus request from pill-only: mode=%v expanded=%v, want ViewModePillOnly/false", st.ViewMode, st.Expanded)
	}
	h.handleMenuCommand(cmdModePinned)
	h.raiseForFocusRequest(NowUTCMs())
	if st.ViewMode != ViewModePinned || !st.Expanded {
		t.Fatalf("raiseForFocusRequest from pinned: mode=%v expanded=%v, want ViewModePinned/true", st.ViewMode, st.Expanded)
	}

	if h.applyTopmost(false); h.appliedTopmost {
		t.Error("applyTopmost(false) kept the topmost band")
	}
	if h.postAPI("/api/popout", map[string]any{"action": "noop"}, 10, nil); len(h.pendingPosts) != 0 {
		t.Error("demo mode queued a POST")
	}
}

func TestHostIdleMemoryTimers(t *testing.T) {
	h := newTestHost(t)
	if !h.trimDue || !h.trimTimerActive {
		t.Fatalf("after startup: trimDue=%v trimTimerActive=%v, want both", h.trimDue, h.trimTimerActive)
	}
	h.onTimer(timerSettleTrim)
	if h.trimDue || h.trimTimerActive {
		t.Fatal("settle trim did not complete on an idle pill")
	}
	// A ticking countdown keeps rendering but never trims again.
	h.renderAndPresent()
	if h.trimTimerActive {
		t.Error("a second frame armed another trim")
	}

	h.setExpanded(true)
	h.trimTimerActive = true
	h.onTimer(timerSettleTrim)
	if !h.trimDue {
		t.Error("trimmed while the card was open")
	}
	h.spring.SnapShell(false)
	h.state.Expanded = false

	h.onTimer(timerIdleHibernate)
	if h.renderer.d2dFactory != 0 || h.renderer.dwriteFactory != 0 || !h.trimDue {
		t.Fatal("idle hibernation kept Direct2D alive or did not schedule a trim")
	}
	h.renderAndPresent()
	if h.renderer.d2dFactory == 0 || !h.trimTimerActive {
		t.Error("the frame after hibernation did not rebuild Direct2D and arm the trim")
	}

	// Complete the trim, then verify hostOnly background-hide -> reveal re-arms settle trim.
	h.onTimer(timerSettleTrim)
	if h.trimDue || h.trimTimerActive {
		t.Fatal("settle trim did not clear before hideForBackground check")
	}
	origDemo, origHostOnly := h.state.IsDemoMode, h.state.HostOnly
	h.state.IsDemoMode = false
	h.state.HostOnly = true
	if !h.isHostForegroundActive() {
		h.hideForBackground()
		if !h.state.HostHidden || !h.trimDue {
			t.Fatalf("hideForBackground: HostHidden=%v trimDue=%v, want both true", h.state.HostHidden, h.trimDue)
		}
		h.revealFromHidden(false)
		if h.state.HostHidden || !h.trimTimerActive {
			t.Fatalf("revealFromHidden: HostHidden=%v trimTimerActive=%v, want false/true", h.state.HostHidden, h.trimTimerActive)
		}
	} else {
		t.Log("skipping hideForBackground/revealFromHidden assertions: host window is foreground")
	}
	h.state.IsDemoMode, h.state.HostOnly = origDemo, origHostOnly

	// Complete the trim, then verify a DPI change re-arms settle trim.
	h.onTimer(timerSettleTrim)
	if h.trimDue || h.trimTimerActive {
		t.Fatal("settle trim did not clear before wmDpiChanged check")
	}
	newDPI := uintptr(144)
	if h.geo.DPI == 144 {
		newDPI = 120
	}
	h.wndProc(h.hwnd, wmDpiChanged, (newDPI<<16)|newDPI, 0)
	if !h.trimTimerActive {
		t.Error("wmDpiChanged did not re-arm settle trim after surface rebuild")
	}

	if n, hr := h.renderer.ComErrorCount(); n != 0 {
		t.Errorf("%d COM errors, last 0x%08X", n, hr)
	}
}

func TestEscapeMenuAmpersands(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"No Ampersand", "No Ampersand"},
		{"Palette & Theme", "Palette && Theme"},
		{"A & B & C", "A && B && C"},
		{"&&", "&&&&"},
	}
	for _, tc := range cases {
		if got := escapeMenuAmpersands(tc.in); got != tc.want {
			t.Errorf("escapeMenuAmpersands(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHostMenusAndTooltip(t *testing.T) {
	h := newTestHost(t)
	if !h.createTooltipWindow() {
		t.Fatal("the tooltip control rejected its tool")
	}
	if h.updateTooltip(HitCloseBtn); h.lastTooltipText == "" {
		t.Error("no tooltip text for the close button")
	}

	h.ensurePaletteDots()
	if len(h.paletteDots) != PaletteCount {
		t.Fatalf("%d palette dots, want %d", len(h.paletteDots), PaletteCount)
	}
	for i, b := range h.paletteDots {
		if b == 0 {
			t.Fatalf("palette dot %d was not created", i)
		}
	}
	for _, lang := range []string{"zh", "en"} {
		h.state.Lang = lang
		for name, items := range map[string][]menuItem{"theme": themeMenuItems(h.state), "context": contextMenuItems(h.state)} {
			menu := h.buildPopupMenu(items)
			if menu == 0 {
				t.Fatalf("%s %s menu was not created", lang, name)
			}
			if n, _, _ := procGetMenuItemCount.Call(menu); int(n) != len(items) {
				t.Errorf("%s %s menu has %d items, want %d", lang, name, n, len(items))
			}
			if lang == "en" && name == "context" {
				var found bool
				for idx, it := range items {
					if it.label != "Palette & Theme" {
						continue
					}
					buf := make([]uint16, 128)
					mii := menuItemInfoW{
						Size:     uint32(unsafe.Sizeof(menuItemInfoW{})),
						Mask:     miimString,
						TypeData: &buf[0],
						Cch:      uint32(len(buf)),
					}
					ok, _, _ := procGetMenuItemInfoW.Call(menu, uintptr(idx), 1, uintptr(unsafe.Pointer(&mii)))
					if ok == 0 {
						t.Fatalf("GetMenuItemInfoW failed for index %d", idx)
					}
					var got string
					for j := 0; j < int(mii.Cch) && j < len(buf) && buf[j] != 0; j++ {
						got += string(rune(buf[j]))
					}
					if got != "Palette && Theme" {
						t.Errorf("en context menu theme label = %q, want %q", got, "Palette && Theme")
					}
					found = true
				}
				if !found {
					t.Fatal("en context menu did not contain Palette & Theme item")
				}
			}
			procDestroyMenu.Call(menu)
		}
	}
	checked := 0
	for _, it := range themeMenuItems(h.state) {
		if it.checked {
			checked++
		}
	}
	if checked != 2 {
		t.Errorf("%d checked theme entries, want one palette and one mode", checked)
	}

	// Moving to another DPI drops the dots; the next menu redraws them.
	newDPI := uint32(144)
	if h.geo.DPI == newDPI {
		newDPI = 192
	}
	suggested := &winRect{300, 10, 915, 112}
	h.wndProc(h.hwnd, wmDpiChanged, uintptr(newDPI)<<16|uintptr(newDPI), uintptr(unsafe.Pointer(suggested)))
	if h.geo.DPI != newDPI || h.renderer.Dpi() != newDPI || h.paletteDots != nil {
		t.Errorf("after WM_DPICHANGED: host %d, renderer %d DPI, %d dots", h.geo.DPI, h.renderer.Dpi(), len(h.paletteDots))
	}
	// The first cycle may leave one-time GDI objects of the renderer behind.
	gdiAfterCycle := func() uint32 {
		h.ensurePaletteDots()
		h.destroyPaletteDots()
		return gdiObjectCount()
	}
	first := gdiAfterCycle()
	for range 20 {
		gdiAfterCycle()
	}
	if last := gdiObjectCount(); last > first+2 {
		t.Errorf("GDI objects grew from %d to %d over 20 dot rebuilds", first, last)
	}

	h.handleMenuCommand(cmdPaletteBase)
	if got := h.state.CurrentTheme().Palette; got != PaletteMenuDefs()[0].ID {
		t.Errorf("palette = %q after choosing %q", got, PaletteMenuDefs()[0].ID)
	}
	h.ensurePaletteDots()
	h.shutdown(false)
	h.shutdown(false) // idempotent
	if h.hwnd != 0 || h.tooltipHwnd != 0 || h.paletteDots != nil || activeHost.Load() != nil {
		t.Error("shutdown left host resources behind")
	}
}

func TestOneHostPerProcess(t *testing.T) {
	newTestHost(t)
	second := NewIslandHost(defaultConfig())
	defer second.shutdown(false)
	if second.createHostWindow() {
		t.Error("a second island window was created in the same process")
	}
}

const hostChildEnv = "AGY_DART_ISLAND_TEST_HOST_CHILD"

// TestIslandMainChild is the subprocess started by startIslandChild.
func TestIslandMainChild(t *testing.T) {
	if os.Getenv(hostChildEnv) != "1" {
		t.Skip("subprocess helper for the TestIslandMain tests")
	}
	os.Exit(Main(nil, proc.Std(), config.OSEnv()))
}

type islandChild struct {
	cmd *exec.Cmd
	out bytes.Buffer
	log string
}

// startIslandChild runs Main in a fresh process with no inherited island
// settings, a crash log in a temp dir and its own mutex.
func startIslandChild(t *testing.T, env ...string) *islandChild {
	t.Helper()
	c := &islandChild{log: filepath.Join(t.TempDir(), "crash.log")}
	c.cmd = exec.Command(os.Args[0], "-test.run=^TestIslandMainChild$", "-test.count=1")
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "AGY_DART_ISLAND_") {
			c.cmd.Env = append(c.cmd.Env, kv)
		}
	}
	c.cmd.Env = append(c.cmd.Env, hostChildEnv+"=1", EnvLogPath+"="+c.log,
		fmt.Sprintf("%s=gotest-%d-%d", EnvMutexSuffix, os.Getpid(), time.Now().UnixNano()))
	c.cmd.Env = append(c.cmd.Env, env...)
	c.cmd.Stdout, c.cmd.Stderr = &c.out, &c.out
	if err := c.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if c.cmd.ProcessState == nil {
			_ = c.cmd.Process.Kill()
			_ = c.cmd.Wait()
		}
	})
	return c
}

// wait returns the exit code, failing the test when the child hangs.
func (c *islandChild) wait(t *testing.T) int {
	t.Helper()
	kill := time.AfterFunc(20*time.Second, func() { _ = c.cmd.Process.Kill() })
	defer kill.Stop()
	_ = c.cmd.Wait()
	return c.cmd.ProcessState.ExitCode()
}

func (c *islandChild) requireEmptyLog(t *testing.T) {
	t.Helper()
	if b, err := os.ReadFile(c.log); err != nil || len(b) != 0 {
		t.Errorf("crash log: err=%v content=%q, want an empty file", err, b)
	}
}

// waitVisibleIsland waits for the visible island window of process pid.
func waitVisibleIsland(t *testing.T, pid uint32) uintptr {
	t.Helper()
	class := mustUTF16Ptr(hostWndClassName)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		var hwnd uintptr
		for {
			hwnd, _, _ = procFindWindowExW.Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
			if hwnd == 0 {
				break
			}
			if windowPID(hwnd) == pid && isWindowVisible(hwnd) {
				return hwnd
			}
		}
	}
	t.Fatalf("no visible island window for process %d", pid)
	return 0
}

// TestIslandMainSmoke covers a clean demo run and that showing the island
// never takes the keyboard focus.
func TestIslandMainSmoke(t *testing.T) {
	before := getForegroundWindow()
	c := startIslandChild(t, EnvDemo+"=1", EnvSmokeExitMs+"=1200")
	pid := uint32(c.cmd.Process.Pid)
	hwnd := waitVisibleIsland(t, pid)

	const want = wsExLayered | wsExNoActivate | wsExToolWindow
	gwlExStyle := -20
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle))
	if ex&want != want {
		t.Errorf("extended style 0x%08X lacks 0x%08X", ex, want)
	}
	for i := 0; i < 20; i++ {
		if fg := getForegroundWindow(); fg != 0 && windowPID(fg) == pid {
			t.Fatal("the island became the foreground window")
		}
		time.Sleep(25 * time.Millisecond)
	}
	// Someone using the machine may switch windows, so a change alone is fine.
	if after := getForegroundWindow(); after != before {
		t.Logf("foreground window changed 0x%X -> 0x%X, not to the island", before, after)
	}
	if code := c.wait(t); code != exitOK {
		t.Fatalf("exit code %d, want %d\n%s", code, exitOK, &c.out)
	}
	c.requireEmptyLog(t)
}

func TestIslandMainRejectsBadAPIBase(t *testing.T) {
	for _, base := range []string{"http://example.com:9999", "http://127.0.0.1", ""} {
		c := startIslandChild(t, EnvAPIBase+"="+base)
		if code := c.wait(t); code != exitInvalidAPIBase {
			t.Errorf("%q: exit code %d, want %d", base, code, exitInvalidAPIBase)
		}
		if !strings.Contains(c.out.String(), EnvAPIBase) {
			t.Errorf("%q: stderr %q does not name %s", base, c.out.String(), EnvAPIBase)
		}
	}
}

func TestIslandMainSingleInstance(t *testing.T) {
	suffix := fmt.Sprintf("%s=gotest-shared-%d", EnvMutexSuffix, os.Getpid())
	first := startIslandChild(t, EnvDemo+"=1", EnvSmokeExitMs+"=7000", suffix)
	waitVisibleIsland(t, uint32(first.cmd.Process.Pid))
	second := startIslandChild(t, EnvDemo+"=1", EnvSmokeExitMs+"=100", suffix)
	if code := second.wait(t); code != exitAlreadyRunning {
		t.Errorf("second instance: exit code %d, want %d\n%s", code, exitAlreadyRunning, &second.out)
	}
	if code := first.wait(t); code != exitOK {
		t.Errorf("first instance: exit code %d, want %d\n%s", code, exitOK, &first.out)
	}
	first.requireEmptyLog(t)
}

// TestIslandMainMutexHandover relaunches while the old island is closing.
func TestIslandMainMutexHandover(t *testing.T) {
	suffix := fmt.Sprintf("%s=gotest-handover-%d", EnvMutexSuffix, os.Getpid())
	first := startIslandChild(t, EnvDemo+"=1", EnvSmokeExitMs+"=800", suffix)
	waitVisibleIsland(t, uint32(first.cmd.Process.Pid))
	second := startIslandChild(t, EnvDemo+"=1", EnvSmokeExitMs+"=200", suffix)
	if code := first.wait(t); code != exitOK {
		t.Errorf("first instance: exit code %d\n%s", code, &first.out)
	}
	if code := second.wait(t); code != exitOK {
		t.Errorf("relaunched instance: exit code %d, want %d\n%s", code, exitOK, &second.out)
	}
}

func TestIslandMainParentGone(t *testing.T) {
	// Port 9 refuses connections, so only the watchdog can end this run.
	c := startIslandChild(t, EnvAPIBase+"=http://127.0.0.1:9", EnvHostOnly+"=0",
		fmt.Sprintf("%s=%d", EnvParentPID, exitedPID(t)))
	if code := c.wait(t); code != exitParentGone {
		t.Errorf("exit code %d, want %d\n%s", code, exitParentGone, &c.out)
	}
}

func TestIslandMainDemoDump(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "themes")
	c := startIslandChild(t, EnvDemo+"=1", EnvDemoDumpDir+"="+dir)
	if code := c.wait(t); code != exitOK {
		t.Fatalf("exit code %d, want %d\n%s", code, exitOK, &c.out)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.png"))
	if err != nil || len(files) != 2*len(AllThemes()) {
		t.Errorf("%d PNGs (err %v), want %d", len(files), err, 2*len(AllThemes()))
	}
}
