//go:build windows && (amd64 || arm64)

package islandwin

import (
	"math"
	"unsafe"
)

// Direct2D value types. Every struct larger than 8 bytes is passed to COM
// by pointer; D2D1_POINT_2F travels by value (packPoint2F / argPoint).

type D2D1PointF struct{ X, Y float32 }

type D2D1SizeF struct{ Width, Height float32 }

type D2D1RectF struct{ Left, Top, Right, Bottom float32 }

type D2D1ColorF struct{ R, G, B, A float32 }

type D2D1RoundedRect struct {
	Rect    D2D1RectF
	RadiusX float32
	RadiusY float32
}

type D2D1Ellipse struct {
	Point   D2D1PointF
	RadiusX float32
	RadiusY float32
}

type D2D1BezierSegment struct{ Point1, Point2, Point3 D2D1PointF }

type D2D1ArcSegment struct {
	Point          D2D1PointF
	Size           D2D1SizeF
	RotationAngle  float32
	SweepDirection uint32
	ArcSize        uint32
}

// D2D1Matrix3x2F uses Direct2D's row-vector convention: A.Mul(B) applies A
// first, then B (D2D1::Matrix3x2F operator*).
type D2D1Matrix3x2F struct{ M11, M12, M21, M22, DX, DY float32 }

type D2D1GradientStop struct {
	Position float32
	Color    D2D1ColorF
}

type d2d1LinearGradientBrushProps struct{ Start, End D2D1PointF }

type d2d1PixelFormat struct {
	Format    uint32
	AlphaMode uint32
}

type d2d1RenderTargetProps struct {
	Type        uint32
	PixelFormat d2d1PixelFormat
	DpiX        float32
	DpiY        float32
	Usage       uint32
	MinLevel    uint32
}

type d2d1StrokeStyleProps struct {
	StartCap   uint32
	EndCap     uint32
	DashCap    uint32
	LineJoin   uint32
	MiterLimit float32
	DashStyle  uint32
	DashOffset float32
}

type d2d1LayerParameters struct {
	ContentBounds     D2D1RectF
	GeometricMask     uintptr
	MaskAntialiasMode uint32
	MaskTransform     D2D1Matrix3x2F
	Opacity           float32
	OpacityBrush      uintptr
	LayerOptions      uint32
}

const (
	d2d1FactoryTypeSingleThreaded = 0
	d2d1RenderTargetTypeSoftware  = 1
	dxgiFormatB8G8R8A8Unorm       = 87
	d2d1AlphaModePremultiplied    = 1
	d2d1AntialiasPerPrimitive     = 0
	d2d1AntialiasAliased          = 1
	d2d1TextAntialiasGrayscale    = 2
	d2d1DrawTextOptionsClip       = 2
	d2d1FillModeWinding           = 1
	d2d1CapRound                  = 2
	d2d1LineJoinRound             = 2
	d2d1FigureBeginFilled         = 0
	d2d1FigureBeginHollow         = 1
	d2d1FigureEndOpen             = 0
	d2d1FigureEndClosed           = 1
	d2d1SweepCounterClockwise     = 0
	d2d1SweepClockwise            = 1
	d2d1ArcSizeSmall              = 0
	d2d1ArcSizeLarge              = 1
	d2d1Gamma22                   = 0
	d2d1ExtendClamp               = 0

	d2dErrRecreateTarget = 0x8899000C
)

func identityMatrix() D2D1Matrix3x2F { return D2D1Matrix3x2F{M11: 1, M22: 1} }

func translationMatrix(x, y float32) D2D1Matrix3x2F {
	return D2D1Matrix3x2F{M11: 1, M22: 1, DX: x, DY: y}
}

func scaleMatrix(sx, sy float32, c D2D1PointF) D2D1Matrix3x2F {
	return D2D1Matrix3x2F{M11: sx, M22: sy, DX: c.X - sx*c.X, DY: c.Y - sy*c.Y}
}

// skewMatrix matches D2D1MakeSkewMatrix (angles in degrees).
func skewMatrix(angleX, angleY float32, c D2D1PointF) D2D1Matrix3x2F {
	tx := float32(math.Tan(float64(angleX * (math.Pi / 180.0))))
	ty := float32(math.Tan(float64(angleY * (math.Pi / 180.0))))
	return D2D1Matrix3x2F{M11: 1, M12: ty, M21: tx, M22: 1, DX: -tx * c.Y, DY: -ty * c.X}
}

// Mul returns m * o (apply m, then o).
func (m D2D1Matrix3x2F) Mul(o D2D1Matrix3x2F) D2D1Matrix3x2F {
	return D2D1Matrix3x2F{
		M11: m.M11*o.M11 + m.M12*o.M21,
		M12: m.M11*o.M12 + m.M12*o.M22,
		M21: m.M21*o.M11 + m.M22*o.M21,
		M22: m.M21*o.M12 + m.M22*o.M22,
		DX:  m.DX*o.M11 + m.DY*o.M21 + o.DX,
		DY:  m.DX*o.M12 + m.DY*o.M22 + o.DY,
	}
}

func d2dCreateFactory() (ID2D1Factory, uint32) {
	var f uintptr
	hr, _, _ := procD2D1CreateFactory.Call(d2d1FactoryTypeSingleThreaded,
		uintptr(unsafe.Pointer(&iidID2D1Factory)), 0, uintptr(unsafe.Pointer(&f)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1Factory(f), 0
}

// ID2D1Factory vtable: IUnknown 0-2, ReloadSystemMetrics 3, GetDesktopDpi 4,
// CreateRectangleGeometry 5, CreateRoundedRectangleGeometry 6,
// CreateEllipseGeometry 7, CreateGeometryGroup 8, CreateTransformedGeometry 9,
// CreatePathGeometry 10, CreateStrokeStyle 11, CreateDrawingStateBlock 12,
// CreateWicBitmapRenderTarget 13, CreateHwndRenderTarget 14,
// CreateDxgiSurfaceRenderTarget 15, CreateDCRenderTarget 16.
type ID2D1Factory uintptr

func (f ID2D1Factory) Release() { comRelease(uintptr(f)) }

func (f ID2D1Factory) CreateGeometryGroup(fillMode uint32, geos []uintptr) (ID2D1GeometryGroup, uint32) {
	if len(geos) == 0 {
		return 0, hrEFail
	}
	var out uintptr
	hr := comCallABI(uintptr(f), 8, uintptr(fillMode), uintptr(unsafe.Pointer(&geos[0])), uintptr(len(geos)), uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1GeometryGroup(out), 0
}

func (f ID2D1Factory) CreateTransformedGeometry(src uintptr, m *D2D1Matrix3x2F) (ID2D1TransformedGeometry, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(f), 9, src, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1TransformedGeometry(out), 0
}

func (f ID2D1Factory) CreatePathGeometry() (ID2D1PathGeometry, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(f), 10, uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1PathGeometry(out), 0
}

func (f ID2D1Factory) CreateStrokeStyle(p *d2d1StrokeStyleProps) (ID2D1StrokeStyle, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(f), 11, uintptr(unsafe.Pointer(p)), 0, 0, uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1StrokeStyle(out), 0
}

func (f ID2D1Factory) CreateDCRenderTarget(p *d2d1RenderTargetProps) (ID2D1DCRenderTarget, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(f), 16, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1DCRenderTarget(out), 0
}

// ID2D1DCRenderTarget vtable (ID2D1Resource 0-3, ID2D1RenderTarget 4-56,
// BindDC 57). Indices used here: CreateSolidColorBrush 8,
// CreateGradientStopCollection 9, CreateLinearGradientBrush 10, CreateLayer 13,
// DrawLine 15, DrawRectangle 16, FillRectangle 17, DrawRoundedRectangle 18,
// FillRoundedRectangle 19, DrawEllipse 20, FillEllipse 21, DrawGeometry 22,
// FillGeometry 23, DrawTextLayout 28, SetTransform 30, SetAntialiasMode 32,
// SetTextAntialiasMode 34, PushLayer 40, PopLayer 41, PushAxisAlignedClip 45,
// PopAxisAlignedClip 46, Clear 47, BeginDraw 48, EndDraw 49, SetDpi 51.
type ID2D1DCRenderTarget uintptr

var (
	sigDrawLine       = sig(argPoint, argPoint, argInt, argFloat, argInt)
	sigPtrBrushWStyle = sig(argInt, argInt, argFloat, argInt)
	sigDrawTextLayout = sig(argPoint, argInt, argInt, argInt)
	sigFloatFloat     = sig(argFloat, argFloat)
)

func (rt ID2D1DCRenderTarget) Release() { comRelease(uintptr(rt)) }

func (rt ID2D1DCRenderTarget) BindDC(hdc uintptr, r *winRect) uint32 {
	return uint32(comCallABI(uintptr(rt), 57, hdc, uintptr(unsafe.Pointer(r))))
}

func (rt ID2D1DCRenderTarget) SetDpi(dpiX, dpiY float32) {
	comCallSig(uintptr(rt), 51, sigFloatFloat, f32(dpiX), f32(dpiY))
}

func (rt ID2D1DCRenderTarget) SetAntialiasMode(mode uint32) {
	comCallABI(uintptr(rt), 32, uintptr(mode))
}

func (rt ID2D1DCRenderTarget) SetTextAntialiasMode(mode uint32) {
	comCallABI(uintptr(rt), 34, uintptr(mode))
}

func (rt ID2D1DCRenderTarget) CreateSolidColorBrush(c *D2D1ColorF) (ID2D1SolidColorBrush, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(rt), 8, uintptr(unsafe.Pointer(c)), 0, uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1SolidColorBrush(out), 0
}

func (rt ID2D1DCRenderTarget) CreateGradientStopCollection(stops []D2D1GradientStop) (ID2D1GradientStopCollection, uint32) {
	if len(stops) == 0 {
		return 0, hrEFail
	}
	var out uintptr
	hr := comCallABI(uintptr(rt), 9, uintptr(unsafe.Pointer(&stops[0])), uintptr(len(stops)), d2d1Gamma22, d2d1ExtendClamp, uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1GradientStopCollection(out), 0
}

func (rt ID2D1DCRenderTarget) CreateLinearGradientBrush(p *d2d1LinearGradientBrushProps, coll ID2D1GradientStopCollection) (ID2D1LinearGradientBrush, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(rt), 10, uintptr(unsafe.Pointer(p)), 0, uintptr(coll), uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1LinearGradientBrush(out), 0
}

func (rt ID2D1DCRenderTarget) CreateLayer() (ID2D1Layer, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(rt), 13, 0, uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1Layer(out), 0
}

func (rt ID2D1DCRenderTarget) DrawLine(p0, p1 D2D1PointF, brush uintptr, width float32, style ID2D1StrokeStyle) {
	comCallSig(uintptr(rt), 15, sigDrawLine, packPoint2F(p0.X, p0.Y), packPoint2F(p1.X, p1.Y), brush, f32(width), uintptr(style))
}

func (rt ID2D1DCRenderTarget) DrawRectangle(r *D2D1RectF, brush uintptr, width float32, style ID2D1StrokeStyle) {
	comCallSig(uintptr(rt), 16, sigPtrBrushWStyle, uintptr(unsafe.Pointer(r)), brush, f32(width), uintptr(style))
}

func (rt ID2D1DCRenderTarget) FillRectangle(r *D2D1RectF, brush uintptr) {
	comCallABI(uintptr(rt), 17, uintptr(unsafe.Pointer(r)), brush)
}

func (rt ID2D1DCRenderTarget) DrawRoundedRectangle(r *D2D1RoundedRect, brush uintptr, width float32, style ID2D1StrokeStyle) {
	comCallSig(uintptr(rt), 18, sigPtrBrushWStyle, uintptr(unsafe.Pointer(r)), brush, f32(width), uintptr(style))
}

func (rt ID2D1DCRenderTarget) FillRoundedRectangle(r *D2D1RoundedRect, brush uintptr) {
	comCallABI(uintptr(rt), 19, uintptr(unsafe.Pointer(r)), brush)
}

func (rt ID2D1DCRenderTarget) DrawEllipse(e *D2D1Ellipse, brush uintptr, width float32, style ID2D1StrokeStyle) {
	comCallSig(uintptr(rt), 20, sigPtrBrushWStyle, uintptr(unsafe.Pointer(e)), brush, f32(width), uintptr(style))
}

func (rt ID2D1DCRenderTarget) FillEllipse(e *D2D1Ellipse, brush uintptr) {
	comCallABI(uintptr(rt), 21, uintptr(unsafe.Pointer(e)), brush)
}

func (rt ID2D1DCRenderTarget) DrawGeometry(geo, brush uintptr, width float32, style ID2D1StrokeStyle) {
	comCallSig(uintptr(rt), 22, sigPtrBrushWStyle, geo, brush, f32(width), uintptr(style))
}

func (rt ID2D1DCRenderTarget) FillGeometry(geo, brush uintptr) {
	comCallABI(uintptr(rt), 23, geo, brush, 0)
}

func (rt ID2D1DCRenderTarget) DrawTextLayout(origin D2D1PointF, layout IDWriteTextLayout, brush uintptr, options uint32) {
	comCallSig(uintptr(rt), 28, sigDrawTextLayout, packPoint2F(origin.X, origin.Y), uintptr(layout), brush, uintptr(options))
}

func (rt ID2D1DCRenderTarget) SetTransform(m *D2D1Matrix3x2F) {
	comCallABI(uintptr(rt), 30, uintptr(unsafe.Pointer(m)))
}

func (rt ID2D1DCRenderTarget) PushLayer(p *d2d1LayerParameters, layer ID2D1Layer) {
	comCallABI(uintptr(rt), 40, uintptr(unsafe.Pointer(p)), uintptr(layer))
}

func (rt ID2D1DCRenderTarget) PopLayer() { comCallABI(uintptr(rt), 41) }

func (rt ID2D1DCRenderTarget) PushAxisAlignedClip(r *D2D1RectF, mode uint32) {
	comCallABI(uintptr(rt), 45, uintptr(unsafe.Pointer(r)), uintptr(mode))
}

func (rt ID2D1DCRenderTarget) PopAxisAlignedClip() { comCallABI(uintptr(rt), 46) }

func (rt ID2D1DCRenderTarget) Clear(c *D2D1ColorF) {
	comCallABI(uintptr(rt), 47, uintptr(unsafe.Pointer(c)))
}

func (rt ID2D1DCRenderTarget) BeginDraw() { comCallABI(uintptr(rt), 48) }

func (rt ID2D1DCRenderTarget) EndDraw() uint32 {
	return uint32(comCallABI(uintptr(rt), 49, 0, 0))
}

// ID2D1Geometry: ID2D1Resource 0-3, GetBounds 4.
func geometryGetBounds(geo uintptr, out *D2D1RectF) uint32 {
	return uint32(comCallABI(geo, 4, 0, uintptr(unsafe.Pointer(out))))
}

// ID2D1PathGeometry: ID2D1Geometry 0-16, Open 17.
type ID2D1PathGeometry uintptr

func (g ID2D1PathGeometry) Release() { comRelease(uintptr(g)) }

func (g ID2D1PathGeometry) Open() (ID2D1GeometrySink, uint32) {
	var out uintptr
	hr := comCallABI(uintptr(g), 17, uintptr(unsafe.Pointer(&out)))
	if failed(hr) {
		return 0, uint32(hr)
	}
	return ID2D1GeometrySink(out), 0
}

// ID2D1GeometrySink: IUnknown 0-2, SetFillMode 3, SetSegmentFlags 4,
// BeginFigure 5, AddLines 6, AddBeziers 7, EndFigure 8, Close 9, AddLine 10,
// AddBezier 11, AddQuadraticBezier 12, AddQuadraticBeziers 13, AddArc 14.
type ID2D1GeometrySink uintptr

var (
	sigPointInt = sig(argPoint, argInt)
	sigPoint    = sig(argPoint)
)

func (s ID2D1GeometrySink) Release() { comRelease(uintptr(s)) }

func (s ID2D1GeometrySink) BeginFigure(p D2D1PointF, begin uint32) {
	comCallSig(uintptr(s), 5, sigPointInt, packPoint2F(p.X, p.Y), uintptr(begin))
}

func (s ID2D1GeometrySink) EndFigure(end uint32) { comCallABI(uintptr(s), 8, uintptr(end)) }

func (s ID2D1GeometrySink) Close() uint32 { return uint32(comCallABI(uintptr(s), 9)) }

func (s ID2D1GeometrySink) AddLine(p D2D1PointF) {
	comCallSig(uintptr(s), 10, sigPoint, packPoint2F(p.X, p.Y))
}

func (s ID2D1GeometrySink) AddBezier(b *D2D1BezierSegment) {
	comCallABI(uintptr(s), 11, uintptr(unsafe.Pointer(b)))
}

func (s ID2D1GeometrySink) AddArc(a *D2D1ArcSegment) {
	comCallABI(uintptr(s), 14, uintptr(unsafe.Pointer(a)))
}

type ID2D1TransformedGeometry uintptr

func (g ID2D1TransformedGeometry) Release() { comRelease(uintptr(g)) }

type ID2D1GeometryGroup uintptr

func (g ID2D1GeometryGroup) Release() { comRelease(uintptr(g)) }

type ID2D1StrokeStyle uintptr

func (s ID2D1StrokeStyle) Release() { comRelease(uintptr(s)) }

// ID2D1SolidColorBrush: ID2D1Brush 0-7, SetColor 8.
type ID2D1SolidColorBrush uintptr

func (b ID2D1SolidColorBrush) Release() { comRelease(uintptr(b)) }

func (b ID2D1SolidColorBrush) SetColor(c *D2D1ColorF) {
	comCallABI(uintptr(b), 8, uintptr(unsafe.Pointer(c)))
}

type ID2D1LinearGradientBrush uintptr

func (b ID2D1LinearGradientBrush) Release() { comRelease(uintptr(b)) }

type ID2D1GradientStopCollection uintptr

func (c ID2D1GradientStopCollection) Release() { comRelease(uintptr(c)) }

type ID2D1Layer uintptr

func (l ID2D1Layer) Release() { comRelease(uintptr(l)) }
