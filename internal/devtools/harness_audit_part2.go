package devtools

import (
	"agy-dart/internal/config"
	"agy-dart/internal/utf8cap"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

func discoverHarnessArtifacts(workspaceDir, configDir, homeDir string, workspaceOnly bool) []harnessArtifact {
	var artifacts []harnessArtifact
	seen := make(map[string]struct{})
	hookCount := 0

	addArtifact := func(a harnessArtifact, rootGuard string) {
		if !isRegularFilePath(a.filePath) {
			return
		}
		if rootGuard != "" && !isPathInsideDirReal(a.filePath, rootGuard) {
			return
		}
		key := canonicalPathKey(a.filePath)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		abs, _ := filepath.Abs(a.filePath)
		a.filePath = abs
		a.displayPath = harnessDisplayPath(abs, workspaceDir, configDir, homeDir)
		artifacts = append(artifacts, a)
		if a.kind == "hook" {
			hookCount++
		}
	}

	// 1. Workspace rules, skills, hooks
	if workspaceDir != "" && isDirectoryPath(workspaceDir) {
		for _, rel := range []string{"AGENTS.md", "CLAUDE.md", "GEMINI.md", ".cursorrules", filepath.Join(".gemini", "GEMINI.md")} {
			addArtifact(harnessArtifact{kind: "rule", scope: "workspace", filePath: filepath.Join(workspaceDir, rel)}, workspaceDir)
		}
		for _, rDir := range []string{filepath.Join(workspaceDir, ".gemini", "rules"), filepath.Join(workspaceDir, ".agents", "rules")} {
			for _, f := range listHarnessMarkdownsInDir(rDir, 20) {
				addArtifact(harnessArtifact{kind: "rule", scope: "workspace", filePath: f}, workspaceDir)
			}
		}
		if isRegularFilePath(filepath.Join(workspaceDir, "plugin.json")) {
			for _, f := range listHarnessMarkdownsInDir(filepath.Join(workspaceDir, "rules"), 20) {
				addArtifact(harnessArtifact{kind: "rule", scope: "workspace", filePath: f}, workspaceDir)
			}
		}

		for _, skillsRoot := range []string{
			filepath.Join(workspaceDir, ".agents", "skills"),
			filepath.Join(workspaceDir, ".gemini", "skills"),
			filepath.Join(workspaceDir, ".agent", "skills"),
			filepath.Join(workspaceDir, "skills"),
		} {
			for _, s := range listHarnessSkillMarkdowns(skillsRoot, 40) {
				addArtifact(harnessArtifact{
					kind:          "skill",
					scope:         "workspace",
					filePath:      s.filePath,
					skillName:     s.skillName,
					hasReferences: s.hasReferences,
				}, workspaceDir)
			}
		}

		wsHooksJSON := filepath.Join(workspaceDir, "hooks.json")
		if isRegularFilePath(wsHooksJSON) {
			for _, sp := range extractHookScriptsFromHooksJSON(wsHooksJSON, workspaceDir) {
				if hookCount >= maxHarnessHookFiles {
					break
				}
				addArtifact(harnessArtifact{kind: "hook", scope: "workspace", filePath: sp}, workspaceDir)
			}
			hooksDir := filepath.Join(workspaceDir, "hooks")
			for _, candDir := range []string{hooksDir, filepath.Join(hooksDir, "lib")} {
				if !isDirectoryPath(candDir) {
					continue
				}
				entries, err := os.ReadDir(candDir)
				if err != nil {
					continue
				}
				sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
				for _, ent := range entries {
					if hookCount >= maxHarnessHookFiles {
						break
					}
					if !ent.IsDir() && harnessHookScriptExtRE.MatchString(ent.Name()) {
						addArtifact(harnessArtifact{kind: "hook", scope: "workspace", filePath: filepath.Join(candDir, ent.Name())}, workspaceDir)
					}
				}
			}
		}
	}

	// 2. Global config & installed plugins (skipped in workspaceOnly mode)
	if !workspaceOnly && configDir != "" && isDirectoryPath(configDir) {
		for _, rel := range []string{"GEMINI.md", "AGENTS.md", "CLAUDE.md"} {
			addArtifact(harnessArtifact{kind: "rule", scope: "global", filePath: filepath.Join(configDir, rel)}, "")
		}
		for _, f := range listHarnessMarkdownsInDir(filepath.Join(configDir, "rules"), 20) {
			addArtifact(harnessArtifact{kind: "rule", scope: "global", filePath: f}, "")
		}
		for _, s := range listHarnessSkillMarkdowns(filepath.Join(configDir, "skills"), 40) {
			addArtifact(harnessArtifact{
				kind:          "skill",
				scope:         "global",
				filePath:      s.filePath,
				skillName:     s.skillName,
				hasReferences: s.hasReferences,
			}, "")
		}

		if parentHome := resolveHomeRootFromConfigDir(configDir); parentHome != "" {
			for _, s := range listHarnessSkillMarkdowns(filepath.Join(parentHome, ".agents", "skills"), 40) {
				addArtifact(harnessArtifact{
					kind:          "skill",
					scope:         "global",
					filePath:      s.filePath,
					skillName:     s.skillName,
					hasReferences: s.hasReferences,
				}, "")
			}
		} else if homeDir != "" {
			stdCfg, _ := filepath.Abs(filepath.Join(homeDir, ".gemini", "config"))
			absCfg, _ := filepath.Abs(configDir)
			same := absCfg == stdCfg
			if runtime.GOOS == "windows" {
				same = strings.EqualFold(absCfg, stdCfg)
			}
			if same {
				for _, s := range listHarnessSkillMarkdowns(filepath.Join(homeDir, ".agents", "skills"), 40) {
					addArtifact(harnessArtifact{
						kind:          "skill",
						scope:         "global",
						filePath:      s.filePath,
						skillName:     s.skillName,
						hasReferences: s.hasReferences,
					}, "")
				}
			}
		}

		for _, plugin := range discoverHarnessActivePlugins(configDir) {
			for _, f := range listHarnessMarkdownsInDir(filepath.Join(plugin.root, "rules"), 20) {
				addArtifact(harnessArtifact{kind: "rule", scope: "plugin", filePath: f, pluginName: plugin.name}, "")
			}
			for _, s := range listHarnessSkillMarkdowns(filepath.Join(plugin.root, "skills"), 40) {
				addArtifact(harnessArtifact{
					kind:          "skill",
					scope:         "plugin",
					filePath:      s.filePath,
					skillName:     s.skillName,
					hasReferences: s.hasReferences,
					pluginName:    plugin.name,
				}, "")
			}
			pHooks := filepath.Join(plugin.root, "hooks.json")
			if isRegularFilePath(pHooks) {
				for _, sp := range extractHookScriptsFromHooksJSON(pHooks, plugin.root) {
					if hookCount >= maxHarnessHookFiles {
						break
					}
					addArtifact(harnessArtifact{kind: "hook", scope: "plugin", filePath: sp, pluginName: plugin.name}, "")
				}
				pHooksLib := filepath.Join(plugin.root, "hooks", "lib")
				if isDirectoryPath(pHooksLib) {
					if entries, err := os.ReadDir(pHooksLib); err == nil {
						sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
						for _, ent := range entries {
							if hookCount >= maxHarnessHookFiles {
								break
							}
							if !ent.IsDir() && harnessHookScriptExtRE.MatchString(ent.Name()) {
								addArtifact(harnessArtifact{kind: "hook", scope: "plugin", filePath: filepath.Join(pHooksLib, ent.Name()), pluginName: plugin.name}, "")
							}
						}
					}
				}
			}
		}
	}

	return artifacts
}

func severityRank(sev string) int {
	switch sev {
	case "high":
		return 3
	case "warn":
		return 2
	case "info":
		return 1
	default:
		return 0
	}
}

func computeHarnessScore(findings []HarnessFinding) (int, HarnessScoreBreakdown) {
	var sb HarnessScoreBreakdown
	penalty := 0
	for _, f := range findings {
		switch f.Severity {
		case "high":
			sb.HighCount++
			penalty += 18
		case "warn":
			sb.WarnCount++
			penalty += 9
		default:
			sb.InfoCount++
			penalty += 3
		}
	}
	score := 100 - penalty
	if score < 0 {
		score = 0
	}
	return score, sb
}

func sortHarnessFindings(findings []HarnessFinding) []HarnessFinding {
	out := append([]HarnessFinding(nil), findings...)
	sort.Slice(out, func(i, j int) bool {
		ri, rj := severityRank(out[i].Severity), severityRank(out[j].Severity)
		if ri != rj {
			return ri > rj
		}
		if out[i].Code != out[j].Code {
			return out[i].Code < out[j].Code
		}
		if out[i].Target != out[j].Target {
			return out[i].Target < out[j].Target
		}
		return out[i].Line < out[j].Line
	})
	return out
}

// AuditHarness runs the read-only 0-LLM Prompt & Harness Ablation Audit.
func AuditHarness(opts HarnessAuditOptions) HarnessAuditReport {
	start := time.Now()
	env := opts.Env
	if env == nil {
		env = config.OSEnv()
	}

	homeDir := strings.TrimSpace(env.Home())
	ws := strings.TrimSpace(opts.Workspace)
	if ws == "" {
		ws = strings.TrimSpace(env.Cwd())
	}
	if ws != "" {
		if abs, err := filepath.Abs(ws); err == nil {
			ws = abs
		}
	}

	cfgDir := strings.TrimSpace(opts.ConfigDir)
	if cfgDir == "" && homeDir != "" {
		cfgDir = filepath.Join(homeDir, ".gemini", "config")
	}
	if cfgDir != "" {
		if abs, err := filepath.Abs(cfgDir); err == nil {
			cfgDir = abs
		}
	}

	artifacts := discoverHarnessArtifacts(ws, cfgDir, homeDir, opts.WorkspaceOnly)

	scannedFiles := make([]HarnessFileStats, 0, len(artifacts))
	findings := make([]HarnessFinding, 0)

	type crossPoleHit struct {
		target  string
		line    int
		excerpt string
	}
	type crossPoleRec struct {
		pair harnessConflictPair
		a    *crossPoleHit
		b    *crossPoleHit
	}
	crossRulePoles := make(map[string]*crossPoleRec)

	alwaysOnRuleTokens := 0
	skillBodyTokens := 0
	rulesScanned := 0
	skillsScanned := 0
	hooksScanned := 0

	for _, art := range artifacts {
		if art.kind == "hook" {
			src, ok := safeReadHarnessText(art.filePath, maxHarnessHookReadBytes)
			if !ok {
				continue
			}
			hooksScanned++
			res := AuditHookScript(src, HarnessHookMeta{DisplayPath: art.displayPath, Scope: art.scope})
			scannedFiles = append(scannedFiles, res.Stats)
			findings = append(findings, res.Findings...)
			continue
		}

		txt, ok := safeReadHarnessText(art.filePath, maxHarnessDocReadBytes)
		if !ok {
			continue
		}
		res := AuditMarkdownDocument(txt, HarnessDocMeta{
			Kind:          art.kind,
			DisplayPath:   art.displayPath,
			Scope:         art.scope,
			HasReferences: art.hasReferences,
		})
		scannedFiles = append(scannedFiles, res.Stats)
		findings = append(findings, res.Findings...)

		if art.kind == "rule" {
			rulesScanned++
			alwaysOnRuleTokens += res.Stats.Tokens
			for _, pair := range harnessConflictPairs {
				hit, ok := res.ConflictPoles[pair.id]
				if !ok {
					continue
				}
				rec := crossRulePoles[pair.id]
				if rec == nil {
					rec = &crossPoleRec{pair: pair}
					crossRulePoles[pair.id] = rec
				}
				if hit.A != nil && rec.a == nil {
					rec.a = &crossPoleHit{target: art.displayPath, line: hit.A.Line, excerpt: hit.A.Excerpt}
				}
				if hit.B != nil && rec.b == nil {
					rec.b = &crossPoleHit{target: art.displayPath, line: hit.B.Line, excerpt: hit.B.Excerpt}
				}
			}
		} else if art.kind == "skill" {
			skillsScanned++
			skillBodyTokens += res.Stats.BodyTokens
		}
	}

	// Cross-file Turn-0 rule conflict check (skip pairs already reported within the same file)
	for _, pair := range harnessConflictPairs {
		rec := crossRulePoles[pair.id]
		if rec != nil && rec.a != nil && rec.b != nil && rec.a.target != rec.b.target {
			findings = append(findings, HarnessFinding{
				Code:           "conflicting_directives_hint",
				Severity:       "warn",
				Target:         fmt.Sprintf("%s <-> %s", rec.a.target, rec.b.target),
				Kind:           "rule",
				Scope:          "cross-rule",
				Line:           rec.a.line,
				Metric:         "cross-file " + rec.pair.label,
				Message:        fmt.Sprintf("Opposing %s across always-on rules: %s:L%d vs %s:L%d.", rec.pair.label, rec.a.target, rec.a.line, rec.b.target, rec.b.line),
				Recommendation: "Resolve precedence explicitly or replace both with one context-matching rule.",
				Samples: []HarnessSample{
					{Line: rec.a.line, Excerpt: fmt.Sprintf("%s: %s", rec.a.target, rec.a.excerpt)},
					{Line: rec.b.line, Excerpt: fmt.Sprintf("%s: %s", rec.b.target, rec.b.excerpt)},
				},
			})
		}
	}

	sortedFindings := sortHarnessFindings(findings)
	score, sb := computeHarnessScore(sortedFindings)

	ablationSuggestions := make([]HarnessAblationSuggestion, 0, 5)
	seenCodes := make(map[string]struct{})
	for _, f := range sortedFindings {
		if len(ablationSuggestions) >= 5 {
			break
		}
		key := f.Code + ":" + f.Target
		if _, dup := seenCodes[key]; dup {
			continue
		}
		seenCodes[key] = struct{}{}
		ablationSuggestions = append(ablationSuggestions, HarnessAblationSuggestion{
			Code:     f.Code,
			Severity: f.Severity,
			Target:   f.Target,
			Action:   f.Recommendation,
		})
	}

	sort.Slice(scannedFiles, func(i, j int) bool {
		return scannedFiles[i].Path < scannedFiles[j].Path
	})

	wsLabel := filepath.Base(ws)
	if wsLabel == "" || wsLabel == "." || wsLabel == string(filepath.Separator) {
		wsLabel = ws
	}

	return HarnessAuditReport{
		OK:             true,
		Score:          score,
		ScoreBreakdown: sb,
		Summary: HarnessSummary{
			Workspace:          wsLabel,
			WorkspaceOnly:      opts.WorkspaceOnly,
			FilesScanned:       len(scannedFiles),
			RulesScanned:       rulesScanned,
			SkillsScanned:      skillsScanned,
			HooksScanned:       hooksScanned,
			AlwaysOnRuleTokens: alwaysOnRuleTokens,
			SkillBodyTokens:    skillBodyTokens,
			ElapsedMs:          time.Since(start).Milliseconds(),
		},
		GoldilocksNote:      GoldilocksCaveat,
		Findings:            sortedFindings,
		AblationSuggestions: ablationSuggestions,
		ScannedFiles:        scannedFiles,
	}
}

// FormatHarnessAuditMarkdown renders a compact Markdown report obeying the UTF-8 maxBytes budget.
func FormatHarnessAuditMarkdown(report HarnessAuditReport, maxBytes int) string {
	if !report.OK {
		reason := report.Reason
		if reason == "" {
			reason = "unknown_error"
		}
		return "Harness audit failed: " + reason
	}
	safeCap := DefaultMaxHarnessMDBytes
	if maxBytes > 0 {
		safeCap = maxBytes
		if safeCap < MinMaxHarnessMDBytes {
			safeCap = MinMaxHarnessMDBytes
		}
		if safeCap > MaxMaxHarnessMDBytes {
			safeCap = MaxMaxHarnessMDBytes
		}
	}

	s := report.Summary
	sb := report.ScoreBreakdown
	scopeSuffix := " (workspace + global)"
	if s.WorkspaceOnly {
		scopeSuffix = " (workspace-only)"
	}

	headerLines := []string{
		fmt.Sprintf("# agy-dart Harness & Prompt Ablation Audit (Score: %d/100)", report.Score),
		"",
		fmt.Sprintf("- **Scope**: `%s`%s | **Scanned**: %d rule(s), %d skill(s), %d hook(s)", s.Workspace, scopeSuffix, s.RulesScanned, s.SkillsScanned, s.HooksScanned),
		fmt.Sprintf("- **Estimated Tokens**: ~%d tok always-on rules | ~%d tok on-demand skill bodies | **Elapsed**: %dms", s.AlwaysOnRuleTokens, s.SkillBodyTokens, s.ElapsedMs),
		fmt.Sprintf("- **Findings**: %d high · %d warn · %d info", sb.HighCount, sb.WarnCount, sb.InfoCount),
	}

	footerLines := []string{
		"",
		fmt.Sprintf("> **Goldilocks Caveat**: %s", report.GoldilocksNote),
	}

	bodyLines := []string{"", "## Findings"}
	if len(report.Findings) == 0 {
		bodyLines = append(bodyLines, "- Clean: no outdated weak-model scaffolding anti-patterns detected.")
	} else {
		for _, f := range report.Findings {
			sev := strings.ToUpper(f.Severity)
			if sev == "" {
				sev = "INFO"
			}
			bodyLines = append(bodyLines, fmt.Sprintf("- **[%s] `%s`** (`%s:L%d` · %s): %s", sev, f.Code, f.Target, f.Line, f.Metric, f.Message))
			bodyLines = append(bodyLines, fmt.Sprintf("  - *Action*: %s", f.Recommendation))
			limit := len(f.Samples)
			if limit > 2 {
				limit = 2
			}
			for _, sm := range f.Samples[:limit] {
				bodyLines = append(bodyLines, fmt.Sprintf("  - *L%d*: `%s`", sm.Line, sm.Excerpt))
			}
		}
	}

	if len(report.AblationSuggestions) > 0 {
		bodyLines = append(bodyLines, "", "## Top Ablation Checklist (Test With Evals Before Deleting)")
		for _, item := range report.AblationSuggestions {
			bodyLines = append(bodyLines, fmt.Sprintf("- `%s` (`%s`): %s", item.Target, item.Code, item.Action))
		}
	}

	head := strings.Join(headerLines, "\n")
	tail := strings.Join(footerLines, "\n")
	full := head + "\n" + strings.Join(bodyLines, "\n") + "\n" + tail
	if len(full) <= safeCap {
		return full
	}

	const trimNote = "\n- ...(trimmed to budget; rerun with --json for full list)"
	fixedBytes := len(head) + len(tail) + len(trimNote) + 2
	budgetForBody := safeCap - fixedBytes
	if budgetForBody < 64 {
		budgetForBody = 64
	}
	var kept []string
	used := 0
	for _, line := range bodyLines {
		piece := "\n" + line
		if used+len(piece) > budgetForBody {
			break
		}
		kept = append(kept, line)
		used += len(piece)
	}
	var combined string
	if len(kept) > 0 {
		combined = head + "\n" + strings.Join(kept, "\n") + trimNote + "\n" + tail
	} else {
		combined = head + trimNote + "\n" + tail
	}
	if len(combined) <= safeCap {
		return combined
	}
	return utf8cap.Truncate(combined, safeCap)
}

// RunHarnessAudit executes AuditHarness and returns JSON or UTF-8 capped Markdown.
func RunHarnessAudit(_ context.Context, env config.Env, opts HarnessAuditOptions) (string, error) {
	if opts.Env == nil {
		opts.Env = env
	}
	rep := AuditHarness(opts)
	if opts.JSON {
		return formatJSON(rep)
	}
	return FormatHarnessAuditMarkdown(rep, opts.MaxBytes), nil
}

// HarnessAuditHelp returns CLI usage text for `agy-dart audit harness`.
func HarnessAuditHelp() string {
	return fmt.Sprintf(`Usage: agy-dart audit harness [options]   (alias: audit prompt)

Read-only 0-LLM static audit for outdated weak-model scaffolding in rules, skills, and hooks.

Options:
  --workspace <dir>         Workspace directory to scan (default: cwd)
  --config-dir <dir>        Global config dir (default: ~/.gemini/config)
  --workspace-only          Scan only workspace files (skip global config & installed plugins)
  --max-bytes <N>           UTF-8 byte cap for Markdown report (default: %d)
  --json                    Output machine-readable JSON report
  -h, --help                Show this help`, DefaultMaxHarnessMDBytes)
}
