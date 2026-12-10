package islandwin

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// TestSpringPhysics ports TestSpringPhysics from
// native/island-win/tests/unit_tests.cpp.
func TestSpringPhysics(t *testing.T) {
	sp := NewSpringEngine()
	sp.ResetClock(0.0)
	if sp.NeedsAnimationLoop() {
		t.Error("idle engine needs animation loop")
	}
	if f := sp.Frame(); !near(f.ShellW, 276.0) || !near(f.PillOpacity, 1.0) || !near(f.ExpOpacity, 0.0) {
		t.Errorf("initial frame = %+v", f)
	}

	// Peek breath.
	sp.SetPeek(true)
	if !sp.NeedsAnimationLoop() {
		t.Error("peek did not start animation")
	}
	tm := 0.0
	for i := 0; i < 120; i++ {
		tm += 0.016
		sp.Step(tm)
	}
	if sp.NeedsAnimationLoop() {
		t.Error("peek did not settle")
	}
	if f := sp.Frame(); !near(f.ShellW, 284.0) { // pillW + 8
		t.Errorf("peek shellW = %v, want 284", f.ShellW)
	}

	// Expand to full card and settle with zero residual.
	sp.SetExpanded(true)
	if !sp.NeedsAnimationLoop() {
		t.Error("expand did not start animation")
	}
	for i := 0; i < 150; i++ {
		tm += 0.016
		sp.Step(tm)
	}
	if sp.NeedsAnimationLoop() {
		t.Error("expand did not settle")
	}
	f := sp.Frame()
	if !near(f.ShellW, 350.0) || !near(f.ShellH, 196.0) || !near(f.ShellR, 22.0) ||
		!near(f.PillOpacity, 0.0) || !near(f.ExpOpacity, 1.0) {
		t.Errorf("expanded frame = %+v", f)
	}

	// Busy pulse throttle (0.055s cap: throttles <55ms, never drops frames at 60-65ms Win32 timer steps).
	sp.SnapShell(false)
	sp.SetBusyPulse(true)
	if !sp.IsPulseOnlyActive() {
		t.Error("busy pulse not pulse-only")
	}
	tm += 0.01
	if r := sp.Step(tm); !(r.VisualChanged && r.PulseOnlyMode) { // first pulse emits immediately
		t.Errorf("r1 = %+v", r)
	}
	tm += 0.01
	if r := sp.Step(tm); !(!r.VisualChanged && r.StillActive) { // throttled (10ms < 55ms)
		t.Errorf("r2 = %+v", r)
	}
	tm += 0.04
	if r := sp.Step(tm); !(!r.VisualChanged && r.StillActive) { // still throttled (50ms < 55ms)
		t.Errorf("r2b = %+v", r)
	}
	tm += 0.01
	if r := sp.Step(tm); !(r.VisualChanged && r.StillActive) { // 60ms >= 55ms fires without dropping
		t.Errorf("r3 = %+v", r)
	}

	// Consecutive 60ms, 62.5ms (4x15.625ms) and 65ms ticks must all emit frames cleanly.
	for i, step := range []float64{0.060, 0.0625, 0.0625, 0.065, 0.060, 0.0625} {
		tm += step
		if r := sp.Step(tm); !(r.VisualChanged && r.StillActive && r.PulseOnlyMode) {
			t.Errorf("win step %d (%v) = %+v", i, step, r)
		}
	}

	sp.SetBusyPulse(false)
	if sp.NeedsAnimationLoop() {
		t.Error("loop still needed after busy pulse off")
	}
	if f := sp.Frame(); math.Abs(f.HaloOpacity) >= 1e-6 {
		t.Errorf("haloOpacity = %v, want 0", f.HaloOpacity)
	}
}

func TestSpringSecondaryMethods(t *testing.T) {
	sp := NewSpringEngine()
	sp.ResetClock(0.0)

	// Collapse transition: expand -> SetExpanded(false) settles back to pill with zero residual.
	sp.SnapShell(true)
	if !sp.TargetExpanded() || !near(sp.Frame().ShellW, CardW) || !near(sp.Frame().ExpOpacity, 1.0) {
		t.Fatalf("snapped expanded frame = %+v", sp.Frame())
	}
	sp.SetExpanded(false)
	if sp.TargetExpanded() || !sp.NeedsAnimationLoop() {
		t.Fatal("SetExpanded(false) did not start collapse animation")
	}
	tm := 0.0
	for i := 0; i < 150; i++ {
		tm += 0.016
		sp.Step(tm)
	}
	if sp.NeedsAnimationLoop() {
		t.Error("collapse did not settle")
	}
	if f := sp.Frame(); !near(f.ShellW, PillW) || !near(f.ShellH, PillH) || !near(f.ShellR, 18.0) ||
		!near(f.PillOpacity, 1.0) || !near(f.ExpOpacity, 0.0) {
		t.Errorf("collapsed frame = %+v", f)
	}

	// IsLocalPointInside: center, padding edge, and outside.
	cx := StageW * 0.5
	cy := BaseTopMargin + PillH*0.5
	if !sp.IsLocalPointInside(cx, cy, 0) {
		t.Error("center point must be inside pill")
	}
	pillLeft := (StageW - PillW) * 0.5
	if sp.IsLocalPointInside(pillLeft-2.0, cy, 0) {
		t.Error("point left of pill must be outside with pad=0")
	}
	if !sp.IsLocalPointInside(pillLeft-2.0, cy, 4.0) {
		t.Error("point within padding must be inside")
	}

	// PulseNudge activates width spring and settles back to PillW.
	sp.PulseNudge(260.0)
	if !sp.IsAnySpringActive() {
		t.Error("PulseNudge did not activate width spring")
	}
	tm += 0.016
	if r := sp.Step(tm); !r.VisualChanged || near(sp.Frame().ShellW, PillW) {
		t.Errorf("PulseNudge first step did not move width: r=%+v shellW=%v", r, sp.Frame().ShellW)
	}
	for i := 0; i < 160; i++ {
		tm += 0.016
		sp.Step(tm)
	}
	if sp.IsAnySpringActive() || !near(sp.Frame().ShellW, PillW) {
		t.Errorf("PulseNudge did not settle to PillW: active=%v shellW=%v", sp.IsAnySpringActive(), sp.Frame().ShellW)
	}

	// SetGaugeTargets (snap, includeExpanded=false, animated, and PauseGaugeSprings).
	sp.SetGaugeTargets(12.0, 40.0, 20.0, true, true)
	if f := sp.Frame(); !near(f.PillFillW, 12.0) || !near(f.HeroFillW, 40.0) || !near(f.TTLFillW, 20.0) {
		t.Errorf("snapped gauges = %+v", f)
	}
	sp.SetGaugeTargets(24.0, 99.0, 88.0, true, false)
	if f := sp.Frame(); !near(f.PillFillW, 24.0) || !near(f.HeroFillW, 40.0) || !near(f.TTLFillW, 20.0) {
		t.Errorf("includeExpanded=false must leave hero/ttl untouched: %+v", f)
	}
	sp.SetGaugeTargets(60.0, 120.0, 50.0, false, true)
	if !sp.IsAnySpringActive() {
		t.Error("animated SetGaugeTargets did not activate gauge springs")
	}
	for i := 0; i < 160; i++ {
		tm += 0.016
		sp.Step(tm)
	}
	if f := sp.Frame(); sp.IsAnySpringActive() || !near(f.PillFillW, 60.0) || !near(f.HeroFillW, 120.0) || !near(f.TTLFillW, 50.0) {
		t.Errorf("animated gauges did not settle: active=%v frame=%+v", sp.IsAnySpringActive(), f)
	}
	sp.SetGaugeTargets(10.0, 10.0, 10.0, false, true)
	sp.PauseGaugeSprings()
	if sp.IsAnySpringActive() {
		t.Error("PauseGaugeSprings did not deactivate gauge springs")
	}

	// Window position snap, animated move, and CancelWindowSnap.
	sp.SetWindowPositionImmediate(100.0, 20.0)
	if f := sp.Frame(); !near(f.WinLeft, 100.0) || !near(f.WinTop, 20.0) {
		t.Errorf("SetWindowPositionImmediate = (%v,%v)", f.WinLeft, f.WinTop)
	}
	sp.SnapWindowTo(100.0, 20.0, 300.0, 50.0, false)
	if f := sp.Frame(); sp.IsAnySpringActive() || !near(f.WinLeft, 300.0) || !near(f.WinTop, 50.0) {
		t.Errorf("SnapWindowTo(animate=false) = active:%v (%v,%v)", sp.IsAnySpringActive(), f.WinLeft, f.WinTop)
	}
	sp.SnapWindowTo(300.0, 50.0, 420.0, 80.0, true)
	tm += 0.016
	if r := sp.Step(tm); !r.WindowMoved {
		t.Error("animated SnapWindowTo did not report WindowMoved")
	}
	sp.CancelWindowSnap()
	if sp.IsAnySpringActive() {
		t.Error("CancelWindowSnap did not stop window springs")
	}
	sp.SnapWindowTo(300.0, 50.0, 420.0, 80.0, true)
	for i := 0; i < 160; i++ {
		tm += 0.016
		sp.Step(tm)
	}
	if f := sp.Frame(); sp.IsAnySpringActive() || !near(f.WinLeft, 420.0) || !near(f.WinTop, 80.0) {
		t.Errorf("animated SnapWindowTo did not settle: active=%v (%v,%v)", sp.IsAnySpringActive(), f.WinLeft, f.WinTop)
	}
}

func BenchmarkSpringStep(b *testing.B) {
	b.Run("expand", func(b *testing.B) {
		sp := NewSpringEngine()
		sp.ResetClock(0)
		b.ReportAllocs()
		b.ResetTimer()
		tm := 0.0
		for i := 0; i < b.N; i++ {
			if i%64 == 0 {
				sp.SetExpanded(i%128 == 0)
			}
			tm += 0.016
			_ = sp.Step(tm)
		}
	})
	b.Run("pulse-only", func(b *testing.B) {
		sp := NewSpringEngine()
		sp.ResetClock(0)
		sp.SetBusyPulse(true)
		b.ReportAllocs()
		b.ResetTimer()
		tm := 0.0
		for i := 0; i < b.N; i++ {
			tm += 0.0625
			_ = sp.Step(tm)
		}
	})
}
