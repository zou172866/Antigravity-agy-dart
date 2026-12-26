//go:build windows && (amd64 || arm64)

package islandwin

import (
	"math"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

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

func ceilf(v float32) float32 { return float32(math.Ceil(float64(v))) }

func floorf(v float32) float32 { return float32(math.Floor(float64(v))) }

func roundf(v float32) float32 { return float32(math.Round(float64(v))) }

func llroundf(v float32) int { return int(math.Round(float64(v))) }

func absf(v float32) float32 { return float32(math.Abs(float64(v))) }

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

func (r *IslandRenderer) PixelWidth() int { return r.pixelW }

func (r *IslandRenderer) PixelHeight() int { return r.pixelH }

func (r *IslandRenderer) StageDipHeight() int { return r.stageDipH }

func (r *IslandRenderer) Dpi() uint32 { return r.dpi }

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
