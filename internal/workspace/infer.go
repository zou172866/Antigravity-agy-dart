package workspace

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

// MetaWorkspaceCandidate represents a hook-persisted workspace candidate from SQLite meta.
type MetaWorkspaceCandidate struct {
	Cwd      string
	Ts       int64
	Priority int
}

// IsUncPath reports whether p starts with a UNC / network share prefix (\\ or // or mixed /\/).
func IsUncPath(p string) bool {
	trimmed := strings.TrimSpace(p)
	if len(trimmed) < 2 {
		return false
	}
	return (trimmed[0] == '\\' || trimmed[0] == '/') && (trimmed[1] == '\\' || trimmed[1] == '/')
}

func isFsRoot(p string) bool {
	clean := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(clean)
		if vol != "" {
			return strings.EqualFold(clean, vol+string(filepath.Separator))
		}
	}
	return filepath.Dir(clean) == clean
}

// IsUnsafeBroadRoot rejects filesystem roots, user home, and any ancestor containing home.
func IsUnsafeBroadRoot(dirPath, home string) bool {
	trimmed := strings.TrimSpace(dirPath)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) || IsUncPath(trimmed) || !filepath.IsAbs(trimmed) {
		return true
	}
	resolved, err := filepath.Abs(trimmed)
	if err != nil || IsUncPath(resolved) || isFsRoot(resolved) {
		return true
	}
	realResolved := resolved
	if eval, err := filepath.EvalSymlinks(resolved); err == nil {
		if IsUncPath(eval) || isFsRoot(eval) {
			return true
		}
		realResolved = eval
	}

	h := strings.TrimSpace(home)
	if h == "" {
		h, _ = os.UserHomeDir()
	}
	if h == "" {
		return false
	}
	homeAbs, err := filepath.Abs(h)
	if err != nil {
		return false
	}
	realHome := homeAbs
	if eval, err := filepath.EvalSymlinks(homeAbs); err == nil {
		realHome = eval
	}

	return pathutil.Contains(pathutil.Abs(resolved), pathutil.Abs(homeAbs)) ||
		pathutil.Contains(pathutil.Abs(resolved), pathutil.Abs(realHome)) ||
		pathutil.Contains(pathutil.Abs(realResolved), pathutil.Abs(homeAbs)) ||
		pathutil.Contains(pathutil.Abs(realResolved), pathutil.Abs(realHome))
}

func isExistingDir(dirPath string) bool {
	trimmed := strings.TrimSpace(dirPath)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) || IsUncPath(trimmed) {
		return false
	}
	resolved, err := filepath.Abs(trimmed)
	if err != nil || IsUncPath(resolved) {
		return false
	}
	st, err := os.Stat(resolved)
	if err != nil || !st.IsDir() {
		return false
	}
	realPath, err := filepath.EvalSymlinks(resolved)
	if err != nil || IsUncPath(realPath) {
		return false
	}
	stReal, err := os.Stat(realPath)
	return err == nil && stReal.IsDir()
}

// IsSafeWorkspaceDir validates that dirPath is an existing, non-UNC, absolute directory
// that is not a broad root (filesystem root, home, or ancestor of home).
func IsSafeWorkspaceDir(dirPath, home string) bool {
	trimmed := strings.TrimSpace(dirPath)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) || IsUncPath(trimmed) || !filepath.IsAbs(trimmed) {
		return false
	}
	if !isExistingDir(trimmed) {
		return false
	}
	return !IsUnsafeBroadRoot(trimmed, home)
}

type metaWorkspacePayload struct {
	Cwd             string   `json:"cwd"`
	UpdatedTs       *float64 `json:"updatedTs"`
	LastHeartbeatTs *float64 `json:"lastHeartbeatTs"`
	Ts              *float64 `json:"ts"`
}

func finiteTs(p *float64) (int64, bool) {
	if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
		return 0, false
	}
	return int64(*p), true
}

// ListMetaWorkspaceCandidates collects and ranks hook-persisted workspace candidates
// from SQLite meta (session_workspace:<sid> and watchdog_lease:<sid>).
// Strictly fail-open: returns nil on missing tables or invalid JSON.
func ListMetaWorkspaceCandidates(q store.Q, sessionID string, sinceTs *int64) []MetaWorkspaceCandidate {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "default"
	}
	isAll := sid == "all" || sid == "lifetime"
	isApp := sid == "app" && sinceTs != nil
	var sinceNum int64
	if isApp {
		sinceNum = *sinceTs
	}

	rows := q.QueryMetaWorkspaceRows(sid)
	if len(rows) == 0 {
		return nil
	}

	var candidates []MetaWorkspaceCandidate
	for _, row := range rows {
		val := strings.TrimSpace(row.Value)
		if !strings.HasPrefix(val, "{") {
			continue
		}
		var parsed metaWorkspacePayload
		if json.Unmarshal([]byte(val), &parsed) != nil {
			continue
		}
		rawCwd := strings.TrimSpace(parsed.Cwd)
		if rawCwd == "" {
			continue
		}
		updatedTs, hasUpdated := finiteTs(parsed.UpdatedTs)
		heartbeatTs, hasHeartbeat := finiteTs(parsed.LastHeartbeatTs)
		fallbackTs, hasFallback := finiteTs(parsed.Ts)
		var ts int64
		if hasUpdated || hasHeartbeat {
			if heartbeatTs > updatedTs {
				ts = heartbeatTs
			} else {
				ts = updatedTs
			}
		} else if hasFallback {
			ts = fallbackTs
		}
		if isApp && ts < sinceNum {
			continue
		}
		priority := 0
		if strings.HasPrefix(row.Key, "session_workspace:") {
			priority = 1
		}
		candidates = append(candidates, MetaWorkspaceCandidate{
			Cwd:      rawCwd,
			Ts:       ts,
			Priority: priority,
		})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if isAll || isApp {
			if b.Ts != a.Ts {
				return b.Ts < a.Ts
			}
			return b.Priority < a.Priority
		}
		if b.Priority != a.Priority {
			return b.Priority < a.Priority
		}
		return b.Ts < a.Ts
	})
	return candidates
}

// InferWorkspaceFromStore infers a valid existing workspace directory from SQLite checkpoints,
// indexed sources, recent events, or hook-persisted meta keys (session_workspace:* / watchdog_lease:*).
func InferWorkspaceFromStore(q store.Q, sessionID string, sinceTs *int64, home string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "default"
	}
	for _, wt := range q.QueryWorkspaceWorktrees(sid, sinceTs, 3) {
		if IsSafeWorkspaceDir(wt, home) {
			if resolved, err := filepath.Abs(wt); err == nil {
				return resolved
			}
		}
	}
	for _, cand := range ListMetaWorkspaceCandidates(q, sid, sinceTs) {
		if IsSafeWorkspaceDir(cand.Cwd, home) {
			if resolved, err := filepath.Abs(cand.Cwd); err == nil {
				return resolved
			}
		}
	}
	return ""
}

// CollectKnownWorktrees collects known safe workspace roots from SQLite checkpoints,
// indexed sources, events, and hook-persisted meta keys.
func CollectKnownWorktrees(q store.Q, sessionID string, sinceTs *int64, home string) []string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "default"
	}
	seen := make(map[string]bool)
	var roots []string
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.ContainsRune(trimmed, 0) || IsUncPath(trimmed) || !filepath.IsAbs(trimmed) {
			return
		}
		resolved, err := filepath.Abs(trimmed)
		if err != nil || IsUncPath(resolved) || IsUnsafeBroadRoot(resolved, home) {
			return
		}
		key := pathutil.Key(pathutil.Abs(resolved))
		if seen[key] {
			return
		}
		seen[key] = true
		roots = append(roots, resolved)
	}

	for _, wt := range q.QueryWorkspaceWorktrees(sid, sinceTs, 20) {
		add(wt)
	}
	for _, cand := range ListMetaWorkspaceCandidates(q, sid, sinceTs) {
		add(cand.Cwd)
	}
	return roots
}

// ResolveAllowedHandoffCwd strictly validates rawCwd against knownRoots recorded in SQLite,
// blocking UNC paths, relative paths, broad roots, external directories, and symlink escapes.
func ResolveAllowedHandoffCwd(rawCwd string, knownRoots []string, home string) string {
	trimmed := strings.TrimSpace(rawCwd)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) || IsUncPath(trimmed) || !filepath.IsAbs(trimmed) {
		return ""
	}
	resolvedCand, err := filepath.Abs(trimmed)
	if err != nil || IsUncPath(resolvedCand) || IsUnsafeBroadRoot(resolvedCand, home) {
		return ""
	}
	candCR, err := pathutil.ConfirmRoot(resolvedCand)
	if err != nil {
		return ""
	}
	if IsUncPath(string(candCR.Real())) || IsUnsafeBroadRoot(string(candCR.Real()), home) {
		return ""
	}

	for _, rawRoot := range knownRoots {
		tr := strings.TrimSpace(rawRoot)
		if tr == "" || strings.ContainsRune(tr, 0) || IsUncPath(tr) || !filepath.IsAbs(tr) {
			continue
		}
		resolvedRoot, err := filepath.Abs(tr)
		if err != nil || IsUncPath(resolvedRoot) || IsUnsafeBroadRoot(resolvedRoot, home) {
			continue
		}
		mayBeShort := runtime.GOOS == "windows" && (strings.Contains(resolvedCand, "~") || strings.Contains(resolvedRoot, "~"))
		if !pathutil.Contains(pathutil.Abs(resolvedRoot), pathutil.Abs(resolvedCand)) && !mayBeShort {
			continue
		}
		rootCR, err := pathutil.ConfirmRoot(resolvedRoot)
		if err != nil {
			continue
		}
		if IsUncPath(string(rootCR.Real())) || IsUnsafeBroadRoot(string(rootCR.Real()), home) {
			continue
		}
		if pathutil.Contains(rootCR.Real(), candCR.Real()) {
			return resolvedCand
		}
	}
	return ""
}
