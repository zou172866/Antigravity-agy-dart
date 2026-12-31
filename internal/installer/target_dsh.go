package installer

import (
	"agy-dart/internal/lazyre"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	agydart "agy-dart"
	"agy-dart/internal/pathutil"
)

var (
	dshProfileNameRE  = lazyre.New(`^[A-Za-z0-9_-](?:[A-Za-z0-9._-]*[A-Za-z0-9_-])?$`)
	dshUnmanagedIDRE  = lazyre.New(`(?m)^\s*-\s*id:\s*['"]?(?:mcp-agy-dart-(?:fast|context)|agy-dart-native)['"]?\s*$`)
	dshUnmanagedSrvRE = lazyre.New(`(?m)^\s*serverName:\s*['"]?agy_dart_(?:fast|context)['"]?\s*$`)
	yamlIntDecRE      = lazyre.New(`^[-+]?[0-9]+$`)
	yamlIntOctRE      = lazyre.New(`^0o[0-7]+$`)
	yamlIntHexRE      = lazyre.New(`^0x[0-9a-fA-F]+$`)
	yamlFloatRE       = lazyre.New(`^[-+]?(?:\.[0-9]+|[0-9]+(?:\.[0-9]*)?)(?:[eE][-+]?[0-9]+)?$`)
	yamlPosInfRE      = lazyre.New(`^\+?\.(?:inf|Inf|INF)$`)
	yamlNegInfRE      = lazyre.New(`^-\.(?:inf|Inf|INF)$`)
	yamlNaNRE         = lazyre.New(`^\.(?:nan|NaN|NAN)$`)
)

type dshTarget struct{}

func (dshTarget) Name() TargetName { return TargetDSH }

func (dshTarget) Detect(l Layout) bool {
	_, err := os.Stat(filepath.Join(string(l.Home), ".dsh"))
	return err == nil
}

func isValidDSHProfileName(name string) bool {
	return name != "" && !strings.Contains(name, "..") && dshProfileNameRE.MatchString(name)
}

func resolveDSHProfileName(l Layout, explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		clean := strings.TrimSpace(explicit)
		if !isValidDSHProfileName(clean) {
			return "", fmt.Errorf("invalid DSH profile name: %s", explicit)
		}
		return clean, nil
	}

	profilesDir := filepath.Join(string(l.Home), ".dsh", "profiles")
	if _, err := os.Stat(profilesDir); err == nil {
		for _, preferred := range []string{"desktop", "web"} {
			dir := filepath.Join(profilesDir, preferred)
			if st, serr := os.Stat(dir); serr == nil && st.IsDir() {
				return preferred, nil
			}
		}
		ents, rerr := os.ReadDir(profilesDir)
		if rerr == nil {
			var candidates []string
			for _, ent := range ents {
				if !ent.IsDir() || !isValidDSHProfileName(ent.Name()) {
					continue
				}
				dir := filepath.Join(profilesDir, ent.Name())
				if _, err := os.Stat(filepath.Join(dir, "cordis.patch.yml")); err == nil {
					candidates = append(candidates, ent.Name())
					continue
				}
				if _, err := os.Stat(filepath.Join(dir, "package.json")); err == nil {
					candidates = append(candidates, ent.Name())
				}
			}
			sort.Strings(candidates)
			if len(candidates) == 1 {
				return candidates[0], nil
			}
		}
	}
	return "desktop", nil
}

func yamlStr(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

func checkDSHUnmanaged(text string) error {
	if strings.Contains(text, managedBlockStart) ||
		strings.Contains(text, managedBlockEnd) ||
		dshUnmanagedIDRE.MatchString(text) ||
		dshUnmanagedSrvRE.MatchString(text) {
		return errors.New("conflicting agy-dart DSH patch block")
	}
	return assertDSHYAMLArrayOrEmpty(text)
}

func isCommentOrBlankOnlyYAML(text string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		return false
	}
	return true
}

func assertDSHYAMLArrayOrEmpty(text string) error {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.ContainsRune(text, '\r') {
		return errors.New("invalid DSH cordis.patch.yml: unsupported line endings")
	}
	if isCommentOrBlankOnlyYAML(text) || emptyYAMLArrayIndex(text).found {
		return nil
	}
	// spliceBlock appends at column zero. Validate the whole document on a
	// scratch copy, keeping the user's comments and line endings on disk.
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if s := strings.TrimSpace(line); s == "" || strings.HasPrefix(s, "#") {
			lines[i] = ""
		}
	}
	body := strings.TrimLeft(strings.Join(lines, "\n"), "\n")
	if strings.HasPrefix(body, "-") {
		v, ok := ParseYAMLBlock(body)
		if _, array := v.([]any); ok && array {
			return nil
		}
	}
	return errors.New("invalid DSH cordis.patch.yml: expected a single supported top-level YAML block array")
}

func dshExpectedEntries(binStr, runtimeDir string, mcpOnly, node bool) []any {
	args := func(name, script string) []any {
		if node {
			return []any{filepath.Join(runtimeDir, script)}
		}
		return []any{"mcp", name}
	}
	entries := []any{
		map[string]any{
			"id":   "mcp-agy-dart-fast",
			"name": "@deepseek-ai/dsh-mcp-client",
			"config": map[string]any{
				"serverName":        "agy_dart_fast",
				"transport":         "stdio",
				"command":           binStr,
				"args":              args("fast", "fast/mcp-server.mjs"),
				"toolCallTimeoutMs": int64(180000),
			},
		},
		map[string]any{
			"id":   "mcp-agy-dart-context",
			"name": "@deepseek-ai/dsh-mcp-client",
			"config": map[string]any{
				"serverName":        "agy_dart_context",
				"transport":         "stdio",
				"command":           binStr,
				"args":              args("context", "context/server.js"),
				"toolCallTimeoutMs": int64(310000),
			},
		},
	}
	if !mcpOnly {
		entries = append(entries, map[string]any{
			"id":   "agy-dart-native",
			"name": filepath.Join(runtimeDir, "dsh", "plugin.mjs"),
		})
	}
	return []any{
		map[string]any{
			"insert": entries,
		},
	}
}

func dshBlockBody(binStr, runtimeDir string, mcpOnly bool) string {
	lines := []string{
		"- insert:",
		"    - id: mcp-agy-dart-fast",
		"      name: '@deepseek-ai/dsh-mcp-client'",
		"      config:",
		"        serverName: agy_dart_fast",
		"        transport: stdio",
		"        command: " + yamlStr(binStr),
		"        args: ['mcp', 'fast']",
		"        toolCallTimeoutMs: 180000",
		"    - id: mcp-agy-dart-context",
		"      name: '@deepseek-ai/dsh-mcp-client'",
		"      config:",
		"        serverName: agy_dart_context",
		"        transport: stdio",
		"        command: " + yamlStr(binStr),
		"        args: ['mcp', 'context']",
		"        toolCallTimeoutMs: 310000",
	}
	if !mcpOnly {
		lines = append(lines,
			"    - id: agy-dart-native",
			"      name: "+yamlStr(filepath.Join(runtimeDir, "dsh", "plugin.mjs")),
		)
	}
	return strings.Join(lines, "\n")
}

func removeDSHBlock(raw []byte, undo *BlockUndo) ([]byte, error) {
	s := string(raw)
	startIdx := strings.Index(s, managedBlockStart)
	if startIdx < 0 {
		if err := checkDSHUnmanaged(s); err != nil {
			return nil, err
		}
		return raw, nil
	}
	offset := strings.LastIndex(s[:startIdx], "\n") + 1
	body, found, err := extractBlockBody(raw, managedBlockStart, managedBlockEnd)
	if err != nil {
		return nil, err
	}
	endIdx := strings.Index(s[startIdx:], managedBlockEnd) + startIdx
	// The opener and sequence must be top-level. DSH may indent the closing
	// comment, whose line extractBlockBody already checks for stray text.
	if !found || offset != startIdx || !strings.HasPrefix(strings.TrimLeft(string(body), "\r\n"), "-") {
		return nil, errors.New("conflicting agy-dart DSH patch block")
	}
	if err := assertDSHYAMLArrayOrEmpty(s); err != nil {
		return nil, err
	}
	after := endIdx + len(managedBlockEnd)
	if strings.HasPrefix(s[after:], "\r\n") {
		after += 2
	} else if after < len(s) && s[after] == '\n' {
		after++
	}

	newline := "\n"
	if strings.Contains(s, "\r\n") {
		newline = "\r\n"
	}
	prefix := s[:offset]
	tail := s[after:]

	if undo != nil && undo.ReplacedEmptyArray {
		rest := prefix + tail
		if err := checkDSHUnmanaged(rest); err != nil {
			return nil, err
		}
		if rest == "" || isCommentOrBlankOnlyYAML(rest) {
			replaced := undo.Replaced
			if replaced == "" {
				replaced = "[]"
			}
			restored := prefix + replaced
			if tail != "" {
				if !strings.HasSuffix(restored, "\n") && !strings.HasPrefix(tail, "\r") && !strings.HasPrefix(tail, "\n") {
					restored += newline
				}
				restored += tail
			} else if undo.HadTrailingNewline && !strings.HasSuffix(restored, "\n") {
				restored += newline
			}
			if err := checkDSHUnmanaged(restored); err != nil {
				return nil, err
			}
			return []byte(restored), nil
		}
		return []byte(rest), nil
	}

	if undo != nil && undo.AddedNewline && tail == "" {
		prefix = strings.TrimSuffix(prefix, "\r\n")
		prefix = strings.TrimSuffix(prefix, "\n")
	}
	rest := prefix + tail
	if err := checkDSHUnmanaged(rest); err != nil {
		return nil, err
	}
	if len(rest) > 0 && isCommentOrBlankOnlyYAML(rest) {
		sep := ""
		if !strings.HasSuffix(rest, "\n") {
			sep = newline
		}
		rest = rest + sep + "[]" + newline
	}
	return []byte(rest), nil
}

func (dshTarget) Precondition(l Layout, o Options, readFile func(pathutil.Abs) ([]byte, error)) error {
	if readFile == nil {
		readFile = readFileSafe
	}
	profile, err := resolveDSHProfileName(l, o.Profile)
	if err != nil {
		return err
	}
	patchFile := pathutil.Abs(filepath.Join(string(l.Home), ".dsh", "profiles", profile, "cordis.patch.yml"))
	raw, err := readFile(patchFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	body, found, err := extractBlockBody(raw, managedBlockStart, managedBlockEnd)
	if err != nil {
		return err
	}
	if found {
		binStr := claudeRuntimeBin(l)
		shimBinStr := string(runtimeShimBin(l))
		expectedMain := dshExpectedEntries(binStr, string(l.Runtime), o.MCPOnly, false)
		expectedShim := dshExpectedEntries(shimBinStr, string(l.Runtime), o.MCPOnly, false)
		parsed, ok := ParseYAMLBlock(string(body))
		if !ok || (!DeepEqualYAML(parsed, expectedMain) && !DeepEqualYAML(parsed, expectedShim)) {
			return errors.New("conflicting agy-dart DSH patch block")
		}
		_, err := removeDSHBlock(raw, nil)
		return err
	}
	return checkDSHUnmanaged(string(raw))
}

func (d dshTarget) Desired(l Layout, o Options) []Artifact {
	arts, err := d.desiredChecked(l, o)
	if err != nil {
		return nil
	}
	return arts
}

func (dshTarget) desiredChecked(l Layout, o Options) ([]Artifact, error) {
	profile, err := resolveDSHProfileName(l, o.Profile)
	if err != nil {
		return nil, err
	}
	binPath := pathutil.Abs(claudeRuntimeBin(l))
	artifacts, mcpBinStr, alternate := mcpBinaries(binPath, o)
	runtimeDir := string(l.Runtime)
	patchFile := pathutil.Abs(filepath.Join(string(l.Home), ".dsh", "profiles", profile, "cordis.patch.yml"))

	body := dshBlockBody(mcpBinStr, runtimeDir, o.MCPOnly)
	expected := dshExpectedEntries(mcpBinStr, runtimeDir, o.MCPOnly, false)

	if !o.MCPOnly {
		pluginJS, rerr := fs.ReadFile(agydart.Bundle(), "dsh/plugin.mjs")
		if rerr != nil {
			return nil, fmt.Errorf("read embedded dsh/plugin.mjs: %w", rerr)
		}
		artifacts = append(artifacts, File{
			Path:    pathutil.Abs(filepath.Join(runtimeDir, "dsh", "plugin.mjs")),
			Content: pluginJS,
			Mode:    0o644,
		})
	}

	artifacts = append(artifacts,
		Block{
			Path:   patchFile,
			Open:   managedBlockStart,
			Close:  managedBlockEnd,
			Body:   body,
			Anchor: BlockAnchorReplaceEmptyArray,
			Precondition: func(fileBytes []byte) error {
				_, err := removeDSHBlock(fileBytes, nil)
				return err
			},
			Verify: func(gotBody []byte) (bool, error) {
				parsed, ok := ParseYAMLBlock(string(gotBody))
				if ok && DeepEqualYAML(parsed, expected) {
					return true, nil
				}
				if ok && DeepEqualYAML(parsed, dshExpectedEntries(alternate, runtimeDir, o.MCPOnly, false)) {
					return false, nil
				}
				return false, errors.New("conflicting agy-dart DSH patch block")
			},
			Remove: removeDSHBlock,
		},
		Tree{
			Dst:       pathutil.Abs(filepath.Join(string(l.Home), ".dsh", "skills", "agy-dart")),
			Src:       agydart.Bundle(),
			SrcPrefix: "skills/agy-dart",
		},
	)
	return artifacts, nil
}

type yamlParseErr struct{ msg string }

func (e yamlParseErr) Error() string { return e.msg }

var doubleQuotedEscapes = map[byte]string{
	'0':  "\x00",
	'a':  "\x07",
	'b':  "\b",
	't':  "\t",
	'\t': "\t",
	'n':  "\n",
	'v':  "\v",
	'f':  "\f",
	'r':  "\r",
	'e':  "\x1b",
	' ':  " ",
	'"':  `"`,
	'/':  "/",
	'\\': "\\",
	'N':  "\u0085",
	'_':  "\u00a0",
	'L':  "\u2028",
	'P':  "\u2029",
}

func isForbiddenYAMLIndicator(ch byte) bool {
	switch ch {
	case '&', '*', '!', '@', '`', '%', '?':
		return true
	}
	return false
}

func isSpaceOrTab(ch byte) bool { return ch == ' ' || ch == '\t' }

func isFlowDelim(ch byte) bool {
	return ch == ',' || ch == '[' || ch == ']' || ch == '{' || ch == '}'
}

func resolvePlainYAMLScalar(raw string) any {
	switch raw {
	case "", "null", "Null", "NULL", "~":
		return nil
	case "true", "True", "TRUE":
		return true
	case "false", "False", "FALSE":
		return false
	}
	if yamlIntDecRE.MatchString(raw) {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return n
		}
	}
	if yamlIntOctRE.MatchString(raw) {
		if n, err := strconv.ParseInt(raw[2:], 8, 64); err == nil {
			return n
		}
	}
	if yamlIntHexRE.MatchString(raw) {
		if n, err := strconv.ParseInt(raw[2:], 16, 64); err == nil {
			return n
		}
	}
	if yamlFloatRE.MatchString(raw) && strings.ContainsAny(raw, ".eE") {
		if f, err := strconv.ParseFloat(raw, 64); err == nil {
			return f
		}
	}
	if yamlPosInfRE.MatchString(raw) {
		return math.Inf(1)
	}
	if yamlNegInfRE.MatchString(raw) {
		return math.Inf(-1)
	}
	if yamlNaNRE.MatchString(raw) {
		return math.NaN()
	}
	return raw
}

type yamlParser struct {
	text string
	len  int
	pos  int
}

func (p *yamlParser) fail(msg string) {
	panic(yamlParseErr{msg: msg})
}

func (p *yamlParser) checkDocMarkerAtCol0(idx int) {
	if idx > 0 && p.text[idx-1] != '\n' {
		return
	}
	if strings.HasPrefix(p.text[idx:], "---") || strings.HasPrefix(p.text[idx:], "...") {
		if idx+3 >= p.len || p.text[idx+3] == ' ' || p.text[idx+3] == '\t' || p.text[idx+3] == '\n' {
			p.fail("document marker inside managed block")
		}
	}
}

func (p *yamlParser) skipHorizWs() {
	for p.pos < p.len && isSpaceOrTab(p.text[p.pos]) {
		p.pos++
	}
}

func (p *yamlParser) expectEndOfLine() {
	p.skipHorizWs()
	if p.pos >= p.len {
		return
	}
	if p.text[p.pos] == '\n' {
		p.pos++
		return
	}
	p.fail("unexpected token at end of line")
}

func (p *yamlParser) readLineIndent() int {
	lineStart := p.pos
	for p.pos < p.len && p.text[p.pos] == ' ' {
		p.pos++
	}
	if p.pos < p.len && p.text[p.pos] == '\t' {
		p.fail("tab indentation")
	}
	return p.pos - lineStart
}

func (p *yamlParser) skipBlankLines() {
	for p.pos < p.len {
		saved := p.pos
		p.readLineIndent()
		if p.pos >= p.len {
			return
		}
		if p.text[p.pos] == '\n' {
			p.pos++
			continue
		}
		if p.text[p.pos] == '#' {
			p.fail("comment inside managed block")
		}
		if p.pos == saved {
			p.checkDocMarkerAtCol0(p.pos)
		}
		p.pos = saved
		return
	}
}

type nextLineInfo struct {
	eof        bool
	indent     int
	nlCount    int
	contentPos int
}

func (p *yamlParser) peekNextNonBlankLine() nextLineInfo {
	saved := p.pos
	nlCount := 0
	for p.pos < p.len {
		if p.text[p.pos] == '\n' {
			nlCount++
			p.pos++
		}
		indent := p.readLineIndent()
		if p.pos >= p.len {
			res := nextLineInfo{eof: true, nlCount: nlCount, contentPos: p.pos}
			p.pos = saved
			return res
		}
		if p.text[p.pos] == '\n' {
			continue
		}
		if p.text[p.pos] == '#' {
			p.fail("comment inside managed block")
		}
		if indent == 0 {
			p.checkDocMarkerAtCol0(p.pos)
		}
		res := nextLineInfo{eof: false, indent: indent, nlCount: nlCount, contentPos: p.pos}
		p.pos = saved
		return res
	}
	p.pos = saved
	return nextLineInfo{eof: true, nlCount: nlCount, contentPos: p.pos}
}

func (p *yamlParser) skipFlowWs() {
	for p.pos < p.len {
		ch := p.text[p.pos]
		if ch == ' ' || ch == '\t' {
			p.pos++
			continue
		}
		if ch == '\n' {
			p.pos++
			lineStart := p.pos
			indent := p.readLineIndent()
			if p.pos < p.len && p.text[p.pos] == '#' {
				p.fail("comment inside flow collection")
			}
			if indent == 0 && p.pos == lineStart {
				p.checkDocMarkerAtCol0(p.pos)
			}
			continue
		}
		if ch == '#' {
			p.fail("comment inside flow collection")
		}
		break
	}
}

func (p *yamlParser) isSeqIndicatorAt(idx int) bool {
	if idx >= p.len || p.text[idx] != '-' {
		return false
	}
	if idx+1 >= p.len {
		return true
	}
	next := p.text[idx+1]
	return next == ' ' || next == '\t' || next == '\n'
}

func (p *yamlParser) parseSingleQuoted(minIndent int, singleLineOnly bool) string {
	if p.text[p.pos] != '\'' {
		p.fail("expected single quote")
	}
	p.pos++
	var out strings.Builder
	for p.pos < p.len {
		ch := p.text[p.pos]
		if ch == '\'' {
			if p.pos+1 < p.len && p.text[p.pos+1] == '\'' {
				out.WriteByte('\'')
				p.pos += 2
				continue
			}
			p.pos++
			return out.String()
		}
		if ch == '\n' {
			if singleLineOnly {
				p.fail("multiline implicit key")
			}
			s := strings.TrimRight(out.String(), " \t")
			out.Reset()
			out.WriteString(s)
			nlCount := 0
			for p.pos < p.len {
				if p.text[p.pos] == '\n' {
					nlCount++
					p.pos++
				}
				lineStart := p.pos
				indent := p.readLineIndent()
				if p.pos >= p.len {
					p.fail("unterminated single-quoted scalar")
				}
				if p.text[p.pos] == '\n' {
					continue
				}
				if indent == 0 && p.pos == lineStart {
					p.checkDocMarkerAtCol0(p.pos)
				}
				if minIndent > 0 && indent < minIndent {
					p.fail("under-indented single-quoted continuation")
				}
				break
			}
			if nlCount == 1 {
				out.WriteByte(' ')
			} else {
				out.WriteString(strings.Repeat("\n", nlCount-1))
			}
			continue
		}
		out.WriteByte(ch)
		p.pos++
	}
	p.fail("unterminated single-quoted scalar")
	return ""
}

func (p *yamlParser) parseDoubleQuoted(minIndent int, singleLineOnly bool) string {
	if p.text[p.pos] != '"' {
		p.fail("expected double quote")
	}
	p.pos++
	var out strings.Builder
	lastEscapedEnd := 0
	for p.pos < p.len {
		ch := p.text[p.pos]
		if ch == '"' {
			p.pos++
			return out.String()
		}
		if ch == '\\' {
			p.pos++
			if p.pos >= p.len {
				p.fail("unterminated escape")
			}
			esc := p.text[p.pos]
			if esc == '\n' {
				if singleLineOnly {
					p.fail("multiline implicit key")
				}
				p.pos++
				lineStart := p.pos
				indent := p.readLineIndent()
				if indent == 0 && p.pos == lineStart {
					p.checkDocMarkerAtCol0(p.pos)
				}
				if minIndent > 0 && p.pos < p.len && p.text[p.pos] != '\n' && indent < minIndent {
					p.fail("under-indented double-quoted continuation")
				}
				lastEscapedEnd = out.Len()
				continue
			}
			if val, ok := doubleQuotedEscapes[esc]; ok {
				out.WriteString(val)
				p.pos++
				lastEscapedEnd = out.Len()
				continue
			}
			if esc == 'x' || esc == 'u' || esc == 'U' {
				hexLen := 2
				if esc == 'u' {
					hexLen = 4
				} else if esc == 'U' {
					hexLen = 8
				}
				if p.pos+1+hexLen > p.len {
					p.fail("invalid hex escape")
				}
				hexStr := p.text[p.pos+1 : p.pos+1+hexLen]
				cp, err := strconv.ParseUint(hexStr, 16, 32)
				if err != nil || cp > 0x10ffff {
					p.fail("invalid hex escape")
				}
				out.WriteRune(rune(cp))
				p.pos += 1 + hexLen
				lastEscapedEnd = out.Len()
				continue
			}
			p.fail("invalid escape")
		}
		if ch == '\n' {
			if singleLineOnly {
				p.fail("multiline implicit key")
			}
			s := out.String()
			trimEnd := len(s)
			for trimEnd > lastEscapedEnd && isSpaceOrTab(s[trimEnd-1]) {
				trimEnd--
			}
			out.Reset()
			out.WriteString(s[:trimEnd])
			nlCount := 0
			for p.pos < p.len {
				if p.text[p.pos] == '\n' {
					nlCount++
					p.pos++
				}
				lineStart := p.pos
				indent := p.readLineIndent()
				if p.pos >= p.len {
					p.fail("unterminated double-quoted scalar")
				}
				if p.text[p.pos] == '\n' {
					continue
				}
				if indent == 0 && p.pos == lineStart {
					p.checkDocMarkerAtCol0(p.pos)
				}
				if minIndent > 0 && indent < minIndent {
					p.fail("under-indented double-quoted continuation")
				}
				break
			}
			if nlCount == 1 {
				out.WriteByte(' ')
			} else {
				out.WriteString(strings.Repeat("\n", nlCount-1))
			}
			lastEscapedEnd = out.Len()
			continue
		}
		out.WriteByte(ch)
		p.pos++
	}
	p.fail("unterminated double-quoted scalar")
	return ""
}

func (p *yamlParser) tryParseMappingKey(inFlow bool) (string, bool) {
	saved := p.pos
	if p.pos >= p.len || p.text[p.pos] == '\n' {
		return "", false
	}
	ch := p.text[p.pos]
	if ch == '\'' || ch == '"' {
		var key string
		ok := true
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, isErr := r.(yamlParseErr); isErr {
						ok = false
					} else {
						panic(r)
					}
				}
			}()
			if ch == '\'' {
				key = p.parseSingleQuoted(0, true)
			} else {
				key = p.parseDoubleQuoted(0, true)
			}
		}()
		if !ok {
			p.pos = saved
			return "", false
		}
		p.skipHorizWs()
		if p.pos < p.len && p.text[p.pos] == ':' {
			p.pos++
			return key, true
		}
		p.pos = saved
		return "", false
	}
	if isForbiddenYAMLIndicator(ch) || ch == '#' || ch == '|' || ch == '>' || isFlowDelim(ch) || p.isSeqIndicatorAt(p.pos) ||
		(ch == ':' && (p.pos+1 >= p.len || isSpaceOrTab(p.text[p.pos+1]) || p.text[p.pos+1] == '\n' || (inFlow && isFlowDelim(p.text[p.pos+1])))) {
		return "", false
	}
	for p.pos < p.len && p.text[p.pos] != '\n' {
		c := p.text[p.pos]
		if inFlow && isFlowDelim(c) {
			p.pos = saved
			return "", false
		}
		if c == '#' && p.pos > saved && isSpaceOrTab(p.text[p.pos-1]) {
			p.fail("comment inside key")
		}
		if c == ':' {
			isSep := p.pos+1 >= p.len || isSpaceOrTab(p.text[p.pos+1]) || p.text[p.pos+1] == '\n' || (inFlow && isFlowDelim(p.text[p.pos+1]))
			if isSep {
				rawKey := strings.TrimRight(p.text[saved:p.pos], " \t")
				if rawKey == "" {
					p.pos = saved
					return "", false
				}
				if rawKey == "<<" {
					p.fail("merge key unsupported")
				}
				p.pos++
				return rawKey, true
			}
		}
		p.pos++
	}
	p.pos = saved
	return "", false
}

func (p *yamlParser) parsePlainScalar(minIndent int, inFlow bool) any {
	first := p.text[p.pos]
	if isForbiddenYAMLIndicator(first) || first == '#' || first == '|' || first == '>' || first == '\'' || first == '"' || isFlowDelim(first) || p.isSeqIndicatorAt(p.pos) ||
		(first == ':' && (p.pos+1 >= p.len || isSpaceOrTab(p.text[p.pos+1]) || p.text[p.pos+1] == '\n' || (inFlow && isFlowDelim(p.text[p.pos+1])))) {
		p.fail("invalid plain scalar start")
	}
	var out strings.Builder
	for {
		segStart := p.pos
		for p.pos < p.len && p.text[p.pos] != '\n' {
			c := p.text[p.pos]
			if inFlow && isFlowDelim(c) {
				break
			}
			if c == '#' && p.pos > segStart && isSpaceOrTab(p.text[p.pos-1]) {
				p.fail("inline comment inside managed block")
			}
			if c == ':' {
				isSep := p.pos+1 >= p.len || isSpaceOrTab(p.text[p.pos+1]) || p.text[p.pos+1] == '\n' || (inFlow && isFlowDelim(p.text[p.pos+1]))
				if isSep {
					break
				}
			}
			p.pos++
		}
		out.WriteString(strings.TrimRight(p.text[segStart:p.pos], " \t"))
		if p.pos >= p.len || p.text[p.pos] != '\n' {
			break
		}
		nextLine := p.peekNextNonBlankLine()
		if nextLine.eof {
			break
		}
		if inFlow {
			nc := p.text[nextLine.contentPos]
			if isFlowDelim(nc) {
				break
			}
			if nc == ':' && (nextLine.contentPos+1 >= p.len || isSpaceOrTab(p.text[nextLine.contentPos+1]) || p.text[nextLine.contentPos+1] == '\n' || isFlowDelim(p.text[nextLine.contentPos+1])) {
				break
			}
		} else {
			if nextLine.indent < minIndent || p.isSeqIndicatorAt(nextLine.contentPos) {
				break
			}
			savedForKey := p.pos
			p.pos = nextLine.contentPos
			_, looksLikeKey := p.tryParseMappingKey(false)
			p.pos = savedForKey
			if looksLikeKey {
				break
			}
		}
		if nextLine.nlCount == 1 {
			out.WriteByte(' ')
		} else {
			out.WriteString(strings.Repeat("\n", nextLine.nlCount-1))
		}
		p.pos = nextLine.contentPos
	}
	return resolvePlainYAMLScalar(out.String())
}

func (p *yamlParser) parseBlockScalar(parentIndent int) string {
	style := p.text[p.pos]
	p.pos++
	chomp := "clip"
	explicitIndent := 0
	for i := 0; i < 2 && p.pos < p.len; i++ {
		c := p.text[p.pos]
		if (c == '-' || c == '+') && chomp == "clip" {
			if c == '-' {
				chomp = "strip"
			} else {
				chomp = "keep"
			}
			p.pos++
		} else if c >= '1' && c <= '9' && explicitIndent == 0 {
			explicitIndent = int(c - '0')
			p.pos++
		} else {
			break
		}
	}
	p.expectEndOfLine()

	blockIndent := 0
	if explicitIndent > 0 {
		blockIndent = parentIndent + explicitIndent
	}
	type blockLine struct {
		blank  bool
		spaces int
		text   string
	}
	var rawLines []blockLine
	for p.pos < p.len {
		lineStart := p.pos
		spaces := 0
		for p.pos < p.len && p.text[p.pos] == ' ' {
			spaces++
			p.pos++
		}
		if p.pos < p.len && p.text[p.pos] == '\n' {
			rawLines = append(rawLines, blockLine{blank: true, spaces: spaces})
			p.pos++
			continue
		}
		if p.pos >= p.len {
			if spaces > 0 {
				rawLines = append(rawLines, blockLine{blank: true, spaces: spaces})
			}
			break
		}
		if blockIndent == 0 {
			if spaces <= parentIndent {
				p.pos = lineStart
				break
			}
			blockIndent = spaces
		} else if spaces < blockIndent {
			p.pos = lineStart
			break
		}
		lineEnd := strings.IndexByte(p.text[p.pos:], '\n')
		endPos := p.len
		if lineEnd >= 0 {
			endPos = p.pos + lineEnd
		}
		rawLines = append(rawLines, blockLine{blank: false, spaces: spaces, text: p.text[lineStart+blockIndent : endPos]})
		if lineEnd < 0 {
			p.pos = p.len
		} else {
			p.pos = endPos + 1
		}
	}

	trailingBlanks := 0
	for len(rawLines) > 0 && rawLines[len(rawLines)-1].blank {
		rawLines = rawLines[:len(rawLines)-1]
		trailingBlanks++
	}
	if len(rawLines) == 0 {
		if chomp == "keep" {
			return strings.Repeat("\n", trailingBlanks)
		}
		return ""
	}

	var result string
	if style == '|' {
		parts := make([]string, len(rawLines))
		for i, l := range rawLines {
			if l.blank {
				if l.spaces > blockIndent {
					parts[i] = strings.Repeat(" ", l.spaces-blockIndent)
				}
			} else {
				parts[i] = l.text
			}
		}
		result = strings.Join(parts, "\n")
	} else {
		var folded strings.Builder
		for i, cur := range rawLines {
			if cur.blank {
				folded.WriteByte('\n')
				continue
			}
			curMore := strings.HasPrefix(cur.text, " ") || strings.HasPrefix(cur.text, "\t")
			if i > 0 {
				prev := rawLines[i-1]
				prevMore := !prev.blank && (strings.HasPrefix(prev.text, " ") || strings.HasPrefix(prev.text, "\t"))
				if prev.blank {
					if prevMore || curMore {
						folded.WriteByte('\n')
					}
				} else if prevMore || curMore {
					folded.WriteByte('\n')
				} else {
					folded.WriteByte(' ')
				}
			}
			folded.WriteString(cur.text)
		}
		result = folded.String()
	}

	switch chomp {
	case "strip":
		return result
	case "keep":
		return result + "\n" + strings.Repeat("\n", trailingBlanks)
	default:
		return result + "\n"
	}
}

func (p *yamlParser) parseFlowValue() any {
	p.skipFlowWs()
	if p.pos >= p.len {
		p.fail("unexpected EOF in flow value")
	}
	ch := p.text[p.pos]
	switch ch {
	case '[':
		return p.parseFlowSequence()
	case '{':
		return p.parseFlowMapping()
	case '\'':
		return p.parseSingleQuoted(0, false)
	case '"':
		return p.parseDoubleQuoted(0, false)
	}
	if isForbiddenYAMLIndicator(ch) {
		p.fail("unsupported indicator")
	}
	return p.parsePlainScalar(0, true)
}

func (p *yamlParser) parseFlowSequence() []any {
	p.pos++
	arr := []any{}
	p.skipFlowWs()
	if p.pos < p.len && p.text[p.pos] == ']' {
		p.pos++
		return arr
	}
	for p.pos < p.len {
		arr = append(arr, p.parseFlowValue())
		p.skipFlowWs()
		if p.pos >= p.len {
			p.fail("unterminated flow sequence")
		}
		if p.text[p.pos] == ',' {
			p.pos++
			p.skipFlowWs()
			if p.pos < p.len && p.text[p.pos] == ']' {
				p.pos++
				return arr
			}
			continue
		}
		if p.text[p.pos] == ']' {
			p.pos++
			return arr
		}
		p.fail("expected ',' or ']' in flow sequence")
	}
	p.fail("unterminated flow sequence")
	return nil
}

func (p *yamlParser) parseFlowMapping() map[string]any {
	p.pos++
	obj := make(map[string]any)
	p.skipFlowWs()
	if p.pos < p.len && p.text[p.pos] == '}' {
		p.pos++
		return obj
	}
	for p.pos < p.len {
		key, ok := p.tryParseMappingKey(true)
		if !ok {
			p.fail("invalid flow mapping key")
		}
		if _, dup := obj[key]; dup {
			p.fail("duplicate mapping key")
		}
		p.skipFlowWs()
		var val any
		if p.pos < p.len && (p.text[p.pos] == ',' || p.text[p.pos] == '}') {
			val = nil
		} else {
			val = p.parseFlowValue()
		}
		obj[key] = val
		p.skipFlowWs()
		if p.pos >= p.len {
			p.fail("unterminated flow mapping")
		}
		if p.text[p.pos] == ',' {
			p.pos++
			p.skipFlowWs()
			if p.pos < p.len && p.text[p.pos] == '}' {
				p.pos++
				return obj
			}
			continue
		}
		if p.text[p.pos] == '}' {
			p.pos++
			return obj
		}
		p.fail("expected ',' or '}' in flow mapping")
	}
	p.fail("unterminated flow mapping")
	return nil
}

func (p *yamlParser) parseScalarOrFlowInline(parentIndent int) any {
	ch := p.text[p.pos]
	switch ch {
	case '[':
		val := p.parseFlowSequence()
		p.expectEndOfLine()
		return val
	case '{':
		val := p.parseFlowMapping()
		p.expectEndOfLine()
		return val
	case '|', '>':
		return p.parseBlockScalar(parentIndent)
	case '\'':
		val := p.parseSingleQuoted(parentIndent+1, false)
		p.expectEndOfLine()
		return val
	case '"':
		val := p.parseDoubleQuoted(parentIndent+1, false)
		p.expectEndOfLine()
		return val
	case '#':
		p.fail("comment inside managed block")
	}
	if isForbiddenYAMLIndicator(ch) {
		p.fail("unsupported indicator")
	}
	val := p.parsePlainScalar(parentIndent+1, false)
	p.expectEndOfLine()
	return val
}

func (p *yamlParser) parseMappingValue(mapIndent int) any {
	p.skipHorizWs()
	if p.pos >= p.len {
		return nil
	}
	if p.text[p.pos] == '\n' {
		p.pos++
		return p.parseBlockNode(mapIndent+1, true, mapIndent)
	}
	return p.parseScalarOrFlowInline(mapIndent)
}

func (p *yamlParser) parseBlockMapping(mapIndent int, firstKey string) map[string]any {
	obj := make(map[string]any)
	key := firstKey
	for {
		if _, dup := obj[key]; dup {
			p.fail("duplicate mapping key")
		}
		obj[key] = p.parseMappingValue(mapIndent)
		p.skipBlankLines()
		if p.pos >= p.len {
			break
		}
		saved := p.pos
		indent := p.readLineIndent()
		if indent < mapIndent {
			p.pos = saved
			break
		}
		if indent > mapIndent {
			p.fail("unexpected indentation in block mapping")
		}
		if p.isSeqIndicatorAt(p.pos) {
			p.pos = saved
			break
		}
		nextKey, ok := p.tryParseMappingKey(false)
		if !ok {
			p.fail("expected mapping key in block mapping")
		}
		key = nextKey
	}
	return obj
}

func (p *yamlParser) parseInlineBlockNode(itemCol, seqIndent int) any {
	ch := p.text[p.pos]
	if ch == '[' || ch == '{' || ch == '|' || ch == '>' {
		return p.parseScalarOrFlowInline(seqIndent)
	}
	if p.isSeqIndicatorAt(p.pos) {
		return p.parseBlockSequence(itemCol, true)
	}
	if key, ok := p.tryParseMappingKey(false); ok {
		return p.parseBlockMapping(itemCol, key)
	}
	return p.parseScalarOrFlowInline(seqIndent)
}

func (p *yamlParser) parseBlockSequence(seqIndent int, alreadyAtDash bool) []any {
	arr := []any{}
	first := alreadyAtDash
	for {
		if !first {
			p.skipBlankLines()
			if p.pos >= p.len {
				break
			}
			saved := p.pos
			indent := p.readLineIndent()
			if indent < seqIndent {
				p.pos = saved
				break
			}
			if indent > seqIndent {
				p.fail("unexpected indentation in block sequence")
			}
			if !p.isSeqIndicatorAt(p.pos) {
				p.pos = saved
				break
			}
		}
		first = false
		p.pos++
		afterDashStart := p.pos
		for p.pos < p.len && p.text[p.pos] == ' ' {
			p.pos++
		}
		if p.pos < p.len && p.text[p.pos] == '\t' {
			p.fail("tab after sequence indicator")
		}
		itemCol := seqIndent + 1 + (p.pos - afterDashStart)
		if p.pos >= p.len {
			arr = append(arr, nil)
			break
		}
		if p.text[p.pos] == '\n' {
			p.pos++
			arr = append(arr, p.parseBlockNode(seqIndent+1, false, seqIndent+1))
		} else if p.text[p.pos] == '#' {
			p.fail("comment inside managed block")
		} else {
			arr = append(arr, p.parseInlineBlockNode(itemCol, seqIndent))
		}
	}
	return arr
}

func (p *yamlParser) parseBlockNode(minIndent int, allowIndentlessSeq bool, seqMinIndent int) any {
	p.skipBlankLines()
	if p.pos >= p.len {
		return nil
	}
	saved := p.pos
	indent := p.readLineIndent()
	if p.isSeqIndicatorAt(p.pos) {
		reqIndent := minIndent
		if allowIndentlessSeq {
			reqIndent = seqMinIndent
		}
		if indent < reqIndent {
			p.pos = saved
			return nil
		}
		return p.parseBlockSequence(indent, true)
	}
	if indent < minIndent {
		p.pos = saved
		return nil
	}
	ch := p.text[p.pos]
	if ch == '[' || ch == '{' || ch == '|' || ch == '>' {
		return p.parseScalarOrFlowInline(indent)
	}
	if key, ok := p.tryParseMappingKey(false); ok {
		return p.parseBlockMapping(indent, key)
	}
	return p.parseScalarOrFlowInline(indent)
}

func ParseYAMLBlock(source string) (val any, ok bool) {
	norm := strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	p := &yamlParser{text: norm, len: len(norm)}
	defer func() {
		if r := recover(); r != nil {
			if _, isErr := r.(yamlParseErr); isErr {
				val = nil
				ok = false
				return
			}
			panic(r)
		}
	}()
	p.skipBlankLines()
	if p.pos >= p.len {
		return nil, false
	}
	val = p.parseBlockNode(0, false, 0)
	p.skipBlankLines()
	if p.pos != p.len {
		return nil, false
	}
	return val, true
}

func DeepEqualYAML(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	switch av := a.(type) {
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case int64:
		bv, ok := b.(int64)
		return ok && av == bv
	case float64:
		bv, ok := b.(float64)
		if !ok {
			return false
		}
		if math.IsNaN(av) && math.IsNaN(bv) {
			return true
		}
		return av == bv && math.Signbit(av) == math.Signbit(bv)
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !DeepEqualYAML(av[i], bv[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			bval, exists := bv[k]
			if !exists || !DeepEqualYAML(v, bval) {
				return false
			}
		}
		return true
	default:
		return false
	}
}
