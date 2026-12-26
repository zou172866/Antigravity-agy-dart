package filters

import (
	"agy-dart/internal/lazyre"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	tapDirectiveTagRE       = lazyre.New(`(?i)^#\s*(?:TODO|SKIP)\b`)
	tapHasDirectiveRE       = lazyre.New(`(?i)#\s*(?:TODO|SKIP)\b`)
	tapStructuralBoundaryRE = lazyre.New(`(?i)^(?:(?:not\s+)?ok(?:\s|#|$)|\d+\.\.\d+$|#\s*Subtest\s*:|TAP\s+version\s+\d+$|Bail\s+out!)`)
	tapSubtestHeaderRE      = lazyre.New(`(?i)^#\s*Subtest\s*:`)
	tapResultLineRE         = lazyre.New(`(?i)^(?:not\s+)?ok(?:\s|#|$)`)
	tapNotOKPrefixRE        = lazyre.New(`(?i)^\s*not\s+ok`)
	tapOKPrefixRE           = lazyre.New(`(?i)^\s*ok`)
)

// HasTapDirective reports whether text contains a TAP `# SKIP` or `# TODO` marker.
func HasTapDirective(text string) bool {
	return strings.ContainsRune(text, '#') && tapHasDirectiveRE.MatchString(text)
}

// tapDirectiveRest matches the TAP result prefix (`not ok` or `ok`) without
// lookarounds (RE2-safe) and returns the remainder of the line starting right
// after the matched prefix.
func tapDirectiveRest(line string) (string, bool) {
	if loc := tapNotOKPrefixRE.FindStringIndex(line); loc != nil {
		rest := line[loc[1]:]
		if rest == "" {
			return "", false
		}
		r, _ := utf8.DecodeRuneInString(rest)
		if unicode.IsSpace(r) || r == '#' {
			return rest, true
		}
		return "", false
	}

	loc := tapOKPrefixRE.FindStringIndex(line)
	if loc == nil {
		return "", false
	}
	rest := line[loc[1]:]
	if rest == "" {
		return "", false
	}

	// Count leading whitespace in rest.
	i := 0
	for i < len(rest) {
		r, sz := utf8.DecodeRuneInString(rest[i:])
		if !unicode.IsSpace(r) {
			break
		}
		i += sz
	}
	if i == len(rest) {
		return "", false
	}
	// Case 1: ok\s*#
	if rest[i] == '#' {
		return rest, true
	}
	// Case 2: ok\s+(?:\d+\b|-(?:\s|$)|[^:=,\s])
	if i == 0 {
		return "", false
	}
	next := rest[i]
	if next == ':' || next == '=' || next == ',' {
		return "", false
	}
	return rest, true
}

// IsTapDirectiveResultLine reports whether line is a TAP result line (`ok` or
// `not ok`) carrying an unescaped `# TODO` or `# SKIP` directive.
func IsTapDirectiveResultLine(line string) bool {
	if !strings.ContainsRune(line, '#') {
		return false
	}
	rest, ok := tapDirectiveRest(line)
	if !ok {
		return false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] != '#' {
			continue
		}
		backslashes := 0
		for p := i - 1; p >= 0 && rest[p] == '\\'; p-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			continue // Escaped literal `\#` in TAP description.
		}
		if tapDirectiveTagRE.MatchString(rest[i:]) {
			return true
		}
	}
	return false
}

type tapEntry struct {
	text   string
	raw    string
	indent int
}

func skipTapYamlBlock(entries []tapEntry, resultIdx int) int {
	if resultIdx < 0 || resultIdx >= len(entries) {
		return resultIdx
	}
	result := entries[resultIdx]
	yamlStartIdx := resultIdx + 1
	if yamlStartIdx >= len(entries) {
		return resultIdx
	}
	yamlStart := entries[yamlStartIdx]
	if yamlStart.text != "---" || yamlStart.indent < result.indent {
		return resultIdx
	}
	yamlIndent := yamlStart.indent
	j := yamlStartIdx + 1
	for j < len(entries) {
		entry := entries[j]
		if entry.indent < yamlIndent {
			return j - 1
		}
		if entry.text == "..." && entry.indent <= yamlIndent {
			return j
		}
		if entry.indent == yamlIndent && tapStructuralBoundaryRE.MatchString(entry.text) {
			return j - 1
		}
		j++
	}
	return len(entries) - 1
}

type tapRange struct {
	start int
	end   int
}

type tapOpenSubtest struct {
	indent int
	start  int
}

func collectSkippedTapEntries(entries []tapEntry, raw string) map[int]bool {
	skipped := make(map[int]bool)
	if !HasTapDirective(raw) {
		return skipped
	}
	var openSubtests []tapOpenSubtest
	var ranges []tapRange
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if tapSubtestHeaderRE.MatchString(entry.text) {
			for len(openSubtests) > 0 && openSubtests[len(openSubtests)-1].indent >= entry.indent {
				openSubtests = openSubtests[:len(openSubtests)-1]
			}
			openSubtests = append(openSubtests, tapOpenSubtest{indent: entry.indent, start: i})
			continue
		}
		if !tapResultLineRE.MatchString(entry.text) {
			continue
		}
		for len(openSubtests) > 0 && openSubtests[len(openSubtests)-1].indent > entry.indent {
			openSubtests = openSubtests[:len(openSubtests)-1]
		}
		start := i
		if len(openSubtests) > 0 && openSubtests[len(openSubtests)-1].indent == entry.indent {
			start = openSubtests[len(openSubtests)-1].start
			openSubtests = openSubtests[:len(openSubtests)-1]
		}
		if !IsTapDirectiveResultLine(entry.text) {
			continue
		}
		// Collapse contained ranges so nested suites still mark in linear time.
		for len(ranges) > 0 && ranges[len(ranges)-1].start >= start {
			ranges = ranges[:len(ranges)-1]
		}
		i = skipTapYamlBlock(entries, i)
		ranges = append(ranges, tapRange{start: start, end: i})
	}
	for _, r := range ranges {
		for idx := r.start; idx <= r.end; idx++ {
			skipped[idx] = true
		}
	}
	return skipped
}

// StripTapDirectiveBlocks removes TAP directive result lines (`# SKIP`/`# TODO`),
// their indented YAML diagnostic blocks (`---`..`...`), and any enclosing subtest
// blocks whose result line carries a directive, in linear time.
func StripTapDirectiveBlocks(text string) string {
	if text == "" {
		return ""
	}
	rawLines := strings.Split(text, "\n")
	entries := make([]tapEntry, 0, len(rawLines))
	for _, rawLine := range rawLines {
		rawLine = strings.TrimSuffix(rawLine, "\r")
		indent := 0
		for i := 0; i < len(rawLine); i++ {
			if rawLine[i] == ' ' {
				indent++
			} else if rawLine[i] == '\t' {
				indent += 2
			} else {
				break
			}
		}
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		entries = append(entries, tapEntry{text: trimmed, raw: rawLine, indent: indent})
	}
	if len(entries) == 0 {
		return ""
	}
	skipped := collectSkippedTapEntries(entries, text)
	out := make([]string, 0, len(entries)-len(skipped))
	for i, e := range entries {
		if !skipped[i] {
			out = append(out, e.raw)
		}
	}
	return strings.Join(out, "\n")
}
