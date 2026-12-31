package ignore

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"agy-dart/internal/utf8cap"
)

const (
	MaxIgnoreFileBytes = 256 * 1024
	maxTotalRules      = 16384
)

type Profile uint8

const (
	ProfileWalk Profile = iota
	ProfileSnapshot
	ProfileRipgrep
)

var ignoreFileNames = []string{
	".gitignore",
	".ignore",
	".rgignore",
	".antigravityignore",
}

var walkPrunedList = []string{
	".git",
	".hg",
	".svn",
	"node_modules",
	".worktrees",
	"dist",
	"build",
	"out",
	"target",
	".next",
	".nuxt",
	".svelte-kit",
	".cache",
	".turbo",
	"coverage",
	"__pycache__",
	".venv",
	"venv",
	".tox",
	".pytest_cache",
	".mypy_cache",
	".ruff_cache",
	".gradle",
	".idea",
	"vendor",
}

var ripgrepPrunedList = []string{
	"node_modules",
	".git",
	".worktrees",
	"dist",
	"build",
	"target",
	"coverage",
	"__pycache__",
	".venv",
	".next",
}

func Pruned(p Profile) map[string]struct{} {
	var src []string
	switch p {
	case ProfileSnapshot:
		src = walkPrunedList
	case ProfileRipgrep:
		src = ripgrepPrunedList
	default:
		src = walkPrunedList
	}
	out := make(map[string]struct{}, len(src))
	for _, d := range src {
		out[d] = struct{}{}
	}
	return out
}

func IsIgnoreFile(relPosix string) bool {
	base := path.Base(strings.ReplaceAll(relPosix, "\\", "/"))
	for _, name := range ignoreFileNames {
		if base == name {
			return true
		}
	}
	return false
}

type rule struct {
	negated  bool
	dirOnly  bool
	anchored bool
	segments []string
}

type Matcher struct {
	mu              sync.RWMutex
	root            string
	profile         Profile
	pruned          map[string]struct{}
	caseInsensitive bool
	includeHidden   bool
	explicitDist    string
	dirRules        map[string][]rule
	loadedDirs      map[string]bool
	totalRules      int
}

func Load(root string, p Profile) *Matcher {
	m := &Matcher{
		profile:         p,
		pruned:          Pruned(p),
		caseInsensitive: runtime.GOOS == "windows",
		dirRules:        make(map[string][]rule),
		loadedDirs:      make(map[string]bool),
	}
	if root != "" {
		m.root = filepath.Clean(root)
		m.loadDirLocked("")
	}
	return m
}

func (m *Matcher) SetIncludeHidden(include bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.includeHidden = include
	m.mu.Unlock()
}

// IncludeDist overrides only the built-in pruning of one named directory.
// Project ignore rules and the pruning of its descendants still apply.
func (m *Matcher) IncludeDist(rel string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.explicitDist = rel
}

func (m *Matcher) Reload(root string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if root != "" {
		m.root = filepath.Clean(root)
	}
	m.dirRules = make(map[string][]rule)
	m.loadedDirs = make(map[string]bool)
	m.totalRules = 0
	if m.root != "" {
		m.loadDirLocked("")
	}
}

func (m *Matcher) LoadForDir(dir string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.root == "" {
		return
	}
	relDir, ok := m.normalizeRelDirLocked(dir)
	if !ok {
		return
	}
	m.loadDirLocked(relDir)
}

func (m *Matcher) normalizeRelDirLocked(dir string) (string, bool) {
	if dir == "" || dir == "." {
		return "", true
	}
	if filepath.IsAbs(dir) {
		rel, err := filepath.Rel(m.root, filepath.Clean(dir))
		if err != nil {
			return "", false
		}
		dir = filepath.ToSlash(rel)
	} else {
		dir = strings.ReplaceAll(dir, "\\", "/")
	}
	dir = strings.TrimPrefix(dir, "./")
	dir = strings.Trim(dir, "/")
	if dir == "" || dir == "." {
		return "", true
	}
	if dir == ".." || strings.HasPrefix(dir, "../") {
		return "", false
	}
	return dir, true
}

func (m *Matcher) readIgnoreFileLocked(p string) []rule {
	if m.totalRules >= maxTotalRules {
		return nil
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxIgnoreFileBytes {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil || len(data) == 0 || len(data) > MaxIgnoreFileBytes {
		return nil
	}
	parsed := parseIgnoreContent(string(data), m.caseInsensitive, maxTotalRules-m.totalRules)
	m.totalRules += len(parsed)
	return parsed
}

func (m *Matcher) loadDirLocked(relDir string) {
	if m.loadedDirs[relDir] {
		return
	}
	m.loadedDirs[relDir] = true
	if m.totalRules >= maxTotalRules {
		return
	}
	fsDir := m.root
	if relDir != "" {
		fsDir = filepath.Join(m.root, filepath.FromSlash(relDir))
	}
	var rules []rule
	if relDir == "" {
		if parsed := m.readIgnoreFileLocked(filepath.Join(m.root, ".git", "info", "exclude")); len(parsed) > 0 {
			rules = append(rules, parsed...)
		}
	}
	for _, name := range ignoreFileNames {
		if m.totalRules >= maxTotalRules {
			break
		}
		if parsed := m.readIgnoreFileLocked(filepath.Join(fsDir, name)); len(parsed) > 0 {
			rules = append(rules, parsed...)
		}
	}
	if len(rules) > 0 {
		m.dirRules[relDir] = rules
	}
}

func parseIgnoreContent(content string, caseInsensitive bool, budget int) []rule {
	if budget <= 0 || content == "" {
		return nil
	}
	content = strings.TrimPrefix(content, "\xef\xbb\xbf")
	var out []rule
	start := 0
	for i := 0; i <= len(content); i++ {
		if i < len(content) && content[i] != '\n' && content[i] != '\r' {
			continue
		}
		line := content[start:i]
		if i+1 < len(content) && content[i] == '\r' && content[i+1] == '\n' {
			i++
		}
		start = i + 1
		if r, ok := parseRuleLine(line, caseInsensitive); ok {
			out = append(out, r)
			if len(out) >= budget {
				break
			}
		}
	}
	return out
}

func parseRuleLine(raw string, caseInsensitive bool) (rule, bool) {
	trimmed := trimUnescapedTrailingSpace(raw)
	if trimmed == "" || trimmed[0] == '#' {
		return rule{}, false
	}

	body := trimmed
	negated := false
	if body[0] == '!' {
		negated = true
		body = body[1:]
	}
	if body == "" {
		return rule{}, false
	}

	dirOnly := false
	for len(body) > 1 && strings.HasSuffix(body, "/") {
		if hasOddTrailingBackslashes(body[:len(body)-1]) {
			break
		}
		dirOnly = true
		body = body[:len(body)-1]
	}
	if body == "/" || body == "" {
		return rule{}, false
	}

	anchored := strings.Contains(body, "/")
	body = strings.TrimLeft(body, "/")
	if body == "" {
		return rule{}, false
	}

	rawSegs := strings.Split(body, "/")
	segs := make([]string, 0, len(rawSegs))
	for _, seg := range rawSegs {
		if seg == "" {
			continue
		}
		if seg == "**" {
			if len(segs) > 0 && segs[len(segs)-1] == "**" {
				continue
			}
			segs = append(segs, "**")
			continue
		}
		u := unescapeRuleChars(seg)
		if caseInsensitive {
			u = strings.ToLower(u)
		}
		segs = append(segs, u)
	}
	if len(segs) == 0 {
		return rule{}, false
	}
	return rule{
		negated:  negated,
		dirOnly:  dirOnly,
		anchored: anchored,
		segments: segs,
	}, true
}

func hasOddTrailingBackslashes(s string) bool {
	count := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		count++
	}
	return count%2 == 1
}

func trimUnescapedTrailingSpace(line string) string {
	end := len(line)
	for end > 0 && (line[end-1] == ' ' || line[end-1] == '\t') {
		if hasOddTrailingBackslashes(line[:end-1]) {
			break
		}
		end--
	}
	return line[:end]
}

func unescapeRuleChars(raw string) string {
	if !strings.ContainsRune(raw, '\\') {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			next := raw[i+1]
			if next == '*' || next == '?' || next == '\\' {
				b.WriteByte('\\')
			}
			b.WriteByte(next)
			i++
		} else {
			b.WriteByte(raw[i])
		}
	}
	return b.String()
}

func (m *Matcher) Ignored(relPosix string, isDir bool) bool {
	if m == nil || relPosix == "" {
		return false
	}
	posix := strings.ReplaceAll(relPosix, "\\", "/")
	if strings.HasSuffix(posix, "/") {
		isDir = true
	}
	for strings.HasPrefix(posix, "./") {
		posix = posix[2:]
	}
	posix = strings.Trim(posix, "/")
	if posix == "" || posix == "." {
		return false
	}

	rawSegs := strings.Split(posix, "/")
	segs := make([]string, 0, len(rawSegs))
	folded := make([]string, 0, len(rawSegs))
	for _, s := range rawSegs {
		if s == "" || s == "." {
			continue
		}
		if s == ".." {
			return false
		}
		segs = append(segs, s)
		if m.caseInsensitive {
			folded = append(folded, strings.ToLower(s))
		} else {
			folded = append(folded, s)
		}
	}
	if len(segs) == 0 {
		return false
	}

	if len(segs) > 1 {
		m.ensureAncestorsLoaded(segs[:len(segs)-1])
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	for depth := 1; depth <= len(segs); depth++ {
		sliceIsDir := depth < len(segs) || isDir
		seg := segs[depth-1]
		if sliceIsDir {
			if _, ok := m.pruned[seg]; ok && !(seg == "dist" && m.explicitDist != "" && strings.Join(segs[:depth], "/") == m.explicitDist) {
				return true
			}
			if !m.includeHidden && strings.HasPrefix(seg, ".") && seg != ".agents" {
				return true
			}
		}

		matchedIgnored := false
		for d := 0; d < depth; d++ {
			dirKey := ""
			if d > 0 {
				dirKey = strings.Join(segs[:d], "/")
			}
			rules := m.dirRules[dirKey]
			if len(rules) == 0 {
				continue
			}
			subSegs := folded[d:depth]
			for _, r := range rules {
				if ruleMatchesCandidate(r, subSegs, sliceIsDir) {
					matchedIgnored = !r.negated
				}
			}
		}
		if matchedIgnored {
			// A child exception cannot reopen an excluded parent directory.
			return true
		}
	}
	return false
}

func (m *Matcher) ensureAncestorsLoaded(dirSegs []string) {
	if len(dirSegs) == 0 {
		return
	}
	needLoad := false
	m.mu.RLock()
	if m.root == "" {
		m.mu.RUnlock()
		return
	}
	for i := 1; i <= len(dirSegs); i++ {
		key := strings.Join(dirSegs[:i], "/")
		if !m.loadedDirs[key] {
			needLoad = true
			break
		}
	}
	m.mu.RUnlock()
	if !needLoad {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.root == "" {
		return
	}
	for i := 1; i <= len(dirSegs); i++ {
		key := strings.Join(dirSegs[:i], "/")
		m.loadDirLocked(key)
	}
}

func ruleMatchesCandidate(r rule, segs []string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	if !r.anchored && len(r.segments) == 1 {
		if r.segments[0] == "**" {
			return true
		}
		return matchGlobSegment(r.segments[0], segs[len(segs)-1])
	}
	return matchAnchoredSegments(r.segments, segs)
}

func GlobMatch(pattern, target string) bool {
	patSegs := splitCleanGlobSegs(pattern)
	targetSegs := splitCleanGlobSegs(target)
	return matchAnchoredSegments(patSegs, targetSegs)
}

func splitCleanGlobSegs(p string) []string {
	if p == "" {
		return nil
	}
	p = strings.ReplaceAll(p, "\\", "/")
	raw := strings.Split(p, "/")
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s == "" || s == "." {
			continue
		}
		if s == "**" && len(out) > 0 && out[len(out)-1] == "**" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func matchAnchoredSegments(patSegs, pathSegs []string) bool {
	m := len(pathSegs)
	dp := make([]bool, m+1)
	dp[0] = true

	for i, pSeg := range patSegs {
		if pSeg == "**" {
			// A trailing "/**" matches descendants only. The prefix must
			// therefore match before the last path component.
			if i > 0 && i == len(patSegs)-1 {
				return slices.Contains(dp[:m], true)
			}
			for j := 1; j <= m; j++ {
				if dp[j-1] {
					dp[j] = true
				}
			}
		} else {
			next := make([]bool, m+1)
			for j := 1; j <= m; j++ {
				if dp[j-1] && matchGlobSegment(pSeg, pathSegs[j-1]) {
					next[j] = true
				}
			}
			dp = next
		}
	}
	return dp[m]
}

func matchGlobSegment(pat, s string) bool {
	if pat == "*" {
		return true
	}
	pi, si := 0, 0
	starPi, starSi := -1, -1
	for si < len(s) {
		if pi < len(pat) && pat[pi] == '\\' && pi+1 < len(pat) {
			if pat[pi+1] == s[si] {
				pi += 2
				si++
				continue
			}
		} else if pi < len(pat) && (pat[pi] == '?' || pat[pi] == s[si]) {
			pi++
			si++
			continue
		}
		if pi < len(pat) && pat[pi] == '*' {
			starPi = pi
			starSi = si
			pi++
			continue
		}
		if starPi >= 0 {
			pi = starPi + 1
			starSi++
			si = starSi
			continue
		}
		return false
	}
	for pi < len(pat) && pat[pi] == '*' {
		pi++
	}
	return pi == len(pat)
}

func LikelyBinary(head []byte) bool {
	return utf8cap.IsLikelyBinary(head)
}

var fileTypeExts = map[string][]string{
	"js":     {".js", ".mjs", ".cjs", ".jsx"},
	"ts":     {".ts", ".tsx", ".mts", ".cts"},
	"go":     {".go"},
	"py":     {".py", ".pyi"},
	"rust":   {".rs"},
	"rs":     {".rs"},
	"dart":   {".dart"},
	"md":     {".md", ".mdx"},
	"json":   {".json", ".jsonc"},
	"yaml":   {".yaml", ".yml"},
	"yml":    {".yaml", ".yml"},
	"toml":   {".toml"},
	"xml":    {".xml"},
	"sh":     {".sh", ".bash", ".zsh"},
	"ps1":    {".ps1", ".psm1"},
	"c":      {".c", ".h"},
	"cpp":    {".cpp", ".cc", ".cxx", ".hpp", ".hh", ".h"},
	"objc":   {".m", ".mm", ".h", ".objc"},
	"objcpp": {".mm", ".h", ".objcpp"},
	"java":   {".java"},
	"kt":     {".kt", ".kts"},
	"kotlin": {".kt", ".kts"},
	"rb":     {".rb"},
	"ruby":   {".rb"},
	"html":   {".html", ".htm"},
	"css":    {".css", ".scss", ".less"},
	"sql":    {".sql"},
	"txt":    {".txt"},
}

func IsMakefile(relPosix string) bool {
	base := strings.ToLower(path.Base(relPosix))
	return base == "makefile" || base == "gnumakefile" || strings.HasSuffix(base, ".mk") || strings.HasSuffix(base, ".mak")
}

func MatchesFileType(relPosix, fileType string) bool {
	if fileType == "" {
		return true
	}
	ft := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(fileType), "."))
	ext := strings.ToLower(path.Ext(relPosix))
	if list, ok := fileTypeExts[ft]; ok {
		for _, e := range list {
			if ext == e {
				return true
			}
		}
		return false
	}
	if (ft == "make" || ft == "makefile") && IsMakefile(relPosix) {
		return true
	}
	return ext == "."+ft
}
