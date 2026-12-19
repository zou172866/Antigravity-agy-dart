package store

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

var (
	checkDirPrefixRE = regexp.MustCompile(`^cwd:(?:[0-9a-f]{32}|unknown):`)
	testRunnerCmdRE  = regexp.MustCompile(`(?i)\b(?:vitest|jest|pytest|mocha|ava|playwright|cypress|unittest|rspec|phpunit|ctest|node\s+--test|cargo\s+test|go\s+test|dotnet\s+test|bun\s+test|npm\s+(?:t|test|run\s+[a-z0-9_.:/-]*test[a-z0-9_.:/-]*)|pnpm\s+(?:run\s+)?[a-z0-9_.:/-]*test[a-z0-9_.:/-]*|yarn\s+(?:run\s+)?[a-z0-9_.:/-]*test[a-z0-9_.:/-]*)\b`)
	buildCheckKindRE = regexp.MustCompile(`(?i)\b(?:build|bundle|compile|tsc|vue-tsc|svelte-check|typecheck|type-check|lint|eslint|oxlint|biome|ruff|flake8|mypy|pyright|basedpyright|pylint|stylelint|shellcheck|clippy|vet|webpack|rollup|tsup|esbuild|vite\s+build|electron-vite\s+build|next\s+build|nuxt\s+build|astro\s+build|cargo\s+(?:build|check|clippy)|go\s+(?:build|vet)|dotnet\s+build|gradle\s+build|mvn\s+(?:compile|package))\b`)
	testOverrideRE   = regexp.MustCompile(`(?i)\b(?:vitest|jest|pytest|mocha|ava|playwright|cypress|unittest|rspec|phpunit|node\s+--test|npm\s+(?:t|test))\b`)
)

func classifyCheckKind(name, cmd string) string {
	combined := strings.TrimSpace(name + " " + cmd)
	if combined == "" {
		return "check"
	}
	if testRunnerCmdRE.MatchString(cmd) {
		return "test"
	}
	if buildCheckKindRE.MatchString(combined) && !testOverrideRE.MatchString(combined) {
		return "build"
	}
	return "check"
}

func normalizeCheckPath(raw string) string {
	text := strings.TrimSpace(raw)
	if len(text) >= 7 && strings.EqualFold(text[:7], "file://") {
		if u, err := url.Parse(text); err == nil && u.Path != "" {
			p := u.Path
			if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
				p = p[1:]
			}
			text = filepath.FromSlash(p)
		}
	}
	if text == "~" || strings.HasPrefix(text, "~/") || strings.HasPrefix(text, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if text == "~" {
				return home
			}
			return filepath.Join(home, text[2:])
		}
	}
	return text
}

func checkDirectoryKey(raw, base string) string {
	child := normalizeCheckPath(raw)
	if m := checkDirPrefixRE.FindString(child); m != "" && len(m) == len(child) {
		return m
	}
	baseTrim := normalizeCheckPath(base)
	if child == "" && baseTrim == "" {
		return ""
	}
	var dir string
	switch {
	case child == "":
		dir = filepath.Clean(baseTrim)
	case filepath.IsAbs(child):
		dir = filepath.Clean(child)
	case baseTrim != "":
		dir = filepath.Clean(filepath.Join(baseTrim, child))
	default:
		dir = filepath.Clean(child)
	}
	volRootLen := len(filepath.VolumeName(dir)) + 1
	if len(dir) > volRootLen {
		dir = strings.TrimRight(dir, `/\`)
	}
	if runtime.GOOS == "windows" {
		dir = strings.ToLower(dir)
	}
	if dir == "." || dir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(dir))
	return "cwd:" + hex.EncodeToString(sum[:])[:32] + ":"
}

func splitCheckTokens(s string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else if ch == '\\' && quote == '"' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
				i++
				cur.WriteByte(s[i])
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func normalizeTargetToken(tok string) string {
	s := strings.ReplaceAll(strings.TrimSpace(tok), "\\", "/")
	for strings.HasPrefix(s, "./") {
		s = s[2:]
	}
	s = path.Clean(s)
	if s == "." {
		return ""
	}
	if runtime.GOOS == "windows" {
		s = strings.ToLower(s)
	}
	return s
}

func sortedUnique(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, it := range items {
		if it == "" || seen[it] {
			continue
		}
		seen[it] = true
		out = append(out, it)
	}
	sort.Strings(out)
	return out
}

func formatTargets(rest []string, skip func(string) bool) string {
	var targets []string
	for _, t := range rest {
		if skip != nil && skip(t) {
			continue
		}
		if nt := normalizeTargetToken(t); nt != "" {
			targets = append(targets, nt)
		}
	}
	if u := sortedUnique(targets); len(u) > 0 {
		return strings.Join(u, "|")
	}
	return "*"
}

func splitLegacyLabel(label, fallbackName, fallbackCmd string) (string, string) {
	lCmd := label
	lName := fallbackName
	if strings.HasPrefix(label, "name:") {
		lName = strings.TrimPrefix(label, "name:")
		lCmd = ""
	}
	if lCmd == "" {
		lCmd = fallbackCmd
	}
	return lName, lCmd
}

func buildCheckKey(kind, name, cmd, cwd, worktree string) string {
	normCmd := strings.Join(strings.Fields(strings.TrimSpace(cmd)), " ")
	normName := strings.TrimSpace(name)
	effKind := kind
	if normCmd != "" || normName != "" {
		effKind = classifyCheckKind(normName, normCmd)
	}
	if effKind == "" {
		effKind = "check"
	}
	dirKey := checkDirectoryKey(cwd, worktree)

	toks := splitCheckTokens(normCmd)
	tool := ""
	selection := "*"
	if len(toks) > 0 {
		head := strings.ToLower(path.Base(strings.ReplaceAll(toks[0], "\\", "/")))
		head = strings.TrimSuffix(head, ".exe")
		head = strings.TrimSuffix(head, ".cmd")
		rest := toks[1:]

		switch head {
		case "node":
			tool = "node"
			for _, t := range rest {
				if t == "--test" {
					tool = "node-test"
					break
				}
			}
			selection = formatTargets(rest, func(t string) bool {
				return t == "--test" || strings.HasPrefix(t, "-")
			})
		case "go":
			if len(rest) > 0 && (rest[0] == "test" || rest[0] == "build" || rest[0] == "vet") {
				tool = "go-" + rest[0]
				selection = formatTargets(rest[1:], func(t string) bool {
					return strings.HasPrefix(t, "-") || t == "./..." || t == "."
				})
			}
		case "npm", "pnpm", "yarn", "bun":
			sub := ""
			idx := 0
			if idx < len(rest) && !strings.HasPrefix(rest[idx], "-") {
				sub = strings.ToLower(rest[idx])
				idx++
			}
			switch sub {
			case "t", "test":
				tool = "pkg-test"
			case "build":
				tool = "pkg-build"
			case "run":
				if idx < len(rest) {
					tool = "pkg-script"
					selection = "script:" + rest[idx]
				}
			}
		case "pytest":
			tool = "pytest"
			selection = formatTargets(rest, func(t string) bool {
				return strings.HasPrefix(t, "-")
			})
		}

		if tool == "" {
			tool = head
			selection = strings.Join(toks[1:], " ")
			if selection == "" {
				selection = "*"
			}
		}
	} else {
		tool = "named"
		if normName != "" {
			selection = strings.ToLower(normName)
		}
	}
	return dirKey + effKind + ":" + tool + ":" + selection
}

func canonicalizeCheckKey(existingKey, fallbackKind, name, cmd, cwd, worktree string) string {
	k := strings.TrimSpace(existingKey)
	if checkDirPrefixRE.MatchString(k) {
		return k
	}
	if parts := strings.SplitN(k, "|", 3); len(parts) == 3 {
		legacyKind, legacyDir, legacyLabel := parts[0], parts[1], parts[2]
		if legacyKind == "test" || legacyKind == "build" || legacyKind == "check" {
			lName, lCmd := splitLegacyLabel(legacyLabel, name, cmd)
			return buildCheckKey(legacyKind, lName, lCmd, legacyDir, "")
		}
	}
	if parts := strings.SplitN(k, "|", 2); len(parts) == 2 && (parts[0] == "test" || parts[0] == "build" || parts[0] == "check") {
		lName, lCmd := splitLegacyLabel(parts[1], name, cmd)
		return buildCheckKey(parts[0], lName, lCmd, cwd, worktree)
	}
	if cmd != "" || name != "" {
		return buildCheckKey(fallbackKind, name, cmd, cwd, worktree)
	}
	return k
}
