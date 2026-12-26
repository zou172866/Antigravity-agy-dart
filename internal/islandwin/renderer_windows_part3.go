//go:build windows && (amd64 || arm64)

package islandwin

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
