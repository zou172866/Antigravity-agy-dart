//go:build windows && (amd64 || arm64)

package islandwin

import (
	"bufio"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"unsafe"
)

// withCOM pins the test goroutine to one OS thread with an STA apartment,
// matching how the island host drives the renderer.
func withCOM(tb testing.TB) {
	tb.Helper()
	runtime.LockOSThread()
	hr := CoInitializeEx(coinitApartmentThreaded)
	tb.Cleanup(func() {
		if !failed(uintptr(hr)) {
			CoUninitialize()
		}
		runtime.UnlockOSThread()
	})
}

func newTestRenderer(tb testing.TB) *IslandRenderer {
	tb.Helper()
	withCOM(tb)
	r := NewIslandRenderer()
	if !r.Initialize() {
		tb.Fatalf("Initialize failed: errors=%d last=0x%08X", r.comErrors, r.lastErrHR)
	}
	tb.Cleanup(r.Shutdown)
	return r
}

func newDemoState() *IslandState {
	cfg := defaultConfig()
	cfg.IsDemoMode = true
	st := NewIslandState()
	st.InitFromConfig(cfg, testNowMs)
	return st
}

func pixelAt(r *IslandRenderer, x, y int) [4]int {
	px := r.DibPixels()
	i := (y*r.PixelWidth() + x) * 4
	return [4]int{int(px[i]), int(px[i+1]), int(px[i+2]), int(px[i+3])}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func requireNoComErrors(tb testing.TB, r *IslandRenderer) {
	tb.Helper()
	if n, hr := r.ComErrorCount(); n != 0 {
		tb.Fatalf("renderer saw %d failing HRESULTs (last 0x%08X)", n, hr)
	}
}

// Port of TestRendererBusyHaloAndHibernate (native/island-win/tests/unit_tests.cpp:417-493).
func TestRendererBusyHaloAndHibernate(t *testing.T) {
	r := newTestRenderer(t)
	st := newDemoState()
	st.IsBusy = true

	sp := NewSpringEngine()
	sp.SnapShell(false)
	sp.SetBusyPulse(true)
	sp.ResetClock(0.0)
	sp.Step(0.062)

	for _, key := range []string{"macaron:light", "macaron:mocha", "kairos:mocha", "sakura:light"} {
		st.ThemeKey = key
		if !r.EnsureSurface(410, CompactPillStageH, 192) {
			t.Fatalf("%s: EnsureSurface failed", key)
		}
		if !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
			t.Fatalf("%s: RenderFrame failed", key)
		}
		if !r.CanRenderBusyHaloOnly(410, CompactPillStageH, 192) {
			t.Fatalf("%s: CanRenderBusyHaloOnly false after a static pill frame", key)
		}

		// Pill interior next to the dot: dip (76, 30) -> px (152, 60) at 192 DPI.
		d2d := pixelAt(r, 152, 60)
		calc := ComputePillInteriorBg(FindThemeByKey(key))
		want := [4]int{llroundf(calc.B * 255), llroundf(calc.G * 255), llroundf(calc.R * 255), llroundf(calc.A * 255)}
		for c := 0; c < 4; c++ {
			if absInt(d2d[c]-want[c]) > 1 {
				t.Fatalf("%s: D2D interior BGRA %v differs from ComputePillInteriorBg %v by more than 1/255", key, d2d, want)
			}
		}

		if !r.RenderBusyHaloOnly(st, sp.Frame()) {
			t.Fatalf("%s: RenderBusyHaloOnly failed", key)
		}
		// Patch corner (154, 42) lies outside the halo and must still match the D2D background.
		edge := pixelAt(r, 154, 42)
		for c := 0; c < 4; c++ {
			if absInt(edge[c]-d2d[c]) > 1 {
				t.Fatalf("%s: halo patch edge %v differs from D2D background %v", key, edge, d2d)
			}
		}
	}

	r.HibernateD2D()
	if !r.CanRenderBusyHaloOnly(410, CompactPillStageH, 192) {
		t.Fatal("CanRenderBusyHaloOnly false after HibernateD2D")
	}
	if !r.RenderBusyHaloOnly(st, sp.Frame()) {
		t.Fatal("RenderBusyHaloOnly failed after HibernateD2D")
	}

	st.ThemeKey = "kairos:mocha"
	st.Expanded = true
	sp.SnapShell(true)
	if !r.EnsureSurface(410, 281, 192) {
		t.Fatal("EnsureSurface(expanded) failed after hibernation")
	}
	if !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
		t.Fatal("RenderFrame(kairos:mocha expanded) failed after hibernation")
	}
	if len(r.comicCache) == 0 {
		t.Fatal("comic outline geometry was not rebuilt after hibernation")
	}

	st.Expanded = false
	sp.SnapShell(false)
	if !r.EnsureSurface(410, CompactPillStageH, 192) {
		t.Fatal("EnsureSurface(pill) failed when shrinking")
	}
	if r.dwriteFactory != 0 || len(r.comicCache) != 0 {
		t.Fatal("shrinking from expanded to pill did not hibernate Direct2D/DirectWrite")
	}
	if !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
		t.Fatal("RenderFrame(pill) failed after shrink")
	}
	if !r.CanRenderBusyHaloOnly(410, CompactPillStageH, 192) {
		t.Fatal("CanRenderBusyHaloOnly false after shrink + pill render")
	}
	requireNoComErrors(t, r)
}

// Port of TestMultiDpiTypographyAndLayout (unit_tests.cpp:712-781) plus the
// renderer part of TestCopyControllerAndTooltips (unit_tests.cpp:671-709).
func TestMultiDpiTypographyAndLayout(t *testing.T) {
	r := newTestRenderer(t)

	t.Run("SubtitleAndQuotaRowHitTest", func(t *testing.T) {
		st := newDemoState()
		st.ActiveConvTitle = "Very Long Active Conversation Title That Truncates With Ellipsis In Card"
		st.QuotaAvailable = true
		st.ShowQuota = true
		st.Quota5hPct = 88
		st.QuotaWkPct = 42
		st.Expanded = true
		sp := NewSpringEngine()
		lm := r.ComputeLayoutMetrics(st)
		sp.SetDimensions(PillW, PillH, CardW, lm.CardH)
		sp.SnapShell(true)
		if !r.EnsureSurface(410, int(math.Ceil(lm.MinWinH)), 96) {
			t.Fatal("EnsureSurface failed")
		}
		if !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
			t.Fatal("RenderFrame failed")
		}

		sub, ok := r.GetControlRect(HitSubtitle)
		if !ok {
			t.Fatal("no Subtitle control rect")
		}
		if got := r.HitTest((sub.Left+sub.Right)*0.5, (sub.Top+sub.Bottom)*0.5, sp.Frame()); got != HitSubtitle {
			t.Fatalf("HitTest(subtitle center) = %v, want HitSubtitle", got)
		}
		if r.IsHandCursorHit(HitSubtitle) {
			t.Fatal("Subtitle must not show the hand cursor")
		}
		if got, want := r.GetTooltipText(HitSubtitle, st), st.FormatSubtitleText(); got != want {
			t.Fatalf("Subtitle tooltip = %q, want %q", got, want)
		}
		for id, sub := range map[HitID]string{
			HitCopyPromptBtn:     "交接指令",
			HitCopyBriefBtn:      "实时事实简报",
			HitKeepaliveMinusBtn: "减少",
			HitKeepalivePlusBtn:  "增加",
		} {
			if tip := r.GetTooltipText(id, st); !strings.Contains(tip, sub) {
				t.Fatalf("zh tooltip %v = %q, want it to contain %q", id, tip, sub)
			}
		}
		st.Lang = "en"
		for id, sub := range map[HitID]string{
			HitCopyPromptBtn:     "4-section",
			HitCopyBriefBtn:      "Markdown",
			HitKeepaliveMinusBtn: "Decrease",
			HitKeepalivePlusBtn:  "Increase",
		} {
			if tip := r.GetTooltipText(id, st); !strings.Contains(tip, sub) {
				t.Fatalf("en tooltip %v = %q, want it to contain %q", id, tip, sub)
			}
		}

		q, ok := r.GetControlRect(HitQuotaRow)
		if !ok {
			t.Fatal("no QuotaRow control rect")
		}
		if got := r.HitTest((q.Left+q.Right)*0.5, (q.Top+q.Bottom)*0.5, sp.Frame()); got != HitQuotaRow {
			t.Fatalf("HitTest(quota row center) = %v, want HitQuotaRow", got)
		}
		if !r.IsHandCursorHit(HitQuotaRow) {
			t.Fatal("QuotaRow must show the hand cursor")
		}
	})

	st := newDemoState()
	st.ActiveConvTitle = "Repair gyp_123_long_conversation_title_that_truncates_with_ellipsis_cleanly"
	sp := NewSpringEngine()
	for _, key := range []string{"macaron:light", "sakura:mocha", "candy:light", "kairos:mocha", "pandora:light", "echo3:mocha"} {
		st.ThemeKey = key
		for _, lang := range []string{"zh", "en"} {
			st.Lang = lang
			lm := r.ComputeLayoutMetrics(st)
			sp.SetDimensions(PillW, PillH, CardW, lm.CardH)
			sp.SnapShell(true)
			st.Expanded = true
			for _, dpi := range []uint32{96, 120, 144, 192} {
				name := fmt.Sprintf("%s/%s/%ddpi", key, lang, dpi)
				if !r.EnsureSurface(410, int(math.Ceil(lm.MinWinH)), dpi) {
					t.Fatalf("%s: EnsureSurface failed", name)
				}
				if !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
					t.Fatalf("%s: RenderFrame failed", name)
				}
				rect := func(id HitID) D2D1RectF {
					rc, ok := r.GetControlRect(id)
					if !ok {
						t.Fatalf("%s: missing control rect %v", name, id)
					}
					return rc
				}
				af, cl, sub, prompt := rect(HitAutoFollowBtn), rect(HitCloseBtn), rect(HitSubtitle), rect(HitCopyPromptBtn)
				minus, plus := rect(HitKeepaliveMinusBtn), rect(HitKeepalivePlusBtn)
				if absf((af.Bottom-af.Top)-20.0) >= 0.01 || absf((cl.Bottom-cl.Top)-20.0) >= 0.01 {
					t.Fatalf("%s: row-0 chip/icon heights %v / %v, want 20", name, af.Bottom-af.Top, cl.Bottom-cl.Top)
				}
				if absf((af.Top+af.Bottom)*0.5-(cl.Top+cl.Bottom)*0.5) >= 0.01 {
					t.Fatalf("%s: row-0 chip and icon centers differ", name)
				}
				if absf((minus.Top+minus.Bottom)-(plus.Top+plus.Bottom)) >= 0.01 {
					t.Fatalf("%s: keepalive spin buttons are not vertically aligned", name)
				}
				if sub.Bottom-sub.Top < 13.0 {
					t.Fatalf("%s: subtitle height %v < 13", name, sub.Bottom-sub.Top)
				}
				if prompt.Bottom-prompt.Top < 27.9 {
					t.Fatalf("%s: action button height %v < 27.9", name, prompt.Bottom-prompt.Top)
				}
			}
		}
	}

	// Whitespace-only flash text in comic mode must neither crash nor yield NaN bounds.
	st.ThemeKey = "kairos:mocha"
	st.Lang = "en"
	st.FlashedBtn = FlashButtonCopyPrompt
	st.FlashText = "   "
	lmW := r.ComputeLayoutMetrics(st)
	sp.SetDimensions(PillW, PillH, CardW, lmW.CardH)
	sp.SnapShell(true)
	if !r.EnsureSurface(410, int(math.Ceil(lmW.MinWinH)), 144) {
		t.Fatal("EnsureSurface(whitespace flash) failed")
	}
	if !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
		t.Fatal("RenderFrame(whitespace flash) failed")
	}

	// HibernateD2D drops cached font metrics; the next frame reloads them.
	r.HibernateD2D()
	if r.fontMetricsLoaded {
		t.Fatal("HibernateD2D kept font metrics loaded")
	}
	st.FlashedBtn = FlashButtonNone
	st.FlashText = ""
	if !r.EnsureSurface(410, int(math.Ceil(lmW.MinWinH)), 144) {
		t.Fatal("EnsureSurface after hibernate failed")
	}
	if !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
		t.Fatal("RenderFrame after hibernate failed")
	}
	if !r.fontMetricsLoaded {
		t.Fatal("font metrics not reloaded after HibernateD2D")
	}
	if fontFamilyInstalled(r) && r.fontAscentRatio == 0.880 && r.fontDescentRatio == 0.120 {
		t.Fatalf("font metrics still the fallback ratios although %q is installed", fontFamilyName)
	}
	requireNoComErrors(t, r)
}

func fontFamilyInstalled(r *IslandRenderer) bool {
	coll, hr := r.dwriteFactory.GetSystemFontCollection()
	if hr != 0 {
		return false
	}
	defer coll.Release()
	_, exists, hr := coll.FindFamilyName(fontFamilyUTF16)
	return hr == 0 && exists
}

func TestGlyphCollectorQueryInterface(t *testing.T) {
	c := newGlyphOutlineCollector()
	iidTextRenderer1 := GUID{0xd3e0e934, 0x22a0, 0x427e, [8]byte{0xaa, 0xe4, 0x7d, 0x95, 0x74, 0xb5, 0x9d, 0xb1}}
	for _, tc := range []struct {
		name string
		iid  GUID
		hr   uintptr
	}{
		{"IUnknown", iidIUnknown, hrSOK},
		{"IDWritePixelSnapping", iidIDWritePixelSnapping, hrSOK},
		{"IDWriteTextRenderer", iidIDWriteTextRenderer, hrSOK},
		{"IDWriteTextRenderer1", iidTextRenderer1, hrENoInterface},
		{"ID2D1Factory", iidID2D1Factory, hrENoInterface},
	} {
		iid := tc.iid
		var out uintptr = 1
		hr := comCallABI(uintptr(unsafe.Pointer(c)), 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&out)))
		if uint32(hr) != uint32(tc.hr) {
			t.Fatalf("QueryInterface(%s) = 0x%08X, want 0x%08X", tc.name, uint32(hr), uint32(tc.hr))
		}
		want := uintptr(0)
		if tc.hr == hrSOK {
			want = uintptr(unsafe.Pointer(c))
		}
		if out != want {
			t.Fatalf("QueryInterface(%s) wrote %#x, want %#x", tc.name, out, want)
		}
	}
	runtime.KeepAlive(c)
}

func TestCreatePaletteDotBitmap(t *testing.T) {
	r := newTestRenderer(t)
	for _, def := range PaletteMenuDefs() {
		bmp := r.CreatePaletteDotBitmap(def.FillARGB, def.StrokeARGB, 32)
		if bmp == 0 {
			t.Fatalf("%s: CreatePaletteDotBitmap returned 0", def.ID)
		}
		DeleteObject(bmp)
	}
	if r.CreatePaletteDotBitmap(0xFF000000, 0xFF000000, 4) != 0 {
		t.Fatal("pxSize < 8 must be rejected")
	}
	requireNoComErrors(t, r)
}

type themeDump struct {
	theme    ThemeDef
	pill     *image.RGBA
	expanded *image.RGBA
	comicOK  bool
}

// renderThemeDump mirrors RunDemoDumpMode in native/island-win/src/main.cpp:
// both shots of a theme share one 410 x minWinH stage at 192 DPI.
func renderThemeDump(t *testing.T, r *IslandRenderer, dir string) []themeDump {
	t.Helper()
	const dpi = 192
	st := newDemoState()
	sp := NewSpringEngine()
	var out []themeDump
	for _, theme := range AllThemes() {
		st.ThemeKey = theme.Key
		st.Expanded = false
		metrics := r.ComputeLayoutMetrics(st)
		if !r.EnsureSurface(410, int(math.Ceil(metrics.MinWinH)), dpi) {
			t.Fatalf("%s: EnsureSurface failed", theme.Key)
		}
		sp.SetDimensions(PillW, PillH, CardW, metrics.CardH)

		pct := clampi(st.ContextPct, 0, 100)
		ttlRatio := 0.0
		if st.TTLRem > 0 && st.TTLMax > 0 {
			ttlRatio = math.Max(0, math.Min(1, float64(st.TTLRem)/float64(st.TTLMax)))
		}
		heroW := math.Max(8.0, math.Round(metrics.HeroTubeInnerW*float64(pct)/100.0))
		ttlW := math.Max(4.0, math.Round(metrics.TTLTrackInnerW*ttlRatio))
		base := theme.Palette + "_" + theme.Theme

		sp.SnapShell(false)
		sp.SetGaugeTargets(22.0, heroW, ttlW, true, true)
		r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone)
		m2 := r.ComputeLayoutMetrics(st)
		pillW := math.Max(4.0, math.Round(m2.PillTubeInnerW*float64(pct)/100.0))
		sp.SetGaugeTargets(pillW, heroW, ttlW, true, true)
		if !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
			t.Fatalf("%s: pill RenderFrame failed", theme.Key)
		}
		if err := r.SaveSurfaceToPNG(filepath.Join(dir, base+"_pill.png")); err != nil {
			t.Fatalf("%s: save pill: %v", theme.Key, err)
		}
		d := themeDump{theme: theme, pill: r.SurfaceImage()}
		if theme.IsComic {
			d.comicOK = hasComicOutline(r, theme)
		}

		st.Expanded = true
		sp.SnapShell(true)
		sp.SetGaugeTargets(pillW, heroW, ttlW, true, true)
		if !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
			t.Fatalf("%s: expanded RenderFrame failed", theme.Key)
		}
		if err := r.SaveSurfaceToPNG(filepath.Join(dir, base+"_expanded.png")); err != nil {
			t.Fatalf("%s: save expanded: %v", theme.Key, err)
		}
		d.expanded = r.SurfaceImage()
		out = append(out, d)
	}
	return out
}

func nearColor(px [4]int, argb uint32, tol int) bool {
	return absInt(px[0]-int(argb&0xFF)) <= tol &&
		absInt(px[1]-int((argb>>8)&0xFF)) <= tol &&
		absInt(px[2]-int((argb>>16)&0xFF)) <= tol &&
		px[3] >= 250
}

// hasComicOutline checks the pill token numerals: hero-fill pixels exist
// and at least 80% of the horizontal fill runs start within 4 px (the
// anti-aliased edge) of an ink-colored outline pixel.
func hasComicOutline(r *IslandRenderer, theme ThemeDef) bool {
	fill, ink := theme.ComicHeroFillColor(), theme.ComicInkColor()
	fillPx, borderedRuns, runs := 0, 0, 0
	for y := 44; y < 76; y++ {
		inFill := false
		for x := 190; x < 290; x++ {
			isFill := nearColor(pixelAt(r, x, y), fill, 24)
			if isFill {
				fillPx++
				if !inFill {
					runs++
					for k := 1; k <= 4; k++ {
						if nearColor(pixelAt(r, x-k, y), ink, 24) {
							borderedRuns++
							break
						}
					}
				}
			}
			inFill = isFill
		}
	}
	return fillPx > 40 && runs > 0 && borderedRuns*10 >= runs*8
}

func imageStats(img *image.RGBA) (opaque, visible int) {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 {
			visible++
		}
		if img.Pix[i] == 255 {
			opaque++
		}
	}
	return
}

func dumpDir(t *testing.T) (themesDir, gridPath string) {
	t.Helper()
	root := os.Getenv("AGY_DART_ISLAND_TEST_DUMP_DIR")
	if root == "" {
		root = t.TempDir()
	}
	themesDir = filepath.Join(root, "themes")
	if err := os.MkdirAll(themesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return themesDir, filepath.Join(root, "pr-b2-themes-grid.png")
}

func TestDumpAll32ThemePNGs(t *testing.T) {
	r := newTestRenderer(t)
	themesDir, gridPath := dumpDir(t)
	dumps := renderThemeDump(t, r, themesDir)
	requireNoComErrors(t, r)

	if len(dumps) != ThemeCount {
		t.Fatalf("rendered %d themes, want %d", len(dumps), ThemeCount)
	}
	files := 0
	for _, d := range dumps {
		base := d.theme.Palette + "_" + d.theme.Theme
		for _, mode := range []string{"pill", "expanded"} {
			path := filepath.Join(themesDir, base+"_"+mode+".png")
			f, err := os.Open(path)
			if err != nil {
				t.Fatalf("missing %s: %v", path, err)
			}
			img, err := png.Decode(f)
			f.Close()
			if err != nil {
				t.Fatalf("decode %s: %v", path, err)
			}
			if b := img.Bounds(); b.Dx() != 820 || b.Dy() < 2*256 {
				t.Fatalf("%s: unexpected size %v at 192 DPI", path, b)
			}
			rgba := image.NewRGBA(img.Bounds())
			draw.Draw(rgba, rgba.Bounds(), img, image.Point{}, draw.Src)
			opaque, visible := imageStats(rgba)
			if visible == 0 || opaque < 2000 {
				t.Fatalf("%s: drawn pixels visible=%d opaque=%d", path, visible, opaque)
			}
			files++
		}
		if d.theme.IsComic && !d.comicOK {
			t.Fatalf("%s: no ink outline around comic hero numerals", d.theme.Key)
		}
	}
	if files != 32 {
		t.Fatalf("validated %d PNGs, want 32", files)
	}

	grid, err := buildThemeGrid(r, dumps)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(gridPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, grid); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	requireNoComErrors(t, r)
	t.Logf("wrote 32 theme PNGs to %s and contact sheet %s", themesDir, gridPath)
}

// renderLabel draws one line of Source Han Sans CN text with the renderer's
// own DirectWrite path and returns it as an image.
func renderLabel(r *IslandRenderer, text string, wDip, hDip int, argb uint32) (*image.RGBA, error) {
	if !r.EnsureSurface(wDip, hDip, 192) {
		return nil, fmt.Errorf("label surface %dx%d failed", wDip, hDip)
	}
	r.viewOpacity = 1
	r.rt.BeginDraw()
	r.setTransform(identityMatrix())
	r.sc.color = D2D1ColorF{}
	r.rt.Clear(&r.sc.color)
	r.drawPlainText(rectF(4, 0, float32(wDip)-4, float32(hDip)), text, 13, dwriteFontWeightBold, argb,
		dwriteTextAlignLeading, dwriteParaAlignCenter, false, false)
	if hr := r.rt.EndDraw(); failed(uintptr(hr)) {
		return nil, fmt.Errorf("label EndDraw 0x%08X", hr)
	}
	r.pillStaticReady = false
	return r.SurfaceImage(), nil
}

// buildThemeGrid stitches every theme into a 4-column contact sheet: each
// cell holds a label, the compact pill crop and the expanded card.
func buildThemeGrid(r *IslandRenderer, dumps []themeDump) (*image.RGBA, error) {
	const cols = 4
	const labelH = 64
	pillCropH := CompactPillStageH * 2
	cellW, cellH := 0, 0
	for _, d := range dumps {
		cellW = max(cellW, d.expanded.Bounds().Dx())
		cellH = max(cellH, labelH+pillCropH+d.expanded.Bounds().Dy())
	}
	rows := (len(dumps) + cols - 1) / cols
	const gap = 16
	grid := image.NewRGBA(image.Rect(0, 0, cols*cellW+(cols+1)*gap, rows*cellH+(rows+1)*gap))
	draw.Draw(grid, grid.Bounds(), &image.Uniform{color.RGBA{0x8A, 0x90, 0x99, 0xFF}}, image.Point{}, draw.Src)

	for i, d := range dumps {
		ox := gap + (i%cols)*(cellW+gap)
		oy := gap + (i/cols)*(cellH+gap)
		label, err := renderLabel(r, d.theme.Key, cellW/2, labelH/2, 0xFF101418)
		if err != nil {
			return nil, err
		}
		draw.Draw(grid, image.Rect(ox, oy, ox+label.Bounds().Dx(), oy+labelH), label, image.Point{}, draw.Over)
		draw.Draw(grid, image.Rect(ox, oy+labelH, ox+cellW, oy+labelH+pillCropH), d.pill, image.Point{}, draw.Over)
		draw.Draw(grid, image.Rect(ox, oy+labelH+pillCropH, ox+cellW, oy+cellH), d.expanded, image.Point{}, draw.Over)
	}
	return grid, nil
}

const memChildEnv = "AGY_DART_ISLAND_TEST_MEM_CHILD"

// TestHibernateD2DWorkingSetChild runs only inside the subprocess started by
// TestHibernateD2DWorkingSet so the measurement covers one fresh process.
func TestHibernateD2DWorkingSetChild(t *testing.T) {
	if os.Getenv(memChildEnv) != "1" {
		t.Skip("subprocess helper for TestHibernateD2DWorkingSet")
	}
	debug.SetGCPercent(20)
	debug.SetMemoryLimit(8 << 20)
	r := newTestRenderer(t)
	st := newDemoState()
	sp := NewSpringEngine()
	for _, key := range []string{"macaron:light", "kairos:mocha"} {
		st.ThemeKey = key
		st.Expanded = true
		lm := r.ComputeLayoutMetrics(st)
		sp.SetDimensions(PillW, PillH, CardW, lm.CardH)
		sp.SnapShell(true)
		if !r.EnsureSurface(410, int(math.Ceil(lm.MinWinH)), 192) || !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
			t.Fatalf("%s: expanded render failed", key)
		}
		st.Expanded = false
		sp.SnapShell(false)
		if !r.EnsureSurface(410, CompactPillStageH, 192) || !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
			t.Fatalf("%s: pill render failed", key)
		}
	}
	before, _ := GetProcessMemoryInfo()
	r.HibernateD2D()
	if !r.RenderBusyHaloOnly(st, sp.Frame()) {
		t.Fatal("RenderBusyHaloOnly failed after HibernateD2D")
	}
	after, ok := GetProcessMemoryInfo()
	if !ok {
		t.Fatal("GetProcessMemoryInfo failed")
	}
	fmt.Printf("MEM before_ws_private=%d after_ws_private=%d after_private_usage=%d after_ws=%d\n",
		before.WorkingSetPrivate, after.WorkingSetPrivate, after.PrivateUsage, after.WorkingSet)
}

func TestHibernateD2DWorkingSet(t *testing.T) {
	if os.Getenv(memChildEnv) == "1" {
		t.Skip("running as the measurement child")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHibernateD2DWorkingSetChild$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), memChildEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child failed: %v\n%s", err, out)
	}
	var wsPrivate, privateUsage uint64
	found := false
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "MEM ") {
			continue
		}
		for _, field := range strings.Fields(line)[1:] {
			k, v, _ := strings.Cut(field, "=")
			n, _ := strconv.ParseUint(v, 10, 64)
			switch k {
			case "after_ws_private":
				wsPrivate = n
				found = true
			case "after_private_usage":
				privateUsage = n
			}
		}
		t.Log(line)
	}
	if !found {
		t.Fatalf("child printed no MEM line:\n%s", out)
	}
	t.Logf("after HibernateD2D: WorkingSetPrivate=%.2f MB PrivateUsage=%.2f MB",
		float64(wsPrivate)/(1<<20), float64(privateUsage)/(1<<20))
	if wsPrivate >= 10<<20 {
		t.Fatalf("WorkingSetPrivate after HibernateD2D = %.2f MB, want < 10 MB", float64(wsPrivate)/(1<<20))
	}
}

func benchSetup(b *testing.B, key string, expanded bool) (*IslandRenderer, *IslandState, *SpringEngine) {
	r := newTestRenderer(b)
	st := newDemoState()
	st.ThemeKey = key
	st.Expanded = expanded
	sp := NewSpringEngine()
	stageH := CompactPillStageH
	if expanded {
		lm := r.ComputeLayoutMetrics(st)
		sp.SetDimensions(PillW, PillH, CardW, lm.CardH)
		stageH = int(math.Ceil(lm.MinWinH))
	}
	sp.SnapShell(expanded)
	sp.SetGaugeTargets(120, 120, 200, true, true)
	if !r.EnsureSurface(410, stageH, 192) {
		b.Fatal("EnsureSurface failed")
	}
	if !r.RenderFrame(st, sp.Frame(), testNowMs, HitNone, HitNone) {
		b.Fatal("warm-up RenderFrame failed")
	}
	return r, st, sp
}

func benchRender(b *testing.B, key string, expanded bool) {
	r, st, sp := benchSetup(b, key, expanded)
	frame := sp.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !r.RenderFrame(st, frame, testNowMs, HitNone, HitNone) {
			b.Fatal("RenderFrame failed")
		}
	}
	b.StopTimer()
	requireNoComErrors(b, r)
}

func BenchmarkRenderPill(b *testing.B) {
	b.Run("macaron_light", func(b *testing.B) { benchRender(b, "macaron:light", false) })
	b.Run("kairos_mocha", func(b *testing.B) { benchRender(b, "kairos:mocha", false) })
}

func BenchmarkRenderExpanded(b *testing.B) {
	b.Run("macaron_light", func(b *testing.B) { benchRender(b, "macaron:light", true) })
	b.Run("kairos_mocha", func(b *testing.B) { benchRender(b, "kairos:mocha", true) })
}

func BenchmarkRenderBusyHalo(b *testing.B) {
	r, st, sp := benchSetup(b, "macaron:light", false)
	sp.SetBusyPulse(true)
	sp.ResetClock(0)
	frames := make([]MorphFrame, 16)
	for i := range frames {
		sp.Step(float64(i+1) * PulseMinIntervalSec)
		frames[i] = sp.Frame()
	}
	if !r.CanRenderBusyHaloOnly(410, CompactPillStageH, 192) {
		b.Fatal("fast halo path unavailable")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !r.RenderBusyHaloOnly(st, frames[i&15]) {
			b.Fatal("RenderBusyHaloOnly failed")
		}
	}
}

func TestPackArm64CallFrame(t *testing.T) {
	// Struct offsets must match com_arm64.s (ints=0, floats=64, nstack=128, stack=136).
	var zero arm64CallFrame
	if got := unsafe.Offsetof(zero.ints); got != 0 {
		t.Fatalf("ints offset = %d, want 0", got)
	}
	if got := unsafe.Offsetof(zero.floats); got != 64 {
		t.Fatalf("floats offset = %d, want 64", got)
	}
	if got := unsafe.Offsetof(zero.nstack); got != 128 {
		t.Fatalf("nstack offset = %d, want 128", got)
	}
	if got := unsafe.Offsetof(zero.stack); got != 136 {
		t.Fatalf("stack offset = %d, want 136", got)
	}

	// DrawLine(this, point0, point1, brush, strokeWidth, strokeStyle):
	// ints: [this, brush, strokeStyle], floats: [p0.x, p0.y, p1.x, p1.y, width], nstack: 0.
	p0 := packPoint2F(1.5, 2.5)
	p1 := packPoint2F(3.5, 4.5)
	drawLineSig := sig(argPoint, argPoint, argInt, argFloat, argInt)
	f := packArm64CallFrame(0x100, drawLineSig, []uintptr{p0, p1, 0x200, f32(2.25), 0x300})
	if f.ints[0] != 0x100 || f.ints[1] != 0x200 || f.ints[2] != 0x300 {
		t.Fatalf("DrawLine ints = %#x", f.ints[:3])
	}
	wantFloats := []float32{1.5, 2.5, 3.5, 4.5, 2.25}
	for i, w := range wantFloats {
		if got := math.Float32frombits(uint32(f.floats[i])); got != w {
			t.Fatalf("DrawLine floats[%d] = %v, want %v", i, got, w)
		}
	}
	if f.nstack != 0 {
		t.Fatalf("DrawLine nstack = %d, want 0", f.nstack)
	}

	// Integer spill past X0..X7 (this + 9 int args -> 2 on stack).
	intArgs := []uintptr{1, 2, 3, 4, 5, 6, 7, 8, 9}
	fi := packArm64CallFrame(0xAA, 0, intArgs)
	if fi.ints[0] != 0xAA || fi.ints[7] != 7 || fi.nstack != 2 || fi.stack[0] != 8 || fi.stack[1] != 9 {
		t.Fatalf("int spill frame = ints:%v nstack:%d stack:%v", fi.ints, fi.nstack, fi.stack[:3])
	}

	// HFA point when 7 float regs are already used (nf=7): point cannot split
	// across V7 and stack, so it spills intact to stack and exhausts V regs,
	// forcing a subsequent float onto the stack too.
	s7 := sig(argFloat, argFloat, argFloat, argFloat, argFloat, argFloat, argFloat, argPoint, argFloat)
	pSpill := packPoint2F(11.0, 12.0)
	f7 := packArm64CallFrame(0xBB, s7, []uintptr{
		f32(1), f32(2), f32(3), f32(4), f32(5), f32(6), f32(7), pSpill, f32(99),
	})
	if f7.nstack != 2 || f7.stack[0] != pSpill || f7.stack[1] != f32(99) {
		t.Fatalf("HFA boundary spill = nstack:%d stack[0]=%#x stack[1]=%#x (want %#x, %#x)",
			f7.nstack, f7.stack[0], f7.stack[1], pSpill, f32(99))
	}
	if f7.floats[7] != 0 {
		t.Fatalf("V7 must stay unused when HFA spills, got %#x", f7.floats[7])
	}
}

func TestGetProcessMemoryInfoFallback(t *testing.T) {
	pm, ok := GetProcessMemoryInfo()
	if !ok || pm.WorkingSet == 0 || pm.PrivateUsage == 0 {
		t.Fatalf("GetProcessMemoryInfo() = %+v, ok=%v", pm, ok)
	}
	// Verify legacy PROCESS_MEMORY_COUNTERS_EX struct layout directly against Win32 API.
	proc, _, _ := procGetCurrentProcess.Call()
	var c1 processMemoryCountersEx
	c1.CB = uint32(unsafe.Sizeof(c1))
	r, _, _ := procGetProcessMemoryInfo.Call(proc, uintptr(unsafe.Pointer(&c1)), uintptr(c1.CB))
	if r == 0 || c1.WorkingSetSize == 0 || c1.PrivateUsage == 0 {
		t.Fatalf("PROCESS_MEMORY_COUNTERS_EX fallback call failed: r=%d ws=%d priv=%d", r, c1.WorkingSetSize, c1.PrivateUsage)
	}
}
