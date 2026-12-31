package watchdog

import (
	"math"
	"time"
)

type driftClock struct {
	initialized     bool
	lastWallMs      int64
	lastMono        time.Duration
	sleepGuardCount int
	lastSleepJumpMs int64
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

	jumpThresholdMs := max(pollMs*4, 30_000)
	signedDivergenceMs := float64(wallDeltaMs) - monoDeltaMs

	var driftMs int64
	switch {
	case wallDeltaMs < -5_000 || signedDivergenceMs < -15_000:
		monoNonNeg := max(int64(math.Round(monoDeltaMs)), 0)
		driftMs = wallDeltaMs - monoNonNeg
	case signedDivergenceMs > 15_000 && wallDeltaMs > 15_000:
		driftMs = max(int64(math.Round(signedDivergenceMs)), 30_000)
	case hasActivePoller && wallDeltaMs > jumpThresholdMs:
		driftMs = max(wallDeltaMs-pollMs, 30_000)
	}

	if driftMs != 0 {
		c.sleepGuardCount++
		if driftMs < 0 {
			c.lastSleepJumpMs = -driftMs
		} else {
			c.lastSleepJumpMs = driftMs
		}
	}
	return driftMs
}
