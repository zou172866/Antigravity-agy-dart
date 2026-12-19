package quota

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/proc"
)

const (
	DefaultAutoCooldown       = 3 * time.Minute
	DefaultManualCooldown     = 8 * time.Second
	DefaultErrorBackoff       = 60 * time.Second
	DefaultUnavailableBackoff = 5 * time.Minute
	DefaultTimeout            = 15 * time.Second
	DefaultMaxBufferBytes     = 64 * 1024
	DefaultPersistedMaxAge    = 24 * time.Hour

	epochResetFloorMs = int64(86_400_000)
)

var unavailableErrRE = regexp.MustCompile(`(?i)api[_ -]?key|enterprise|no account quota|authentication required|not logged in|eligibility check failed|not eligible|account ineligible|not currently available in your location`)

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

func WithRunner(fn CommandRunner) Option   { return func(f *Fetcher) { f.runner = fn } }
func WithBinaryPath(p string) Option       { return func(f *Fetcher) { f.binPath = p } }
func WithCacheStore(cs CacheStore) Option  { return func(f *Fetcher) { f.cacheStore = cs } }
func WithClock(fn func() time.Time) Option { return func(f *Fetcher) { f.nowFn = fn } }
func WithEnv(env []string) Option          { return func(f *Fetcher) { f.baseEnv = env } }
func WithEnabled(enabled bool) Option      { return func(f *Fetcher) { f.enabled = enabled } }
func WithAutoCooldown(d time.Duration) Option {
	return func(f *Fetcher) { f.autoCooldown = d }
}
func WithManualCooldown(d time.Duration) Option {
	return func(f *Fetcher) { f.manualCooldown = d }
}

type Fetcher struct {
	runner             CommandRunner
	binPath            string
	cacheStore         CacheStore
	nowFn              func() time.Time
	baseEnv            []string
	enabled            bool
	autoCooldown       time.Duration
	manualCooldown     time.Duration
	errorBackoff       time.Duration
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
	gemini              *Pool
	thirdParty          *Pool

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
	if f.baseEnv == nil {
		f.baseEnv = os.Environ()
	}
	return f
}

// BuildQuotaEnv returns a copy of baseEnv with AGY_CLI_DISABLE_AUTO_UPDATE=true
// to prevent `agy.exe` from spawning `--bg-updater` (which flashes a Windows console).
func BuildQuotaEnv(baseEnv []string) []string {
	out := make([]string, 0, len(baseEnv)+1)
	for _, kv := range baseEnv {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(k, "AGY_CLI_DISABLE_AUTO_UPDATE") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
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
		canBypass := f.status == "idle" || f.status == "error"
		if !canBypass && f.lastManualAttemptAt > 0 && nowMs-f.lastManualAttemptAt < f.manualCooldown.Milliseconds() {
			snap := f.buildSnapshotLocked()
			f.mu.Unlock()
			return snap, nil
		}
		f.lastManualAttemptAt = nowMs
	} else {
		resetCrossed := hasResetBoundaryCrossed(f.gemini, f.fetchedAt, nowMs)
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
	f.mu.Unlock()

	snap, err := f.executeOnce(ctx)

	f.mu.Lock()
	call.snap = snap
	call.err = err
	close(call.done)
	f.inFlight = nil
	f.mu.Unlock()

	return snap, err
}

func (f *Fetcher) requiredGapLocked() int64 {
	switch f.status {
	case "not_installed", "unavailable":
		return f.unavailableBackoff.Milliseconds()
	case "error":
		return f.errorBackoff.Milliseconds()
	default:
		return f.autoCooldown.Milliseconds()
	}
}

func (f *Fetcher) executeOnce(ctx context.Context) (Snapshot, error) {
	f.mu.Lock()
	f.lastAttemptAt = f.nowFn().UnixMilli()
	binPath := f.binPath
	if binPath == "" {
		binPath = ResolveAgyBinary(f.baseEnv)
	}
	env := BuildQuotaEnv(f.baseEnv)
	f.mu.Unlock()

	if binPath == "" {
		f.mu.Lock()
		f.status = "not_installed"
		f.lastError = ""
		f.stale = hasActivePoolBucket(f.gemini)
		snap := f.buildSnapshotLocked()
		f.mu.Unlock()
		return snap, nil
	}

	stdout, stderr, exitCode, runErr := f.runner(ctx, binPath, []string{"-p", "/usage", "--output-format", "json"}, env)
	now := f.nowFn()
	parsed := ParseUsageOutput(stdout, now)

	if parsed.OK {
		f.mu.Lock()
		f.status = "ok"
		f.fetchedAt = parsed.FetchedAt
		f.gemini = parsed.Gemini
		f.thirdParty = parsed.ThirdParty
		f.stale = false
		f.lastError = ""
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
	isUnavailable := parsed.Status == "unavailable" || exitCode == 2 || unavailableErrRE.MatchString(stderr)

	f.mu.Lock()
	switch {
	case isNotFound:
		f.status = "not_installed"
		f.lastError = ""
		f.stale = hasActivePoolBucket(f.gemini)
	case isUnavailable:
		f.status = "unavailable"
		f.lastError = ""
		f.gemini = nil
		f.thirdParty = nil
		f.fetchedAt = 0
		f.stale = false
	default:
		f.status = "error"
		if parsed.Error != "" {
			f.lastError = parsed.Error
		} else if runErr != nil {
			f.lastError = runErr.Error()
		} else {
			f.lastError = parsed.Reason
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
		Refreshing: f.inFlight != nil,
		FetchedAt:  f.fetchedAt,
		Stale:      avail && f.stale,
		Error:      f.lastError,
		Gemini:     gem,
		ThirdParty: tp,
	}
}

type ParseResult struct {
	OK         bool
	Status     string
	Reason     string
	Error      string
	FetchedAt  int64
	Gemini     *Pool
	ThirdParty *Pool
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
			return ParseResult{Status: "error", Reason: "invalid_json"}
		}
		if err2 := json.Unmarshal([]byte(text[first:last+1]), &env); err2 != nil {
			return ParseResult{Status: "error", Reason: "invalid_json"}
		}
	}

	if env.Status != "" && env.Status != "SUCCESS" {
		errText := strings.TrimSpace(env.Error)
		if len(errText) > 120 {
			errText = errText[:120]
		}
		if unavailableErrRE.MatchString(env.Error) {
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

func hasResetBoundaryCrossed(gemini *Pool, fetchedAt, nowMs int64) bool {
	if gemini == nil || fetchedAt <= 0 {
		return false
	}
	for _, b := range []*Bucket{gemini.FiveHour, gemini.Weekly} {
		if b == nil || b.Disabled {
			continue
		}
		if b.ResetAtMs > 0 && nowMs >= b.ResetAtMs && fetchedAt < b.ResetAtMs {
			return true
		}
	}
	return false
}

var (
	geminiGroupRE = regexp.MustCompile(`(?i)\bgemini\b`)
	thirdPartyRE  = regexp.MustCompile(`(?i)\b(?:claude|gpt|3p|third[- ]?party|partner)\b`)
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

func defaultCommandRunner(ctx context.Context, binPath string, args []string, env []string) (string, string, int, error) {
	res, err := proc.Run(ctx, proc.Spec{
		Path:    binPath,
		Args:    args,
		Env:     env,
		Timeout: DefaultTimeout,
		Capture: proc.Capture{HeadMax: DefaultMaxBufferBytes, TailMax: 4 << 10},
	})
	return res.Stdout.String(), res.Stderr.String(), res.ExitCode, err
}
