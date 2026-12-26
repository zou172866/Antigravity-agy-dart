package archtest

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func repoRootDir(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return abs
}

func TestWebNoUnsafeHTML(t *testing.T) {
	root := repoRootDir(t)
	srcRoot := filepath.Join(root, "web", "src")

	type rule struct {
		name string
		re   *regexp.Regexp
	}
	forbidden := []rule{
		{"dangerouslySetInnerHTML", regexp.MustCompile(`\bdangerouslySetInnerHTML\b`)},
		{"innerHTML", regexp.MustCompile(`\binnerHTML\b`)},
		{"outerHTML", regexp.MustCompile(`\bouterHTML\b`)},
		{"insertAdjacentHTML", regexp.MustCompile(`\binsertAdjacentHTML\b`)},
		{"document.write", regexp.MustCompile(`\bdocument\.write(?:ln)?\b`)},
		{"eval", regexp.MustCompile(`\beval\s*\(`)},
		{"new Function", regexp.MustCompile(`\bnew\s+Function\b`)},
	}
	scanExts := map[string]bool{
		".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	}

	scanned := 0
	var violations []string
	scanFile := func(fullPath, relLabel string) error {
		scanned++
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			return err
		}
		lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		for i, line := range lines {
			for _, r := range forbidden {
				if r.re.MatchString(line) {
					violations = append(violations, relLabel+":"+itoa(i+1)+": forbidden "+r.name)
				}
			}
		}
		return nil
	}
	err := filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !scanExts[filepath.Ext(d.Name())] {
			return nil
		}
		rel, _ := filepath.Rel(filepath.Join(root, "web"), p)
		return scanFile(p, filepath.ToSlash(rel))
	})
	if err != nil {
		t.Fatalf("walk %s: %v", srcRoot, err)
	}
	macScriptPath := filepath.Join(root, "sidecars", "dashboard", "popout-island-mac.js")
	if err := scanFile(macScriptPath, "sidecars/dashboard/popout-island-mac.js"); err != nil {
		t.Fatalf("scan %s: %v", macScriptPath, err)
	}
	if scanned == 0 {
		t.Fatalf("expected web/src files to scan, found 0")
	}
	if len(violations) > 0 {
		t.Fatalf("unsafe HTML API violations:\n  %s", strings.Join(violations, "\n  "))
	}
}

func TestWebCSSVarsAndLayerOrder(t *testing.T) {
	root := repoRootDir(t)
	srcRoot := filepath.Join(root, "web", "src")

	var cssFiles []string
	err := filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && filepath.Ext(d.Name()) == ".css" {
			cssFiles = append(cssFiles, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", srcRoot, err)
	}
	sort.Strings(cssFiles)
	if len(cssFiles) == 0 {
		t.Fatalf("no CSS files found under %s", srcRoot)
	}

	declRE := regexp.MustCompile(`(--[a-zA-Z0-9_-]+)\s*:`)
	useRE := regexp.MustCompile(`var\(\s*(--[a-zA-Z0-9_-]+)\s*(,)?`)

	declared := make(map[string]bool)
	contents := make(map[string]string, len(cssFiles))
	for _, f := range cssFiles {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		txt := string(raw)
		contents[f] = txt
		for _, m := range declRE.FindAllStringSubmatch(txt, -1) {
			declared[m[1]] = true
		}
	}

	var violations []string
	for _, f := range cssFiles {
		rel, _ := filepath.Rel(filepath.Join(root, "web"), f)
		rel = filepath.ToSlash(rel)
		lines := strings.Split(strings.ReplaceAll(contents[f], "\r\n", "\n"), "\n")
		for i, line := range lines {
			for _, m := range useRE.FindAllStringSubmatch(line, -1) {
				name := m[1]
				hasFallback := m[2] != ""
				if declared[name] {
					continue
				}
				if rel == "src/diagnostics/diagnostics.css" && strings.HasPrefix(name, "--color-") && hasFallback {
					continue
				}
				violations = append(violations, rel+":"+itoa(i+1)+": undefined CSS custom property "+name)
			}
		}
	}

	indexCSSPath := filepath.Join(srcRoot, "dashboard", "styles", "index.css")
	indexRaw, err := os.ReadFile(indexCSSPath)
	if err != nil {
		t.Fatalf("read %s: %v", indexCSSPath, err)
	}
	layerRE := regexp.MustCompile(`@layer\s+([^;]+);`)
	lm := layerRE.FindStringSubmatch(string(indexRaw))
	if len(lm) < 2 {
		violations = append(violations, "src/dashboard/styles/index.css: missing top-level @layer order declaration")
	} else {
		var layers []string
		for _, part := range strings.Split(lm[1], ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				layers = append(layers, trimmed)
			}
		}
		idxComp, idxPal, idxPop := indexOf(layers, "components"), indexOf(layers, "palettes"), indexOf(layers, "popout")
		if idxComp < 0 || idxPal < 0 || idxPop < 0 || !(idxComp < idxPal && idxPal < idxPop) {
			violations = append(violations, "src/dashboard/styles/index.css: invalid @layer order (require components < palettes < popout)")
		}
	}

	if len(violations) > 0 {
		t.Fatalf("CSS variable / layer audit failed:\n  %s", strings.Join(violations, "\n  "))
	}
}

func TestWebLockfileAndNoticesAudit(t *testing.T) {
	root := repoRootDir(t)
	webDir := filepath.Join(root, "web")
	lockPath := filepath.Join(webDir, "bun.lock")
	pkgPath := filepath.Join(webDir, "package.json")
	noticesPath := filepath.Join(root, "THIRD_PARTY_NOTICES.md")

	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("missing required lockfile %s: %v", lockPath, err)
	}
	for _, forbiddenLock := range []string{"package-lock.json", "yarn.lock", "pnpm-lock.yaml"} {
		if _, err := os.Stat(filepath.Join(webDir, forbiddenLock)); err == nil {
			t.Fatalf("forbidden duplicate lockfile found: web/%s", forbiddenLock)
		}
	}

	pkgRaw, err := os.ReadFile(pkgPath)
	if err != nil {
		t.Fatalf("read web/package.json: %v", err)
	}
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(pkgRaw, &pkg); err != nil {
		t.Fatalf("parse web/package.json: %v", err)
	}

	lockRaw, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatalf("read web/bun.lock: %v", err)
	}
	var lock struct {
		Workspaces map[string]struct {
			Dependencies    map[string]string `json:"dependencies"`
			DevDependencies map[string]string `json:"devDependencies"`
		} `json:"workspaces"`
		Packages map[string]json.RawMessage `json:"packages"`
	}
	if err := json.Unmarshal([]byte(stripJSONCTrailingCommas(string(lockRaw))), &lock); err != nil {
		t.Fatalf("parse web/bun.lock: %v", err)
	}

	noticesRaw, err := os.ReadFile(noticesPath)
	if err != nil {
		t.Fatalf("read THIRD_PARTY_NOTICES.md: %v", err)
	}
	noticesLower := strings.ToLower(string(noticesRaw))

	rootWS := lock.Workspaces[""]
	for name := range pkg.Dependencies {
		if _, ok := rootWS.Dependencies[name]; !ok {
			t.Errorf("runtime dependency %q missing from web/bun.lock workspaces[''].dependencies", name)
		}
		if _, ok := lock.Packages[name]; !ok {
			t.Errorf("runtime dependency %q missing from web/bun.lock packages", name)
		}
		if !strings.Contains(noticesLower, strings.ToLower(name)) {
			t.Errorf("bundled runtime dependency %q is not attributed in THIRD_PARTY_NOTICES.md", name)
		}
	}
	for name := range pkg.DevDependencies {
		if _, ok := rootWS.DevDependencies[name]; !ok {
			t.Errorf("dev dependency %q missing from web/bun.lock workspaces[''].devDependencies", name)
		}
		if _, ok := lock.Packages[name]; !ok {
			t.Errorf("dev dependency %q missing from web/bun.lock packages", name)
		}
	}

	// When web/node_modules is installed (dev / CI verify-ui), run full two-tier transitive license audit.
	nodeModulesDir := filepath.Join(webDir, "node_modules")
	if st, err := os.Stat(nodeModulesDir); err == nil && st.IsDir() {
		auditInstalledWebLicenses(t, nodeModulesDir, pkg.Dependencies, pkg.DevDependencies, noticesLower)
	}
}

type npmPkgInfo struct {
	Name    string
	Version string
	License string
	Deps    []string
}

func auditInstalledWebLicenses(t *testing.T, nodeModulesDir string, rootDeps, rootDevDeps map[string]string, noticesLower string) {
	t.Helper()
	installed := make(map[string][]npmPkgInfo)
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, ent := range entries {
			if ent.Name() == ".bin" {
				continue
			}
			full := filepath.Join(dir, ent.Name())
			info, err := os.Stat(full)
			if err != nil || !info.IsDir() {
				continue
			}
			if strings.HasPrefix(ent.Name(), "@") {
				walk(full)
				continue
			}
			pkgFile := filepath.Join(full, "package.json")
			if raw, err := os.ReadFile(pkgFile); err == nil {
				var p struct {
					Name         string            `json:"name"`
					Version      string            `json:"version"`
					License      json.RawMessage   `json:"license"`
					Licenses     []json.RawMessage `json:"licenses"`
					Dependencies map[string]string `json:"dependencies"`
				}
				if json.Unmarshal(raw, &p) == nil && p.Name != "" {
					deps := make([]string, 0, len(p.Dependencies))
					for d := range p.Dependencies {
						deps = append(deps, d)
					}
					installed[p.Name] = append(installed[p.Name], npmPkgInfo{
						Name:    p.Name,
						Version: p.Version,
						License: normalizeNPMLicense(p.License, p.Licenses),
						Deps:    deps,
					})
				}
			}
			nested := filepath.Join(full, "node_modules")
			if st, err := os.Stat(nested); err == nil && st.IsDir() {
				walk(nested)
			}
		}
	}
	walk(nodeModulesDir)

	if len(installed) == 0 {
		t.Fatalf("web/node_modules exists but contains no packages")
	}
	for name := range rootDeps {
		if len(installed[name]) == 0 {
			t.Errorf("direct runtime dep %q missing from web/node_modules", name)
		}
	}
	for name := range rootDevDeps {
		if len(installed[name]) == 0 {
			t.Errorf("direct dev dep %q missing from web/node_modules", name)
		}
	}

	runtimeSet := make(map[string]bool)
	queue := make([]string, 0, len(rootDeps))
	for name := range rootDeps {
		queue = append(queue, name)
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if runtimeSet[name] {
			continue
		}
		runtimeSet[name] = true
		if len(installed[name]) == 0 {
			t.Errorf("runtime dependency %q is not installed in web/node_modules", name)
			continue
		}
		for _, inst := range installed[name] {
			for _, child := range inst.Deps {
				if !runtimeSet[child] {
					queue = append(queue, child)
				}
			}
		}
	}

	runtimeAllowed := map[string]bool{
		"MIT": true, "BSD-2-Clause": true, "BSD-3-Clause": true, "ISC": true, "0BSD": true,
	}
	devAllowed := map[string]bool{
		"MIT": true, "MIT-0": true, "BSD-2-Clause": true, "BSD-3-Clause": true,
		"ISC": true, "0BSD": true, "Unlicense": true, "CC0-1.0": true, "CC-BY-4.0": true, "Apache-2.0": true,
	}
	forbiddenLicRE := regexp.MustCompile(`(?i)\b(A?GPL|LGPL|BUSL|BSL|ELV2|ELASTIC|MPL|SSPL|CPAL|OSL|EPL|CDDL)\b`)

	names := make([]string, 0, len(installed))
	for n := range installed {
		names = append(names, n)
	}
	sort.Strings(names)

	var errs []string
	for _, name := range names {
		isRuntime := runtimeSet[name]
		for _, inst := range installed[name] {
			if inst.License == "" {
				errs = append(errs, name+"@"+inst.Version+": missing license metadata")
				continue
			}
			if isRuntime {
				if !isAllowedSPDX(inst.License, runtimeAllowed, forbiddenLicRE) {
					errs = append(errs, name+"@"+inst.Version+": runtime license "+inst.License+" not strictly MIT/BSD/ISC/0BSD")
					continue
				}
				if !strings.Contains(noticesLower, strings.ToLower(name)) {
					errs = append(errs, name+"@"+inst.Version+": runtime dep not attributed in THIRD_PARTY_NOTICES.md")
				}
			} else {
				if !isAllowedSPDX(inst.License, devAllowed, forbiddenLicRE) {
					errs = append(errs, name+"@"+inst.Version+": dev license "+inst.License+" not in dev allowlist")
				}
			}
		}
	}
	if len(errs) > 0 {
		t.Fatalf("web two-tier license audit failed:\n  %s", strings.Join(errs, "\n  "))
	}
}

func normalizeNPMLicense(raw json.RawMessage, multi []json.RawMessage) string {
	if len(raw) > 0 {
		var s string
		if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		var obj struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &obj) == nil && strings.TrimSpace(obj.Type) != "" {
			return strings.TrimSpace(obj.Type)
		}
	}
	var types []string
	for _, entry := range multi {
		var s string
		if json.Unmarshal(entry, &s) == nil && strings.TrimSpace(s) != "" {
			types = append(types, strings.TrimSpace(s))
			continue
		}
		var obj struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(entry, &obj) == nil && strings.TrimSpace(obj.Type) != "" {
			types = append(types, strings.TrimSpace(obj.Type))
		}
	}
	return strings.Join(types, " OR ")
}

func isAllowedSPDX(expr string, allowed map[string]bool, forbidden *regexp.Regexp) bool {
	tokens := tokenizeSPDX(expr)
	if len(tokens) == 0 {
		return false
	}
	p := spdxParser{tokens: tokens, allowed: allowed, forbidden: forbidden}
	val, ok := p.parseOr()
	if !ok || p.pos != len(p.tokens) {
		return false
	}
	return val
}

func tokenizeSPDX(expr string) []string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(expr); i++ {
		ch := expr[i]
		switch ch {
		case '(', ')':
			flush()
			tokens = append(tokens, string(ch))
		case ' ', '\t', '\r', '\n':
			flush()
		default:
			cur.WriteByte(ch)
		}
	}
	flush()
	return tokens
}

type spdxParser struct {
	tokens    []string
	pos       int
	allowed   map[string]bool
	forbidden *regexp.Regexp
}

func (p *spdxParser) peek() string {
	if p.pos >= len(p.tokens) {
		return ""
	}
	return p.tokens[p.pos]
}

func (p *spdxParser) parseOr() (bool, bool) {
	val, ok := p.parseAnd()
	if !ok {
		return false, false
	}
	for strings.EqualFold(p.peek(), "OR") {
		p.pos++
		rhs, ok := p.parseAnd()
		if !ok {
			return false, false
		}
		val = val || rhs
	}
	return val, true
}

func (p *spdxParser) parseAnd() (bool, bool) {
	val, ok := p.parsePrimary()
	if !ok {
		return false, false
	}
	for strings.EqualFold(p.peek(), "AND") {
		p.pos++
		rhs, ok := p.parsePrimary()
		if !ok {
			return false, false
		}
		val = val && rhs
	}
	return val, true
}

func (p *spdxParser) parsePrimary() (bool, bool) {
	tok := p.peek()
	if tok == "" || tok == ")" || strings.EqualFold(tok, "AND") || strings.EqualFold(tok, "OR") || strings.EqualFold(tok, "WITH") {
		return false, false
	}
	if tok == "(" {
		p.pos++
		val, ok := p.parseOr()
		if !ok || p.peek() != ")" {
			return false, false
		}
		p.pos++
		return val, true
	}
	atom := tok
	p.pos++
	if strings.EqualFold(p.peek(), "WITH") {
		p.pos++
		exc := p.peek()
		if exc == "" || exc == "(" || exc == ")" || strings.EqualFold(exc, "AND") || strings.EqualFold(exc, "OR") || strings.EqualFold(exc, "WITH") {
			return false, false
		}
		p.pos++
		atom = atom + " WITH " + exc
	}
	if p.forbidden != nil && p.forbidden.MatchString(atom) {
		return false, true
	}
	return p.allowed[atom], true
}

func stripJSONCTrailingCommas(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	inString := false
	escaped := false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if inString {
			b.WriteByte(ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
			b.WriteByte(ch)
			continue
		}
		if ch == ',' {
			j := i + 1
			for j < len(raw) && (raw[j] == ' ' || raw[j] == '\t' || raw[j] == '\r' || raw[j] == '\n') {
				j++
			}
			if j < len(raw) && (raw[j] == '}' || raw[j] == ']') {
				continue
			}
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func indexOf(slice []string, target string) int {
	for i, s := range slice {
		if s == target {
			return i
		}
	}
	return -1
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestIsAllowedSPDX(t *testing.T) {
	runtimeAllowed := map[string]bool{
		"MIT": true, "BSD-2-Clause": true, "BSD-3-Clause": true, "ISC": true, "0BSD": true,
	}
	devAllowed := map[string]bool{
		"MIT": true, "MIT-0": true, "BSD-2-Clause": true, "BSD-3-Clause": true,
		"ISC": true, "0BSD": true, "Unlicense": true, "CC0-1.0": true, "CC-BY-4.0": true, "Apache-2.0": true,
	}
	forbidden := regexp.MustCompile(`(?i)\b(A?GPL|LGPL|BUSL|BSL|ELV2|ELASTIC|MPL|SSPL|CPAL|OSL|EPL|CDDL)\b`)

	cases := []struct {
		expr    string
		allowed map[string]bool
		want    bool
	}{
		{"MIT", runtimeAllowed, true},
		{"GPL-3.0-only", runtimeAllowed, false},
		{"MIT OR GPL-3.0", runtimeAllowed, true},
		{"MIT OR GPL-3.0", devAllowed, true},
		{"(MIT OR WTFPL) AND Apache-2.0", runtimeAllowed, false},
		{"(MIT OR WTFPL) AND Apache-2.0", devAllowed, true},
		{"(MIT OR GPL-3.0) AND WTFPL", devAllowed, false},
		{"MIT AND GPL-3.0", devAllowed, false},
		{"MIT AND (BSD-3-Clause OR WTFPL)", runtimeAllowed, true},
		{"Apache-2.0 AND (MIT OR GPL-3.0)", runtimeAllowed, false},
		{"Apache-2.0 AND (MIT OR GPL-3.0)", devAllowed, true},
		{"MIT WITH LLVM-exception", runtimeAllowed, false},
		{"(MIT OR BSD-3-Clause", runtimeAllowed, false},
		{"MIT AND", runtimeAllowed, false},
		{"", runtimeAllowed, false},
	}
	for _, tc := range cases {
		if got := isAllowedSPDX(tc.expr, tc.allowed, forbidden); got != tc.want {
			t.Errorf("isAllowedSPDX(%q) = %v, want %v", tc.expr, got, tc.want)
		}
	}
}
