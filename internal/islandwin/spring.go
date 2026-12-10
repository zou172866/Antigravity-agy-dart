package islandwin

// spring.go is a 1:1 port of native/island-win/src/spring.{h,cpp}: the
// damped-spring morph engine that drives the pill <-> card shell, gauge
// fills, window snapping and the busy halo pulse. Step is allocation free.

import "math"

const twoPi = 6.28318530717958647692

// SpringEngine geometry and pulse constants (DIPs / seconds).
const (
	StageW        = 410.0
	PillW         = 276.0
	PillH         = 36.0
	CardW         = 350.0
	DefaultCardH  = 196.0
	BaseTopMargin = 12.0
	// PulseMinIntervalSec caps the busy-halo-only loop at ~16 Hz, aligned
	// with the 62 ms Win32 timer.
	PulseMinIntervalSec = 0.055
)

// maxf/minf mirror std::max/std::min argument order exactly.
func maxf(a, b float64) float64 {
	if a < b {
		return b
	}
	return a
}

func minf(a, b float64) float64 {
	if b < a {
		return b
	}
	return a
}

// SpringChannel is one semi-implicit Euler damped spring.
type SpringChannel struct {
	Value     float64
	Target    float64
	Velocity  float64
	Stiffness float64
	Damping   float64
	Precision float64
	Active    bool
}

// NewSpringChannel returns an idle channel resting at initial.
func NewSpringChannel(initial, stiff, damp, prec float64) SpringChannel {
	return SpringChannel{Value: initial, Target: initial, Stiffness: stiff, Damping: damp, Precision: prec}
}

// Snap jumps to val and stops.
func (c *SpringChannel) Snap(val float64) {
	c.Value = val
	c.Target = val
	c.Velocity = 0
	c.Active = false
}

// Retarget changes target and tuning; it settles instantly when already
// within precision.
func (c *SpringChannel) Retarget(newTarget, stiff, damp float64) {
	c.Target = newTarget
	c.Stiffness = stiff
	c.Damping = damp
	if math.Abs(c.Value-c.Target) >= c.Precision || math.Abs(c.Velocity) >= c.Precision*4.0 {
		c.Active = true
	} else {
		c.Value = c.Target
		c.Velocity = 0
		c.Active = false
	}
}

// AddImpulse adds dv to the velocity and wakes the channel.
func (c *SpringChannel) AddImpulse(dv float64) {
	c.Velocity += dv
	c.Active = true
}

// Step advances by dt seconds; it returns true when the value changed
// (including the final exact-target frame).
func (c *SpringChannel) Step(dt float64) bool {
	if !c.Active {
		return false
	}
	steps := 1
	if dt > 0.012 {
		steps = 2
	}
	h := dt / float64(steps)
	for i := 0; i < steps; i++ {
		disp := c.Value - c.Target
		acc := -c.Stiffness*disp - c.Damping*c.Velocity
		c.Velocity += acc * h
		c.Value += c.Velocity * h
	}
	if math.Abs(c.Velocity) < c.Precision*6.0 && math.Abs(c.Value-c.Target) < c.Precision {
		c.Value = c.Target
		c.Velocity = 0
		c.Active = false
	}
	return true
}

// MorphFrame is the derived render state for one frame.
type MorphFrame struct {
	ShellLeft float64
	ShellTop  float64
	ShellW    float64
	ShellH    float64
	ShellR    float64

	PillOpacity    float64
	PillScale      float64
	PillHitVisible bool

	ExpOpacity    float64
	ExpScale      float64
	ExpTranslateY float64
	ExpHitVisible bool

	PillFillW float64
	HeroFillW float64
	TTLFillW  float64

	HaloScale   float64
	HaloOpacity float64

	WinLeft float64
	WinTop  float64
}

func defaultMorphFrame() MorphFrame {
	return MorphFrame{
		ShellTop:       12.0,
		ShellW:         276.0,
		ShellH:         36.0,
		ShellR:         18.0,
		PillOpacity:    1.0,
		PillScale:      1.0,
		PillHitVisible: true,
		ExpScale:       0.985,
		ExpTranslateY:  -4.0,
		PillFillW:      4.0,
		HeroFillW:      8.0,
		TTLFillW:       4.0,
		HaloScale:      1.0,
	}
}

// SpringStepResult reports what one Step changed.
type SpringStepResult struct {
	VisualChanged bool
	WindowMoved   bool
	StillActive   bool
	PulseOnlyMode bool
}

// SpringEngine owns every spring channel of the island.
type SpringEngine struct {
	w         SpringChannel
	h         SpringChannel
	r         SpringChannel
	pillFillW SpringChannel
	heroFillW SpringChannel
	ttlFillW  SpringChannel
	winLeft   SpringChannel
	winTop    SpringChannel

	stageW        float64
	pillW         float64
	pillH         float64
	cardW         float64
	cardH         float64
	baseTopMargin float64

	targetExpanded bool
	busyPulse      bool
	pulsePhase     float64
	lastPulseSec   float64
	lastTimeSec    float64

	frame MorphFrame
}

// NewSpringEngine returns an engine resting in the collapsed pill state.
func NewSpringEngine() *SpringEngine {
	e := &SpringEngine{
		w:             NewSpringChannel(PillW, 290.0, 32.5, 0.08),
		h:             NewSpringChannel(PillH, 290.0, 32.5, 0.08),
		r:             NewSpringChannel(18.0, 290.0, 32.5, 0.04),
		pillFillW:     NewSpringChannel(4.0, 190.0, 26.0, 0.15),
		heroFillW:     NewSpringChannel(8.0, 190.0, 26.0, 0.15),
		ttlFillW:      NewSpringChannel(4.0, 190.0, 26.0, 0.15),
		winLeft:       NewSpringChannel(0.0, 290.0, 32.0, 0.20),
		winTop:        NewSpringChannel(0.0, 290.0, 32.0, 0.20),
		stageW:        StageW,
		pillW:         PillW,
		pillH:         PillH,
		cardW:         CardW,
		cardH:         DefaultCardH,
		baseTopMargin: BaseTopMargin,
		lastPulseSec:  -1.0,
		lastTimeSec:   -1.0,
		frame:         defaultMorphFrame(),
	}
	e.refreshDerivedFrame()
	return e
}

// IsLocalPointInside hit-tests a stage-local point against the shell.
func (e *SpringEngine) IsLocalPointInside(x, y, pad float64) bool {
	cw := maxf(140.0, e.w.Value)
	ch := maxf(28.0, e.h.Value)
	left := (e.stageW - cw) * 0.5
	top := e.baseTopMargin
	return x >= (left-pad) && x <= (left+cw+pad) && y >= (top-pad) && y <= (top+ch+pad)
}

// SetDimensions updates pill and card sizes.
func (e *SpringEngine) SetDimensions(pillW, pillH, cardW, cardH float64) {
	e.pillW = pillW
	e.pillH = pillH
	e.cardW = cardW
	e.cardH = cardH
	e.refreshDerivedFrame()
}

// SnapShell jumps the shell to the expanded or collapsed geometry.
func (e *SpringEngine) SnapShell(expanded bool) {
	e.targetExpanded = expanded
	if expanded {
		e.w.Snap(e.cardW)
		e.h.Snap(e.cardH)
		e.r.Snap(22.0)
	} else {
		e.w.Snap(e.pillW)
		e.h.Snap(e.pillH)
		e.r.Snap(18.0)
	}
	e.refreshDerivedFrame()
}

// SetExpanded animates toward the card (expanded) or pill.
func (e *SpringEngine) SetExpanded(expanded bool) {
	e.targetExpanded = expanded
	if expanded {
		// Velvet near-critically damped spring (zeta ~ 0.954).
		e.w.Retarget(e.cardW, 290.0, 32.5)
		e.h.Retarget(e.cardH, 290.0, 32.5)
		e.r.Retarget(22.0, 290.0, 32.5)
	} else {
		// Crisp critically damped tuck-in (zeta ~ 0.975).
		e.w.Retarget(e.pillW, 360.0, 37.0)
		e.h.Retarget(e.pillH, 360.0, 37.0)
		e.r.Retarget(18.0, 360.0, 37.0)
	}
	e.refreshDerivedFrame()
}

// SetPeek widens the collapsed pill by 8 DIPs (hover breath).
func (e *SpringEngine) SetPeek(peek bool) {
	if e.targetExpanded {
		return
	}
	w := e.pillW
	if peek {
		w += 8.0
	}
	e.w.Retarget(w, 400.0, 39.0)
	e.h.Retarget(e.pillH, 400.0, 39.0)
	e.r.Retarget(18.0, 400.0, 39.0)
}

// PulseNudge kicks the shell width spring.
func (e *SpringEngine) PulseNudge(impulseVel float64) {
	e.w.AddImpulse(impulseVel)
}

// SetGaugeTargets sets the quota gauge fill widths. includeExpanded=true is
// the C++ default argument.
func (e *SpringEngine) SetGaugeTargets(pillW, heroW, ttlW float64, snap, includeExpanded bool) {
	if snap {
		e.pillFillW.Snap(pillW)
		e.frame.PillFillW = maxf(0.0, pillW)
		if includeExpanded {
			e.heroFillW.Snap(heroW)
			e.ttlFillW.Snap(ttlW)
			e.frame.HeroFillW = maxf(0.0, heroW)
			e.frame.TTLFillW = maxf(0.0, ttlW)
		}
		return
	}
	e.pillFillW.Retarget(pillW, 190.0, 26.0)
	if includeExpanded {
		e.heroFillW.Retarget(heroW, 190.0, 26.0)
		e.ttlFillW.Retarget(ttlW, 190.0, 26.0)
	}
}

// PauseGaugeSprings freezes all gauge springs in place.
func (e *SpringEngine) PauseGaugeSprings() {
	e.pillFillW.Active = false
	e.pillFillW.Velocity = 0
	e.heroFillW.Active = false
	e.heroFillW.Velocity = 0
	e.ttlFillW.Active = false
	e.ttlFillW.Velocity = 0
}

// SnapWindowTo moves the window toward target, animated or immediate.
func (e *SpringEngine) SnapWindowTo(curLeft, curTop, targetLeft, targetTop float64, animate bool) {
	if !animate {
		e.winLeft.Snap(targetLeft)
		e.winTop.Snap(targetTop)
		e.frame.WinLeft = targetLeft
		e.frame.WinTop = targetTop
		return
	}
	e.winLeft.Value = curLeft
	e.winTop.Value = curTop
	e.winLeft.Retarget(targetLeft, 290.0, 32.0)
	e.winTop.Retarget(targetTop, 290.0, 32.0)
	e.frame.WinLeft = e.winLeft.Value
	e.frame.WinTop = e.winTop.Value
}

// SetWindowPositionImmediate snaps the window springs to a position.
func (e *SpringEngine) SetWindowPositionImmediate(left, top float64) {
	e.winLeft.Snap(left)
	e.winTop.Snap(top)
	e.frame.WinLeft = left
	e.frame.WinTop = top
}

// CancelWindowSnap stops window motion where it is.
func (e *SpringEngine) CancelWindowSnap() {
	e.winLeft.Active = false
	e.winTop.Active = false
	e.winLeft.Velocity = 0
	e.winTop.Velocity = 0
}

// SetBusyPulse toggles the busy halo pulse.
func (e *SpringEngine) SetBusyPulse(busy bool) {
	if e.busyPulse == busy {
		return
	}
	e.busyPulse = busy
	e.lastPulseSec = -1.0
	if !busy {
		e.pulsePhase = 0
		e.frame.HaloOpacity = 0
		e.frame.HaloScale = 1.0
	}
}

// IsAnySpringActive reports whether any channel is still moving.
func (e *SpringEngine) IsAnySpringActive() bool {
	return e.w.Active || e.h.Active || e.r.Active ||
		e.pillFillW.Active || e.heroFillW.Active || e.ttlFillW.Active ||
		e.winLeft.Active || e.winTop.Active
}

// NeedsAnimationLoop reports whether the host must keep ticking.
func (e *SpringEngine) NeedsAnimationLoop() bool {
	if e.IsAnySpringActive() {
		return true
	}
	return e.busyPulse && e.frame.PillOpacity > 0.25
}

// IsPulseOnlyActive reports whether only the busy halo is animating.
func (e *SpringEngine) IsPulseOnlyActive() bool {
	return !e.IsAnySpringActive() && e.busyPulse && e.frame.PillOpacity > 0.25
}

// ResetClock sets the step clock origin.
func (e *SpringEngine) ResetClock(nowSec float64) {
	e.lastTimeSec = nowSec
	e.lastPulseSec = -1.0
}

// Step advances every spring to nowSec. It performs no heap allocation.
func (e *SpringEngine) Step(nowSec float64) SpringStepResult {
	var res SpringStepResult
	if e.lastTimeSec < 0.0 {
		e.lastTimeSec = nowSec
	}
	dt := nowSec - e.lastTimeSec
	if dt <= 0.0005 {
		res.StillActive = e.NeedsAnimationLoop()
		res.PulseOnlyMode = e.IsPulseOnlyActive()
		return res
	}
	e.lastTimeSec = nowSec
	if dt > 0.033 {
		dt = 0.033
	}

	anySpringBefore := e.IsAnySpringActive()
	if !anySpringBefore && e.busyPulse && e.frame.PillOpacity > 0.25 {
		if e.lastPulseSec >= 0.0 && (nowSec-e.lastPulseSec) < PulseMinIntervalSec {
			res.StillActive = true
			res.PulseOnlyMode = true
			return res
		}
	}

	shellMoved := false
	if e.w.Step(dt) {
		shellMoved = true
	}
	if e.h.Step(dt) {
		shellMoved = true
	}
	if e.r.Step(dt) {
		shellMoved = true
	}
	if shellMoved || e.w.Active || e.h.Active || e.r.Active {
		e.refreshDerivedFrame()
		res.VisualChanged = true
	}

	gaugesMoved := false
	if e.pillFillW.Step(dt) {
		e.frame.PillFillW = maxf(0.0, e.pillFillW.Value)
		gaugesMoved = true
	}
	if e.heroFillW.Step(dt) {
		e.frame.HeroFillW = maxf(0.0, e.heroFillW.Value)
		gaugesMoved = true
	}
	if e.ttlFillW.Step(dt) {
		e.frame.TTLFillW = maxf(0.0, e.ttlFillW.Value)
		gaugesMoved = true
	}
	if gaugesMoved {
		res.VisualChanged = true
	}

	winMoved := false
	if e.winLeft.Step(dt) {
		e.frame.WinLeft = e.winLeft.Value
		winMoved = true
	}
	if e.winTop.Step(dt) {
		e.frame.WinTop = e.winTop.Value
		winMoved = true
	}
	res.WindowMoved = winMoved

	pulseActive := false
	if e.busyPulse && e.frame.PillOpacity > 0.25 {
		pulseDt := dt
		if e.lastPulseSec >= 0.0 {
			pulseDt = nowSec - e.lastPulseSec
		}
		if pulseDt < 0.0 {
			pulseDt = dt
		}
		if pulseDt > 0.15 {
			pulseDt = 0.15
		}
		e.lastPulseSec = nowSec
		e.pulsePhase += pulseDt * 3.8
		if e.pulsePhase > twoPi {
			e.pulsePhase -= twoPi
		}
		wave := 0.5 - 0.5*math.Cos(e.pulsePhase)
		e.frame.HaloScale = 0.90 + wave*0.72
		e.frame.HaloOpacity = 0.44 * (1.0 - wave*0.80)
		pulseActive = true
		res.VisualChanged = true
	} else {
		e.lastPulseSec = -1.0
		if e.frame.HaloOpacity > 0.0 {
			e.frame.HaloOpacity = 0
			e.frame.HaloScale = 1.0
			res.VisualChanged = true
		}
	}

	anyActive := shellMoved || gaugesMoved || winMoved || pulseActive || e.IsAnySpringActive()
	if !anyActive {
		e.refreshDerivedFrame()
	}
	res.StillActive = e.NeedsAnimationLoop()
	res.PulseOnlyMode = e.IsPulseOnlyActive()
	return res
}

// Frame returns a copy of the current derived frame.
func (e *SpringEngine) Frame() MorphFrame { return e.frame }

// PillW returns the configured pill width.
func (e *SpringEngine) PillW() float64 { return e.pillW }

// PillH returns the configured pill height.
func (e *SpringEngine) PillH() float64 { return e.pillH }

// CardW returns the configured card width.
func (e *SpringEngine) CardW() float64 { return e.cardW }

// CardH returns the configured card height.
func (e *SpringEngine) CardH() float64 { return e.cardH }

// TargetExpanded reports the last requested expansion state.
func (e *SpringEngine) TargetExpanded() bool { return e.targetExpanded }

// BusyPulse reports whether the busy halo pulse is enabled.
func (e *SpringEngine) BusyPulse() bool { return e.busyPulse }

func (e *SpringEngine) refreshDerivedFrame() {
	cw := maxf(140.0, e.w.Value)
	ch := maxf(28.0, e.h.Value)
	cr := maxf(8.0, minf(e.r.Value, ch*0.5))
	e.frame.ShellW = cw
	e.frame.ShellH = ch
	e.frame.ShellR = cr
	e.frame.ShellLeft = (e.stageW - cw) * 0.5
	e.frame.ShellTop = e.baseTopMargin

	span := maxf(1.0, e.cardH-e.pillH)
	t := (e.h.Value - e.pillH) / span
	if t < 0.0 {
		t = 0.0
	}
	if t > 1.0 {
		t = 1.0
	}

	var pillOp, expOp float64
	if e.targetExpanded {
		if t < 0.26 {
			pillOp = 1.0 - t/0.26
		}
		if t > 0.20 {
			expOp = minf(1.0, (t-0.20)/0.68)
		}
	} else {
		if t > 0.58 {
			expOp = minf(1.0, (t-0.58)/0.42)
		}
		if t < 0.64 {
			pillOp = minf(1.0, (0.64-t)/0.54)
		}
	}

	e.frame.PillOpacity = pillOp
	e.frame.PillHitVisible = pillOp > 0.35
	e.frame.PillScale = 0.98 + 0.02*pillOp

	e.frame.ExpOpacity = expOp
	e.frame.ExpHitVisible = expOp > 0.35
	e.frame.ExpScale = 0.985 + 0.015*expOp
	e.frame.ExpTranslateY = -4.0 * (1.0 - expOp)
}
