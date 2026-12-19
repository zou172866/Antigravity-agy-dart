package workspace

import (
	"context"
	"errors"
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
)

const (
	defaultRootsTimeout  = 2500 * time.Millisecond
	installedPluginProbe = 400 * time.Millisecond
	minRootsTimeout      = 50 * time.Millisecond
	maxRootsTimeout      = 15000 * time.Millisecond
)

type RootsLister interface {
	ListRoots(ctx context.Context) ([]string, error)
}

type rootsEpochProvider interface {
	RootsEpoch() uint64
}

type Resolver struct {
	cfg *config.Provider
	env config.Env

	mu               sync.Mutex
	cachedRoot       pathutil.ConfirmedRoot
	hasCached        bool
	lastRootsEpoch   uint64
	rootsInvalidated bool
	rootsFailed      bool
}

func NewResolver(cfg *config.Provider, env config.Env) *Resolver {
	if env == nil {
		env = config.OSEnv()
	}
	return &Resolver{cfg: cfg, env: env}
}

func (r *Resolver) Invalidate() {
	r.mu.Lock()
	r.cachedRoot = pathutil.ConfirmedRoot{}
	r.hasCached = false
	r.rootsInvalidated = false
	r.rootsFailed = false
	r.mu.Unlock()
}

func (r *Resolver) resetRootsStateLocked(epoch uint64) {
	r.cachedRoot = pathutil.ConfirmedRoot{}
	r.hasCached = false
	r.rootsInvalidated = true
	r.rootsFailed = false
	r.lastRootsEpoch = epoch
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

func (r *Resolver) Root(ctx context.Context, cwdArg string, rl RootsLister) (pathutil.ConfirmedRoot, bool, error) {
	home := r.env.Home()
	procCwd := r.env.Cwd()
	if procCwd == "" {
		procCwd, _ = os.Getwd()
	}

	if trimmed := strings.TrimSpace(cwdArg); trimmed != "" {
		expanded := pathutil.ExpandHome(trimmed, home)
		if !filepath.IsAbs(expanded) && procCwd != "" {
			expanded = filepath.Join(procCwd, expanded)
		}
		cr, err := pathutil.ConfirmRoot(expanded)
		if err != nil {
			return pathutil.ConfirmedRoot{}, false, err
		}
		return cr, true, nil
	}

	if agyWs, ok := r.env.Lookup("ANTIGRAVITY_WORKSPACE_ROOT"); ok && strings.TrimSpace(agyWs) != "" {
		if cr, err := r.confirmNonPluginDir(agyWs, home); err == nil {
			return cr, true, nil
		}
	}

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
	r.mu.Unlock()

	if hasCached {
		return cached, true, nil
	}

	insidePlugin := false
	if procCwd != "" {
		if absCwd, err := pathutil.Resolve("", procCwd); err == nil {
			insidePlugin = pathutil.InsideInstalledPlugin(absCwd)
		}
	}

	if rl != nil {
		for attempt := 0; attempt < 2; attempt++ {
			var attemptEpoch uint64
			if hasEpoch {
				attemptEpoch = ep.RootsEpoch()
			}
			timeout := r.rootsTimeout(insidePlugin && !rootsInvalidated)
			probeCtx, cancel := context.WithTimeout(ctx, timeout)
			rawRoots, err := rl.ListRoots(probeCtx)
			cancel()

			if hasEpoch {
				newEpoch := ep.RootsEpoch()
				if newEpoch != attemptEpoch {
					r.mu.Lock()
					r.resetRootsStateLocked(newEpoch)
					r.mu.Unlock()
					rootsInvalidated = true
					if attempt == 0 && ctx.Err() == nil {
						continue
					}
					return pathutil.ConfirmedRoot{}, false, errors.New("workspace roots changed while resolving")
				}
			}

			if err == nil && len(rawRoots) > 0 {
				valid := collectValidRoots(rawRoots, home)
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
						if attempt == 0 && ctx.Err() == nil {
							continue
						}
						return pathutil.ConfirmedRoot{}, false, errors.New("workspace roots changed while resolving")
					}
					r.cachedRoot = valid[0]
					r.hasCached = true
					r.rootsInvalidated = false
					r.rootsFailed = false
					r.mu.Unlock()
					return valid[0], true, nil
				}
				if len(valid) > 1 {
					return pathutil.ConfirmedRoot{}, false, errors.New("ambiguous workspace roots returned by client")
				}
			}
			break
		}
		if rootsInvalidated {
			return pathutil.ConfirmedRoot{}, false, errors.New("workspace root was invalidated after roots/list_changed and could not be re-confirmed")
		}
	}

	if vsCwd, ok := r.env.Lookup("VSCODE_CWD"); ok && strings.TrimSpace(vsCwd) != "" {
		if cr, err := r.confirmNonPluginDir(vsCwd, home); err == nil {
			return cr, true, nil
		}
	}

	if r.cfg != nil {
		snap := r.cfg.Current()
		if strings.TrimSpace(snap.DefaultCwd) != "" {
			if cr, err := r.confirmNonPluginDir(snap.DefaultCwd, home); err == nil {
				return cr, true, nil
			}
		}
	}

	if procCwd == "" {
		return pathutil.ConfirmedRoot{}, false, errors.New("unable to determine process working directory")
	}
	cr, err := pathutil.ConfirmRoot(procCwd)
	if err != nil {
		return pathutil.ConfirmedRoot{}, false, err
	}
	return cr, false, nil
}

func (r *Resolver) confirmNonPluginDir(raw, home string) (pathutil.ConfirmedRoot, error) {
	expanded := pathutil.ExpandHome(strings.TrimSpace(raw), home)
	cr, err := pathutil.ConfirmRoot(expanded)
	if err != nil {
		return pathutil.ConfirmedRoot{}, err
	}
	if pathutil.InsideInstalledPlugin(cr.Real()) {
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

func collectValidRoots(raw []string, home string) []pathutil.ConfirmedRoot {
	seen := make(map[string]bool)
	var out []pathutil.ConfirmedRoot
	for _, item := range raw {
		p := parseRootURIOrPath(item, home)
		if p == "" {
			continue
		}
		cr, err := pathutil.ConfirmRoot(p)
		if err != nil || pathutil.InsideInstalledPlugin(cr.Real()) {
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
