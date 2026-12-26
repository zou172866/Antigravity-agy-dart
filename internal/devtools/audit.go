package devtools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	agydart "agy-dart"
	"agy-dart/internal/coexist"
	"agy-dart/internal/config"
	"agy-dart/internal/memorybank"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/quota"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
)

type CacheAuditOptions struct {
	WorkspaceDir    string
	ConfigDir       string
	WorkspaceOnly   bool
	SkillsOnly      bool
	SafetyAudit     bool
	NoLive          bool
	JSON            bool
	Recent          int
	TranscriptPaths []string
}

type SkillAssetItem struct {
	Kind           string   `json:"kind"`
	Scope          string   `json:"scope"`
	SkillName      string   `json:"skillName"`
	Name           string   `json:"name"`
	Path           string   `json:"path"`
	Bytes          int      `json:"bytes"`
	Chars          int      `json:"chars"`
	CJKChars       int      `json:"cjkChars"`
	Tokens         int      `json:"tokens"`
	SHA256         string   `json:"sha256"`
	HasFrontmatter bool     `json:"hasFrontmatter"`
	BodyBytes      int      `json:"bodyBytes"`
	BodyTokens     int      `json:"bodyTokens"`
	AuxDirs        []string `json:"auxDirs"`
	AuxFileCount   int      `json:"auxFileCount"`
	AuxBytes       int      `json:"auxBytes"`
	AuxTokens      int      `json:"auxTokens"`
}

type HostBuiltinBaseline struct {
	ReadOnly          bool             `json:"readOnly"`
	AffectsScore      bool             `json:"affectsScore"`
	Skipped           bool             `json:"skipped"`
	SkippedReason     string           `json:"skippedReason,omitempty"`
	Surface           string           `json:"surface,omitempty"`
	BuiltinSkillsDir  string           `json:"builtinSkillsDir,omitempty"`
	SkillCount        int              `json:"skillCount"`
	FrontmatterBytes  int              `json:"frontmatterBytes"`
	FrontmatterChars  int              `json:"frontmatterChars"`
	FrontmatterTokens int              `json:"frontmatterTokens"`
	BodyBytes         int              `json:"bodyBytes"`
	BodyTokens        int              `json:"bodyTokens"`
	AuxFileCount      int              `json:"auxFileCount"`
	AuxBytes          int              `json:"auxBytes"`
	AuxTokens         int              `json:"auxTokens"`
	Items             []SkillAssetItem `json:"items"`
}

type WorkspaceAssetStatus struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Bytes  int64  `json:"bytes,omitempty"`
	Files  int    `json:"files,omitempty"`
}

type CacheAuditLiveSummary struct {
	TranscriptsScanned int     `json:"transcriptsScanned"`
	WeightedHitRate    float64 `json:"weightedHitRate"`
	CachedTokens       int     `json:"cachedTokens"`
	UncachedTokens     int     `json:"uncachedTokens"`
	CacheCreation      int     `json:"cacheCreation"`
	CacheBusts         int     `json:"cacheBusts"`
	Compactions        int     `json:"compactions"`
}

type CoexistenceWarning = coexist.Warning

type CacheAuditReport struct {
	ConfigPath                   string                        `json:"configPath"`
	ConfigExists                 bool                          `json:"configExists"`
	ConfigError                  string                        `json:"configError,omitempty"`
	StablePrefixOnly             bool                          `json:"stablePrefixOnly"`
	CacheWatch                   bool                          `json:"cacheWatch"`
	ToolLoading                  string                        `json:"toolLoading"`
	WorkspaceDir                 string                        `json:"workspaceDir"`
	RulesStatus                  WorkspaceAssetStatus          `json:"rulesStatus"`
	SkillsStatus                 WorkspaceAssetStatus          `json:"skillsStatus"`
	EmbeddedBundleOK             bool                          `json:"embeddedBundleOk"`
	NoLive                       bool                          `json:"noLive"`
	GlobalAgentsSkills           []SkillAssetItem              `json:"globalAgentsSkills,omitempty"`
	HostBaseline                 *HostBuiltinBaseline          `json:"hostBaseline,omitempty"`
	HostBuiltinSkillTokens       int                           `json:"hostBuiltinSkillTokens"`
	EstimatedCombinedTurn0Tokens int                           `json:"estimatedCombinedTurn0Tokens"`
	CoexistenceWarnings          []CoexistenceWarning          `json:"coexistenceWarnings,omitempty"`
	Live                         *CacheAuditLiveSummary        `json:"live,omitempty"`
	SafetyAuditResult            *transcript.SafetyAuditResult `json:"safetyAudit,omitempty"`
}

func AuditCache(_ context.Context, env config.Env, opts CacheAuditOptions) (CacheAuditReport, error) {
	if env == nil {
		env = config.OSEnv()
	}
	snap := config.Load(env)

	wsDir := strings.TrimSpace(opts.WorkspaceDir)
	if wsDir == "" {
		wsDir = strings.TrimSpace(snap.DefaultCwd)
	}
	if wsDir == "" {
		wsDir = env.Cwd()
	}
	if wsDir != "" {
		if abs, err := filepath.Abs(wsDir); err == nil {
			wsDir = abs
		}
	}

	cfgDir := strings.TrimSpace(opts.ConfigDir)
	explicitCfgDir := cfgDir != ""
	if cfgDir == "" {
		if v, ok := env.Lookup("ANTIGRAVITY_CONFIG_DIR"); ok && strings.TrimSpace(v) != "" {
			cfgDir = strings.TrimSpace(v)
			explicitCfgDir = true
		} else if v, ok := env.Lookup("GEMINI_CONFIG_DIR"); ok && strings.TrimSpace(v) != "" {
			cfgDir = strings.TrimSpace(v)
			explicitCfgDir = true
		} else if home := strings.TrimSpace(env.Home()); home != "" {
			cfgDir = filepath.Join(home, ".gemini", "config")
		}
	}
	if cfgDir != "" {
		if abs, err := filepath.Abs(cfgDir); err == nil {
			cfgDir = abs
		}
	}

	rulesStatus := inspectRulesStatus(wsDir)
	skillsStatus := inspectSkillsStatus(wsDir)

	localTurn0Tokens := 0
	if !opts.SkillsOnly && rulesStatus.Exists {
		if data, err := os.ReadFile(rulesStatus.Path); err == nil {
			localTurn0Tokens += EstimateTokensText(string(data))
		}
	}

	seenSkills := make(map[string]struct{})
	if !opts.WorkspaceOnly && cfgDir != "" {
		for _, item := range scanSkillDirItems(filepath.Join(cfgDir, "skills"), "global", "skill", seenSkills) {
			localTurn0Tokens += item.Tokens
		}
	}
	globalAgentsSkills := scanGlobalAgentsSkills(cfgDir, opts.WorkspaceOnly, seenSkills)
	for _, item := range globalAgentsSkills {
		localTurn0Tokens += item.Tokens
	}
	if wsDir != "" {
		wsSkillRoots := []string{
			filepath.Join(wsDir, ".agents", "skills"),
			filepath.Join(wsDir, ".gemini", "skills"),
			filepath.Join(wsDir, ".agent", "skills"),
			filepath.Join(wsDir, "skills"),
		}
		for _, sr := range wsSkillRoots {
			for _, item := range scanSkillDirItems(sr, "workspace", "skill", seenSkills) {
				localTurn0Tokens += item.Tokens
			}
		}
	}

	hostBaseline := scanHostBuiltinBaseline(cfgDir, opts.WorkspaceOnly)

	var pluginDirs []string
	var toolLoadingDirs []string
	if opts.WorkspaceOnly {
		if wsDir != "" {
			pluginDirs = []string{filepath.Join(wsDir, ".agents", "plugins")}
		}
		toolLoadingDirs = pluginDirs
	} else {
		execPath, _ := os.Executable()
		pluginDirs = coexist.DiscoverPluginDirs(coexist.DiscoverOptions{
			HomeDir:      strings.TrimSpace(env.Home()),
			ConfigDir:    cfgDir,
			WorkspaceDir: wsDir,
			ExecPath:     execPath,
		})
		if explicitCfgDir {
			if cfgDir != "" {
				toolLoadingDirs = append(toolLoadingDirs, filepath.Join(cfgDir, "plugins"))
			}
			if wsDir != "" {
				toolLoadingDirs = append(toolLoadingDirs, filepath.Join(wsDir, ".agents", "plugins"))
			}
		} else {
			toolLoadingDirs = pluginDirs
		}
	}
	coexistenceWarnings := coexist.ScanDirs(pluginDirs...)
	toolLoading := snap.ToolLoading
	if snap.SourceOf("toolLoading") == config.SourceDefault {
		if detected, ok := coexist.DetectToolLoadingFromMCPConfigs(toolLoadingDirs); ok {
			toolLoading = detected
		}
	}

	rep := CacheAuditReport{
		ConfigPath:                   snap.ConfigPath,
		ConfigExists:                 snap.FileExists,
		ConfigError:                  snap.ConfigError,
		StablePrefixOnly:             snap.StablePrefixOnly,
		CacheWatch:                   snap.CacheWatch,
		ToolLoading:                  toolLoading,
		WorkspaceDir:                 wsDir,
		RulesStatus:                  rulesStatus,
		SkillsStatus:                 skillsStatus,
		EmbeddedBundleOK:             checkEmbeddedBundle(),
		NoLive:                       opts.NoLive,
		GlobalAgentsSkills:           globalAgentsSkills,
		HostBaseline:                 hostBaseline,
		HostBuiltinSkillTokens:       hostBaseline.FrontmatterTokens,
		EstimatedCombinedTurn0Tokens: localTurn0Tokens + hostBaseline.FrontmatterTokens,
		CoexistenceWarnings:          coexistenceWarnings,
	}

	if !opts.NoLive && !opts.SkillsOnly {
		recent := opts.Recent
		if recent <= 0 {
			recent = 10
		}
		paths := opts.TranscriptPaths
		if len(paths) == 0 {
			paths = discoverTranscriptPaths(env, nil, recent)
		}
		var live CacheAuditLiveSummary
		var hitWeightedSum float64
		var hitDenom int
		for _, p := range paths {
			abs, err := pathutil.Resolve("", p)
			if err != nil {
				continue
			}
			diag, err := transcript.Analyze(abs, transcript.AnalyzeOptions{})
			if err != nil {
				continue
			}
			live.TranscriptsScanned++
			live.CachedTokens += diag.CachedTokensTotal
			live.UncachedTokens += diag.UncachedInputTokensTotal
			live.CacheCreation += diag.CacheCreationTokensTotal
			live.CacheBusts += diag.CacheBusts
			live.Compactions += diag.CompactionCount
			denom := diag.CachedTokensTotal + diag.UncachedInputTokensTotal
			if denom > 0 {
				hitWeightedSum += diag.WeightedHitRate * float64(denom)
				hitDenom += denom
			}
		}
		if hitDenom > 0 {
			live.WeightedHitRate = hitWeightedSum / float64(hitDenom)
		}
		rep.Live = &live

		if opts.SafetyAudit && len(snap.SafetyLogPaths) > 0 {
			var absLogs []pathutil.Abs
			for _, lp := range snap.SafetyLogPaths {
				if abs, err := pathutil.Resolve("", lp); err == nil {
					absLogs = append(absLogs, abs)
				}
			}
			if len(absLogs) > 0 {
				if sa, err := transcript.AuditSafetyLogs(absLogs, transcript.SafetyAuditOptions{}); err == nil {
					rep.SafetyAuditResult = &sa
				}
			}
		}
	}

	return rep, nil
}

func RunCacheAudit(ctx context.Context, env config.Env, opts CacheAuditOptions) (string, error) {
	rep, err := AuditCache(ctx, env, opts)
	if err != nil {
		return "", err
	}
	if opts.JSON {
		return formatJSON(rep)
	}
	return formatCacheAuditMarkdown(rep), nil
}

func inspectRulesStatus(wsDir string) WorkspaceAssetStatus {
	if wsDir == "" {
		return WorkspaceAssetStatus{Path: "rules/AGENTS.md"}
	}
	p := filepath.Join(wsDir, "rules", "AGENTS.md")
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return WorkspaceAssetStatus{Path: p, Exists: false}
	}
	return WorkspaceAssetStatus{Path: p, Exists: true, Bytes: st.Size(), Files: 1}
}

func inspectSkillsStatus(wsDir string) WorkspaceAssetStatus {
	if wsDir == "" {
		return WorkspaceAssetStatus{Path: "skills"}
	}
	dir := filepath.Join(wsDir, "skills")
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return WorkspaceAssetStatus{Path: dir, Exists: false}
	}
	var count int
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		count++
		if info, iErr := d.Info(); iErr == nil {
			total += info.Size()
		}
		return nil
	})
	return WorkspaceAssetStatus{Path: dir, Exists: true, Bytes: total, Files: count}
}

func checkEmbeddedBundle() bool {
	if _, err := fs.Stat(agydart.Bundle(), "rules/AGENTS.md"); err != nil {
		return false
	}
	if _, err := fs.Stat(agydart.Bundle(), "skills/agy-dart/SKILL.md"); err != nil {
		return false
	}
	return true
}

func formatCacheAuditMarkdown(rep CacheAuditReport) string {
	var b strings.Builder
	b.WriteString("# agy-dart Cache Audit\n\n")
	fmt.Fprintf(&b, "- **Config**: `%s` (exists=%t)\n", rep.ConfigPath, rep.ConfigExists)
	if rep.ConfigError != "" {
		fmt.Fprintf(&b, "- **Config Error**: %s\n", rep.ConfigError)
	}
	fmt.Fprintf(&b, "- **StablePrefixOnly**: %t | **CacheWatch**: %t | **ToolLoading**: `%s`\n", rep.StablePrefixOnly, rep.CacheWatch, rep.ToolLoading)
	fmt.Fprintf(&b, "- **Workspace**: `%s`\n", rep.WorkspaceDir)
	fmt.Fprintf(&b, "- **rules/AGENTS.md**: exists=%t (%d bytes)\n", rep.RulesStatus.Exists, rep.RulesStatus.Bytes)
	fmt.Fprintf(&b, "- **skills/**: exists=%t (%d files, %d bytes)\n", rep.SkillsStatus.Exists, rep.SkillsStatus.Files, rep.SkillsStatus.Bytes)
	if len(rep.GlobalAgentsSkills) > 0 {
		gaTok := 0
		for _, it := range rep.GlobalAgentsSkills {
			gaTok += it.Tokens
		}
		fmt.Fprintf(&b, "- **~/.agents/skills**: %d skill(s) (~%d frontmatter tok)\n", len(rep.GlobalAgentsSkills), gaTok)
	}
	fmt.Fprintf(&b, "- **Embedded Bundle**: ok=%t\n", rep.EmbeddedBundleOK)
	hb := rep.HostBaseline
	if hb != nil && !hb.Skipped && hb.SkillCount > 0 {
		surface := hb.Surface
		if surface == "" {
			surface = "host"
		}
		fmt.Fprintf(&b, "- **Host Built-in Baseline (Read-Only · 0 Penalty)**: **~%d tokens** across **%d built-in skill(s)** (`%s`) → **~%d tok combined local Turn-0** _(CJK-weighted `EstimateTokensText`; excludes MCP tool-schema standing tax plus closed-source host system prompt & built-in tool declarations such as `<featured_plugins>`, `search_marketplace`, `swarm`)_\n",
			hb.FrontmatterTokens, hb.SkillCount, mdCell(surface), rep.EstimatedCombinedTurn0Tokens)
	}
	if rep.NoLive {
		b.WriteString("- **Live Scan**: skipped (`--no-live`)\n")
	} else if rep.Live != nil {
		fmt.Fprintf(&b, "- **Live Transcripts**: %d scanned | **Weighted Hit Rate**: %.1f%% | **Cache Busts**: %d | **Compactions**: %d\n",
			rep.Live.TranscriptsScanned, rep.Live.WeightedHitRate*100, rep.Live.CacheBusts, rep.Live.Compactions)
	}
	if rep.SafetyAuditResult != nil {
		fmt.Fprintf(&b, "- **Safety Audit**: status=%s | 429=%d | heavyCalls=%d | fallbackEscalations=%d\n",
			rep.SafetyAuditResult.Status, rep.SafetyAuditResult.RateLimit429Count, rep.SafetyAuditResult.HeavyCalls, rep.SafetyAuditResult.FallbackEscalationCount)
	}
	appendCoexistenceWarningsMarkdown(&b, rep.CoexistenceWarnings)
	appendHostBuiltinBaselineMarkdown(&b, hb)
	return b.String()
}

func appendCoexistenceWarningsMarkdown(b *strings.Builder, warnings []CoexistenceWarning) {
	if len(warnings) == 0 {
		return
	}
	b.WriteString("\n### Plugin Coexistence Warnings\n\n")
	for _, w := range warnings {
		fmt.Fprintf(b, "- **[%s] `%s`** (`%s`): %s — _%s_ (`%s`)\n",
			mdCell(strings.ToUpper(w.Severity)),
			mdCell(w.Plugin),
			mdCell(w.Kind),
			mdCell(w.Reason),
			mdCell(w.Recommendation),
			mdCell(filepath.ToSlash(w.Path)),
		)
	}
}

type hostBuiltinSurface struct {
	surface string
	relDir  []string
}

var hostBuiltinSurfaces = []hostBuiltinSurface{
	{surface: "antigravity", relDir: []string{"antigravity", "builtin", "skills"}},
	{surface: "antigravity-ide", relDir: []string{"antigravity-ide", "builtin", "skills"}},
	{surface: "antigravity-cli", relDir: []string{"antigravity-cli", "builtin", "skills"}},
}

var skillAuxDirNames = []string{"references", "examples", "scripts", "resources"}

func isStandardConfigDirPath(configDir string) bool {
	if strings.TrimSpace(configDir) == "" {
		return false
	}
	abs, err := filepath.Abs(configDir)
	if err != nil {
		abs = filepath.Clean(configDir)
	}
	base := filepath.Base(abs)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(base, "config")
	}
	return base == "config"
}

func resolveHomeRootFromConfigDir(configDir string) string {
	if strings.TrimSpace(configDir) == "" {
		return ""
	}
	abs, err := filepath.Abs(configDir)
	if err != nil {
		abs = filepath.Clean(configDir)
	}
	cfgBase := strings.ToLower(filepath.Base(abs))
	cfgParent := filepath.Dir(abs)
	if cfgBase == "config" && strings.ToLower(filepath.Base(cfgParent)) == ".gemini" {
		return filepath.Dir(cfgParent)
	}
	return ""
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

type discoveredSkillFile struct {
	skillName string
	path      string
}

func listSkillFiles(skillsRoot string) []discoveredSkillFile {
	st, err := os.Stat(skillsRoot)
	if err != nil || !st.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(skillsRoot)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})
	var out []discoveredSkillFile
	for _, ent := range entries {
		name := ent.Name()
		lower := strings.ToLower(name)
		if strings.HasPrefix(name, ".") || lower == "__pycache__" || lower == "node_modules" {
			continue
		}
		subDir := filepath.Join(skillsRoot, name)
		subSt, sErr := os.Stat(subDir)
		if sErr != nil || !subSt.IsDir() {
			continue
		}
		for _, cand := range []string{"SKILL.md", "skill.md"} {
			full := filepath.Join(subDir, cand)
			fSt, fErr := os.Stat(full)
			if fErr == nil && !fSt.IsDir() {
				out = append(out, discoveredSkillFile{skillName: name, path: full})
				break
			}
		}
	}
	return out
}

func splitSkillFrontmatter(raw string) (frontmatter string, body string, hasFrontmatter bool) {
	normalized := strings.TrimPrefix(raw, "\uFEFF")
	if !strings.HasPrefix(normalized, "---\n") && !strings.HasPrefix(normalized, "---\r\n") &&
		!strings.HasPrefix(normalized, "--- ") && !strings.HasPrefix(normalized, "---\t") {
		return "", normalized, false
	}
	// First line must be "---" with optional trailing spaces/tabs.
	nl := strings.IndexByte(normalized, '\n')
	if nl < 0 {
		return "", normalized, false
	}
	firstLine := strings.TrimRight(normalized[:nl], "\r")
	if strings.TrimRight(firstLine, " \t") != "---" {
		return "", normalized, false
	}
	rest := normalized[nl+1:]
	pos := 0
	for pos <= len(rest) {
		lineEnd := strings.IndexByte(rest[pos:], '\n')
		var line string
		var nextPos int
		if lineEnd < 0 {
			line = rest[pos:]
			nextPos = len(rest) + 1
		} else {
			line = rest[pos : pos+lineEnd]
			nextPos = pos + lineEnd + 1
		}
		trimmed := strings.TrimRight(strings.TrimRight(line, "\r"), " \t")
		if trimmed == "---" || trimmed == "..." {
			yamlContent := rest[:pos]
			if strings.TrimSpace(yamlContent) == "" {
				return "", normalized, false
			}
			fmEnd := nl + 1 + pos + len(line)
			if lineEnd >= 0 {
				fmEnd++ // include trailing '\n'
			}
			return normalized[:fmEnd], normalized[fmEnd:], true
		}
		if lineEnd < 0 {
			break
		}
		pos = nextPos
	}
	return "", normalized, false
}

type textMeasureStats struct {
	bytes    int
	chars    int
	cjkChars int
	tokens   int
	sha256   string
}

func measureTextStats(s string) textMeasureStats {
	cjk := 0
	for _, r := range s {
		if isCJKCodePoint(r) {
			cjk++
		}
	}
	sum := sha256.Sum256([]byte(s))
	return textMeasureStats{
		bytes:    len(s),
		chars:    utf8.RuneCountInString(s),
		cjkChars: cjk,
		tokens:   EstimateTokensText(s),
		sha256:   hex.EncodeToString(sum[:]),
	}
}

type skillAuxStats struct {
	auxDirs      []string
	auxFileCount int
	auxBytes     int
	auxTokens    int
}

func inspectSkillAuxAssets(skillDir string) skillAuxStats {
	st, err := os.Stat(skillDir)
	if err != nil || !st.IsDir() {
		return skillAuxStats{auxDirs: []string{}}
	}
	recognized := make(map[string]struct{}, len(skillAuxDirNames))
	for _, n := range skillAuxDirNames {
		recognized[n] = struct{}{}
	}
	foundDirs := make(map[string]struct{})
	var fileCount, totalBytes, totalTokens int

	var walk func(curDir string, depth int, topDir string)
	walk = func(curDir string, depth int, topDir string) {
		if depth > 6 {
			return
		}
		entries, rErr := os.ReadDir(curDir)
		if rErr != nil {
			return
		}
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Name() < entries[j].Name()
		})
		for _, ent := range entries {
			name := ent.Name()
			lower := strings.ToLower(name)
			if strings.HasPrefix(name, ".") || lower == "__pycache__" || lower == "node_modules" {
				continue
			}
			if depth == 0 && lower == "skill.md" {
				continue
			}
			full := filepath.Join(curDir, name)
			lst, lErr := os.Lstat(full)
			if lErr != nil || lst.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if lst.IsDir() {
				nextTop := topDir
				if depth == 0 {
					nextTop = name
				}
				walk(full, depth+1, nextTop)
				continue
			}
			if !lst.Mode().IsRegular() {
				continue
			}
			if strings.HasSuffix(lower, ".pyc") || strings.HasSuffix(lower, ".pyo") {
				continue
			}
			fileCount++
			if topDir != "" {
				if _, ok := recognized[topDir]; ok {
					foundDirs[topDir] = struct{}{}
				}
			}
			if lst.Size() <= 2*1024*1024 {
				if buf, rdErr := os.ReadFile(full); rdErr == nil {
					totalBytes += len(buf)
					probe := buf
					if len(probe) > 4096 {
						probe = probe[:4096]
					}
					if bytes.IndexByte(probe, 0) >= 0 {
						totalTokens += estimateTokens(len(buf))
					} else {
						totalTokens += EstimateTokensText(string(buf))
					}
					continue
				}
			}
			totalBytes += int(lst.Size())
			totalTokens += estimateTokens(int(lst.Size()))
		}
	}
	walk(skillDir, 0, "")

	auxDirs := make([]string, 0, len(foundDirs))
	for _, n := range skillAuxDirNames {
		if _, ok := foundDirs[n]; ok {
			auxDirs = append(auxDirs, n)
		}
	}
	return skillAuxStats{
		auxDirs:      auxDirs,
		auxFileCount: fileCount,
		auxBytes:     totalBytes,
		auxTokens:    totalTokens,
	}
}

func scanSkillDirItems(skillsRoot, scope, kind string, seen map[string]struct{}) []SkillAssetItem {
	found := listSkillFiles(skillsRoot)
	if len(found) == 0 {
		return nil
	}
	var items []SkillAssetItem
	for _, sf := range found {
		key := canonicalPathKey(sf.path)
		if seen != nil {
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
		}
		raw, err := os.ReadFile(sf.path)
		if err != nil {
			continue
		}
		fm, body, hasFM := splitSkillFrontmatter(string(raw))
		fmStats := measureTextStats(fm)
		bodyStats := measureTextStats(body)
		aux := inspectSkillAuxAssets(filepath.Dir(sf.path))
		absPath, _ := filepath.Abs(sf.path)
		items = append(items, SkillAssetItem{
			Kind:           kind,
			Scope:          scope,
			SkillName:      sf.skillName,
			Name:           fmt.Sprintf("%s/%s/%s", scope, sf.skillName, filepath.Base(sf.path)),
			Path:           absPath,
			Bytes:          fmStats.bytes,
			Chars:          fmStats.chars,
			CJKChars:       fmStats.cjkChars,
			Tokens:         fmStats.tokens,
			SHA256:         fmStats.sha256,
			HasFrontmatter: hasFM,
			BodyBytes:      bodyStats.bytes,
			BodyTokens:     bodyStats.tokens,
			AuxDirs:        aux.auxDirs,
			AuxFileCount:   aux.auxFileCount,
			AuxBytes:       aux.auxBytes,
			AuxTokens:      aux.auxTokens,
		})
	}
	return items
}

func scanGlobalAgentsSkills(configDir string, workspaceOnly bool, seen map[string]struct{}) []SkillAssetItem {
	if workspaceOnly {
		return nil
	}
	homeRoot := resolveHomeRootFromConfigDir(configDir)
	if homeRoot == "" {
		return nil
	}
	return scanSkillDirItems(filepath.Join(homeRoot, ".agents", "skills"), "global-agents", "skill", seen)
}

func scanHostBuiltinBaseline(configDir string, workspaceOnly bool) *HostBuiltinBaseline {
	empty := &HostBuiltinBaseline{
		ReadOnly:     true,
		AffectsScore: false,
		Skipped:      workspaceOnly,
		Items:        []SkillAssetItem{},
	}
	if workspaceOnly {
		empty.SkippedReason = "workspace_only"
		return empty
	}
	if !isStandardConfigDirPath(configDir) {
		return empty
	}
	absCfg, err := filepath.Abs(configDir)
	if err != nil {
		absCfg = filepath.Clean(configDir)
	}
	geminiDir := filepath.Dir(absCfg)

	var (
		matchedSurface string
		matchedDir     string
		matchedFiles   []discoveredSkillFile
		fallbackSurf   string
		fallbackDir    string
	)
	for _, cand := range hostBuiltinSurfaces {
		dir := filepath.Join(append([]string{geminiDir}, cand.relDir...)...)
		st, sErr := os.Stat(dir)
		if sErr != nil || !st.IsDir() {
			continue
		}
		found := listSkillFiles(dir)
		if len(found) > 0 {
			matchedSurface = cand.surface
			matchedDir = dir
			matchedFiles = found
			break
		}
		if fallbackDir == "" {
			fallbackSurf = cand.surface
			fallbackDir = dir
		}
	}

	if matchedDir == "" && fallbackDir != "" {
		absFallback, _ := filepath.Abs(fallbackDir)
		empty.Surface = fallbackSurf
		empty.BuiltinSkillsDir = absFallback
		return empty
	}
	if matchedDir == "" {
		return empty
	}

	seenHost := make(map[string]struct{})
	items := make([]SkillAssetItem, 0, len(matchedFiles))
	for _, sf := range matchedFiles {
		key := canonicalPathKey(sf.path)
		if _, dup := seenHost[key]; dup {
			continue
		}
		seenHost[key] = struct{}{}
		raw, rErr := os.ReadFile(sf.path)
		if rErr != nil {
			continue
		}
		fm, body, hasFM := splitSkillFrontmatter(string(raw))
		fmStats := measureTextStats(fm)
		bodyStats := measureTextStats(body)
		aux := inspectSkillAuxAssets(filepath.Dir(sf.path))
		absPath, _ := filepath.Abs(sf.path)
		items = append(items, SkillAssetItem{
			Kind:           "host_builtin_skill",
			Scope:          "host-builtin:" + matchedSurface,
			SkillName:      sf.skillName,
			Name:           fmt.Sprintf("builtin/skills/%s/%s", sf.skillName, filepath.Base(sf.path)),
			Path:           absPath,
			Bytes:          fmStats.bytes,
			Chars:          fmStats.chars,
			CJKChars:       fmStats.cjkChars,
			Tokens:         fmStats.tokens,
			SHA256:         fmStats.sha256,
			HasFrontmatter: hasFM,
			BodyBytes:      bodyStats.bytes,
			BodyTokens:     bodyStats.tokens,
			AuxDirs:        aux.auxDirs,
			AuxFileCount:   aux.auxFileCount,
			AuxBytes:       aux.auxBytes,
			AuxTokens:      aux.auxTokens,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Tokens != items[j].Tokens {
			return items[i].Tokens > items[j].Tokens
		}
		if items[i].BodyTokens != items[j].BodyTokens {
			return items[i].BodyTokens > items[j].BodyTokens
		}
		return items[i].Path < items[j].Path
	})

	absMatchedDir, _ := filepath.Abs(matchedDir)
	res := &HostBuiltinBaseline{
		ReadOnly:         true,
		AffectsScore:     false,
		Skipped:          false,
		Surface:          matchedSurface,
		BuiltinSkillsDir: absMatchedDir,
		SkillCount:       len(items),
		Items:            items,
	}
	for _, item := range items {
		res.FrontmatterBytes += item.Bytes
		res.FrontmatterChars += item.Chars
		res.FrontmatterTokens += item.Tokens
		res.BodyBytes += item.BodyBytes
		res.BodyTokens += item.BodyTokens
		res.AuxFileCount += item.AuxFileCount
		res.AuxBytes += item.AuxBytes
		res.AuxTokens += item.AuxTokens
	}
	return res
}

func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

func formatBytesCompact(n int) string {
	if n <= 0 {
		return "0 B"
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
	}
	return fmt.Sprintf("%.2f MB", float64(n)/(1024.0*1024.0))
}

func appendHostBuiltinBaselineMarkdown(b *strings.Builder, hb *HostBuiltinBaseline) {
	if hb == nil || hb.Skipped || hb.SkillCount <= 0 || len(hb.Items) == 0 {
		return
	}
	dirNote := "_host builtin directory_"
	if hb.BuiltinSkillsDir != "" {
		dirNote = "`" + filepath.ToSlash(hb.BuiltinSkillsDir) + "`"
	}
	surface := hb.Surface
	if surface == "" {
		surface = "host"
	}
	b.WriteString("\n### 1.1 Host Built-in Baseline (Read-Only · 0 Penalty)\n\n")
	fmt.Fprintf(b, "> Read-only host baseline (%s, surface=`%s`). **Excluded from health score and controllable Turn-0 budgets** — do **not** edit or delete host `builtin/` files. Closed-source host system prompt & built-in tool declarations (e.g. `<featured_plugins>`, `search_marketplace`, `swarm`) sit outside local Markdown files and are not included in this count.\n\n",
		dirNote, mdCell(surface))

	const maxHostRows = 15
	shown := hb.Items
	var hidden []SkillAssetItem
	if len(hb.Items) > maxHostRows {
		shown = hb.Items[:maxHostRows]
		hidden = hb.Items[maxHostRows:]
	}
	b.WriteString("| Surface | Built-in Skill | Frontmatter Tok | Body Tok | Aux Payload (On-Demand) |\n")
	b.WriteString("| :--- | :--- | ---: | ---: | :--- |\n")
	for _, item := range shown {
		auxPayload := "—"
		if item.AuxFileCount > 0 {
			auxPayload = fmt.Sprintf("%d file(s) (%s, ~%d tok)", item.AuxFileCount, formatBytesCompact(item.AuxBytes), item.AuxTokens)
		}
		fmt.Fprintf(b, "| `%s` | `%s` | %d | %d | %s |\n",
			mdCell(item.Scope), mdCell(item.Name), item.Tokens, item.BodyTokens, auxPayload)
	}
	if len(hidden) > 0 {
		var restFm, restBody, restAuxFiles, restAuxBytes, restAuxTok int
		for _, item := range hidden {
			restFm += item.Tokens
			restBody += item.BodyTokens
			restAuxFiles += item.AuxFileCount
			restAuxBytes += item.AuxBytes
			restAuxTok += item.AuxTokens
		}
		fmt.Fprintf(b, "| _..._ | _+%d more (see `--json`)_ | %d | %d | %d file(s) (%s, ~%d tok) |\n",
			len(hidden), restFm, restBody, restAuxFiles, formatBytesCompact(restAuxBytes), restAuxTok)
	}
	fmt.Fprintf(b, "| **HOST BASELINE** | **%d built-in skill(s) (Read-Only · 0 Penalty)** | **%d** | **%d** | **%d file(s) (%s, ~%d tok)** |\n",
		hb.SkillCount, hb.FrontmatterTokens, hb.BodyTokens, hb.AuxFileCount, formatBytesCompact(hb.AuxBytes), hb.AuxTokens)
}

type QuotaAuditOptions struct {
	NoLive bool
	JSON   bool
}

type QuotaAuditReport struct {
	Enabled   bool           `json:"enabled"`
	Offline   bool           `json:"offline"`
	Available bool           `json:"available"`
	Status    string         `json:"status"`
	Error     string         `json:"error,omitempty"`
	Snapshot  quota.Snapshot `json:"snapshot"`
}

type readonlyQuotaStore struct {
	db *store.DB
}

func (s *readonlyQuotaStore) Load(_ context.Context) (*quota.PersistedCache, error) {
	raw, ok, err := store.GetMeta(s.db.Q, store.KeyQuotaCache())
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil, err
	}
	var c quota.PersistedCache
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *readonlyQuotaStore) Save(_ context.Context, _ quota.PersistedCache) error { return nil }
func (s *readonlyQuotaStore) Clear(_ context.Context) error                        { return nil }

func AuditQuota(ctx context.Context, env config.Env, opts QuotaAuditOptions) (QuotaAuditReport, error) {
	if env == nil {
		env = config.OSEnv()
	}
	snapCfg := config.Load(env)

	var cacheStore quota.CacheStore
	if rawDB := snapCfg.EffectiveDBPath(env); rawDB != "" {
		if absDB, err := pathutil.Resolve(env.Cwd(), rawDB); err == nil {
			if st, statErr := os.Stat(string(absDB)); statErr == nil && !st.IsDir() {
				if db, openErr := store.Open(absDB, store.MustExist, store.ServerProfile); openErr == nil {
					defer func() { _ = db.Close() }()
					cacheStore = &readonlyQuotaStore{db: db}
				}
			}
		}
	}

	fetcher := quota.NewFetcher(
		quota.WithEnabled(snapCfg.QuotaWatch),
		quota.WithCacheStore(cacheStore),
	)

	var qSnap quota.Snapshot
	var fetchErr error
	if opts.NoLive {
		qSnap = fetcher.Snapshot(ctx)
	} else {
		qSnap, fetchErr = fetcher.Fetch(ctx, false)
	}

	offline := opts.NoLive || !qSnap.Available || fetchErr != nil
	errStr := qSnap.Error
	if fetchErr != nil && errStr == "" {
		errStr = fetchErr.Error()
	}

	return QuotaAuditReport{
		Enabled:   snapCfg.QuotaWatch,
		Offline:   offline,
		Available: qSnap.Available,
		Status:    qSnap.Status,
		Error:     errStr,
		Snapshot:  qSnap,
	}, nil
}

func RunQuotaAudit(ctx context.Context, env config.Env, opts QuotaAuditOptions) (string, error) {
	rep, err := AuditQuota(ctx, env, opts)
	if err != nil {
		return "", err
	}
	if opts.JSON {
		return formatJSON(rep)
	}
	return formatQuotaAuditMarkdown(rep), nil
}

func formatQuotaAuditMarkdown(rep QuotaAuditReport) string {
	var b strings.Builder
	b.WriteString("# agy-dart Quota Audit\n\n")
	fmt.Fprintf(&b, "- **QuotaWatch**: %t\n", rep.Enabled)
	fmt.Fprintf(&b, "- **Status**: %s (available=%t, offline=%t)\n", rep.Status, rep.Available, rep.Offline)
	if rep.Error != "" {
		fmt.Fprintf(&b, "- **Note**: %s\n", rep.Error)
	}
	writePool := func(name string, p *quota.Pool) {
		if p == nil {
			return
		}
		if p.FiveHour != nil {
			fmt.Fprintf(&b, "- **%s 5h**: %d%% remaining (level=%s, reset=%s)\n", name, p.FiveHour.RemainingPct, p.FiveHour.Level, p.FiveHour.ResetTime)
		}
		if p.Weekly != nil {
			fmt.Fprintf(&b, "- **%s Weekly**: %d%% remaining (level=%s, reset=%s)\n", name, p.Weekly.RemainingPct, p.Weekly.Level, p.Weekly.ResetTime)
		}
	}
	writePool("Gemini", rep.Snapshot.Gemini)
	writePool("ThirdParty", rep.Snapshot.ThirdParty)
	return b.String()
}

type MemoryAuditOptions struct {
	WorkspaceDir string
	MemoryDir    string
	Consolidate  bool
	DryRun       bool
	JSON         bool
}

type MemoryTopicReport struct {
	memorybank.TopicAudit
	AgeDays int `json:"ageDays"`
}

type MemoryAuditReport struct {
	WorkspaceDir       string                        `json:"workspaceDir"`
	MemoryRoot         string                        `json:"memoryRoot"`
	Enabled            bool                          `json:"enabled"`
	Exists             bool                          `json:"exists"`
	IndexExists        bool                          `json:"indexExists"`
	IndexRev           int                           `json:"indexRev"`
	IndexLines         int                           `json:"indexLines"`
	IndexBytes         int64                         `json:"indexBytes"`
	IndexAgeDays       int                           `json:"indexAgeDays"`
	NeedsConsolidation bool                          `json:"needsConsolidation"`
	Topics             []MemoryTopicReport           `json:"topics"`
	Consolidation      *memorybank.ConsolidateReport `json:"consolidation,omitempty"`
}

func AuditMemory(_ context.Context, env config.Env, opts MemoryAuditOptions) (MemoryAuditReport, error) {
	if env == nil {
		env = config.OSEnv()
	}
	snap := config.Load(env)

	wsDir := strings.TrimSpace(opts.WorkspaceDir)
	if wsDir == "" {
		wsDir = strings.TrimSpace(snap.DefaultCwd)
	}
	if wsDir == "" {
		wsDir = env.Cwd()
	}
	if wsDir != "" {
		if abs, err := filepath.Abs(wsDir); err == nil {
			wsDir = abs
		}
	}

	memDir := strings.TrimSpace(opts.MemoryDir)
	if memDir == "" {
		memDir = strings.TrimSpace(snap.MemoryDir)
	}
	if memDir == "" && wsDir != "" {
		memDir = filepath.Join(wsDir, ".agy-dart", "memory")
	}

	var bankOpts []memorybank.Option
	if snap.MemoryMaxIndexLines > 0 {
		bankOpts = append(bankOpts, memorybank.WithMaxIndexLines(snap.MemoryMaxIndexLines))
	}
	if snap.MemoryMaxTopicBytes > 0 {
		bankOpts = append(bankOpts, memorybank.WithMaxTopicBytes(snap.MemoryMaxTopicBytes))
	}
	bank, err := memorybank.New(memDir, bankOpts...)
	if err != nil {
		return MemoryAuditReport{}, err
	}

	var consol *memorybank.ConsolidateReport
	if opts.Consolidate {
		cRep, cErr := bank.Consolidate(opts.DryRun)
		if cErr != nil {
			return MemoryAuditReport{}, cErr
		}
		consol = &cRep
	}

	auditRep, err := bank.Audit()
	if err != nil {
		return MemoryAuditReport{}, err
	}

	_, statErr := os.Stat(string(bank.Root()))
	exists := statErr == nil

	now := time.Now()
	topics := make([]MemoryTopicReport, 0, len(auditRep.Topics))
	for _, t := range auditRep.Topics {
		ageDays := fileAgeDays(filepath.Join(string(bank.Root()), filepath.FromSlash(t.RelPath)), now)
		topics = append(topics, MemoryTopicReport{
			TopicAudit: t,
			AgeDays:    ageDays,
		})
	}

	return MemoryAuditReport{
		WorkspaceDir:       wsDir,
		MemoryRoot:         string(bank.Root()),
		Enabled:            snap.MemoryBank,
		Exists:             exists,
		IndexExists:        auditRep.IndexExists,
		IndexRev:           auditRep.IndexRev,
		IndexLines:         auditRep.IndexLines,
		IndexBytes:         auditRep.IndexBytes,
		IndexAgeDays:       fileAgeDays(filepath.Join(string(bank.Root()), memorybank.IndexFilename), now),
		NeedsConsolidation: auditRep.NeedsConsolidation,
		Topics:             topics,
		Consolidation:      consol,
	}, nil
}

func RunMemoryAudit(ctx context.Context, env config.Env, opts MemoryAuditOptions) (string, error) {
	rep, err := AuditMemory(ctx, env, opts)
	if err != nil {
		return "", err
	}
	if opts.JSON {
		return formatJSON(rep)
	}
	return formatMemoryAuditMarkdown(rep), nil
}

func fileAgeDays(p string, now time.Time) int {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	days := int(now.Sub(st.ModTime()).Hours() / 24)
	if days < 0 {
		return 0
	}
	return days
}

func formatMemoryAuditMarkdown(rep MemoryAuditReport) string {
	var b strings.Builder
	b.WriteString("# agy-dart Memory Bank Audit\n\n")
	fmt.Fprintf(&b, "- **Workspace**: `%s`\n", rep.WorkspaceDir)
	fmt.Fprintf(&b, "- **Memory Root**: `%s` (exists=%t, enabled=%t)\n", rep.MemoryRoot, rep.Exists, rep.Enabled)
	fmt.Fprintf(&b, "- **MEMORY.md**: exists=%t, rev=%d, lines=%d, bytes=%d, age=%dd\n",
		rep.IndexExists, rep.IndexRev, rep.IndexLines, rep.IndexBytes, rep.IndexAgeDays)
	fmt.Fprintf(&b, "- **Needs Consolidation**: %t\n", rep.NeedsConsolidation)
	if rep.Consolidation != nil {
		fmt.Fprintf(&b, "- **Consolidation**: dryRun=%t, changed=%t, topicsChanged=%d, removed=%d\n",
			rep.Consolidation.DryRun, rep.Consolidation.Changed, rep.Consolidation.TopicsChanged, rep.Consolidation.RemovedCount)
	}
	b.WriteString("\n| Topic | Rev | Entries | Bytes | Age (d) | Dups | OverQuota |\n")
	b.WriteString("| :--- | ---: | ---: | ---: | ---: | ---: | :--- |\n")
	for _, t := range rep.Topics {
		fmt.Fprintf(&b, "| `%s` | %d | %d | %d | %d | %d | %t |\n",
			t.Slug, t.Rev, t.EntryCount, t.Bytes, t.AgeDays, t.DuplicateEntries, t.OverQuota)
	}
	return b.String()
}

type transcriptCandidate struct {
	path  string
	mtime time.Time
}

func discoverTranscriptPaths(env config.Env, extraRoots []string, limit int) []string {
	var roots []string
	roots = append(roots, extraRoots...)
	if env != nil {
		if envDir, ok := env.Lookup("ANTIGRAVITY_GEMINI_DIR"); ok && strings.TrimSpace(envDir) != "" {
			for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
				roots = append(roots, filepath.Join(strings.TrimSpace(envDir), sub, "brain"))
			}
		}
		if home := strings.TrimSpace(env.Home()); home != "" {
			for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
				roots = append(roots, filepath.Join(home, ".gemini", sub, "brain"))
			}
		}
	}

	relChoices := [][]string{
		{".system_generated", "logs", "transcript.jsonl"},
		{".system_generated", "transcript.jsonl"},
		{"transcript.jsonl"},
		{".system_generated", "logs", "transcript_full.jsonl"},
		{".system_generated", "transcript_full.jsonl"},
		{"transcript_full.jsonl"},
	}

	seen := make(map[string]struct{})
	var candidates []transcriptCandidate

	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			convDir := filepath.Join(root, ent.Name())
			for _, segs := range relChoices {
				cand := filepath.Join(append([]string{convDir}, segs...)...)
				st, sErr := os.Stat(cand)
				if sErr != nil || st.IsDir() {
					continue
				}
				if _, dup := seen[cand]; dup {
					break
				}
				seen[cand] = struct{}{}
				candidates = append(candidates, transcriptCandidate{path: cand, mtime: st.ModTime()})
				break
			}
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].mtime.Equal(candidates[j].mtime) {
			return candidates[i].mtime.After(candidates[j].mtime)
		}
		return candidates[i].path < candidates[j].path
	})

	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}
	out := make([]string, len(candidates))
	for i, c := range candidates {
		out[i] = c.path
	}
	return out
}
