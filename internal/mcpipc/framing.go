package mcpipc

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	MaxFrameBytes  = 16 * 1024 * 1024
	MaxHeaderBytes = 16 * 1024
)

type Framer struct {
	r *bufio.Reader
}

func NewFramer(r io.Reader) *Framer {
	if br, ok := r.(*bufio.Reader); ok {
		return &Framer{r: br}
	}
	return &Framer{r: bufio.NewReaderSize(r, 64*1024)}
}

func (f *Framer) Next() (msg []byte, useContentLength bool, err error) {
	for {
		for {
			b, peekErr := f.r.Peek(1)
			if peekErr != nil {
				return nil, false, peekErr
			}
			if b[0] != '\r' && b[0] != '\n' {
				break
			}
			_, _ = f.r.ReadByte()
		}

		firstLine, lErr := readLineBounded(f.r, MaxFrameBytes, "ndjson frame exceeds size limit")
		if lErr != nil {
			return nil, false, lErr
		}
		if hasHeaderPrefix(firstLine) {
			hdrBytes, hErr := f.readHeaders(firstLine)
			if hErr != nil {
				return nil, true, hErr
			}
			cl, pErr := parseContentLength(hdrBytes)
			if pErr != nil {
				return nil, true, pErr
			}
			if cl > MaxFrameBytes {
				return nil, true, errors.New("frame exceeds size limit")
			}
			body := make([]byte, cl)
			if _, rErr := io.ReadFull(f.r, body); rErr != nil {
				return nil, true, rErr
			}
			return body, true, nil
		}

		trimmed := bytes.TrimSpace(firstLine)
		if len(trimmed) == 0 {
			continue
		}
		return trimmed, false, nil
	}
}

func readLineBounded(r *bufio.Reader, maxBytes int, tooLargeMsg string) ([]byte, error) {
	var out []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(out)+len(frag) > maxBytes {
			return nil, errors.New(tooLargeMsg)
		}
		out = append(out, frag...)
		if err == nil {
			return out, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(out) > 0 {
			return out, nil
		}
		return nil, err
	}
}

func (f *Framer) readHeaders(firstLine []byte) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write(firstLine)
	if buf.Len() > MaxHeaderBytes {
		return nil, errors.New("oversized header")
	}
	for {
		b, err := f.r.ReadByte()
		if err != nil {
			return nil, err
		}
		buf.WriteByte(b)
		if buf.Len() > MaxHeaderBytes {
			return nil, errors.New("oversized header")
		}
		raw := buf.Bytes()
		if bytes.HasSuffix(raw, []byte("\r\n\r\n")) {
			return raw[:len(raw)-4], nil
		}
		if bytes.HasSuffix(raw, []byte("\n\n")) {
			return raw[:len(raw)-2], nil
		}
	}
}

func hasHeaderPrefix(line []byte) bool {
	trimmed := bytes.TrimLeft(line, " \t")
	return hasASCIIPrefixFold(trimmed, "content-length:") || hasASCIIPrefixFold(trimmed, "content-type:")
}

func hasASCIIPrefixFold(b []byte, prefix string) bool {
	if len(b) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

func parseContentLength(headerBytes []byte) (int, error) {
	text := strings.ReplaceAll(string(headerBytes), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	found := false
	contentLen := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return 0, errors.New("malformed header")
		}
		if strings.EqualFold(strings.TrimSpace(k), "content-length") {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 {
				return 0, errors.New("invalid content-length")
			}
			contentLen = n
			found = true
		}
	}
	if !found {
		return 0, errors.New("missing content-length")
	}
	return contentLen, nil
}

func WriteFramed(w io.Writer, payload []byte, useContentLength bool) error {
	if useContentLength {
		hdr := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(payload))
		if _, err := io.WriteString(w, hdr); err != nil {
			return err
		}
		_, err := w.Write(payload)
		return err
	}
	if _, err := w.Write(payload); err != nil {
		return err
	}
	_, err := w.Write([]byte{'\n'})
	return err
}

type MsgMeta struct {
	Method     string
	IDRaw      json.RawMessage
	IDKey      string
	HasID      bool
	IsResponse bool
	IsObject   bool
}

func InspectMessage(raw []byte) MsgMeta {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return MsgMeta{}
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return MsgMeta{}
	}
	meta := MsgMeta{IsObject: true}
	if idRaw, ok := obj["id"]; ok && len(bytes.TrimSpace(idRaw)) > 0 {
		meta.HasID = true
		meta.IDRaw = bytes.TrimSpace(idRaw)
		meta.IDKey = CanonicalIDKey(meta.IDRaw)
	}
	if methodRaw, ok := obj["method"]; ok {
		var m string
		if json.Unmarshal(methodRaw, &m) == nil {
			meta.Method = m
		}
	}
	_, hasResult := obj["result"]
	_, hasError := obj["error"]
	if meta.HasID && meta.Method == "" && (hasResult || hasError) {
		meta.IsResponse = true
	}
	return meta
}

func CanonicalIDKey(idRaw json.RawMessage) string {
	trimmed := bytes.TrimSpace(idRaw)
	if len(trimmed) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return "s:" + s
	}
	return "r:" + string(trimmed)
}
