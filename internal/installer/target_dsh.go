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

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
)

var (
	dshProfileNameRE  = lazyre.New(`^[A-Za-z0-9_-](?:[A-Za-z0-9._-]*[A-Za-z0-9_-])?$`)
	dshUnmanagedIDRE  = lazyre.New(`(?m)^\s*-\s*id:\s*['"]?(?:mcp-agy-dart-(?:fast|context)|agy-dart-native)['"]?\s*$`)
	dshUnmanagedSrvRE = lazyre.New(`(?m)^\s*serverName:\s*['"]?agy_dart_(?:fast|context)['"]?\s*$`)
	yamlIntDecRE      = lazyre.New(`^[-+]?[0-9]+$`)
	yamlIntOctRE      = lazyre.New(`^0o[0-7]+$`)
	yamlIntHexRE      = lazyre.New(`^0x[0-9a-fA-F]+$`)
	yamlFloatRE       = lazyre.New(`^[-+]?(?:\.[0-9]+|[0-9]+(?:\.[0-9]*)?)(?:[eE][-+]?[0-9]+)?$`)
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

func isForbiddenYAMLIndicator(ch byte) bool {
	switch ch {
	case '&', '*', '!', '@', '`', '%', '?':
		return true
	}
	return false
}

func isForbiddenYAMLToken(tk *token.Token) bool {
	switch tk.Type {
	case token.CommentType,
		token.AnchorType,
		token.AliasType,
		token.TagType,
		token.DirectiveType,
		token.DocumentHeaderType,
		token.DocumentEndType,
		token.MappingKeyType,
		token.MergeKeyType,
		token.InvalidType:
		return true
	}
	return false
}

func hasLeadingTab(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			continue
		case '\t':
			return true
		default:
			return false
		}
	}
	return false
}

func resolvePlainYAMLScalar(raw string) any {
	switch raw {
	case "", "null", "Null", "NULL", "~":
		return nil
	case "true", "True", "TRUE":
		return true
	case "false", "False", "FALSE":
		return false
	case ".inf", ".Inf", ".INF", "+.inf", "+.Inf", "+.INF":
		return math.Inf(1)
	case "-.inf", "-.Inf", "-.INF":
		return math.Inf(-1)
	case ".nan", ".NaN", ".NAN":
		return math.NaN()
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
	return raw
}

func blockScalarParentIndent(tk *token.Token) int {
	if tk.Prev != nil && tk.Prev.Position != nil && tk.Prev.Position.Line == tk.Position.Line {
		if tk.Prev.Type == token.SequenceEntryType {
			return tk.Prev.Position.Column - 1
		}
		if tk.Prev.Type == token.MappingValueType && tk.Prev.Prev != nil && tk.Prev.Prev.Position != nil {
			return tk.Prev.Prev.Position.Column - 1
		}
	}
	return tk.Position.Column - 1
}

func hasForbiddenYAMLTabs(lines []string, tokens token.Tokens) bool {
	var inBlockScalar []bool
	for _, tk := range tokens {
		if tk.Position == nil || tk.Position.Line < 1 || tk.Position.Line > len(lines) {
			continue
		}
		if tk.Type == token.SequenceEntryType {
			runes := []rune(lines[tk.Position.Line-1])
			if tk.Position.Column <= len(runes) && hasLeadingTab(string(runes[tk.Position.Column:])) {
				return true
			}
		}
		if tk.Type == token.LiteralType || tk.Type == token.FoldedType {
			if inBlockScalar == nil {
				inBlockScalar = make([]bool, len(lines))
			}
			parentIndent := blockScalarParentIndent(tk)
			blockIndent := 0
			for i := 1; i < len(tk.Value); i++ {
				if tk.Value[i] >= '1' && tk.Value[i] <= '9' {
					blockIndent = parentIndent + int(tk.Value[i]-'0')
					break
				}
			}
			for l := tk.Position.Line; l < len(lines); l++ {
				line := lines[l]
				spaces := 0
				for spaces < len(line) && line[spaces] == ' ' {
					spaces++
				}
				if spaces == len(line) {
					continue
				}
				if blockIndent == 0 {
					if spaces <= parentIndent {
						break
					}
					blockIndent = spaces
				} else if spaces < blockIndent {
					break
				}
				inBlockScalar[l] = true
			}
		}
	}
	for i, line := range lines {
		if (inBlockScalar == nil || !inBlockScalar[i]) && hasLeadingTab(line) {
			return true
		}
	}
	return false
}

func yamlKeyString(k ast.MapKeyNode) (string, bool) {
	switch kn := k.(type) {
	case *ast.StringNode:
		if kn.Token != nil && kn.Token.Type == token.StringType && len(kn.Value) > 0 && isForbiddenYAMLIndicator(kn.Value[0]) {
			return "", false
		}
		return kn.Value, true
	case *ast.NullNode, *ast.BoolNode, *ast.IntegerNode, *ast.FloatNode, *ast.InfinityNode, *ast.NanNode:
		if tk := kn.GetToken(); tk != nil && tk.Type != token.ImplicitNullType {
			return tk.Value, true
		}
		return "", false
	default:
		return "", false
	}
}

func yamlMappingToMap(values []*ast.MappingValueNode) (map[string]any, bool) {
	obj := make(map[string]any, len(values))
	for _, mv := range values {
		key, ok := yamlKeyString(mv.Key)
		if !ok {
			return nil, false
		}
		if _, dup := obj[key]; dup {
			return nil, false
		}
		val, ok := yamlNodeToValue(mv.Value)
		if !ok {
			return nil, false
		}
		obj[key] = val
	}
	return obj, true
}

func yamlNodeToValue(node ast.Node) (any, bool) {
	if node == nil {
		return nil, true
	}
	switch n := node.(type) {
	case *ast.NullNode:
		return nil, true
	case *ast.BoolNode, *ast.IntegerNode, *ast.FloatNode, *ast.InfinityNode, *ast.NanNode:
		tk := n.GetToken()
		if tk == nil {
			return nil, false
		}
		return resolvePlainYAMLScalar(tk.Value), true
	case *ast.StringNode:
		if n.Token != nil && n.Token.Type == token.StringType {
			if len(n.Value) > 0 && isForbiddenYAMLIndicator(n.Value[0]) {
				return nil, false
			}
			return resolvePlainYAMLScalar(n.Value), true
		}
		return n.Value, true
	case *ast.LiteralNode:
		if n.Value == nil {
			return "", true
		}
		return n.Value.Value, true
	case *ast.SequenceNode:
		arr := make([]any, 0, len(n.Values))
		for _, item := range n.Values {
			v, ok := yamlNodeToValue(item)
			if !ok {
				return nil, false
			}
			arr = append(arr, v)
		}
		return arr, true
	case *ast.MappingNode:
		return yamlMappingToMap(n.Values)
	case *ast.MappingValueNode:
		return yamlMappingToMap([]*ast.MappingValueNode{n})
	default:
		return nil, false
	}
}

func ParseYAMLBlock(source string) (any, bool) {
	norm := strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	tokens := lexer.Tokenize(norm)
	if len(tokens) == 0 {
		return nil, false
	}
	lines := strings.Split(norm, "\n")
	for _, tk := range tokens {
		if isForbiddenYAMLToken(tk) {
			return nil, false
		}
	}
	if hasForbiddenYAMLTabs(lines, tokens) {
		return nil, false
	}
	file, err := parser.Parse(tokens, 0)
	if err != nil || file == nil || len(file.Docs) != 1 {
		return nil, false
	}
	doc := file.Docs[0]
	if doc == nil || doc.Start != nil || doc.End != nil || doc.Body == nil {
		return nil, false
	}
	return yamlNodeToValue(doc.Body)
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
