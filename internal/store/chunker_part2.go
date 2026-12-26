package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

func chunkJSONContent(normalized string, lines []string, maxBytes int) []Chunk {
	if len(normalized) <= maxBytes {
		return []Chunk{{Body: normalized, StartLine: 1, EndLine: len(lines)}}
	}

	// Single-line or deeply compact JSON: group top-level keys/items via encoding/json.
	if len(lines) <= 3 {
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(normalized), &obj) == nil && len(obj) > 1 {
			// Preserve deterministic key order via json.Decoder.
			if ordered := chunkJSONObjectStream(normalized, maxBytes); len(ordered) > 0 {
				return ordered
			}
		}
		var arr []json.RawMessage
		if json.Unmarshal([]byte(normalized), &arr) == nil && len(arr) > 1 {
			return chunkJSONArrayItems(arr, len(lines), maxBytes)
		}
		return chunkProseLines(lines, maxBytes)
	}

	// Multi-line JSON: scan top-level object keys or array items directly so line numbers stay exact.
	type jsonSlice struct {
		startLine int
		endLine   int
		scope     string
	}
	var slices []jsonSlice
	depth := 0
	inStr := false
	escaped := false
	rootKind := byte(0)
	curStart := -1
	curKey := ""
	arrIdx := 0

	for idx, line := range lines {
		lineNum := idx + 1
		for i := 0; i < len(line); i++ {
			ch := line[i]
			if escaped {
				escaped = false
				continue
			}
			if inStr {
				if ch == '\\' {
					escaped = true
				} else if ch == '"' {
					inStr = false
				}
				continue
			}
			if ch == '"' {
				if depth == 1 && rootKind == '{' && curStart < 0 {
					// Potential top-level key starting on this line
					rest := line[i+1:]
					if endQ := findClosingQuote(rest); endQ >= 0 {
						after := strings.TrimSpace(rest[endQ+1:])
						if strings.HasPrefix(after, ":") {
							curKey = rest[:endQ]
							curStart = lineNum
						}
					}
				}
				inStr = true
				continue
			}
			if unicode.IsSpace(rune(ch)) {
				continue
			}
			if depth == 0 && (ch == '{' || ch == '[') {
				rootKind = ch
				depth = 1
				continue
			}
			if depth == 1 && rootKind == '[' && curStart < 0 && ch != ']' && ch != ',' {
				curStart = lineNum
				curKey = fmt.Sprintf("item[%d]", arrIdx)
			}
			switch ch {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 && curStart > 0 {
					endL := lineNum
					if endL > curStart && (strings.TrimSpace(line) == "}" || strings.TrimSpace(line) == "]") {
						endL = lineNum - 1
					}
					slices = append(slices, jsonSlice{startLine: curStart, endLine: endL, scope: curKey})
					curStart = -1
					curKey = ""
				}
			case ',':
				if depth == 1 && curStart > 0 {
					slices = append(slices, jsonSlice{startLine: curStart, endLine: lineNum, scope: curKey})
					curStart = -1
					curKey = ""
					arrIdx++
				}
			}
		}
	}

	if len(slices) <= 1 {
		return chunkProseLines(lines, maxBytes)
	}

	var chunks []Chunk
	var batch []string
	var keys []string
	batchStart := slices[0].startLine
	batchEnd := slices[0].endLine
	batchBytes := 0

	flushBatch := func() {
		if len(batch) == 0 {
			return
		}
		scope := ""
		if len(keys) == 1 {
			scope = "key: " + keys[0]
		} else if len(keys) > 1 {
			if len(keys) <= 4 {
				scope = "keys: " + strings.Join(keys, ", ")
			} else {
				scope = fmt.Sprintf("keys: %s ... (%d)", strings.Join(keys[:3], ", "), len(keys))
			}
		}
		chunks = append(chunks, Chunk{
			Scope:     scope,
			Body:      strings.Join(batch, "\n"),
			StartLine: batchStart,
			EndLine:   batchEnd,
		})
		batch = nil
		keys = nil
		batchBytes = 0
	}

	for _, sl := range slices {
		segLines := lines[sl.startLine-1 : sl.endLine]
		segText := strings.Join(segLines, "\n")
		segBytes := len(segText) + 1
		if batchBytes+segBytes > maxBytes && len(batch) > 0 {
			flushBatch()
			batchStart = sl.startLine
		}
		if len(batch) == 0 {
			batchStart = sl.startLine
		}
		batch = append(batch, segLines...)
		batchEnd = sl.endLine
		batchBytes += segBytes
		if sl.scope != "" {
			keys = append(keys, sl.scope)
		}
	}
	flushBatch()
	return chunks
}

func findClosingQuote(s string) int {
	escaped := false
	for i := 0; i < len(s); i++ {
		if escaped {
			escaped = false
			continue
		}
		if s[i] == '\\' {
			escaped = true
			continue
		}
		if s[i] == '"' {
			return i
		}
	}
	return -1
}

func chunkJSONObjectStream(normalized string, maxBytes int) []Chunk {
	dec := json.NewDecoder(strings.NewReader(normalized))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil
	}
	type kv struct {
		key string
		val json.RawMessage
	}
	var pairs []kv
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return nil
		}
		kStr, ok := kTok.(string)
		if !ok {
			return nil
		}
		var rawVal json.RawMessage
		if err := dec.Decode(&rawVal); err != nil {
			return nil
		}
		pairs = append(pairs, kv{key: kStr, val: rawVal})
	}
	if len(pairs) <= 1 {
		return nil
	}

	var chunks []Chunk
	curObj := make(map[string]json.RawMessage)
	var keys []string
	for i, p := range pairs {
		curObj[p.key] = p.val
		keys = append(keys, p.key)
		b, _ := json.MarshalIndent(curObj, "", "  ")
		if len(b) >= maxBytes/2 || i == len(pairs)-1 {
			scope := "key: " + keys[0]
			if len(keys) > 1 {
				scope = "keys: " + strings.Join(keys, ", ")
			}
			chunks = append(chunks, Chunk{
				Scope:     scope,
				Body:      string(b),
				StartLine: 1,
				EndLine:   1,
			})
			curObj = make(map[string]json.RawMessage)
			keys = nil
		}
	}
	return chunks
}

func chunkJSONArrayItems(arr []json.RawMessage, lineCount, maxBytes int) []Chunk {
	var chunks []Chunk
	var batch [][]byte
	startIdx := 0
	batchLen := 0
	threshold := maxBytes / 2

	flush := func(endIdx int) {
		var sb strings.Builder
		sb.Grow(batchLen + 2)
		sb.WriteString("[\n")
		for j, item := range batch {
			if j > 0 {
				sb.WriteString(",\n")
			}
			sb.WriteString("  ")
			sb.Write(item)
		}
		sb.WriteString("\n]")
		chunks = append(chunks, Chunk{
			Scope:     fmt.Sprintf("items [%d..%d]", startIdx, endIdx),
			Body:      sb.String(),
			StartLine: 1,
			EndLine:   lineCount,
		})
		batch = batch[:0]
		batchLen = 0
		startIdx = endIdx + 1
	}

	for i, el := range arr {
		formatted, _ := json.MarshalIndent(el, "  ", "  ")
		if len(batch) == 0 {
			batchLen = 2
		} else {
			batchLen += 2
		}
		batchLen += 2 + len(formatted)
		batch = append(batch, formatted)
		if batchLen+2 >= threshold || i == len(arr)-1 {
			flush(i)
		}
	}
	return chunks
}

func chunkJSONLLines(lines []string, maxBytes int) []Chunk {
	var chunks []Chunk
	var cur []string
	curStart := 1
	curBytes := 0
	for idx, line := range lines {
		lineNum := idx + 1
		lb := len(line) + 1
		if curBytes+lb > maxBytes && len(cur) > 0 {
			chunks = append(chunks, Chunk{
				Scope:     fmt.Sprintf("records %d-%d", curStart, lineNum-1),
				Body:      strings.Join(cur, "\n"),
				StartLine: curStart,
				EndLine:   lineNum - 1,
			})
			cur = []string{line}
			curStart = lineNum
			curBytes = lb
		} else {
			if len(cur) == 0 {
				curStart = lineNum
			}
			cur = append(cur, line)
			curBytes += lb
		}
	}
	if len(cur) > 0 {
		chunks = append(chunks, Chunk{
			Scope:     fmt.Sprintf("records %d-%d", curStart, len(lines)),
			Body:      strings.Join(cur, "\n"),
			StartLine: curStart,
			EndLine:   len(lines),
		})
	}
	return chunks
}

func chunkYAMLLines(lines []string, maxBytes int) []Chunk {
	var chunks []Chunk
	var cur []string
	curStart := 1
	curBytes := 0
	curScope := ""

	flush := func(endLine int) {
		if len(cur) == 0 {
			return
		}
		chunks = append(chunks, Chunk{
			Scope:     curScope,
			Body:      strings.Join(cur, "\n"),
			StartLine: curStart,
			EndLine:   endLine,
		})
		cur = nil
		curBytes = 0
	}

	for idx, line := range lines {
		lineNum := idx + 1
		if strings.HasPrefix(line, "---") && len(cur) > 0 {
			flush(lineNum - 1)
			curStart = lineNum
			curScope = ""
		} else if m := yamlTopKeyRE.FindStringSubmatch(line); len(m) >= 2 {
			if len(cur) > 0 && curBytes >= maxBytes/2 {
				flush(lineNum - 1)
				curStart = lineNum
			}
			curScope = "key: " + m[1]
		}
		if len(cur) == 0 {
			curStart = lineNum
		}
		cur = append(cur, line)
		curBytes += len(line) + 1
	}
	flush(len(lines))
	return chunks
}

func chunkTOMLINILines(lines []string, maxBytes int) []Chunk {
	var chunks []Chunk
	var cur []string
	curStart := 1
	curBytes := 0
	curScope := ""

	flush := func(endLine int) {
		if len(cur) == 0 {
			return
		}
		chunks = append(chunks, Chunk{
			Scope:     curScope,
			Body:      strings.Join(cur, "\n"),
			StartLine: curStart,
			EndLine:   endLine,
		})
		cur = nil
		curBytes = 0
	}

	for idx, line := range lines {
		lineNum := idx + 1
		trimmed := strings.TrimSpace(line)
		if m := tomlSectionHeaderRE.FindStringSubmatch(trimmed); len(m) == 2 {
			if len(cur) > 0 {
				flush(lineNum - 1)
			}
			curStart = lineNum
			curScope = "[" + m[1] + "]"
		}
		if len(cur) == 0 {
			curStart = lineNum
		}
		cur = append(cur, line)
		curBytes += len(line) + 1
		if trimmed == "" && curBytes >= maxBytes {
			flush(lineNum)
			curStart = lineNum + 1
		}
	}
	flush(len(lines))
	return chunks
}

func chunkHTMLXMLLines(lines []string, maxBytes int) []Chunk {
	var chunks []Chunk
	var cur []string
	curStart := 1
	curBytes := 0
	curScope := ""

	flush := func(endLine int) {
		if len(cur) == 0 {
			return
		}
		chunks = append(chunks, Chunk{
			Scope:     curScope,
			Body:      strings.Join(cur, "\n"),
			StartLine: curStart,
			EndLine:   endLine,
		})
		cur = nil
		curBytes = 0
	}

	for idx, line := range lines {
		lineNum := idx + 1
		trimmed := strings.TrimSpace(line)
		if m := htmlOpenTagRE.FindStringSubmatch(trimmed); len(m) == 2 {
			if len(cur) > 0 && curBytes >= maxBytes/2 {
				flush(lineNum - 1)
				curStart = lineNum
			}
			curScope = "<" + strings.ToLower(m[1]) + ">"
		}
		if len(cur) == 0 {
			curStart = lineNum
		}
		cur = append(cur, line)
		curBytes += len(line) + 1
		if htmlCloseTagRE.MatchString(trimmed) && curBytes >= maxBytes/2 {
			flush(lineNum)
			curStart = lineNum + 1
			curScope = ""
		}
	}
	flush(len(lines))
	return chunks
}

func chunkCSSLines(lines []string, maxBytes int) []Chunk {
	var chunks []Chunk
	var cur []string
	curStart := 1
	curBytes := 0
	curScope := ""

	flush := func(endLine int) {
		if len(cur) == 0 {
			return
		}
		chunks = append(chunks, Chunk{
			Scope:     curScope,
			Body:      strings.Join(cur, "\n"),
			StartLine: curStart,
			EndLine:   endLine,
		})
		cur = nil
		curBytes = 0
	}

	for idx, line := range lines {
		lineNum := idx + 1
		trimmed := strings.TrimSpace(line)
		if strings.HasSuffix(trimmed, "{") && len(cur) == 0 {
			curScope = strings.TrimSpace(strings.TrimSuffix(trimmed, "{"))
		}
		if len(cur) == 0 {
			curStart = lineNum
		}
		cur = append(cur, line)
		curBytes += len(line) + 1
		if trimmed == "}" && curBytes >= maxBytes/2 {
			flush(lineNum)
			curStart = lineNum + 1
			curScope = ""
		}
	}
	flush(len(lines))
	return chunks
}

func chunkLogLines(lines []string, maxBytes int) []Chunk {
	var chunks []Chunk
	var cur []string
	curStart := 1
	curBytes := 0
	curScope := ""

	triggerScope := func(line string) string {
		s := strings.TrimSpace(line)
		if len(s) > 80 {
			s = s[:80]
		}
		return s
	}

	flush := func(endLine int) {
		if len(cur) == 0 {
			return
		}
		chunks = append(chunks, Chunk{
			Scope:     curScope,
			Body:      strings.Join(cur, "\n"),
			StartLine: curStart,
			EndLine:   endLine,
		})
		cur = nil
		curBytes = 0
		curScope = ""
	}

	softThreshold := maxBytes / 2
	if softThreshold < 1024 {
		softThreshold = maxBytes
	}

	for idx, line := range lines {
		lineNum := idx + 1
		lb := len(line) + 1
		isTrigger := logEntryStartRE.MatchString(line)

		// Keep multi-line stack traces attached to their trigger line; only split
		// on a new trigger line (when threshold reached) or at hard maxBytes ceiling.
		if isTrigger && len(cur) > 0 && (curBytes >= softThreshold || curBytes+lb > maxBytes) {
			flush(lineNum - 1)
			curStart = lineNum
			curScope = triggerScope(line)
		} else if len(cur) == 0 && isTrigger {
			curStart = lineNum
			curScope = triggerScope(line)
		} else if curBytes+lb > maxBytes && len(cur) > 0 {
			flush(lineNum - 1)
			curStart = lineNum
		}

		if len(cur) == 0 {
			curStart = lineNum
		}
		cur = append(cur, line)
		curBytes += lb
	}
	flush(len(lines))
	return chunks
}

func chunkDiffLines(lines []string, maxBytes int) []Chunk {
	var chunks []Chunk
	var cur []string
	curStart := 1
	curBytes := 0
	curScope := ""
	inHeader := false

	flush := func(endLine int) {
		if len(cur) == 0 {
			return
		}
		chunks = append(chunks, Chunk{
			Scope:     curScope,
			Body:      strings.Join(cur, "\n"),
			StartLine: curStart,
			EndLine:   endLine,
		})
		cur = nil
		curBytes = 0
	}

	for idx, line := range lines {
		lineNum := idx + 1
		if strings.HasPrefix(line, "diff --git ") {
			flush(lineNum - 1)
			curStart = lineNum
			curScope = strings.TrimSpace(line)
			inHeader = true
		} else if strings.HasPrefix(line, "--- a/") {
			if !inHeader {
				flush(lineNum - 1)
				curStart = lineNum
				curScope = strings.TrimSpace(line)
				inHeader = true
			}
		} else if strings.HasPrefix(line, "@@ ") {
			inHeader = false
			if len(cur) > 0 && curBytes >= maxBytes/2 {
				flush(lineNum - 1)
				curStart = lineNum
			}
			if curScope == "" || !strings.HasPrefix(curScope, "diff --git ") || len(cur) == 0 {
				curScope = strings.TrimSpace(line)
			}
		}
		if len(cur) == 0 {
			curStart = lineNum
		}
		cur = append(cur, line)
		curBytes += len(line) + 1
	}
	flush(len(lines))
	return chunks
}

func chunkProseLines(lines []string, maxBytes int) []Chunk {
	var chunks []Chunk
	var cur []string
	curStart := 1
	curBytes := 0
	topic := ""

	flush := func(endLine int) {
		if len(cur) == 0 {
			return
		}
		chunks = append(chunks, Chunk{
			Scope:     topic,
			Body:      strings.Join(cur, "\n"),
			StartLine: curStart,
			EndLine:   endLine,
		})
		cur = nil
		curBytes = 0
		topic = ""
	}

	for idx, line := range lines {
		lineNum := idx + 1
		lb := len(line) + 1
		trimmed := strings.TrimSpace(line)
		if topic == "" && trimmed != "" && len(lines) > 1 {
			// Only set topic scope if document will be split or has multiple paragraphs
			t := trimmed
			if len(t) > 80 {
				t = t[:80]
			}
			topic = t
		}
		if curBytes+lb > maxBytes && trimmed == "" && len(cur) > 0 {
			flush(lineNum - 1)
			curStart = lineNum + 1
			continue
		}
		if curBytes+lb > maxBytes && len(cur) > 0 {
			flush(lineNum - 1)
			curStart = lineNum
		}
		if len(cur) == 0 {
			curStart = lineNum
		}
		cur = append(cur, line)
		curBytes += lb
	}
	flush(len(lines))
	if len(chunks) == 1 {
		// Single-chunk plain text doesn't need an artificial topic scope.
		chunks[0].Scope = ""
	}
	return chunks
}
