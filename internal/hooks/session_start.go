package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/ignore"
	"agy-dart/internal/outline"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

const (
	maintenanceTTLMs   = 24 * 60 * 60 * 1000
	startupMaxChars    = 800
	startupGitTimeout  = 800 * time.Millisecond
	ruleFileMaxBytes   = 24000
	maxRuleScanEntries = 32
	layoutLabel        = "Layout: "
	layoutMaxItems     = 12
	layoutMaxLineLen   = 160
)

var (
	codeSubdirs = map[string]struct{}{
		"src":      {},
		"cmd":      {},
		"internal": {},
		"pkg":      {},
		"lib":      {},
		"app":      {},
		"apps":     {},
		"packages": {},
		"tests":    {},
		"test":     {},
		"scripts":  {},
		"web":      {},
		"native":   {},
	}
	codeFileExts = map[string]struct{}{
		".go":      {},
		".ts":      {},
		".tsx":     {},
		".js":      {},
		".jsx":     {},
		".mjs":     {},
		".cjs":     {},
		".py":      {},
		".pyi":     {},
		".rs":      {},
		".java":    {},
		".kt":      {},
		".kts":     {},
		".c":       {},
		".cc":      {},
		".cpp":     {},
		".cxx":     {},
		".h":       {},
		".hpp":     {},
		".cs":      {},
		".rb":      {},
		".php":     {},
		".swift":   {},
		".dart":    {},
		".vue":     {},
		".svelte":  {},
		".scala":   {},
		".zig":     {},
		".lua":     {},
		".sh":      {},
		".ps1":     {},
		".sql":     {},
		".proto":   {},
		".graphql": {},
		".gql":     {},
		".tf":      {},
	}
	codeBuildFiles = map[string]struct{}{
		"Makefile":            {},
		"Dockerfile":          {},
		"Containerfile":       {},
		"CMakeLists.txt":      {},
		"justfile":            {},
		"Taskfile.yml":        {},
		"meson.build":         {},
		"pom.xml":             {},
		"build.gradle":        {},
		"build.gradle.kts":    {},
		"settings.gradle":     {},
		"settings.gradle.kts": {},
		"composer.json":       {},
		"Gemfile":             {},
		"mix.exs":             {},
		"Package.swift":       {},
		"pubspec.yaml":        {},
		"build.zig":           {},
		"build.sbt":           {},
		"stack.yaml":          {},
		"flake.nix":           {},
		"tsconfig.json":       {},
		"deno.json":           {},
		"deno.jsonc":          {},
		"bun.lock":            {},
		"bun.lockb":           {},
		"package.json":        {},
		"go.mod":              {},
		"pyproject.toml":      {},
		"Cargo.toml":          {},
	}
	codeProjExts = map[string]struct{}{
		".sln":         {},
		".csproj":      {},
		".fsproj":      {},
		".vbproj":      {},
		".cabal":       {},
		".xcodeproj":   {},
		".xcworkspace": {},
	}
	skipNonCodeSubdirs = map[string]struct{}{
		"node_modules": {},
		"vendor":       {},
		"dist":         {},
		"build":        {},
		"target":       {},
		"assets":       {},
		"images":       {},
		"img":          {},
		"media":        {},
		"attachments":  {},
		"static":       {},
		"public":       {},
		"uploads":      {},
	}
)

const (
	maxNonCodeScanDepth   = 2
	maxNonCodeScanDirs    = 16
	maxNonCodeScanEntries = 128
)

type sessionStartHandler struct{}

func (sessionStartHandler) Gate(_ *Runtime) Step[SessionVerdict] {
	return Continue[SessionVerdict]()
}

func (sessionStartHandler) Fast(_ *Runtime, c Call) Step[SessionVerdict] {
	if c.Cwd == "" {
		return Done(SessionNoOp())
	}
	return Continue[SessionVerdict]()
}

func (sessionStartHandler) Slow(rt *Runtime, c Call, db *store.DB) Outcome[SessionVerdict] {
	isSubagent := c.ID.Role != identity.Primary
	omitGit := rt.Config.StablePrefixOnly || (isSubagent && !rt.Config.SubagentIncludeGit)
	nowMs := rt.Now()

	var dir string
	var proj []string
	var oversized []oversizedRuleFile
	var nonCode bool
	if c.Cwd != "" {
		dir = string(c.Cwd)
		proj = detectProjectSummary(dir)
		oversized = detectOversizedRuleFiles(dir)
		nonCode = isNonCodeWorkspace(dir, proj, oversized)
	}

	_ = db.Update(rt.Ctx, func(tx *store.Tx) error {
		if !isSubagent && !nonCode {
			if c.ID.Direct != "" && c.ID.Direct != "default" {
				_ = store.SetMeta(tx.Q, store.KeyLastPrimaryTurn(), store.LastPrimaryTurn{
					ConversationID: string(c.ID.Direct),
					Worktree:       string(c.Cwd),
					UpdatedTs:      nowMs,
				})
			}
			lastMaint, ok, _ := store.GetMeta(tx.Q, store.KeyLastMaintenanceTs())
			if !ok || nowMs-lastMaint > maintenanceTTLMs {
				if ok {
					_, _ = tx.Purge(store.PurgeSpec{
						Scope:         store.PurgeStale,
						OlderThanDays: 14,
						NowMs:         nowMs,
					})
				}
				_ = store.SetMeta(tx.Q, store.KeyLastMaintenanceTs(), nowMs)
			}
		}
		if c.Cwd != "" && c.ID.Direct != "" && c.ID.Direct != "default" && !pathutil.InsideInstalledPlugin(c.Cwd) {
			active := true
			rootID := c.ID.Root
			if rootID == "" && !isSubagent {
				rootID = c.ID.Direct
			}
			_ = store.SetMeta(tx.Q, store.KeySessionWorkspace(c.ID.Direct), store.SessionWorkspace{
				Workspace:     string(c.Cwd),
				Cwd:           string(c.Cwd),
				Active:        &active,
				UpdatedTs:     nowMs,
				IsSubagent:    isSubagent,
				RootSessionID: rootID,
			})
		}
		return nil
	})

	if nonCode {
		return Emit(SessionNoOp())
	}

	var hotspotsLine string
	var snap string
	if c.Cwd != "" {
		if rt.Config.RepoHubs {
			hotspotsLine = buildHotspotsLine(c.Cwd, db)
		}
		snap = buildStartupSnapshotWith(rt.Ctx, dir, omitGit, proj, oversized)
	}
	merged := assemblePrefixStableStartup(snap, hotspotsLine, omitGit)
	if merged == "" {
		return Emit(SessionNoOp())
	}
	return Emit(SessionContext(merged))
}

func buildHotspotsLine(root pathutil.Abs, db *store.DB) string {
	const maxAgeMs = 10 * 60 * 1000
	if db != nil {
		if cached, ok, err := db.GetRepoCache(root, "head", "core_hubs", maxAgeMs); err == nil && ok && cached != "" {
			return cached
		}
	}
	m := ignore.Load(string(root), ignore.ProfileWalk)
	hubs, err := outline.BuildCoreHubs(string(root), m)
	if err != nil || len(hubs) == 0 {
		return ""
	}
	limit := 5
	if len(hubs) < limit {
		limit = len(hubs)
	}
	parts := make([]string, 0, limit)
	for _, h := range hubs[:limit] {
		parts = append(parts, fmt.Sprintf("%s (%d)", h.RelPosix, h.InDegree))
	}
	line := "Core hubs: " + strings.Join(parts, ", ")
	if db != nil {
		_ = db.PutRepoCache(root, "head", "core_hubs", line)
	}
	return line
}

func buildStartupSnapshot(ctx context.Context, root pathutil.Abs, omitGit bool) string {
	dir := string(root)
	return buildStartupSnapshotWith(ctx, dir, omitGit, detectProjectSummary(dir), detectOversizedRuleFiles(dir))
}

func buildStartupSnapshotWith(ctx context.Context, dir string, omitGit bool, proj []string, oversized []oversizedRuleFile) string {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return ""
	}

	ruleWarning := formatRuleSizeWarning(oversized)

	var b strings.Builder
	fmt.Fprintf(&b, "[agy-dart startup snapshot] Workspace: %s\n", dir)

	if len(proj) > 0 {
		b.WriteString("Project:\n")
		for _, p := range proj {
			fmt.Fprintf(&b, "  - %s\n", p)
		}
	}

	layoutLine := ""
	if layout := topLevelLayout(dir); layout != "" {
		layoutLine = layoutLabel + layout + "\n"
	}

	gitBlock := ""
	if !omitGit {
		gitBlock = readGitSnapshot(ctx, dir)
	}

	if ruleWarning != "" {
		reserve := len(ruleWarning) + 1 + len(gitBlock)
		maxLayout := startupMaxChars - b.Len() - reserve
		if layoutLine != "" {
			if maxLayout > 30 && len(layoutLine) > maxLayout {
				layoutLine = utf8cap.Truncate(strings.TrimRight(layoutLine, "\n"), maxLayout-4) + "...\n"
			} else if maxLayout <= 30 {
				layoutLine = ""
			}
		}
	}

	if layoutLine != "" {
		b.WriteString(layoutLine)
	}
	if ruleWarning != "" {
		b.WriteString(ruleWarning)
		b.WriteByte('\n')
	}
	if gitBlock != "" {
		b.WriteString(gitBlock)
	}

	return utf8cap.Truncate(strings.TrimRight(b.String(), "\n"), startupMaxChars)
}

type oversizedRuleFile struct {
	relPath string
	bytes   int64
}

func detectOversizedRuleFiles(dir string) []oversizedRuleFile {
	var out []oversizedRuleFile
	checkFile := func(relPosix string, absPath string) {
		st, err := os.Stat(absPath)
		if err != nil || !st.Mode().IsRegular() || st.Size() <= ruleFileMaxBytes {
			return
		}
		out = append(out, oversizedRuleFile{relPath: relPosix, bytes: st.Size()})
	}

	for _, name := range []string{"AGENTS.md", "CLAUDE.md", "GEMINI.md"} {
		checkFile(name, filepath.Join(dir, name))
	}

	ruleDirs := []struct {
		rel string
		ext string
	}{
		{rel: ".agent/rules", ext: ".md"},
		{rel: ".agents/rules", ext: ".md"},
		{rel: ".cursor/rules", ext: ".mdc"},
	}
	for _, rd := range ruleDirs {
		absDir := filepath.Join(dir, filepath.FromSlash(rd.rel))
		entries, err := os.ReadDir(absDir)
		if err != nil {
			continue
		}
		scanned := 0
		for _, ent := range entries {
			if scanned >= maxRuleScanEntries {
				break
			}
			scanned++
			if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), rd.ext) {
				continue
			}
			checkFile(rd.rel+"/"+ent.Name(), filepath.Join(absDir, ent.Name()))
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].bytes != out[j].bytes {
			return out[i].bytes > out[j].bytes
		}
		return out[i].relPath < out[j].relPath
	})
	return out
}

func formatRuleSizeWarning(files []oversizedRuleFile) string {
	if len(files) == 0 {
		return ""
	}
	if len(files) == 1 {
		f := files[0]
		return fmt.Sprintf("Rule size warning: %s (%dB > %dB Antigravity truncation cap)", f.relPath, f.bytes, ruleFileMaxBytes)
	}
	const maxListed = 2
	shown := files
	extra := 0
	if len(files) > maxListed {
		shown = files[:maxListed]
		extra = len(files) - maxListed
	}
	parts := make([]string, 0, len(shown))
	for _, f := range shown {
		parts = append(parts, fmt.Sprintf("%s (%dB)", f.relPath, f.bytes))
	}
	more := ""
	if extra > 0 {
		more = fmt.Sprintf(" (+%d more)", extra)
	}
	return fmt.Sprintf("Rule size warning: %s%s (>%dB Antigravity truncation cap)", strings.Join(parts, ", "), more, ruleFileMaxBytes)
}

func detectProjectSummary(dir string) []string {
	var out []string
	if data, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		var pkg struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(data, &pkg) == nil && pkg.Name != "" {
			out = append(out, fmt.Sprintf("package.json (%s)", pkg.Name))
		} else {
			out = append(out, "package.json")
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "module ") {
				out = append(out, fmt.Sprintf("go.mod (%s)", strings.TrimSpace(strings.TrimPrefix(t, "module "))))
				break
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "pyproject.toml")); err == nil {
		out = append(out, parsePyprojectSummary(string(data)))
	}
	if data, err := os.ReadFile(filepath.Join(dir, "Cargo.toml")); err == nil {
		out = append(out, parseCargoSummary(string(data)))
	}
	return out
}

func stripTOMLComment(raw string) string {
	var quote byte
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if quote != 0 {
			if quote == '"' && ch == '\\' && i+1 < len(raw) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '#' {
			return strings.TrimSpace(raw[:i])
		}
	}
	return strings.TrimSpace(raw)
}

func parseTOMLStringField(cleanLine, key string) (string, bool) {
	if !strings.HasPrefix(cleanLine, key) {
		return "", false
	}
	rest := cleanLine[len(key):]
	if rest == "" || (rest[0] != ' ' && rest[0] != '\t' && rest[0] != '=') {
		return "", false
	}
	rest = strings.TrimLeft(rest, " \t")
	if !strings.HasPrefix(rest, "=") {
		return "", false
	}
	val := strings.TrimSpace(rest[1:])
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		return val[1 : len(val)-1], true
	}
	return "", false
}

func matchTOMLTableHeader(cleanLine, prefix string) bool {
	if !strings.HasPrefix(cleanLine, "[") {
		return false
	}
	inner := cleanLine[1:]
	if strings.HasPrefix(inner, "[") {
		inner = inner[1:]
	}
	inner = strings.TrimLeft(inner, " \t")
	if !strings.HasPrefix(inner, prefix) {
		return false
	}
	tail := inner[len(prefix):]
	return tail == "" || tail[0] == ']' || tail[0] == '.' || tail[0] == ' ' || tail[0] == '\t'
}

func parsePyprojectSummary(raw string) string {
	section := ""
	projName := ""
	knownTools := []string{"pytest", "ruff", "mypy", "poetry", "uv"}
	seenTool := make(map[string]bool)
	var tools []string

	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		clean := stripTOMLComment(line)
		if clean == "" {
			continue
		}
		if strings.HasPrefix(clean, "[") {
			if matchTOMLTableHeader(clean, "project") {
				section = "project"
			} else {
				section = "other"
				for _, tool := range knownTools {
					if matchTOMLTableHeader(clean, "tool."+tool) {
						section = "tool"
						if !seenTool[tool] {
							seenTool[tool] = true
							tools = append(tools, tool)
						}
						break
					}
				}
			}
			continue
		}
		if section == "project" && projName == "" {
			if name, ok := parseTOMLStringField(clean, "name"); ok && name != "" {
				projName = name
			}
		}
	}

	var meta []string
	if projName != "" {
		meta = append(meta, projName)
	}
	if len(tools) > 0 {
		meta = append(meta, strings.Join(tools, ", "))
	}
	if len(meta) == 0 {
		return "pyproject.toml"
	}
	return fmt.Sprintf("pyproject.toml (%s)", strings.Join(meta, "; "))
}

func parseCargoSummary(raw string) string {
	section := ""
	isWorkspace := false
	pkgName := ""

	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		clean := stripTOMLComment(line)
		if clean == "" {
			continue
		}
		if strings.HasPrefix(clean, "[") {
			switch {
			case matchTOMLTableHeader(clean, "workspace"):
				isWorkspace = true
				section = "workspace"
			case matchTOMLTableHeader(clean, "package"):
				section = "package"
			default:
				section = "other"
			}
			continue
		}
		if section == "package" && pkgName == "" {
			if name, ok := parseTOMLStringField(clean, "name"); ok && name != "" {
				pkgName = name
			}
		}
	}

	switch {
	case isWorkspace && pkgName != "":
		return fmt.Sprintf("Cargo.toml (%s, workspace)", pkgName)
	case isWorkspace:
		return "Cargo.toml (workspace)"
	case pkgName != "":
		return fmt.Sprintf("Cargo.toml (%s)", pkgName)
	default:
		return "Cargo.toml"
	}
}

func isNonCodeWorkspace(dir string, proj []string, oversized []oversizedRuleFile) bool {
	if len(proj) > 0 || len(oversized) > 0 {
		return false
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return true
	}

	type scanItem struct {
		path  string
		depth int
	}
	queue := []scanItem{{path: dir, depth: 0}}
	queuedDirs := 0

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		f, openErr := os.Open(cur.path)
		if openErr != nil {
			continue
		}
		entries, readErr := f.ReadDir(maxNonCodeScanEntries)
		_ = f.Close()
		if readErr != nil && len(entries) == 0 {
			continue
		}

		for _, e := range entries {
			name := e.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if e.IsDir() {
				if strings.HasPrefix(name, ".") {
					continue
				}
				if _, ok := codeProjExts[ext]; ok {
					return false
				}
				if _, skip := skipNonCodeSubdirs[strings.ToLower(name)]; skip {
					continue
				}
				if cur.depth == 0 {
					if _, ok := codeSubdirs[name]; ok {
						return false
					}
				}
				if cur.depth < maxNonCodeScanDepth && queuedDirs < maxNonCodeScanDirs {
					queue = append(queue, scanItem{
						path:  filepath.Join(cur.path, name),
						depth: cur.depth + 1,
					})
					queuedDirs++
				}
				continue
			}
			if _, ok := codeBuildFiles[name]; ok {
				return false
			}
			if _, ok := codeProjExts[ext]; ok {
				return false
			}
			if _, ok := codeFileExts[ext]; ok {
				return false
			}
		}
	}
	return true
}

func topLevelLayout(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	pruned := ignore.Pruned(ignore.ProfileSnapshot)
	var dirs, files []string
	for _, e := range entries {
		name := e.Name()
		if _, isPruned := pruned[name]; isPruned || strings.HasPrefix(name, ".") {
			continue
		}
		if e.IsDir() {
			dirs = append(dirs, name+"/")
		} else {
			files = append(files, name)
		}
	}
	sort.Strings(dirs)
	sort.Strings(files)
	all := append(dirs, files...)
	if len(all) == 0 {
		return ""
	}

	budget := layoutMaxLineLen - len(layoutLabel)
	limit := layoutMaxItems
	if len(all) < limit {
		limit = len(all)
	}
	var chosen []string
	used := 0
	for i := 0; i < limit; i++ {
		item := all[i]
		addLen := len(item)
		if len(chosen) > 0 {
			addLen += 2
		}
		moreSuffix := ""
		if i+1 < len(all) {
			moreSuffix = fmt.Sprintf(", ... (+%d more)", len(all)-(i+1))
		}
		if len(chosen) > 0 && used+addLen+len(moreSuffix) > budget && (i+1 < len(all) || addLen > len(", ... (+1 more)")) {
			break
		}
		chosen = append(chosen, item)
		used += addLen
	}
	if len(chosen) < len(all) {
		chosen = append(chosen, fmt.Sprintf("... (+%d more)", len(all)-len(chosen)))
	}
	return strings.Join(chosen, ", ")
}

type gitRunner func(ctx context.Context, spec proc.Spec) (proc.Result, error)

func readGitSnapshot(ctx context.Context, dir string) string {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return ""
	}
	return readGitSnapshotWithRunner(ctx, dir, gitBin, proc.Run)
}

func readGitSnapshotWithRunner(ctx context.Context, dir, gitBin string, run gitRunner) string {
	args, err := security.ValidateReadOnlyGitArgs([]string{"status", "--porcelain=v1", "-b"})
	if err != nil {
		return ""
	}
	res, err := run(ctx, proc.Spec{
		Path:    gitBin,
		Args:    append([]string{"-C", dir}, args...),
		Timeout: startupGitTimeout,
		Capture: proc.Capture{HeadMax: 8192},
	})
	usedTrackedOnly := false
	if (err != nil && errors.Is(err, context.DeadlineExceeded)) || res.TimedOut {
		unoArgs, uerr := security.ValidateReadOnlyGitArgs([]string{"status", "--porcelain=v1", "-b", "-uno"})
		if uerr != nil {
			return ""
		}
		res, err = run(ctx, proc.Spec{
			Path:    gitBin,
			Args:    append([]string{"-C", dir}, unoArgs...),
			Timeout: startupGitTimeout,
			Capture: proc.Capture{HeadMax: 8192},
		})
		usedTrackedOnly = true
	}
	if err != nil || res.TimedOut || res.ExitCode != 0 {
		return ""
	}

	lines := strings.Split(strings.TrimSpace(res.Stdout.String()), "\n")
	if len(lines) == 0 {
		return ""
	}
	var out strings.Builder
	branch := strings.TrimPrefix(lines[0], "## ")
	if idx := strings.Index(branch, "..."); idx >= 0 {
		branch = branch[:idx]
	}
	if branch != "" {
		fmt.Fprintf(&out, "Git: branch `%s`\n", strings.TrimSpace(branch))
	}
	dirty := 0
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) != "" {
			dirty++
		}
	}
	suffix := ""
	if usedTrackedOnly {
		suffix = " (untracked omitted on timeout)"
	}
	if dirty == 0 {
		fmt.Fprintf(&out, "Working tree: clean%s\n", suffix)
	} else {
		fmt.Fprintf(&out, "Working tree: %d modified%s\n", dirty, suffix)
	}
	return out.String()
}

func assemblePrefixStableStartup(snapshotText, hotspotsLine string, omitVolatileGit bool) string {
	if snapshotText == "" {
		return hotspotsLine
	}

	lines := strings.Split(strings.ReplaceAll(snapshotText, "\r\n", "\n"), "\n")
	var headerLines, projectLines, layoutLines, gitLines, otherLines []string
	section := "header"
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "[agy-dart startup snapshot]") || strings.HasPrefix(line, "[agy-fast startup snapshot]"):
			section = "header"
			headerLines = append(headerLines, line)
		case strings.HasPrefix(line, "Git:") || strings.HasPrefix(line, "Working tree:") || strings.HasPrefix(line, "Modified (") || strings.HasPrefix(line, "Recent commits:"):
			section = "git"
			gitLines = append(gitLines, line)
		case strings.HasPrefix(line, "Project:"):
			section = "project"
			projectLines = append(projectLines, line)
		case strings.HasPrefix(line, "Layout:") || strings.HasPrefix(line, "Layout ("):
			section = "layout"
			layoutLines = append(layoutLines, line)
		case section == "git":
			gitLines = append(gitLines, line)
		case section == "project":
			projectLines = append(projectLines, line)
		case section == "layout":
			layoutLines = append(layoutLines, line)
		case section == "header" && len(headerLines) == 0:
			headerLines = append(headerLines, line)
		default:
			otherLines = append(otherLines, line)
		}
	}

	ordered := make([]string, 0, len(lines)+1)
	ordered = append(ordered, headerLines...)
	ordered = append(ordered, projectLines...)
	ordered = append(ordered, layoutLines...)
	if hotspotsLine != "" {
		ordered = append(ordered, hotspotsLine)
	}
	ordered = append(ordered, otherLines...)
	if !omitVolatileGit {
		ordered = append(ordered, gitLines...)
	}

	var nonEmpty []string
	for _, l := range ordered {
		if l != "" {
			nonEmpty = append(nonEmpty, l)
		}
	}
	return strings.Join(nonEmpty, "\n")
}
