package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const maxSkillFileBytes = 45000

var (
	reIndexFeatureLink = regexp.MustCompile(`\]\(\./([A-Za-z0-9._-]+\.md)\)`)
	reMachinePathLeak  = regexp.MustCompile(`(?i)([A-Z]:\\Users\\|/Users/[A-Za-z0-9._-]+/|/home/[A-Za-z0-9._-]+/|\\\\\.\\DISPLAY[0-9]+)`)
)

func runCheckFeatures(workspace string) error {
	skillDir := filepath.Join(workspace, ".agents", "skills", "verify-agy-dart")
	featuresDir := filepath.Join(skillDir, "features")
	indexPath := filepath.Join(featuresDir, "index.md")

	var errs []string

	skillMDPath := filepath.Join(skillDir, "SKILL.md")
	skillMDBytes, err := os.ReadFile(skillMDPath)
	if err != nil {
		errs = append(errs, fmt.Sprintf("read SKILL.md: %v", err))
	} else {
		checkSkillFrontmatter(string(skillMDBytes), &errs)
		checkSkillFileGuards(skillDir, skillMDPath, skillMDBytes, &errs)
	}

	maintPath := filepath.Join(skillDir, "MAINTAINING.md")
	if b, err := os.ReadFile(maintPath); err != nil {
		errs = append(errs, fmt.Sprintf("missing MAINTAINING.md: %v", err))
	} else {
		checkSkillFileGuards(skillDir, maintPath, b, &errs)
	}

	playbookPath := filepath.Join(skillDir, "DESKTOP-PLAYBOOK.md")
	if b, err := os.ReadFile(playbookPath); err != nil {
		errs = append(errs, fmt.Sprintf("missing DESKTOP-PLAYBOOK.md: %v", err))
	} else {
		checkSkillFileGuards(skillDir, playbookPath, b, &errs)
	}

	indexBytes, err := os.ReadFile(indexPath)
	if err != nil {
		return fmt.Errorf("read features/index.md: %w", err)
	}
	checkSkillFileGuards(skillDir, indexPath, indexBytes, &errs)

	linked := map[string]int{}
	for _, m := range reIndexFeatureLink.FindAllStringSubmatch(string(indexBytes), -1) {
		name := m[1]
		if name == "index.md" {
			continue
		}
		linked[name]++
		if linked[name] > 1 {
			errs = append(errs, fmt.Sprintf("features/index.md: duplicate link ./%s", name))
		}
	}

	entries, err := os.ReadDir(featuresDir)
	if err != nil {
		return fmt.Errorf("read features dir: %w", err)
	}
	diskFiles := map[string]bool{}
	var featureNames []string
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") || ent.Name() == "index.md" {
			continue
		}
		diskFiles[ent.Name()] = true
		featureNames = append(featureNames, ent.Name())
	}
	sort.Strings(featureNames)

	for name := range linked {
		if !diskFiles[name] {
			errs = append(errs, fmt.Sprintf("features/index.md: broken link ./%s (file missing)", name))
		}
	}
	for _, name := range featureNames {
		if linked[name] == 0 {
			errs = append(errs, fmt.Sprintf("features/%s: not linked from features/index.md", name))
		}
		full := filepath.Join(featuresDir, name)
		b, err := os.ReadFile(full)
		if err != nil {
			errs = append(errs, fmt.Sprintf("read features/%s: %v", name, err))
			continue
		}
		checkSkillFileGuards(skillDir, full, b, &errs)
		validateFeatureStructure(name, string(b), &errs)
	}

	_ = filepath.WalkDir(skillDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		rel, err := filepath.Rel(skillDir, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "SKILL.md" || rel == "MAINTAINING.md" || rel == "DESKTOP-PLAYBOOK.md" || rel == "features/index.md" || strings.HasPrefix(rel, "features/") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, fmt.Sprintf("read %s: %v", rel, err))
			return nil
		}
		checkSkillFileGuards(skillDir, path, b, &errs)
		return nil
	})

	desktopDir := filepath.Join(skillDir, "scripts", "desktope2e")
	goEntries, err := os.ReadDir(desktopDir)
	if err != nil {
		errs = append(errs, fmt.Sprintf("read scripts/desktope2e: %v", err))
	} else {
		for _, ent := range goEntries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") {
				continue
			}
			full := filepath.Join(desktopDir, ent.Name())
			b, err := os.ReadFile(full)
			if err != nil {
				errs = append(errs, fmt.Sprintf("read %s: %v", ent.Name(), err))
				continue
			}
			if len(b) >= maxSkillFileBytes {
				errs = append(errs, fmt.Sprintf("scripts/desktope2e/%s: %d bytes >= %d byte cap", ent.Name(), len(b), maxSkillFileBytes))
			}
			if ent.Name() != "check_features.go" && reMachinePathLeak.Match(b) {
				errs = append(errs, fmt.Sprintf("scripts/desktope2e/%s: machine-specific path match %q", ent.Name(), reMachinePathLeak.FindString(string(b))))
			}
		}
	}

	scriptsDir := filepath.Join(skillDir, "scripts")
	if scriptEntries, err := os.ReadDir(scriptsDir); err == nil {
		for _, ent := range scriptEntries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") {
				continue
			}
			full := filepath.Join(scriptsDir, ent.Name())
			b, err := os.ReadFile(full)
			if err != nil {
				errs = append(errs, fmt.Sprintf("read scripts/%s: %v", ent.Name(), err))
				continue
			}
			if m := reMachinePathLeak.FindString(string(b)); m != "" {
				errs = append(errs, fmt.Sprintf("scripts/%s: machine-specific path match %q", ent.Name(), m))
			}
		}
	} else {
		errs = append(errs, fmt.Sprintf("read scripts: %v", err))
	}

	skillsRoot := filepath.Join(workspace, ".agents", "skills")
	if skillRoots, err := os.ReadDir(skillsRoot); err == nil {
		for _, ent := range skillRoots {
			if !ent.IsDir() || !strings.HasPrefix(ent.Name(), "formal-") {
				continue
			}
			formalDir := filepath.Join(skillsRoot, ent.Name())
			_ = filepath.WalkDir(formalDir, func(path string, d os.DirEntry, walkErr error) error {
				if walkErr != nil || d.IsDir() {
					return nil
				}
				ext := strings.ToLower(filepath.Ext(d.Name()))
				if ext != ".go" && ext != ".md" {
					return nil
				}
				b, err := os.ReadFile(path)
				if err != nil {
					errs = append(errs, fmt.Sprintf("read %s: %v", path, err))
					return nil
				}
				rel, err := filepath.Rel(skillsRoot, path)
				if err != nil {
					rel = d.Name()
				}
				rel = filepath.ToSlash(rel)
				if len(b) >= maxSkillFileBytes {
					errs = append(errs, fmt.Sprintf(".agents/skills/%s: %d bytes >= %d byte cap", rel, len(b), maxSkillFileBytes))
				}
				if m := reMachinePathLeak.FindString(string(b)); m != "" {
					errs = append(errs, fmt.Sprintf(".agents/skills/%s: machine-specific path match %q", rel, m))
				}
				return nil
			})
		}
	} else {
		errs = append(errs, fmt.Sprintf("read .agents/skills: %v", err))
	}

	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(os.Stderr, "check-features FAIL:", e)
		}
		return fmt.Errorf("check-features failed with %d issue(s)", len(errs))
	}
	fmt.Printf("check-features: PASS (%d feature files verified in %s)\n", len(featureNames), featuresDir)
	return nil
}

func checkSkillFrontmatter(text string, errs *[]string) {
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		*errs = append(*errs, "SKILL.md: missing YAML frontmatter")
		return
	}
	rest := norm[4:]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		*errs = append(*errs, "SKILL.md: unterminated YAML frontmatter")
		return
	}
	fm := rest[:end]
	hasName := false
	hasDesc := false
	for _, line := range strings.Split(fm, "\n") {
		tr := strings.TrimSpace(line)
		if tr == "name: verify-agy-dart" {
			hasName = true
		}
		if strings.HasPrefix(tr, "description:") && len(strings.TrimSpace(strings.TrimPrefix(tr, "description:"))) > 2 {
			hasDesc = true
		}
	}
	if !hasName {
		*errs = append(*errs, "SKILL.md: frontmatter missing 'name: verify-agy-dart'")
	}
	if !hasDesc {
		*errs = append(*errs, "SKILL.md: frontmatter missing non-empty description")
	}
}

func checkSkillFileGuards(skillDir, path string, data []byte, errs *[]string) {
	rel, err := filepath.Rel(skillDir, path)
	if err != nil {
		rel = filepath.Base(path)
	}
	rel = filepath.ToSlash(rel)
	if len(data) >= maxSkillFileBytes {
		*errs = append(*errs, fmt.Sprintf("%s: %d bytes >= %d byte cap", rel, len(data), maxSkillFileBytes))
	}
	if m := reMachinePathLeak.FindString(string(data)); m != "" {
		*errs = append(*errs, fmt.Sprintf("%s: machine-specific path match %q", rel, m))
	}
}

func validateFeatureStructure(name, text string, errs *[]string) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	inFence := false
	h1Line := -1
	var h2Titles []string
	var h2Lines []int

	for i, raw := range lines {
		tr := strings.TrimSpace(raw)
		if strings.HasPrefix(tr, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if strings.HasPrefix(raw, "# ") && h1Line < 0 {
			h1Line = i
		} else if strings.HasPrefix(raw, "## ") {
			h2Titles = append(h2Titles, strings.TrimSpace(strings.TrimPrefix(raw, "## ")))
			h2Lines = append(h2Lines, i)
		}
	}

	if h1Line < 0 {
		*errs = append(*errs, fmt.Sprintf("features/%s: missing H1 title", name))
	}
	if len(h2Titles) != 4 {
		*errs = append(*errs, fmt.Sprintf("features/%s: expected 4 H2 headings, got %d (%v)", name, len(h2Titles), h2Titles))
		return
	}
	if h1Line >= 0 && h2Lines[0] > h1Line {
		intro := strings.TrimSpace(strings.Join(lines[h1Line+1:h2Lines[0]], "\n"))
		if intro == "" {
			*errs = append(*errs, fmt.Sprintf("features/%s: missing intro paragraph between H1 and first H2", name))
		}
	}
	if h2Titles[0] != "Sub-features" {
		*errs = append(*errs, fmt.Sprintf("features/%s: H2[1] = %q, want \"Sub-features\"", name, h2Titles[0]))
	}
	if h2Titles[1] != "How to get to it (user POV)" {
		*errs = append(*errs, fmt.Sprintf("features/%s: H2[2] = %q, want \"How to get to it (user POV)\"", name, h2Titles[1]))
	}
	if !strings.HasPrefix(h2Titles[2], "Driving it with ") {
		*errs = append(*errs, fmt.Sprintf("features/%s: H2[3] = %q, want prefix \"Driving it with \"", name, h2Titles[2]))
	}
	if h2Titles[3] != "Gotchas" {
		*errs = append(*errs, fmt.Sprintf("features/%s: H2[4] = %q, want \"Gotchas\"", name, h2Titles[3]))
	}

	driveSection := strings.Join(lines[h2Lines[2]+1:h2Lines[3]], "\n")
	if !strings.Contains(driveSection, "Preconditions:") {
		*errs = append(*errs, fmt.Sprintf("features/%s: 3rd H2 missing 'Preconditions:'", name))
	}
}
