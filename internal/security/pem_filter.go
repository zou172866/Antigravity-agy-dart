package security

import (
	"agy-dart/internal/lazyre"
	"bytes"
)

const (
	pemBeginPrefix   = "-----BEGIN "
	pemMaxBeginLen   = len(pemBeginPrefix) + 41 + len("PRIVATE KEY BLOCK-----")
	pemRedactedLabel = "[REDACTED:PRIVATE_KEY]"
)

var pemOpeningRE = lazyre.New(`-----BEGIN ((?:[A-Z0-9 -]{1,40} )?PRIVATE KEY(?: BLOCK)?)-----`)

type PEMStreamFilter struct {
	closing    string
	carry      string
	redactions int
}

func NewPEMStreamFilter() *PEMStreamFilter {
	return &PEMStreamFilter{}
}

func (f *PEMStreamFilter) Write(p []byte) []byte {
	return f.push(string(p), false)
}

func (f *PEMStreamFilter) Flush() []byte {
	return f.push("", true)
}

func (f *PEMStreamFilter) RedactedCount() int {
	return f.redactions
}

func delimiterOverlap(text string, offset int, delimiter string) int {
	limit := len(text) - offset
	if len(delimiter)-1 < limit {
		limit = len(delimiter) - 1
	}
	for l := limit; l > 0; l-- {
		if len(text) >= l && text[len(text)-l:] == delimiter[:l] {
			return l
		}
	}
	return 0
}

func (f *PEMStreamFilter) push(chunk string, final bool) []byte {
	input := f.carry + chunk
	f.carry = ""
	var out bytes.Buffer
	offset := 0
	for offset < len(input) {
		if f.closing != "" {
			relEnd := bytes.Index([]byte(input[offset:]), []byte(f.closing))
			if relEnd < 0 {
				if !final {
					ov := delimiterOverlap(input, offset, f.closing)
					f.carry = f.closing[:ov]
				}
				break
			}
			offset += relEnd + len(f.closing)
			f.closing = ""
			continue
		}
		loc := pemOpeningRE.FindStringSubmatchIndex(input[offset:])
		if loc != nil {
			start := offset + loc[0]
			end := offset + loc[1]
			label := input[offset+loc[2] : offset+loc[3]]
			out.WriteString(input[offset:start])
			out.WriteString(pemRedactedLabel)
			f.closing = "-----END " + label + "-----"
			f.redactions++
			offset = end
			continue
		}
		if !final {
			tail := offset
			if candStart := len(input) - pemMaxBeginLen + 1; candStart > tail {
				tail = candStart
			}
			if idx := bytes.Index([]byte(input[tail:]), []byte(pemBeginPrefix)); idx >= 0 {
				f.carry = input[tail+idx:]
			} else {
				ov := delimiterOverlap(input, offset, pemBeginPrefix)
				f.carry = pemBeginPrefix[:ov]
			}
		}
		out.WriteString(input[offset : len(input)-len(f.carry)])
		break
	}
	return out.Bytes()
}
