package sandbox

import (
	"strings"

	"agy-dart/internal/lazyre"
	"agy-dart/internal/security"
)

var (
	blankAssignmentLineRE = lazyre.New(`^[\s"'=:]+$`)
	secretPrefixLineRE    = lazyre.New(`(?i)(?:authorization|bearer|(?:api|secret|access|auth|private|encryption|master)[_-]?key|(?:auth|access|refresh|session|bearer|api|secret)[_-]?token|(?:client|api|signing|jwt|webhook|session|cookie|app|token)[_-]?secret|(?:db|database|redis|mysql|postgres(?:ql)?|mongo(?:db)?|smtp|admin|root|auth|app|master)[_-]?pass(?:word|wd)?)[\s"'=:]*$`)
	nonSpaceWordRE        = lazyre.New(`\S+`)
)

func SafeLineBreak(text string) int {
	boundary := strings.LastIndexByte(text, '\n')
	for boundary >= 0 {
		prev := -1
		if boundary > 0 {
			prev = strings.LastIndexByte(text[:boundary], '\n')
		}
		line := strings.TrimSpace(text[prev+1 : boundary])
		if line != "" && !blankAssignmentLineRE.MatchString(line) && !secretPrefixLineRE.MatchString(line) {
			return boundary + 1
		}
		boundary = prev
	}
	return 0
}

func SafeArchiveTail(text string) string {
	start := strings.IndexByte(text, '\n')
	for start != -1 {
		rest := text[start+1:]
		relEnd := strings.IndexByte(rest, '\n')
		if relEnd == -1 {
			return ""
		}
		end := start + 1 + relEnd
		line := text[start+1 : end+1]
		if SafeLineBreak(line) > 0 {
			return text[end+1:]
		}
		start = end
	}
	return ""
}

// RetainedOutputEdges preserves safe line-bounded or word-bounded edges when a
// giant single-line record has no newline to cut on, never emitting a raw
// fragment of a credential token spanning the omitted gap.
func RetainedOutputEdges(head, tail, gap string) string {
	first := head[:SafeLineBreak(head)]
	last := SafeArchiveTail(tail)
	if first == "" && !strings.Contains(head, "\n") {
		sample := head
		if len(sample) > 32768 {
			sample = sample[:32768]
		}
		endSpace := strings.LastIndexByte(sample, ' ')
		endTab := strings.LastIndexByte(sample, '\t')
		end := endSpace
		if endTab > end {
			end = endTab
		}
		if end > 0 {
			redacted, _ := security.Redact(sample[:end])
			first = redacted
		}
	}
	if last == "" && !strings.Contains(strings.TrimRight(tail, " \t\r\n"), "\n") {
		for _, loc := range nonSpaceWordRE.FindAllStringIndex(tail, -1) {
			word := tail[loc[0]:loc[1]]
			if loc[0] == 0 && len(word) < 128 {
				continue
			}
			if SafeLineBreak(word+"\n") == 0 {
				continue
			}
			rest := strings.TrimLeft(tail[loc[1]:], " \t\r\n")
			redacted, _ := security.Redact(rest)
			last = redacted
			break
		}
	}
	return first + gap + last
}
