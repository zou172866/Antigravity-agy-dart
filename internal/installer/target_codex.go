package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	agydart "agy-dart"
	"agy-dart/internal/pathutil"
)

const (
	managedBlockStart = "# >>> agy-dart >>>"
	managedBlockEnd   = "# <<< agy-dart <<<"
)

type codexTarget struct{}

func (codexTarget) Name() TargetName { return TargetCodex }

func (codexTarget) Detect(l Layout) bool {
	_, err := os.Stat(filepath.Join(string(l.Home), ".codex"))
	return err == nil
}

type tomlScanResult struct {
	HasClosedMcpServers bool
	ClosedReason        string
	HasUnmanagedAgyDart bool
}

func parseTOMLKeySegments(rawKey string) []string {
	var segs []string
	i := 0
	n := len(rawKey)
	for i < n {
		for i < n && (rawKey[i] == ' ' || rawKey[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		ch := rawKey[i]
		if ch == '"' || ch == '\'' {
			quote := ch
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				c := rawKey[i]
				i++
				if quote == '"' && c == '\\' && i < n {
					sb.WriteByte(rawKey[i])
					i++
					continue
				}
				if c == quote {
					closed = true
					break
				}
				sb.WriteByte(c)
			}
			if !closed {
				return nil
			}
			segs = append(segs, sb.String())
		} else {
			start := i
			for i < n && isTOMLBareKeyChar(rawKey[i]) {
				i++
			}
			if i == start {
				return nil
			}
			segs = append(segs, rawKey[start:i])
		}
		for i < n && (rawKey[i] == ' ' || rawKey[i] == '\t') {
			i++
		}
		if i < n {
			if rawKey[i] != '.' {
				return nil
			}
			i++
		}
	}
	if len(segs) == 0 {
		return nil
	}
	return segs
}

func isTOMLBareKeyChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '_' || c == '-'
}

func ScanTOMLMcpServersConflicts(text string) tomlScanResult {
	var res tomlScanResult
	var currentTable []string
	multilineQuote := ""
	braceDepth := 0
	bracketDepth := 0

	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for _, rawLine := range lines {
		n := len(rawLine)

		advanceValueState := func(startIdx int) {
			idx := startIdx
			for idx < n {
				ch := rawLine[idx]
				if multilineQuote != "" {
					if multilineQuote == `"""` && ch == '\\' && idx+1 < n {
						idx += 2
						continue
					}
					if strings.HasPrefix(rawLine[idx:], multilineQuote) {
						multilineQuote = ""
						idx += 3
						continue
					}
					idx++
					continue
				}
				if ch == '#' {
					break
				}
				if strings.HasPrefix(rawLine[idx:], `"""`) || strings.HasPrefix(rawLine[idx:], `'''`) {
					multilineQuote = rawLine[idx : idx+3]
					idx += 3
					continue
				}
				if ch == '"' || ch == '\'' {
					q := ch
					idx++
					for idx < n {
						c := rawLine[idx]
						idx++
						if q == '"' && c == '\\' && idx < n {
							idx++
							continue
						}
						if c == q {
							break
						}
					}
					continue
				}
				switch ch {
				case '{':
					braceDepth++
				case '}':
					if braceDepth > 0 {
						braceDepth--
					}
				case '[':
					bracketDepth++
				case ']':
					if bracketDepth > 0 {
						bracketDepth--
					}
				}
				idx++
			}
		}

		if multilineQuote != "" || braceDepth > 0 || bracketDepth > 0 {
			advanceValueState(0)
			continue
		}

		i := 0
		for i < n && (rawLine[i] == ' ' || rawLine[i] == '\t') {
			i++
		}
		if i >= n || rawLine[i] == '#' {
			continue
		}

		if rawLine[i] == '[' {
			isArrayTable := i+1 < n && rawLine[i+1] == '['
			startInner := i + 1
			if isArrayTable {
				startInner = i + 2
			}
			endIdx := -1
			var inQuote byte
			for j := startInner; j < n; j++ {
				c := rawLine[j]
				if inQuote != 0 {
					if inQuote == '"' && c == '\\' && j+1 < n {
						j++
						continue
					}
					if c == inQuote {
						inQuote = 0
					}
					continue
				}
				if c == '"' || c == '\'' {
					inQuote = c
					continue
				}
				if c == '#' {
					break
				}
				if c == ']' {
					if isArrayTable {
						if j+1 < n && rawLine[j+1] == ']' {
							endIdx = j
							break
						}
					} else {
						endIdx = j
						break
					}
				}
			}
			if endIdx < 0 {
				continue
			}
			segs := parseTOMLKeySegments(rawLine[startInner:endIdx])
			if segs == nil {
				continue
			}
			currentTable = segs
			if isArrayTable && len(segs) == 1 && segs[0] == "mcp_servers" {
				res.HasClosedMcpServers = true
				res.ClosedReason = "array of tables '[[mcp_servers]]'"
			}
			if segs[0] == "mcp_servers" && len(segs) >= 2 && (segs[1] == "agy_dart_fast" || segs[1] == "agy_dart_context") {
				res.HasUnmanagedAgyDart = true
			}
			continue
		}

		eqIdx := -1
		var inQuote byte
		for j := i; j < n; j++ {
			c := rawLine[j]
			if inQuote != 0 {
				if inQuote == '"' && c == '\\' && j+1 < n {
					j++
					continue
				}
				if c == inQuote {
					inQuote = 0
				}
				continue
			}
			if c == '"' || c == '\'' {
				inQuote = c
				continue
			}
			if c == '#' {
				break
			}
			if c == '=' {
				eqIdx = j
				break
			}
		}
		if eqIdx < 0 {
			continue
		}

		lhsSegs := parseTOMLKeySegments(rawLine[i:eqIdx])
		if lhsSegs != nil {
			fullPath := make([]string, 0, len(currentTable)+len(lhsSegs))
			fullPath = append(fullPath, currentTable...)
			fullPath = append(fullPath, lhsSegs...)
			if len(fullPath) == 1 && fullPath[0] == "mcp_servers" {
				res.HasClosedMcpServers = true
				rhsTrimmed := strings.TrimSpace(rawLine[eqIdx+1:])
				if strings.HasPrefix(rhsTrimmed, "{") {
					res.ClosedReason = "closed inline table 'mcp_servers = { ... }'"
				} else {
					res.ClosedReason = "top-level non-table assignment 'mcp_servers = ...'"
				}
			} else if fullPath[0] == "mcp_servers" && len(fullPath) >= 2 && (fullPath[1] == "agy_dart_fast" || fullPath[1] == "agy_dart_context") {
				res.HasUnmanagedAgyDart = true
			}
		}
		advanceValueState(eqIdx + 1)
	}

	return res
}

func checkCodexUnmanaged(text string, allowClosedMcpServers bool) error {
	if strings.Contains(text, managedBlockStart) || strings.Contains(text, managedBlockEnd) {
		return errors.New("conflicting agy-dart TOML block")
	}
	scan := ScanTOMLMcpServersConflicts(text)
	if scan.HasUnmanagedAgyDart {
		return errors.New("conflicting agy-dart TOML block")
	}
	if !allowClosedMcpServers && scan.HasClosedMcpServers {
		return fmt.Errorf(
			"cannot install agy-dart into Codex config.toml: found %s; TOML forbids appending [mcp_servers.agy_dart_*] tables after an inline or non-table 'mcp_servers' definition",
			scan.ClosedReason,
		)
	}
	return nil
}

func codexBlockBody(binStr string) string {
	return codexServers(binStr, []string{"mcp", "fast"}, []string{"mcp", "context"})
}

func codexServers(binStr string, fast, ctx []string) string {
	cmdBytes, _ := json.Marshal(binStr)
	fastArgs, _ := json.Marshal(fast)
	ctxArgs, _ := json.Marshal(ctx)
	return strings.Join([]string{
		"[mcp_servers.agy_dart_fast]",
		"command = " + string(cmdBytes),
		"args = " + string(fastArgs),
		"[mcp_servers.agy_dart_context]",
		"command = " + string(cmdBytes),
		"args = " + string(ctxArgs),
	}, "\n")
}

func removeCodexBlock(raw []byte, undo *BlockUndo, allowClosedMcpServers bool) ([]byte, error) {
	s := string(raw)
	startIdx := strings.Index(s, managedBlockStart)
	if startIdx < 0 {
		if err := checkCodexUnmanaged(s, allowClosedMcpServers); err != nil {
			return nil, err
		}
		return raw, nil
	}
	if _, found, err := extractBlockBody(raw, managedBlockStart, managedBlockEnd); err != nil || !found {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("conflicting agy-dart TOML block")
	}

	endIdx := strings.Index(s[startIdx:], managedBlockEnd) + startIdx
	after := endIdx + len(managedBlockEnd)
	if strings.HasPrefix(s[after:], "\r\n") {
		after += 2
	} else if after < len(s) && s[after] == '\n' {
		after++
	}

	prefix := s[:startIdx]
	tail := s[after:]
	if undo != nil && undo.AddedNewline && tail == "" {
		prefix = strings.TrimSuffix(prefix, "\r\n")
		prefix = strings.TrimSuffix(prefix, "\n")
	}
	rest := prefix + tail
	if err := checkCodexUnmanaged(rest, allowClosedMcpServers); err != nil {
		return nil, err
	}
	return []byte(rest), nil
}

func (codexTarget) Precondition(l Layout, _ Options, readFile func(pathutil.Abs) ([]byte, error)) error {
	if readFile == nil {
		readFile = readFileSafe
	}
	p := pathutil.Abs(filepath.Join(string(l.Home), ".codex", "config.toml"))
	raw, err := readFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	_, err = removeCodexBlock(raw, nil, false)
	return err
}

func (codexTarget) Desired(l Layout, o Options) []Artifact {
	binPath := pathutil.Abs(claudeRuntimeBin(l))
	artifacts, mcpBinStr, alternate := mcpBinaries(binPath, o)
	body := codexBlockBody(mcpBinStr)
	configTOML := pathutil.Abs(filepath.Join(string(l.Home), ".codex", "config.toml"))

	artifacts = append(artifacts,
		Block{
			Path:   configTOML,
			Open:   managedBlockStart,
			Close:  managedBlockEnd,
			Body:   body,
			Anchor: BlockAnchorAppend,
			Precondition: func(fileBytes []byte) error {
				_, err := removeCodexBlock(fileBytes, nil, false)
				return err
			},
			Verify: func(gotBody []byte) (bool, error) {
				normGot := strings.TrimRight(strings.ReplaceAll(string(gotBody), "\r\n", "\n"), "\n")
				if normGot != body && normGot != codexBlockBody(alternate) {
					return false, errors.New("conflicting agy-dart TOML block")
				}
				return normGot == body, nil
			},
			Remove: func(fileBytes []byte, undo *BlockUndo) ([]byte, error) {
				return removeCodexBlock(fileBytes, undo, true)
			},
		},
		Tree{
			Dst:       pathutil.Abs(filepath.Join(string(l.Home), ".codex", "skills", "agy-dart")),
			Src:       agydart.Bundle(),
			SrcPrefix: "skills/agy-dart",
		},
	)
	return artifacts
}
