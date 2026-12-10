//go:build windows && (amd64 || arm64)

package islandwin

// The seven vector icons are drawn on a 24x24 design grid scaled into box,
// ported 1:1 from native/island-win/src/renderer.cpp.

type iconGrid struct {
	box    D2D1RectF
	sx, sy float32
}

func newIconGrid(box D2D1RectF) iconGrid {
	return iconGrid{box: box, sx: (box.Right - box.Left) / 24.0, sy: (box.Bottom - box.Top) / 24.0}
}

func (g iconGrid) pt(x, y float32) D2D1PointF {
	return D2D1PointF{g.box.Left + x*g.sx, g.box.Top + y*g.sy}
}

func (r *IslandRenderer) drawIconBolt(box D2D1RectF, fillArgb uint32) {
	if r.d2dFactory == 0 || r.rt == 0 {
		return
	}
	g := newIconGrid(box)
	geo, s := r.newPath()
	if geo == 0 {
		return
	}
	defer geo.Release()
	s.BeginFigure(g.pt(13.0, 2.0), d2d1FigureBeginFilled)
	s.AddLine(g.pt(4.0, 14.0))
	s.AddLine(g.pt(11.0, 14.0))
	s.AddLine(g.pt(10.0, 22.0))
	s.AddLine(g.pt(19.0, 10.0))
	s.AddLine(g.pt(12.0, 10.0))
	s.EndFigure(d2d1FigureEndClosed)
	r.closePath(s)
	r.rt.FillGeometry(uintptr(geo), r.brush(fillArgb, 1))
}

func (r *IslandRenderer) drawIconQuota(box D2D1RectF, fgArgb uint32) {
	if r.d2dFactory == 0 || r.rt == 0 {
		return
	}
	g := newIconGrid(box)
	sw := 2.2 * g.sx
	br := r.brush(fgArgb, 1)

	if geo, s := r.newPath(); geo != 0 {
		s.BeginFigure(g.pt(4.5, 17.0), d2d1FigureBeginHollow)
		r.addArc(s, g.pt(19.5, 17.0), 8.5*g.sx, 8.5*g.sy, d2d1SweepClockwise, d2d1ArcSizeLarge)
		s.EndFigure(d2d1FigureEndOpen)
		r.closePath(s)
		r.rt.DrawGeometry(uintptr(geo), br, sw, r.roundStroke)
		geo.Release()
	}
	r.rt.DrawLine(g.pt(12.0, 16.0), g.pt(16.0, 10.5), br, sw, r.roundStroke)
	r.fillEllipse(g.pt(12.0, 16.0), 1.6*g.sx, 1.6*g.sy, br)
}

func (r *IslandRenderer) drawIconHostOnly(box D2D1RectF, fgArgb uint32) {
	if r.rt == 0 {
		return
	}
	g := newIconGrid(box)
	br := r.brush(fgArgb, 1)
	rc := D2D1RectF{box.Left + 3.5*g.sx, box.Top + 3.5*g.sy, box.Left + 20.5*g.sx, box.Top + 20.5*g.sy}
	r.drawRR(rc, 2.0*g.sx, 2.0*g.sy, br, 2.1*g.sx, r.roundStroke)
	r.rt.DrawLine(g.pt(3.5, 9.0), g.pt(20.5, 9.0), br, 2.1*g.sx, r.roundStroke)
	r.rt.DrawLine(g.pt(8.5, 14.5), g.pt(15.5, 14.5), br, 2.8*g.sx, r.roundStroke)
}

func (r *IslandRenderer) drawIconPin(box D2D1RectF, fgArgb uint32) {
	if r.d2dFactory == 0 || r.rt == 0 {
		return
	}
	g := newIconGrid(box)
	sw := 2.2 * g.sx
	br := r.brush(fgArgb, 1)

	r.rt.DrawLine(g.pt(12.0, 17.0), g.pt(12.0, 22.0), br, sw, r.roundStroke)
	if geo, s := r.newPath(); geo != 0 {
		s.BeginFigure(g.pt(7.0, 17.0), d2d1FigureBeginHollow)
		s.AddLine(g.pt(17.0, 17.0))
		s.AddLine(g.pt(15.5, 12.5))
		s.AddLine(g.pt(15.5, 6.0))
		r.addArc(s, g.pt(14.5, 5.0), 1.0*g.sx, 1.0*g.sy, d2d1SweepCounterClockwise, d2d1ArcSizeSmall)
		s.AddLine(g.pt(9.5, 5.0))
		r.addArc(s, g.pt(8.5, 6.0), 1.0*g.sx, 1.0*g.sy, d2d1SweepCounterClockwise, d2d1ArcSizeSmall)
		s.AddLine(g.pt(8.5, 12.5))
		s.EndFigure(d2d1FigureEndClosed)
		r.closePath(s)
		r.rt.DrawGeometry(uintptr(geo), br, sw, r.roundStroke)
		geo.Release()
	}
}

func (r *IslandRenderer) drawIconTheme(box D2D1RectF, fgArgb uint32) {
	if r.d2dFactory == 0 || r.rt == 0 {
		return
	}
	g := newIconGrid(box)
	br := r.brush(fgArgb, 1)

	r.drawEllipse(g.pt(12.0, 12.0), 9.0*g.sx, 9.0*g.sy, br, 2.2*g.sx)
	if geo, s := r.newPath(); geo != 0 {
		s.BeginFigure(g.pt(12.0, 3.0), d2d1FigureBeginFilled)
		r.addArc(s, g.pt(12.0, 21.0), 9.0*g.sx, 9.0*g.sy, d2d1SweepClockwise, d2d1ArcSizeSmall)
		s.EndFigure(d2d1FigureEndClosed)
		r.closePath(s)
		r.rt.FillGeometry(uintptr(geo), br)
		geo.Release()
	}
}

func (r *IslandRenderer) drawIconRefresh(box D2D1RectF, fgArgb uint32) {
	if r.d2dFactory == 0 || r.rt == 0 {
		return
	}
	g := newIconGrid(box)
	sw := 2.2 * g.sx
	br := r.brush(fgArgb, 1)

	geo, s := r.newPath()
	if geo == 0 {
		return
	}
	defer geo.Release()
	// M4 4v5h5
	s.BeginFigure(g.pt(4.0, 4.0), d2d1FigureBeginHollow)
	s.AddLine(g.pt(4.0, 9.0))
	s.AddLine(g.pt(9.0, 9.0))
	s.EndFigure(d2d1FigureEndOpen)
	// M20 20v-5h-5
	s.BeginFigure(g.pt(20.0, 20.0), d2d1FigureBeginHollow)
	s.AddLine(g.pt(20.0, 15.0))
	s.AddLine(g.pt(15.0, 15.0))
	s.EndFigure(d2d1FigureEndOpen)
	// M20 9 A8 8 0 0 0 5.6 5.6 L4 9
	s.BeginFigure(g.pt(20.0, 9.0), d2d1FigureBeginHollow)
	r.addArc(s, g.pt(5.6, 5.6), 8.0*g.sx, 8.0*g.sy, d2d1SweepCounterClockwise, d2d1ArcSizeSmall)
	s.AddLine(g.pt(4.0, 9.0))
	s.EndFigure(d2d1FigureEndOpen)
	// M20 15 l-1.6 3.4 A8 8 0 0 1 4 15
	s.BeginFigure(g.pt(20.0, 15.0), d2d1FigureBeginHollow)
	s.AddLine(g.pt(18.4, 18.4))
	r.addArc(s, g.pt(4.0, 15.0), 8.0*g.sx, 8.0*g.sy, d2d1SweepClockwise, d2d1ArcSizeSmall)
	s.EndFigure(d2d1FigureEndOpen)
	r.closePath(s)
	r.rt.DrawGeometry(uintptr(geo), br, sw, r.roundStroke)
}

func (r *IslandRenderer) drawIconClose(box D2D1RectF, fgArgb uint32) {
	if r.rt == 0 {
		return
	}
	g := newIconGrid(box)
	sw := 2.5 * g.sx
	br := r.brush(fgArgb, 1)
	r.rt.DrawLine(g.pt(6.0, 6.0), g.pt(18.0, 18.0), br, sw, r.roundStroke)
	r.rt.DrawLine(g.pt(18.0, 6.0), g.pt(6.0, 18.0), br, sw, r.roundStroke)
}
