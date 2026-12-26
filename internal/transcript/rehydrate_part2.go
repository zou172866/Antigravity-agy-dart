package transcript

import (
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

func normalizeCandidatePath(rawPath, wsRoot, cwdDir string) (absPath, displayPath, normKey string) {
	p := cleanRawArgPath(rawPath)
	if p == "" {
		return "", "", ""
	}
	base := cwdDir
	if base == "" {
		base = wsRoot
	}
	absPath = resolveWithBase(p, base)
	displayPath = filepath.ToSlash(absPath)
	if wsRoot != "" {
		wsAbs := resolveAbsOrEmpty(wsRoot)
		candAbs := resolveAbsOrEmpty(absPath)
		if wsAbs != "" && candAbs != "" && pathutil.Contains(wsAbs, candAbs) {
			if rel, err := filepath.Rel(string(wsAbs), string(candAbs)); err == nil && !strings.HasPrefix(rel, "..") {
				displayPath = filepath.ToSlash(rel)
			}
		}
	}
	normKey = canonicalPathKey(absPath)
	return absPath, displayPath, normKey
}

func canonicalPathKey(p string) string {
	if p == "" {
		return ""
	}
	slashed := filepath.ToSlash(filepath.Clean(p))
	if runtime.GOOS == "windows" {
		return strings.ToLower(slashed)
	}
	return slashed
}

func buildNativeInjectedKeys(wsRoot, cwdDir string) map[string]bool {
	keys := make(map[string]bool)
	addDir := func(dir string) {
		if dir == "" {
			return
		}
		for _, name := range []string{"AGENTS.md", "GEMINI.md"} {
			keys[strings.ToLower(filepath.ToSlash(filepath.Clean(filepath.Join(dir, name))))] = true
		}
	}
	if wsRoot != "" {
		addDir(wsRoot)
	}
	cur := cwdDir
	for i := 0; i < 32 && cur != ""; i++ {
		addDir(cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return keys
}

func isBuiltinSkillPath(absPath, displayPath string) bool {
	for _, p := range []string{absPath, displayPath} {
		sl := strings.ToLower(strings.ReplaceAll(p, `\`, `/`))
		if strings.Contains(sl, "/builtin/skills/") || strings.Contains(sl, "/builtin/plugins/") {
			return true
		}
	}
	return false
}

func isActiveSkillPath(absPath, displayPath string) bool {
	if isBuiltinSkillPath(absPath, displayPath) {
		return false
	}
	for _, p := range []string{absPath, displayPath} {
		if p == "" {
			continue
		}
		sl := strings.ToLower(strings.ReplaceAll(p, `\`, `/`))
		base := path.Base(sl)
		if base == "skill.md" {
			return true
		}
		if strings.HasSuffix(sl, ".md") {
			if strings.Contains(sl, "/.agents/harness/") || strings.HasPrefix(sl, ".agents/harness/") {
				return true
			}
			if (strings.Contains(sl, "/.agents/skills/") || strings.HasPrefix(sl, ".agents/skills/")) &&
				strings.Contains(sl, "/playbooks/") {
				return true
			}
			if (strings.Contains(sl, "/.claude/skills/") || strings.HasPrefix(sl, ".claude/skills/")) &&
				base == "skill.md" {
				return true
			}
		}
	}
	return false
}

func isActiveArtifactPath(absPath, displayPath string) bool {
	sl := strings.ToLower(strings.ReplaceAll(absPath, `\`, `/`))
	if !strings.HasSuffix(sl, ".md") {
		return false
	}
	if strings.Contains(sl, "/brain/") && !strings.Contains(sl, "/.system_generated/") {
		return true
	}
	base := path.Base(strings.ToLower(strings.ReplaceAll(displayPath, `\`, `/`)))
	switch base {
	case "plan.md", "spec.md", "task.md", "walkthrough.md", "implementation_plan.md":
		return true
	}
	return false
}

var sourceCodeExtensions = map[string]bool{
	".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".py": true, ".rs": true, ".java": true, ".kt": true, ".kts": true,
	".c": true, ".cc": true, ".cpp": true, ".cxx": true, ".h": true, ".hpp": true, ".cs": true,
	".rb": true, ".php": true, ".swift": true, ".scala": true, ".zig": true, ".lua": true,
	".sh": true, ".bash": true, ".zsh": true, ".ps1": true, ".bat": true, ".cmd": true,
	".md": true, ".mdx": true, ".rst": true, ".txt": true,
	".html": true, ".htm": true, ".css": true, ".scss": true, ".less": true,
	".sql": true, ".proto": true, ".graphql": true, ".tla": true, ".cfg": true, ".lean": true,
}

var binaryFileExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".ico": true, ".bmp": true,
	".pdf": true, ".zip": true, ".tar": true, ".gz": true, ".tgz": true, ".7z": true, ".rar": true,
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".bin": true, ".wasm": true,
	".db": true, ".sqlite": true, ".sqlite3": true, ".db-wal": true, ".db-shm": true,
	".jar": true, ".class": true, ".pyc": true, ".pyo": true, ".o": true, ".a": true, ".obj": true,
	".mp3": true, ".mp4": true, ".wav": true, ".avi": true, ".mov": true, ".webm": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
}

func isSensitiveRehydratePath(p string) bool {
	if p == "" {
		return false
	}
	if security.IsSensitivePath(p) {
		return true
	}
	sl := strings.ToLower(strings.ReplaceAll(p, `\`, `/`))
	for _, dirSeg := range []string{"/.ssh/", "/.aws/", "/.gnupg/", "/secrets/"} {
		if strings.Contains(sl, dirSeg) {
			return true
		}
	}
	for _, prefixSeg := range []string{".ssh/", ".aws/", ".gnupg/", "secrets/"} {
		if strings.HasPrefix(sl, prefixSeg) {
			return true
		}
	}
	base := path.Base(sl)
	switch base {
	case "auth.json", "token.json", "tokens.json", "cookies.json":
		return true
	}
	ext := path.Ext(base)
	if !sourceCodeExtensions[ext] {
		if strings.Contains(base, "secret") || strings.Contains(base, "credential") || strings.Contains(base, "private_key") {
			return true
		}
	}
	return false
}

func shouldAlwaysSkipPath(absPath, displayPath string, nativeInjectedKeys map[string]bool) bool {
	if isSensitiveRehydratePath(absPath) || isSensitiveRehydratePath(displayPath) {
		return true
	}
	slAbs := strings.ToLower(strings.ReplaceAll(absPath, `\`, `/`))
	slDisp := strings.ToLower(strings.ReplaceAll(displayPath, `\`, `/`))

	if nativeInjectedKeys[slAbs] {
		return true
	}
	base := path.Base(slDisp)
	if (base == "agents.md" || base == "gemini.md") && (slDisp == base || len(nativeInjectedKeys) == 0) {
		return true
	}
	if strings.HasPrefix(base, "transcript") && strings.HasSuffix(base, ".jsonl") {
		return true
	}
	if binaryFileExtensions[path.Ext(base)] {
		return true
	}
	return false
}

func isPrecisionConfigFile(displayPath string) bool {
	sl := strings.ToLower(strings.ReplaceAll(displayPath, `\`, `/`))
	base := path.Base(sl)
	switch base {
	case "go.mod", "package.json", "pyproject.toml", "cargo.toml", "makefile", "dockerfile", "schema.sql":
		return true
	}
	ext := path.Ext(base)
	switch ext {
	case ".yaml", ".yml", ".toml", ".tla", ".cfg":
		return true
	}
	if strings.HasSuffix(base, ".md") && (strings.Contains(base, "plan") || strings.Contains(base, "spec")) {
		return true
	}
	return false
}

func lookupSnapshotHash(hashes map[string]string, absPath, displayPath string) (string, bool) {
	if len(hashes) == 0 {
		return "", false
	}
	for _, cand := range []string{absPath, displayPath} {
		if cand == "" {
			continue
		}
		if h, ok := hashes[cand]; ok && h != "" {
			return h, true
		}
		k := canonicalPathKey(cand)
		if h, ok := hashes[k]; ok && h != "" {
			return h, true
		}
		lower := strings.ToLower(filepath.ToSlash(cand))
		if h, ok := hashes[lower]; ok && h != "" {
			return h, true
		}
	}
	return "", false
}
