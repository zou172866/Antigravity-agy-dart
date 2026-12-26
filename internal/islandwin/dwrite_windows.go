//go:build windows && (amd64 || arm64)

package islandwin

import (
	"math"
	"sync"
	"syscall"
	"unsafe"
)

const (
	dwriteFactoryTypeShared = 0

	dwriteFontWeightMedium = 500
	dwriteFontWeightBold   = 700
	dwriteFontWeightHeavy  = 900
	dwriteFontStyleNormal  = 0
	dwriteFontStretchNorm  = 5

	dwriteTextAlignLeading  = 0
	dwriteTextAlignTrailing = 1
	dwriteTextAlignCenter   = 2

	dwriteParaAlignNear   = 0
	dwriteParaAlignFar    = 1
	dwriteParaAlignCenter = 2

	dwriteWordWrapNoWrap           = 1
	dwriteTrimmingGranularityChar  = 1
	dwriteLineSpacingMethodUniform = 1

	// DWRITE_MAKE_OPENTYPE_TAG('t','n','u','m') / ('l','n','u','m').
	dwriteFeatureTabularFigures = uint32('t') | uint32('n')<<8 | uint32('u')<<16 | uint32('m')<<24
	dwriteFeatureLiningFigures  = uint32('l') | uint32('n')<<8 | uint32('u')<<16 | uint32('m')<<24
)

type DWriteFontMetrics struct {
	DesignUnitsPerEm       uint16
	Ascent                 uint16
	Descent                uint16
	LineGap                int16
	CapHeight              uint16
	XHeight                uint16
	UnderlinePosition      int16
	UnderlineThickness     uint16
	StrikethroughPosition  int16
	StrikethroughThickness uint16
}

type DWriteTextMetrics struct {
	Left                             float32
	Top                              float32
	Width                            float32
	WidthIncludingTrailingWhitespace float32
	Height                           float32
	LayoutWidth                      float32
	LayoutHeight                     float32
	MaxBidiReorderingDepth           uint32
	LineCount                        uint32
}

type DWriteLineMetrics struct {
	Length                   uint32
	TrailingWhitespaceLength uint32
	NewlineLength            uint32
	Height                   float32
	Baseline                 float32
	IsTrimmed                int32
}

type dwriteTrimming struct {
	Granularity    uint32
	Delimiter      uint32
	DelimiterCount uint32
}

type dwriteMatrix struct{ M11, M12, M21, M22, DX, DY float32 }

type dwriteGlyphRun struct {
	FontFace      uintptr
	FontEmSize    float32
	GlyphCount    uint32
	GlyphIndices  uintptr
	GlyphAdvances uintptr
	GlyphOffsets  uintptr
	IsSideways    int32
	BidiLevel     uint32
}

// packU32Pair packs an 8-byte struct of two UINT32 fields (DWRITE_TEXT_RANGE,
// DWRITE_FONT_FEATURE) into the single register slot both ABIs use for it.
func packU32Pair(a, b uint32) uintptr { return uintptr(uint64(a) | uint64(b)<<32) }

func dwriteCreateFactory() (IDWriteFactory, uint32) {
	var f uintptr
	hr, _, _ := procDWriteCreateFactory.Call(dwriteFactoryTypeShared,
		uintptr(unsafe.Pointer(&iidIDWriteFactory)), uintptr(unsafe.Pointer(&f)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return IDWriteFactory(f), 0
}

// IDWriteFactory vtable: IUnknown 0-2, GetSystemFontCollection 3, ...,
// CreateTextFormat 15, CreateTypography 16, GetGdiInterop 17,
// CreateTextLayout 18, CreateGdiCompatibleTextLayout 19,
// CreateEllipsisTrimmingSign 20.
type IDWriteFactory uintptr

var (
	sigCreateTextFormat = sig(argInt, argInt, argInt, argInt, argInt, argFloat, argInt, argInt)
	sigCreateTextLayout = sig(argInt, argInt, argInt, argFloat, argFloat, argInt)
)

func (f IDWriteFactory) Release() { comRelease(uintptr(f)) }

func (f IDWriteFactory) GetSystemFontCollection() (IDWriteFontCollection, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(f), 3, uintptr(unsafe.Pointer(&out)), 0)
	if failed(hr) {
		return 0, uint32(hr)
	}
	return IDWriteFontCollection(out), 0
}

func (f IDWriteFactory) CreateTextFormat(family *uint16, weight uint32, size float32, locale *uint16) (IDWriteTextFormat, uint32) {
	var out uintptr
	hr := comCallSig(uintptr(f), 15, sigCreateTextFormat,
		uintptr(unsafe.Pointer(family)), 0, uintptr(weight), dwriteFontStyleNormal, dwriteFontStretchNorm,
		f32(size), uintptr(unsafe.Pointer(locale)), uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return IDWriteTextFormat(out), 0
}

func (f IDWriteFactory) CreateTypography() (IDWriteTypography, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(f), 16, uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return IDWriteTypography(out), 0
}

func (f IDWriteFactory) CreateTextLayout(text []uint16, format IDWriteTextFormat, maxW, maxH float32) (IDWriteTextLayout, uint32) {
	var out uintptr
	var p uintptr
	if len(text) > 0 {
		p = uintptr(unsafe.Pointer(&text[0]))
	}
	hr := comCallSig(uintptr(f), 18, sigCreateTextLayout, p, uintptr(len(text)), uintptr(format), f32(maxW), f32(maxH), uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return IDWriteTextLayout(out), 0
}

func (f IDWriteFactory) CreateEllipsisTrimmingSign(format IDWriteTextFormat) (IDWriteInlineObject, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(f), 20, uintptr(format), uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return IDWriteInlineObject(out), 0
}

// IDWriteFontCollection: IUnknown 0-2, GetFontFamilyCount 3, GetFontFamily 4,
// FindFamilyName 5.
type IDWriteFontCollection uintptr

func (c IDWriteFontCollection) Release() { comRelease(uintptr(c)) }

func (c IDWriteFontCollection) FindFamilyName(name *uint16) (uint32, bool, uint32) {
	var idx uint32
	var exists int32
	hr := comCallABI(uintptr(c), 5, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&idx)), uintptr(unsafe.Pointer(&exists)))
	if failed(hr) {
		return 0, false, uint32(hr)
	}
	return idx, exists != 0, 0
}

func (c IDWriteFontCollection) GetFontFamily(idx uint32) (IDWriteFontFamily, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(c), 4, uintptr(idx), uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return IDWriteFontFamily(out), 0
}

// IDWriteFontFamily: IDWriteFontList 0-5, GetFamilyNames 6,
// GetFirstMatchingFont 7.
type IDWriteFontFamily uintptr

func (f IDWriteFontFamily) Release() { comRelease(uintptr(f)) }

func (f IDWriteFontFamily) GetFirstMatchingFont(weight uint32) (IDWriteFont, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(f), 7, uintptr(weight), dwriteFontStretchNorm, dwriteFontStyleNormal, uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return IDWriteFont(out), 0
}

// IDWriteFont: IUnknown 0-2, ..., GetMetrics 11, HasCharacter 12,
// CreateFontFace 13.
type IDWriteFont uintptr

func (f IDWriteFont) Release() { comRelease(uintptr(f)) }

func (f IDWriteFont) GetMetrics(out *DWriteFontMetrics) {
	comCallABI(uintptr(f), 11, uintptr(unsafe.Pointer(out)))
}

// IDWriteFontFace: IUnknown 0-2, ..., GetMetrics 8, ..., GetGlyphRunOutline 14.
type IDWriteFontFace uintptr

var sigGlyphRunOutline = sig(argFloat, argInt, argInt, argInt, argInt, argInt, argInt, argInt)

func (f IDWriteFontFace) GetMetrics(out *DWriteFontMetrics) {
	comCallABI(uintptr(f), 8, uintptr(unsafe.Pointer(out)))
}

func (f IDWriteFontFace) GetGlyphRunOutline(run *dwriteGlyphRun, rtl bool, sink ID2D1GeometrySink) uint32 {
	isRTL := uintptr(0)
	if rtl {
		isRTL = 1
	}
	return uint32(comCallSig(uintptr(f), 14, sigGlyphRunOutline,
		f32(run.FontEmSize), run.GlyphIndices, run.GlyphAdvances, run.GlyphOffsets,
		uintptr(run.GlyphCount), uintptr(run.IsSideways), isRTL, uintptr(sink)))
}

// IDWriteTextFormat: IUnknown 0-2, SetTextAlignment 3, SetParagraphAlignment 4,
// SetWordWrapping 5, ..., SetTrimming 9, SetLineSpacing 10.
type IDWriteTextFormat uintptr

var sigLineSpacing = sig(argInt, argFloat, argFloat)

func (f IDWriteTextFormat) Release() { comRelease(uintptr(f)) }

func (f IDWriteTextFormat) SetTextAlignment(a uint32) { comCallABI(uintptr(f), 3, uintptr(a)) }

func (f IDWriteTextFormat) SetParagraphAlignment(a uint32) { comCallABI(uintptr(f), 4, uintptr(a)) }

func (f IDWriteTextFormat) SetWordWrapping(w uint32) { comCallABI(uintptr(f), 5, uintptr(w)) }

func (f IDWriteTextFormat) SetTrimming(t *dwriteTrimming, sign IDWriteInlineObject) uint32 {
	return uint32(comCallABI(uintptr(f), 9, uintptr(unsafe.Pointer(t)), uintptr(sign)))
}

// IDWriteTextLayout: IDWriteTextFormat 0-27, ..., SetTypography 40, ...,
// Draw 58, GetLineMetrics 59, GetMetrics 60.
type IDWriteTextLayout uintptr

var sigLayoutDraw = sig(argInt, argInt, argFloat, argFloat)

func (l IDWriteTextLayout) Release() { comRelease(uintptr(l)) }

func (l IDWriteTextLayout) SetLineSpacing(method uint32, spacing, baseline float32) uint32 {
	return uint32(comCallSig(uintptr(l), 10, sigLineSpacing, uintptr(method), f32(spacing), f32(baseline)))
}

func (l IDWriteTextLayout) SetTypography(t IDWriteTypography, start, length uint32) uint32 {
	return uint32(comCallABI(uintptr(l), 40, uintptr(t), packU32Pair(start, length)))
}

func (l IDWriteTextLayout) Draw(renderer uintptr, x, y float32) uint32 {
	return uint32(comCallSig(uintptr(l), 58, sigLayoutDraw, 0, renderer, f32(x), f32(y)))
}

func (l IDWriteTextLayout) GetLineMetrics(out []DWriteLineMetrics) (uint32, uint32) {
	if len(out) == 0 {
		return 0, 0
	}
	var count uint32
	hr := comCallABI(uintptr(l), 59, uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)), uintptr(unsafe.Pointer(&count)))
	return count, uint32(hr)
}

func (l IDWriteTextLayout) GetMetrics(out *DWriteTextMetrics) uint32 {
	return uint32(comCallABI(uintptr(l), 60, uintptr(unsafe.Pointer(out))))
}

// IDWriteTypography: IUnknown 0-2, AddFontFeature 3.
type IDWriteTypography uintptr

func (t IDWriteTypography) Release() { comRelease(uintptr(t)) }

func (t IDWriteTypography) AddFontFeature(tag, param uint32) uint32 {
	return uint32(comCallABI(uintptr(t), 3, packU32Pair(tag, param)))
}

type IDWriteInlineObject uintptr

func (o IDWriteInlineObject) Release() { comRelease(uintptr(o)) }

// glyphOutlineCollector is a pure-Go IDWriteTextRenderer that bakes every
// glyph run of a text layout into a transformed Direct2D path geometry.
// Its address is handed to IDWriteTextLayout::Draw as the COM object, so
// the vtable pointer must stay the first field and the DrawGlyphRun callback
// the second (the asm thunk jumps through `this`+8).
type glyphOutlineCollector struct {
	vtbl    uintptr
	drawCb  uintptr
	factory ID2D1Factory
	geos    []uintptr
	fm      DWriteFontMetrics
	hasFm   bool
	failHR  uint32
	tx      D2D1Matrix3x2F
}

// glyphRendererVtbl is created once: syscall.NewCallback slots are a small
// process-wide resource that is never freed, so every collector shares the
// same callbacks and finds its own state through `this`.
var (
	glyphRendererOnce sync.Once
	glyphRendererVtbl [10]uintptr
	glyphDrawRunCb    uintptr
)

func initGlyphRendererVtbl() {
	glyphRendererOnce.Do(func() {
		qi := syscall.NewCallback(func(this, riid, ppv uintptr) uintptr {
			if ppv == 0 {
				return hrEPointer
			}
			if riid != 0 {
				g := *(*GUID)(uptr(riid))
				if g == iidIUnknown || g == iidIDWritePixelSnapping || g == iidIDWriteTextRenderer {
					*(*uintptr)(uptr(ppv)) = this
					return hrSOK
				}
			}
			*(*uintptr)(uptr(ppv)) = 0
			return hrENoInterface
		})
		addRefRelease := syscall.NewCallback(func(this uintptr) uintptr { return 1 })
		isSnapDisabled := syscall.NewCallback(func(this, ctx, out uintptr) uintptr {
			if out == 0 {
				return hrEPointer
			}
			*(*int32)(uptr(out)) = 1
			return hrSOK
		})
		getTransform := syscall.NewCallback(func(this, ctx, out uintptr) uintptr {
			if out == 0 {
				return hrEPointer
			}
			*(*dwriteMatrix)(uptr(out)) = dwriteMatrix{M11: 1, M22: 1}
			return hrSOK
		})
		getPPD := syscall.NewCallback(func(this, ctx, out uintptr) uintptr {
			if out == 0 {
				return hrEPointer
			}
			*(*float32)(uptr(out)) = 1
			return hrSOK
		})
		glyphDrawRunCb = syscall.NewCallback(func(this, ctx, ox, oy, mode, runPtr, desc, effect uintptr) uintptr {
			c := (*glyphOutlineCollector)(uptr(this))
			return c.drawGlyphRun(math.Float32frombits(uint32(ox)), math.Float32frombits(uint32(oy)), runPtr)
		})
		noop := syscall.NewCallback(func(this, ctx, a, b, c, d uintptr) uintptr { return hrSOK })
		glyphRendererVtbl = [10]uintptr{
			qi, addRefRelease, addRefRelease,
			isSnapDisabled, getTransform, getPPD,
			drawGlyphRunThunkAddr(), noop, noop, noop,
		}
	})
}

func newGlyphOutlineCollector() *glyphOutlineCollector {
	initGlyphRendererVtbl()
	return &glyphOutlineCollector{
		vtbl:   uintptr(unsafe.Pointer(&glyphRendererVtbl[0])),
		drawCb: glyphDrawRunCb,
	}
}

func (c *glyphOutlineCollector) reset(f ID2D1Factory) {
	c.releaseGeos()
	c.factory = f
	c.hasFm = false
	c.failHR = 0
}

func (c *glyphOutlineCollector) releaseGeos() {
	for _, g := range c.geos {
		comRelease(g)
	}
	c.geos = c.geos[:0]
}

func (c *glyphOutlineCollector) fail(hr uint32) uintptr {
	if c.failHR == 0 {
		c.failHR = hr
	}
	return uintptr(hr)
}

func (c *glyphOutlineCollector) drawGlyphRun(ox, oy float32, runPtr uintptr) uintptr {
	if c.factory == 0 || runPtr == 0 {
		return hrSOK
	}
	run := (*dwriteGlyphRun)(uptr(runPtr))
	if run.FontFace == 0 || run.GlyphCount == 0 {
		return hrSOK
	}
	face := IDWriteFontFace(run.FontFace)
	if !c.hasFm {
		face.GetMetrics(&c.fm)
		c.hasFm = true
	}
	path, hr := c.factory.CreatePathGeometry()
	if hr != 0 {
		return c.fail(hr)
	}
	defer path.Release()
	sink, hr := path.Open()
	if hr != 0 {
		return c.fail(hr)
	}
	hr = face.GetGlyphRunOutline(run, run.BidiLevel%2 != 0, sink)
	closeHR := sink.Close()
	sink.Release()
	if failed(uintptr(hr)) {
		return c.fail(hr)
	}
	if failed(uintptr(closeHR)) {
		return c.fail(closeHR)
	}
	c.tx = translationMatrix(ox, oy)
	txGeo, thr := c.factory.CreateTransformedGeometry(uintptr(path), &c.tx)
	if thr != 0 {
		return c.fail(thr)
	}
	if txGeo != 0 {
		c.geos = append(c.geos, uintptr(txGeo))
	}
	return hrSOK
}

// buildCombinedGeometry returns one owned geometry for all collected runs.
func (c *glyphOutlineCollector) buildCombinedGeometry() (uintptr, uint32) {
	if len(c.geos) == 0 || c.factory == 0 {
		return 0, 0
	}
	if len(c.geos) == 1 {
		comAddRef(c.geos[0])
		return c.geos[0], 0
	}
	grp, hr := c.factory.CreateGeometryGroup(d2d1FillModeWinding, c.geos)
	if hr != 0 {
		return 0, hr
	}
	return uintptr(grp), 0
}
