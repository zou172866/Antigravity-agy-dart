package coexist

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const (
	SeverityHigh   = "high"
	SeverityMedium = "medium"

	KindDuplicateFastMCPAndSessionStart = "duplicate_fast_mcp_and_session_start"
	KindDuplicateContextGuard           = "duplicate_context_guard"
	KindDuplicateReadGuardHook          = "duplicate_read_guard_hook"

	maxMetadataBytes   = 256 * 1024
	maxSyncedHostFiles = 64
	maxSyncedHostBytes = 64 * 1024
)

type DiscoverOptions struct {
	HomeDir      string
	ConfigDir    string
	WorkspaceDir string
	ExecPath     string
}

type Warning struct {
	Plugin         string `json:"plugin"`
	Severity       string `json:"severity"`
	Kind           string `json:"kind"`
	Path           string `json:"path"`
	Reason         string `json:"reason"`
	Recommendation string `json:"recommendation"`
}

type pathDeduper struct {
	seenKeys  map[string]struct{}
	seenInfos []os.FileInfo
}

func newPathDeduper() *pathDeduper {
	return &pathDeduper{seenKeys: make(map[string]struct{})}
}

func (d *pathDeduper) add(p string, st os.FileInfo) bool {
	key := canonicalPathKey(p)
	if _, dup := d.seenKeys[key]; dup {
		return false
	}
	if st != nil {
		for _, prev := range d.seenInfos {
			if os.SameFile(prev, st) {
				d.seenKeys[key] = struct{}{}
				return false
			}
		}
		d.seenInfos = append(d.seenInfos, st)
	}
	d.seenKeys[key] = struct{}{}
	return true
}

func DiscoverPluginDirs(opts DiscoverOptions) []string {
	dedup := newPathDeduper()
	var dirs []string

	addDir := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		cleaned := filepath.Clean(trimmed)
		if abs, err := filepath.Abs(cleaned); err == nil {
			cleaned = abs
		}
		var st os.FileInfo
		if info, err := os.Stat(cleaned); err == nil && info.IsDir() {
			st = info
		}
		if !dedup.add(cleaned, st) {
			return
		}
		dirs = append(dirs, cleaned)
	}

	if cfgDir := strings.TrimSpace(opts.ConfigDir); cfgDir != "" {
		addDir(filepath.Join(cfgDir, "plugins"))
	}
	if homeDir := strings.TrimSpace(opts.HomeDir); homeDir != "" {
		addDir(filepath.Join(homeDir, ".gemini", "config", "plugins"))
		for _, p := range discoverExtraAntigravityPluginDirs(homeDir) {
			addDir(p)
		}
	}
	if wsDir := strings.TrimSpace(opts.WorkspaceDir); wsDir != "" {
		addDir(filepath.Join(wsDir, ".agents", "plugins"))
	}
	if homeDir := strings.TrimSpace(opts.HomeDir); homeDir != "" {
		for _, p := range discoverSyncedHostPluginDirs(homeDir) {
			addDir(p)
		}
	}
	if execPath := strings.TrimSpace(opts.ExecPath); execPath != "" {
		if p, ok := discoverPluginDirFromExec(execPath); ok {
			addDir(p)
		}
	}
	return dirs
}

func discoverExtraAntigravityPluginDirs(homeDir string) []string {
	var out []string
	addIfDir := func(p string) {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			out = append(out, p)
		}
	}
	addIfDir(filepath.Join(homeDir, ".gemini", "antigravity", "plugins"))

	t3Root := filepath.Join(homeDir, ".t3", "userdata", "providers", "antigravity")
	entries, err := os.ReadDir(t3Root)
	if err != nil {
		return out
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})
	scanned := 0
	for _, ent := range entries {
		if scanned >= maxSyncedHostFiles {
			break
		}
		if !ent.IsDir() {
			continue
		}
		scanned++
		provDir := filepath.Join(t3Root, ent.Name())
		addIfDir(filepath.Join(provDir, "plugins"))
		addIfDir(filepath.Join(provDir, ".gemini", "config", "plugins"))
	}
	return out
}

func discoverSyncedHostPluginDirs(homeDir string) []string {
	regDir := filepath.Join(homeDir, ".agy-dart", "synced-hosts")
	entries, err := os.ReadDir(regDir)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})
	var out []string
	scanned := 0
	for _, ent := range entries {
		if scanned >= maxSyncedHostFiles {
			break
		}
		if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".json") {
			continue
		}
		scanned++
		data, ok := readBoundedFile(filepath.Join(regDir, ent.Name()), maxSyncedHostBytes)
		if !ok {
			continue
		}
		var doc struct {
			Target  string `json:"target"`
			Primary string `json:"primary"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			continue
		}
		for _, raw := range []string{doc.Target, doc.Primary} {
			p := strings.TrimSpace(raw)
			if p == "" {
				continue
			}
			parent := filepath.Dir(p)
			if parent != "" && parent != "." {
				out = append(out, parent)
			}
		}
	}
	return out
}

func discoverPluginDirFromExec(execPath string) (string, bool) {
	cur := filepath.Clean(execPath)
	if abs, err := filepath.Abs(cur); err == nil {
		cur = abs
	}
	for depth := 0; depth < 2; depth++ {
		parent := filepath.Dir(cur)
		if parent == "" || parent == cur {
			break
		}
		cur = parent
		if isAgyDartPluginRoot(cur) {
			pluginsDir := filepath.Dir(cur)
			if pluginsDir != "" && pluginsDir != cur {
				return pluginsDir, true
			}
		}
	}
	return "", false
}

func isAgyDartPluginRoot(dir string) bool {
	manifest := filepath.Join(dir, "plugin.json")
	st, err := os.Stat(manifest)
	if err != nil || st.IsDir() {
		return false
	}
	meta := readPluginMetaName(manifest)
	return meta == "agy-dart" || strings.EqualFold(filepath.Base(dir), "agy-dart")
}

func DetectToolLoadingFromMCPConfigs(pluginDirs []string) (mode string, ok bool) {
	for _, rawDir := range pluginDirs {
		dir := strings.TrimSpace(rawDir)
		if dir == "" {
			continue
		}
		cfgPath := filepath.Join(dir, "agy-dart", "mcp_config.json")
		data, readOK := readBoundedFile(cfgPath, maxMetadataBytes)
		if !readOK {
			continue
		}
		var doc struct {
			MCPServers map[string]struct {
				Tools map[string]struct {
					Eager bool `json:"eager"`
				} `json:"tools"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &doc); err != nil || len(doc.MCPServers) == 0 {
			continue
		}
		fastSrv, hasFast := doc.MCPServers["fast"]
		ctxSrv, hasCtx := doc.MCPServers["context"]
		if hasFast || hasCtx {
			for _, t := range ctxSrv.Tools {
				if t.Eager {
					return "eager", true
				}
			}
			for _, t := range fastSrv.Tools {
				if t.Eager {
					return "fast-eager", true
				}
			}
			return "lazy", true
		}

		uniSrv, hasUni := doc.MCPServers["agy-dart"]
		if !hasUni {
			uniSrv, hasUni = doc.MCPServers["unified"]
		}
		if !hasUni {
			continue
		}
		mode = "lazy"
		for name, t := range uniSrv.Tools {
			if !t.Eager {
				continue
			}
			if strings.HasPrefix(name, "ctx_") {
				return "eager", true
			}
			mode = "fast-eager"
		}
		return mode, true
	}
	return "", false
}

func ScanDirs(pluginsDirs ...string) []Warning {
	seenRoots := newPathDeduper()
	seenPlugins := newPathDeduper()
	var warnings []Warning

	for _, rawDir := range pluginsDirs {
		dir := strings.TrimSpace(rawDir)
		if dir == "" {
			continue
		}
		dirSt, dErr := os.Stat(dir)
		if dErr != nil || !dirSt.IsDir() {
			continue
		}
		if !seenRoots.add(dir, dirSt) {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			name := ent.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			subDir := filepath.Join(dir, name)
			st, sErr := os.Stat(subDir)
			if sErr != nil || !st.IsDir() {
				continue
			}
			if !seenPlugins.add(subDir, st) {
				continue
			}

			if w, ok := inspectPluginDir(subDir, name); ok {
				warnings = append(warnings, w)
			}
		}
	}

	sort.Slice(warnings, func(i, j int) bool {
		if warnings[i].Plugin != warnings[j].Plugin {
			return warnings[i].Plugin < warnings[j].Plugin
		}
		if warnings[i].Kind != warnings[j].Kind {
			return warnings[i].Kind < warnings[j].Kind
		}
		return warnings[i].Path < warnings[j].Path
	})
	return warnings
}

func inspectPluginDir(subDir, dirName string) (Warning, bool) {
	dirLower := strings.ToLower(strings.TrimSpace(dirName))
	metaLower := readPluginMetaName(filepath.Join(subDir, "plugin.json"))

	hasName := func(target string) bool {
		return dirLower == target || metaLower == target
	}
	if hasName("agy-dart") {
		return Warning{}, false
	}

	displayName := metaLower
	if displayName == "" {
		displayName = dirLower
	}
	absPath, err := filepath.Abs(subDir)
	if err != nil {
		absPath = filepath.Clean(subDir)
	}

	switch {
	case hasName("agy-fast"):
		return Warning{
			Plugin:         displayName,
			Severity:       SeverityHigh,
			Kind:           KindDuplicateFastMCPAndSessionStart,
			Path:           absPath,
			Reason:         "Overlaps agy-dart with 4-5 duplicate eager MCP tools and a duplicate SessionStart snapshot (~2,200+ wasted tokens per step plus extra resident memory).",
			Recommendation: "Disable or remove agy-fast; agy-dart already includes its batch tools.",
		}, true

	case hasName("context-mode") || hasName("antigravity-plugin-context-mode"):
		return Warning{
			Plugin:         displayName,
			Severity:       SeverityHigh,
			Kind:           KindDuplicateContextGuard,
			Path:           absPath,
			Reason:         "Duplicates PreToolUse interception and FTS5 context MCP services alongside agy-dart.",
			Recommendation: "Choose either agy-dart or context-mode instead of running both together.",
		}, true

	case hasName("tokless"):
		if !hasPreToolUseHook(filepath.Join(subDir, "hooks.json"), "tokless", metaLower, dirLower) {
			return Warning{}, false
		}
		return Warning{
			Plugin:         displayName,
			Severity:       SeverityMedium,
			Kind:           KindDuplicateReadGuardHook,
			Path:           absPath,
			Reason:         "hooks.json defines a PreToolUse hook (--with-guard), causing duplicate read_file PreToolUse interception alongside agy-dart.",
			Recommendation: "Switch tokless to CLI-only mode or disable --with-guard.",
		}, true

	default:
		return Warning{}, false
	}
}

func readPluginMetaName(path string) string {
	data, ok := readBoundedFile(path, maxMetadataBytes)
	if !ok {
		return ""
	}
	var doc struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(doc.Name))
}

func hasPreToolUseHook(hooksPath string, pluginKeys ...string) bool {
	data, ok := readBoundedFile(hooksPath, maxMetadataBytes)
	if !ok || len(bytes.TrimSpace(data)) == 0 {
		return false
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return false
	}
	if v, ok := root["PreToolUse"]; ok && isNonEmptyHookValue(v) {
		return true
	}
	allowedContainers := make(map[string]bool, 1+len(pluginKeys))
	allowedContainers["hooks"] = true
	for _, pk := range pluginKeys {
		if norm := strings.ToLower(strings.TrimSpace(pk)); norm != "" {
			allowedContainers[norm] = true
		}
	}
	for k, child := range root {
		if !allowedContainers[strings.ToLower(strings.TrimSpace(k))] {
			continue
		}
		obj, ok := child.(map[string]any)
		if !ok {
			continue
		}
		if v, exists := obj["PreToolUse"]; exists && isNonEmptyHookValue(v) {
			return true
		}
	}
	return false
}

func isNonEmptyHookValue(v any) bool {
	switch cur := v.(type) {
	case []any:
		return len(cur) > 0
	case map[string]any:
		return len(cur) > 0
	case string:
		return strings.TrimSpace(cur) != ""
	case bool:
		return cur
	default:
		return false
	}
}

func readBoundedFile(path string, limit int64) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() || st.Size() > limit {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, false
	}
	return data, true
}

func canonicalPathKey(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	canonical := abs
	if real, err := filepath.EvalSymlinks(abs); err == nil && real != "" {
		canonical = real
	}
	if runtime.GOOS == "windows" {
		return strings.ToLower(canonical)
	}
	return canonical
}
