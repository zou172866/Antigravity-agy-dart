package filters

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"agy-dart/internal/lazyre"
	"agy-dart/internal/utf8cap"
)

// DiagGroupBudget configures trigger and render budgets for GroupDiagnostics.
// Zero values mean unbounded for that dimension (RenderBytes defaults to TriggerBytes).
type DiagGroupBudget struct {
	TriggerBytes int // Full output raw/escaped byte threshold (0 = no size trigger)
	RenderBytes  int // Available raw/escaped byte budget for grouped body (0 = TriggerBytes)
	RenderChars  int // Available rune budget for grouped body (0 = unbounded)
}

// DiagGroupResult reports the outcome of GroupDiagnostics.
type DiagGroupResult struct {
	Grouped        bool
	Text           string
	TotalMatched   int
	RepeatedGroups int
	UniqueCount    int
}

type diagKey struct {
	Tool     string // "ts" | "eslint" | "ruff" | "rust" | "go"
	Severity string // "error" | "warning" | ""
	Code     string // TSxxxx / eslint rule / ruff code / Exxxx / ""
	Message  string // Exact normalized diagnostic body
}

type parsedDiag struct {
	key        diagKey
	displayMsg string // Optional concise display message (defaults to key.Message)
	file       string
	loc        string
	rawBlock   string
	single     string // Concise single-line display when emitted as a unique diagnostic
}

type diagGroup struct {
	firstOrder int
	count      int
	files      map[string]struct{}
	locs       []string
	firstDiag  *parsedDiag
}

var (
	diagSummaryLineRE = lazyre.New(`(?i)^\s*(?:Found \d+ errors?\b|✖\s*\d+\s+problems?\b|error:\s+(?:aborting due to|could not compile)\b|warning:\s+.*\bgenerated \d+ warnings?\b|FAIL\t|exit status \d+|Tests?:|Test Suites:)`)
	diagCriticalRE    = lazyre.New(`(?i)(?:^Crash diagnostic:|^Hint: Command matches a watch|^\s*Bail out!|\[middle process output omitted\]|\[partial\b|\bSIG(?:KILL|SEGV|ABRT|BUS|ILL|FPE)\b|STATUS_(?:ACCESS_VIOLATION|STACK_OVERFLOW|STACK_BUFFER_OVERRUN)|segmentation fault|\bOOM\b|^\s*(?:panic:|fatal error:))`)
	diagCodeFrameRE   = lazyre.New(`^\s*(?:>\s*)?\d+\s*\|`)
	diagUnderlineRE   = lazyre.New(`^\s*[~^]+\s*$`)
	diagGutterLineRE  = lazyre.New(`^\s*(?:\d*\s*\||\.\.\.\s*$|:::\s+)`)
	diagHelpNoteRE    = lazyre.New(`^\s*(?:=\s*)?(?:help|note):`)
	tsPrettyNumLineRE = lazyre.New(`^\s*\d+\s{2,}\S`)
)

const diagGroupMinCount = 20

// GroupDiagnostics parses supported compiler/linter failure diagnostics
// (TypeScript, ESLint stylish, Ruff, Rust, Go build/vet) and groups repeated
// exact-key diagnostics while preserving the first real error (including its
// code frame), representative locations, unique diagnostics, unrecognized error
// anchors, critical notices, and TAP directives within budget.
func GroupDiagnostics(text string, budget DiagGroupBudget) DiagGroupResult {
	if strings.TrimSpace(text) == "" {
		return DiagGroupResult{}
	}
	norm := utf8cap.WellFormed(StripANSIAndProgress(text))
	if strings.ContainsRune(norm, '\r') {
		norm = strings.ReplaceAll(norm, "\r\n", "\n")
		norm = strings.ReplaceAll(norm, "\r", "\n")
	}

	rawBytes := len(norm)
	rawEsc := utf8cap.EscapedLen(norm)
	rawChars := utf8.RuneCountInString(norm)

	renderBytes := budget.RenderBytes
	if renderBytes <= 0 {
		renderBytes = budget.TriggerBytes
	}
	renderChars := budget.RenderChars

	exceedsTrigger := (budget.TriggerBytes > 0 && (rawBytes > budget.TriggerBytes || rawEsc > budget.TriggerBytes)) ||
		(renderChars > 0 && rawChars > renderChars)

	// Strip TAP directives before counting/parsing so skipped/TODO subtests never
	// pollute the 20-diagnostic threshold or get miscounted as real errors.
	var tapDirectives []string
	parseText := norm
	if HasTapDirective(norm) {
		for _, line := range strings.Split(norm, "\n") {
			if IsTapDirectiveResultLine(line) {
				tapDirectives = append(tapDirectives, line)
			}
		}
		if len(tapDirectives) > 0 {
			parseText = StripTapDirectiveBlocks(norm)
		}
	}

	diags, criticalLines, anchorLines, summaryLines := parseDiagnostics(parseText)
	if len(diags) == 0 || (!exceedsTrigger && len(diags) < diagGroupMinCount) {
		return DiagGroupResult{}
	}

	groupsByKey := make(map[diagKey]*diagGroup, len(diags))
	var groupOrder []*diagGroup
	for idx := range diags {
		d := &diags[idx]
		g, exists := groupsByKey[d.key]
		if !exists {
			g = &diagGroup{
				firstOrder: idx,
				files:      make(map[string]struct{}, 4),
				firstDiag:  d,
			}
			groupsByKey[d.key] = g
			groupOrder = append(groupOrder, g)
		}
		g.count++
		if d.file != "" {
			g.files[d.file] = struct{}{}
		}
		if d.loc != "" && len(g.locs) < 3 && !slices.Contains(g.locs, d.loc) {
			g.locs = append(g.locs, d.loc)
		}
	}

	var repeated []*diagGroup
	var uniques []*diagGroup
	for _, g := range groupOrder {
		if g.count > 1 {
			repeated = append(repeated, g)
		} else {
			uniques = append(uniques, g)
		}
	}

	if len(repeated) == 0 {
		return DiagGroupResult{}
	}

	// Sort repeated groups by frequency DESC, tie-breaking by first appearance ASC.
	sort.Slice(repeated, func(i, j int) bool {
		if repeated[i].count != repeated[j].count {
			return repeated[i].count > repeated[j].count
		}
		return repeated[i].firstOrder < repeated[j].firstOrder
	})

	// Pick first real error (prefer non-warning; fall back to first diagnostic).
	firstIdx := 0
	for i, d := range diags {
		if d.key.Severity != "warning" {
			firstIdx = i
			break
		}
	}
	firstDiag := diags[firstIdx]

	fits := func(s string) bool {
		if renderBytes > 0 && (len(s) > renderBytes || utf8cap.EscapedLen(s) > renderBytes) {
			return false
		}
		if renderChars > 0 && utf8.RuneCountInString(s) > renderChars {
			return false
		}
		return true
	}

	// Reserve tail space for critical notices (crash/timeout/incomplete) and any
	// TAP directives stripped directly by GroupDiagnostics so they are not evicted.
	criticalBlock := ""
	if len(criticalLines) > 0 {
		criticalBlock = strings.Join(criticalLines, "\n")
	}
	criticalCostBytes := 0
	criticalCostEsc := 0
	criticalCostChars := 0
	if criticalBlock != "" {
		criticalCostBytes = len(criticalBlock) + 1
		criticalCostEsc = utf8cap.EscapedLen("\n" + criticalBlock)
		criticalCostChars = utf8.RuneCountInString("\n" + criticalBlock)
	}
	tapReserveBytes := 0
	tapReserveChars := 0
	if len(tapDirectives) > 0 {
		dText := strings.Join(tapDirectives, "\n")
		dEsc := utf8cap.EscapedLen("\n" + dText)
		dChars := utf8.RuneCountInString("\n" + dText)
		if !exceedsTrigger {
			tapReserveBytes = dEsc
			tapReserveChars = dChars
		} else {
			if renderBytes > 450 {
				tapReserveBytes = min(dEsc, min(renderBytes/5, renderBytes-450))
			}
			if renderChars > 450 {
				tapReserveChars = min(dChars, min(renderChars/5, renderChars-450))
			}
		}
	}

	fitsCounts := func(b, esc, ch int) bool {
		if renderBytes > 0 && (b > renderBytes || esc > renderBytes) {
			return false
		}
		if renderChars > 0 && ch > renderChars {
			return false
		}
		return true
	}

	header := fmt.Sprintf("Diagnostics grouped (%d matched: %d repeated, %d unique):", len(diags), len(repeated), len(uniques))
	usedBytes := len(header)
	usedEsc := utf8cap.EscapedLen(header)
	usedChars := utf8.RuneCountInString(header)
	if !fitsCounts(usedBytes+criticalCostBytes+tapReserveBytes, usedEsc+criticalCostEsc+tapReserveBytes, usedChars+criticalCostChars+tapReserveChars) {
		return DiagGroupResult{}
	}

	var out strings.Builder
	out.WriteString(header)
	truncated := false

	appendLine := func(line string) bool {
		addB := len(line) + 1
		addE := utf8cap.EscapedLen(line) + 2
		addC := utf8.RuneCountInString(line) + 1
		if !fitsCounts(usedBytes+addB+criticalCostBytes+tapReserveBytes, usedEsc+addE+criticalCostEsc+tapReserveBytes, usedChars+addC+criticalCostChars+tapReserveChars) {
			return false
		}
		out.WriteByte('\n')
		out.WriteString(line)
		usedBytes += addB
		usedEsc += addE
		usedChars += addC
		return true
	}

	// 1. First real error verbatim (including code frame / indented sub-reasons).
	firstBlock := "First error:\n" + firstDiag.rawBlock
	if !appendLine(firstBlock) {
		truncated = true
		if !exceedsTrigger {
			return DiagGroupResult{}
		}
		// Under tight over-budget constraints, keep at least the first diagnostic's concise line.
		if !appendLine("First error: " + firstDiag.single) {
			return DiagGroupResult{}
		}
	}

	// 2. Repeated groups (count DESC, first-appearance ASC).
	omittedGroups := 0
	for i, g := range repeated {
		line := formatRepeatedGroup(g)
		if !appendLine(line) {
			omittedGroups = len(repeated) - i
			truncated = true
			break
		}
	}
	if omittedGroups > 0 {
		_ = appendLine(fmt.Sprintf("... (+%d more repeated groups omitted)", omittedGroups))
	}

	// 3. Unique diagnostics (skip firstDiag if it was itself a unique diagnostic).
	omittedUniques := 0
	for _, g := range uniques {
		if g.firstOrder == firstIdx {
			continue
		}
		if !appendLine(g.firstDiag.single) {
			omittedUniques++
			truncated = true
		}
	}
	if omittedUniques > 0 {
		_ = appendLine(fmt.Sprintf("... (+%d more unique diagnostics omitted)", omittedUniques))
	}

	// 4. Unrecognized error anchors.
	for _, line := range anchorLines {
		if !appendLine(line) {
			truncated = true
		}
	}

	// 5. Tail summary lines.
	for _, line := range summaryLines {
		if !appendLine(line) {
			truncated = true
		}
	}

	// 6. Critical notices (guaranteed by reservation).
	if criticalBlock != "" {
		out.WriteByte('\n')
		out.WriteString(criticalBlock)
		usedBytes += criticalCostBytes
		usedEsc += criticalCostEsc
		usedChars += criticalCostChars
	}

	// 7. TAP directives (when GroupDiagnostics itself stripped them).
	if len(tapDirectives) > 0 {
		directiveText := strings.Join(tapDirectives, "\n")
		dB := len(directiveText) + 1
		dE := utf8cap.EscapedLen(directiveText) + 2
		dC := utf8.RuneCountInString(directiveText) + 1
		if fitsCounts(usedBytes+dB, usedEsc+dE, usedChars+dC) {
			out.WriteByte('\n')
			out.WriteString(directiveText)
		} else {
			truncated = true
			if !exceedsTrigger {
				return DiagGroupResult{}
			}
			const marker = "... [TAP directives omitted] ..."
			mB := len(marker) + 1
			mE := utf8cap.EscapedLen(marker) + 2
			mC := utf8.RuneCountInString(marker) + 1
			if fitsCounts(usedBytes+mB, usedEsc+mE, usedChars+mC) {
				curB, curE, curC := usedBytes+mB, usedEsc+mE, usedChars+mC
				var sample []string
				for _, dLine := range tapDirectives {
					lb := len(dLine) + 1
					le := utf8cap.EscapedLen(dLine) + 2
					lc := utf8.RuneCountInString(dLine) + 1
					if !fitsCounts(curB+lb, curE+le, curC+lc) {
						continue
					}
					sample = append(sample, dLine)
					curB += lb
					curE += le
					curC += lc
				}
				out.WriteByte('\n')
				out.WriteString(strings.Join(append(sample, marker), "\n"))
			}
		}
	}

	// Budget lossless redline: never drop unique errors/anchors/directives to create
	// savings when the original output already fit within TriggerBytes.
	if !exceedsTrigger && truncated {
		return DiagGroupResult{}
	}

	result := out.String()
	if !fits(result) {
		return DiagGroupResult{}
	}
	if len(result) >= rawBytes || utf8cap.EscapedLen(result) >= rawEsc {
		return DiagGroupResult{}
	}

	return DiagGroupResult{
		Grouped:        true,
		Text:           result,
		TotalMatched:   len(diags),
		RepeatedGroups: len(repeated),
		UniqueCount:    len(uniques),
	}
}

func formatRepeatedGroup(g *diagGroup) string {
	fileCount := len(g.files)
	fileUnit := "files"
	if fileCount == 1 {
		fileUnit = "file"
	}
	tag := formatDiagTag(g.firstDiag.key)
	msg := g.firstDiag.displayMsg
	if msg == "" {
		msg = g.firstDiag.key.Message
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%dx (%d %s) [%s] %s", g.count, fileCount, fileUnit, tag, msg)
	if len(g.locs) > 0 {
		b.WriteString(" — e.g. ")
		b.WriteString(strings.Join(g.locs, ", "))
		if more := g.count - len(g.locs); more > 0 {
			fmt.Fprintf(&b, " (+%d more)", more)
		}
	}
	return b.String()
}

func formatDiagTag(k diagKey) string {
	base := k.Code
	if base == "" {
		base = k.Tool
	}
	if k.Severity == "warning" {
		return "warn " + base
	}
	return base
}

func parseDiagnostics(text string) (diags []parsedDiag, critical []string, anchors []string, summaries []string) {
	lines := strings.Split(text, "\n")
	n := len(lines)

	critSeen := make(map[string]struct{})
	anchorSeen := make(map[string]struct{})
	summarySeen := make(map[string]struct{})
	addUnique := func(dst *[]string, seen map[string]struct{}, line string) {
		trimmed := strings.TrimRight(line, " \t\r")
		if strings.TrimSpace(trimmed) == "" {
			return
		}
		if _, ok := seen[trimmed]; ok {
			return
		}
		seen[trimmed] = struct{}{}
		*dst = append(*dst, trimmed)
	}

	classifyUnmatched := func(line string) {
		trimmed := strings.TrimRight(line, " \t\r")
		if strings.TrimSpace(trimmed) == "" {
			return
		}
		if diagCriticalRE.MatchString(trimmed) {
			addUnique(&critical, critSeen, trimmed)
			return
		}
		if diagSummaryLineRE.MatchString(trimmed) {
			addUnique(&summaries, summarySeen, trimmed)
			return
		}
		if IsFailureAnchorLine(trimmed, true) {
			addUnique(&anchors, anchorSeen, trimmed)
		}
	}

	for i := 0; i < n; {
		raw := strings.TrimRight(lines[i], " \t\r")
		if strings.TrimSpace(raw) == "" {
			i++
			continue
		}

		// 1. TypeScript (paren or colon-dash style + 1-2 indented sub-reasons / pretty frame)
		if d, nextIdx, ok := parseTSDiag(lines, i); ok {
			diags = append(diags, d)
			i = nextIdx
			continue
		}

		// 2. Rust standard multiline (error[Exxxx]: msg + --> loc + code frame)
		if d, nextIdx, ok := parseRustMultilineDiag(lines, i); ok {
			diags = append(diags, d)
			i = nextIdx
			continue
		}

		// 3. Rust short single-line (loc: error[Exxxx]: msg)
		if d, ok := parseRustShortDiag(raw); ok {
			diags = append(diags, d)
			i++
			continue
		}

		// 4. Ruff multiline (>= 0.5: CODE msg + --> path.py(i):line[:col])
		if d, nextIdx, ok := parseRuffMultilineDiag(lines, i); ok {
			diags = append(diags, d)
			i = nextIdx
			continue
		}

		// 5. Ruff single-line (path.py(i):line[:col]: CODE msg [+ optional frame])
		if d, nextIdx, ok := parseRuffSingleDiag(lines, i); ok {
			diags = append(diags, d)
			i = nextIdx
			continue
		}

		// 6. Go build/vet (non-indented path.go:line[:col]: msg [+ optional tab continuations])
		if d, nextIdx, ok := parseGoDiag(lines, i); ok {
			diags = append(diags, d)
			i = nextIdx
			continue
		}

		// 7. ESLint default stylish block (non-indented file header + indented l:c sev msg rule)
		if esDiags, esUnmatched, nextIdx, ok := parseESLintBlock(lines, i); ok {
			diags = append(diags, esDiags...)
			for _, u := range esUnmatched {
				classifyUnmatched(u)
			}
			i = nextIdx
			continue
		}

		classifyUnmatched(raw)
		i++
	}
	return diags, critical, anchors, summaries
}

func isIndented(s string) bool {
	return len(s) > 0 && (s[0] == ' ' || s[0] == '\t')
}

func parsePositiveASCIIInt(s string) (int, bool) {
	if s == "" || len(s) > 9 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(s)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

func looksLikeSourcePath(p string) bool {
	if p == "" || p[0] == ' ' || p[0] == '\t' || p[len(p)-1] == ' ' || p[len(p)-1] == '\t' {
		return false
	}
	if strings.Contains(p, "://") {
		return false
	}
	slash := strings.LastIndexAny(p, `/\`)
	base := p[slash+1:]
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot == len(base)-1 {
		return false
	}
	ext := base[dot+1:]
	if len(ext) > 10 {
		return false
	}
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func hasExtFold(p string, exts ...string) bool {
	lower := strings.ToLower(p)
	for _, ext := range exts {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// parseLocFromRight parses <path>:<line> or <path>:<line>:<col> from the right,
// supporting Windows drive letters (C:\...), UNC paths, spaces, and POSIX paths.
func parseLocFromRight(s string) (path string, line, col int, ok bool) {
	c1 := strings.LastIndexByte(s, ':')
	if c1 <= 0 || c1 == len(s)-1 {
		return "", 0, 0, false
	}
	n1, ok1 := parsePositiveASCIIInt(s[c1+1:])
	if !ok1 {
		return "", 0, 0, false
	}
	prefix := s[:c1]
	if c2 := strings.LastIndexByte(prefix, ':'); c2 > 0 && c2 < len(prefix)-1 {
		if n2, ok2 := parsePositiveASCIIInt(prefix[c2+1:]); ok2 {
			p := prefix[:c2]
			if looksLikeSourcePath(p) {
				return p, n2, n1, true
			}
		}
	}
	if looksLikeSourcePath(prefix) {
		return prefix, n1, 0, true
	}
	return "", 0, 0, false
}

func parseParenLocFromRight(s string) (path string, line, col int, ok bool) {
	if !strings.HasSuffix(s, ")") {
		return "", 0, 0, false
	}
	open := strings.LastIndexByte(s, '(')
	if open <= 0 {
		return "", 0, 0, false
	}
	inner := s[open+1 : len(s)-1]
	comma := strings.IndexByte(inner, ',')
	if comma <= 0 || comma == len(inner)-1 {
		return "", 0, 0, false
	}
	ln, ok1 := parsePositiveASCIIInt(inner[:comma])
	cl, ok2 := parsePositiveASCIIInt(inner[comma+1:])
	if !ok1 || !ok2 {
		return "", 0, 0, false
	}
	p := s[:open]
	if !looksLikeSourcePath(p) {
		return "", 0, 0, false
	}
	return p, ln, cl, true
}

func formatLoc(path string, line, col int) string {
	if col > 0 {
		return fmt.Sprintf("%s:%d:%d", path, line, col)
	}
	return fmt.Sprintf("%s:%d", path, line)
}

// scanColonSplit scans ": " separators left-to-right and returns the first split
// whose left side parses via parseLocFromRight.
func scanColonSplit(line string) (path string, ln, col int, rest string, ok bool) {
	start := 0
	for start < len(line) {
		rel := strings.Index(line[start:], ": ")
		if rel < 0 {
			return "", 0, 0, "", false
		}
		idx := start + rel
		if p, l, c, parsed := parseLocFromRight(line[:idx]); parsed {
			return p, l, c, line[idx+2:], true
		}
		start = idx + 2
	}
	return "", 0, 0, "", false
}

func parseTSRest(rest string) (severity, code, msg string, ok bool) {
	if strings.HasPrefix(rest, "error TS") {
		severity = "error"
		rest = rest[6:]
	} else if strings.HasPrefix(rest, "warning TS") {
		severity = "warning"
		rest = rest[8:]
	} else {
		return "", "", "", false
	}
	// rest starts with "TS"
	colon := strings.Index(rest, ": ")
	if colon < 6 || colon > 7 { // "TS" + 4 or 5 digits
		return "", "", "", false
	}
	for k := 2; k < colon; k++ {
		if rest[k] < '0' || rest[k] > '9' {
			return "", "", "", false
		}
	}
	msg = strings.TrimSpace(rest[colon+2:])
	if msg == "" {
		return "", "", "", false
	}
	return severity, rest[:colon], msg, true
}

func parseTSHeader(line string) (path string, ln, col int, severity, code, msg string, ok bool) {
	if isIndented(line) || !strings.Contains(line, " TS") {
		return "", 0, 0, "", "", "", false
	}
	// Paren style: path(l,c): error TS2322: msg
	for start := 0; start < len(line); {
		rel := strings.Index(line[start:], "): ")
		if rel < 0 {
			break
		}
		idx := start + rel
		if sev, c, m, matched := parseTSRest(line[idx+3:]); matched {
			if p, l, cl, locOK := parseParenLocFromRight(line[:idx+1]); locOK {
				return p, l, cl, sev, c, m, true
			}
		}
		start = idx + 3
	}
	// Colon-dash style: path:l:c - error TS2322: msg
	for start := 0; start < len(line); {
		rel := strings.Index(line[start:], " - ")
		if rel < 0 {
			break
		}
		idx := start + rel
		if sev, c, m, matched := parseTSRest(line[idx+3:]); matched {
			if p, l, cl, locOK := parseLocFromRight(line[:idx]); locOK {
				return p, l, cl, sev, c, m, true
			}
		}
		start = idx + 3
	}
	return "", 0, 0, "", "", "", false
}

func isTSPrettyCodeFrameStart(lines []string, idx int) bool {
	if idx >= len(lines) {
		return false
	}
	line := strings.TrimRight(lines[idx], " \t\r")
	if diagCodeFrameRE.MatchString(line) {
		return true
	}
	if tsPrettyNumLineRE.MatchString(line) && idx+1 < len(lines) {
		next := strings.TrimRight(lines[idx+1], " \t\r")
		if diagUnderlineRE.MatchString(next) {
			return true
		}
	}
	return false
}

func parseTSDiag(lines []string, start int) (parsedDiag, int, bool) {
	head := strings.TrimRight(lines[start], " \t\r")
	path, ln, col, sev, code, msg, ok := parseTSHeader(head)
	if !ok {
		return parsedDiag{}, start, false
	}
	rawLines := []string{head}
	var subReasons []string
	j := start + 1
	for j < len(lines) {
		raw := strings.TrimRight(lines[j], " \t\r")
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			// Consume tsc --pretty code frame following a blank line.
			if isTSPrettyCodeFrameStart(lines, j+1) {
				rawLines = append(rawLines, "")
				j++
				for j < len(lines) {
					fl := strings.TrimRight(lines[j], " \t\r")
					if strings.TrimSpace(fl) == "" {
						break
					}
					if diagCodeFrameRE.MatchString(fl) || tsPrettyNumLineRE.MatchString(fl) || diagUnderlineRE.MatchString(fl) {
						rawLines = append(rawLines, fl)
						j++
						continue
					}
					break
				}
				continue
			}
			break
		}
		if !isIndented(raw) {
			break
		}
		if diagCriticalRE.MatchString(raw) || diagSummaryLineRE.MatchString(raw) || IsTapDirectiveResultLine(raw) {
			break
		}
		if diagCodeFrameRE.MatchString(raw) || diagUnderlineRE.MatchString(raw) {
			rawLines = append(rawLines, raw)
			j++
			continue
		}
		if tsPrettyNumLineRE.MatchString(raw) && j+1 < len(lines) && diagUnderlineRE.MatchString(strings.TrimRight(lines[j+1], " \t\r")) {
			rawLines = append(rawLines, raw)
			j++
			continue
		}
		rawLines = append(rawLines, raw)
		subReasons = append(subReasons, trimmed)
		j++
	}
	fullMsg := msg
	displayMsg := msg
	if len(subReasons) > 0 {
		fullMsg = msg + " — " + strings.Join(subReasons, "; ")
		if len(subReasons) <= 2 {
			displayMsg = fullMsg
		} else {
			displayMsg = msg + " — " + subReasons[0] + "; ...; " + subReasons[len(subReasons)-1]
		}
	}
	loc := formatLoc(path, ln, col)
	single := head
	if len(subReasons) > 0 {
		single = fmt.Sprintf("%s: %s %s: %s", loc, sev, code, displayMsg)
	}
	return parsedDiag{
		key: diagKey{
			Tool:     "ts",
			Severity: sev,
			Code:     code,
			Message:  fullMsg,
		},
		displayMsg: displayMsg,
		file:       path,
		loc:        loc,
		rawBlock:   strings.Join(rawLines, "\n"),
		single:     single,
	}, j, true
}

func parseRustHeader(line string) (severity, code, msg string, ok bool) {
	if isIndented(line) {
		return "", "", "", false
	}
	rest := ""
	if strings.HasPrefix(line, "error[E") {
		severity = "error"
		rest = line[6:]
	} else if strings.HasPrefix(line, "warning[E") {
		severity = "warning"
		rest = line[8:]
	} else {
		return "", "", "", false
	}
	// Expect E + 4 digits + "]: "
	if len(rest) < 8 || rest[0] != 'E' || rest[5] != ']' || rest[6] != ':' || rest[7] != ' ' {
		return "", "", "", false
	}
	for k := 1; k <= 4; k++ {
		if rest[k] < '0' || rest[k] > '9' {
			return "", "", "", false
		}
	}
	msg = strings.TrimSpace(rest[8:])
	if msg == "" {
		return "", "", "", false
	}
	return severity, rest[:5], msg, true
}

func parseArrowLoc(line string) (path string, ln, col int, ok bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "--> ") {
		return "", 0, 0, false
	}
	return parseLocFromRight(strings.TrimSpace(trimmed[4:]))
}

// gutterIndicatorAfterBar returns the slice after '|' ONLY for compiler
// annotation gutter lines (whitespace-only before '|'), strictly skipping
// numbered source code lines (e.g. "10 | let x: i32 = 1u8 ^ 2;") so operators
// like XOR '^' in user code are never misread as compiler carets.
func gutterIndicatorAfterBar(line string) (string, bool) {
	bar := strings.IndexByte(line, '|')
	if bar < 0 || bar+1 >= len(line) {
		return "", false
	}
	for i := 0; i < bar; i++ {
		if line[i] != ' ' && line[i] != '\t' {
			return "", false
		}
	}
	return line[bar+1:], true
}

func extractCaretAnnotation(frameLines []string) string {
	sawBareCaret := false
	for _, line := range frameLines {
		afterBar, ok := gutterIndicatorAfterBar(line)
		if !ok {
			continue
		}
		if caret := strings.IndexByte(afterBar, '^'); caret >= 0 {
			p := caret
			for p < len(afterBar) && afterBar[p] == '^' {
				p++
			}
			label := strings.TrimSpace(afterBar[p:])
			if label != "" {
				return label
			}
			sawBareCaret = true
			continue
		}
		if sawBareCaret {
			trimmed := strings.TrimSpace(afterBar)
			if trimmed == "" || trimmed == "|" {
				continue
			}
			return trimmed
		}
	}

	// Fallback for multiline rustc notes (e.g. `= note: expected struct Foo`
	// followed by indented `found struct Bar`) when the caret line itself had no label.
	var noteParts []string
	inNote := false
	for _, line := range frameLines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "= note:") {
			inNote = true
			if body := strings.TrimSpace(strings.TrimPrefix(trimmed, "= note:")); body != "" {
				noteParts = append(noteParts, body)
			}
			continue
		}
		if inNote {
			if diagGutterLineRE.MatchString(line) || diagHelpNoteRE.MatchString(line) {
				break
			}
			if trimmed != "" {
				noteParts = append(noteParts, trimmed)
			}
		}
	}
	if len(noteParts) > 0 {
		return strings.Join(noteParts, "; ")
	}
	return ""
}

func parseRustMultilineDiag(lines []string, start int) (parsedDiag, int, bool) {
	head := strings.TrimRight(lines[start], " \t\r")
	sev, code, msg, ok := parseRustHeader(head)
	if !ok || start+1 >= len(lines) {
		return parsedDiag{}, start, false
	}
	arrowLine := strings.TrimRight(lines[start+1], " \t\r")
	path, ln, col, locOK := parseArrowLoc(arrowLine)
	if !locOK {
		return parsedDiag{}, start, false
	}
	rawLines := []string{head, arrowLine}
	var frameLines []string
	inNote := false
	j := start + 2
	for j < len(lines) {
		raw := strings.TrimRight(lines[j], " \t\r")
		if strings.TrimSpace(raw) == "" {
			break
		}
		if diagGutterLineRE.MatchString(raw) {
			inNote = false
			rawLines = append(rawLines, raw)
			frameLines = append(frameLines, raw)
			j++
			continue
		}
		if diagHelpNoteRE.MatchString(raw) {
			inNote = true
			rawLines = append(rawLines, raw)
			frameLines = append(frameLines, raw)
			j++
			continue
		}
		if inNote && isIndented(raw) && !diagCriticalRE.MatchString(raw) && !diagSummaryLineRE.MatchString(raw) && !IsTapDirectiveResultLine(raw) {
			rawLines = append(rawLines, raw)
			frameLines = append(frameLines, raw)
			j++
			continue
		}
		break
	}
	fullMsg := msg
	if ann := extractCaretAnnotation(frameLines); ann != "" {
		fullMsg = msg + " — " + ann
	}
	loc := formatLoc(path, ln, col)
	return parsedDiag{
		key: diagKey{
			Tool:     "rust",
			Severity: sev,
			Code:     code,
			Message:  fullMsg,
		},
		file:     path,
		loc:      loc,
		rawBlock: strings.Join(rawLines, "\n"),
		single:   fmt.Sprintf("%s: %s[%s]: %s", loc, sev, code, fullMsg),
	}, j, true
}

func parseRustShortDiag(line string) (parsedDiag, bool) {
	if isIndented(line) || !strings.Contains(line, "[E") {
		return parsedDiag{}, false
	}
	path, ln, col, rest, ok := scanColonSplit(line)
	if !ok {
		return parsedDiag{}, false
	}
	sev, code, msg, matched := parseRustHeader(rest)
	if !matched {
		return parsedDiag{}, false
	}
	loc := formatLoc(path, ln, col)
	return parsedDiag{
		key: diagKey{
			Tool:     "rust",
			Severity: sev,
			Code:     code,
			Message:  msg,
		},
		file:     path,
		loc:      loc,
		rawBlock: line,
		single:   line,
	}, true
}

func parseRuffCodeMsg(s string) (code, msg string, ok bool) {
	sp := strings.IndexByte(s, ' ')
	if sp < 4 || sp > 10 {
		return "", "", false
	}
	cand := s[:sp]
	letters := 0
	for letters < len(cand) && cand[letters] >= 'A' && cand[letters] <= 'Z' {
		letters++
	}
	digits := len(cand) - letters
	if letters < 1 || letters > 6 || digits < 3 || digits > 4 {
		return "", "", false
	}
	for k := letters; k < len(cand); k++ {
		if cand[k] < '0' || cand[k] > '9' {
			return "", "", false
		}
	}
	rest := strings.TrimSpace(s[sp+1:])
	if rest == "" {
		return "", "", false
	}
	return cand, rest, true
}

func consumeRuffFrame(lines []string, start int, rawLines []string) ([]string, int) {
	j := start
	for j < len(lines) {
		raw := strings.TrimRight(lines[j], " \t\r")
		if strings.TrimSpace(raw) == "" {
			break
		}
		if diagGutterLineRE.MatchString(raw) || diagHelpNoteRE.MatchString(raw) {
			rawLines = append(rawLines, raw)
			j++
			continue
		}
		break
	}
	return rawLines, j
}

func parseRuffMultilineDiag(lines []string, start int) (parsedDiag, int, bool) {
	head := strings.TrimRight(lines[start], " \t\r")
	if isIndented(head) || start+1 >= len(lines) {
		return parsedDiag{}, start, false
	}
	code, msg, ok := parseRuffCodeMsg(head)
	if !ok {
		return parsedDiag{}, start, false
	}
	arrowLine := strings.TrimRight(lines[start+1], " \t\r")
	path, ln, col, locOK := parseArrowLoc(arrowLine)
	if !locOK || !hasExtFold(path, ".py", ".pyi") {
		return parsedDiag{}, start, false
	}
	rawLines, nextIdx := consumeRuffFrame(lines, start+2, []string{head, arrowLine})
	loc := formatLoc(path, ln, col)
	return parsedDiag{
		key: diagKey{
			Tool:    "ruff",
			Code:    code,
			Message: msg,
		},
		file:     path,
		loc:      loc,
		rawBlock: strings.Join(rawLines, "\n"),
		single:   fmt.Sprintf("%s: %s %s", loc, code, msg),
	}, nextIdx, true
}

func parseRuffSingleDiag(lines []string, start int) (parsedDiag, int, bool) {
	head := strings.TrimRight(lines[start], " \t\r")
	if isIndented(head) {
		return parsedDiag{}, start, false
	}
	path, ln, col, rest, ok := scanColonSplit(head)
	if !ok || !hasExtFold(path, ".py", ".pyi") {
		return parsedDiag{}, start, false
	}
	code, msg, matched := parseRuffCodeMsg(rest)
	if !matched {
		return parsedDiag{}, start, false
	}
	rawLines, nextIdx := consumeRuffFrame(lines, start+1, []string{head})
	loc := formatLoc(path, ln, col)
	return parsedDiag{
		key: diagKey{
			Tool:    "ruff",
			Code:    code,
			Message: msg,
		},
		file:     path,
		loc:      loc,
		rawBlock: strings.Join(rawLines, "\n"),
		single:   head,
	}, nextIdx, true
}

func parseGoDiag(lines []string, start int) (parsedDiag, int, bool) {
	head := strings.TrimRight(lines[start], " \t\r")
	if isIndented(head) {
		return parsedDiag{}, start, false
	}
	path, ln, col, rest, ok := scanColonSplit(head)
	if !ok || !hasExtFold(path, ".go") {
		return parsedDiag{}, start, false
	}
	msg := strings.TrimSpace(rest)
	if msg == "" {
		return parsedDiag{}, start, false
	}
	rawLines := []string{head}
	var cont []string
	j := start + 1
	for j < len(lines) {
		raw := strings.TrimRight(lines[j], " \t\r")
		if raw == "" || raw[0] != '\t' {
			break
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || diagCriticalRE.MatchString(raw) || diagSummaryLineRE.MatchString(raw) || IsTapDirectiveResultLine(raw) {
			break
		}
		rawLines = append(rawLines, raw)
		cont = append(cont, trimmed)
		j++
	}
	fullMsg := msg
	displayMsg := msg
	if len(cont) > 0 {
		fullMsg = msg + " — " + strings.Join(cont, "; ")
		if len(cont) <= 2 {
			displayMsg = fullMsg
		} else {
			displayMsg = msg + " — " + cont[0] + "; ...; " + cont[len(cont)-1]
		}
	}
	loc := formatLoc(path, ln, col)
	single := head
	if len(cont) > 0 {
		single = fmt.Sprintf("%s: %s", loc, displayMsg)
	}
	return parsedDiag{
		key: diagKey{
			Tool:    "go",
			Message: fullMsg,
		},
		displayMsg: displayMsg,
		file:       path,
		loc:        loc,
		rawBlock:   strings.Join(rawLines, "\n"),
		single:     single,
	}, j, true
}

func isValidESLintRuleID(tok string) bool {
	if tok == "" || len(tok) > 120 {
		return false
	}
	rest := tok
	if strings.HasPrefix(rest, "@") {
		slash := strings.IndexByte(rest, '/')
		if slash <= 1 || slash == len(rest)-1 {
			return false
		}
		for i := 1; i < slash; i++ {
			c := rest[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
				return false
			}
		}
		rest = rest[slash+1:]
	}
	if rest == "" || rest[0] < 'a' || rest[0] > 'z' {
		return false
	}
	last := rest[len(rest)-1]
	if last == '.' || last == '-' || last == '/' {
		return false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' || c == '/') {
			return false
		}
	}
	return true
}

func parseESLintItemLine(raw string) (ln, col int, sev, msg, rule string, isItem, hasRule bool) {
	if !isIndented(raw) {
		return 0, 0, "", "", "", false, false
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, "", "", "", false, false
	}
	// First token: <line>:<col>
	sp1 := strings.IndexAny(s, " \t")
	if sp1 <= 0 {
		return 0, 0, "", "", "", false, false
	}
	locTok := s[:sp1]
	colon := strings.IndexByte(locTok, ':')
	if colon <= 0 || colon == len(locTok)-1 {
		return 0, 0, "", "", "", false, false
	}
	ln, ok1 := parsePositiveASCIIInt(locTok[:colon])
	col, ok2 := parsePositiveASCIIInt(locTok[colon+1:])
	if !ok1 || !ok2 {
		return 0, 0, "", "", "", false, false
	}
	rest := strings.TrimLeft(s[sp1+1:], " \t")
	// Second token: error | warning
	sp2 := strings.IndexAny(rest, " \t")
	if sp2 <= 0 {
		return 0, 0, "", "", "", false, false
	}
	sev = rest[:sp2]
	if sev != "error" && sev != "warning" {
		return 0, 0, "", "", "", false, false
	}
	body := strings.TrimSpace(rest[sp2+1:])
	if body == "" {
		return 0, 0, "", "", "", false, false
	}
	// ESLint stylish separates <msg> and <rule-id> by >= 2 spaces or a tab.
	endTok := len(body)
	tokStart := endTok
	for tokStart > 0 && body[tokStart-1] != ' ' && body[tokStart-1] != '\t' {
		tokStart--
	}
	candRule := body[tokStart:endTok]
	gapStart := tokStart
	for gapStart > 0 && (body[gapStart-1] == ' ' || body[gapStart-1] == '\t') {
		gapStart--
	}
	gapLen := tokStart - gapStart
	hasTabGap := strings.ContainsRune(body[gapStart:tokStart], '\t')
	candMsg := strings.TrimSpace(body[:gapStart])
	if candMsg != "" && (gapLen >= 2 || hasTabGap) && isValidESLintRuleID(candRule) {
		return ln, col, sev, candMsg, candRule, true, true
	}
	return ln, col, sev, body, "", true, false
}

func parseESLintBlock(lines []string, start int) (diags []parsedDiag, unmatched []string, nextIdx int, ok bool) {
	fileLine := strings.TrimRight(lines[start], " \t\r")
	if isIndented(fileLine) || !looksLikeSourcePath(fileLine) || start+1 >= len(lines) {
		return nil, nil, start, false
	}
	if _, _, _, _, _, isItem, _ := parseESLintItemLine(strings.TrimRight(lines[start+1], " \t\r")); !isItem {
		return nil, nil, start, false
	}
	j := start + 1
	for j < len(lines) {
		raw := strings.TrimRight(lines[j], " \t\r")
		ln, col, sev, msg, rule, isItem, hasRule := parseESLintItemLine(raw)
		if !isItem {
			break
		}
		if hasRule {
			loc := formatLoc(fileLine, ln, col)
			diags = append(diags, parsedDiag{
				key: diagKey{
					Tool:     "eslint",
					Severity: sev,
					Code:     rule,
					Message:  msg,
				},
				file:     fileLine,
				loc:      loc,
				rawBlock: fileLine + "\n" + raw,
				single:   fmt.Sprintf("%s: %s %s (%s)", loc, sev, msg, rule),
			})
		} else {
			unmatched = append(unmatched, fmt.Sprintf("%s:%s", fileLine, strings.TrimSpace(raw)))
		}
		j++
	}
	return diags, unmatched, j, true
}
