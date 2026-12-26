package store

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
)

// DefaultActiveWorkspaceMaxAge matches Node's DEFAULT_ACTIVE_WORKSPACE_MAX_AGE_MS (10 minutes).
const DefaultActiveWorkspaceMaxAge = 10 * time.Minute

const futureSkewToleranceMs int64 = 60_000

// SessionWorkspaceOptions configures workspace path validation for store lookups.
type SessionWorkspaceOptions struct {
	ExtraPluginRoots []pathutil.Abs
	Home             string
	TmpDir           string
}

// ActiveWorkspaceOptions configures active-session workspace discovery.
type ActiveWorkspaceOptions struct {
	MaxAge           time.Duration
	NowMs            int64
	ExtraPluginRoots []pathutil.Abs
	Home             string
	TmpDir           string
}

// ActiveWorkspaceStatus reports the outcome of ResolveUniqueActiveWorkspace.
type ActiveWorkspaceStatus string

const (
	ActiveWorkspaceUnique    ActiveWorkspaceStatus = "unique"
	ActiveWorkspaceAmbiguous ActiveWorkspaceStatus = "ambiguous"
	ActiveWorkspaceNone      ActiveWorkspaceStatus = "none"
)

// ActiveWorkspaceResult is returned by ResolveUniqueActiveWorkspace.
type ActiveWorkspaceResult struct {
	Status ActiveWorkspaceStatus
	Root   pathutil.ConfirmedRoot
	Dirs   []string
}

type leaseWorkspaceWire struct {
	ConversationID       identity.ConvID `json:"conversationId"`
	RootSessionID        identity.ConvID `json:"rootSessionId"`
	RootConversationID   identity.ConvID `json:"rootConversationId"`
	ParentConversationID identity.ConvID `json:"parentConversationId"`
	IsSubagent           bool            `json:"isSubagent"`
	IsKeepaliveTurn      bool            `json:"isKeepaliveTurn"`
	Phase                string          `json:"phase"`
	Subphase             string          `json:"subphase"`
	UpdatedTs            int64           `json:"updatedTs"`
	LastHeartbeatTs      int64           `json:"lastHeartbeatTs"`
	Cwd                  string          `json:"cwd"`
}

func sanitizeSessionWorkspaceConvID(raw string) identity.ConvID {
	cid := identity.SanitizeConvID(raw)
	if cid == "" || cid.IsDefaultOrEmpty() {
		return ""
	}
	s := string(cid)
	if strings.EqualFold(s, "global") || strings.EqualFold(s, "app") {
		return ""
	}
	return cid
}

func normalizeSafeSessionWorkspaceDir(rawDir string, opts SessionWorkspaceOptions) (pathutil.ConfirmedRoot, bool) {
	s := strings.TrimSpace(rawDir)
	if s == "" {
		return pathutil.ConfirmedRoot{}, false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return pathutil.ConfirmedRoot{}, false
		}
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		p, ok := pathutil.ParseLocalFileURI(s)
		if !ok {
			return pathutil.ConfirmedRoot{}, false
		}
		s = p
	}
	home := opts.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	s = pathutil.ExpandHome(s, home)
	if strings.HasPrefix(s, `\\`) || strings.HasPrefix(s, `//`) {
		return pathutil.ConfirmedRoot{}, false
	}
	cr, err := pathutil.ConfirmRoot(s)
	if err != nil {
		return pathutil.ConfirmedRoot{}, false
	}
	realStr := string(cr.Real())
	if strings.HasPrefix(realStr, `\\`) || strings.HasPrefix(realStr, `//`) {
		return pathutil.ConfirmedRoot{}, false
	}
	if filepath.Dir(realStr) == realStr {
		return pathutil.ConfirmedRoot{}, false
	}
	if home != "" {
		if homeCR, hErr := pathutil.ConfirmRoot(home); hErr == nil {
			if pathutil.Contains(cr.Real(), homeCR.Real()) {
				return pathutil.ConfirmedRoot{}, false
			}
		}
	}
	tmpDir := opts.TmpDir
	if tmpDir == "" {
		tmpDir = os.TempDir()
	}
	if tmpDir != "" {
		if tmpCR, tErr := pathutil.ConfirmRoot(tmpDir); tErr == nil {
			if pathutil.Contains(cr.Real(), tmpCR.Real()) {
				return pathutil.ConfirmedRoot{}, false
			}
		}
	}
	if pathutil.InsideInstalledPlugin(cr.Real(), opts.ExtraPluginRoots...) {
		return pathutil.ConfirmedRoot{}, false
	}
	return cr, true
}

// ResolveRootSessionID walks watchdog_lease parent/root links up to 12 hops to find the top-level root session ID.
func ResolveRootSessionID(q Q, cid identity.ConvID) identity.ConvID {
	cur := sanitizeSessionWorkspaceConvID(string(cid))
	if cur == "" {
		return ""
	}
	visited := map[identity.ConvID]bool{cur: true}
	for depth := 0; depth < 12; depth++ {
		var rawVal string
		err := q.qe.QueryRow("SELECT value FROM meta WHERE key = ?", "watchdog_lease:"+string(cur)).Scan(&rawVal)
		if err != nil || !strings.HasPrefix(strings.TrimSpace(rawVal), "{") {
			break
		}
		var wl leaseWorkspaceWire
		if json.Unmarshal([]byte(rawVal), &wl) != nil {
			break
		}
		rootCand := sanitizeSessionWorkspaceConvID(string(wl.RootSessionID))
		if rootCand == "" {
			rootCand = sanitizeSessionWorkspaceConvID(string(wl.RootConversationID))
		}
		parentCand := sanitizeSessionWorkspaceConvID(string(wl.ParentConversationID))
		var next identity.ConvID
		switch {
		case rootCand != "" && rootCand != cur:
			next = rootCand
		case parentCand != "" && parentCand != cur:
			next = parentCand
		}
		if next == "" || visited[next] {
			break
		}
		visited[next] = true
		cur = next
	}
	return cur
}

// SessionFamilyIDs returns all known session IDs whose watchdog_lease links back to root.
func SessionFamilyIDs(q Q, root identity.ConvID) []identity.ConvID {
	cleanRoot := sanitizeSessionWorkspaceConvID(string(root))
	if cleanRoot == "" {
		return nil
	}
	rows, err := q.qe.Query(`SELECT key, value FROM meta WHERE key LIKE 'watchdog\_lease:%' ESCAPE '\'`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	seen := map[identity.ConvID]bool{cleanRoot: true}
	var out []identity.ConvID
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) != nil || !strings.HasPrefix(k, "watchdog_lease:") || !strings.HasPrefix(strings.TrimSpace(v), "{") {
			continue
		}
		cid := sanitizeSessionWorkspaceConvID(strings.TrimPrefix(k, "watchdog_lease:"))
		if cid == "" || seen[cid] {
			continue
		}
		var wl leaseWorkspaceWire
		if json.Unmarshal([]byte(v), &wl) != nil {
			continue
		}
		if sanitizeSessionWorkspaceConvID(string(wl.RootSessionID)) == cleanRoot ||
			sanitizeSessionWorkspaceConvID(string(wl.RootConversationID)) == cleanRoot ||
			sanitizeSessionWorkspaceConvID(string(wl.ParentConversationID)) == cleanRoot {
			seen[cid] = true
			out = append(out, cid)
		}
	}
	return out
}

// ResolveSessionWorkspace resolves a validated non-plugin workspace directory for one or more explicit
// conversation/session IDs by checking session_workspace:*, watchdog_lease:*, and session_checkpoints.worktree.
func ResolveSessionWorkspace(q Q, sessionIDs []string, opts SessionWorkspaceOptions) (pathutil.ConfirmedRoot, bool) {
	seen := make(map[identity.ConvID]bool)
	candidates := make([]identity.ConvID, 0, len(sessionIDs)*2)
	push := func(id identity.ConvID) {
		if id != "" && !seen[id] {
			seen[id] = true
			candidates = append(candidates, id)
		}
	}
	for _, raw := range sessionIDs {
		cid := sanitizeSessionWorkspaceConvID(raw)
		if cid == "" {
			continue
		}
		push(cid)
		push(ResolveRootSessionID(q, cid))
	}
	if len(candidates) == 0 {
		return pathutil.ConfirmedRoot{}, false
	}

	for _, cid := range candidates {
		if sw, ok, err := GetMeta(q, KeySessionWorkspace(cid)); err == nil && ok {
			if cr, valid := normalizeSafeSessionWorkspaceDir(sw.Dir(), opts); valid {
				return cr, true
			}
		}
	}

	for _, cid := range candidates {
		var rawVal string
		if err := q.qe.QueryRow("SELECT value FROM meta WHERE key = ?", "watchdog_lease:"+string(cid)).Scan(&rawVal); err != nil || !strings.HasPrefix(strings.TrimSpace(rawVal), "{") {
			continue
		}
		var wl leaseWorkspaceWire
		if json.Unmarshal([]byte(rawVal), &wl) != nil {
			continue
		}
		if cr, valid := normalizeSafeSessionWorkspaceDir(wl.Cwd, opts); valid {
			return cr, true
		}
	}

	for _, cid := range candidates {
		var wt string
		err := q.qe.QueryRow(
			"SELECT worktree FROM session_checkpoints WHERE session_id = ? AND worktree != '' LIMIT 1",
			string(cid),
		).Scan(&wt)
		if err == nil {
			if cr, valid := normalizeSafeSessionWorkspaceDir(wt, opts); valid {
				return cr, true
			}
		} else if err != sql.ErrNoRows {
			continue
		}
	}

	return pathutil.ConfirmedRoot{}, false
}

type activeRecord struct {
	cid        identity.ConvID
	cwd        string
	ts         int64
	isSubagent bool
}

type convWorkspaceAccum struct {
	hasSW           bool
	swActive        bool
	swTs            int64
	swCwd           string
	swIsSubagent    bool
	swRootSessionID identity.ConvID

	hasWL           bool
	wlActive        bool
	wlTs            int64
	wlCwd           string
	wlIsSubagent    bool
	wlRootSessionID identity.ConvID
	wlParentConvID  identity.ConvID
}

func collectActiveWorkspaceRecords(q Q, ttlMs, nowMs int64) []activeRecord {
	perConv := make(map[identity.ConvID]*convWorkspaceAccum)
	getOrCreate := func(cid identity.ConvID) *convWorkspaceAccum {
		acc, ok := perConv[cid]
		if !ok {
			acc = &convWorkspaceAccum{}
			perConv[cid] = acc
		}
		return acc
	}

	if rows, err := q.qe.Query("SELECT key, value FROM meta WHERE key >= 'session_workspace:' AND key < 'session_workspace;'"); err == nil {
		defer rows.Close()
		const prefix = "session_workspace:"
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) != nil || !strings.HasPrefix(k, prefix) || !strings.HasPrefix(v, "{") {
				continue
			}
			cid := sanitizeSessionWorkspaceConvID(k[len(prefix):])
			if cid == "" {
				continue
			}
			var sw SessionWorkspace
			if json.Unmarshal([]byte(v), &sw) != nil {
				continue
			}
			acc := getOrCreate(cid)
			acc.hasSW = true
			acc.swActive = sw.IsActive()
			acc.swTs = sw.UpdatedTs
			acc.swCwd = sw.Dir()
			acc.swIsSubagent = sw.IsSubagent
			acc.swRootSessionID = sanitizeSessionWorkspaceConvID(string(sw.RootSessionID))
		}
	}

	if rows, err := q.qe.Query("SELECT key, value FROM meta WHERE key >= 'watchdog_lease:' AND key < 'watchdog_lease;'"); err == nil {
		defer rows.Close()
		const prefix = "watchdog_lease:"
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) != nil || !strings.HasPrefix(k, prefix) || !strings.HasPrefix(v, "{") {
				continue
			}
			cid := sanitizeSessionWorkspaceConvID(k[len(prefix):])
			if cid == "" {
				continue
			}
			var wl leaseWorkspaceWire
			if json.Unmarshal([]byte(v), &wl) != nil {
				continue
			}
			if wl.IsKeepaliveTurn || wl.Subphase == "ttl_keepalive" {
				continue
			}
			phase := strings.ToUpper(strings.TrimSpace(wl.Phase))
			if phase == "" {
				phase = lease.Idle.String()
			}
			wlTs := wl.UpdatedTs
			if wl.LastHeartbeatTs > wlTs {
				wlTs = wl.LastHeartbeatTs
			}
			rootID := sanitizeSessionWorkspaceConvID(string(wl.RootConversationID))
			if rootID == "" {
				rootID = sanitizeSessionWorkspaceConvID(string(wl.RootSessionID))
			}
			acc := getOrCreate(cid)
			acc.hasWL = true
			acc.wlActive = phase != lease.Idle.String()
			acc.wlTs = wlTs
			acc.wlCwd = wl.Cwd
			acc.wlIsSubagent = wl.IsSubagent
			acc.wlRootSessionID = rootID
			acc.wlParentConvID = sanitizeSessionWorkspaceConvID(string(wl.ParentConversationID))
		}
	}

	out := make([]activeRecord, 0, len(perConv))
	for cid, acc := range perConv {
		var effectiveActive bool
		var effectiveTs int64
		var effectiveCwd string

		switch {
		case acc.hasSW && acc.hasWL:
			switch {
			case acc.swTs > acc.wlTs:
				effectiveActive = acc.swActive
				effectiveTs = acc.swTs
				effectiveCwd = firstNonEmptyStr(acc.swCwd, acc.wlCwd)
			case acc.wlTs > acc.swTs:
				effectiveActive = acc.wlActive
				effectiveTs = acc.wlTs
				effectiveCwd = firstNonEmptyStr(acc.wlCwd, acc.swCwd)
			default:
				// On exact timestamp tie, IDLE / inactive wins so Stop cannot be shadowed.
				effectiveActive = acc.swActive && acc.wlActive
				effectiveTs = acc.swTs
				effectiveCwd = firstNonEmptyStr(acc.swCwd, acc.wlCwd)
			}
		case acc.hasSW:
			effectiveActive = acc.swActive
			effectiveTs = acc.swTs
			effectiveCwd = acc.swCwd
		case acc.hasWL:
			effectiveActive = acc.wlActive
			effectiveTs = acc.wlTs
			effectiveCwd = acc.wlCwd
		}

		if !effectiveActive || effectiveTs <= 0 {
			continue
		}
		if nowMs-effectiveTs > ttlMs || effectiveTs-nowMs > futureSkewToleranceMs {
			continue
		}

		isSubagent := acc.swIsSubagent ||
			acc.wlIsSubagent ||
			(acc.swRootSessionID != "" && acc.swRootSessionID != cid) ||
			(acc.wlRootSessionID != "" && acc.wlRootSessionID != cid) ||
			(acc.wlParentConvID != "" && acc.wlParentConvID != cid)

		out = append(out, activeRecord{
			cid:        cid,
			cwd:        effectiveCwd,
			ts:         effectiveTs,
			isSubagent: isSubagent,
		})
	}
	return out
}

func firstNonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// ResolveUniqueActiveWorkspace resolves a workspace directory only when currently active (non-IDLE, fresh)
// conversations unanimously point to a single unique workspace, preferring primary over subagent sessions.
func ResolveUniqueActiveWorkspace(q Q, opts ActiveWorkspaceOptions) ActiveWorkspaceResult {
	nowMs := opts.NowMs
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	ttl := opts.MaxAge
	if ttl <= 0 {
		ttl = DefaultActiveWorkspaceMaxAge
	}
	ttlMs := ttl.Milliseconds()

	records := collectActiveWorkspaceRecords(q, ttlMs, nowMs)
	normOpts := SessionWorkspaceOptions{
		ExtraPluginRoots: opts.ExtraPluginRoots,
		Home:             opts.Home,
		TmpDir:           opts.TmpDir,
	}

	type dirEntry struct {
		cr pathutil.ConfirmedRoot
	}
	primarySeen := make(map[string]bool)
	var primaryDirs []dirEntry
	subagentSeen := make(map[string]bool)
	var subagentDirs []dirEntry

	for _, rec := range records {
		cr, valid := normalizeSafeSessionWorkspaceDir(rec.cwd, normOpts)
		if !valid {
			continue
		}
		key := pathutil.Key(cr.Real())
		if rec.isSubagent {
			if !subagentSeen[key] {
				subagentSeen[key] = true
				subagentDirs = append(subagentDirs, dirEntry{cr: cr})
			}
		} else {
			if !primarySeen[key] {
				primarySeen[key] = true
				primaryDirs = append(primaryDirs, dirEntry{cr: cr})
			}
		}
	}

	chosen := primaryDirs
	if len(chosen) == 0 {
		chosen = subagentDirs
	}
	if len(chosen) == 1 {
		return ActiveWorkspaceResult{
			Status: ActiveWorkspaceUnique,
			Root:   chosen[0].cr,
			Dirs:   []string{string(chosen[0].cr.Logical())},
		}
	}
	if len(chosen) > 1 {
		dirs := make([]string, len(chosen))
		for i, e := range chosen {
			dirs[i] = string(e.cr.Logical())
		}
		return ActiveWorkspaceResult{
			Status: ActiveWorkspaceAmbiguous,
			Dirs:   dirs,
		}
	}
	return ActiveWorkspaceResult{Status: ActiveWorkspaceNone}
}
