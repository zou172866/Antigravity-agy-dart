package filters

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const (
	MaxFilteredOutputBytes = 7900
	maxProjectRulesBytes   = 64 * 1024
	maxProjectRulesCount   = 20
	maxCustomLineChars     = 4096
	maxCustomCmdChars      = 2048
)

var customRuleIDRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,47}$`)

type FilterOptions struct {
	Command  string
	MaxBytes int
	SourceID string
	Notes    []string
}

type Rule struct {
	ID                 string
	RawID              string
	Custom             bool
	PreserveTailOnFail bool
	MatchPattern       *regexp.Regexp
	KeepPattern        *regexp.Regexp
	DropPattern        *regexp.Regexp
	MaxLines           int
	matchFn            func(cmd string) (matched bool, skipTarget string)
	skipFn             func(skipTarget string) bool
	filterFn           func(combined string, exitCode int, opts *FilterOptions) string
}

type Rejection struct {
	ID      string `json:"id"`
	Field   string `json:"field"`
	Reason  string `json:"reason"`
	Pattern string `json:"pattern,omitempty"`
}

func IsSelfInvocation(cmd string) bool {
	if strings.Contains(cmd, "cli-filter.mjs") {
		return true
	}
	return selfAgyDartRE.MatchString(cmd)
}

var selfAgyDartRE = regexp.MustCompile(`(?:^|[\s"'/\\])agy-dart(?:\.exe)?["']?\s+cli-filter(?:\s|$)`)

var skipFlagTokens = map[string]bool{
	"--help": true, "-h": true, "--version": true, "-V": true,
	"--watch": true, "-w": true, "--ui": true, "--interactive": true, "-i": true,
	"--json": true, "--short": true, "-s": true, "--stat": true,
	"--numstat": true, "--shortstat": true, "--name-only": true, "--name-status": true,
	"-ojson": true, "-oyaml": true,
}

func hasGlobalSkipFlag(cmd string) bool {
	fields := strings.Fields(cmd)
	for i, tok := range fields {
		if skipFlagTokens[tok] {
			return true
		}
		for _, prefix := range []string{"--porcelain=", "--format=", "--pretty=", "--reporter=json", "--output=json", "--output=yaml", "-o=json", "-o=yaml"} {
			if strings.HasPrefix(tok, prefix) {
				return true
			}
		}
		if tok == "--porcelain" || tok == "--format" || tok == "--pretty" {
			return true
		}
		if (tok == "--reporter" || tok == "--output" || tok == "-o") && i+1 < len(fields) {
			next := fields[i+1]
			if tok == "--reporter" && next == "json" {
				return true
			}
			if (tok == "--output" || tok == "-o") && (next == "json" || next == "yaml" || strings.HasPrefix(next, "jsonpath") || strings.HasPrefix(next, "go-template")) {
				return true
			}
		}
	}
	return false
}

func Builtin() []Rule {
	return append([]Rule(nil), builtinRules...)
}

func Match(rules []Rule, cmd string, sh security.Shell) (Rule, bool) {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" || IsSelfInvocation(trimmed) {
		return Rule{}, false
	}
	_, inner, _, ok := security.UnwrapSafeCompoundCommand(trimmed)
	if !ok || !security.ShellSafe(inner, sh) {
		return Rule{}, false
	}
	if hasGlobalSkipFlag(inner) {
		return Rule{}, false
	}

	for _, r := range rules {
		if r.Custom && len(inner) > maxCustomCmdChars {
			continue
		}
		matched := false
		skipTarget := inner
		if r.matchFn != nil {
			matched, skipTarget = r.matchFn(inner)
		} else if r.MatchPattern != nil {
			matched = r.MatchPattern.MatchString(inner)
		}
		if !matched {
			continue
		}
		if r.skipFn != nil && r.skipFn(skipTarget) {
			return Rule{}, false
		}
		return r, true
	}
	return Rule{}, false
}

func Apply(r Rule, out []byte, exitCode int, b utf8cap.Budget) string {
	maxBytes := int(b)
	if maxBytes <= 0 {
		maxBytes = MaxFilteredOutputBytes
	}
	rawCombined := string(out)
	rawBytes := len(rawCombined)
	cleaned := StripANSIAndProgress(rawCombined)
	cleanedBytes := len(cleaned)

	completePassing := false
	if r.ID == "build-lint" {
		completePassing = cleanedBytes <= maxBytes
	} else if r.ID == "test-runner" {
		completePassing = rawBytes <= maxBytes && !startsLikeJSON(cleaned)
	}
	if exitCode == 0 && completePassing {
		return fitBudget(cleaned, utf8cap.Budget(maxBytes))
	}

	reserveFooter := 240
	if l := 160 + len(r.ID); l > reserveFooter {
		reserveFooter = l
	}
	bodyBudget := maxBytes - reserveFooter
	if bodyBudget < 256 {
		bodyBudget = 256
	}
	if bodyBudget > maxBytes {
		bodyBudget = maxBytes
	}

	opts := &FilterOptions{MaxBytes: bodyBudget}
	filtered := cleaned
	if r.filterFn != nil {
		filtered = r.filterFn(cleaned, exitCode, opts)
	} else if r.Custom {
		filtered = filterDeclarativeRule(r, cleaned, exitCode)
	}
	if filtered == "" && cleaned != "" {
		filtered = cleaned
	}

	if len(opts.Notes) == 0 && filtered == cleaned && cleanedBytes <= maxBytes {
		return fitBudget(cleaned, utf8cap.Budget(maxBytes))
	}

	truncated := false
	keepTail := exitCode != 0 && r.ID != ""
	reserve := 180
	if exitCode != 0 {
		reserve = 200
	}
	reserve += len(r.ID) + len(strings.Join(opts.Notes, ", "))
	if reserve < reserveFooter {
		reserve = reserveFooter
	}
	bodyBudget = maxBytes - reserve
	if bodyBudget < 0 {
		bodyBudget = 0
	}

	if len(filtered) > bodyBudget {
		if exitCode != 0 {
			if anchored, ok := CompactFailureWithErrorAnchors(filtered, bodyBudget); ok {
				filtered = anchored
				opts.Notes = append(opts.Notes, "error-anchors")
			} else if keepTail {
				filtered = TruncateHeadTailUTF8(filtered, bodyBudget, "")
			} else {
				filtered = utf8cap.Truncate(filtered, bodyBudget)
			}
		} else if r.ID == "build-lint" {
			filtered = fitBuildOutputEnds(filtered, bodyBudget)
		} else if !r.Custom {
			filtered = TruncateHeadTailUTF8(filtered, bodyBudget, "\n... [middle output omitted] ...\n")
		} else {
			filtered = utf8cap.Truncate(filtered, bodyBudget)
		}
		truncated = true
	}

	filteredBytes := len(filtered)
	savedBytes := rawBytes - filteredBytes
	if savedBytes < 0 {
		savedBytes = 0
	}
	wasFiltered := truncated || savedBytes >= 256 || len(opts.Notes) > 0
	if wasFiltered {
		pct := 0
		if rawBytes > 0 {
			pct = (savedBytes * 100) / rawBytes
		}
		metaParts := []string{
			fmt.Sprintf("rule=%s", r.ID),
			fmt.Sprintf("%dB -> %dB (-%d%%)", rawBytes, filteredBytes, pct),
		}
		metaParts = append(metaParts, opts.Notes...)
		capTag := ""
		if truncated {
			capTag = ", capped <=8.8KB"
		}
		footer := fmt.Sprintf("\n[agy-dart cli-filter: %s%s]", strings.Join(metaParts, ", "), capTag)
		if len(filtered)+len(footer) <= maxBytes {
			filtered += footer
		} else {
			rem := maxBytes - len(footer)
			if rem < 0 {
				rem = 0
			}
			if keepTail {
				filtered = TruncateHeadTailUTF8(filtered, rem, "") + footer
			} else {
				filtered = utf8cap.Truncate(filtered, rem) + footer
			}
		}
	}
	return fitBudget(filtered, utf8cap.Budget(maxBytes))
}

func fitBudget(s string, b utf8cap.Budget) string {
	s = utf8cap.WellFormed(s)
	if len(s) > int(b) {
		s = utf8cap.Truncate(s, int(b))
	}
	if utf8cap.EscapedLen(s) > int(b) {
		s = utf8cap.TruncateEscaped(s, b)
	}
	return s
}

type projectFiltersFile struct {
	Rules []json.RawMessage `json:"rules"`
}

type rawProjectRule struct {
	ID                 string `json:"id"`
	Match              string `json:"match"`
	Keep               string `json:"keep"`
	Drop               string `json:"drop"`
	MaxLines           *int   `json:"maxLines"`
	PreserveTailOnFail *bool  `json:"preserveTailOnFail"`
}

func LoadProject(root pathutil.Abs) (rules []Rule, rejected []Rejection) {
	if root == "" {
		return nil, nil
	}
	absPath := filepath.Join(string(root), ".agy-dart", "filters.json")
	st, err := os.Stat(absPath)
	if err != nil {
		return nil, nil
	}
	if !st.Mode().IsRegular() {
		return nil, []Rejection{{ID: "<file>", Field: "file", Reason: "not_a_file"}}
	}
	if st.Size() <= 0 {
		return nil, []Rejection{{ID: "<file>", Field: "file", Reason: "empty_file"}}
	}
	if st.Size() > maxProjectRulesBytes {
		return nil, []Rejection{{ID: "<file>", Field: "file", Reason: "file_too_large"}}
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, []Rejection{{ID: "<file>", Field: "file", Reason: "read_error"}}
	}
	raw := strings.TrimPrefix(string(data), "\uFEFF")
	var doc projectFiltersFile
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, []Rejection{{ID: "<file>", Field: "file", Reason: "invalid_json"}}
	}
	if doc.Rules == nil {
		return nil, []Rejection{{ID: "<file>", Field: "rules", Reason: "invalid_schema"}}
	}
	if len(doc.Rules) > maxProjectRulesCount {
		return nil, []Rejection{{ID: "<file>", Field: "rules", Reason: "too_many_rules"}}
	}

	seen := make(map[string]bool)
	for idx, entryRaw := range doc.Rules {
		var item rawProjectRule
		if err := json.Unmarshal(entryRaw, &item); err != nil {
			rejected = append(rejected, Rejection{ID: fmt.Sprintf("#%d", idx), Field: "entry", Reason: "invalid_entry"})
			continue
		}
		id := strings.TrimSpace(item.ID)
		if !customRuleIDRE.MatchString(id) {
			rejected = append(rejected, Rejection{ID: fmt.Sprintf("#%d", idx), Field: "id", Reason: "invalid_id"})
			continue
		}
		if seen[id] {
			rejected = append(rejected, Rejection{ID: id, Field: "id", Reason: "duplicate_id"})
			continue
		}
		if item.Match == "" {
			rejected = append(rejected, Rejection{ID: id, Field: "match", Reason: "missing_match"})
			continue
		}
		matchRE, err := security.CompileUserRegex(item.Match, false, false)
		if err != nil {
			rejected = append(rejected, Rejection{ID: id, Field: "match", Reason: classifyRegexErr(err), Pattern: item.Match})
			continue
		}
		var keepRE *regexp.Regexp
		if item.Keep != "" {
			keepRE, err = security.CompileUserRegex(item.Keep, false, false)
			if err != nil {
				rejected = append(rejected, Rejection{ID: id, Field: "keep", Reason: classifyRegexErr(err), Pattern: item.Keep})
				continue
			}
		}
		var dropRE *regexp.Regexp
		if item.Drop != "" {
			dropRE, err = security.CompileUserRegex(item.Drop, false, false)
			if err != nil {
				rejected = append(rejected, Rejection{ID: id, Field: "drop", Reason: classifyRegexErr(err), Pattern: item.Drop})
				continue
			}
		}

		maxLines := 80
		if item.MaxLines != nil && *item.MaxLines >= 1 {
			maxLines = *item.MaxLines
			if maxLines > 500 {
				maxLines = 500
			}
		}
		preserveTail := true
		if item.PreserveTailOnFail != nil {
			preserveTail = *item.PreserveTailOnFail
		}
		seen[id] = true
		rules = append(rules, Rule{
			ID:                 "custom:" + id,
			RawID:              id,
			Custom:             true,
			PreserveTailOnFail: preserveTail,
			MatchPattern:       matchRE,
			KeepPattern:        keepRE,
			DropPattern:        dropRE,
			MaxLines:           maxLines,
		})
	}
	return rules, rejected
}

func classifyRegexErr(err error) string {
	msg := err.Error()
	if strings.Contains(msg, "Unsafe regex") {
		return "unsafe_regex: " + msg
	}
	if strings.Contains(msg, "(?=") || strings.Contains(msg, "(?!") || strings.Contains(msg, "(?<=") || strings.Contains(msg, "(?<!") {
		return "unsupported syntax (lookaround): " + msg
	}
	return "invalid_regex: " + msg
}

func filterDeclarativeRule(r Rule, combined string, exitCode int) string {
	rawLines := strings.Split(combined, "\n")
	var nonEmpty []string
	for _, l := range rawLines {
		t := strings.TrimRight(l, " \t\r")
		if strings.TrimSpace(t) != "" {
			nonEmpty = append(nonEmpty, t)
		}
	}
	if len(nonEmpty) == 0 {
		return combined
	}

	testLine := func(re *regexp.Regexp, line string) bool {
		if len(line) > maxCustomLineChars {
			line = line[:maxCustomLineChars]
		}
		return re.MatchString(line)
	}

	isFail := exitCode != 0
	var survived, keepMatched, protectedErrors []string
	protectedSet := make(map[string]bool)

	for _, l := range nonEmpty {
		prot := isFail && failErrorLineRE.MatchString(l)
		keepHit := r.KeepPattern != nil && testLine(r.KeepPattern, l)
		if prot {
			survived = append(survived, l)
			protectedErrors = append(protectedErrors, l)
			protectedSet[l] = true
			if keepHit {
				keepMatched = append(keepMatched, l)
			}
			continue
		}
		if keepHit {
			survived = append(survived, l)
			keepMatched = append(keepMatched, l)
			continue
		}
		if r.DropPattern != nil && testLine(r.DropPattern, l) {
			continue
		}
		survived = append(survived, l)
	}

	var kept []string
	if r.KeepPattern != nil {
		if len(keepMatched) > 0 {
			if len(protectedErrors) > 0 {
				keepSet := make(map[string]bool, len(keepMatched))
				for _, k := range keepMatched {
					keepSet[k] = true
				}
				for _, l := range survived {
					if keepSet[l] || protectedSet[l] {
						kept = append(kept, l)
					}
				}
			} else {
				kept = keepMatched
			}
		} else if isFail {
			kept = survived
		} else {
			tailN := 20
			if r.MaxLines < tailN {
				tailN = r.MaxLines
			}
			if len(survived) > tailN {
				kept = survived[len(survived)-tailN:]
			} else {
				kept = survived
			}
		}
	} else {
		kept = survived
	}

	maxLines := r.MaxLines
	if maxLines <= 0 {
		maxLines = 80
	}
	if len(kept) > maxLines {
		if isFail && (r.PreserveTailOnFail || r.Custom || len(protectedErrors) > 0) {
			headCount := (maxLines * 35) / 100
			if headCount < 1 {
				headCount = 1
			}
			tailCount := maxLines - headCount
			if tailCount < 1 {
				tailCount = 1
			}
			headSlice := kept[:headCount]
			tailSlice := kept[len(kept)-tailCount:]
			omitted := len(kept) - len(headSlice) - len(tailSlice)
			var out []string
			out = append(out, headSlice...)
			if omitted > 0 {
				out = append(out, fmt.Sprintf("... [+%d lines omitted; tail preserved]", omitted))
			}
			out = append(out, tailSlice...)
			kept = out
		} else {
			omitted := len(kept) - maxLines
			kept = append(kept[:maxLines], fmt.Sprintf("... [+%d lines omitted]", omitted))
		}
	}
	return strings.Join(kept, "\n")
}

var (
	gitStatusRE   = regexp.MustCompile(`(?i)^git(?:\.exe)?\s+status(?:\s|$)`)
	gitDiffRE     = regexp.MustCompile(`(?i)^git(?:\.exe)?\s+diff(?:\s|$)`)
	gitLogRE      = regexp.MustCompile(`(?i)^git(?:\.exe)?\s+log(?:\s|$)`)
	testRunnerRE  = regexp.MustCompile(`(?i)^(?:(?:npm|pnpm|yarn|bun)(?:\.cmd|\.exe)?\s+(?:run\s+)?test(?:\s|$)|node(?:\.exe)?\s+--test(?:\s|$)|(?:npx(?:\.cmd)?\s+)?(?:vitest|jest|mocha|ava)(?:\s|$)|pytest(?:\s|$)|python(?:3)?(?:\.exe)?\s+-m\s+(?:pytest|unittest)(?:\s|$)|go(?:\.exe)?\s+test(?:\s|$)|cargo(?:\.exe)?\s+test(?:\s|$)|dotnet(?:\.exe)?\s+test(?:\s|$))`)
	buildLintRE   = regexp.MustCompile(`(?i)^(?:(?:npm|pnpm|yarn|bun)(?:\.cmd|\.exe)?\s+(?:run\s+)?(?:build|lint|typecheck|check)(?:\s|$)|(?:npx(?:\.cmd)?\s+)?(?:tsc|eslint|biome|vite\s+build|next\s+build|webpack)(?:\s|$)|ruff\s+check(?:\s|$)|mypy(?:\s|$)|flake8(?:\s|$)|cargo(?:\.exe)?\s+(?:build|check|clippy)(?:\s|$)|go(?:\.exe)?\s+(?:build|vet)(?:\s|$)|dotnet(?:\.exe)?\s+build(?:\s|$))`)
	pkgInstallRE  = regexp.MustCompile(`(?i)^(?:(?:npm|pnpm|yarn|bun)(?:\.cmd|\.exe)?\s+(?:install|i|ci|add|update)(?:\s|$)|(?:pip|pip3|uv\s+pip)(?:\.exe)?\s+install(?:\s|$))`)
	dockerBuildRE = regexp.MustCompile(`(?i)^docker(?:\.exe)?\s+(?:compose\s+)?build(?:\s|$)`)
	ghCliRE       = regexp.MustCompile(`(?i)^gh(?:\.exe)?\s+(?:pr\s+(?:view|diff|checks)|run\s+view|issue\s+view)(?:\s|$)`)
	kubectlRE     = regexp.MustCompile(`(?i)^kubectl(?:\.exe)?\s+(?:logs|describe|get)(?:\s|$)`)
	terraformRE   = regexp.MustCompile(`(?i)^terraform(?:\.exe)?\s+(?:plan|apply|validate)(?:\s|$)`)
	playwrightRE  = regexp.MustCompile(`(?i)^(?:(?:npx|pnpm|yarn|bunx)(?:\.cmd|\.exe)?\s+)?playwright(?:\.cmd|\.exe)?\s+test(?:\s|$)`)

	gitLogSkipRE    = regexp.MustCompile(`(?:^|\s)(?:-p|--patch|-u|--raw|--graph|--cc)(?:\s|$)`)
	ghSkipRE        = regexp.MustCompile(`(?:^|\s)(?:--web|--jq(?:=|\s)\S+|--template(?:=|\s)\S+)(?:\s|$)`)
	kubectlSkipRE   = regexp.MustCompile(`(?:^|\s)(?:-f|--follow)(?:\s|$)`)
	terraformSkipRE = regexp.MustCompile(`(?:^|\s)-json(?:\s|$)`)
)

var builtinRules = []Rule{
	{
		ID:           "git-status",
		MatchPattern: gitStatusRE,
		filterFn:     filterGitStatus,
	},
	{
		ID:           "git-diff",
		MatchPattern: gitDiffRE,
		matchFn: func(cmd string) (bool, string) {
			if !gitDiffRE.MatchString(cmd) {
				return false, ""
			}
			for _, tok := range strings.Fields(cmd) {
				if tok == "--" {
					break
				}
				if tok == "--color-words" || strings.HasPrefix(tok, "--color-words=") {
					return false, ""
				}
			}
			return true, cmd
		},
		filterFn: func(combined string, exitCode int, opts *FilterOptions) string {
			return FilterGitDiff(combined, exitCode, opts)
		},
	},
	{
		ID:           "git-log",
		MatchPattern: gitLogRE,
		skipFn:       func(s string) bool { return gitLogSkipRE.MatchString(s) },
		filterFn:     filterGitLog,
	},
	{
		ID:                 "test-runner",
		PreserveTailOnFail: true,
		MatchPattern:       testRunnerRE,
		filterFn:           filterTestRunner,
	},
	{
		ID:                 "build-lint",
		PreserveTailOnFail: true,
		MatchPattern:       buildLintRE,
		filterFn:           filterBuildLint,
	},
	{
		ID:                 "pkg-install",
		PreserveTailOnFail: true,
		MatchPattern:       pkgInstallRE,
		filterFn:           filterPkgInstall,
	},
	{
		ID:                 "docker-build",
		PreserveTailOnFail: true,
		MatchPattern:       dockerBuildRE,
		filterFn:           filterDockerBuild,
	},
	{
		ID:                 "gh-cli",
		PreserveTailOnFail: true,
		MatchPattern:       ghCliRE,
		skipFn:             func(s string) bool { return ghSkipRE.MatchString(s) },
		filterFn:           filterGhCli,
	},
	{
		ID:                 "kubectl",
		PreserveTailOnFail: true,
		MatchPattern:       kubectlRE,
		skipFn:             func(s string) bool { return kubectlSkipRE.MatchString(s) },
		filterFn:           filterKubectl,
	},
	{
		ID:                 "terraform",
		PreserveTailOnFail: true,
		MatchPattern:       terraformRE,
		skipFn:             func(s string) bool { return terraformSkipRE.MatchString(s) },
		filterFn:           filterTerraform,
	},
	{
		ID:                 "playwright",
		PreserveTailOnFail: true,
		MatchPattern:       playwrightRE,
		filterFn:           filterPlaywright,
	},
}

func startsLikeJSON(s string) bool {
	trimmed := strings.TrimSpace(s)
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
}

func filterGitStatus(combined string, exitCode int, _ *FilterOptions) string {
	if exitCode != 0 {
		return combined
	}
	var keep []string
	for _, raw := range strings.Split(combined, "\n") {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		low := strings.ToLower(t)
		if strings.HasPrefix(low, `(use "git `) ||
			strings.HasPrefix(low, "no changes added to commit") ||
			strings.HasPrefix(low, "nothing added to commit but untracked") {
			continue
		}
		keep = append(keep, strings.TrimRight(raw, " \t\r"))
	}
	return strings.Join(keep, "\n")
}

func FilterGitDiff(combined string, exitCode int, opts *FilterOptions) string {
	if exitCode != 0 {
		return combined
	}
	cmdStr := ""
	maxBytes := MaxFilteredOutputBytes
	sourceID := ""
	if opts != nil {
		cmdStr = opts.Command
		if opts.MaxBytes > 0 {
			maxBytes = opts.MaxBytes
		}
		sourceID = opts.SourceID
	}
	hasExplicitCtx := regexp.MustCompile(`(?:^|\s)(?:-U\s*\d+|--unified(?:=\d+)?|-W|--function-context|--word-diff(?:=\S+)?)(?:\s|$)`).MatchString(cmdStr)
	isWordDiff := regexp.MustCompile(`(?:^|\s)--word-diff(?:=\S+)?(?:\s|$)`).MatchString(cmdStr)

	type diffFile struct {
		name           string
		added, removed int
	}
	type diffEntry struct {
		text string
		kind string
	}

	lines := strings.Split(strings.ReplaceAll(combined, "\r\n", "\n"), "\n")
	var files []diffFile
	var cur *diffFile
	var entries []diffEntry
	inHunk := false

	for _, line := range lines {
		if (!isWordDiff || !inHunk) && regexp.MustCompile(`(?i)^(?:warning|error|fatal):`).MatchString(line) {
			entries = append(entries, diffEntry{text: line, kind: "meta"})
			continue
		}
		if strings.HasPrefix(line, "diff --git ") {
			inHunk = false
			name := parseGitDiffPath(line)
			if name == "" {
				name = line[11:]
			}
			files = append(files, diffFile{name: name})
			cur = &files[len(files)-1]
			entries = append(entries, diffEntry{text: "=== " + name, kind: "file"})
			continue
		}
		if !inHunk && (strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ")) {
			continue
		}
		if strings.HasPrefix(line, "@@ ") {
			inHunk = true
			entries = append(entries, diffEntry{text: line, kind: "hunk"})
			continue
		}
		if !inHunk {
			for _, p := range []string{"new file mode ", "deleted file mode ", "old mode ", "new mode ", "Binary files ", "rename from ", "rename to ", "copy from ", "copy to "} {
				if strings.HasPrefix(line, p) {
					entries = append(entries, diffEntry{text: line, kind: "meta"})
					break
				}
			}
			continue
		}
		if strings.Contains(line, "{+") || strings.Contains(line, "[-") {
			if cur != nil {
				if strings.Contains(line, "{+") {
					cur.added++
				}
				if strings.Contains(line, "[-") {
					cur.removed++
				}
			}
			entries = append(entries, diffEntry{text: line, kind: "change"})
			continue
		}
		if !isWordDiff {
			if strings.HasPrefix(line, "+") {
				if cur != nil {
					cur.added++
				}
				entries = append(entries, diffEntry{text: line, kind: "change"})
				continue
			}
			if strings.HasPrefix(line, "-") {
				if cur != nil {
					cur.removed++
				}
				entries = append(entries, diffEntry{text: line, kind: "change"})
				continue
			}
		}
		if strings.HasPrefix(line, " ") || line == "" || strings.HasPrefix(line, `\ No newline`) || isWordDiff {
			entries = append(entries, diffEntry{text: line, kind: "context"})
		}
	}

	if len(files) == 0 {
		return combined
	}

	var header []string
	header = append(header, fmt.Sprintf("Files changed: %d", len(files)))
	limit := len(files)
	if limit > 40 {
		limit = 40
	}
	for i := 0; i < limit; i++ {
		header = append(header, fmt.Sprintf("  %s (+%d / -%d)", files[i].name, files[i].added, files[i].removed))
	}
	if len(files) > 40 {
		header = append(header, fmt.Sprintf("  ... (+%d more files)", len(files)-40))
	}
	header = append(header, "")
	summaryHeader := strings.Join(header, "\n")

	hunkBudget := maxBytes - len(summaryHeader) - 180
	if hunkBudget < 800 {
		hunkBudget = 800
	}
	ctxHint := "ctx_search"
	if sourceID != "" {
		ctxHint = fmt.Sprintf(`ctx_search(sourceId:"%s")`, sourceID)
	}
	omitted := fmt.Sprintf("\n... [middle diff lines omitted; narrow with 'git diff -- <file>' or %s] ...\n", ctxHint)

	allLines := make([]string, len(entries))
	for i, e := range entries {
		allLines[i] = e.text
	}
	allText := strings.Join(allLines, "\n")
	if len(allText) <= hunkBudget {
		return summaryHeader + allText
	}
	if hasExplicitCtx {
		if opts != nil {
			opts.Notes = append(opts.Notes, "context-preserved, capped")
		}
		return summaryHeader + TruncateHeadTailUTF8(allText, hunkBudget, omitted)
	}

	keepCtx := make([]bool, len(entries))
	for i, e := range entries {
		if e.kind != "context" {
			keepCtx[i] = true
		}
		if e.kind == "change" {
			if i > 0 && entries[i-1].kind == "context" {
				keepCtx[i-1] = true
			}
			if i+1 < len(entries) && entries[i+1].kind == "context" {
				keepCtx[i+1] = true
			}
		}
	}
	var ctx1Lines []string
	dropped := 0
	for i, e := range entries {
		if keepCtx[i] {
			ctx1Lines = append(ctx1Lines, e.text)
		} else {
			dropped++
		}
	}
	ctx1Text := strings.Join(ctx1Lines, "\n")
	if len(ctx1Text) <= hunkBudget {
		if dropped > 0 && opts != nil {
			opts.Notes = append(opts.Notes, "context trimmed to 1 line")
		}
		return summaryHeader + ctx1Text
	}

	var compactLines []string
	for _, e := range entries {
		if e.kind != "context" {
			compactLines = append(compactLines, e.text)
		}
	}
	if opts != nil {
		opts.Notes = append(opts.Notes, "context compacted")
	}
	return summaryHeader + TruncateHeadTailUTF8(strings.Join(compactLines, "\n"), hunkBudget, omitted)
}

func parseGitDiffPath(line string) string {
	if len(line) <= 11 {
		return ""
	}
	rest := strings.TrimSpace(line[11:])
	if idx := strings.LastIndex(rest, " b/"); idx >= 0 {
		return strings.TrimSpace(rest[idx+3:])
	}
	if idx := strings.LastIndex(rest, ` "b/`); idx >= 0 {
		return strings.Trim(strings.TrimSpace(rest[idx+2:]), `"`)
	}
	return strings.TrimPrefix(rest, "a/")
}

var gitCommitHeaderRE = regexp.MustCompile(`(?i)^commit\s+([0-9a-f]{7,40})`)

func filterGitLog(combined string, exitCode int, opts *FilterOptions) string {
	if exitCode != 0 || len(combined) <= opts.MaxBytes {
		return combined
	}
	var commits []string
	commitIdx := -1
	var curHash, curAuthor, curDate, curMsg string
	sawHeader := false
	flush := func() {
		if curHash == "" {
			return
		}
		sha := curHash
		if len(sha) > 8 {
			sha = sha[:8]
		}
		var b strings.Builder
		b.WriteString(sha)
		if curDate != "" {
			b.WriteString(" [" + curDate + "]")
		}
		if curAuthor != "" {
			b.WriteString(" <" + curAuthor + ">")
		}
		if curMsg != "" {
			b.WriteString(" " + curMsg)
		}
		commits[commitIdx] = strings.TrimSpace(b.String())
		curHash, curAuthor, curDate, curMsg = "", "", "", ""
	}
	for _, raw := range strings.Split(combined, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if m := gitCommitHeaderRE.FindStringSubmatch(line); m != nil {
			sawHeader = true
			flush()
			curHash = m[1]
			commitIdx = len(commits)
			commits = append(commits, "")
			continue
		}
		if sawHeader {
			if strings.HasPrefix(line, "Author:") {
				a := strings.TrimSpace(line[7:])
				if lt := strings.IndexByte(a, '<'); lt >= 0 {
					a = strings.TrimSpace(a[:lt])
				}
				if len(a) > 24 {
					a = a[:24]
				}
				curAuthor = a
			} else if strings.HasPrefix(line, "Date:") {
				d := strings.TrimSpace(line[5:])
				if len(d) > 16 {
					d = d[:16]
				}
				curDate = d
			} else if curMsg == "" {
				m := strings.TrimSpace(line)
				if len(m) > 100 {
					m = m[:100]
				}
				curMsg = m
			}
		}
	}
	flush()
	if !sawHeader {
		return combined
	}
	return strings.Join(commits, "\n")
}

var (
	passReporterRE = regexp.MustCompile(`^\s*(?:TAP version \d+$|# Subtest: |ok \d+(?:\s+-\s|$)|[✔✓]\s+.*\([\d.]+\s*(?:ms|s)\)\s*$|--- PASS: |PASS\s+\S+\.(?:[cm]?[jt]sx?|py)\b|test \S+ \.\.\. ok$|---$|\.\.\.$|\d+\.\.\d+$)`)
	passNoiseRE    = regexp.MustCompile(`(?i)^\s*(?:✔|✓|ok\s+\d+|PASS\s+|test\s+\S+\s+\.\.\.\s+ok\s*$|---\s+PASS:|passed\b.*\[100%\]|\.\s*$)`)
	warnWordRE     = regexp.MustCompile(`(?i)\bwarn(?:ing)?\b`)
)

func filterTestRunner(combined string, exitCode int, opts *FilterOptions) string {
	if exitCode == 0 {
		if len(combined) <= opts.MaxBytes {
			return combined
		}
		lines := nonEmptyLines(combined)
		header := fmt.Sprintf("PASS (exit 0) — %d raw lines compacted:\n", len(lines))
		var kept []string
		for _, l := range lines {
			if !passReporterRE.MatchString(l) || warnWordRE.MatchString(l) || IsFailureAnchorLine(l, false) {
				kept = append(kept, l)
			}
		}
		if len(kept) == 0 {
			kept = lines
		}
		return header + strings.Join(kept, "\n")
	}

	var kept []string
	emptyRun := 0
	started := false
	for _, raw := range strings.Split(combined, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(line) == "" {
			if started && emptyRun == 0 {
				emptyRun = 1
				kept = append(kept, "")
			}
			continue
		}
		if passNoiseRE.MatchString(line) {
			continue
		}
		started = true
		emptyRun = 0
		kept = append(kept, line)
	}
	for len(kept) > 0 && kept[len(kept)-1] == "" {
		kept = kept[:len(kept)-1]
	}
	if len(kept) == 0 {
		return combined
	}
	kept[0] = strings.TrimLeft(kept[0], " \t")
	return strings.Join(kept, "\n")
}

var (
	buildMilestoneRE = regexp.MustCompile(`(?i)built in|compiled|finished|done in|succeeded|bundle|dist/`)
	diagnosticWordRE = regexp.MustCompile(`(?i)\b(?:warn(?:ing)?s?|deprecated|fallback|falling back|vulnerabilit(?:y|ies)|CrashLoopBackOff|OOMKilled|ImagePullBackOff|Unhealthy)\b`)
	buildProgressRE  = regexp.MustCompile(`(?i)^\s*(?:Compiling\s+|Downloading\s+|Updating\s+|Checking\s+|Fetching\s+|transforming\s*\(|rendering chunks|computing gzip)`)
)

func isCommandDiagnostic(line string) bool {
	return diagnosticWordRE.MatchString(line) || IsFailureAnchorLine(line, true)
}

func fitBuildOutputEnds(text string, maxBytes int) string {
	if maxBytes <= 0 || len(text) <= maxBytes {
		return text
	}
	marker := "\n... [middle build output omitted] ...\n"
	if maxBytes < 240 {
		marker = "..."
	}
	if maxBytes < len(marker)+2 {
		return utf8cap.Truncate(text, maxBytes)
	}
	avail := maxBytes - len(marker)
	head := strings.TrimRight(utf8cap.Truncate(text, avail/2), " \t\r\n")
	tail := strings.TrimLeft(truncateTailUTF8(text, avail-avail/2), " \t\r\n")
	return head + marker + tail
}

func filterBuildLint(combined string, exitCode int, opts *FilterOptions) string {
	if exitCode == 0 {
		if len(combined) <= opts.MaxBytes {
			return combined
		}
		lines := nonEmptyLines(combined)
		lastIdx := len(lines) - 1
		var highlights []string
		for i, l := range lines {
			diagHit := isCommandDiagnostic(l) || (i > 0 && isCommandDiagnostic(lines[i-1]))
			if diagHit || buildMilestoneRE.MatchString(l) || i == lastIdx {
				highlights = append(highlights, l)
			}
		}
		header := fmt.Sprintf("OK (exit 0) — %d raw lines compacted:\n", len(lines))
		if len(highlights) > 1 && len(header)+len(strings.Join(highlights, "\n")) <= opts.MaxBytes {
			return header + strings.Join(highlights, "\n")
		}
		return fitBuildOutputEnds(strings.Join(highlights, "\n"), opts.MaxBytes)
	}

	var kept []string
	for _, raw := range strings.Split(combined, "\n") {
		l := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(l) == "" {
			continue
		}
		if buildProgressRE.MatchString(l) && !isCommandDiagnostic(l) {
			continue
		}
		if len(kept) > 0 && kept[len(kept)-1] == l {
			continue
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, "\n")
}

func selectCommandEvidence(text string, exitCode int, maxBytes int, summaryRE *regexp.Regexp) string {
	if exitCode != 0 || len(text) <= maxBytes {
		return text
	}
	lines := nonEmptyLines(text)
	if len(lines) <= 2 {
		return text
	}
	diags := make([]bool, len(lines))
	for i, l := range lines {
		diags[i] = isCommandDiagnostic(l)
	}
	var highlights []string
	for i, l := range lines {
		essential := i == 0 || i == len(lines)-1 || diags[i] || (i > 0 && diags[i-1])
		if essential || summaryRE.MatchString(l) {
			highlights = append(highlights, l)
		}
	}
	joined := strings.Join(highlights, "\n")
	if joined == lines[0]+"\n"+lines[len(lines)-1] {
		return text
	}
	return joined
}

var (
	fundingNoiseRE = regexp.MustCompile(`(?i)^\s*\d+ packages? (?:are|is) looking for funding\s*$`)
	pkgSummaryRE   = regexp.MustCompile(`(?i)added|removed|changed|audited|up to date|done in|installed|successfully|resolved|packages`)
	dockerSummary  = regexp.MustCompile(`(?i)^#\d+\s+\[|naming to|exporting to image|FINISHED|Successfully built|Successfully tagged`)
	ghImportantRE  = regexp.MustCompile(`(?i)(?:^(?:title|state|author|labels|assignees|reviewers|projects|milestone|number|url|branch|head|base|status|conclusion|workflow|job|step|checks?):|\b(?:FAIL|FAILED|ERROR|WARN|WARNING|CANCELLED|TIMED_OUT|SKIPPED|PENDING|PASS|PASSED|SUCCESS)\b|[✓✔✘×✗])`)
	kubeProbeRE    = regexp.MustCompile(`(?i)(?:kube-probe|GET\s+\/(?:healthz|livez|readyz|metrics)\b).*\s200\b`)
	kubeSummaryRE  = regexp.MustCompile(`(?i)kube-probe|ErrImagePull|Evicted|BackOff|Pending|Terminating|Events:|Conditions:|Status:|State:|Restart Count:`)
	tfRefreshRE    = regexp.MustCompile(`(?i)^\s*\S+:\s+(?:Refreshing state|Reading\.\.\.|Read complete after|Still reading|Still creating|Still modifying|Still destroying)\b`)
	tfKeepRE       = regexp.MustCompile(`(?i)(?:^\s*#\s+\S+\s+(?:will be|must be|has changed|is tainted)|^\s*[+\-~!]\s+(?:resource|module|data)|^Plan:|^Apply complete!|^Destroy complete!|^No changes\.|^Success!|^Outputs:|^(?:│\s*)?(?:Error|Warning):|^[╷╵])`)
	pwPassLineRE   = regexp.MustCompile(`(?i)^\s*(?:✓|✔|ok\s+\d+)\s+\d+\s+\[[^\]]+\]`)
)

func filterPkgInstall(combined string, exitCode int, opts *FilterOptions) string {
	var clean []string
	for _, l := range strings.Split(combined, "\n") {
		if !fundingNoiseRE.MatchString(l) {
			clean = append(clean, l)
		}
	}
	return selectCommandEvidence(strings.Join(clean, "\n"), exitCode, opts.MaxBytes, pkgSummaryRE)
}

func filterDockerBuild(combined string, exitCode int, opts *FilterOptions) string {
	return selectCommandEvidence(combined, exitCode, opts.MaxBytes, dockerSummary)
}

func filterGhCli(combined string, exitCode int, opts *FilterOptions) string {
	if exitCode != 0 {
		return combined
	}
	if strings.HasPrefix(strings.TrimSpace(combined), "diff --git ") {
		return FilterGitDiff(combined, exitCode, opts)
	}
	return selectCommandEvidence(combined, exitCode, opts.MaxBytes, ghImportantRE)
}

func filterKubectl(combined string, exitCode int, opts *FilterOptions) string {
	if len(combined) <= opts.MaxBytes {
		return combined
	}
	lines := nonEmptyLines(combined)
	var deduped []string
	repeat := 0
	for _, l := range lines {
		if len(deduped) > 0 && deduped[len(deduped)-1] == l {
			repeat++
			continue
		}
		if repeat > 0 {
			deduped = append(deduped, fmt.Sprintf("  ... [repeated %dx]", repeat))
			repeat = 0
		}
		deduped = append(deduped, l)
	}
	if repeat > 0 {
		deduped = append(deduped, fmt.Sprintf("  ... [repeated %dx]", repeat))
	}
	if exitCode != 0 {
		return strings.Join(deduped, "\n")
	}
	var cleaned []string
	for _, l := range deduped {
		if !kubeProbeRE.MatchString(l) || isCommandDiagnostic(l) {
			cleaned = append(cleaned, l)
		}
	}
	return selectCommandEvidence(strings.Join(cleaned, "\n"), 0, opts.MaxBytes, kubeSummaryRE)
}

func filterTerraform(combined string, exitCode int, opts *FilterOptions) string {
	var kept []string
	for _, raw := range strings.Split(combined, "\n") {
		l := strings.TrimRight(raw, " \t\r")
		if !tfRefreshRE.MatchString(l) || isCommandDiagnostic(l) {
			kept = append(kept, l)
		}
	}
	return selectCommandEvidence(strings.Join(kept, "\n"), exitCode, opts.MaxBytes, tfKeepRE)
}

func filterPlaywright(combined string, exitCode int, opts *FilterOptions) string {
	var kept []string
	for _, raw := range strings.Split(combined, "\n") {
		l := strings.TrimRight(raw, " \t\r")
		if !pwPassLineRE.MatchString(l) {
			kept = append(kept, l)
		}
	}
	collapsed := strings.TrimSpace(strings.Join(kept, "\n"))
	if collapsed == "" {
		collapsed = combined
	}
	if exitCode == 0 {
		return filterTestRunner(collapsed, 0, opts)
	}
	return collapsed
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, raw := range strings.Split(s, "\n") {
		t := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(t) != "" {
			out = append(out, t)
		}
	}
	return out
}
