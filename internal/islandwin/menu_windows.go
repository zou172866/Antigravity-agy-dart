//go:build windows && (amd64 || arm64)

package islandwin

// menu_windows.go ports the native popup menus of
// the C++ island's win32_host.cpp: the theme drop-down of the expanded
// card and the right-click context menu.

import (
	"math"
	"strings"
	"unsafe"
)

// Menu command ids.
const (
	cmdModeDynamic uint32 = 1001 + iota
	cmdModePinned
	cmdModePillOnly
	cmdToggleHostOnly
	cmdToggleAutoLaunch
	cmdToggleTopmost
	cmdToggleShowQuota
	cmdToggleLang
	cmdDockCenter
	cmdDockRight
	cmdClose

	cmdPaletteBase uint32 = 2000 // + index into PaletteMenuDefs
	cmdModeBase    uint32 = 2100 // + index into ModeMenuDefs
)

const (
	miimState   = 0x00000001
	miimID      = 0x00000002
	miimSubMenu = 0x00000004
	miimString  = 0x00000040
	miimBitmap  = 0x00000080
	miimFType   = 0x00000100

	mftSeparator = 0x00000800
	mfsChecked   = 0x00000008

	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
)

var (
	procCreatePopupMenu     = modUser32.NewProc("CreatePopupMenu")
	procInsertMenuItemW     = modUser32.NewProc("InsertMenuItemW")
	procTrackPopupMenuEx    = modUser32.NewProc("TrackPopupMenuEx")
	procDestroyMenu         = modUser32.NewProc("DestroyMenu")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
)

type menuItemInfoW struct {
	Size         uint32
	Mask         uint32
	Type         uint32
	State        uint32
	ID           uint32
	SubMenu      uintptr
	BmpChecked   uintptr
	BmpUnchecked uintptr
	ItemData     uintptr
	TypeData     *uint16
	Cch          uint32
	BmpItem      uintptr
}

// menuItem describes one popup menu entry; the zero value is a separator.
type menuItem struct {
	cmd     uint32
	label   string
	checked bool
	dot     int // 1-based palette dot index, 0 for none
	sub     []menuItem
}

func (m *menuItem) isSeparator() bool { return m.label == "" }

// themeMenuItems lists the palettes, a separator and the light/dark modes.
func themeMenuItems(st *IslandState) []menuItem {
	cur := st.CurrentTheme()
	isZh := st.IsZh()
	items := make([]menuItem, 0, PaletteCount+1+ModeCount)
	for i, p := range PaletteMenuDefs() {
		it := menuItem{cmd: cmdPaletteBase + uint32(i), label: p.En, checked: p.ID == cur.Palette, dot: i + 1}
		if isZh {
			it.label = p.Zh
		}
		if it.checked {
			// The dot bitmap occupies the column of the native check mark.
			it.label = "✓ " + it.label
		}
		items = append(items, it)
	}
	items = append(items, menuItem{})
	for i, m := range ModeMenuDefs() {
		it := menuItem{cmd: cmdModeBase + uint32(i), label: m.En, checked: m.ID == cur.Theme}
		if isZh {
			it.label = m.Zh
		}
		items = append(items, it)
	}
	return items
}

// contextMenuItems lists the right-click menu.
func contextMenuItems(st *IslandState) []menuItem {
	isZh := st.IsZh()
	tr := func(zh, en string) string {
		if isZh {
			return zh
		}
		return en
	}
	return []menuItem{
		{cmd: cmdModeDynamic, checked: st.ViewMode == ViewModeDynamic, label: tr("灵动岛模式（悬停展开 / 移开收起）", "Dynamic Island (Hover Expand)")},
		{cmd: cmdModePinned, checked: st.ViewMode == ViewModePinned, label: tr("固定展开卡片（不自动收起）", "Pin Expanded Card")},
		{cmd: cmdModePillOnly, checked: st.ViewMode == ViewModePillOnly, label: tr("仅显示极简胶囊（悬停不展开）", "Minimal Pill Only")},
		{},
		{cmd: cmdToggleHostOnly, checked: st.HostOnly, label: GetUIText("menuHostOnly", isZh)},
		{cmd: cmdToggleAutoLaunch, checked: st.AutoLaunch, label: GetUIText("menuAutoLaunch", isZh)},
		{cmd: cmdToggleTopmost, checked: st.Topmost, label: tr("切换置顶显示 (Always on Top)", "Toggle Always on Top")},
		{cmd: cmdToggleShowQuota, checked: st.ShowQuota, label: GetUIText("menuShowQuota", isZh)},
		{cmd: cmdToggleLang, label: tr("切换语言：中文 / EN", "Language: 中文 / EN")},
		{},
		{label: GetUIText("menuThemeSub", isZh), sub: themeMenuItems(st)},
		{},
		{cmd: cmdDockCenter, label: tr("归位：屏幕顶部居中", "Dock: Top Center")},
		{cmd: cmdDockRight, label: tr("归位：屏幕右上角", "Dock: Top Right")},
		{},
		{cmd: cmdClose, label: tr("关闭灵动岛小窗", "Close Companion Island")},
	}
}

func (h *IslandHost) destroyPaletteDots() {
	for _, bmp := range h.paletteDots {
		if bmp != 0 {
			DeleteObject(bmp)
		}
	}
	h.paletteDots = nil
}

// ensurePaletteDots draws the palette dots for the current DPI. They outlive
// the menus that show them: DestroyMenu does not free item bitmaps.
func (h *IslandHost) ensurePaletteDots() {
	if len(h.paletteDots) == PaletteCount {
		return
	}
	h.destroyPaletteDots()
	px := max(10, int(math.Round(10.0*float64(h.geo.DPI)/96.0)))
	for _, d := range PaletteMenuDefs() {
		h.paletteDots = append(h.paletteDots, h.renderer.CreatePaletteDotBitmap(d.FillARGB, d.StrokeARGB, px))
	}
}

func escapeMenuAmpersands(s string) string {
	return strings.ReplaceAll(s, "&", "&&")
}

// buildPopupMenu creates the native menu for items. The caller destroys it,
// which also destroys its sub-menus.
func (h *IslandHost) buildPopupMenu(items []menuItem) uintptr {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return 0
	}
	for i := range items {
		it := &items[i]
		var mii menuItemInfoW
		mii.Size = uint32(unsafe.Sizeof(mii))
		if it.isSeparator() {
			mii.Mask = miimFType
			mii.Type = mftSeparator
		} else {
			mii.Mask = miimID | miimString | miimState
			mii.ID = it.cmd
			mii.TypeData = mustUTF16Ptr(escapeMenuAmpersands(it.label))
			if it.checked {
				mii.State = mfsChecked
			}
		}
		if it.dot > 0 && it.dot <= len(h.paletteDots) {
			mii.Mask |= miimBitmap
			mii.BmpItem = h.paletteDots[it.dot-1]
		}
		if it.sub != nil {
			if mii.SubMenu = h.buildPopupMenu(it.sub); mii.SubMenu == 0 {
				continue
			}
			mii.Mask |= miimSubMenu
		}
		ok, _, _ := procInsertMenuItemW.Call(menu, uintptr(i), 1, uintptr(unsafe.Pointer(&mii)))
		if ok == 0 && mii.SubMenu != 0 {
			procDestroyMenu.Call(mii.SubMenu)
		}
	}
	return menu
}

// trackMenu shows items at pt, runs the chosen command and restores the
// hover/visibility timers that were paused while the menu was open.
func (h *IslandHost) trackMenu(items []menuItem, pt winPoint) {
	if h.closed || h.hwnd == 0 {
		return
	}
	h.ensurePaletteDots()
	menu := h.buildPopupMenu(items)
	if menu == 0 {
		return
	}
	h.state.ContextOpen = true
	h.clearTooltip()
	h.stopCollapseTimer()
	h.stopHostHideTimer()
	// A popup menu only closes on outside clicks when its owner is the
	// foreground window, so this is the one place the island takes focus.
	h.allowActivation = true
	procSetForegroundWindow.Call(h.hwnd)
	cmd, _, _ := procTrackPopupMenuEx.Call(menu, tpmReturnCmd|tpmRightButton,
		uintptr(pt.X), uintptr(pt.Y), h.hwnd, 0)
	h.allowActivation = false
	h.state.ContextOpen = false
	procDestroyMenu.Call(menu)
	if h.closed || h.hwnd == 0 {
		return
	}
	postMessage(h.hwnd, wmNull, 0, 0) // documented TrackPopupMenu workaround

	h.handleMenuCommand(uint32(cmd))
	if h.closed || h.hwnd == 0 {
		return
	}
	h.scheduleCollapseIfPointerOutside()
	h.syncHostVisibility(false)
	h.scheduleIdleHibernate() // drawing the dots may have woken Direct2D
}

func (h *IslandHost) showThemeMenu() {
	var pt winPoint
	if rc, ok := h.renderer.GetControlRect(HitThemeBtn); ok {
		pt.X = int32(h.geo.DipToPx(float64(rc.Left)))
		pt.Y = int32(h.geo.DipToPx(float64(rc.Bottom) + 4.0))
		procClientToScreen.Call(h.hwnd, uintptr(unsafe.Pointer(&pt)))
	} else {
		pt, _ = cursorPos()
	}
	h.trackMenu(themeMenuItems(h.state), pt)
}

func (h *IslandHost) showContextMenu(pt winPoint) {
	h.trackMenu(contextMenuItems(h.state), pt)
}

// setViewMode applies one of the three mutually exclusive card modes.
func (h *IslandHost) setViewMode(mode ViewMode) {
	h.state.RestorePillOnlyOnCollapse = false
	h.state.ViewMode = mode
	h.setExpanded(mode == ViewModePinned)
	h.renderAndPresent()
}

func (h *IslandHost) handleMenuCommand(cmd uint32) {
	st := h.state
	if cmd >= cmdPaletteBase && cmd < cmdPaletteBase+PaletteCount {
		h.selectTheme(PaletteMenuDefs()[cmd-cmdPaletteBase].ID, st.CurrentTheme().Theme)
		return
	}
	if cmd >= cmdModeBase && cmd < cmdModeBase+ModeCount {
		h.selectTheme(st.CurrentTheme().Palette, ModeMenuDefs()[cmd-cmdModeBase].ID)
		return
	}
	switch cmd {
	case cmdModeDynamic:
		h.setViewMode(ViewModeDynamic)
	case cmdModePinned:
		h.setViewMode(ViewModePinned)
	case cmdModePillOnly:
		h.setViewMode(ViewModePillOnly)
	case cmdToggleHostOnly:
		h.setHostOnly(!st.HostOnly)
	case cmdToggleAutoLaunch:
		h.setAutoLaunch(!st.AutoLaunch)
	case cmdToggleTopmost:
		st.Topmost = !st.Topmost
		if !st.HostOnly {
			h.applyTopmost(st.Topmost)
		}
		h.postAPI("/api/popout", map[string]any{"action": "setAlwaysOnTop", "enabled": st.Topmost}, apiPostTimeoutMs, nil)
	case cmdToggleShowQuota:
		h.setShowQuota(!st.ShowQuota)
	case cmdToggleLang:
		if st.IsZh() {
			st.Lang = "en"
		} else {
			st.Lang = "zh"
		}
		h.applyCopyEffect(h.copyCtrl.OnContextChanged(st))
		h.recalibrateCardHeight(false)
		h.renderAndPresent()
		h.refreshHoverAndTooltip()
		h.postAPI("/api/watchdog/action", map[string]any{"action": "setUiLang", "lang": st.Lang}, apiPostTimeoutMs, nil)
	case cmdDockCenter:
		h.positionWindow("top-center", true)
	case cmdDockRight:
		h.positionWindow("top-right", true)
	case cmdClose:
		destroyWindow(h.hwnd)
	}
}
