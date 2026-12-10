//go:build windows && (amd64 || arm64)

package islandwin

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// Ported 1:1 from native/island-win/src/renderer.{h,cpp}. Layout math keeps
// the C++ float (float32) arithmetic so geometry matches the native island.

const fontFamilyName = "Source Han Sans CN"

var (
	fontFamilyUTF16 = mustUTF16Ptr(fontFamilyName)
	emptyLocale     = mustUTF16Ptr("")
)

func mustUTF16Ptr(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		panic(err)
	}
	return p
}

// HitID identifies a hit-testable region of the island.
type HitID int

const (
	HitNone HitID = iota
	HitShell
	HitAutoFollowBtn
	HitKeepaliveToggleBtn
	HitKeepaliveMinusBtn
	HitKeepalivePlusBtn
	HitQuotaToggleBtn
	HitHostOnlyBtn
	HitLockExpandBtn
	HitThemeBtn
	HitRefreshBtn
	HitCloseBtn
	HitSubtitle
	HitQuotaRow
	HitCopyPromptBtn
	HitCopyBriefBtn
	HitCopyCompactBtn
)

// HitRect is one expanded-card control rectangle in DIPs.
type HitRect struct {
	ID           HitID
	Rect         D2D1RectF
	IsHandCursor bool
}

// LayoutMetrics feeds the spring engine and the host window size.
type LayoutMetrics struct {
	CardH          float64
	MinWinH        float64
	PillTubeInnerW float64
	HeroTubeInnerW float64
	TTLTrackInnerW float64
}

func defaultLayoutMetrics() LayoutMetrics {
	return LayoutMetrics{CardH: 196.0, MinWinH: 256.0, PillTubeInnerW: 52.0, HeroTubeInnerW: 286.1, TTLTrackInnerW: 316.0}
}

// PremulRGBA is a premultiplied color with channels in [0, 1].
type PremulRGBA struct{ B, G, R, A float32 }

func clampf(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if hi < v {
		return hi
	}
	return v
}

func clampi(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if hi < v {
		return hi
	}
	return v
}

// maxf32/minf32 keep std::max/std::min argument semantics.
func maxf32(a, b float32) float32 {
	if a < b {
		return b
	}
	return a
}

func minf32(a, b float32) float32 {
	if b < a {
		return b
	}
	return a
}

func ceilf(v float32) float32  { return float32(math.Ceil(float64(v))) }
func floorf(v float32) float32 { return float32(math.Floor(float64(v))) }
func roundf(v float32) float32 { return float32(math.Round(float64(v))) }
func llroundf(v float32) int   { return int(math.Round(float64(v))) }
func absf(v float32) float32   { return float32(math.Abs(float64(v))) }

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsInf(f, 0) && !math.IsNaN(f)
}

func argbToD2D(argb uint32, opacityMul float32) D2D1ColorF {
	a := float32((argb>>24)&0xFF) / 255.0
	r := float32((argb>>16)&0xFF) / 255.0
	g := float32((argb>>8)&0xFF) / 255.0
	b := float32(argb&0xFF) / 255.0
	return D2D1ColorF{R: r, G: g, B: b, A: clampf(a*opacityMul, 0, 1)}
}

func withAlpha(rgb uint32, alpha uint8) uint32 {
	return uint32(alpha)<<24 | (rgb & 0x00FFFFFF)
}

func sourceOverStraight(dst PremulRGBA, srcArgb uint32, alphaMul float32) PremulRGBA {
	a := (float32((srcArgb>>24)&0xFF) / 255.0) * clampf(alphaMul, 0, 1)
	r := float32((srcArgb>>16)&0xFF) / 255.0
	g := float32((srcArgb>>8)&0xFF) / 255.0
	b := float32(srcArgb&0xFF) / 255.0
	inv := 1.0 - a
	return PremulRGBA{
		B: b*a + dst.B*inv,
		G: g*a + dst.G*inv,
		R: r*a + dst.R*inv,
		A: a + dst.A*inv,
	}
}

func floatToByte(v float32) uint8 {
	iv := llroundf(clampf(v, 0, 1) * 255.0)
	return uint8(clampi(iv, 0, 255))
}

func buttonOpacityMul(id, hovered, pressed HitID, hoverOp, pressOp float32) float32 {
	if id == pressed {
		return pressOp
	}
	if id == hovered {
		return hoverOp
	}
	return 1.0
}

func shadowAlphas(baseOp float64) (a1, a2, a3 uint8) {
	a1 = uint8(clampi(int(math.Round(baseOp*155.0)), 14, 120))
	a2 = uint8(clampi(int(math.Round(baseOp*92.0)), 9, 80))
	a3 = uint8(clampi(int(math.Round(baseOp*48.0)), 5, 46))
	return
}

// ComputePillInteriorBg is the analytic color of the compact pill interior:
// three soft shadow layers under the opaque/translucent shell background.
// RenderBusyHaloOnly repaints the halo patch on top of exactly this color.
func ComputePillInteriorBg(t ThemeDef) PremulRGBA {
	a1, a2, a3 := shadowAlphas(t.ShadowOpacity)
	var p PremulRGBA
	p = sourceOverStraight(p, withAlpha(t.ShadowColor, a3), 1)
	p = sourceOverStraight(p, withAlpha(t.ShadowColor, a2), 1)
	p = sourceOverStraight(p, withAlpha(t.ShadowColor, a1), 1)
	p = sourceOverStraight(p, t.ShellBg, 1)
	return p
}

func pt(x, y float32) D2D1PointF { return D2D1PointF{x, y} }

func rectF(l, t, r, b float32) D2D1RectF { return D2D1RectF{l, t, r, b} }

func watermarkPick(wm string, crit, warn, ok uint32) uint32 {
	switch wm {
	case "critical":
		return crit
	case "warn":
		return warn
	}
	return ok
}

func weightFor(isComic bool, comic, plain uint32) uint32 {
	if isComic {
		return comic
	}
	return plain
}

type textFormatKey struct {
	sizeTenth int
	weight    uint32
	hAlign    uint32
	vAlign    uint32
	ellipsis  bool
}

type comicGeoKey struct {
	text      string
	sizeTenth int
	heavy     bool
}

type comicGeoEntry struct {
	geo    uintptr
	width  float32
	height float32
	optCy  float32
}

type expandedLayout struct {
	expLeft, expTop, expW, totalH float32

	row0Rect       D2D1RectF
	autoFollowRect D2D1RectF
	keepGroupRect  D2D1RectF
	keepToggleRect D2D1RectF
	keepSepRect    D2D1RectF
	keepMinusRect  D2D1RectF
	keepMaxRect    D2D1RectF
	keepPlusRect   D2D1RectF

	showQuotaToggle bool
	quotaToggleRect D2D1RectF
	hostOnlyRect    D2D1RectF
	lockExpandRect  D2D1RectF
	themeBtnRect    D2D1RectF
	refreshBtnRect  D2D1RectF
	closeBtnRect    D2D1RectF

	heroBoxRect    D2D1RectF
	heroHeaderRect D2D1RectF
	heroLabelRect  D2D1RectF
	heroTokensRect D2D1RectF
	pctPillRect    D2D1RectF
	wmPillRect     D2D1RectF
	heroThermRect  D2D1RectF
	showSubtitle   bool
	subtitleRect   D2D1RectF

	ttlHeaderRect D2D1RectF
	ttlTrackRect  D2D1RectF

	showQuotaRow   bool
	quotaRowRect   D2D1RectF
	quota5hColRect D2D1RectF
	quotaWkColRect D2D1RectF

	copyPromptRect  D2D1RectF
	copyBriefRect   D2D1RectF
	copyCompactRect D2D1RectF

	heroTubeInnerW float32
	ttlTrackInnerW float32
}

func defaultExpandedLayout() expandedLayout {
	return expandedLayout{expLeft: 44.0, expTop: 22.0, expW: 322.0, totalH: 172.0, heroTubeInnerW: 286.1, ttlTrackInnerW: 316.0}
}

// drawScratch holds every struct passed to Direct2D/DirectWrite by pointer.
// It lives on the heap with the renderer, so draw calls do not allocate.
type drawScratch struct {
	rect      D2D1RectF
	rrect     D2D1RoundedRect
	ellipse   D2D1Ellipse
	color     D2D1ColorF
	matrix    D2D1Matrix3x2F
	arc       D2D1ArcSegment
	stops     [2]D2D1GradientStop
	gradProps d2d1LinearGradientBrushProps
	metrics   DWriteTextMetrics
	lines     [1]DWriteLineMetrics
	bounds    D2D1RectF
	trimming  dwriteTrimming
	fm        DWriteFontMetrics
	bindRect  winRect
	rtProps   d2d1RenderTargetProps
	stroke    d2d1StrokeStyleProps
	u16       []uint16
}

// CompactPillStageH is the stage height (DIPs) of the collapsed pill window.
const CompactPillStageH = 68

// IslandRenderer draws the island with Software Direct2D into a 32-bit
// premultiplied DIB section that the host presents with UpdateLayeredWindow.
// It must be used from one goroutine at a time.
type IslandRenderer struct {
	d2dFactory        ID2D1Factory
	dwriteFactory     IDWriteFactory
	tabularTypography IDWriteTypography
	roundStroke       ID2D1StrokeStyle

	rt          ID2D1DCRenderTarget
	solidBrush  ID2D1SolidColorBrush
	strokeBrush ID2D1SolidColorBrush
	viewOpacity float32
	curTx       D2D1Matrix3x2F

	memDC     uintptr
	dibBitmap uintptr
	oldBitmap uintptr
	dibBits   unsafe.Pointer

	stageDipW, stageDipH int
	pixelW, pixelH       int
	dpi                  uint32

	formatCache map[textFormatKey]IDWriteTextFormat
	comicCache  map[comicGeoKey]*comicGeoEntry
	hitRects    []HitRect

	fontMetricsLoaded  bool
	fontAscentRatio    float32
	fontDescentRatio   float32
	fontLineGapRatio   float32
	lastPillTubeInnerW float32
	pillStaticReady    bool

	collector *glyphOutlineCollector
	sc        *drawScratch

	comErrors int
	lastErrHR uint32
}

// NewIslandRenderer returns a renderer with the C++ default field values.
func NewIslandRenderer() *IslandRenderer {
	return &IslandRenderer{
		viewOpacity:        1.0,
		curTx:              identityMatrix(),
		dpi:                96,
		formatCache:        map[textFormatKey]IDWriteTextFormat{},
		comicCache:         map[comicGeoKey]*comicGeoEntry{},
		fontAscentRatio:    0.880,
		fontDescentRatio:   0.120,
		lastPillTubeInnerW: 52.0,
		collector:          newGlyphOutlineCollector(),
		sc:                 &drawScratch{},
	}
}

func (r *IslandRenderer) noteHR(hr uint32) {
	if failed(uintptr(hr)) {
		r.comErrors++
		r.lastErrHR = hr
	}
}

// ComErrorCount returns how many failing HRESULTs the renderer has seen and
// the most recent one.
func (r *IslandRenderer) ComErrorCount() (int, uint32) { return r.comErrors, r.lastErrHR }

func (r *IslandRenderer) PixelWidth() int             { return r.pixelW }
func (r *IslandRenderer) PixelHeight() int            { return r.pixelH }
func (r *IslandRenderer) StageDipHeight() int         { return r.stageDipH }
func (r *IslandRenderer) Dpi() uint32                 { return r.dpi }
func (r *IslandRenderer) LastPillTubeInnerW() float64 { return float64(r.lastPillTubeInnerW) }

// DibPixels exposes the premultiplied BGRA surface (nil without a surface).
func (r *IslandRenderer) DibPixels() []byte {
	if r.dibBits == nil || r.pixelW <= 0 || r.pixelH <= 0 {
		return nil
	}
	return unsafe.Slice((*byte)(r.dibBits), r.pixelW*r.pixelH*4)
}

func (r *IslandRenderer) ensureDWrite() bool {
	if r.dwriteFactory == 0 {
		f, hr := dwriteCreateFactory()
		if hr != 0 || f == 0 {
			r.noteHR(hr)
			return false
		}
		r.dwriteFactory = f
	}
	if r.tabularTypography == 0 && r.dwriteFactory != 0 {
		typo, hr := r.dwriteFactory.CreateTypography()
		r.noteHR(hr)
		if hr == 0 && typo != 0 {
			r.tabularTypography = typo
			r.noteHR(typo.AddFontFeature(dwriteFeatureTabularFigures, 1))
			r.noteHR(typo.AddFontFeature(dwriteFeatureLiningFigures, 1))
		}
	}
	if !r.fontMetricsLoaded && r.dwriteFactory != 0 {
		r.fontMetricsLoaded = true
		r.fontAscentRatio = 0.880
		r.fontDescentRatio = 0.120
		r.fontLineGapRatio = 0.0
		r.loadFontMetrics()
	}
	return true
}

func (r *IslandRenderer) loadFontMetrics() {
	coll, hr := r.dwriteFactory.GetSystemFontCollection()
	if hr != 0 || coll == 0 {
		r.noteHR(hr)
		return
	}
	defer coll.Release()
	idx, exists, hr := coll.FindFamilyName(fontFamilyUTF16)
	if hr != 0 || !exists {
		r.noteHR(hr)
		return
	}
	family, hr := coll.GetFontFamily(idx)
	if hr != 0 || family == 0 {
		r.noteHR(hr)
		return
	}
	defer family.Release()
	font, hr := family.GetFirstMatchingFont(dwriteFontWeightBold)
	if hr != 0 || font == 0 {
		r.noteHR(hr)
		return
	}
	defer font.Release()
	r.sc.fm = DWriteFontMetrics{}
	font.GetMetrics(&r.sc.fm)
	fm := r.sc.fm
	if fm.DesignUnitsPerEm > 0 {
		invUpm := 1.0 / float32(fm.DesignUnitsPerEm)
		r.fontAscentRatio = float32(fm.Ascent) * invUpm
		r.fontDescentRatio = float32(fm.Descent) * invUpm
		r.fontLineGapRatio = float32(max(0, int(fm.LineGap))) * invUpm
	}
}

func (r *IslandRenderer) ensureD2D() bool {
	if r.d2dFactory == 0 {
		f, hr := d2dCreateFactory()
		if hr != 0 || f == 0 {
			r.noteHR(hr)
			return false
		}
		r.d2dFactory = f
	}
	if r.roundStroke == 0 && r.d2dFactory != 0 {
		r.sc.stroke = d2d1StrokeStyleProps{
			StartCap: d2d1CapRound, EndCap: d2d1CapRound, DashCap: d2d1CapRound,
			LineJoin: d2d1LineJoinRound, MiterLimit: 10.0,
		}
		s, hr := r.d2dFactory.CreateStrokeStyle(&r.sc.stroke)
		r.noteHR(hr)
		r.roundStroke = s
	}
	return true
}

func (r *IslandRenderer) ensureRenderTarget() bool {
	if r.rt != 0 && r.solidBrush != 0 && r.strokeBrush != 0 {
		return true
	}
	if r.pixelW <= 0 || r.pixelH <= 0 || r.memDC == 0 {
		return false
	}
	if !r.ensureD2D() {
		return false
	}
	if r.rt == 0 {
		r.sc.rtProps = d2d1RenderTargetProps{
			Type:        d2d1RenderTargetTypeSoftware,
			PixelFormat: d2d1PixelFormat{Format: dxgiFormatB8G8R8A8Unorm, AlphaMode: d2d1AlphaModePremultiplied},
			DpiX:        float32(r.dpi),
			DpiY:        float32(r.dpi),
		}
		rt, hr := r.d2dFactory.CreateDCRenderTarget(&r.sc.rtProps)
		if hr != 0 || rt == 0 {
			r.noteHR(hr)
			return false
		}
		r.sc.bindRect = winRect{0, 0, int32(r.pixelW), int32(r.pixelH)}
		if hr := rt.BindDC(r.memDC, &r.sc.bindRect); failed(uintptr(hr)) {
			r.noteHR(hr)
			rt.Release()
			return false
		}
		rt.SetAntialiasMode(d2d1AntialiasPerPrimitive)
		rt.SetTextAntialiasMode(d2d1TextAntialiasGrayscale)
		r.rt = rt
	}
	if r.solidBrush == 0 {
		r.sc.color = D2D1ColorF{1, 1, 1, 1}
		b, hr := r.rt.CreateSolidColorBrush(&r.sc.color)
		if hr != 0 || b == 0 {
			r.noteHR(hr)
			r.rt.Release()
			r.rt = 0
			return false
		}
		r.solidBrush = b
	}
	if r.strokeBrush == 0 {
		r.sc.color = D2D1ColorF{1, 1, 1, 1}
		b, hr := r.rt.CreateSolidColorBrush(&r.sc.color)
		if hr != 0 || b == 0 {
			r.noteHR(hr)
			r.solidBrush.Release()
			r.solidBrush = 0
			r.rt.Release()
			r.rt = 0
			return false
		}
		r.strokeBrush = b
	}
	return true
}

// Initialize creates the DirectWrite and Direct2D factories.
func (r *IslandRenderer) Initialize() bool {
	if !r.ensureDWrite() {
		return false
	}
	return r.ensureD2D()
}

func (r *IslandRenderer) releaseRenderTarget() {
	r.strokeBrush.Release()
	r.strokeBrush = 0
	r.solidBrush.Release()
	r.solidBrush = 0
	r.rt.Release()
	r.rt = 0
}

func (r *IslandRenderer) releaseSurface() {
	r.pillStaticReady = false
	r.releaseRenderTarget()
	if r.memDC != 0 {
		if r.oldBitmap != 0 {
			SelectObject(r.memDC, r.oldBitmap)
			r.oldBitmap = 0
		}
		DeleteDC(r.memDC)
		r.memDC = 0
	}
	if r.dibBitmap != 0 {
		DeleteObject(r.dibBitmap)
		r.dibBitmap = 0
	}
	r.dibBits = nil
	r.stageDipW, r.stageDipH = 0, 0
	r.pixelW, r.pixelH = 0, 0
}

func (r *IslandRenderer) clearComicCache() {
	for k, e := range r.comicCache {
		comRelease(e.geo)
		delete(r.comicCache, k)
	}
}

func (r *IslandRenderer) clearFormatCache() {
	for k, f := range r.formatCache {
		f.Release()
		delete(r.formatCache, k)
	}
}

// Shutdown releases every COM object and the DIB surface.
func (r *IslandRenderer) Shutdown() {
	r.releaseSurface()
	r.clearComicCache()
	r.clearFormatCache()
	r.hitRects = r.hitRects[:0]
	r.collector.reset(0)
	r.roundStroke.Release()
	r.roundStroke = 0
	r.tabularTypography.Release()
	r.tabularTypography = 0
	r.dwriteFactory.Release()
	r.dwriteFactory = 0
	r.d2dFactory.Release()
	r.d2dFactory = 0
	r.fontMetricsLoaded = false
}

// EnsureSurface (re)creates the DIB and render target for a stage of
// stageDipW x stageDipH DIPs at dpi. Shrinking from the expanded card back
// to the compact pill also hibernates Direct2D/DirectWrite.
func (r *IslandRenderer) EnsureSurface(stageDipW, stageDipH int, dpi uint32) bool {
	if stageDipW <= 0 || stageDipH <= 0 {
		return false
	}
	if dpi < 72 {
		dpi = 96
	}
	targetPxW := max(1, int(math.Ceil(float64(stageDipW)*float64(dpi)/96.0)))
	targetPxH := max(1, int(math.Ceil(float64(stageDipH)*float64(dpi)/96.0)))
	if r.memDC != 0 && r.dibBitmap != 0 && r.dibBits != nil &&
		r.stageDipW == stageDipW && r.stageDipH == stageDipH &&
		r.pixelW == targetPxW && r.pixelH == targetPxH && r.dpi == dpi {
		return true
	}

	shrinkingFromExpanded := r.stageDipH > CompactPillStageH && stageDipH <= CompactPillStageH
	r.releaseSurface()
	if shrinkingFromExpanded {
		// Release expanded-card COM caches without a process-wide working-set
		// trim, since ensureRenderTarget immediately rebuilds D2D for the pill.
		r.hibernateD2D(false)
	}

	screen := GetDC(0)
	r.memDC = CreateCompatibleDC(screen)
	if screen != 0 {
		ReleaseDC(0, screen)
	}
	if r.memDC == 0 {
		r.releaseSurface()
		return false
	}
	bmp, bits := CreateDIBSection(r.memDC, targetPxW, targetPxH)
	if bmp == 0 {
		r.releaseSurface()
		return false
	}
	r.dibBitmap = bmp
	r.dibBits = bits
	r.oldBitmap = SelectObject(r.memDC, bmp)

	r.stageDipW, r.stageDipH = stageDipW, stageDipH
	r.pixelW, r.pixelH = targetPxW, targetPxH
	r.dpi = dpi
	return r.ensureRenderTarget()
}

// HibernateD2D releases every Direct2D/DirectWrite object and cache while
// keeping the DIB surface, so RenderBusyHaloOnly keeps working and the next
// RenderFrame rebuilds everything (factories, fonts, comic outlines). It
// then returns freed memory to the OS and trims the working set.
func (r *IslandRenderer) HibernateD2D() {
	r.hibernateD2D(true)
}

func (r *IslandRenderer) hibernateD2D(trim bool) {
	r.releaseRenderTarget()
	r.clearComicCache()
	r.collector.reset(0)
	r.roundStroke.Release()
	r.roundStroke = 0
	r.d2dFactory.Release()
	r.d2dFactory = 0
	r.clearFormatCache()
	r.tabularTypography.Release()
	r.tabularTypography = 0
	r.dwriteFactory.Release()
	r.dwriteFactory = 0
	r.fontMetricsLoaded = false
	r.sc.u16 = nil
	heapCompact()
	debug.FreeOSMemory()
	if trim {
		// Released DirectWrite/Direct2D heap pages stay resident in the native
		// heaps (~10 MB after CJK text rendering); trimming moves them to the
		// standby list so the idle island holds < 1 MB of private working set.
		// The next RenderFrame pays ~2 ms of soft faults on top of the rebuild.
		trimWorkingSet()
	}
}

func (r *IslandRenderer) getTextFormat(fontSize float32, weight, hAlign, vAlign uint32, ellipsis bool) IDWriteTextFormat {
	if !r.ensureDWrite() {
		return 0
	}
	key := textFormatKey{llroundf(fontSize * 10.0), weight, hAlign, vAlign, ellipsis}
	if f, ok := r.formatCache[key]; ok {
		return f
	}
	f, hr := r.dwriteFactory.CreateTextFormat(fontFamilyUTF16, weight, fontSize, emptyLocale)
	if hr != 0 || f == 0 {
		r.noteHR(hr)
		return 0
	}
	f.SetTextAlignment(hAlign)
	f.SetParagraphAlignment(vAlign)
	f.SetWordWrapping(dwriteWordWrapNoWrap)
	if ellipsis {
		if sign, shr := r.dwriteFactory.CreateEllipsisTrimmingSign(f); shr == 0 && sign != 0 {
			r.sc.trimming = dwriteTrimming{Granularity: dwriteTrimmingGranularityChar}
			r.noteHR(f.SetTrimming(&r.sc.trimming, sign))
			sign.Release()
		} else {
			r.noteHR(shr)
		}
	}
	r.formatCache[key] = f
	return f
}

func (r *IslandRenderer) utf16Of(text string) []uint16 {
	buf := r.sc.u16[:0]
	for _, ch := range text {
		buf = utf16.AppendRune(buf, ch)
	}
	r.sc.u16 = buf
	return buf
}

func (r *IslandRenderer) createTextLayout(text string, fontSize float32, weight uint32, maxW, maxH float32, hAlign, vAlign uint32, tabular, ellipsis bool) IDWriteTextLayout {
	if !r.ensureDWrite() {
		return 0
	}
	f := r.getTextFormat(fontSize, weight, hAlign, vAlign, ellipsis)
	if f == 0 {
		return 0
	}
	u := r.utf16Of(text)
	layout, hr := r.dwriteFactory.CreateTextLayout(u, f, maxW, maxH)
	if hr != 0 || layout == 0 {
		r.noteHR(hr)
		return 0
	}
	if tabular && r.tabularTypography != 0 && len(u) > 0 {
		r.noteHR(layout.SetTypography(r.tabularTypography, 0, uint32(len(u))))
	}
	return layout
}

func (r *IslandRenderer) measureText(text string, fontSize float32, weight uint32, tabular bool) D2D1SizeF {
	if text == "" || !r.ensureDWrite() {
		return D2D1SizeF{}
	}
	layout := r.createTextLayout(text, fontSize, weight, 2000.0, 200.0, dwriteTextAlignLeading, dwriteParaAlignNear, tabular, false)
	if layout == 0 {
		return D2D1SizeF{}
	}
	defer layout.Release()
	if hr := layout.GetMetrics(&r.sc.metrics); failed(uintptr(hr)) {
		r.noteHR(hr)
		return D2D1SizeF{}
	}
	return D2D1SizeF{r.sc.metrics.WidthIncludingTrailingWhitespace, r.sc.metrics.Height}
}

func (r *IslandRenderer) getOrBuildComicGeo(text string, fontSize float32, heavy bool) *comicGeoEntry {
	if text == "" || !r.ensureDWrite() {
		return nil
	}
	if r.d2dFactory == 0 && !r.ensureD2D() {
		return nil
	}
	key := comicGeoKey{text, llroundf(fontSize * 10.0), heavy}
	if e, ok := r.comicCache[key]; ok {
		return e
	}

	weight := uint32(dwriteFontWeightBold)
	if heavy {
		weight = dwriteFontWeightHeavy
	}
	em := maxf32(6.0, fontSize)
	layout := r.createTextLayout(text, em, weight, 2000.0, 200.0, dwriteTextAlignLeading, dwriteParaAlignNear, true, false)
	if layout == 0 {
		return nil
	}
	defer layout.Release()

	r.sc.metrics = DWriteTextMetrics{}
	r.noteHR(layout.GetMetrics(&r.sc.metrics))
	width := r.sc.metrics.WidthIncludingTrailingWhitespace
	baseline := em * r.fontAscentRatio
	if n, hr := layout.GetLineMetrics(r.sc.lines[:]); !failed(uintptr(hr)) && n >= 1 {
		baseline = r.sc.lines[0].Baseline
	}

	c := r.collector
	c.reset(r.d2dFactory)
	defer c.releaseGeos()
	if hr := layout.Draw(uintptr(unsafe.Pointer(c)), 0, 0); failed(uintptr(hr)) {
		r.noteHR(hr)
		return nil
	}
	if c.failHR != 0 {
		r.noteHR(c.failHR)
		return nil
	}
	geo, hr := c.buildCombinedGeometry()
	r.noteHR(hr)
	if geo == 0 {
		return nil
	}

	r.sc.bounds = D2D1RectF{}
	bhr := geometryGetBounds(geo, &r.sc.bounds)
	b := r.sc.bounds
	if failed(uintptr(bhr)) ||
		!isFinite32(b.Left) || !isFinite32(b.Top) || !isFinite32(b.Right) || !isFinite32(b.Bottom) ||
		b.Right <= b.Left || b.Bottom <= b.Top {
		comRelease(geo)
		return nil
	}

	ascR := r.fontAscentRatio
	descR := r.fontDescentRatio
	if c.hasFm && c.fm.DesignUnitsPerEm > 0 {
		invUpm := 1.0 / float32(c.fm.DesignUnitsPerEm)
		ascR = float32(c.fm.Ascent) * invUpm
		descR = float32(c.fm.Descent) * invUpm
	}
	emTop := baseline - ascR*em
	emBot := baseline + descR*em
	optCy := (emTop + emBot) * 0.5
	halfSpan := maxf32(optCy-minf32(emTop, b.Top), maxf32(emBot, b.Bottom)-optCy)
	visH := maxf32(1.0, 2.0*halfSpan)

	if len(r.comicCache) >= 64 {
		r.clearComicCache()
	}
	e := &comicGeoEntry{geo: geo, width: width, height: visH, optCy: optCy}
	r.comicCache[key] = e
	return e
}

func (r *IslandRenderer) measureComicText(text string, fontSize float32, heavy bool, strokeThick, shadowOffset float32, hasSecondary bool) D2D1SizeF {
	if text == "" {
		return D2D1SizeF{}
	}
	e := r.getOrBuildComicGeo(text, fontSize, heavy)
	if e == nil {
		return D2D1SizeF{}
	}
	pad := maxf32(0.0, strokeThick*0.5)
	sh := maxf32(0.0, shadowOffset)
	var extraSh float32
	if hasSecondary && sh > 0.0 {
		extraSh = 1.1
	}
	totalSh := sh + extraSh
	return D2D1SizeF{ceilf(e.width + pad*2.0 + totalSh), ceilf(e.height + pad*2.0 + totalSh)}
}

func (r *IslandRenderer) setTransform(m D2D1Matrix3x2F) {
	r.curTx = m
	r.sc.matrix = m
	r.rt.SetTransform(&r.sc.matrix)
}

func (r *IslandRenderer) drawComicText(x, y float32, text string, fontSize float32, heavy bool,
	fillArgb, strokeArgb uint32, strokeThick, shadowOffset float32, hasSecondary bool, secondaryArgb uint32, skewDeg float32) {
	if text == "" || r.rt == 0 {
		return
	}
	e := r.getOrBuildComicGeo(text, fontSize, heavy)
	if e == nil || e.geo == 0 {
		return
	}
	st := maxf32(0.5, strokeThick)
	pad := st * 0.5
	sh := maxf32(0.0, shadowOffset)
	var extraSh float32
	if hasSecondary && sh > 0.0 {
		extraSh = 1.1
	}
	totalSh := sh + extraSh
	totalH := ceilf(e.height + pad*2.0 + totalSh)
	drawY := y + (totalH-totalSh)*0.5 - e.optCy

	savedTx := r.curTx
	baseTx := translationMatrix(x+pad, drawY)
	if absf(skewDeg) > 0.01 {
		center := pt(x+pad+e.width*0.5, drawY+e.optCy)
		baseTx = baseTx.Mul(skewMatrix(skewDeg, 0.0, center))
	}

	if hasSecondary && sh > 0.0 {
		secSh := sh + 1.1
		r.setTransform(translationMatrix(secSh, secSh).Mul(baseTx).Mul(savedTx))
		secBrush := r.brush(secondaryArgb, 1)
		r.rt.DrawGeometry(e.geo, secBrush, st, r.roundStroke)
		r.rt.FillGeometry(e.geo, secBrush)
	}
	if sh > 0.0 {
		r.setTransform(translationMatrix(sh, sh).Mul(baseTx).Mul(savedTx))
		inkBrush := r.brush(strokeArgb, 1)
		r.rt.DrawGeometry(e.geo, inkBrush, st, r.roundStroke)
		r.rt.FillGeometry(e.geo, inkBrush)
	}
	r.setTransform(baseTx.Mul(savedTx))
	r.rt.DrawGeometry(e.geo, r.brush(strokeArgb, 1), st, r.roundStroke)
	r.rt.FillGeometry(e.geo, r.brush(fillArgb, 1))

	r.setTransform(savedTx)
}

func (r *IslandRenderer) drawPlainText(rc D2D1RectF, text string, fontSize float32, weight, argb, hAlign, vAlign uint32, tabular, ellipsis bool) {
	if text == "" || r.rt == 0 {
		return
	}
	w := maxf32(1.0, rc.Right-rc.Left)
	h := maxf32(1.0, rc.Bottom-rc.Top)
	layout := r.createTextLayout(text, fontSize, weight, w, h, hAlign, vAlign, tabular, ellipsis)
	if layout == 0 {
		return
	}
	defer layout.Release()
	if vAlign == dwriteParaAlignCenter && r.fontLineGapRatio > 0.001 && !strings.ContainsAny(text, "\r\n") {
		emH := (r.fontAscentRatio + r.fontDescentRatio) * fontSize
		ascH := r.fontAscentRatio * fontSize
		r.noteHR(layout.SetLineSpacing(dwriteLineSpacingMethodUniform, emH, ascH))
	}
	r.rt.DrawTextLayout(pt(rc.Left, rc.Top), layout, r.brush(argb, 1), d2d1DrawTextOptionsClip)
}

func (r *IslandRenderer) brush(argb uint32, opacityMul float32) uintptr {
	r.sc.color = argbToD2D(argb, opacityMul*r.viewOpacity)
	r.solidBrush.SetColor(&r.sc.color)
	return uintptr(r.solidBrush)
}

func (r *IslandRenderer) strokeBrushOf(argb uint32, opacityMul float32) uintptr {
	r.sc.color = argbToD2D(argb, opacityMul*r.viewOpacity)
	r.strokeBrush.SetColor(&r.sc.color)
	return uintptr(r.strokeBrush)
}

// createHGrad returns an owned left-to-right linear gradient brush.
func (r *IslandRenderer) createHGrad(rc D2D1RectF, argb1, argb2 uint32) ID2D1LinearGradientBrush {
	if r.rt == 0 {
		return 0
	}
	r.sc.stops = [2]D2D1GradientStop{
		{0.0, argbToD2D(argb1, r.viewOpacity)},
		{1.0, argbToD2D(argb2, r.viewOpacity)},
	}
	coll, hr := r.rt.CreateGradientStopCollection(r.sc.stops[:])
	if hr != 0 {
		r.noteHR(hr)
		return 0
	}
	defer coll.Release()
	yMid := (rc.Top + rc.Bottom) * 0.5
	r.sc.gradProps = d2d1LinearGradientBrushProps{Start: pt(rc.Left, yMid), End: pt(rc.Right, yMid)}
	b, hr := r.rt.CreateLinearGradientBrush(&r.sc.gradProps, coll)
	r.noteHR(hr)
	return b
}

func (r *IslandRenderer) fillRect(rc D2D1RectF, brush uintptr) {
	r.sc.rect = rc
	r.rt.FillRectangle(&r.sc.rect, brush)
}

func (r *IslandRenderer) drawRect(rc D2D1RectF, brush uintptr, width float32) {
	r.sc.rect = rc
	r.rt.DrawRectangle(&r.sc.rect, brush, width, 0)
}

func (r *IslandRenderer) fillRR(rc D2D1RectF, rx, ry float32, brush uintptr) {
	r.sc.rrect = D2D1RoundedRect{rc, rx, ry}
	r.rt.FillRoundedRectangle(&r.sc.rrect, brush)
}

func (r *IslandRenderer) drawRR(rc D2D1RectF, rx, ry float32, brush uintptr, width float32, style ID2D1StrokeStyle) {
	r.sc.rrect = D2D1RoundedRect{rc, rx, ry}
	r.rt.DrawRoundedRectangle(&r.sc.rrect, brush, width, style)
}

func (r *IslandRenderer) fillEllipse(c D2D1PointF, rx, ry float32, brush uintptr) {
	r.sc.ellipse = D2D1Ellipse{c, rx, ry}
	r.rt.FillEllipse(&r.sc.ellipse, brush)
}

func (r *IslandRenderer) drawEllipse(c D2D1PointF, rx, ry float32, brush uintptr, width float32) {
	r.sc.ellipse = D2D1Ellipse{c, rx, ry}
	r.rt.DrawEllipse(&r.sc.ellipse, brush, width, 0)
}

// newPath creates a path geometry and opens its sink; geo == 0 on failure.
func (r *IslandRenderer) newPath() (ID2D1PathGeometry, ID2D1GeometrySink) {
	if r.d2dFactory == 0 {
		return 0, 0
	}
	geo, hr := r.d2dFactory.CreatePathGeometry()
	if hr != 0 || geo == 0 {
		r.noteHR(hr)
		return 0, 0
	}
	sink, hr := geo.Open()
	if hr != 0 || sink == 0 {
		r.noteHR(hr)
		geo.Release()
		return 0, 0
	}
	return geo, sink
}

func (r *IslandRenderer) closePath(sink ID2D1GeometrySink) {
	r.noteHR(sink.Close())
	sink.Release()
}

func (r *IslandRenderer) addArc(sink ID2D1GeometrySink, p D2D1PointF, rx, ry float32, sweep, arcSize uint32) {
	r.sc.arc = D2D1ArcSegment{Point: p, Size: D2D1SizeF{rx, ry}, SweepDirection: sweep, ArcSize: arcSize}
	sink.AddArc(&r.sc.arc)
}

func (r *IslandRenderer) drawRightRoundedRect(rc D2D1RectF, rightRadius float32, fill, stroke uintptr, strokeWidth float32, strokeLeft bool) {
	if r.d2dFactory == 0 || r.rt == 0 {
		return
	}
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w <= 0.1 || h <= 0.1 {
		return
	}
	rad := minf32(minf32(rightRadius, w), h*0.5)

	geo, s := r.newPath()
	if geo == 0 {
		return
	}
	defer geo.Release()
	s.BeginFigure(pt(rc.Left, rc.Top), d2d1FigureBeginFilled)
	s.AddLine(pt(rc.Right-rad, rc.Top))
	if rad > 0.05 {
		r.addArc(s, pt(rc.Right, rc.Top+rad), rad, rad, d2d1SweepClockwise, d2d1ArcSizeSmall)
		s.AddLine(pt(rc.Right, rc.Bottom-rad))
		r.addArc(s, pt(rc.Right-rad, rc.Bottom), rad, rad, d2d1SweepClockwise, d2d1ArcSizeSmall)
	} else {
		s.AddLine(pt(rc.Right, rc.Bottom))
	}
	s.AddLine(pt(rc.Left, rc.Bottom))
	s.EndFigure(d2d1FigureEndClosed)
	r.closePath(s)

	if fill != 0 {
		r.rt.FillGeometry(uintptr(geo), fill)
	}
	if stroke == 0 || strokeWidth <= 0.0 {
		return
	}
	if strokeLeft {
		r.rt.DrawGeometry(uintptr(geo), stroke, strokeWidth, 0)
		return
	}
	// Open path without the left edge (BorderThickness="0,1,1,1").
	bgeo, bs := r.newPath()
	if bgeo == 0 {
		return
	}
	defer bgeo.Release()
	half := strokeWidth * 0.5
	t := rc.Top + half
	b := rc.Bottom - half
	rr := rc.Right - half
	ar := maxf32(0.0, rad-half)
	bs.BeginFigure(pt(rc.Left, t), d2d1FigureBeginHollow)
	bs.AddLine(pt(rr-ar, t))
	if ar > 0.05 {
		r.addArc(bs, pt(rr, t+ar), ar, ar, d2d1SweepClockwise, d2d1ArcSizeSmall)
		bs.AddLine(pt(rr, b-ar))
		r.addArc(bs, pt(rr-ar, b), ar, ar, d2d1SweepClockwise, d2d1ArcSizeSmall)
	} else {
		bs.AddLine(pt(rr, b))
	}
	bs.AddLine(pt(rc.Left, b))
	bs.EndFigure(d2d1FigureEndOpen)
	r.closePath(bs)
	r.rt.DrawGeometry(uintptr(bgeo), stroke, strokeWidth, 0)
}

func (r *IslandRenderer) buildChamferedGeometry(rc D2D1RectF, chamfer float32) ID2D1PathGeometry {
	if r.d2dFactory == 0 {
		return 0
	}
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w <= 0.5 || h <= 0.5 {
		return 0
	}
	c := clampf(chamfer, 0.0, minf32(w, h)*0.46)
	geo, s := r.newPath()
	if geo == 0 {
		return 0
	}
	s.BeginFigure(pt(rc.Left, rc.Top), d2d1FigureBeginFilled)
	s.AddLine(pt(rc.Right-c, rc.Top))
	if c > 0.05 {
		s.AddLine(pt(rc.Right, rc.Top+c))
	}
	s.AddLine(pt(rc.Right, rc.Bottom))
	s.AddLine(pt(rc.Left+c, rc.Bottom))
	if c > 0.05 {
		s.AddLine(pt(rc.Left, rc.Bottom-c))
	}
	s.EndFigure(d2d1FigureEndClosed)
	r.closePath(s)
	return geo
}

func (r *IslandRenderer) drawDiamond(center D2D1PointF, radius float32, fillArgb uint32, fillOpMul float32, strokeArgb uint32, strokeW float32) {
	if r.d2dFactory == 0 || r.rt == 0 || radius <= 0.1 {
		return
	}
	geo, s := r.newPath()
	if geo == 0 {
		return
	}
	defer geo.Release()
	s.BeginFigure(pt(center.X, center.Y-radius), d2d1FigureBeginFilled)
	s.AddLine(pt(center.X+radius, center.Y))
	s.AddLine(pt(center.X, center.Y+radius))
	s.AddLine(pt(center.X-radius, center.Y))
	s.EndFigure(d2d1FigureEndClosed)
	r.closePath(s)

	if fillArgb>>24 != 0 && fillOpMul > 0.001 {
		r.rt.FillGeometry(uintptr(geo), r.brush(fillArgb, fillOpMul))
	}
	if strokeW > 0.05 && strokeArgb>>24 != 0 {
		r.rt.DrawGeometry(uintptr(geo), r.strokeBrushOf(strokeArgb, 1), strokeW, 0)
	}
}

func (r *IslandRenderer) drawComicHazardStripe(inner D2D1RectF, topRightChamfer, stripeH float32, colorA, colorB, inkRuleColor uint32) {
	if r.d2dFactory == 0 || r.rt == 0 {
		return
	}
	w := inner.Right - inner.Left
	h := minf32(stripeH, inner.Bottom-inner.Top)
	if w <= 2.0 || h <= 0.5 {
		return
	}
	c := clampf(topRightChamfer, 0.0, w*0.45)
	topRightX := inner.Right - c
	botY := inner.Top + h
	botRightX := minf32(inner.Right, topRightX+h)

	if geo, s := r.newPath(); geo != 0 {
		s.BeginFigure(pt(inner.Left, inner.Top), d2d1FigureBeginFilled)
		s.AddLine(pt(topRightX, inner.Top))
		s.AddLine(pt(botRightX, botY))
		s.AddLine(pt(inner.Left, botY))
		s.EndFigure(d2d1FigureEndClosed)
		r.closePath(s)
		r.rt.FillGeometry(uintptr(geo), r.brush(colorB, 1))
		geo.Release()
	}

	// -45deg diagonal colorA bands (bandW = 8 DIP, period = 16 DIP) clipped analytically.
	const bandW = float32(8.0)
	const period = float32(16.0)
	for xStart := inner.Left - h; xStart < botRightX+bandW; xStart += period {
		t0 := clampf(xStart, inner.Left, topRightX)
		t1 := clampf(xStart+bandW, inner.Left, topRightX)
		b0 := clampf(xStart+h, inner.Left, botRightX)
		b1 := clampf(xStart+bandW+h, inner.Left, botRightX)
		if t1 <= t0+0.05 && b1 <= b0+0.05 {
			continue
		}
		if geo, s := r.newPath(); geo != 0 {
			s.BeginFigure(pt(t0, inner.Top), d2d1FigureBeginFilled)
			s.AddLine(pt(t1, inner.Top))
			s.AddLine(pt(b1, botY))
			s.AddLine(pt(b0, botY))
			s.EndFigure(d2d1FigureEndClosed)
			r.closePath(s)
			r.rt.FillGeometry(uintptr(geo), r.brush(colorA, 1))
			geo.Release()
		}
	}

	ruleY := botY + 0.5
	ruleRightX := minf32(inner.Right, topRightX+h+0.5)
	r.rt.DrawLine(pt(inner.Left, ruleY), pt(ruleRightX, ruleY), r.brush(inkRuleColor, 1), 1.2, 0)
}

func (r *IslandRenderer) buildExpandedLayout(state *IslandState, t *ThemeDef) expandedLayout {
	lay := defaultExpandedLayout()
	isZh := state.IsZh()
	isComic := t.IsComic
	if isComic {
		lay.expTop = 24.0
	}

	x0 := lay.expLeft
	y := lay.expTop
	w := lay.expW

	// Row 0: top micro control strip.
	afText := GetUIText("locked", isZh)
	if state.AutoFollow {
		afText = GetUIText("autoFollow", isZh)
	}
	kaText := GetUIText("keepOff", isZh)
	if state.KeepaliveOn {
		kaText = GetUIText("keepOn", isZh)
	}
	kaMaxText := "×" + strconv.Itoa(state.KeepaliveMax)

	var afSz, kaSz D2D1SizeF
	if isComic {
		afSz = r.measureComicText(afText, 10.5, false, 1.8, 0.9, false)
		kaSz = r.measureComicText(kaText, 10.5, false, 1.8, 0.9, false)
	} else {
		afSz = r.measureText(afText, 10.5, dwriteFontWeightBold, false)
		kaSz = r.measureText(kaText, 10.5, dwriteFontWeightBold, false)
	}
	kaMaxSz := r.measureText(kaMaxText, 10.5, dwriteFontWeightBold, true)

	chipBorder := float32(1.2)
	if isComic {
		chipBorder = 1.6
	}
	afW := ceilf(afSz.Width + 11.0 + chipBorder*2.0)
	afH := float32(20.0)
	kaToggleW := ceilf(kaSz.Width + 10.0)
	kaMaxW := ceilf(kaMaxSz.Width + 2.0)
	kaGroupW := kaToggleW + 1.0 + 14.0 + kaMaxW + 14.0 + chipBorder*2.0
	kaGroupH := float32(20.0)

	row0H := maxf32(maxf32(20.0, afH), kaGroupH)
	lay.row0Rect = rectF(x0, y, x0+w, y+row0H)

	afTop := y + (row0H-afH)*0.5
	lay.autoFollowRect = rectF(x0, afTop, x0+afW, afTop+afH)

	kgLeft := lay.autoFollowRect.Right + 4.0
	kgTop := y + (row0H-kaGroupH)*0.5
	lay.keepGroupRect = rectF(kgLeft, kgTop, kgLeft+kaGroupW, kgTop+kaGroupH)

	kx := kgLeft + chipBorder
	kyInnerTop := kgTop + chipBorder
	kyInnerBot := kgTop + kaGroupH - chipBorder
	lay.keepToggleRect = rectF(kx, kyInnerTop, kx+kaToggleW, kyInnerBot)
	kx += kaToggleW
	sepTop := kgTop + (kaGroupH-12.0)*0.5
	lay.keepSepRect = rectF(kx, sepTop, kx+1.0, sepTop+12.0)
	kx += 1.0
	lay.keepMinusRect = rectF(kx, kyInnerTop, kx+14.0, kyInnerBot)
	kx += 14.0
	lay.keepMaxRect = rectF(kx, kyInnerTop, kx+kaMaxW, kyInnerBot)
	kx += kaMaxW
	lay.keepPlusRect = rectF(kx, kyInnerTop, kx+14.0, kyInnerBot)

	// Right icon buttons (20x20, 2 DIP gap).
	iconTop := y + (row0H-20.0)*0.5
	rx := x0 + w
	allocRightIcon := func() D2D1RectF {
		out := rectF(rx-20.0, iconTop, rx, iconTop+20.0)
		rx -= 22.0
		return out
	}
	lay.closeBtnRect = allocRightIcon()
	lay.refreshBtnRect = allocRightIcon()
	lay.themeBtnRect = allocRightIcon()
	lay.lockExpandRect = allocRightIcon()
	lay.hostOnlyRect = allocRightIcon()
	lay.showQuotaToggle = state.QuotaAvailable
	if lay.showQuotaToggle {
		lay.quotaToggleRect = allocRightIcon()
	}

	y += row0H + 8.0

	// Row 1: HeroBox.
	heroPadL, heroPadT, heroPadR, heroPadB := float32(10.0), float32(7.0), float32(10.0), float32(8.0)
	heroBtL, heroBtT, heroBtR, heroBtB := float32(1.3), float32(1.3), float32(1.3), float32(1.3)
	if isComic {
		heroBtL, heroBtT, heroBtR, heroBtB = 5.0, 2.2, 2.2, 2.2
	}

	hx := x0 + heroBtL + heroPadL
	hw := w - heroBtL - heroBtR - heroPadL - heroPadR

	heroTokStr, heroPctStr := heroStrings(state)
	wmStr := watermarkText(state.Watermark, isZh)

	lblSz := r.measureText("CONTEXT", 10.0, weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold), false)
	var tokSz, pctSz, wmSz D2D1SizeF
	if isComic {
		tokSz = r.measureComicText(heroTokStr, 15.5, true, 2.8, 1.4, t.HasComicSecondaryShadow())
		pctSz = r.measureComicText(heroPctStr, 12.0, true, 2.4, 1.2, t.HasComicSecondaryShadow())
		wmSz = r.measureComicText(wmStr, 10.0, false, 2.0, 0.9, false)
	} else {
		tokSz = r.measureText(heroTokStr, 15.5, dwriteFontWeightBold, true)
		pctSz = r.measureText(heroPctStr, 10.5, dwriteFontWeightBold, true)
		wmSz = r.measureText(wmStr, 10.0, dwriteFontWeightBold, false)
	}

	badgeH := float32(20.0)
	pctPillW := ceilf(pctSz.Width + 12.0 + 2.0)
	if isComic {
		pctPillW = ceilf(pctSz.Width + 4.0)
	}
	pctPillH := badgeH
	wmPillW := ceilf(wmSz.Width + 12.0 + 2.0)
	wmPillH := badgeH

	headerH := maxf32(maxf32(maxf32(maxf32(lblSz.Height, tokSz.Height), pctPillH), wmPillH), 20.0)
	hy := y + heroBtT + heroPadT
	lay.heroHeaderRect = rectF(hx, hy, hx+hw, hy+headerH)

	lblTop := hy + (headerH-lblSz.Height)*0.5
	lay.heroLabelRect = rectF(hx, lblTop, hx+ceilf(lblSz.Width), lblTop+lblSz.Height)
	tokLeft := lay.heroLabelRect.Right + 6.0
	tokTop := hy + (headerH-tokSz.Height)*0.5
	lay.heroTokensRect = rectF(tokLeft, tokTop, tokLeft+ceilf(tokSz.Width), tokTop+tokSz.Height)

	wmLeft := hx + hw - wmPillW
	wmTop := hy + (headerH-wmPillH)*0.5
	lay.wmPillRect = rectF(wmLeft, wmTop, wmLeft+wmPillW, wmTop+wmPillH)

	pctGap := float32(4.0)
	if isComic {
		pctGap = 6.0
	}
	pctLeft := wmLeft - pctGap - pctPillW
	pctTop := hy + (headerH-pctPillH)*0.5
	lay.pctPillRect = rectF(pctLeft, pctTop, pctLeft+pctPillW, pctTop+pctPillH)

	thermTop := hy + headerH + 6.0
	thermH := float32(17.0)
	if isComic {
		thermH = 15.0
	}
	lay.heroThermRect = rectF(hx, thermTop, hx+hw, thermTop+thermH)
	if isComic {
		lay.heroTubeInnerW = maxf32(100.0, hw-4.4)
	} else {
		lay.heroTubeInnerW = maxf32(100.0, hw-13.3)
	}

	heroInnerEndY := thermTop + thermH
	lay.showSubtitle = state.HasVisibleSubtitle()
	if lay.showSubtitle {
		subSz := r.measureText("Ag", 9.5, dwriteFontWeightMedium, false)
		subH := maxf32(13.0, ceilf(subSz.Height))
		subTop := heroInnerEndY + 5.0
		lay.subtitleRect = rectF(hx, subTop, hx+hw, subTop+subH)
		heroInnerEndY = subTop + subH
	}

	heroBot := heroInnerEndY + heroPadB + heroBtB
	lay.heroBoxRect = rectF(x0, y, x0+w, heroBot)
	y = heroBot + 8.0

	// Row 2: prompt cache TTL row (Margin 2,0,2,9).
	ttlX := x0 + 2.0
	ttlW := w - 4.0
	ttlSz := r.measureText("TTL", 10.5, weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold), false)
	ttlHdrH := maxf32(14.0, ceilf(ttlSz.Height))
	lay.ttlHeaderRect = rectF(ttlX, y, ttlX+ttlW, y+ttlHdrH)
	ttlTrackTop := y + ttlHdrH + 4.0
	lay.ttlTrackRect = rectF(ttlX, ttlTrackTop, ttlX+ttlW, ttlTrackTop+5.5)
	lay.ttlTrackInnerW = maxf32(100.0, ttlW-2.0)
	y = ttlTrackTop + 5.5 + 9.0

	// Row 3: quota row (optional).
	lay.showQuotaRow = state.ShouldShowQuotaRow()
	if lay.showQuotaRow {
		qSz := r.measureText("5h 94%", 9.5, weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold), false)
		qHdrH := maxf32(13.0, ceilf(qSz.Height))
		qInnerH := qHdrH + 3.5 + 4.5
		qRowH := qInnerH + 5.0 + 6.0 + 2.0 // padding 7,5,7,6 + border 1*2
		lay.quotaRowRect = rectF(x0, y, x0+w, y+qRowH)

		qInnerL := x0 + 8.0
		qInnerR := x0 + w - 8.0
		qInnerT := y + 6.0
		qInnerB := y + 6.0 + qInnerH
		colW := (qInnerR - qInnerL - 10.0) * 0.5
		lay.quota5hColRect = rectF(qInnerL, qInnerT, qInnerL+colW, qInnerB)
		lay.quotaWkColRect = rectF(qInnerL+colW+10.0, qInnerT, qInnerR, qInnerB)

		y += qRowH + 8.0
	}

	// Row 4: action buttons (3 equal cols, 6 DIP gap, height 28).
	btnW := (w - 12.0) / 3.0
	btnH := float32(28.0)
	lay.copyPromptRect = rectF(x0, y, x0+btnW, y+btnH)
	lay.copyBriefRect = rectF(x0+btnW+6.0, y, x0+btnW*2.0+6.0, y+btnH)
	lay.copyCompactRect = rectF(x0+(btnW+6.0)*2.0, y, x0+w, y+btnH)
	y += btnH

	lay.totalH = y - lay.expTop
	return lay
}

func heroStrings(state *IslandState) (tok, pct string) {
	winK := max(1, int(math.Round(float64(state.WindowTokens)/1000.0)))
	used := "0"
	if state.HasUsage {
		used = FormatCompactTokens(state.ContextTokens)
	}
	tok = used + " / " + strconv.Itoa(winK) + "k"
	pct = strconv.Itoa(clampi(state.ContextPct, 0, 100)) + "%"
	return
}

func watermarkText(wm string, isZh bool) string {
	switch wm {
	case "critical":
		return GetUIText("wmCrit", isZh)
	case "warn":
		return GetUIText("wmWarn", isZh)
	}
	return GetUIText("wmOk", isZh)
}

// ComputeLayoutMetrics sizes the expanded card for the current state.
func (r *IslandRenderer) ComputeLayoutMetrics(state *IslandState) LayoutMetrics {
	m := defaultLayoutMetrics()
	t := state.CurrentTheme()
	lay := r.buildExpandedLayout(state, &t)
	bt := t.BorderThick * 2.0
	topPad := float64(lay.expTop - 12.0)
	needed := math.Ceil(float64(lay.totalH) + topPad + 12.0 + bt + 2.0)
	m.CardH = math.Max(160.0, needed)
	m.MinWinH = math.Max(256.0, math.Ceil(m.CardH+44.0))
	m.PillTubeInnerW = float64(r.lastPillTubeInnerW)
	m.HeroTubeInnerW = float64(lay.heroTubeInnerW)
	m.TTLTrackInnerW = float64(lay.ttlTrackInnerW)
	return m
}

func ttlColorFor(t *ThemeDef, liveTTL int) uint32 {
	switch {
	case liveTTL < 0:
		return t.TextMuted
	case liveTTL <= 45:
		return t.TTLCrit
	case liveTTL <= 90:
		return t.TTLWarn
	}
	return t.TTLOk
}

func (r *IslandRenderer) drawPillView(state *IslandState, t *ThemeDef, morph *MorphFrame, nowMs int64) {
	if morph.PillOpacity <= 0.005 || r.rt == 0 {
		return
	}
	isComic := t.IsComic

	const x0 = float32(81.0)
	const y0 = float32(12.0)
	const w = float32(248.0)
	const h = float32(36.0)
	const cy = y0 + h*0.5

	savedTx := r.curTx
	ps := float32(morph.PillScale)
	r.setTransform(scaleMatrix(ps, ps, pt(x0+w*0.5, cy)).Mul(savedTx))

	dotColor := watermarkPick(state.Watermark, t.CritColor, t.WarnColor, t.OkColor)
	fill1 := watermarkPick(state.Watermark, t.FillCrit1, t.FillWarn1, t.FillOk1)
	fill2 := watermarkPick(state.Watermark, t.FillCrit2, t.FillWarn2, t.FillOk2)

	// Col 0: status dot / 45deg diamond beacon + busy halo (13x13, Margin -2,0,4,0).
	dotCx := x0 - 2.0 + 6.5
	if isComic {
		if morph.HaloOpacity > 0.005 {
			haloR := 6.2 * float32(morph.HaloScale)
			r.drawDiamond(pt(dotCx, cy), haloR, dotColor, float32(morph.HaloOpacity), 0, 0.0)
		}
		r.drawDiamond(pt(dotCx, cy), 4.5, dotColor, 1.0, t.ComicInkColor(), 1.5)
	} else {
		if morph.HaloOpacity > 0.005 {
			haloR := 5.5 * float32(morph.HaloScale)
			r.fillEllipse(pt(dotCx, cy), haloR, haloR, r.brush(dotColor, float32(morph.HaloOpacity)))
		}
		r.fillEllipse(pt(dotCx, cy), 3.75, 3.75, r.brush(dotColor, 1))
	}

	// Col 1: tokens + pct.
	curX := x0 + 15.0
	tokStr := "--"
	pctStr := ""
	if state.HasUsage {
		tokStr = FormatCompactTokens(state.ContextTokens)
		pctStr = strconv.Itoa(clampi(state.ContextPct, 0, 100)) + "%"
	}

	if isComic {
		tokSz := r.measureComicText(tokStr, 12.5, true, 2.2, 1.0, t.HasComicSecondaryShadow())
		r.drawComicText(curX, cy-tokSz.Height*0.5, tokStr, 12.5, true,
			t.ComicHeroFillColor(), t.ComicInkColor(), 2.2, 1.0,
			t.HasComicSecondaryShadow(), t.ComicSecondaryShadowColor(), 0.0)
		curX += tokSz.Width
	} else {
		tokSz := r.measureText(tokStr, 12.5, dwriteFontWeightBold, true)
		r.drawPlainText(rectF(curX, y0, curX+ceilf(tokSz.Width)+2.0, y0+h),
			tokStr, 12.5, dwriteFontWeightBold, t.TextPrimary,
			dwriteTextAlignLeading, dwriteParaAlignCenter, true, false)
		curX += ceilf(tokSz.Width)
	}

	if pctStr != "" {
		curX += 4.0
		pctWeight := weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightMedium)
		pctSz := r.measureText(pctStr, 10.5, pctWeight, true)
		r.drawPlainText(rectF(curX, y0, curX+ceilf(pctSz.Width)+2.0, y0+h),
			pctStr, 10.5, pctWeight, t.TextMuted,
			dwriteTextAlignLeading, dwriteParaAlignCenter, true, false)
		curX += ceilf(pctSz.Width)
	}

	// Right-side columns measured right-to-left: bolt, TTL, divider.
	rightX := x0 + w

	boltColor := t.TextMuted
	if state.KeepaliveOn {
		boltColor = t.KeepOnFg
	}
	r.drawIconBolt(rectF(rightX-11.0, cy-5.5, rightX, cy+5.5), boltColor)
	rightX -= 11.0 + 6.0

	liveTTL := state.ComputeLiveTTL(nowMs)
	var ttlStr string
	switch {
	case liveTTL < 0:
		ttlStr = "--:--"
	case liveTTL == 0:
		ttlStr = "00:00"
	default:
		ttlStr = FormatTTL(liveTTL)
	}
	ttlColor := ttlColorFor(t, liveTTL)
	ttlWeight := weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold)
	ttlTextSz := r.measureText(ttlStr, 11.5, ttlWeight, true)
	ttlTextW := ceilf(ttlTextSz.Width)
	r.drawPlainText(rectF(rightX-ttlTextW-1.0, y0, rightX+1.0, y0+h),
		ttlStr, 11.5, ttlWeight, ttlColor,
		dwriteTextAlignTrailing, dwriteParaAlignCenter, true, false)
	rightX -= ttlTextW

	ttlPfxSz := r.measureText("TTL", 9.5, dwriteFontWeightMedium, false)
	ttlPfxW := ceilf(ttlPfxSz.Width)
	rightX -= 4.0
	r.drawPlainText(rectF(rightX-ttlPfxW-1.0, y0, rightX+1.0, y0+h),
		"TTL", 9.5, dwriteFontWeightMedium, t.TextMuted,
		dwriteTextAlignTrailing, dwriteParaAlignCenter, false, false)
	rightX -= ttlPfxW

	// Col 3: divider 1x11, Margin(0,0,8,0).
	rightX -= 8.0
	r.fillRect(rectF(rightX-1.0, cy-5.5, rightX, cy+5.5), r.brush(t.Divider, 1))
	rightX -= 1.0

	// Col 2: mini gauge (segmented battle HUD bar for comic, thermometer otherwise).
	thermL := curX + 8.0
	thermR := rightX - 8.0
	thermW := thermR - thermL
	if thermW > 18.0 {
		if isComic {
			inkCol := t.ComicInkColor()
			r.fillRR(rectF(thermL, cy-4.5, thermR, cy+4.5), 2.0, 2.0, r.brush(inkCol, 1))
			slot := rectF(thermL+2.0, cy-2.5, thermR-2.0, cy+2.5)
			r.fillRect(slot, r.brush(t.TrackBg, 1))

			innerW := maxf32(4.0, slot.Right-slot.Left)
			r.lastPillTubeInnerW = innerW
			fillW := clampf(float32(morph.PillFillW), 0.0, innerW)
			if fillW > 0.3 {
				fr := rectF(slot.Left, slot.Top, slot.Left+fillW, slot.Bottom)
				if grad := r.createHGrad(fr, fill1, fill2); grad != 0 {
					r.fillRect(fr, uintptr(grad))
					grad.Release()
				}
				r.fillRect(rectF(fr.Left, fr.Top, fr.Right, fr.Top+1.3), r.brush(0x58FFFFFF, 1))
				r.fillRect(rectF(fr.Left, fr.Bottom-1.3, fr.Right, fr.Bottom), r.brush(0x48000000, 1))
				if fillW < innerW-1.0 {
					r.fillRect(rectF(fr.Right, slot.Top, minf32(slot.Right, fr.Right+1.6), slot.Bottom), r.brush(inkCol, 1))
				}
			}
			for sxDiv := slot.Left + 10.0; sxDiv < slot.Right-2.5; sxDiv += 10.0 {
				r.fillRect(rectF(sxDiv, slot.Top, sxDiv+1.3, slot.Bottom), r.brush(0x70000000, 1))
			}
		} else {
			thermTop := cy - 5.5
			// PillTrack: Margin(7,0,0,0), Height=6, right radius 3, Border 0,1,1,1.
			trackRect := rectF(thermL+7.0, thermTop+2.5, thermR, thermTop+8.5)
			r.drawRightRoundedRect(trackRect, 3.0, r.brush(t.TrackBg, 1), r.strokeBrushOf(t.TrackBorder, 1), 1.0, false)

			// PillThermBulbOuter: diameter 10.5, stroke 1.0.
			bulbC := pt(thermL+5.25, cy)
			r.fillEllipse(bulbC, 4.75, 4.75, r.brush(t.TrackBg, 1))
			r.drawEllipse(bulbC, 4.75, 4.75, r.brush(t.TrackBorder, 1), 1.0)

			// PillTrackInner: Margin(8,0,1,0), Height=4.
			innerL := thermL + 8.0
			innerR := thermR - 1.0
			innerW := maxf32(4.0, innerR-innerL)
			r.lastPillTubeInnerW = innerW
			innerTop := thermTop + 3.5
			innerBot := thermTop + 7.5

			fillW := clampf(float32(morph.PillFillW), 0.0, innerW)
			if fillW > 0.2 {
				fr := rectF(innerL, innerTop, innerL+fillW, innerBot)
				if grad := r.createHGrad(fr, fill1, fill2); grad != 0 {
					r.drawRightRoundedRect(fr, 2.0, uintptr(grad), 0, 0.0, true)
					grad.Release()
				}
			}

			// PillThermNeck 5x4 at x+6, bulb fill 8.5, specular dot 2.5.
			r.fillRect(rectF(thermL+6.0, thermTop+3.5, thermL+11.0, thermTop+7.5), r.brush(fill1, 1))
			r.fillEllipse(bulbC, 4.25, 4.25, r.brush(fill1, 1))
			r.fillEllipse(pt(thermL+3.75, thermTop+3.45), 1.25, 1.25, r.brush(0xAAFFFFFF, 1))

			// 3 ticks at 1/4, 2/4, 3/4.
			tickY := thermTop + 2.5
			qW := innerW * 0.25
			r.fillRect(rectF(innerL+qW-1.0, tickY, innerL+qW, tickY+2.5), r.brush(t.TickNormal, 1))
			r.fillRect(rectF(innerL+qW*2.0-1.0, tickY, innerL+qW*2.0, tickY+3.5), r.brush(t.TickNormal, 1))
			r.fillRect(rectF(innerL+qW*3.0-1.0, tickY, innerL+qW*3.0, tickY+3.5), r.brush(t.TickWarn, 1))
		}
	}

	r.setTransform(savedTx)
}

func (r *IslandRenderer) drawRoundedBox(rc D2D1RectF, radius float32, bg, border uint32, bw, opMul float32) {
	half := bw * 0.5
	inset := rectF(rc.Left+half, rc.Top+half, rc.Right-half, rc.Bottom-half)
	rr := maxf32(0.0, radius-half)
	if bg>>24 != 0 {
		r.fillRR(inset, rr, rr, r.brush(bg, opMul))
	}
	if bw > 0.05 && border>>24 != 0 {
		r.drawRR(inset, rr, rr, r.brush(border, opMul), bw, 0)
	}
}

func (r *IslandRenderer) drawComicControlBox(t *ThemeDef, rc D2D1RectF, radius float32, bg, innerRim uint32, bw, shOff float32, isPrimary, isPressed bool, opMul float32) {
	inkColor := t.ComicInkColor()
	effSh := shOff
	if isPressed {
		effSh = 0.5
	}
	if effSh > 0.1 {
		sh := rectF(rc.Left+effSh, rc.Top+effSh, rc.Right+effSh, rc.Bottom+effSh)
		r.fillRR(sh, radius, radius, r.brush(withAlpha(t.ShadowColor, 0xE6), opMul))
	}
	box := rc
	if isPressed {
		box = rectF(rc.Left+1.0, rc.Top+1.0, rc.Right+1.0, rc.Bottom+1.0)
	}
	r.fillRR(box, radius, radius, r.brush(inkColor, opMul))
	in := rectF(box.Left+bw, box.Top+bw, box.Right-bw, box.Bottom-bw)
	if in.Right > in.Left+1.0 && in.Bottom > in.Top+1.0 {
		ir := maxf32(0.5, radius-bw*0.6)
		// Opaque base under translucent mocha tints so they read solidly over the dark chassis.
		if bg>>24 < 0xFF {
			r.fillRR(in, ir, ir, r.brush(t.HeroBg, opMul))
		}
		r.fillRR(in, ir, ir, r.brush(bg, opMul))
		hiH := minf32(2.0, (in.Bottom-in.Top)*0.25)
		loH := minf32(2.4, (in.Bottom-in.Top)*0.28)
		hiCol := uint32(0x22FFFFFF)
		if isPrimary {
			hiCol = 0x5CFFFFFF
		}
		r.fillRect(rectF(in.Left+0.5, in.Top, in.Right-0.5, in.Top+hiH), r.brush(hiCol, opMul))
		r.fillRect(rectF(in.Left+0.5, in.Bottom-loH, in.Right-0.5, in.Bottom), r.brush(0x42000000, opMul))
		if t.IsMocha && innerRim>>24 != 0 && !isPrimary {
			rim := rectF(in.Left+0.5, in.Top+0.5, in.Right-0.5, in.Bottom-0.5)
			r.drawRR(rim, ir, ir, r.brush(innerRim, opMul), 1.0, 0)
		}
	}
}

func (r *IslandRenderer) drawIconBtn(t *ThemeDef, id HitID, rc D2D1RectF, active bool, iconSz float32, hovered, pressed HitID, drawFn func(D2D1RectF, uint32)) {
	op := buttonOpacityMul(id, hovered, pressed, 0.90, 0.74)
	bg, bd, fg := t.IconBg, t.IconBorder, t.IconFg
	if active {
		bg, bd, fg = t.AccentBg, t.AccentBorder, t.AccentFg
	}
	if t.IsComic {
		r.drawComicControlBox(t, rc, 3.0, bg, bd, 1.9, 1.8, active, pressed == id, op)
	} else {
		r.drawRoundedBox(rc, 10.0, bg, bd, 1.2, op)
	}
	var off float32
	if t.IsComic && pressed == id {
		off = 1.0
	}
	cx := (rc.Left+rc.Right)*0.5 + off
	cy := (rc.Top+rc.Bottom)*0.5 + off
	drawFn(rectF(cx-iconSz*0.5, cy-iconSz*0.5, cx+iconSz*0.5, cy+iconSz*0.5), fg)
}

func (r *IslandRenderer) drawExpandedView(state *IslandState, t *ThemeDef, morph *MorphFrame, lay *expandedLayout, nowMs int64, hovered, pressed HitID) {
	if morph.ExpOpacity <= 0.005 || r.rt == 0 {
		return
	}
	isZh := state.IsZh()
	isComic := t.IsComic
	inkColor := t.ComicInkColor()

	savedTx := r.curTx
	es := float32(morph.ExpScale)
	anchorX := lay.expLeft + lay.expW*0.5
	anchorY := lay.expTop
	expTx := scaleMatrix(es, es, pt(anchorX, anchorY)).Mul(translationMatrix(0.0, float32(morph.ExpTranslateY)))
	r.setTransform(expTx.Mul(savedTx))

	// Row 0: AutoFollowBtn.
	{
		op := buttonOpacityMul(HitAutoFollowBtn, hovered, pressed, 0.92, 0.80)
		bg, fg, bd := t.ChipLockBg, t.ChipLockFg, t.ChipLockBorder
		txt := GetUIText("locked", isZh)
		if state.AutoFollow {
			bg, fg, bd = t.ChipOnBg, t.ChipOnFg, t.ChipOnBorder
			txt = GetUIText("autoFollow", isZh)
		}
		if isComic {
			r.drawComicControlBox(t, lay.autoFollowRect, 3.0, bg, bd, 1.9, 1.8, false, pressed == HitAutoFollowBtn, op)
			sz := r.measureComicText(txt, 10.5, false, 1.8, 0.9, false)
			tx := (lay.autoFollowRect.Left + lay.autoFollowRect.Right - sz.Width) * 0.5
			ty := (lay.autoFollowRect.Top + lay.autoFollowRect.Bottom - sz.Height) * 0.5
			r.drawComicText(tx, ty, txt, 10.5, false, 0xFFF6FAFF, inkColor, 1.8, 0.9, false, 0, 0)
		} else {
			r.drawRoundedBox(lay.autoFollowRect, 10.0, bg, bd, 1.2, op)
			r.drawPlainText(lay.autoFollowRect, txt, 10.5, dwriteFontWeightBold, fg,
				dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)
		}
	}

	// Row 0: KeepaliveGroup.
	{
		bg, fg, bd := t.KeepOffBg, t.KeepOffFg, t.KeepOffBorder
		kaTxt := GetUIText("keepOff", isZh)
		if state.KeepaliveOn {
			bg, fg, bd = t.KeepOnBg, t.KeepOnFg, t.KeepOnBorder
			kaTxt = GetUIText("keepOn", isZh)
		}
		if isComic {
			r.drawComicControlBox(t, lay.keepGroupRect, 3.0, bg, bd, 1.9, 1.8, false, false, 1.0)
		} else {
			r.drawRoundedBox(lay.keepGroupRect, 10.0, bg, bd, 1.2, 1.0)
		}

		togOp := buttonOpacityMul(HitKeepaliveToggleBtn, hovered, pressed, 0.88, 0.72)
		if isComic {
			sz := r.measureComicText(kaTxt, 10.5, false, 1.8, 0.9, false)
			tx := lay.keepToggleRect.Left + 6.0 + ((lay.keepToggleRect.Right-lay.keepToggleRect.Left-10.0)-sz.Width)*0.5
			ty := (lay.keepToggleRect.Top + lay.keepToggleRect.Bottom - sz.Height) * 0.5
			r.drawComicText(tx, ty, kaTxt, 10.5, false, 0xFFF6FAFF, inkColor, 1.8, 0.9, false, 0, 0)
		} else {
			padRect := rectF(lay.keepToggleRect.Left+2.0, lay.keepToggleRect.Top, lay.keepToggleRect.Right, lay.keepToggleRect.Bottom)
			r.drawPlainText(padRect, kaTxt, 10.5, dwriteFontWeightBold,
				withAlpha(fg, uint8(llroundf(255.0*togOp))),
				dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)
		}

		sepCol := bd
		if isComic {
			sepCol = inkColor
		}
		r.fillRect(lay.keepSepRect, r.brush(sepCol, 1))

		spinHoverR := float32(2.0)
		if !isComic {
			spinHoverR = minf32(7.0, (lay.keepMinusRect.Bottom-lay.keepMinusRect.Top)*0.5)
		}
		if hovered == HitKeepaliveMinusBtn || pressed == HitKeepaliveMinusBtn {
			hBg := uint32(0x24808080)
			if pressed == HitKeepaliveMinusBtn {
				hBg = 0x3A808080
			}
			r.fillRR(lay.keepMinusRect, spinHoverR, spinHoverR, r.brush(hBg, 1))
		}
		r.drawPlainText(lay.keepMinusRect, "−", 9.5, dwriteFontWeightBold, fg,
			dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)

		maxStr := "×" + strconv.Itoa(state.KeepaliveMax)
		r.drawPlainText(lay.keepMaxRect, maxStr, 10.5, dwriteFontWeightBold, fg,
			dwriteTextAlignCenter, dwriteParaAlignCenter, true, false)

		if hovered == HitKeepalivePlusBtn || pressed == HitKeepalivePlusBtn {
			hBg := uint32(0x24808080)
			if pressed == HitKeepalivePlusBtn {
				hBg = 0x3A808080
			}
			r.fillRR(lay.keepPlusRect, spinHoverR, spinHoverR, r.brush(hBg, 1))
		}
		r.drawPlainText(lay.keepPlusRect, "+", 10.5, dwriteFontWeightBold, fg,
			dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)
	}

	// Row 0: right icon buttons.
	if lay.showQuotaToggle {
		r.drawIconBtn(t, HitQuotaToggleBtn, lay.quotaToggleRect, state.ShowQuota, 10.5, hovered, pressed, r.drawIconQuota)
	}
	r.drawIconBtn(t, HitHostOnlyBtn, lay.hostOnlyRect, state.HostOnly, 10.5, hovered, pressed, r.drawIconHostOnly)
	r.drawIconBtn(t, HitLockExpandBtn, lay.lockExpandRect, state.LockedOpen, 10.5, hovered, pressed, r.drawIconPin)
	r.drawIconBtn(t, HitThemeBtn, lay.themeBtnRect, false, 10.5, hovered, pressed, r.drawIconTheme)
	r.drawIconBtn(t, HitRefreshBtn, lay.refreshBtnRect, false, 10.5, hovered, pressed, r.drawIconRefresh)
	r.drawIconBtn(t, HitCloseBtn, lay.closeBtnRect, false, 9.5, hovered, pressed, r.drawIconClose)

	// Row 1: HeroBox.
	wm := state.Watermark
	dotColor := watermarkPick(wm, t.CritColor, t.WarnColor, t.OkColor)
	badgeBg := watermarkPick(wm, t.CritBg, t.WarnBg, t.OkBg)
	badgeBd := watermarkPick(wm, t.CritBorder, t.WarnBorder, t.OkBorder)
	heroBd := watermarkPick(wm, t.HeroBorderCrit, t.HeroBorderWarn, t.HeroBorderOk)
	fill1 := watermarkPick(wm, t.FillCrit1, t.FillWarn1, t.FillOk1)
	fill2 := watermarkPick(wm, t.FillCrit2, t.FillWarn2, t.FillOk2)

	if isComic {
		// Borderlands .bl-spotlight box: 3 DIP radius, 2.2 DIP ink frame, left status bar, hard drop shadow.
		hb := lay.heroBoxRect
		r.fillRR(rectF(hb.Left+3.0, hb.Top+3.0, hb.Right+3.0, hb.Bottom+3.0), 3.0, 3.0, r.brush(withAlpha(t.ShadowColor, 0xEC), 1))
		r.fillRR(hb, 3.0, 3.0, r.brush(inkColor, 1))
		innerHero := rectF(hb.Left+2.2, hb.Top+2.2, hb.Right-2.2, hb.Bottom-2.2)
		r.fillRR(innerHero, 1.5, 1.5, r.brush(t.HeroBg, 1))
		r.fillRect(rectF(innerHero.Left, innerHero.Top, innerHero.Left+3.4, innerHero.Bottom), r.brush(heroBd, 1))
		rimHero := rectF(innerHero.Left+3.9, innerHero.Top+0.5, innerHero.Right-0.5, innerHero.Bottom-0.5)
		r.drawRect(rimHero, r.brush(t.Divider, 1), 1.0)
	} else {
		r.drawRoundedBox(lay.heroBoxRect, 14.0, t.HeroBg, heroBd, 1.3, 1.0)
	}

	r.drawPlainText(lay.heroLabelRect, "CONTEXT", 10.0,
		weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold),
		t.TextMuted, dwriteTextAlignLeading, dwriteParaAlignCenter, false, false)

	heroTokStr, heroPctStr := heroStrings(state)
	if isComic {
		r.drawComicText(lay.heroTokensRect.Left, lay.heroTokensRect.Top, heroTokStr, 15.5, true,
			t.ComicHeroFillColor(), inkColor, 2.8, 1.4,
			t.HasComicSecondaryShadow(), t.ComicSecondaryShadowColor(), -6.0)
	} else {
		r.drawPlainText(lay.heroTokensRect, heroTokStr, 15.5, dwriteFontWeightBold, t.TextPrimary,
			dwriteTextAlignLeading, dwriteParaAlignCenter, true, false)
	}

	// PctPill + HeroPct (unboxed hero-ink numeral in comic mode).
	if isComic {
		pctFill := watermarkPick(wm, t.FillCrit2, t.FillWarn1, t.ComicHeroFillColor())
		sz := r.measureComicText(heroPctStr, 12.0, true, 2.4, 1.2, t.HasComicSecondaryShadow())
		tx := (lay.pctPillRect.Left + lay.pctPillRect.Right - sz.Width) * 0.5
		ty := (lay.pctPillRect.Top + lay.pctPillRect.Bottom - sz.Height) * 0.5
		r.drawComicText(tx, ty, heroPctStr, 12.0, true, pctFill, inkColor, 2.4, 1.2,
			t.HasComicSecondaryShadow(), t.ComicSecondaryShadowColor(), -6.0)
	} else {
		r.drawRoundedBox(lay.pctPillRect, 7.0, t.IconBg, t.Divider, 1.0, 1.0)
		r.drawPlainText(lay.pctPillRect, heroPctStr, 10.5, dwriteFontWeightBold, t.TextPrimary,
			dwriteTextAlignCenter, dwriteParaAlignCenter, true, false)
	}

	// WatermarkPill + HeroWatermark (sticker tag in comic mode).
	wmStr := watermarkText(wm, isZh)
	if isComic {
		wp := lay.wmPillRect
		r.fillRR(rectF(wp.Left+1.5, wp.Top+1.5, wp.Right+1.5, wp.Bottom+1.5), 2.5, 2.5, r.brush(inkColor, 1))
		if badgeBg>>24 < 0xFF {
			r.fillRR(wp, 2.5, 2.5, r.brush(t.HeroBg, 1))
		}
		r.drawRoundedBox(wp, 2.5, badgeBg, badgeBd, 1.6, 1.0)
		sz := r.measureComicText(wmStr, 10.0, false, 2.0, 0.9, false)
		tx := (wp.Left + wp.Right - sz.Width) * 0.5
		ty := (wp.Top + wp.Bottom - sz.Height) * 0.5
		r.drawComicText(tx, ty, wmStr, 10.0, false, 0xFFFFFDF2, inkColor, 2.0, 0.9, false, 0, 0)
	} else {
		r.drawRoundedBox(lay.wmPillRect, 7.0, badgeBg, badgeBd, 1.0, 1.0)
		r.drawPlainText(lay.wmPillRect, wmStr, 10.0, dwriteFontWeightBold, dotColor,
			dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)
	}

	// Context gauge inside HeroBox.
	if isComic {
		tx := lay.heroThermRect.Left
		ty := lay.heroThermRect.Top + 1.5
		tr := lay.heroThermRect.Right
		r.fillRR(rectF(tx, ty, tr, ty+12.0), 2.5, 2.5, r.brush(inkColor, 1))
		slot := rectF(tx+2.2, ty+2.2, tr-2.2, ty+9.8)
		r.fillRect(slot, r.brush(t.TrackBg, 1))

		inW := maxf32(10.0, slot.Right-slot.Left)
		fillW := clampf(float32(morph.HeroFillW), 0.0, inW)
		if fillW > 0.3 {
			fr := rectF(slot.Left, slot.Top, slot.Left+fillW, slot.Bottom)
			if grad := r.createHGrad(fr, fill1, fill2); grad != 0 {
				r.fillRect(fr, uintptr(grad))
				grad.Release()
			}
			r.fillRect(rectF(fr.Left, fr.Top, fr.Right, fr.Top+1.8), r.brush(0x5CFFFFFF, 1))
			r.fillRect(rectF(fr.Left, fr.Bottom-1.8, fr.Right, fr.Bottom), r.brush(0x4C000000, 1))
			if fillW < inW-1.2 {
				r.fillRect(rectF(fr.Right, slot.Top, minf32(slot.Right, fr.Right+2.0), slot.Bottom), r.brush(inkColor, 1))
			}
		}
		for sxDiv := slot.Left + 18.0; sxDiv < slot.Right-3.0; sxDiv += 18.0 {
			r.fillRect(rectF(sxDiv, slot.Top, sxDiv+1.8, slot.Bottom), r.brush(0x64000000, 1))
		}
	} else {
		tx := lay.heroThermRect.Left
		ty := lay.heroThermRect.Top
		tr := lay.heroThermRect.Right
		tcy := ty + 8.5

		// HeroTrack: x+11..tr, h=10, right radius 5, border 0,1.3,1.3,1.3.
		r.drawRightRoundedRect(rectF(tx+11.0, ty+3.5, tr, ty+13.5), 5.0, r.brush(t.TrackBg, 1), r.strokeBrushOf(t.TrackBorder, 1), 1.3, false)

		bc := pt(tx+8.0, tcy)
		r.fillEllipse(bc, 7.35, 7.35, r.brush(t.TrackBg, 1))
		r.drawEllipse(bc, 7.35, 7.35, r.brush(t.TrackBorder, 1), 1.3)

		inL := tx + 12.0
		inR := tr - 1.3
		inW := maxf32(10.0, inR-inL)
		fillW := clampf(float32(morph.HeroFillW), 0.0, inW)
		if fillW > 0.2 {
			fr := rectF(inL, ty+4.8, inL+fillW, ty+12.2)
			if grad := r.createHGrad(fr, fill1, fill2); grad != 0 {
				r.drawRightRoundedRect(fr, 3.7, uintptr(grad), 0, 0.0, true)
				grad.Release()
			}
		}

		r.fillRect(rectF(tx+9.0, ty+4.8, tx+16.0, ty+12.2), r.brush(fill1, 1))
		r.fillEllipse(bc, 6.6, 6.6, r.brush(fill1, 1))
		r.fillEllipse(pt(tx+6.0, ty+5.2), 2.0, 2.0, r.brush(0xB8FFFFFF, 1))
		if tr-tx > 24.0 {
			r.fillRR(rectF(tx+14.0, ty+5.4, tr-5.0, ty+7.0), 0.8, 0.8, r.brush(0x48FFFFFF, 1))
		}

		// 7 ticks across 8 equal columns inside (tx+12 .. tr-2, y=ty+3.5).
		tickAreaL := tx + 12.0
		tickAreaW := maxf32(16.0, (tr-2.0)-tickAreaL)
		colW := tickAreaW / 8.0
		tickTop := ty + 3.5
		ticks := [7]struct {
			idx  int
			w, h float32
			col  uint32
		}{
			{1, 1.0, 3.2, t.TickNormal},
			{2, 1.2, 5.0, t.TickNormal},
			{3, 1.0, 3.2, t.TickNormal},
			{4, 1.2, 5.5, t.TickNormal},
			{5, 1.0, 3.2, t.TickNormal},
			{6, 1.4, 6.0, t.TickWarn},
			{7, 1.4, 5.5, t.TickCrit},
		}
		for _, tk := range ticks {
			rx := tickAreaL + colW*float32(tk.idx)
			r.fillRect(rectF(rx-tk.w, tickTop, rx, tickTop+tk.h), r.brush(tk.col, 1))
		}
	}

	if lay.showSubtitle {
		r.drawPlainText(lay.subtitleRect, state.FormatSubtitleText(), 9.5, dwriteFontWeightMedium,
			t.TextMuted, dwriteTextAlignLeading, dwriteParaAlignCenter, false, true)
	}

	// Row 2: prompt cache TTL.
	{
		liveTTL := state.ComputeLiveTTL(nowMs)
		ttlColor := ttlColorFor(t, liveTTL)
		ttlBarCol := t.TTLBarOk
		if liveTTL <= 45 {
			ttlBarCol = t.TTLBarCrit
		} else if liveTTL <= 90 {
			ttlBarCol = t.TTLBarWarn
		}

		tw := weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold)
		r.drawPlainText(lay.ttlHeaderRect, GetUIText("ttlTitle", isZh), 10.5, tw, t.TextMuted,
			dwriteTextAlignLeading, dwriteParaAlignCenter, false, false)

		var kaDesc string
		if state.KeepaliveOn {
			pfx := "Warm "
			if isZh {
				pfx = "保活 "
			}
			kaDesc = pfx + strconv.Itoa(state.KeepaliveUsed) + "/" + strconv.Itoa(state.KeepaliveMax)
		} else if isZh {
			kaDesc = "保活关"
		} else {
			kaDesc = "Warm OFF"
		}
		var ttlValStr string
		switch {
		case liveTTL < 0:
			ttlValStr = GetUIText("ttlCold", isZh) + " · " + kaDesc
		case liveTTL == 0:
			ttlValStr = GetUIText("ttlExpired", isZh) + " · " + kaDesc
		default:
			remLabel := FormatTTL(liveTTL) + " left"
			if isZh {
				remLabel = "剩 " + FormatTTL(liveTTL)
			}
			ttlValStr = remLabel + " · " + kaDesc
		}
		r.drawPlainText(lay.ttlHeaderRect, ttlValStr, 10.5, tw, ttlColor,
			dwriteTextAlignTrailing, dwriteParaAlignCenter, true, false)

		if isComic {
			tt := lay.ttlTrackRect
			cTrk := rectF(tt.Left, tt.Top-0.5, tt.Right, tt.Bottom+0.8)
			r.fillRR(cTrk, 2.0, 2.0, r.brush(inkColor, 1))
			cSlot := rectF(cTrk.Left+1.6, cTrk.Top+1.6, cTrk.Right-1.6, cTrk.Bottom-1.6)
			r.fillRect(cSlot, r.brush(t.TrackBg, 1))
			innerW := maxf32(0.0, cSlot.Right-cSlot.Left)
			fillW := clampf(float32(morph.TTLFillW), 0.0, innerW)
			if fillW > 0.2 {
				fr := rectF(cSlot.Left, cSlot.Top, cSlot.Left+fillW, cSlot.Bottom)
				r.fillRect(fr, r.brush(ttlBarCol, 1))
				r.fillRect(rectF(fr.Left, fr.Top, fr.Right, fr.Top+1.2), r.brush(0x52FFFFFF, 1))
				if fillW < innerW-1.0 {
					r.fillRect(rectF(fr.Right, cSlot.Top, minf32(cSlot.Right, fr.Right+1.5), cSlot.Bottom), r.brush(inkColor, 1))
				}
			}
		} else {
			r.drawRoundedBox(lay.ttlTrackRect, 2.75, t.TrackBg, t.TrackBorder, 1.0, 1.0)
			innerL := lay.ttlTrackRect.Left + 1.0
			innerW := maxf32(0.0, (lay.ttlTrackRect.Right-1.0)-innerL)
			fillW := clampf(float32(morph.TTLFillW), 0.0, innerW)
			if fillW > 0.2 {
				r.fillRR(rectF(innerL, lay.ttlTrackRect.Top+1.0, innerL+fillW, lay.ttlTrackRect.Bottom-1.0), 2.0, 2.0, r.brush(ttlBarCol, 1))
			}
		}
	}

	// Row 3: quota row.
	if lay.showQuotaRow {
		qOp := float32(1.0)
		if state.QuotaRefreshing {
			qOp = 0.72
		}
		if pressed == HitQuotaRow {
			qOp *= 0.85
		}
		if isComic {
			r.drawComicControlBox(t, lay.quotaRowRect, 3.0, t.HeroBg, t.Divider, 1.9, 2.0, false, pressed == HitQuotaRow, qOp)
		} else {
			r.drawRoundedBox(lay.quotaRowRect, 10.0, t.HeroBg, t.Divider, 1.0, qOp)
		}

		drawQuotaCol := func(col D2D1RectF, label string, pct int, resetMs int64, lvl string) {
			if pct < 0 {
				return
			}
			colW := col.Right - col.Left
			hdrH := maxf32(12.0, (col.Bottom-col.Top)-8.0)
			hdrRect := rectF(col.Left, col.Top, col.Right, col.Top+hdrH)

			r.drawPlainText(hdrRect, label, 9.5, dwriteFontWeightBold, t.TextMuted,
				dwriteTextAlignLeading, dwriteParaAlignCenter, false, false)

			cd := FormatQuotaCountdown(resetMs, pct, nowMs, isZh)
			valStr := strconv.Itoa(pct) + "%"
			if cd != "" {
				valStr += " · " + cd
			}
			fg := watermarkPick(lvl, t.CritColor, t.WarnColor, t.TextPrimary)
			bar := watermarkPick(lvl, t.TTLBarCrit, t.TTLBarWarn, t.TTLBarOk)
			r.drawPlainText(hdrRect, valStr, 9.5, weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold), fg,
				dwriteTextAlignTrailing, dwriteParaAlignCenter, true, false)

			trk := rectF(col.Left, col.Bottom-4.5, col.Right, col.Bottom)
			trkR, trkBd, trkBw, inset, barR := float32(2.25), t.TrackBorder, float32(0.8), float32(0.8), float32(1.5)
			if isComic {
				trkR, trkBd, trkBw, inset, barR = 1.5, inkColor, 1.3, 1.3, 0.5
			}
			r.drawRoundedBox(trk, trkR, t.TrackBg, trkBd, trkBw, qOp)
			tw := maxf32(4.0, colW-inset*2.0)
			fw := maxf32(2.0, roundf(tw*float32(pct)/100.0))
			fw = minf32(fw, tw)
			r.fillRR(rectF(trk.Left+inset, trk.Top+inset, trk.Left+inset+fw, trk.Bottom-inset), barR, barR, r.brush(bar, qOp))
		}

		drawQuotaCol(lay.quota5hColRect, GetUIText("quota5h", isZh), state.Quota5hPct, state.Quota5hResetAtMs, state.Quota5hLevel)
		drawQuotaCol(lay.quotaWkColRect, GetUIText("quotaWk", isZh), state.QuotaWkPct, state.QuotaWkResetAtMs, state.QuotaWkLevel)
	}

	// Row 4: quick handoff action buttons.
	drawActionBtn := func(id HitID, fid FlashButtonID, rc D2D1RectF, defText string, isPrimary bool, bg, fg, bd uint32) {
		op := buttonOpacityMul(id, hovered, pressed, 0.92, 0.80)
		if isComic {
			r.drawComicControlBox(t, rc, 3.0, bg, bd, 2.2, 2.4, isPrimary, pressed == id, op)
		} else {
			r.drawRoundedBox(rc, 12.0, bg, bd, 1.3, op)
		}
		txt := defText
		if state.FlashedBtn == fid && state.FlashText != "" {
			txt = state.FlashText
		}
		if isComic {
			var off float32
			if pressed == id {
				off = 1.0
			}
			st, sh, cFill := float32(2.1), float32(1.0), uint32(0xFFF6FAFF)
			if isPrimary {
				st, sh, cFill = 2.4, 1.2, 0xFFFFFDF2
			}
			sz := r.measureComicText(txt, 11.0, false, st, sh, false)
			tx := (rc.Left+rc.Right-sz.Width)*0.5 + off
			ty := (rc.Top+rc.Bottom-sz.Height)*0.5 + off
			r.drawComicText(tx, ty, txt, 11.0, false, cFill, inkColor, st, sh, false, 0, 0)
		} else {
			r.drawPlainText(rc, txt, 11.0, dwriteFontWeightBold, fg,
				dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)
		}
	}

	drawActionBtn(HitCopyPromptBtn, FlashButtonCopyPrompt, lay.copyPromptRect,
		GetUIText("copyPrompt", isZh), true, t.AccentBg, t.AccentFg, t.AccentBorder)
	drawActionBtn(HitCopyBriefBtn, FlashButtonCopyBrief, lay.copyBriefRect,
		GetUIText("copyBrief", isZh), false, t.SecBtnBg, t.SecBtnFg, t.SecBtnBorder)
	drawActionBtn(HitCopyCompactBtn, FlashButtonCopyCompact, lay.copyCompactRect,
		GetUIText("copyCompact", isZh), false, t.SecBtnBg, t.SecBtnFg, t.SecBtnBorder)

	r.setTransform(savedTx)
}

// RenderFrame draws one complete frame into the DIB surface.
func (r *IslandRenderer) RenderFrame(state *IslandState, morph MorphFrame, nowMs int64, hovered, pressed HitID) bool {
	if r.dibBits == nil {
		return false
	}
	if !r.ensureRenderTarget() {
		return false
	}

	t := state.CurrentTheme()
	drawExpanded := morph.ExpOpacity > 0.005
	lay := defaultExpandedLayout()
	r.hitRects = r.hitRects[:0]
	if drawExpanded {
		lay = r.buildExpandedLayout(state, &t)
		add := func(id HitID, rc D2D1RectF, hand bool) {
			r.hitRects = append(r.hitRects, HitRect{ID: id, Rect: rc, IsHandCursor: hand})
		}
		add(HitAutoFollowBtn, lay.autoFollowRect, true)
		add(HitKeepaliveToggleBtn, lay.keepToggleRect, true)
		add(HitKeepaliveMinusBtn, lay.keepMinusRect, true)
		add(HitKeepalivePlusBtn, lay.keepPlusRect, true)
		if lay.showQuotaToggle {
			add(HitQuotaToggleBtn, lay.quotaToggleRect, true)
		}
		add(HitHostOnlyBtn, lay.hostOnlyRect, true)
		add(HitLockExpandBtn, lay.lockExpandRect, true)
		add(HitThemeBtn, lay.themeBtnRect, true)
		add(HitRefreshBtn, lay.refreshBtnRect, true)
		add(HitCloseBtn, lay.closeBtnRect, true)
		if lay.showSubtitle {
			add(HitSubtitle, lay.subtitleRect, false)
		}
		if lay.showQuotaRow {
			add(HitQuotaRow, lay.quotaRowRect, true)
		}
		add(HitCopyPromptBtn, lay.copyPromptRect, true)
		add(HitCopyBriefBtn, lay.copyBriefRect, true)
		add(HitCopyCompactBtn, lay.copyCompactRect, true)
	}

	r.viewOpacity = 1.0
	r.rt.BeginDraw()
	r.setTransform(identityMatrix())
	r.sc.color = D2D1ColorF{}
	r.rt.Clear(&r.sc.color)

	sx := float32(morph.ShellLeft)
	sy := float32(morph.ShellTop)
	sw := float32(morph.ShellW)
	sh := float32(morph.ShellH)
	sr := float32(morph.ShellR)

	// 1. Vector drop shadow (hard offset comic ink shadow, or 3-layer soft shadow).
	bw := maxf32(0.5, float32(t.BorderThick))
	morphT := clampf((sr-18.0)/4.0, 0.0, 1.0)
	comicChamfer := 9.0 + 4.0*morphT

	if sw > 2.0 && sh > 2.0 {
		if t.IsComic {
			shOff := 3.5 + 1.0*morphT
			if t.IsMocha {
				kiss := rectF(sx+shOff+1.0, sy+shOff+1.0, sx+sw+shOff+1.0, sy+sh+shOff+1.0)
				if geo := r.buildChamferedGeometry(kiss, comicChamfer); geo != 0 {
					r.rt.FillGeometry(uintptr(geo), r.brush(withAlpha(t.AccentBg, 0xCC), 1))
					geo.Release()
				}
			}
			shRect := rectF(sx+shOff, sy+shOff, sx+sw+shOff, sy+sh+shOff)
			if geo := r.buildChamferedGeometry(shRect, comicChamfer); geo != 0 {
				r.rt.FillGeometry(uintptr(geo), r.brush(withAlpha(t.ShadowColor, 0xF0), 1))
				geo.Release()
			}
		} else {
			a1, a2, a3 := shadowAlphas(t.ShadowOpacity)
			r.fillRR(rectF(sx-7.0, sy-2.0, sx+sw+7.0, sy+sh+12.0), sr+7.0, sr+7.0, r.brush(withAlpha(t.ShadowColor, a3), 1))
			r.fillRR(rectF(sx-4.0, sy-0.5, sx+sw+4.0, sy+sh+7.5), sr+4.0, sr+4.0, r.brush(withAlpha(t.ShadowColor, a2), 1))
			r.fillRR(rectF(sx-1.5, sy+0.5, sx+sw+1.5, sy+sh+3.5), sr+1.5, sr+1.5, r.brush(withAlpha(t.ShadowColor, a1), 1))
		}
	}

	// 2. Shell background, top hazard bar and border.
	if sw > 2.0 && sh > 2.0 {
		half := bw * 0.5
		shellRect := rectF(sx+half, sy+half, sx+sw-half, sy+sh-half)
		if t.IsComic {
			outerC := maxf32(1.0, comicChamfer-half)
			if shellGeo := r.buildChamferedGeometry(shellRect, outerC); shellGeo != 0 {
				r.rt.FillGeometry(uintptr(shellGeo), r.brush(t.ShellBg, 1))

				innerShell := rectF(sx+bw, sy+bw, sx+sw-bw, sy+sh-bw)
				innerC := maxf32(1.0, comicChamfer-bw)
				hzH := 3.2 + 1.4*morphT
				r.drawComicHazardStripe(innerShell, innerC, hzH, t.ComicStripeColorA(), t.ComicStripeColorB(), t.ComicInkColor())

				structRect := rectF(sx+bw+0.5, sy+bw+0.5, sx+sw-bw-0.5, sy+sh-bw-0.5)
				if structGeo := r.buildChamferedGeometry(structRect, maxf32(1.0, comicChamfer-bw-0.5)); structGeo != 0 {
					r.rt.DrawGeometry(uintptr(structGeo), r.strokeBrushOf(t.Divider, 1), 1.0, 0)
					structGeo.Release()
				}
				r.rt.DrawGeometry(uintptr(shellGeo), r.strokeBrushOf(t.ComicShellInkBorder(), 1), bw, 0)
				shellGeo.Release()
			}
		} else {
			rr := maxf32(0.0, sr-half)
			r.fillRR(shellRect, rr, rr, r.brush(t.ShellBg, 1))
			r.drawRR(shellRect, rr, rr, r.brush(t.ShellBorder, 1), bw, 0)
		}
	}

	// 3. Axis-aligned clip + per-view alpha (no software layer allocation).
	needClip := (morph.PillOpacity > 0.005 && morph.ExpOpacity > 0.005) ||
		(drawExpanded && (sw < 349.0 || sh < lay.totalH+20.0)) ||
		(!drawExpanded && sw < 268.0)
	if needClip {
		r.sc.rect = rectF(sx+bw, sy+bw, sx+bw+maxf32(1.0, sw-bw*2.0), sy+bw+maxf32(1.0, sh-bw*2.0))
		r.rt.PushAxisAlignedClip(&r.sc.rect, d2d1AntialiasAliased)
	}

	if morph.PillOpacity > 0.005 {
		r.viewOpacity = clampf(float32(morph.PillOpacity), 0.0, 1.0)
		r.drawPillView(state, &t, &morph, nowMs)
	}
	if drawExpanded {
		r.viewOpacity = clampf(float32(morph.ExpOpacity), 0.0, 1.0)
		r.drawExpandedView(state, &t, &morph, &lay, nowMs, hovered, pressed)
	}
	r.viewOpacity = 1.0

	if needClip {
		r.rt.PopAxisAlignedClip()
	}

	if hr := r.rt.EndDraw(); failed(uintptr(hr)) {
		r.noteHR(hr)
		r.pillStaticReady = false
		if hr == d2dErrRecreateTarget {
			r.releaseRenderTarget()
		}
		return false
	}
	r.pillStaticReady = !drawExpanded && morph.PillOpacity >= 0.995 && morph.ExpOpacity <= 0.005
	return true
}

// CanRenderBusyHaloOnly reports whether the last frame was a static compact
// pill of the same stage size, so only the halo patch needs repainting.
func (r *IslandRenderer) CanRenderBusyHaloOnly(stageDipW, stageDipH int, dpi uint32) bool {
	if !r.pillStaticReady || r.dibBits == nil || r.memDC == 0 || r.pixelW <= 0 || r.pixelH <= 0 {
		return false
	}
	return r.stageDipW == stageDipW && r.stageDipH == stageDipH && r.dpi == dpi
}

// RenderBusyHaloOnly repaints only the status-dot halo patch directly in the
// DIB without Direct2D, analytically matching the D2D rendering.
func (r *IslandRenderer) RenderBusyHaloOnly(state *IslandState, morph MorphFrame) bool {
	if !r.pillStaticReady || r.dibBits == nil || r.pixelW <= 0 || r.pixelH <= 0 {
		return false
	}
	t := state.CurrentTheme()
	dotColor := watermarkPick(state.Watermark, t.CritColor, t.WarnColor, t.OkColor)
	baseBg := ComputePillInteriorBg(t)

	scale := float32(r.dpi) / 96.0
	cx := 85.5 * scale
	cy := 30.0 * scale
	dotR := float32(3.75)
	haloBase := float32(5.5)
	if t.IsComic {
		dotR = 3.85
		haloBase = 6.2
	}
	dotR *= scale
	inkR := 5.15 * scale
	haloR := haloBase * float32(morph.HaloScale) * scale
	haloOp := float32(math.Max(0.0, math.Min(1.0, morph.HaloOpacity)))
	inkCol := t.ComicInkColor()

	patchR := int(ceilf(9.2*scale)) + 1
	minX := max(0, int(floorf(cx))-patchR)
	maxXLimit := min(r.pixelW-1, int(floorf(95.5*scale))-1)
	maxX := min(maxXLimit, int(ceilf(cx))+patchR)
	minY := max(0, int(floorf(cy))-patchR)
	maxY := min(r.pixelH-1, int(ceilf(cy))+patchR)
	if minX > maxX || minY > maxY {
		return false
	}

	pixels := r.DibPixels()
	stride := r.pixelW * 4
	const invSqrt2 = float32(0.70710678)

	for y := minY; y <= maxY; y++ {
		dy := (float32(y) + 0.5) - cy
		row := y * stride
		for x := minX; x <= maxX; x++ {
			dx := (float32(x) + 0.5) - cx
			var dist float32
			if t.IsComic {
				dist = (absf(dx) + absf(dy)) * invSqrt2
			} else {
				dist = float32(math.Sqrt(float64(dx*dx + dy*dy)))
			}
			out := baseBg

			if haloOp > 0.005 {
				effHaloR := haloR
				if t.IsComic {
					effHaloR = haloR * invSqrt2
				}
				if cov := clampf(effHaloR+0.5-dist, 0.0, 1.0); cov > 0.0 {
					out = sourceOverStraight(out, dotColor, haloOp*cov)
				}
			}

			if t.IsComic {
				if cov := clampf((inkR*invSqrt2)+0.5-dist, 0.0, 1.0); cov > 0.0 {
					out = sourceOverStraight(out, inkCol, cov)
				}
				if cov := clampf((dotR*invSqrt2)+0.5-dist, 0.0, 1.0); cov > 0.0 {
					out = sourceOverStraight(out, dotColor, cov)
				}
			} else if cov := clampf(dotR+0.5-dist, 0.0, 1.0); cov > 0.0 {
				out = sourceOverStraight(out, dotColor, cov)
			}

			i := row + x*4
			pixels[i+0] = floatToByte(out.B)
			pixels[i+1] = floatToByte(out.G)
			pixels[i+2] = floatToByte(out.R)
			pixels[i+3] = floatToByte(out.A)
		}
	}
	return true
}

// PresentToLayeredWindow pushes the surface to a WS_EX_LAYERED window.
func (r *IslandRenderer) PresentToLayeredWindow(hwnd uintptr, winX, winY int) bool {
	if hwnd == 0 || r.memDC == 0 || r.pixelW <= 0 || r.pixelH <= 0 {
		return false
	}
	return UpdateLayeredWindow(hwnd, r.memDC, winX, winY, r.pixelW, r.pixelH)
}

// SurfaceImage copies the premultiplied BGRA surface into an image.RGBA,
// which uses the same premultiplied-alpha convention.
func (r *IslandRenderer) SurfaceImage() *image.RGBA {
	px := r.DibPixels()
	if px == nil {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, r.pixelW, r.pixelH))
	for i := 0; i+3 < len(px); i += 4 {
		img.Pix[i+0] = px[i+2]
		img.Pix[i+1] = px[i+1]
		img.Pix[i+2] = px[i+0]
		img.Pix[i+3] = px[i+3]
	}
	return img
}

// SaveSurfaceToPNG writes the current surface as a straight-alpha PNG.
func (r *IslandRenderer) SaveSurfaceToPNG(path string) error {
	if path == "" {
		return fmt.Errorf("islandwin: empty PNG path")
	}
	img := r.SurfaceImage()
	if img == nil {
		return fmt.Errorf("islandwin: no surface to save")
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// HitTest maps a stage DIP position to the control under it.
func (r *IslandRenderer) HitTest(dipX, dipY float32, morph MorphFrame) HitID {
	inShell := dipX >= float32(morph.ShellLeft) &&
		dipX <= float32(morph.ShellLeft+morph.ShellW) &&
		dipY >= float32(morph.ShellTop) &&
		dipY <= float32(morph.ShellTop+morph.ShellH)
	if !inShell {
		return HitNone
	}
	if morph.ExpHitVisible {
		for _, hr := range r.hitRects {
			if dipX >= hr.Rect.Left && dipX <= hr.Rect.Right && dipY >= hr.Rect.Top && dipY <= hr.Rect.Bottom {
				return hr.ID
			}
		}
	}
	return HitShell
}

// IsHandCursorHit reports whether id shows the hand cursor.
func (r *IslandRenderer) IsHandCursorHit(id HitID) bool {
	return id != HitNone && id != HitShell && id != HitSubtitle
}

// GetControlRect returns the DIP rectangle of an expanded control.
func (r *IslandRenderer) GetControlRect(id HitID) (D2D1RectF, bool) {
	for _, hr := range r.hitRects {
		if hr.ID == id {
			return hr.Rect, true
		}
	}
	return D2D1RectF{}, false
}

// GetTooltipText returns the tooltip for id ("" for none).
func (r *IslandRenderer) GetTooltipText(id HitID, state *IslandState) string {
	isZh := state.IsZh()
	followPrefix := func() string {
		if state.AutoFollow {
			return GetUIText("followPrefix", isZh)
		}
		return GetUIText("lockedPrefix", isZh)
	}
	pick := func(cond bool, on, off string) string {
		if cond {
			return GetUIText(on, isZh)
		}
		return GetUIText(off, isZh)
	}
	switch id {
	case HitShell:
		if !state.Expanded {
			if tip := state.FormatConvTipLabel(); tip != "" {
				return followPrefix() + tip
			}
		}
		return ""
	case HitAutoFollowBtn:
		base := GetUIText("tipAuto", isZh)
		if tip := state.FormatConvTipLabel(); tip != "" {
			return followPrefix() + tip + "\r\n" + base
		}
		return base
	case HitKeepaliveToggleBtn:
		return GetUIText("tipKeep", isZh)
	case HitKeepaliveMinusBtn:
		return GetUIText("tipKeepMinus", isZh)
	case HitKeepalivePlusBtn:
		return GetUIText("tipKeepPlus", isZh)
	case HitQuotaToggleBtn:
		return pick(state.ShowQuota, "tipQuotaToggleOn", "tipQuotaToggleOff")
	case HitHostOnlyBtn:
		return pick(state.HostOnly, "tipHostOnlyOn", "tipHostOnlyOff")
	case HitLockExpandBtn:
		return GetUIText("tipLock", isZh)
	case HitThemeBtn:
		return GetUIText("tipTheme", isZh)
	case HitRefreshBtn:
		return GetUIText("tipRefresh", isZh)
	case HitCloseBtn:
		return GetUIText("tipClose", isZh)
	case HitSubtitle:
		return state.FormatSubtitleText()
	case HitQuotaRow:
		return pick(state.QuotaRefreshing, "tipQuotaBusy", "tipQuota")
	case HitCopyPromptBtn:
		return GetUIText("tipCopyPrompt", isZh)
	case HitCopyBriefBtn:
		return GetUIText("tipCopyBrief", isZh)
	case HitCopyCompactBtn:
		return GetUIText("tipCopyCompact", isZh)
	}
	return ""
}

// CreatePaletteDotBitmap renders a pxSize x pxSize premultiplied 32-bit DIB
// of a colored dot for the native palette menu. The caller owns the HBITMAP.
func (r *IslandRenderer) CreatePaletteDotBitmap(fillArgb, strokeArgb uint32, pxSize int) uintptr {
	if pxSize < 8 || !r.ensureD2D() {
		return 0
	}
	screen := GetDC(0)
	memDC := CreateCompatibleDC(screen)
	if screen != 0 {
		ReleaseDC(0, screen)
	}
	if memDC == 0 {
		return 0
	}
	defer DeleteDC(memDC)
	bmp, bits := CreateDIBSection(memDC, pxSize, pxSize)
	if bmp == 0 || bits == nil {
		return 0
	}
	old := SelectObject(memDC, bmp)
	ok := r.drawPaletteDot(memDC, fillArgb, strokeArgb, pxSize)
	SelectObject(memDC, old)
	if !ok {
		DeleteObject(bmp)
		return 0
	}
	return bmp
}

func (r *IslandRenderer) drawPaletteDot(memDC uintptr, fillArgb, strokeArgb uint32, pxSize int) bool {
	props := &d2d1RenderTargetProps{
		Type:        d2d1RenderTargetTypeSoftware,
		PixelFormat: d2d1PixelFormat{Format: dxgiFormatB8G8R8A8Unorm, AlphaMode: d2d1AlphaModePremultiplied},
		DpiX:        96.0,
		DpiY:        96.0,
	}
	target, hr := r.d2dFactory.CreateDCRenderTarget(props)
	if hr != 0 || target == 0 {
		r.noteHR(hr)
		return false
	}
	defer target.Release()
	bind := &winRect{0, 0, int32(pxSize), int32(pxSize)}
	if hr := target.BindDC(memDC, bind); failed(uintptr(hr)) {
		r.noteHR(hr)
		return false
	}
	col := &D2D1ColorF{}
	*col = argbToD2D(fillArgb, 1)
	br, hr := target.CreateSolidColorBrush(col)
	if hr != 0 || br == 0 {
		r.noteHR(hr)
		return false
	}
	defer br.Release()

	c := float32(pxSize) * 0.5
	strokeW := maxf32(1.2, float32(pxSize)*0.14)
	rad := maxf32(2.0, c-strokeW*0.5-1.0)
	e := &D2D1Ellipse{pt(c, c), rad, rad}

	target.BeginDraw()
	*col = D2D1ColorF{}
	target.Clear(col)
	*col = argbToD2D(fillArgb, 1)
	br.SetColor(col)
	target.FillEllipse(e, uintptr(br))
	*col = argbToD2D(strokeArgb, 1)
	br.SetColor(col)
	target.DrawEllipse(e, uintptr(br), strokeW, 0)
	if hr := target.EndDraw(); failed(uintptr(hr)) {
		r.noteHR(hr)
		return false
	}
	return true
}
