package installer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// Mask JSONC trivia in a same-length copy. Decoder offsets then refer to
// original bytes, including comments, large integer IDs and string escapes.
func openCodeJSON(raw []byte) ([]byte, error) {
	b := bytes.Clone(raw)
	inString := false
	last := -1
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inString {
			if c == '\\' {
				i++
			} else if c == '"' {
				inString = false
			}
			continue
		}
		switch c {
		case ' ', '\t', '\r', '\n':
			continue
		case '"':
			inString = true
		case '/':
			if i+1 == len(b) {
				break
			}
			end := len(b)
			switch b[i+1] {
			case '/':
				if n := bytes.IndexAny(b[i+2:], "\r\n"); n >= 0 {
					end = i + 2 + n
				}
			case '*':
				n := bytes.Index(b[i+2:], []byte("*/"))
				if n < 0 {
					return nil, errors.New("unterminated OpenCode comment")
				}
				end = i + 4 + n
			default:
				return nil, errors.New("invalid OpenCode comment")
			}
			for ; i < end; i++ {
				b[i] = ' '
			}
			i--
			continue
		case '}', ']':
			if last >= 0 && b[last] == ',' {
				b[last] = ' '
			}
		}
		last = i
	}
	if !json.Valid(b) {
		return nil, errors.New("invalid OpenCode JSONC")
	}
	return b, nil
}

// Edit a single property, descending through mcp.servers. Store only the
// location of the first missing/null parent so uninstall can restore it.
func editServer(raw []byte, path []string, undo *BlockUndo, remove bool, edit func([]byte) ([]byte, error)) ([]byte, error) {
	b, err := openCodeJSON(raw)
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("expected OpenCode configuration object")
	}
	open := int(d.InputOffset())
	var keyStart, start, end, comma int
	count := 0
	for d.More() {
		pos := int(d.InputOffset())
		name, err := d.Token()
		if err != nil {
			return nil, err
		}
		var val json.RawMessage
		if err = d.Decode(&val); err != nil {
			return nil, err
		}
		count++
		if !remove && path[0] == "servers" && (name == "agy_dart_fast" || name == "agy_dart_context") {
			return nil, fmt.Errorf("existing OpenCode V1 server %q conflicts with V2 registration", name)
		}
		if name != path[0] {
			continue
		}
		if end != 0 {
			return nil, fmt.Errorf("duplicate OpenCode key %q", name)
		}
		keyStart = pos + bytes.IndexByte(b[pos:], '"')
		if count > 1 {
			comma = pos + bytes.IndexByte(b[pos:keyStart], ',')
		}
		end = int(d.InputOffset())
		start = end - len(val)
	}
	if remove && end == 0 {
		return raw, nil
	}
	var replacement []byte
	if len(path) == 1 {
		replacement, err = edit(b[start:end])
		if err == nil && bytes.Equal(replacement, b[start:end]) {
			return raw, nil
		}
	} else {
		child := raw[start:end]
		if end == 0 || bytes.Equal(child, []byte("null")) {
			if remove {
				return raw, nil
			}
			if undo.Replaced == "" {
				undo.Replaced = path[0]
				if end != 0 {
					undo.Replaced += ":null"
				}
			}
			child = []byte("{}")
		}
		replacement, err = editServer(child, path[1:], undo, remove, edit)
		if remove && bytes.Equal(bytes.TrimSpace(replacement), []byte("{}")) {
			switch undo.Replaced {
			case path[0]:
				replacement = nil
			case path[0] + ":null":
				replacement = []byte("null")
			case "mcp", "mcp:null":
				if path[0] == "servers" {
					replacement = nil
				}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if end == 0 {
		start, end = open, open
		field, _ := json.Marshal(path[0])
		replacement = append(append(field, ':'), replacement...)
		if count != 0 {
			replacement = append(replacement, ',')
		}
	} else if len(replacement) == 0 {
		start = keyStart
		// Prefer the following comma so that a prepended entry round-trips
		// byte-for-byte. Keep comments around an entry moved by a user.
		if next := bytes.IndexAny(b[end:], ",}"); next >= 0 && b[end+next] == ',' {
			replacement = raw[end : end+next]
			end += next + 1
		} else if comma >= open {
			replacement = raw[comma+1 : start]
			start = comma
		} else if i := bytes.IndexByte(raw[end:], ','); i >= 0 && len(bytes.TrimSpace(raw[end:end+i])) == 0 {
			// A trailing comma was masked for the decoder.
			end += i + 1
		}
	}
	out := append(bytes.Clone(raw[:start]), replacement...)
	out = append(out, raw[end:]...)
	if _, err = openCodeJSON(out); err != nil {
		return nil, err
	}
	return out, nil
}
