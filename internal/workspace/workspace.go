package workspace

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

const (
	defaultRootsTimeout  = 2500 * time.Millisecond
	installedPluginProbe = 400 * time.Millisecond
	minRootsTimeout      = 50 * time.Millisecond
	maxRootsTimeout      = 15000 * time.Millisecond
	rootsRetryBackoff    = 30 * time.Second
)

type RootsLister interface {
	ListRoots(ctx context.Context) ([]string, error)
}

type rootsEpochProvider interface {
	RootsEpoch() uint64
}

type rootsSupportProvider interface {
	SupportsRoots() bool
}

type initRootsProvider interface {
	InitRoots() []string
}

// ResolveOptions configures workspace resolution with optional call metadata and confirmation requirements.
type ResolveOptions struct {
	CwdArg               string
	Roots                RootsLister
	ConversationID       string
	RootConversationID   string
	ParentConversationID string
	SessionID            string
	RequireConfirmed     bool
}

// ResolveResult describes the resolved workspace root and its confirmation state.
type ResolveResult struct {
	Root          pathutil.ConfirmedRoot
	Confirmed     bool
	Located       bool
	AmbiguousDirs []string
	InsidePlugin  bool
	pluginDir     pathutil.Abs
}

type Resolver struct {
	cfg              *config.Provider
	env              config.Env
	existingStore    func() (*store.DB, error)
	extraPluginRoots []pathutil.Abs
	nowFn            func() int64

	mu                sync.Mutex
	cachedRoot        pathutil.ConfirmedRoot
	hasCached         bool
	lastRootsEpoch    uint64
	rootsInvalidated  bool
	rootsUnsupported  bool
	rootsTimeoutCount int
	rootsRetryAfter   time.Time
	lastRootsFailure  string
}

func NewResolver(cfg *config.Provider, env config.Env) *Resolver {
	if env == nil {
		env = config.OSEnv()
	}
	return &Resolver{cfg: cfg, env: env}
}

// SetExistingStore configures an existing-DB-only store opener for session/active workspace fallback.
// Callers must pass an opener using store.MustExist so workspace resolution preserves the 0-SQLite fast path.
func (r *Resolver) SetExistingStore(fn func() (*store.DB, error)) {
	r.mu.Lock()
	r.existingStore = fn
	r.mu.Unlock()
}

// SetExtraPluginRoots registers additional plugin root directories treated as protected plugin paths.
func (r *Resolver) SetExtraPluginRoots(roots ...pathutil.Abs) {
	r.mu.Lock()
	r.extraPluginRoots = append([]pathutil.Abs(nil), roots...)
	r.mu.Unlock()
}

func (r *Resolver) Invalidate() {
	r.mu.Lock()
	r.cachedRoot = pathutil.ConfirmedRoot{}
	r.hasCached = false
	r.rootsInvalidated = false
	r.rootsUnsupported = false
	r.rootsTimeoutCount = 0
	r.rootsRetryAfter = time.Time{}
	r.lastRootsFailure = ""
	r.mu.Unlock()
}

// Root resolves the active workspace root in precedence order:
// explicit cwdArg -> ANTIGRAVITY_WORKSPACE_ROOT -> initialize roots (until roots/list_changed) ->
// client roots/list -> SQLite session workspace -> VSCODE_CWD -> config.DefaultCwd ->
// SQLite unique active workspace (inside plugin) -> process cwd (unconfirmed).
func (r *Resolver) Root(ctx context.Context, cwdArg string, rl RootsLister) (pathutil.ConfirmedRoot, bool, error) {
	res, err := r.resolveRaw(ctx, ResolveOptions{CwdArg: cwdArg, Roots: rl})
	if err != nil {
		return pathutil.ConfirmedRoot{}, false, err
	}
	return res.Root, res.Confirmed, nil
}

// Resolve resolves the active workspace root and enforces fail-fast guards for ambiguous workspaces,
// unconfirmed plugin-directory fallbacks, and unconfirmed write requirements.
func (r *Resolver) Resolve(ctx context.Context, opts ResolveOptions) (ResolveResult, error) {
	res, err := r.resolveRaw(ctx, opts)
	if err != nil {
		return res, err
	}
	if !res.Confirmed && res.InsidePlugin {
		errDir := res.Root.Real()
		if res.pluginDir != "" {
			errDir = res.pluginDir
		}
		return res, fmt.Errorf(
			"Workspace root could not be determined (server cwd is inside plugin directory '%s'). Pass the active workspace absolute path in 'cwd'.",
			errDir,
		)
	}
	if opts.RequireConfirmed && !res.Confirmed {
		return res, fmt.Errorf(
			"workspace root could not be confirmed for write operation (unconfirmed fallback '%s'). Pass the active workspace absolute path in 'cwd'.",
			res.Root.Real(),
		)
	}
	return res, nil
}

func isNilRootsLister(rl RootsLister) bool {
	if rl == nil {
		return true
	}
	v := reflect.ValueOf(rl)
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan:
		return v.IsNil()
	default:
		return false
	}
}

func (r *Resolver) nowTime(nowFn func() int64) time.Time {
	if nowFn != nil {
		return time.UnixMilli(nowFn())
	}
	return time.Now()
}

func (r *Resolver) resolveRaw(ctx context.Context, opts ResolveOptions) (ResolveResult, error) {
	home := r.env.Home()
	procCwd := r.env.Cwd()
	if procCwd == "" {
		procCwd, _ = os.Getwd()
	}

	r.mu.Lock()
	extraPlugin := append([]pathutil.Abs(nil), r.extraPluginRoots...)
	storeFn := r.existingStore
	nowFn := r.nowFn
	r.mu.Unlock()

	if trimmed := strings.TrimSpace(opts.CwdArg); trimmed != "" {
		expanded := parseRootURIOrPath(trimmed, home)
		if expanded == "" {
			expanded = pathutil.ExpandHome(trimmed, home)
		}
		if filepath.IsAbs(expanded) {
			cr, err := pathutil.ConfirmRoot(expanded)
			if err != nil {
				return ResolveResult{}, err
			}
			inside := pathutil.InsideInstalledPlugin(cr.Real(), extraPlugin...)
			var pDir pathutil.Abs
			if inside {
				pDir = cr.Real()
			}
			return ResolveResult{Root: cr, Confirmed: true, Located: true, InsidePlugin: inside, pluginDir: pDir}, nil
		}
		baseRes, err := r.resolveBase(ctx, opts, home, procCwd, extraPlugin, storeFn, nowFn)
		if err != nil {
			return baseRes, err
		}
		joined := filepath.Join(string(baseRes.Root.Logical()), expanded)
		if !baseRes.Confirmed && (baseRes.InsidePlugin || pathutil.InsideInstalledPlugin(pathutil.Abs(joined), extraPlugin...)) {
			if !baseRes.InsidePlugin {
				baseRes.InsidePlugin = true
				baseRes.pluginDir = pathutil.Abs(joined)
			}
			return baseRes, nil
		}
		cr, err := pathutil.ConfirmRoot(joined)
		if err != nil {
			return ResolveResult{}, err
		}
		crInside := pathutil.InsideInstalledPlugin(cr.Real(), extraPlugin...)
		inside := baseRes.InsidePlugin || crInside
		var pDir pathutil.Abs
		if crInside {
			pDir = cr.Real()
		} else if baseRes.InsidePlugin {
			pDir = baseRes.Root.Real()
		}
		return ResolveResult{
			Root:         cr,
			Confirmed:    baseRes.Confirmed,
			Located:      baseRes.Located,
			InsidePlugin: inside,
			pluginDir:    pDir,
		}, nil
	}

	return r.resolveBase(ctx, opts, home, procCwd, extraPlugin, storeFn, nowFn)
}

func (r *Resolver) resolveBase(
	ctx context.Context,
	opts ResolveOptions,
	home, procCwd string,
	extraPlugin []pathutil.Abs,
	storeFn func() (*store.DB, error),
	nowFn func() int64,
) (ResolveResult, error) {
	if agyWs, ok := r.env.Lookup("ANTIGRAVITY_WORKSPACE_ROOT"); ok && strings.TrimSpace(agyWs) != "" {
		if cr, err := r.confirmNonPluginDir(agyWs, home, extraPlugin); err == nil {
			return ResolveResult{Root: cr, Confirmed: true, Located: true}, nil
		}
	}

	rl := opts.Roots
	if isNilRootsLister(rl) {
		rl = nil
	}

	var ep rootsEpochProvider
	var hasEpoch bool
	var curEpoch uint64
	if rl != nil {
		if p, ok := rl.(rootsEpochProvider); ok {
			ep = p
			hasEpoch = true
			curEpoch = p.RootsEpoch()
		}
	}

	r.mu.Lock()
	if hasEpoch && curEpoch != r.lastRootsEpoch {
		r.resetRootsStateLocked(curEpoch)
	}
	hasCached := r.hasCached
	cached := r.cachedRoot
	rootsInvalidated := r.rootsInvalidated
	rootsUnsupported := r.rootsUnsupported
	retryAfter := r.rootsRetryAfter
	r.mu.Unlock()

	if hasCached {
		return ResolveResult{Root: cached, Confirmed: true, Located: true}, nil
	}

	procInsidePlugin := false
	if procCwd != "" {
		if absCwd, err := pathutil.Resolve("", procCwd); err == nil {
			procInsidePlugin = pathutil.InsideInstalledPlugin(absCwd, extraPlugin...)
		}
		if !procInsidePlugin {
			if cr, err := pathutil.ConfirmRoot(procCwd); err == nil {
				procInsidePlugin = pathutil.InsideInstalledPlugin(cr.Real(), extraPlugin...)
			}
		}
	}

	explicitSupportsRoots := false
	if rl != nil {
		if sp, ok := rl.(rootsSupportProvider); ok && sp.SupportsRoots() {
			explicitSupportsRoots = true
		}
	}

	if !rootsInvalidated && rl != nil {
		if ip, ok := rl.(initRootsProvider); ok {
			valid := collectValidRoots(ip.InitRoots(), home, extraPlugin)
			if len(valid) == 1 {
				return ResolveResult{Root: valid[0], Confirmed: true, Located: true}, nil
			}
			if len(valid) > 1 {
				return ambiguousRootsResult(valid, procInsidePlugin)
			}
		}
	}

	now := r.nowTime(nowFn)
	var rootsChangedInFlight bool
	var probeFailureReason string
	if rl != nil && !rootsUnsupported && (rootsInvalidated || retryAfter.IsZero() || !now.Before(retryAfter)) {
		for attempt := 0; attempt < 2; attempt++ {
			var attemptEpoch uint64
			if hasEpoch {
				attemptEpoch = ep.RootsEpoch()
			}
			shortProbe := procInsidePlugin && !explicitSupportsRoots && !rootsInvalidated
			timeout := r.rootsTimeout(shortProbe)
			probeCtx, cancel := context.WithTimeout(ctx, timeout)
			rawRoots, err := rl.ListRoots(probeCtx)
			timedOut := errors.Is(probeCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
			cancel()

			if hasEpoch {
				newEpoch := ep.RootsEpoch()
				if newEpoch != attemptEpoch {
					r.mu.Lock()
					r.resetRootsStateLocked(newEpoch)
					r.mu.Unlock()
					rootsInvalidated = true
					explicitSupportsRoots = true
					if attempt == 0 && ctx.Err() == nil {
						continue
					}
					rootsChangedInFlight = true
					probeFailureReason = "roots_changed"
					break
				}
			}

			if err == nil {
				valid := collectValidRoots(rawRoots, home, extraPlugin)
				if len(valid) == 1 {
					r.mu.Lock()
					if hasEpoch && (ep.RootsEpoch() != attemptEpoch || r.lastRootsEpoch != attemptEpoch) {
						latestEpoch := ep.RootsEpoch()
						if latestEpoch == attemptEpoch {
							latestEpoch = r.lastRootsEpoch
						}
						r.resetRootsStateLocked(latestEpoch)
						r.mu.Unlock()
						rootsInvalidated = true
						explicitSupportsRoots = true
						if attempt == 0 && ctx.Err() == nil {
							continue
						}
						rootsChangedInFlight = true
						probeFailureReason = "roots_changed"
						break
					}
					r.cachedRoot = valid[0]
					r.hasCached = true
					r.rootsInvalidated = false
					r.rootsUnsupported = false
					r.rootsTimeoutCount = 0
					r.rootsRetryAfter = time.Time{}
					r.lastRootsFailure = ""
					r.mu.Unlock()
					return ResolveResult{Root: valid[0], Confirmed: true, Located: true}, nil
				}
				if len(valid) > 1 {
					r.mu.Lock()
					r.rootsTimeoutCount = 0
					r.rootsRetryAfter = time.Time{}
					r.lastRootsFailure = "ambiguous_roots"
					r.mu.Unlock()
					return ambiguousRootsResult(valid, procInsidePlugin)
				}
				r.mu.Lock()
				r.rootsTimeoutCount = 0
				r.rootsRetryAfter = time.Time{}
				r.lastRootsFailure = "roots_empty"
				r.mu.Unlock()
				probeFailureReason = "roots_empty"
				break
			}

			if strings.Contains(err.Error(), "-32601") {
				r.mu.Lock()
				r.rootsUnsupported = true
				r.rootsTimeoutCount = 0
				r.rootsRetryAfter = time.Time{}
				r.lastRootsFailure = "roots_error"
				r.mu.Unlock()
				probeFailureReason = "roots_error"
				break
			}
			if ctx.Err() != nil {
				probeFailureReason = "roots_error"
				break
			}
			r.mu.Lock()
			r.rootsTimeoutCount++
			if r.rootsTimeoutCount >= 2 {
				r.rootsRetryAfter = now.Add(rootsRetryBackoff)
			}
			if timedOut || errors.Is(err, context.DeadlineExceeded) {
				probeFailureReason = "roots_timeout"
			} else {
				probeFailureReason = "roots_error"
			}
			r.lastRootsFailure = probeFailureReason
			r.mu.Unlock()
			break
		}
	}

	r.mu.Lock()
	stillInvalidated := r.rootsInvalidated
	lastFailure := r.lastRootsFailure
	r.mu.Unlock()
	if stillInvalidated {
		if probeFailureReason != "" {
			lastFailure = probeFailureReason
		}
		return ResolveResult{InsidePlugin: procInsidePlugin}, rootsInvalidatedError(rootsChangedInFlight, lastFailure)
	}

	if storeFn != nil {
		if sessIDs := r.collectSessionIDs(opts); len(sessIDs) > 0 {
			if db, err := storeFn(); err == nil && db != nil {
				if cr, ok := store.ResolveSessionWorkspace(db.Q, sessIDs, store.SessionWorkspaceOptions{
					ExtraPluginRoots: extraPlugin,
					Home:             home,
				}); ok {
					return ResolveResult{Root: cr, Confirmed: true, Located: true}, nil
				}
			}
		}
	}

	if vsCwd, ok := r.env.Lookup("VSCODE_CWD"); ok && strings.TrimSpace(vsCwd) != "" {
		if cr, err := r.confirmNonPluginDir(vsCwd, home, extraPlugin); err == nil {
			return ResolveResult{Root: cr, Confirmed: true, Located: true}, nil
		}
	}

	if r.cfg != nil {
		snap := r.cfg.Current()
		if strings.TrimSpace(snap.DefaultCwd) != "" {
			if cr, err := r.confirmNonPluginDir(snap.DefaultCwd, home, extraPlugin); err == nil {
				return ResolveResult{Root: cr, Confirmed: true, Located: true}, nil
			}
		}
	}

	if procInsidePlugin && storeFn != nil {
		if db, err := storeFn(); err == nil && db != nil {
			var nowMs int64
			if nowFn != nil {
				nowMs = nowFn()
			}
			activeRes := store.ResolveUniqueActiveWorkspace(db.Q, store.ActiveWorkspaceOptions{
				NowMs:            nowMs,
				ExtraPluginRoots: extraPlugin,
				Home:             home,
			})
			switch activeRes.Status {
			case store.ActiveWorkspaceUnique:
				return ResolveResult{Root: activeRes.Root, Confirmed: true, Located: true}, nil
			case store.ActiveWorkspaceAmbiguous:
				return ResolveResult{AmbiguousDirs: activeRes.Dirs, InsidePlugin: true}, fmt.Errorf(
					"Workspace root could not be determined (%d active workspaces detected; server cwd is inside plugin directory '%s'). Pass the active workspace absolute path in 'cwd'.",
					len(activeRes.Dirs),
					procCwd,
				)
			}
		}
	}

	if procCwd == "" {
		return ResolveResult{}, errors.New("unable to determine process working directory")
	}
	cr, err := pathutil.ConfirmRoot(procCwd)
	if err != nil {
		return ResolveResult{}, err
	}
	inside := procInsidePlugin || pathutil.InsideInstalledPlugin(cr.Real(), extraPlugin...)
	var pDir pathutil.Abs
	if inside {
		pDir = cr.Real()
	}
	return ResolveResult{Root: cr, Confirmed: false, Located: false, InsidePlugin: inside, pluginDir: pDir}, nil
}

func (r *Resolver) resetRootsStateLocked(epoch uint64) {
	r.cachedRoot = pathutil.ConfirmedRoot{}
	r.hasCached = false
	r.rootsInvalidated = true
	r.rootsUnsupported = false
	r.rootsTimeoutCount = 0
	r.rootsRetryAfter = time.Time{}
	r.lastRootsFailure = ""
	r.lastRootsEpoch = epoch
}

func ambiguousRootsResult(valid []pathutil.ConfirmedRoot, insidePlugin bool) (ResolveResult, error) {
	dirs := make([]string, len(valid))
	for i, cr := range valid {
		dirs[i] = string(cr.Logical())
	}
	return ResolveResult{AmbiguousDirs: dirs, InsidePlugin: insidePlugin}, fmt.Errorf(
		"Workspace root could not be determined (%d active workspaces detected). Pass the active workspace absolute path in 'cwd'.",
		len(dirs),
	)
}

func rootsInvalidatedError(rootsChanged bool, reason string) error {
	detail := "workspace root was invalidated and could not be re-confirmed"
	switch {
	case rootsChanged || reason == "roots_changed":
		detail = "workspace roots changed while resolving"
	case reason == "roots_empty":
		detail = "host reported no open workspace roots after roots/list_changed"
	case reason == "roots_timeout":
		detail = "host roots/list timed out after roots/list_changed"
	case reason == "roots_error":
		detail = "host roots/list failed after roots/list_changed"
	}
	return fmt.Errorf(
		"Workspace root could not be determined (%s). Pass the active workspace absolute path in 'cwd'.",
		detail,
	)
}

func (r *Resolver) collectSessionIDs(opts ResolveOptions) []string {
	raw := []string{
		opts.ConversationID,
		opts.SessionID,
		opts.RootConversationID,
		opts.ParentConversationID,
	}
	for _, k := range []string{
		"ANTIGRAVITY_CONVERSATION_ID",
		"ANTIGRAVITY_ROOT_CONVERSATION_ID",
		"ANTIGRAVITY_PARENT_CONVERSATION_ID",
		"CONVERSATION_ID",
	} {
		if v, ok := r.env.Lookup(k); ok && strings.TrimSpace(v) != "" {
			raw = append(raw, v)
		}
	}
	var out []string
	for _, s := range raw {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (r *Resolver) confirmNonPluginDir(raw, home string, extraPlugin []pathutil.Abs) (pathutil.ConfirmedRoot, error) {
	expanded := pathutil.ExpandHome(strings.TrimSpace(raw), home)
	cr, err := pathutil.ConfirmRoot(expanded)
	if err != nil {
		return pathutil.ConfirmedRoot{}, err
	}
	if pathutil.InsideInstalledPlugin(cr.Real(), extraPlugin...) {
		return pathutil.ConfirmedRoot{}, errors.New("path is inside installed plugin directory")
	}
	return cr, nil
}

func (r *Resolver) rootsTimeout(insidePlugin bool) time.Duration {
	if raw, ok := r.env.Lookup("AGY_DART_ROOTS_TIMEOUT_MS"); ok {
		if ms, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
			d := time.Duration(ms) * time.Millisecond
			if d < minRootsTimeout {
				return minRootsTimeout
			}
			if d > maxRootsTimeout {
				return maxRootsTimeout
			}
			return d
		}
	}
	if insidePlugin {
		return installedPluginProbe
	}
	return defaultRootsTimeout
}

func collectValidRoots(raw []string, home string, extraPlugin []pathutil.Abs) []pathutil.ConfirmedRoot {
	seen := make(map[string]bool)
	var out []pathutil.ConfirmedRoot
	for _, item := range raw {
		p := parseRootURIOrPath(item, home)
		if p == "" {
			continue
		}
		cr, err := pathutil.ConfirmRoot(p)
		if err != nil || pathutil.InsideInstalledPlugin(cr.Real(), extraPlugin...) {
			continue
		}
		k := pathutil.Key(cr.Real())
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, cr)
	}
	return out
}

func parseRootURIOrPath(raw, home string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		p := u.Path
		if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && ((p[1] >= 'a' && p[1] <= 'z') || (p[1] >= 'A' && p[1] <= 'Z')) && p[2] == ':' {
			p = p[1:]
		}
		return filepath.FromSlash(p)
	}
	return pathutil.ExpandHome(s, home)
}
