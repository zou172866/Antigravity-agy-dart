package notify

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"agy-dart/internal/utf8cap"
)

const (
	DefaultCooldownSec      = 300
	MinCooldownSec          = 30
	MaxCooldownSec          = 3600
	DefaultTimeoutMs        = 5000
	MinTimeoutMs            = 1000
	MaxTimeoutMs            = 15000
	GlobalBurstWindow       = 10 * time.Minute
	GlobalBurstMax          = 6
	TestNotifyCooldown      = 5 * time.Second
	CircuitFailureThreshold = 3
	DefaultMaxInFlight      = 2
)

var circuitBackoffSchedule = []time.Duration{
	60 * time.Second,
	300 * time.Second,
	900 * time.Second,
}

var (
	ErrDisabled      = errors.New("notify: remote notifications disabled")
	ErrUnsubscribed  = errors.New("notify: event not subscribed")
	ErrNotConfigured = errors.New("notify: remote channel configuration incomplete")
	ErrCircuitOpen   = errors.New("notify: circuit breaker open")
	ErrHalfOpenBusy  = errors.New("notify: circuit breaker half-open probe in flight")
	ErrCooldown      = errors.New("notify: per-event cooldown active")
	ErrBurstLimit    = errors.New("notify: global burst limit reached")
	ErrInFlightCap   = errors.New("notify: max in-flight requests reached")
	ErrTestCooldown  = errors.New("notify: test notification cooldown active")
)

type BreakerState string

const (
	BreakerClosed   BreakerState = "closed"
	BreakerOpen     BreakerState = "open"
	BreakerHalfOpen BreakerState = "half_open"
)

type CircuitStatus struct {
	State               BreakerState
	ConsecutiveFailures int
	OpenUntil           time.Time
	RetryIn             time.Duration
	LastError           string
	LastSuccess         time.Time
	SentCount           int
	DroppedCount        int
	FailureCount        int
}

type Limiter struct {
	mu                  sync.Mutex
	now                 func() time.Time
	maxInFlight         int
	cooldowns           map[string]time.Time
	pendingEvents       map[string]bool
	burstTS             []time.Time
	inFlight            int
	halfOpenProbeActive bool
	lastTest            time.Time

	consecutiveFailures int
	circuitOpenUntil    time.Time
	lastError           string
	lastSuccess         time.Time
	sentCount           int
	droppedCount        int
	failureCount        int
}

func NewLimiter() *Limiter {
	return NewLimiterWithClock(time.Now)
}

func NewLimiterWithClock(now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{
		now:           now,
		maxInFlight:   DefaultMaxInFlight,
		cooldowns:     make(map[string]time.Time),
		pendingEvents: make(map[string]bool),
	}
}

func (l *Limiter) State() BreakerState {
	return l.Status().State
}

func (l *Limiter) Status() CircuitStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	state := BreakerClosed
	var retryIn time.Duration
	if !l.circuitOpenUntil.IsZero() {
		if now.Before(l.circuitOpenUntil) {
			state = BreakerOpen
			retryIn = l.circuitOpenUntil.Sub(now)
		} else {
			state = BreakerHalfOpen
		}
	}
	return CircuitStatus{
		State:               state,
		ConsecutiveFailures: l.consecutiveFailures,
		OpenUntil:           l.circuitOpenUntil,
		RetryIn:             retryIn,
		LastError:           l.lastError,
		LastSuccess:         l.lastSuccess,
		SentCount:           l.sentCount,
		DroppedCount:        l.droppedCount,
		FailureCount:        l.failureCount,
	}
}

func (l *Limiter) ResetCircuit() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.consecutiveFailures = 0
	l.circuitOpenUntil = time.Time{}
	l.halfOpenProbeActive = false
	l.lastError = ""
}

func (l *Limiter) pruneBurstLocked(now time.Time) {
	cutoff := now.Add(-GlobalBurstWindow)
	kept := l.burstTS[:0]
	for _, ts := range l.burstTS {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	l.burstTS = kept
}

func (l *Limiter) cooldownKey(ev EventKind, conv string) string {
	if ev == "" {
		ev = EventStall
	}
	if conv == "" {
		conv = "global"
	}
	if len(conv) > 64 {
		sum := sha256.Sum256([]byte(conv))
		conv = utf8cap.Truncate(conv, 47) + ":" + hex.EncodeToString(sum[:8])
	}
	return string(ev) + ":" + conv
}

func (l *Limiter) acquire(ev EventKind, conv string, cooldown time.Duration, isTest bool) (release func(ok bool, errMsg string), err error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if isTest {
		if !l.lastTest.IsZero() && now.Sub(l.lastTest) < TestNotifyCooldown {
			waitSec := int(math.Ceil((TestNotifyCooldown - now.Sub(l.lastTest)).Seconds()))
			if waitSec < 1 {
				waitSec = 1
			}
			return nil, fmt.Errorf("%w: wait %ds", ErrTestCooldown, waitSec)
		}
		l.lastTest = now
		l.inFlight++
		return func(ok bool, errMsg string) {
			l.mu.Lock()
			defer l.mu.Unlock()
			done := l.now()
			if l.inFlight > 0 {
				l.inFlight--
			}
			if ok {
				l.recordSuccessLocked(done)
			} else {
				l.recordFailureLocked(errMsg, done)
			}
		}, nil
	}

	isHalfOpenProbe := false
	if !l.circuitOpenUntil.IsZero() {
		if now.Before(l.circuitOpenUntil) {
			l.droppedCount++
			return nil, ErrCircuitOpen
		}
		if l.halfOpenProbeActive {
			l.droppedCount++
			return nil, ErrHalfOpenBusy
		}
		isHalfOpenProbe = true
	}

	cdKey := l.cooldownKey(ev, conv)
	if l.pendingEvents[cdKey] {
		l.droppedCount++
		return nil, ErrCooldown
	}
	if last, exists := l.cooldowns[cdKey]; exists && now.Sub(last) < cooldown {
		l.droppedCount++
		return nil, ErrCooldown
	}

	l.pruneBurstLocked(now)
	if len(l.burstTS) >= GlobalBurstMax {
		l.droppedCount++
		return nil, ErrBurstLimit
	}
	if l.inFlight >= l.maxInFlight {
		l.droppedCount++
		return nil, ErrInFlightCap
	}

	if isHalfOpenProbe {
		l.halfOpenProbeActive = true
	}
	l.pendingEvents[cdKey] = true
	l.burstTS = append(l.burstTS, now)
	l.inFlight++

	return func(ok bool, errMsg string) {
		l.mu.Lock()
		defer l.mu.Unlock()
		done := l.now()
		delete(l.pendingEvents, cdKey)
		if l.inFlight > 0 {
			l.inFlight--
		}
		if isHalfOpenProbe {
			l.halfOpenProbeActive = false
		}
		if ok {
			l.cooldowns[cdKey] = done
			if len(l.cooldowns) > 128 {
				for k := range l.cooldowns {
					delete(l.cooldowns, k)
					break
				}
			}
			l.recordSuccessLocked(done)
		} else {
			l.recordFailureLocked(errMsg, done)
		}
	}, nil
}

func (l *Limiter) recordFailureLocked(errMsg string, now time.Time) {
	l.failureCount++
	l.consecutiveFailures++
	l.lastError = errMsg
	if l.consecutiveFailures >= CircuitFailureThreshold {
		idx := l.consecutiveFailures - CircuitFailureThreshold
		if idx >= len(circuitBackoffSchedule) {
			idx = len(circuitBackoffSchedule) - 1
		}
		l.circuitOpenUntil = now.Add(circuitBackoffSchedule[idx])
	}
}

func (l *Limiter) recordSuccessLocked(now time.Time) {
	l.sentCount++
	l.consecutiveFailures = 0
	l.circuitOpenUntil = time.Time{}
	l.lastError = ""
	l.lastSuccess = now
}
