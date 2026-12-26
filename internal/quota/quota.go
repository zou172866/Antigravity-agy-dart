package quota

import (
	"agy-dart/internal/lazyre"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/proc"
)

const (
	DefaultAutoCooldown       = 3 * time.Minute
	DefaultManualCooldown     = 8 * time.Second
	DefaultErrorBackoff       = 60 * time.Second
	DefaultMaxErrorBackoff    = 30 * time.Minute
	DefaultUnavailableBackoff = 5 * time.Minute
	DefaultTimeout            = 15 * time.Second
	DefaultPreflightTimeout   = 5 * time.Second
	DefaultMaxBufferBytes     = 64 * 1024
	DefaultPersistedMaxAge    = 24 * time.Hour

	epochResetFloorMs = int64(86_400_000)
)

var (
	minPrintQuotaVersion      = [3]int{1, 1, 11}
	minStructuredUsageVersion = [3]int{1, 5, 22}
	minLoginStatusVersion     = [3]int{1, 5, 28}
	defaultUsageArgs          = []string{"usage", "--json"}
	legacyPrintUsageArgs      = []string{"-p", "/usage", "--output-format", "json"}
	agyVersionRE              = lazyre.New(`\bv?(\d{1,4})\.(\d{1,4})\.(\d{1,4})\b`)
	authRequiredErrRE         = lazyre.New(`(?i)authentication required|not logged in|not signed in|unauthenticated|invalid_grant|\boauth[^\r\n]{0,40}(?:login|sign[- ]?in|flow|code|token|error|failed|required|expired|revoked|callback|url|prompt|browser)|authorization code|paste[^\r\n]{0,40}code|please (?:sign|log) in|run [\x60'"]?agy login[\x60'"]?|re-?authenticat|token[^\r\n]{0,40}(?:expired|revoked|invalid)|accounts\.google\.com`)
	loginStatusUnauthRE       = lazyre.New(`(?i)\b(?:not logged in|not signed in|authentication required|unauthenticated)\b`)
	unavailableErrRE          = lazyre.New(`(?i)api[_ -]?key|enterprise|no account quota|authentication required|not logged in|not signed in|unauthenticated|invalid_grant|\boauth[^\r\n]{0,40}(?:login|sign[- ]?in|flow|code|token|error|failed|required|expired|revoked|callback|url|prompt|browser)|authorization code|paste[^\r\n]{0,40}code|please (?:sign|log) in|run [\x60'"]?agy login[\x60'"]?|re-?authenticat|token[^\r\n]{0,40}(?:expired|revoked|invalid)|accounts\.google\.com|eligibility check failed|not eligible|account ineligible|not currently available in your location`)
)

func IsAuthRequiredQuotaError(text string) bool {
	return text != "" && authRequiredErrRE.MatchString(text)
}

func IsUnavailableQuotaError(text string) bool {
	return text != "" && unavailableErrRE.MatchString(text)
}

func ParseAgyVersion(raw string) ([3]int, bool) {
	m := agyVersionRE.FindStringSubmatch(raw)
	if len(m) < 4 {
		return [3]int{}, false
	}
	var ver [3]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [3]int{}, false
		}
		ver[i] = n
	}
	return ver, true
}

func versionAtLeast(ver [3]int, ok bool, minimum [3]int) bool {
	if !ok {
		return false
	}
	for i := 0; i < 3; i++ {
		if ver[i] > minimum[i] {
			return true
		}
		if ver[i] < minimum[i] {
			return false
		}
	}
	return true
}

func SupportsAgyLoginStatus(ver [3]int, ok bool) bool {
	return versionAtLeast(ver, ok, minLoginStatusVersion)
}

type AuthCheckResult struct {
	OK                  bool
	Status              string
	Reason              string
	Checked             bool
	SupportsLoginStatus bool
	LegacyPrint         bool
	IsTimeout           bool
}

type AuthCheckFunc func(ctx context.Context, binPath string, env []string) (AuthCheckResult, error)

// AuthPreflight caches `agy --version` per binary path and gates `/usage`
// on read-only `agy login --status` when CLI >= 1.5.28.
type AuthPreflight struct {
	mu            sync.Mutex
	runner        CommandRunner
	timeout       time.Duration
	cachedBinPath string
	cachedVer     [3]int
	cachedVerOK   bool
	cachedProbed  bool
}

func NewAuthPreflight(runner CommandRunner, timeout ...time.Duration) *AuthPreflight {
	if runner == nil {
		runner = defaultCommandRunner
	}
	to := DefaultPreflightTimeout
	if len(timeout) > 0 && timeout[0] > 0 {
		to = timeout[0]
	}
	return &AuthPreflight{
		runner:  runner,
		timeout: to,
	}
}

func (p *AuthPreflight) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cachedBinPath = ""
	p.cachedVer = [3]int{}
	p.cachedVerOK = false
	p.cachedProbed = false
}

func (p *AuthPreflight) probeVersion(ctx context.Context, binPath string, env []string) (notInstalled bool, ver [3]int, verOK bool) {
	p.mu.Lock()
	if p.cachedBinPath == binPath && p.cachedProbed {
		v, ok := p.cachedVer, p.cachedVerOK
		p.mu.Unlock()
		return false, v, ok
	}
	p.mu.Unlock()

	subCtx, cancel := withBoundedTimeout(ctx, p.timeout)
	defer cancel()

	stdout, stderr, exitCode, runErr := p.runner(subCtx, binPath, []string{"--version"}, env)
	if errors.Is(runErr, os.ErrNotExist) {
		return true, [3]int{}, false
	}
	// Cache only successful version probes; login state and transient errors may change.
	if runErr != nil || exitCode != 0 {
		return false, [3]int{}, false
	}
	parsedVer, parsedOK := ParseAgyVersion(stdout + "\n" + stderr)
	if parsedOK {
		p.mu.Lock()
		p.cachedBinPath = binPath
		p.cachedVer = parsedVer
		p.cachedVerOK = true
		p.cachedProbed = true
		p.mu.Unlock()
	}
	return false, parsedVer, parsedOK
}

func (p *AuthPreflight) Check(ctx context.Context, binPath string, env []string) (AuthCheckResult, error) {
	notInstalled, ver, verOK := p.probeVersion(ctx, binPath, env)
	if notInstalled {
		return AuthCheckResult{OK: false, Status: "not_installed"}, nil
	}
	if !verOK {
		return AuthCheckResult{OK: false, Status: "error", Reason: "version_unavailable"}, nil
	}
	// Print-mode quota was not a read-only command before CLI 1.1.11.
	if !versionAtLeast(ver, verOK, minPrintQuotaVersion) {
		return AuthCheckResult{OK: false, Status: "unavailable"}, nil
	}
	if !SupportsAgyLoginStatus(ver, verOK) {
		return AuthCheckResult{
			OK:                  true,
			Checked:             false,
			SupportsLoginStatus: false,
			LegacyPrint:         !versionAtLeast(ver, verOK, minStructuredUsageVersion),
		}, nil
	}

	subCtx, cancel := withBoundedTimeout(ctx, p.timeout)
	defer cancel()

	stdout, stderr, exitCode, runErr := p.runner(subCtx, binPath, []string{"login", "--status"}, env)
	if errors.Is(runErr, os.ErrNotExist) {
		return AuthCheckResult{OK: false, Status: "not_installed", SupportsLoginStatus: true}, nil
	}
	if isTimeoutErr(runErr) {
		return AuthCheckResult{
			OK:                  false,
			Status:              "error",
			Reason:              "auth_status_timeout",
			IsTimeout:           true,
			SupportsLoginStatus: true,
		}, nil
	}
	combined := strings.TrimSpace(stdout + "\n" + stderr)
	if runErr == nil && exitCode == 0 && !loginStatusUnauthRE.MatchString(combined) {
		return AuthCheckResult{OK: true, Checked: true, SupportsLoginStatus: true}, nil
	}
	return AuthCheckResult{
		OK:                  false,
		Status:              "auth_required",
		Reason:              "not_logged_in",
		SupportsLoginStatus: true,
	}, nil
}

type Bucket struct {
	ID                string  `json:"id"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remainingFraction"`
	RemainingPct      int     `json:"remainingPct"`
	RemainingPctExact float64 `json:"remainingPctExact"`
	ResetTime         string  `json:"resetTime"`
	ResetAtMs         int64   `json:"resetAtMs"`
	Level             string  `json:"level"`
	Disabled          bool    `json:"disabled"`
}

type Pool struct {
	FiveHour *Bucket `json:"fiveHour,omitempty"`
	Weekly   *Bucket `json:"weekly,omitempty"`
}

type Snapshot struct {
	Available  bool   `json:"available"`
	Status     string `json:"status"`
	ManualOnly bool   `json:"manualOnly"`
	Refreshing bool   `json:"refreshing"`
	FetchedAt  int64  `json:"fetchedAt"`
	Stale      bool   `json:"stale"`
	Error      string `json:"error,omitempty"`
	Gemini     *Pool  `json:"gemini,omitempty"`
	ThirdParty *Pool  `json:"thirdParty,omitempty"`
}

type PersistedCache struct {
	FetchedAt  int64 `json:"fetchedAt"`
	Gemini     *Pool `json:"gemini,omitempty"`
	ThirdParty *Pool `json:"thirdParty,omitempty"`
}

type CacheStore interface {
	Load(ctx context.Context) (*PersistedCache, error)
	Save(ctx context.Context, cache PersistedCache) error
	Clear(ctx context.Context) error
}

type CommandRunner func(ctx context.Context, binPath string, args []string, env []string) (stdout string, stderr string, exitCode int, err error)

type Option func(*Fetcher)

func WithRunner(fn CommandRunner) Option {
	return func(f *Fetcher) { f.runner = fn; f.customRunner = fn != nil }
}
func WithAuthCheck(fn AuthCheckFunc) Option { return func(f *Fetcher) { f.authCheck = fn } }
func WithBinaryPath(p string) Option        { return func(f *Fetcher) { f.binPath = p } }
func WithCacheStore(cs CacheStore) Option   { return func(f *Fetcher) { f.cacheStore = cs } }
func WithClock(fn func() time.Time) Option  { return func(f *Fetcher) { f.nowFn = fn } }
func WithEnv(env []string) Option           { return func(f *Fetcher) { f.baseEnv = env } }
func WithEnabled(enabled bool) Option       { return func(f *Fetcher) { f.enabled = enabled } }
func WithAutoCooldown(d time.Duration) Option {
	return func(f *Fetcher) { f.autoCooldown = d }
}
func WithManualCooldown(d time.Duration) Option {
	return func(f *Fetcher) { f.manualCooldown = d }
}
func WithErrorBackoff(d time.Duration) Option {
	return func(f *Fetcher) { f.errorBackoff = d }
}
func WithMaxErrorBackoff(d time.Duration) Option {
	return func(f *Fetcher) { f.maxErrorBackoff = d }
}
func WithUnavailableBackoff(d time.Duration) Option {
	return func(f *Fetcher) { f.unavailableBackoff = d }
}

type Fetcher struct {
	runner             CommandRunner
	customRunner       bool
	authCheck          AuthCheckFunc
	authReset          func()
	binPath            string
	cacheStore         CacheStore
	nowFn              func() time.Time
	baseEnv            []string
	enabled            bool
	autoCooldown       time.Duration
	manualCooldown     time.Duration
	errorBackoff       time.Duration
	maxErrorBackoff    time.Duration
	unavailableBackoff time.Duration
	persistedMaxAge    time.Duration

	mu                  sync.Mutex
	hydrated            bool
	status              string
	fetchedAt           int64
	lastAttemptAt       int64
	lastManualAttemptAt int64
	lastError           string
	stale               bool
	manualOnly          bool
	consecutiveErrors   int
	consecutiveTimeouts int
	gemini              *Pool
	thirdParty          *Pool

	resetGen uint64
	inFlight *fetchCall
}

type fetchCall struct {
	done chan struct{}
	snap Snapshot
	err  error
}

func NewFetcher(opts ...Option) *Fetcher {
	f := &Fetcher{
		nowFn:              time.Now,
		enabled:            true,
		autoCooldown:       DefaultAutoCooldown,
		manualCooldown:     DefaultManualCooldown,
		errorBackoff:       DefaultErrorBackoff,
		maxErrorBackoff:    DefaultMaxErrorBackoff,
		unavailableBackoff: DefaultUnavailableBackoff,
		persistedMaxAge:    DefaultPersistedMaxAge,
		status:             "idle",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(f)
		}
	}
	if f.runner == nil {
		f.runner = defaultCommandRunner
	}
	if f.authCheck == nil && !f.customRunner {
		pf := NewAuthPreflight(f.runner)
		f.authCheck = pf.Check
		f.authReset = pf.Reset
	}
	if f.baseEnv == nil {
		f.baseEnv = os.Environ()
	}
	return f
}

// BuildQuotaEnv returns a copy of baseEnv with AGY_CLI_DISABLE_AUTO_UPDATE=true
// (skips `--bg-updater` Windows console flashes) and CI=true (prevents interactive OAuth prompts).
func BuildQuotaEnv(baseEnv []string) []string {
	out := make([]string, 0, len(baseEnv)+2)
	for _, kv := range baseEnv {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(k, "AGY_CLI_DISABLE_AUTO_UPDATE") || strings.EqualFold(k, "CI") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "AGY_CLI_DISABLE_AUTO_UPDATE=true", "CI=true")
}

func (f *Fetcher) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resetGen++
	if f.authReset != nil {
		f.authReset()
	}
	f.hydrated = false
	f.status = "idle"
	f.fetchedAt = 0
	f.lastAttemptAt = 0
	f.lastManualAttemptAt = 0
	f.lastError = ""
	f.stale = false
	f.manualOnly = false
	f.consecutiveErrors = 0
	f.consecutiveTimeouts = 0
	f.gemini = nil
	f.thirdParty = nil
}

func (f *Fetcher) Snapshot(ctx context.Context) Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hydrateLocked(ctx)
	return f.buildSnapshotLocked()
}

func (f *Fetcher) Fetch(ctx context.Context, refresh bool) (Snapshot, error) {
	f.mu.Lock()
	f.hydrateLocked(ctx)
	if !f.enabled {
		snap := f.buildSnapshotLocked()
		f.mu.Unlock()
		return snap, nil
	}
	if f.inFlight != nil {
		call := f.inFlight
		f.mu.Unlock()
		select {
		case <-call.done:
			return call.snap, call.err
		case <-ctx.Done():
			return Snapshot{}, ctx.Err()
		}
	}

	nowMs := f.nowFn().UnixMilli()
	if refresh {
		canBypass := f.status == "idle"
		if !canBypass && f.lastManualAttemptAt > 0 && nowMs-f.lastManualAttemptAt < f.manualCooldown.Milliseconds() {
			snap := f.buildSnapshotLocked()
			f.mu.Unlock()
			return snap, nil
		}
		f.lastManualAttemptAt = nowMs
	} else {
		if f.isAutoProbeLatchedLocked() {
			snap := f.buildSnapshotLocked()
			f.mu.Unlock()
			return snap, nil
		}
		resetCrossed := hasResetBoundaryCrossed(f.gemini, f.fetchedAt, f.lastAttemptAt, nowMs)
		if !resetCrossed {
			gap := f.requiredGapLocked()
			refTs := f.lastAttemptAt
			if f.fetchedAt > refTs {
				refTs = f.fetchedAt
			}
			if refTs > 0 && nowMs-refTs < gap {
				snap := f.buildSnapshotLocked()
				f.mu.Unlock()
				return snap, nil
			}
		}
	}

	call := &fetchCall{done: make(chan struct{})}
	f.inFlight = call
	gen := f.resetGen
	f.mu.Unlock()

	snap, err := f.executeOnce(ctx, refresh, gen)

	f.mu.Lock()
	if f.inFlight == call {
		f.inFlight = nil
	}
	snap = f.buildSnapshotLocked()
	call.snap = snap
	call.err = err
	close(call.done)
	f.mu.Unlock()

	return snap, err
}

func (f *Fetcher) isAutoProbeLatchedLocked() bool {
	return f.manualOnly
}

func (f *Fetcher) requiredGapLocked() int64 {
	switch f.status {
	case "not_installed", "unavailable":
		return f.unavailableBackoff.Milliseconds()
	case "error":
		errExp := f.consecutiveErrors - 1
		if errExp < 0 {
			errExp = 0
		} else if errExp > 5 {
			errExp = 5
		}
		gap := f.errorBackoff.Milliseconds() << errExp
		if f.consecutiveTimeouts >= 2 {
			timeoutFloor := f.errorBackoff.Milliseconds() * 8
			if unavailMs := f.unavailableBackoff.Milliseconds(); unavailMs > timeoutFloor {
				timeoutFloor = unavailMs
			}
			if timeoutFloor > gap {
				gap = timeoutFloor
			}
		}
		capMs := f.maxErrorBackoff.Milliseconds()
		if errCap := f.errorBackoff.Milliseconds() * 16; errCap > capMs {
			capMs = errCap
		}
		if unavailMs := f.unavailableBackoff.Milliseconds(); unavailMs > capMs {
			capMs = unavailMs
		}
		if capMs > 0 && gap > capMs {
			gap = capMs
		}
		return gap
	default:
		return f.autoCooldown.Milliseconds()
	}
}

func (f *Fetcher) executeOnce(ctx context.Context, isManual bool, gen uint64) (Snapshot, error) {
	f.mu.Lock()
	if f.resetGen != gen {
		snap := f.buildSnapshotLocked()
		f.mu.Unlock()
		return snap, nil
	}
	f.lastAttemptAt = f.nowFn().UnixMilli()
	binPath := f.binPath
	if binPath == "" {
		binPath = ResolveAgyBinary(f.baseEnv)
	}
	env := BuildQuotaEnv(f.baseEnv)
	authCheck := f.authCheck
	f.mu.Unlock()

	if binPath == "" {
		f.mu.Lock()
		if f.resetGen != gen {
			snap := f.buildSnapshotLocked()
			f.mu.Unlock()
			return snap, nil
		}
		f.manualOnly = false
		f.status = "not_installed"
		f.lastError = ""
		f.consecutiveErrors = 0
		f.consecutiveTimeouts = 0
		f.stale = hasActivePoolBucket(f.gemini)
		snap := f.buildSnapshotLocked()
		f.mu.Unlock()
		return snap, nil
	}

	usageArgs := defaultUsageArgs
	preflightCheckedFalse := false
	if authCheck != nil {
		pre, preErr := authCheck(ctx, binPath, env)
		if preErr != nil {
			pre = AuthCheckResult{OK: false, Status: "error", Reason: "auth_preflight_failed"}
		}
		preflightCheckedFalse = pre.OK && !pre.Checked
		if preflightCheckedFalse {
			f.mu.Lock()
			if f.resetGen != gen {
				snap := f.buildSnapshotLocked()
				f.mu.Unlock()
				return snap, nil
			}
			f.manualOnly = true
			if !isManual {
				f.status = "unavailable"
				f.stale = hasActivePoolBucket(f.gemini)
				snap := f.buildSnapshotLocked()
				f.mu.Unlock()
				return snap, nil
			}
			f.mu.Unlock()
		}
		if isManual && pre.LegacyPrint {
			usageArgs = legacyPrintUsageArgs
		}
		if !pre.OK {
			switch pre.Status {
			case "not_installed":
				f.mu.Lock()
				if f.resetGen != gen {
					snap := f.buildSnapshotLocked()
					f.mu.Unlock()
					return snap, nil
				}
				f.manualOnly = false
				f.status = "not_installed"
				f.lastError = ""
				f.consecutiveErrors = 0
				f.consecutiveTimeouts = 0
				f.stale = hasActivePoolBucket(f.gemini)
				snap := f.buildSnapshotLocked()
				f.mu.Unlock()
				return snap, nil
			case "auth_required", "unavailable":
				f.mu.Lock()
				if f.resetGen != gen {
					snap := f.buildSnapshotLocked()
					f.mu.Unlock()
					return snap, nil
				}
				f.manualOnly = false
				f.status = "unavailable"
				f.lastError = ""
				f.consecutiveErrors = 0
				f.consecutiveTimeouts = 0
				f.gemini = nil
				f.thirdParty = nil
				f.fetchedAt = 0
				f.stale = false
				snap := f.buildSnapshotLocked()
				f.mu.Unlock()
				if f.cacheStore != nil {
					_ = f.cacheStore.Clear(ctx)
				}
				return snap, nil
			default:
				f.mu.Lock()
				if f.resetGen != gen {
					snap := f.buildSnapshotLocked()
					f.mu.Unlock()
					return snap, nil
				}
				f.status = "error"
				f.consecutiveErrors++
				if pre.IsTimeout {
					f.consecutiveTimeouts++
					f.lastError = "timeout"
				} else {
					f.consecutiveTimeouts = 0
					reason := pre.Reason
					if reason == "" {
						reason = "auth_preflight_failed"
					}
					if len(reason) > 100 {
						reason = reason[:100]
					}
					f.lastError = reason
				}
				f.stale = hasActivePoolBucket(f.gemini)
				snap := f.buildSnapshotLocked()
				f.mu.Unlock()
				return snap, nil
			}
		}
	}

	stdout, stderr, exitCode, runErr := f.runner(ctx, binPath, usageArgs, env)
	now := f.nowFn()
	parsed := ParseUsageOutput(stdout, now)

	if parsed.OK {
		f.mu.Lock()
		if f.resetGen != gen {
			snap := f.buildSnapshotLocked()
			f.mu.Unlock()
			return snap, nil
		}
		f.manualOnly = preflightCheckedFalse
		f.status = "ok"
		f.fetchedAt = parsed.FetchedAt
		f.gemini = parsed.Gemini
		f.thirdParty = parsed.ThirdParty
		f.stale = false
		f.lastError = ""
		f.consecutiveErrors = 0
		f.consecutiveTimeouts = 0
		cache := PersistedCache{
			FetchedAt:  f.fetchedAt,
			Gemini:     f.gemini,
			ThirdParty: f.thirdParty,
		}
		snap := f.buildSnapshotLocked()
		f.mu.Unlock()

		if f.cacheStore != nil {
			_ = f.cacheStore.Save(ctx, cache)
		}
		return snap, nil
	}

	isNotFound := errors.Is(runErr, os.ErrNotExist)
	isTimeout := isTimeoutErr(runErr)
	isAuthFailure := parsed.AuthRequired || IsAuthRequiredQuotaError(stdout) || IsAuthRequiredQuotaError(stderr)
	isUnavailable := isAuthFailure || parsed.Status == "unavailable" || exitCode == 2 || IsUnavailableQuotaError(stdout) || IsUnavailableQuotaError(stderr)

	f.mu.Lock()
	if f.resetGen != gen {
		snap := f.buildSnapshotLocked()
		f.mu.Unlock()
		return snap, nil
	}
	switch {
	case isNotFound:
		f.manualOnly = false
		f.status = "not_installed"
		f.lastError = ""
		f.consecutiveErrors = 0
		f.consecutiveTimeouts = 0
		f.stale = hasActivePoolBucket(f.gemini)
	case isUnavailable:
		f.status = "unavailable"
		f.lastError = ""
		// A failed sign-in during usage requires an explicit retry, even on modern CLIs.
		if isAuthFailure {
			f.manualOnly = true
		}
		f.consecutiveErrors = 0
		f.consecutiveTimeouts = 0
		f.gemini = nil
		f.thirdParty = nil
		f.fetchedAt = 0
		f.stale = false
	default:
		f.status = "error"
		f.consecutiveErrors++
		if isTimeout {
			f.consecutiveTimeouts++
			f.lastError = "timeout"
		} else {
			f.consecutiveTimeouts = 0
			if parsed.Error != "" {
				f.lastError = parsed.Error
			} else if parsed.Reason != "" {
				f.lastError = parsed.Reason
			} else if runErr != nil {
				f.lastError = runErr.Error()
			} else {
				f.lastError = "fetch_failed"
			}
			if len(f.lastError) > 100 {
				f.lastError = f.lastError[:100]
			}
		}
		f.stale = hasActivePoolBucket(f.gemini)
	}
	snap := f.buildSnapshotLocked()
	f.mu.Unlock()

	if isUnavailable && f.cacheStore != nil {
		_ = f.cacheStore.Clear(ctx)
	}
	return snap, nil
}

func (f *Fetcher) hydrateLocked(ctx context.Context) {
	if f.hydrated {
		return
	}
	f.hydrated = true
	if f.cacheStore == nil {
		return
	}
	cached, err := f.cacheStore.Load(ctx)
	if err != nil || cached == nil {
		return
	}
	nowMs := f.nowFn().UnixMilli()
	if cached.FetchedAt <= 0 || nowMs-cached.FetchedAt > f.persistedMaxAge.Milliseconds() {
		return
	}
	if !hasActivePoolBucket(cached.Gemini) {
		return
	}
	f.status = "ok"
	f.fetchedAt = cached.FetchedAt
	f.gemini = cached.Gemini
	f.thirdParty = cached.ThirdParty
	f.stale = false
	f.lastError = ""
}

func (f *Fetcher) buildSnapshotLocked() Snapshot {
	if !f.enabled {
		return Snapshot{Status: "disabled"}
	}
	avail := hasActivePoolBucket(f.gemini)
	status := f.status
	if avail {
		if f.stale {
			status = "stale"
		} else {
			status = "ok"
		}
	}
	var gem, tp *Pool
	if avail {
		gem = f.gemini
		tp = f.thirdParty
	}
	return Snapshot{
		Available:  avail,
		Status:     status,
		ManualOnly: f.manualOnly,
		Refreshing: f.inFlight != nil,
		FetchedAt:  f.fetchedAt,
		Stale:      avail && f.stale,
		Error:      f.lastError,
		Gemini:     gem,
		ThirdParty: tp,
	}
}

type ParseResult struct {
	OK           bool
	Status       string
	Reason       string
	AuthRequired bool
	Error        string
	FetchedAt    int64
	Gemini       *Pool
	ThirdParty   *Pool
}

type rawBucket struct {
	ID                string   `json:"id"`
	Window            string   `json:"window"`
	RemainingFraction *float64 `json:"remaining_fraction"`
	RemainingFracCam  *float64 `json:"remainingFraction"`
	ResetTime         string   `json:"reset_time"`
	ResetTimeCam      string   `json:"resetTime"`
	Disabled          bool     `json:"disabled"`
}

type rawGroup struct {
	Name    string      `json:"name"`
	Buckets []rawBucket `json:"buckets"`
}

type rawUsageEnvelope struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Command *struct {
		Data *struct {
			Groups []rawGroup `json:"groups"`
		} `json:"data"`
	} `json:"command"`
	Data *struct {
		Groups []rawGroup `json:"groups"`
	} `json:"data"`
}

func ParseUsageOutput(rawStdout string, now time.Time) ParseResult {
	text := strings.TrimSpace(rawStdout)
	if text == "" {
		return ParseResult{Status: "error", Reason: "empty_output"}
	}

	var env rawUsageEnvelope
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		first := strings.IndexByte(text, '{')
		last := strings.LastIndexByte(text, '}')
		if first < 0 || last <= first {
			return classifyPlainTextUsageError(text)
		}
		if err2 := json.Unmarshal([]byte(text[first:last+1]), &env); err2 != nil {
			return classifyPlainTextUsageError(text)
		}
	}

	if env.Status != "" && env.Status != "SUCCESS" {
		errText := strings.TrimSpace(env.Error)
		if len(errText) > 120 {
			errText = errText[:120]
		}
		if IsAuthRequiredQuotaError(env.Error) {
			return ParseResult{Status: "unavailable", Reason: "auth_required", AuthRequired: true, Error: errText}
		}
		if IsUnavailableQuotaError(env.Error) {
			return ParseResult{Status: "unavailable", Reason: "no_account_quota", Error: errText}
		}
		return ParseResult{Status: "error", Reason: "cli_error", Error: errText}
	}

	var groups []rawGroup
	if env.Command != nil && env.Command.Data != nil {
		groups = env.Command.Data.Groups
	} else if env.Data != nil {
		groups = env.Data.Groups
	}
	if len(groups) == 0 {
		return ParseResult{Status: "unavailable", Reason: "no_quota_groups"}
	}

	gemini, thirdParty := extractPoolBuckets(groups)
	if !hasActivePoolBucket(gemini) {
		return ParseResult{Status: "unavailable", Reason: "no_gemini_quota"}
	}
	return ParseResult{
		OK:         true,
		Status:     "ok",
		FetchedAt:  now.UnixMilli(),
		Gemini:     gemini,
		ThirdParty: thirdParty,
	}
}

func extractPoolBuckets(groups []rawGroup) (*Pool, *Pool) {
	var gem, tp Pool
	for _, g := range groups {
		for _, rb := range g.Buckets {
			b := normalizeBucket(rb)
			if b == nil {
				continue
			}
			idLower := strings.ToLower(b.ID)
			winLower := strings.ToLower(b.Window)
			is5h := strings.HasSuffix(idLower, "-5h") || winLower == "5h" || winLower == "five_hour"
			isWeekly := strings.HasSuffix(idLower, "-weekly") || winLower == "weekly" || winLower == "week"
			if !is5h && !isWeekly {
				continue
			}
			isGem := strings.HasPrefix(idLower, "gemini-") || isGeminiGroup(g.Name)
			is3p := !isGem && (strings.HasPrefix(idLower, "3p-") || isThirdPartyGroup(g.Name))
			if isGem {
				if is5h && gem.FiveHour == nil {
					gem.FiveHour = b
				}
				if isWeekly && gem.Weekly == nil {
					gem.Weekly = b
				}
			} else if is3p {
				if is5h && tp.FiveHour == nil {
					tp.FiveHour = b
				}
				if isWeekly && tp.Weekly == nil {
					tp.Weekly = b
				}
			}
		}
	}
	var gemOut, tpOut *Pool
	if gem.FiveHour != nil || gem.Weekly != nil {
		gemOut = &gem
	}
	if tp.FiveHour != nil || tp.Weekly != nil {
		tpOut = &tp
	}
	return gemOut, tpOut
}

func normalizeBucket(rb rawBucket) *Bucket {
	var fracPtr *float64
	if rb.RemainingFraction != nil {
		fracPtr = rb.RemainingFraction
	} else if rb.RemainingFracCam != nil {
		fracPtr = rb.RemainingFracCam
	}
	if fracPtr == nil || math.IsNaN(*fracPtr) || math.IsInf(*fracPtr, 0) {
		return nil
	}
	frac := math.Max(0, math.Min(1, *fracPtr))
	pctExact := math.Round(frac*1000) / 10
	pct := int(math.Max(0, math.Min(100, math.Round(frac*100))))

	rawReset := strings.TrimSpace(rb.ResetTime)
	if rawReset == "" {
		rawReset = strings.TrimSpace(rb.ResetTimeCam)
	}
	var resetAtMs int64
	var resetTime string
	if rawReset != "" {
		if t, err := time.Parse(time.RFC3339, rawReset); err == nil {
			ms := t.UnixMilli()
			if ms > epochResetFloorMs {
				resetAtMs = ms
				resetTime = t.UTC().Format(time.RFC3339Nano)
			}
		}
	}

	level := "ok"
	if pct <= 5 {
		level = "critical"
	} else if pct <= 20 {
		level = "warn"
	}

	return &Bucket{
		ID:                strings.TrimSpace(rb.ID),
		Window:            strings.TrimSpace(rb.Window),
		RemainingFraction: math.Round(frac*10000) / 10000,
		RemainingPct:      pct,
		RemainingPctExact: pctExact,
		ResetTime:         resetTime,
		ResetAtMs:         resetAtMs,
		Level:             level,
		Disabled:          rb.Disabled,
	}
}

func hasActivePoolBucket(p *Pool) bool {
	if p == nil {
		return false
	}
	return (p.FiveHour != nil && !p.FiveHour.Disabled) || (p.Weekly != nil && !p.Weekly.Disabled)
}

func hasResetBoundaryCrossed(gemini *Pool, fetchedAt, lastAttemptAt, nowMs int64) bool {
	if gemini == nil || fetchedAt <= 0 {
		return false
	}
	for _, b := range []*Bucket{gemini.FiveHour, gemini.Weekly} {
		if b == nil || b.Disabled {
			continue
		}
		if b.ResetAtMs > 0 && nowMs >= b.ResetAtMs && fetchedAt < b.ResetAtMs && lastAttemptAt < b.ResetAtMs {
			return true
		}
	}
	return false
}

var (
	geminiGroupRE = lazyre.New(`(?i)\bgemini\b`)
	thirdPartyRE  = lazyre.New(`(?i)\b(?:claude|gpt|3p|third[- ]?party|partner)\b`)
)

func isGeminiGroup(name string) bool     { return geminiGroupRE.MatchString(name) }
func isThirdPartyGroup(name string) bool { return thirdPartyRE.MatchString(name) }

func ResolveAgyBinary(env []string) string {
	var pathVal string
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if k == "AGY_DART_AGY_BIN" && strings.TrimSpace(v) != "" {
			if isUsableFile(strings.TrimSpace(v)) {
				return strings.TrimSpace(v)
			}
			return ""
		}
		if strings.EqualFold(k, "PATH") && pathVal == "" {
			pathVal = v
		}
	}
	exeName := "agy"
	if runtime.GOOS == "windows" {
		exeName = "agy.exe"
	}
	for _, dir := range filepath.SplitList(pathVal) {
		cand := filepath.Join(strings.Trim(dir, `"`), exeName)
		if isUsableFile(cand) {
			return cand
		}
	}
	return ""
}

func isUsableFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func classifyPlainTextUsageError(text string) ParseResult {
	errText := text
	if len(errText) > 120 {
		errText = errText[:120]
	}
	if IsAuthRequiredQuotaError(text) {
		return ParseResult{Status: "unavailable", Reason: "auth_required", AuthRequired: true, Error: errText}
	}
	if IsUnavailableQuotaError(text) {
		return ParseResult{Status: "unavailable", Reason: "no_account_quota", Error: errText}
	}
	return ParseResult{Status: "error", Reason: "invalid_json"}
}

func withBoundedTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return ctx, func() {}
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= d {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

func isTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "etimedout") || strings.Contains(low, "timed out")
}

func defaultCommandRunner(ctx context.Context, binPath string, args []string, env []string) (string, string, int, error) {
	timeout := DefaultTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if rem := time.Until(deadline); rem > 0 && rem < timeout {
			timeout = rem
		}
	}
	res, err := proc.Run(ctx, proc.Spec{
		Path:           binPath,
		Args:           args,
		Env:            env,
		Timeout:        timeout,
		DrainAfterExit: 150 * time.Millisecond,
		Capture:        proc.Capture{HeadMax: DefaultMaxBufferBytes, TailMax: 4 << 10},
	})
	return res.Stdout.String(), res.Stderr.String(), res.ExitCode, err
}
