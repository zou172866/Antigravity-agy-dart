package filters

import (
	"agy-dart/internal/config"
	"agy-dart/internal/lazyre"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

const (
	MaxFilteredOutputBytes = 7900
	maxProjectRulesBytes   = 64 * 1024
	maxProjectRulesCount   = 20
	maxRulesCacheEntries   = 32
	maxCustomLineChars     = 4096
	maxCustomCmdChars      = 2048
)

var customRuleIDRE = lazyre.New(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,47}$`)

// IsValidCustomRuleID reports whether id conforms to the filters.json rule ID schema.
func IsValidCustomRuleID(id string) bool {
	return customRuleIDRE.MatchString(id)
}

type CommandEvalStatus string

const (
	EvalEmpty          CommandEvalStatus = "empty"
	EvalSelfInvocation CommandEvalStatus = "self_invocation"
	EvalMatched        CommandEvalStatus = "matched"
	EvalUnsafeShell    CommandEvalStatus = "unsafe_shell"
	EvalCoreSkipFlag   CommandEvalStatus = "core_skip_flag"
	EvalShortIS        CommandEvalStatus = "short_is_flag"
	EvalRuleSkipFlag   CommandEvalStatus = "rule_skip_flag"
	EvalCommandTooLong CommandEvalStatus = "command_too_long"
	EvalUnmatched      CommandEvalStatus = "unmatched"
)

type CommandEvaluation struct {
	Status CommandEvalStatus
	Rule   Rule
	Inner  string
	CDDir  string
}

type FilterOptions struct {
	Command       string
	MaxBytes      int
	SourceID      string
	PartialOutput bool
	Notes         []string
}

type Rule struct {
	ID                 string
	RawID              string
	Custom             bool
	PreserveTailOnFail bool
	AllowShortIS       bool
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

type FilterFileDiagnostics struct {
	Path          string      `json:"path"`
	Exists        bool        `json:"exists"`
	Error         string      `json:"error,omitempty"`
	LoadedCount   int         `json:"loadedCount"`
	LoadedIDs     []string    `json:"loadedIds"`
	RejectedCount int         `json:"rejectedCount"`
	Rejected      []Rejection `json:"rejected"`
}

type MatchOptions struct {
	Cwd               string
	FallbackCwd       string
	Env               config.Env
	GlobalFiltersPath string
	BuiltinOnly       bool
	ExcludeGlobal     bool
	Shell             security.Shell
}

func IsSelfInvocation(cmd string) bool {
	s := strings.TrimSpace(cmd)
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "&") && len(s) > 1 && s[1] != '&' {
		s = strings.TrimLeft(s[1:], " \t")
	}
	tokens, ok := tokenizeSelfInvocation(s)
	if !ok || len(tokens) < 2 {
		return false
	}
	exeBase := strings.ToLower(selfInvocationBase(tokens[0]))
	arg1 := tokens[1]
	arg1Lower := strings.ToLower(arg1)
	if (exeBase == "agy-dart" || exeBase == "agy-dart.exe") && arg1Lower == "cli-filter" {
		return true
	}
	if (exeBase == "node" || exeBase == "node.exe") && strings.ToLower(selfInvocationBase(arg1)) == "cli-filter.mjs" {
		return true
	}
	return false
}

func selfInvocationBase(tok string) string {
	idx := strings.LastIndexAny(tok, `/\`)
	if idx >= 0 {
		return tok[idx+1:]
	}
	return tok
}

// tokenizeSelfInvocation parses a single standalone command and returns false if
// any shell chaining, redirection, newline, or command substitution appears.
func tokenizeSelfInvocation(s string) ([]string, bool) {
	var tokens []string
	var cur strings.Builder
	hasCur := false
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if quote == '"' {
				if ch == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\' || s[i+1] == '$' || s[i+1] == '`') {
					cur.WriteByte(s[i+1])
					i++
					hasCur = true
					continue
				}
				if ch == '`' || (ch == '$' && i+1 < len(s) && s[i+1] == '(') {
					return nil, false
				}
			}
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			hasCur = true
			continue
		}
		switch ch {
		case ';', '|', '&', '<', '>', '`', '\n', '\r':
			return nil, false
		case '$':
			if i+1 < len(s) && s[i+1] == '(' {
				return nil, false
			}
			cur.WriteByte(ch)
			hasCur = true
		case '\'', '"':
			quote = ch
			hasCur = true
		case ' ', '\t':
			if hasCur {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasCur = false
			}
		default:
			cur.WriteByte(ch)
			hasCur = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	if hasCur {
		tokens = append(tokens, cur.String())
	}
	return tokens, true
}

var coreSkipFlagTokens = map[string]bool{
	"--help": true, "-h": true, "--version": true, "-V": true,
	"--watch": true, "-w": true, "--ui": true, "--interactive": true,
	"--json": true, "--short": true, "--stat": true,
	"--numstat": true, "--shortstat": true, "--name-only": true, "--name-status": true,
	"-ojson": true, "-oyaml": true,
}

func hasCoreSkipFlag(cmd string) bool {
	fields := strings.Fields(cmd)
	for i, tok := range fields {
		if coreSkipFlagTokens[tok] {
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

func hasShortISFlag(cmd string) bool {
	for _, tok := range strings.Fields(cmd) {
		if tok == "-i" || tok == "-s" {
			return true
		}
	}
	return false
}

func Builtin() []Rule {
	builtin := getBuiltinRules()
	return append([]Rule(nil), builtin...)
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
	if hasCoreSkipFlag(inner) {
		return Rule{}, false
	}
	shortIS := hasShortISFlag(inner)

	for _, r := range rules {
		if r.Custom {
			if shortIS || len(inner) > maxCustomCmdChars {
				continue
			}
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
		if shortIS && !r.AllowShortIS {
			return Rule{}, false
		}
		if r.skipFn != nil && r.skipFn(skipTarget) {
			return Rule{}, false
		}
		return r, true
	}
	return Rule{}, false
}

func resolveSearchDirs(cmd string, opts MatchOptions) []string {
	var home string
	if opts.Env != nil {
		home = resolveGlobalHomeDir(opts.Env)
	} else {
		home = resolveGlobalHomeDir(config.OSEnv())
	}

	baseCwd := strings.TrimSpace(opts.Cwd)
	if baseCwd == "" {
		if opts.Env != nil {
			baseCwd = strings.TrimSpace(opts.Env.Cwd())
		} else if wd, err := os.Getwd(); err == nil {
			baseCwd = wd
		}
	}

	var dirs []string
	seen := make(map[string]bool)
	addDir := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		if abs, err := filepath.Abs(d); err == nil {
			d = abs
		} else {
			d = filepath.Clean(d)
		}
		key := NormalizeFilterPathKey(d)
		if seen[key] {
			return
		}
		seen[key] = true
		dirs = append(dirs, d)
	}

	if cdDir, _, _, ok := security.UnwrapSafeCompoundCommand(strings.TrimSpace(cmd)); ok && cdDir != "" {
		expanded := pathutil.ExpandHome(cdDir, home)
		if !filepath.IsAbs(expanded) && baseCwd != "" {
			expanded = filepath.Join(baseCwd, expanded)
		}
		addDir(expanded)
	}
	addDir(baseCwd)
	if fb := strings.TrimSpace(opts.FallbackCwd); fb != "" {
		addDir(fb)
	}
	return dirs
}

// visitCustomRuleLayers visits project `.agy-dart/filters.json` rules first
// (in resolveSearchDirs order) and then unshadowed global `~/.agy-dart/filters.json`
// rules, stopping early if visit returns true on the project layer.
func visitCustomRuleLayers(cmd string, opts MatchOptions, visit func(rules []Rule) bool) {
	searchDirs := resolveSearchDirs(cmd, opts)
	projectIDs := make(map[string]bool)
	searchedFiles := make(map[string]bool)
	var projAll []Rule

	for _, dir := range searchDirs {
		absFile := filepath.Join(dir, ".agy-dart", "filters.json")
		searchedFiles[NormalizeFilterPathKey(absFile)] = true
		projRules, _, _ := loadFilterRulesCached(absFile)
		for _, r := range projRules {
			projectIDs[r.RawID] = true
			projAll = append(projAll, r)
		}
	}
	if len(projAll) > 0 && visit(projAll) {
		return
	}

	if !opts.ExcludeGlobal {
		globalPath := GlobalFilterRulesPath(opts.Env, opts.GlobalFiltersPath)
		if globalPath != "" && !searchedFiles[NormalizeFilterPathKey(globalPath)] {
			globalRules, _, _ := loadFilterRulesCached(globalPath)
			var unshadowed []Rule
			for _, r := range globalRules {
				if !projectIDs[r.RawID] {
					unshadowed = append(unshadowed, r)
				}
			}
			if len(unshadowed) > 0 {
				visit(unshadowed)
			}
		}
	}
}

// ResolveRulesForCommand returns all candidate rules in strict precedence order:
// Built-in FIRST, then project `.agy-dart/filters.json` (unwrapped `cd`/`Set-Location`
// target dir first, then caller cwd / fallback cwd), then user-global `~/.agy-dart/filters.json`
// (deduped when sharing a path with any project dir, and skipping global rules whose
// RawID is shadowed by a valid loaded project rule).
func ResolveRulesForCommand(cmd string, opts MatchOptions) []Rule {
	builtin := getBuiltinRules()
	out := make([]Rule, 0, len(builtin)+8)
	out = append(out, builtin...)
	if opts.BuiltinOnly {
		return out
	}
	visitCustomRuleLayers(cmd, opts, func(rules []Rule) bool {
		out = append(out, rules...)
		return false
	})
	return out
}

// EvaluateCommand classifies cmd using the exact same unwrapping, safety checks,
// skip flags, and rule precedence (Built-in -> Project -> Global) as MatchWithConfig.
func EvaluateCommand(cmd string, opts MatchOptions) CommandEvaluation {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return CommandEvaluation{Status: EvalEmpty}
	}
	if IsSelfInvocation(trimmed) {
		return CommandEvaluation{Status: EvalSelfInvocation}
	}
	cdDir, inner, _, ok := security.UnwrapSafeCompoundCommand(trimmed)
	if !ok || !security.ShellSafe(inner, opts.Shell) {
		return CommandEvaluation{Status: EvalUnsafeShell}
	}
	if hasCoreSkipFlag(inner) {
		return CommandEvaluation{Status: EvalCoreSkipFlag, Inner: inner, CDDir: cdDir}
	}
	shortIS := hasShortISFlag(inner)

	for _, r := range getBuiltinRules() {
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
		if shortIS && !r.AllowShortIS {
			return CommandEvaluation{Status: EvalShortIS, Rule: r, Inner: inner, CDDir: cdDir}
		}
		if r.skipFn != nil && r.skipFn(skipTarget) {
			return CommandEvaluation{Status: EvalRuleSkipFlag, Rule: r, Inner: inner, CDDir: cdDir}
		}
		return CommandEvaluation{Status: EvalMatched, Rule: r, Inner: inner, CDDir: cdDir}
	}

	if shortIS {
		return CommandEvaluation{Status: EvalShortIS, Inner: inner, CDDir: cdDir}
	}
	if len(inner) > maxCustomCmdChars {
		return CommandEvaluation{Status: EvalCommandTooLong, Inner: inner, CDDir: cdDir}
	}
	if opts.BuiltinOnly {
		return CommandEvaluation{Status: EvalUnmatched, Inner: inner, CDDir: cdDir}
	}

	var matched Rule
	found := false
	visitCustomRuleLayers(trimmed, opts, func(rules []Rule) bool {
		for _, r := range rules {
			if r.MatchPattern != nil && r.MatchPattern.MatchString(inner) {
				matched = r
				found = true
				return true
			}
		}
		return false
	})
	if found {
		return CommandEvaluation{Status: EvalMatched, Rule: matched, Inner: inner, CDDir: cdDir}
	}

	return CommandEvaluation{Status: EvalUnmatched, Inner: inner, CDDir: cdDir}
}

// MatchWithConfig matches cmd enforcing strict precedence: Built-in FIRST, then
// Project `.agy-dart/filters.json` (unwrapped `cd`/`Set-Location` target dir first,
// then caller cwd), then Global `~/.agy-dart/filters.json` (deduped, with valid
// project rules overriding global rules by RawID).
func MatchWithConfig(cmd string, opts MatchOptions) (Rule, bool) {
	ev := EvaluateCommand(cmd, opts)
	if ev.Status == EvalMatched {
		return ev.Rule, true
	}
	return Rule{}, false
}

// ResolveRuleByID resolves a rule by ID for execution/filtering (`cli-filter`):
// Built-in FIRST, then Project (checking `execCwd`/`cd` target + `FallbackCwd`),
// then Global (deduped, skipping valid project RawIDs), preferring rules whose
// MatchPattern matches the unwrapped command before falling back to ID-only match.
func ResolveRuleByID(ruleID, cmd string, opts MatchOptions) Rule {
	if ruleID == "" {
		return Rule{}
	}
	for _, r := range getBuiltinRules() {
		if r.ID == ruleID {
			return r
		}
	}

	innerCmd := strings.TrimSpace(cmd)
	if _, unwrappedInner, _, ok := security.UnwrapSafeCompoundCommand(innerCmd); ok && unwrappedInner != "" {
		innerCmd = unwrappedInner
	}
	canTestInner := innerCmd != "" && len(innerCmd) <= maxCustomCmdChars

	matchesID := func(r Rule) bool {
		return r.ID == ruleID || r.RawID == ruleID
	}

	resolved := Rule{ID: ruleID}
	visitCustomRuleLayers(cmd, opts, func(rules []Rule) bool {
		if canTestInner {
			for _, r := range rules {
				if matchesID(r) && r.MatchPattern != nil && r.MatchPattern.MatchString(innerCmd) {
					resolved = r
					return true
				}
			}
		}
		for _, r := range rules {
			if matchesID(r) {
				resolved = r
				return true
			}
		}
		return false
	})

	return resolved
}

func Apply(r Rule, out []byte, exitCode int, b utf8cap.Budget) string {
	return ApplyWithOptions(r, out, exitCode, b, FilterOptions{})
}

func ApplyWithOptions(r Rule, out []byte, exitCode int, b utf8cap.Budget, inOpts FilterOptions) string {
	return ApplyStringWithOptions(r, string(out), exitCode, b, inOpts)
}

func ApplyStringWithOptions(r Rule, rawCombined string, exitCode int, b utf8cap.Budget, inOpts FilterOptions) string {
	maxBytes := int(b)
	if maxBytes <= 0 {
		if inOpts.MaxBytes > 0 {
			maxBytes = inOpts.MaxBytes
		} else {
			maxBytes = MaxFilteredOutputBytes
		}
	}
	rawBytes := len(rawCombined)
	cleaned := StripANSIAndProgress(rawCombined)
	cleanedBytes := len(cleaned)

	completePassing := false
	if r.ID == "build-lint" {
		completePassing = cleanedBytes <= maxBytes
	} else if r.ID == "test-runner" {
		completePassing = rawBytes <= maxBytes && !startsLikeJSON(cleaned)
	}
	if exitCode == 0 && completePassing && !inOpts.PartialOutput && len(inOpts.Notes) == 0 {
		return fitBudget(cleaned, utf8cap.Budget(maxBytes))
	}

	sourceID := strings.TrimSpace(inOpts.SourceID)
	sourceHint := ""
	if sourceID != "" {
		adj := "full"
		if inOpts.PartialOutput {
			adj = "partial"
		}
		sourceHint = fmt.Sprintf(" %s output indexed as %s (query via agy-dart_context ctx_search)", adj, sourceID)
	} else if inOpts.PartialOutput {
		sourceHint = " partial output, not indexed"
	}

	reserveFooter := max(240, 160+len(r.ID)+len(sourceHint))
	jsonCrushThreshold := max(512, maxBytes-300)
	crushBudget := min(maxBytes, max(256, maxBytes-reserveFooter))

	opts := &FilterOptions{
		Command:  inOpts.Command,
		MaxBytes: crushBudget,
		SourceID: sourceID,
		Notes:    append([]string(nil), inOpts.Notes...),
	}
	// The footer describes both head/tail gaps and cut pipes. The JSON
	// compressor only knows how to describe a complete source or a prefix.
	crushOpts := CrushOptions{MaxBytes: crushBudget}
	if !inOpts.PartialOutput {
		crushOpts.SourceID = sourceID
	}

	filtered := ""
	crushedJSON := false
	truncated := false
	hasExplicitLineFilters := r.Custom && (r.KeepPattern != nil || r.DropPattern != nil)
	cleanedJSONChecked := false
	cleanedIsJSON := false
	checkCleanedJSON := func() bool {
		if !cleanedJSONChecked {
			cleanedIsJSON = IsJSONLike(cleaned)
			cleanedJSONChecked = true
		}
		return cleanedIsJSON
	}
	if !hasExplicitLineFilters && len(cleaned) > jsonCrushThreshold && checkCleanedJSON() {
		if crushed, ok := CrushJSONWithOptions(cleaned, crushOpts); ok && crushed.Crushed {
			filtered = crushed.Text
			crushedJSON = true
			opts.Notes = append(opts.Notes, "json-crushed")
		}
	}

	filteredJSONChecked := false
	filteredIsJSON := false
	checkFilteredJSON := func() bool {
		if filtered == cleaned {
			return checkCleanedJSON()
		}
		if !filteredJSONChecked {
			filteredIsJSON = IsJSONLike(filtered)
			filteredJSONChecked = true
		}
		return filteredIsJSON
	}

	if !crushedJSON {
		if r.filterFn != nil {
			filtered = r.filterFn(cleaned, exitCode, opts)
		} else if r.Custom {
			filtered = filterDeclarativeRule(r, cleaned, exitCode)
		} else {
			filtered = cleaned
		}
		if filtered == "" && cleaned != "" {
			filtered = cleaned
		}
		if len(filtered) > jsonCrushThreshold && checkFilteredJSON() {
			if crushed, ok := CrushJSONWithOptions(filtered, crushOpts); ok && crushed.Crushed {
				filtered = crushed.Text
				crushedJSON = true
				opts.Notes = append(opts.Notes, "json-crushed")
			}
		}
	}

	keepTail := exitCode != 0 && r.ID != ""
	computeBodyBudgetFor := func(notes []string) int {
		reserve := 180
		if exitCode != 0 {
			reserve = 200
		}
		reserve += len(r.ID) + len(strings.Join(notes, ", ")) + len(sourceHint)
		return max(0, maxBytes-max(reserve, reserveFooter))
	}
	buildFooter := func(filteredBytes int, notes []string, isTruncated bool) string {
		saved := max(0, rawBytes-filteredBytes)
		pct := 0
		if rawBytes > 0 {
			pct = int(math.Round(float64(saved) * 100.0 / float64(rawBytes)))
		}
		metaParts := []string{
			fmt.Sprintf("rule=%s", r.ID),
			fmt.Sprintf("%dB -> %dB (-%d%%)", rawBytes, filteredBytes, pct),
		}
		metaParts = append(metaParts, notes...)
		capTag := ""
		if isTruncated {
			capTag = ", capped <=8.8KB"
		}
		sourceSuffix := ""
		if sourceHint != "" {
			sourceSuffix = ";" + sourceHint
		}
		return fmt.Sprintf("\n[agy-dart cli-filter: %s%s%s]", strings.Join(metaParts, ", "), capTag, sourceSuffix)
	}

	diagGrouped := false
	skipDiagGroup := exitCode == 0 || crushedJSON || r.ID == "git-diff" || r.ID == "git-status" || checkFilteredJSON()
	if !skipDiagGroup {
		diagSource := filtered
		if !r.Custom && r.ID == "build-lint" {
			// Sample un-deduplicated cleaned output so consecutive duplicate
			// build/lint diagnostics keep accurate counts and 20-diag triggers.
			diagSource = cleaned
		}
		withinBudget := len(diagSource) <= maxBytes && utf8cap.EscapedLen(diagSource) <= maxBytes
		if !(withinBudget && sourceID == "" && len(diagSource) < 1024) {
			candNotes := append(append([]string(nil), opts.Notes...), "diag-grouped")
			candBodyBudget := computeBodyBudgetFor(candNotes)
			if dg := GroupDiagnostics(diagSource, DiagGroupBudget{
				TriggerBytes: maxBytes,
				RenderBytes:  candBodyBudget,
			}); dg.Grouped {
				candBody := dg.Text
				accept := true
				if withinBudget {
					candFooter := buildFooter(len(candBody), candNotes, false)
					candFinal := fitBodyWithFooter(candBody, candFooter, utf8cap.Budget(maxBytes), keepTail)
					var baseline string
					if !inOpts.PartialOutput && len(opts.Notes) == 0 && rawBytes-len(diagSource) < 256 {
						baseline = fitBudget(diagSource, utf8cap.Budget(maxBytes))
					} else {
						p0Footer := buildFooter(len(diagSource), opts.Notes, false)
						baseline = fitBodyWithFooter(diagSource, p0Footer, utf8cap.Budget(maxBytes), keepTail)
					}
					if len(candFinal) >= len(baseline) || utf8cap.EscapedLen(candFinal) >= utf8cap.EscapedLen(baseline) {
						accept = false
					}
				}
				if accept {
					filtered = candBody
					opts.Notes = candNotes
					diagGrouped = true
					if !withinBudget {
						truncated = true
					}
				}
			}
		}
	}

	if !diagGrouped && !inOpts.PartialOutput && len(opts.Notes) == 0 && !crushedJSON && filtered == cleaned && cleanedBytes <= maxBytes && utf8cap.EscapedLen(cleaned) <= maxBytes {
		return fitBudget(cleaned, utf8cap.Budget(maxBytes))
	}

	bodyBudget := computeBodyBudgetFor(opts.Notes)

	skipTemplateFold := diagGrouped || r.ID == "git-diff" || r.ID == "git-status"
	if !crushedJSON && !skipTemplateFold && len(filtered) > bodyBudget && !checkFilteredJSON() {
		if tpl := CollapseRepetitiveLogTemplates(filtered); tpl.Folded {
			filtered = tpl.Text
			truncated = true
			opts.Notes = append(opts.Notes, "template-folded")
			bodyBudget = computeBodyBudgetFor(opts.Notes)
		}
	}

	if !diagGrouped && len(filtered) > bodyBudget {
		if exitCode != 0 {
			var directives []string
			if (r.ID == "test-runner" || r.ID == "playwright") && HasTapDirective(filtered) {
				for _, line := range strings.Split(filtered, "\n") {
					if IsTapDirectiveResultLine(line) {
						directives = append(directives, line)
					}
				}
			}
			directiveText := strings.Join(directives, "\n")
			directiveBytes := len(directiveText)
			failureBudget := bodyBudget
			if len(directives) > 0 {
				filtered = StripTapDirectiveBlocks(filtered)
				tapReserve := max(0, min(bodyBudget-450, bodyBudget/5, directiveBytes+1))
				failureBudget = bodyBudget - tapReserve
			}
			if anchored, ok := CompactFailureWithErrorAnchors(filtered, failureBudget); ok {
				filtered = anchored
				opts.Notes = append(opts.Notes, "error-anchors")
			} else if keepTail {
				filtered = TruncateHeadTailUTF8(filtered, failureBudget, "")
			} else {
				filtered = utf8cap.Truncate(filtered, failureBudget)
			}
			if len(directives) > 0 {
				available := bodyBudget - len(filtered) - 1
				const marker = "... [TAP directives omitted] ..."
				extra := directiveText
				if directiveBytes > available {
					remaining := available - len(marker)
					var sample []string
					for _, line := range directives {
						size := len(line) + 1
						if size > remaining {
							continue
						}
						sample = append(sample, line)
						remaining -= size
					}
					if available >= len(marker) {
						sample = append(sample, marker)
						extra = strings.Join(sample, "\n")
					} else {
						extra = ""
					}
				}
				if extra != "" {
					if filtered != "" {
						filtered = filtered + "\n" + extra
					} else {
						filtered = extra
					}
				}
			}
		} else if (r.ID == "build-lint" || r.ID == "gradle") && !crushedJSON {
			filtered = fitBuildOutputEnds(filtered, bodyBudget)
		} else if !r.Custom && !crushedJSON {
			filtered = TruncateHeadTailUTF8(filtered, bodyBudget, "\n... [middle output omitted] ...\n")
		} else {
			filtered = utf8cap.Truncate(filtered, bodyBudget)
		}
		truncated = true
	}

	filteredBytes := len(filtered)
	footerRequired := inOpts.PartialOutput || truncated || crushedJSON || diagGrouped || len(opts.Notes) > 0
	if footerRequired || rawBytes-filteredBytes >= 256 {
		footer := buildFooter(filteredBytes, opts.Notes, truncated)
		preserveTail := keepTail || (!r.Custom && !crushedJSON)
		withFooter := fitBodyWithFooter(filtered, footer, utf8cap.Budget(maxBytes), preserveTail)
		if exitCode == 0 && !footerRequired && cleanedBytes <= maxBytes && utf8cap.EscapedLen(cleaned) <= maxBytes {
			baseline := fitBudget(cleaned, utf8cap.Budget(maxBytes))
			if len(withFooter) >= len(baseline) {
				return baseline
			}
		}
		return withFooter
	}
	return fitBudget(filtered, utf8cap.Budget(maxBytes))
}

func fitBodyWithFooter(body, footer string, b utf8cap.Budget, keepTail bool) string {
	body = utf8cap.WellFormed(body)
	footer = utf8cap.WellFormed(footer)
	limit := int(b)
	if limit <= 0 {
		return ""
	}
	footerEsc := utf8cap.EscapedLen(footer)
	footerRaw := len(footer)
	if footerEsc >= limit || footerRaw >= limit {
		return fitBudget(footer, b)
	}
	if len(body)+footerRaw <= limit && utf8cap.EscapedLen(body)+footerEsc <= limit {
		return body + footer
	}

	remEsc := limit - footerEsc
	remRaw := limit - footerRaw
	target := remRaw
	if remEsc < target {
		target = remEsc
	}
	cur := body
	marker := "\n... [middle output omitted] ...\n"
	for iter := 0; iter < 6 && target > 0; iter++ {
		if keepTail {
			cur = TruncateHeadTailUTF8(body, target, marker)
		} else {
			cur = utf8cap.Truncate(body, target)
		}
		curEsc := utf8cap.EscapedLen(cur)
		if len(cur)+footerRaw <= limit && curEsc+footerEsc <= limit {
			return cur + footer
		}
		over := curEsc - remEsc
		if rawOver := len(cur) - remRaw; rawOver > over {
			over = rawOver
		}
		if over <= 0 {
			over = 16
		}
		target -= over + 16
	}
	cur = utf8cap.TruncateEscaped(body, utf8cap.Budget(remEsc))
	if len(cur) > remRaw {
		cur = utf8cap.Truncate(cur, remRaw)
	}
	return cur + footer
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

type rulesCacheEntry struct {
	mtimeNs  int64
	size     int64
	rules    []Rule
	rejected []Rejection
}

var (
	rulesCacheMu    sync.Mutex
	rulesCache      = make(map[string]rulesCacheEntry)
	rulesCacheOrder []string
)

// NormalizeFilterPathKey returns a normalized absolute path key (lowercased on Windows).
func NormalizeFilterPathKey(absPath string) string {
	trimmed := strings.TrimSpace(absPath)
	if trimmed == "" {
		return ""
	}
	resolved := filepath.Clean(trimmed)
	if abs, err := filepath.Abs(resolved); err == nil {
		resolved = abs
	}
	if runtime.GOOS == "windows" {
		return strings.ToLower(resolved)
	}
	return resolved
}

func resolveGlobalHomeDir(env config.Env) string {
	if env == nil {
		env = config.OSEnv()
	}
	if runtime.GOOS == "windows" {
		if v, ok := env.Lookup("USERPROFILE"); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		if v, ok := env.Lookup("HOME"); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	} else {
		if v, ok := env.Lookup("HOME"); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		if v, ok := env.Lookup("USERPROFILE"); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return strings.TrimSpace(env.Home())
}

// GlobalFilterRulesPath resolves the user-global filters.json path (`~/.agy-dart/filters.json`),
// honoring explicitPath or `AGY_DART_FILTERS_PATH` overrides.
func GlobalFilterRulesPath(env config.Env, explicitPath string) string {
	if env == nil {
		env = config.OSEnv()
	}
	rawCustom := strings.TrimSpace(explicitPath)
	if rawCustom == "" {
		if v, ok := env.Lookup("AGY_DART_FILTERS_PATH"); ok && strings.TrimSpace(v) != "" {
			rawCustom = strings.TrimSpace(v)
		}
	}
	home := resolveGlobalHomeDir(env)
	if rawCustom != "" {
		expanded := pathutil.ExpandHome(rawCustom, home)
		if !filepath.IsAbs(expanded) {
			if cwd := strings.TrimSpace(env.Cwd()); cwd != "" {
				expanded = filepath.Join(cwd, expanded)
			}
		}
		if abs, err := filepath.Abs(expanded); err == nil {
			return abs
		}
		return filepath.Clean(expanded)
	}
	if home == "" {
		return ""
	}
	absHome := filepath.Clean(home)
	if a, err := filepath.Abs(absHome); err == nil {
		absHome = a
	}
	return filepath.Join(absHome, ".agy-dart", "filters.json")
}

type parsedFilterFile struct {
	exists   bool
	fileErr  string
	stat     os.FileInfo
	rules    []Rule
	rejected []Rejection
}

func parseFilterFile(absPath string) parsedFilterFile {
	if strings.TrimSpace(absPath) == "" {
		return parsedFilterFile{}
	}
	st, err := os.Stat(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return parsedFilterFile{exists: false}
		}
		return parsedFilterFile{exists: false, fileErr: "stat_error"}
	}
	if !st.Mode().IsRegular() {
		return parsedFilterFile{exists: true, stat: st, fileErr: "not_a_file"}
	}
	if st.Size() <= 0 {
		return parsedFilterFile{exists: true, stat: st, fileErr: "empty_file"}
	}
	if st.Size() > maxProjectRulesBytes {
		return parsedFilterFile{exists: true, stat: st, fileErr: "file_too_large"}
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return parsedFilterFile{exists: true, stat: st, fileErr: "read_error"}
	}
	raw := strings.TrimPrefix(string(data), "\uFEFF")
	var doc projectFiltersFile
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return parsedFilterFile{exists: true, stat: st, fileErr: "invalid_json"}
	}
	if doc.Rules == nil {
		return parsedFilterFile{exists: true, stat: st, fileErr: "invalid_schema"}
	}
	if len(doc.Rules) > maxProjectRulesCount {
		return parsedFilterFile{exists: true, stat: st, fileErr: "too_many_rules"}
	}

	var rules []Rule
	var rejected []Rejection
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
	return parsedFilterFile{
		exists:   true,
		stat:     st,
		rules:    rules,
		rejected: rejected,
	}
}

func deleteCacheKeyLocked(key string) {
	if _, ok := rulesCache[key]; !ok {
		return
	}
	delete(rulesCache, key)
	for i, k := range rulesCacheOrder {
		if k == key {
			rulesCacheOrder = append(rulesCacheOrder[:i], rulesCacheOrder[i+1:]...)
			break
		}
	}
}

func loadFilterRulesCached(absPath string) ([]Rule, []Rejection, string) {
	if strings.TrimSpace(absPath) == "" {
		return nil, nil, ""
	}
	cacheKey := NormalizeFilterPathKey(absPath)

	st, err := os.Stat(absPath)
	if err != nil {
		rulesCacheMu.Lock()
		deleteCacheKeyLocked(cacheKey)
		rulesCacheMu.Unlock()
		return nil, nil, ""
	}
	if !st.Mode().IsRegular() {
		rulesCacheMu.Lock()
		deleteCacheKeyLocked(cacheKey)
		rulesCacheMu.Unlock()
		return nil, []Rejection{{ID: "<file>", Field: "file", Reason: "not_a_file"}}, "not_a_file"
	}
	if st.Size() <= 0 {
		rulesCacheMu.Lock()
		deleteCacheKeyLocked(cacheKey)
		rulesCacheMu.Unlock()
		return nil, []Rejection{{ID: "<file>", Field: "file", Reason: "empty_file"}}, "empty_file"
	}
	if st.Size() > maxProjectRulesBytes {
		rulesCacheMu.Lock()
		deleteCacheKeyLocked(cacheKey)
		rulesCacheMu.Unlock()
		return nil, []Rejection{{ID: "<file>", Field: "file", Reason: "file_too_large"}}, "file_too_large"
	}

	mtimeNs := st.ModTime().UnixNano()
	size := st.Size()
	rulesCacheMu.Lock()
	if ent, ok := rulesCache[cacheKey]; ok && ent.mtimeNs == mtimeNs && ent.size == size {
		rCopy := append([]Rule(nil), ent.rules...)
		rejCopy := append([]Rejection(nil), ent.rejected...)
		rulesCacheMu.Unlock()
		return rCopy, rejCopy, ""
	}
	rulesCacheMu.Unlock()

	parsed := parseFilterFile(absPath)
	if parsed.fileErr != "" {
		rulesCacheMu.Lock()
		deleteCacheKeyLocked(cacheKey)
		rulesCacheMu.Unlock()
		field := "file"
		if parsed.fileErr == "invalid_schema" || parsed.fileErr == "too_many_rules" {
			field = "rules"
		}
		return nil, []Rejection{{ID: "<file>", Field: field, Reason: parsed.fileErr}}, parsed.fileErr
	}

	rulesCacheMu.Lock()
	if _, exists := rulesCache[cacheKey]; exists {
		deleteCacheKeyLocked(cacheKey)
	}
	for len(rulesCacheOrder) >= maxRulesCacheEntries {
		oldest := rulesCacheOrder[0]
		rulesCacheOrder = rulesCacheOrder[1:]
		delete(rulesCache, oldest)
	}
	rulesCache[cacheKey] = rulesCacheEntry{
		mtimeNs:  mtimeNs,
		size:     size,
		rules:    append([]Rule(nil), parsed.rules...),
		rejected: append([]Rejection(nil), parsed.rejected...),
	}
	rulesCacheOrder = append(rulesCacheOrder, cacheKey)
	rulesCacheMu.Unlock()

	return parsed.rules, parsed.rejected, ""
}

func inspectFilterFile(absPath string) FilterFileDiagnostics {
	if strings.TrimSpace(absPath) == "" {
		return FilterFileDiagnostics{
			LoadedIDs: []string{},
			Rejected:  []Rejection{},
		}
	}
	parsed := parseFilterFile(absPath)
	ids := make([]string, len(parsed.rules))
	for i, r := range parsed.rules {
		ids[i] = r.RawID
	}
	rej := parsed.rejected
	if rej == nil {
		rej = []Rejection{}
	}
	return FilterFileDiagnostics{
		Path:          absPath,
		Exists:        parsed.exists,
		Error:         parsed.fileErr,
		LoadedCount:   len(parsed.rules),
		LoadedIDs:     ids,
		RejectedCount: len(rej),
		Rejected:      rej,
	}
}

func InspectProject(root pathutil.Abs) FilterFileDiagnostics {
	if root == "" {
		return inspectFilterFile("")
	}
	absPath := filepath.Join(string(root), ".agy-dart", "filters.json")
	return inspectFilterFile(absPath)
}

func InspectGlobal(env config.Env, explicitPath string) FilterFileDiagnostics {
	absPath := GlobalFilterRulesPath(env, explicitPath)
	return inspectFilterFile(absPath)
}

func LoadProject(root pathutil.Abs) (rules []Rule, rejected []Rejection) {
	if root == "" {
		return nil, nil
	}
	absPath := filepath.Join(string(root), ".agy-dart", "filters.json")
	rules, rejected, _ = loadFilterRulesCached(absPath)
	return rules, rejected
}

func LoadGlobal(env config.Env, explicitPath string) (rules []Rule, rejected []Rejection) {
	absPath := GlobalFilterRulesPath(env, explicitPath)
	if absPath == "" {
		return nil, nil
	}
	rules, rejected, _ = loadFilterRulesCached(absPath)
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
	gitStatusRE   = lazyre.New(`(?i)^git(?:\.exe)?\s+status(?:\s|$)`)
	gitDiffRE     = lazyre.New(`(?i)^git(?:\.exe)?\s+diff(?:\s|$)`)
	gitLogRE      = lazyre.New(`(?i)^git(?:\.exe)?\s+log(?:\s|$)`)
	testRunnerRE  = lazyre.New(`(?i)^(?:(?:npm|pnpm|yarn|bun)(?:\.cmd|\.exe)?\s+(?:run\s+)?test(?:\s|$)|node(?:\.exe)?\s+--test(?:\s|$)|(?:npx(?:\.cmd)?\s+)?(?:vitest|jest|mocha|ava)(?:\s|$)|pytest(?:\s|$)|python(?:3)?(?:\.exe)?\s+-m\s+(?:pytest|unittest)(?:\s|$)|go(?:\.exe)?\s+test(?:\s|$)|cargo(?:\.exe)?\s+test(?:\s|$)|dotnet(?:\.exe)?\s+test(?:\s|$))`)
	buildLintRE   = lazyre.New(`(?i)^(?:(?:npm|pnpm|yarn|bun)(?:\.cmd|\.exe)?\s+(?:run\s+)?(?:build|lint|typecheck|check)(?:\s|$)|(?:npx(?:\.cmd)?\s+)?(?:tsc|eslint|biome|vite\s+build|next\s+build|webpack)(?:\s|$)|ruff\s+check(?:\s|$)|mypy(?:\s|$)|flake8(?:\s|$)|cargo(?:\.exe)?\s+(?:build|check|clippy)(?:\s|$)|go(?:\.exe)?\s+(?:build|vet)(?:\s|$)|dotnet(?:\.exe)?\s+build(?:\s|$))`)
	pkgInstallRE  = lazyre.New(`(?i)^(?:(?:npm|pnpm|yarn|bun)(?:\.cmd|\.exe)?\s+(?:install|i|ci|add|update)(?:\s|$)|(?:pip|pip3|uv\s+pip)(?:\.exe)?\s+install(?:\s|$))`)
	dockerBuildRE = lazyre.New(`(?i)^docker(?:\.exe)?\s+(?:compose\s+)?build(?:\s|$)`)
	ghCliRE       = lazyre.New(`(?i)^gh(?:\.exe)?\s+(?:pr\s+(?:view|diff|checks)|run\s+view|issue\s+view)(?:\s|$)`)
	kubectlRE     = lazyre.New(`(?i)^kubectl(?:\.exe)?\s+(?:logs|describe|get)(?:\s|$)`)
	terraformRE   = lazyre.New(`(?i)^terraform(?:\.exe)?\s+(?:plan|apply|validate)(?:\s|$)`)
	playwrightRE  = lazyre.New(`(?i)^(?:(?:npx|pnpm|yarn|bunx)(?:\.cmd|\.exe)?\s+)?playwright(?:\.cmd|\.exe)?\s+test(?:\s|$)`)

	gitLogSkipRE    = lazyre.New(`(?:^|\s)(?:-p|--patch|-u|--raw|--graph|--cc)(?:\s|$)`)
	ghSkipRE        = lazyre.New(`(?:^|\s)(?:--web|--jq(?:=|\s)\S+|--template(?:=|\s)\S+)(?:\s|$)`)
	kubectlSkipRE   = lazyre.New(`(?:^|\s)(?:-f|--follow)(?:\s|$)`)
	terraformSkipRE = lazyre.New(`(?:^|\s)-json(?:\s|$)`)
)

var getBuiltinRules = sync.OnceValue(func() []Rule {
	return []Rule{
		{
			ID:           "git-status",
			MatchPattern: gitStatusRE.Get(),
			filterFn:     filterGitStatus,
		},
		{
			ID:           "git-diff",
			MatchPattern: gitDiffRE.Get(),
			skipFn: func(cmd string) bool {
				for _, tok := range strings.Fields(cmd) {
					if tok == "--" {
						break
					}
					if tok == "--color-words" || strings.HasPrefix(tok, "--color-words=") {
						return true
					}
				}
				return false
			},
			filterFn: func(combined string, exitCode int, opts *FilterOptions) string {
				return FilterGitDiff(combined, exitCode, opts)
			},
		},
		{
			ID:           "git-log",
			MatchPattern: gitLogRE.Get(),
			skipFn:       func(s string) bool { return gitLogSkipRE.MatchString(s) },
			filterFn:     filterGitLog,
		},
		{
			ID:                 "test-runner",
			PreserveTailOnFail: true,
			MatchPattern:       testRunnerRE.Get(),
			filterFn:           filterTestRunner,
		},
		{
			ID:                 "build-lint",
			PreserveTailOnFail: true,
			MatchPattern:       buildLintRE.Get(),
			filterFn:           filterBuildLint,
		},
		{
			ID:                 "pkg-install",
			PreserveTailOnFail: true,
			MatchPattern:       pkgInstallRE.Get(),
			filterFn:           filterPkgInstall,
		},
		{
			ID:                 "docker-build",
			PreserveTailOnFail: true,
			MatchPattern:       dockerBuildRE.Get(),
			filterFn:           filterDockerBuild,
		},
		{
			ID:                 "gh-cli",
			PreserveTailOnFail: true,
			MatchPattern:       ghCliRE.Get(),
			skipFn:             func(s string) bool { return ghSkipRE.MatchString(s) },
			filterFn:           filterGhCli,
		},
		{
			ID:                 "kubectl",
			PreserveTailOnFail: true,
			MatchPattern:       kubectlRE.Get(),
			skipFn:             func(s string) bool { return kubectlSkipRE.MatchString(s) },
			filterFn:           filterKubectl,
		},
		{
			ID:                 "terraform",
			PreserveTailOnFail: true,
			MatchPattern:       terraformRE.Get(),
			skipFn:             func(s string) bool { return terraformSkipRE.MatchString(s) },
			filterFn:           filterTerraform,
		},
		{
			ID:                 "playwright",
			PreserveTailOnFail: true,
			MatchPattern:       playwrightRE.Get(),
			filterFn:           filterPlaywright,
		},
		{
			ID:                 "gradle",
			PreserveTailOnFail: true,
			AllowShortIS:       true,
			MatchPattern:       gradleCmdRE.Get(),
			skipFn:             hasGradleSkipToken,
			filterFn:           filterGradle,
		},
	}
})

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
