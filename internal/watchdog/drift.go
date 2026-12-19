package watchdog

import (
	"math"
	"time"
)

type driftClock struct {
	initialized      bool
	lastWallMs       int64
	lastMono         time.Duration
	sleepGuardCount  int
	lastSleepDriftAt int64
	lastSleepJumpMs  int64
}

func (c *driftClock) Step(nowWallMs int64, nowMono time.Duration, pollMs int64, hasActivePoller bool) int64 {
	if !c.initialized {
		c.initialized = true
		c.lastWallMs = nowWallMs
		c.lastMono = nowMono
		return 0
	}

	wallDeltaMs := nowWallMs - c.lastWallMs
	monoDeltaMs := float64(nowMono-c.lastMono) / float64(time.Millisecond)
	c.lastWallMs = nowWallMs
	c.lastMono = nowMono

	jumpThresholdMs := pollMs * 4
	if jumpThresholdMs < 30_000 {
		jumpThresholdMs = 30_000
	}
	signedDivergenceMs := float64(wallDeltaMs) - monoDeltaMs

	var driftMs int64
	switch {
	case wallDeltaMs < -5_000 || signedDivergenceMs < -15_000:
		monoNonNeg := int64(math.Round(monoDeltaMs))
		if monoNonNeg < 0 {
			monoNonNeg = 0
		}
		driftMs = wallDeltaMs - monoNonNeg
	case signedDivergenceMs > 15_000 && wallDeltaMs > 15_000:
		div := int64(math.Round(signedDivergenceMs))
		if div < 30_000 {
			div = 30_000
		}
		driftMs = div
	case hasActivePoller && wallDeltaMs > jumpThresholdMs:
		adj := wallDeltaMs - pollMs
		if adj < 30_000 {
			adj = 30_000
		}
		driftMs = adj
	}

	if driftMs != 0 {
		c.sleepGuardCount++
		c.lastSleepDriftAt = nowWallMs
		if driftMs < 0 {
			c.lastSleepJumpMs = -driftMs
		} else {
			c.lastSleepJumpMs = driftMs
		}
	}
	return driftMs
}
