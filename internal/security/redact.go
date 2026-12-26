package security

import (
	"agy-dart/internal/lazyre"
	"strings"
)

type secretRule struct {
	kind       string
	hint       uint32
	mayMatch   func(string) bool
	re         *lazyre.Regexp
	matchGroup int
	replace    func(match string, sub []string, fullText string, matchEnd int) string
}

const (
	hintPEM uint32 = 1 << iota
	hintAnthropicKey
	hintOpenAIKey
	hintStripeKey
	hintGitHubToken
	hintGoogleAPIKey
	hintAWSAccessKey
	hintSlackToken
	hintHFToken
	hintNPMToken
	hintPyPIToken
	hintBearerToken
	hintJWT
	hintDBURLPassword
	hintURLPassword
	hintEnvSecret
)

func containsASCIIFold(s, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := lowerNeedle[0]
	firstUpper := first
	if first >= 'a' && first <= 'z' {
		firstUpper = first - 32
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != first && c != firstUpper {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			sc := s[i+j]
			if sc >= 'A' && sc <= 'Z' {
				sc += 32
			}
			if sc != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func equalASCIIFold(s, lowerNeedle string) bool {
	if len(s) != len(lowerNeedle) {
		return false
	}
	for i := 0; i < len(lowerNeedle); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		if c != lowerNeedle[i] {
			return false
		}
	}
	return true
}

func hasStemBefore(s string, idx int, lowerStems []string) bool {
	end := idx
	if end > 0 && (s[end-1] == '_' || s[end-1] == '-') {
		end--
	}
	for _, stem := range lowerStems {
		if end >= len(stem) && equalASCIIFold(s[end-len(stem):end], stem) {
			return true
		}
	}
	return false
}

func hasStemBeforeASCIIFold(s, lowerSuffix string, lowerStems []string) bool {
	n := len(lowerSuffix)
	if n == 0 || len(s) < n {
		return false
	}
	first := lowerSuffix[0]
	firstUpper := first
	if first >= 'a' && first <= 'z' {
		firstUpper = first - 32
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != first && c != firstUpper {
			continue
		}
		if !equalASCIIFold(s[i:i+n], lowerSuffix) {
			continue
		}
		if hasStemBefore(s, i, lowerStems) {
			return true
		}
	}
	return false
}

func scanSecretHints(s string) uint32 {
	n := len(s)
	if n == 0 {
		return 0
	}
	var mask uint32
	var hasSchemeSep, hasAt, hasEnvSep, hasEnvStem bool
	for i := 0; i < n; i++ {
		switch s[i] {
		case '-':
			if mask&hintPEM == 0 && i+10 < n && s[i+1] == '-' && s[i+2] == '-' && s[i+3] == '-' && s[i+4] == '-' &&
				s[i+5] == 'B' && s[i+6] == 'E' && s[i+7] == 'G' && s[i+8] == 'I' && s[i+9] == 'N' && s[i+10] == ' ' {
				mask |= hintPEM
			}
		case 's':
			if i+2 < n && s[i+1] == 'k' && s[i+2] == '-' {
				mask |= hintOpenAIKey
				if i+6 < n && s[i+3] == 'a' && s[i+4] == 'n' && s[i+5] == 't' && s[i+6] == '-' {
					mask |= hintAnthropicKey
				}
			}
			if !hasEnvStem && i+5 < n && (s[i+1]|0x20) == 'e' && (s[i+2]|0x20) == 'c' &&
				(s[i+3]|0x20) == 'r' && (s[i+4]|0x20) == 'e' && (s[i+5]|0x20) == 't' &&
				hasStemBefore(s, i, envSecretSecretStems) {
				hasEnvStem = true
			}
		case 'S':
			if !hasEnvStem && i+5 < n && (s[i+1]|0x20) == 'e' && (s[i+2]|0x20) == 'c' &&
				(s[i+3]|0x20) == 'r' && (s[i+4]|0x20) == 'e' && (s[i+5]|0x20) == 't' &&
				hasStemBefore(s, i, envSecretSecretStems) {
				hasEnvStem = true
			}
		case '_':
			if mask&hintStripeKey == 0 && i+5 < n && s[i+1] == 'l' && s[i+2] == 'i' && s[i+3] == 'v' && s[i+4] == 'e' && s[i+5] == '_' {
				mask |= hintStripeKey
			}
		case 'g':
			if mask&hintGitHubToken == 0 {
				if i+3 < n && s[i+1] == 'h' && s[i+3] == '_' {
					switch s[i+2] {
					case 'p', 'o', 'u', 's', 'r':
						mask |= hintGitHubToken
					}
				} else if i+10 < n && s[i+1] == 'i' && s[i+2] == 't' && s[i+3] == 'h' && s[i+4] == 'u' && s[i+5] == 'b' &&
					s[i+6] == '_' && s[i+7] == 'p' && s[i+8] == 'a' && s[i+9] == 't' && s[i+10] == '_' {
					mask |= hintGitHubToken
				}
			}
		case 'A':
			if i+3 < n {
				if s[i+1] == 'I' && s[i+2] == 'z' && s[i+3] == 'a' {
					mask |= hintGoogleAPIKey
				} else if s[i+2] == 'I' && s[i+3] == 'A' && (s[i+1] == 'K' || s[i+1] == 'S') {
					mask |= hintAWSAccessKey
				}
			}
		case 'x':
			if mask&hintSlackToken == 0 && i+2 < n && s[i+1] == 'o' && s[i+2] == 'x' {
				mask |= hintSlackToken
			}
		case 'h':
			if mask&hintHFToken == 0 && i+2 < n && s[i+1] == 'f' && s[i+2] == '_' {
				mask |= hintHFToken
			}
		case 'n':
			if mask&hintNPMToken == 0 && i+3 < n && s[i+1] == 'p' && s[i+2] == 'm' && s[i+3] == '_' {
				mask |= hintNPMToken
			}
		case 'p':
			if mask&hintPyPIToken == 0 && i+4 < n && s[i+1] == 'y' && s[i+2] == 'p' && s[i+3] == 'i' && s[i+4] == '-' {
				mask |= hintPyPIToken
			}
			if !hasEnvStem && i+3 < n && (s[i+1]|0x20) == 'a' && (s[i+2]|0x20) == 's' && (s[i+3]|0x20) == 's' &&
				hasStemBefore(s, i, envSecretPassStems) {
				hasEnvStem = true
			}
		case 'P':
			if !hasEnvStem && i+3 < n && (s[i+1]|0x20) == 'a' && (s[i+2]|0x20) == 's' && (s[i+3]|0x20) == 's' &&
				hasStemBefore(s, i, envSecretPassStems) {
				hasEnvStem = true
			}
		case 'b', 'B':
			if mask&hintBearerToken == 0 && i+5 < n && (s[i+1]|0x20) == 'e' && (s[i+2]|0x20) == 'a' &&
				(s[i+3]|0x20) == 'r' && (s[i+4]|0x20) == 'e' && (s[i+5]|0x20) == 'r' {
				mask |= hintBearerToken
			}
		case 'e':
			if mask&hintJWT == 0 && i+2 < n && s[i+1] == 'y' && s[i+2] == 'J' {
				mask |= hintJWT
			}
		case 'k', 'K':
			if !hasEnvStem && i+2 < n && (s[i+1]|0x20) == 'e' && (s[i+2]|0x20) == 'y' &&
				hasStemBefore(s, i, envSecretKeyStems) {
				hasEnvStem = true
			}
		case 't', 'T':
			if !hasEnvStem && i+4 < n && (s[i+1]|0x20) == 'o' && (s[i+2]|0x20) == 'k' &&
				(s[i+3]|0x20) == 'e' && (s[i+4]|0x20) == 'n' &&
				hasStemBefore(s, i, envSecretTokenStems) {
				hasEnvStem = true
			}
		case ':':
			hasEnvSep = true
			if !hasSchemeSep && i+2 < n && s[i+1] == '/' && s[i+2] == '/' {
				hasSchemeSep = true
			}
		case '=':
			hasEnvSep = true
		case '@':
			hasAt = true
		}
	}
	if hasSchemeSep && hasAt {
		mask |= hintDBURLPassword | hintURLPassword
	}
	if hasEnvSep && hasEnvStem {
		mask |= hintEnvSecret
	}
	return mask
}

var (
	envSecretKeyStems    = []string{"api", "secret", "access", "auth", "private", "encryption", "master"}
	envSecretTokenStems  = []string{"auth", "access", "refresh", "session", "bearer", "api", "secret"}
	envSecretSecretStems = []string{"client", "api", "signing", "jwt", "webhook", "session", "cookie", "app", "token"}
	envSecretPassStems   = []string{"db", "database", "redis", "mysql", "postgres", "postgresql", "mongo", "mongodb", "smtp", "admin", "root", "auth", "app", "master"}
)

func hasEnvSecretHint(s string) bool {
	if !strings.ContainsAny(s, ":=") {
		return false
	}
	return hasStemBeforeASCIIFold(s, "key", envSecretKeyStems) ||
		hasStemBeforeASCIIFold(s, "token", envSecretTokenStems) ||
		hasStemBeforeASCIIFold(s, "secret", envSecretSecretStems) ||
		hasStemBeforeASCIIFold(s, "pass", envSecretPassStems)
}

var (
	pemBeginRE           = lazyre.New(`-----BEGIN ((?:[A-Z0-9 -]{1,40} )?PRIVATE KEY(?: BLOCK)?)-----`)
	pemArmorHeaderRE     = lazyre.New(`(?i)^[ \t]*(?:Proc-Type|DEK-Info|Version|Comment|MessageID|Hash|Charset):[ \t]*[^\r\n]*$`)
	pemBase64LineRE      = lazyre.New(`^[ \t]*[A-Za-z0-9+/=_-]+[ \t]*$`)
	pemTruncatedBase64RE = lazyre.New(`(?i)^([ \t]*[A-Za-z0-9+/=]{16,})(?:\.\.\.|…|[ \t]*\[trunc)`)
	pemPartialEndRE      = lazyre.New(`^[ \t]*-{1,5}END(?:[ A-Z0-9-]{0,64})?[ \t]*$`)
	pemFullEndLineRE     = lazyre.New(`^[ \t]*-----END (?:[A-Z0-9 -]{1,40} )?PRIVATE KEY(?: BLOCK)?-----[ \t]*$`)
	placeholderValueRE   = lazyre.New(`(?i)^(?:your[_-]|example|changeme|placeholder|dummy|fake[_-]|mock[_-]|sample[_-]|redacted|\[redacted|\$\{|\{\{|<[^>]+>|\*{4,}|x{6,}|0{8,}|123456)`)
	codeExprValueRE      = lazyre.New(`(?i)^(?:process\.env\.|os\.environ|env\.|config\.|opts\.|options\.|args\.|this\.)`)
	codeCallValueRE      = lazyre.New(`^[A-Za-z_$][A-Za-z0-9_.]*\((?:.*\))?$`)
	diagUpperIdentRE     = lazyre.New(`^[A-Z]+(?:_[A-Z]+)+$`)
	diagSecretWordRE     = lazyre.New(`(?:^|_)(?:KEY|SECRET|TOKEN|PASSWORD|PASSWD|CREDENTIALS?)(?:_|$)`)
	diagFailWordRE       = lazyre.New(`(?:^|_)(?:FAIL|FAILED|FAILURE|ERROR|FATAL|EXCEPTION|PANIC)(?:_|$)`)
	diagCheckWordRE      = lazyre.New(`(?:^|_)(?:BUILD|VALIDATION|TEST|CHECK|ASSERT|COMPILE|LINT)(?:_|$)`)
	diagLocationRE       = lazyre.New(`^[ \t]+(?:in|at)[ \t]+\S{1,280}:\d+(?::\d+)?(?:\s|$)`)
	diagEndMarkerRE      = lazyre.New(`^\r?\nEND_(?:RESULT|LOG|REPORT)(?:\r?\n|$)`)
	colonBlankLineRE     = lazyre.New(`:[ \t]*\r?\n$`)
)

func isSeparateDiagnostic(prefix, value, suffix, text string, end int) bool {
	if suffix != "" || len(value) > 96 || !colonBlankLineRE.MatchString(prefix) {
		return false
	}
	if !diagUpperIdentRE.MatchString(value) || diagSecretWordRE.MatchString(value) || !diagFailWordRE.MatchString(value) {
		return false
	}
	if end < 0 || end > len(text) {
		return false
	}
	restEnd := end + 360
	if restEnd > len(text) {
		restEnd = len(text)
	}
	rest := text[end:restEnd]
	if diagLocationRE.MatchString(rest) {
		return true
	}
	return diagCheckWordRE.MatchString(value) && diagEndMarkerRE.MatchString(rest)
}

func isPEMBase64Byte(ch byte) bool {
	return (ch >= 'A' && ch <= 'Z') ||
		(ch >= 'a' && ch <= 'z') ||
		(ch >= '0' && ch <= '9') ||
		ch == '+' || ch == '/' || ch == '='
}

// findPrivateKeySpans locates complete, >16KB, truncated, and JSON-escaped PEM
// private-key blocks in linear O(N) time while bounding footer scans so repeated
// bare BEGIN markers never rescan to EOF.
func findPrivateKeySpans(text string) [][2]int {
	if !strings.Contains(text, "-----BEGIN ") {
		return nil
	}
	var spans [][2]int
	pos := 0
	for pos < len(text) {
		loc := pemBeginRE.FindStringSubmatchIndex(text[pos:])
		if loc == nil {
			break
		}
		beginStart := pos + loc[0]
		afterBegin := pos + loc[1]
		label := text[pos+loc[2] : pos+loc[3]]
		exactEndMarker := "-----END " + label + "-----"

		// 1. Only an END starting before the next BEGIN can close this block.
		// Bound the search so repeated bare headers do not rescan the entire suffix.
		nextBeginRel := strings.Index(text[afterBegin:], "-----BEGIN ")
		nextBegin := -1
		limit := len(text)
		if nextBeginRel >= 0 {
			nextBegin = afterBegin + nextBeginRel
			if candLimit := nextBegin + len(exactEndMarker) - 1; candLimit < limit {
				limit = candLimit
			}
		}
		if endOffset := strings.Index(text[afterBegin:limit], exactEndMarker); endOffset >= 0 {
			blockEnd := afterBegin + endOffset + len(exactEndMarker)
			spans = append(spans, [2]int{beginStart, blockEnd})
			// Malformed adjacent blocks can share delimiter hyphens.
			if nextBegin >= 0 && nextBegin < blockEnd {
				pos = nextBegin
			} else {
				pos = blockEnd
			}
			continue
		}

		// 2. Truncated PEM block inside a JSON-escaped single-line string (`\n` / `\r\n`).
		if strings.HasPrefix(text[afterBegin:], `\n`) || strings.HasPrefix(text[afterBegin:], `\r\n`) {
			idx := afterBegin
			hasBody := false
			for idx < len(text) {
				ch := text[idx]
				if ch == '"' || ch == '\'' || ch == '\r' || ch == '\n' || ch == '}' {
					break
				}
				if ch == '\\' {
					if idx+1 < len(text) && (text[idx+1] == 'n' || text[idx+1] == 'r' || text[idx+1] == 't') {
						idx += 2
						continue
					}
					break
				}
				if isPEMBase64Byte(ch) {
					hasBody = true
					idx++
				} else if ch == ' ' || ch == '_' || ch == ':' || ch == '\t' || ch == '-' {
					idx++
				} else {
					break
				}
			}
			if hasBody && idx > afterBegin {
				spans = append(spans, [2]int{beginStart, idx})
				pos = idx
				continue
			}
		}

		// 3. Truncated multi-line PEM block (missing `-----END ...-----` footer).
		p := afterBegin
		for p < len(text) && (text[p] == ' ' || text[p] == '\t') {
			p++
		}
		if p+1 < len(text) && text[p] == '\r' && text[p+1] == '\n' {
			p += 2
		} else if p < len(text) && text[p] == '\n' {
			p++
		}
		if p > afterBegin && (text[p-1] == '\n' || text[p-1] == '\r') {
			lineStart := p
			consumedEnd := afterBegin
			hasBody := false
			seenBase64 := false
			for lineStart < len(text) {
				nlRel := strings.IndexByte(text[lineStart:], '\n')
				lineEnd := len(text)
				if nlRel >= 0 {
					lineEnd = lineStart + nlRel
				}
				rawLine := text[lineStart:lineEnd]
				if len(rawLine) > 0 && rawLine[len(rawLine)-1] == '\r' {
					rawLine = rawLine[:len(rawLine)-1]
				}
				if strings.TrimSpace(rawLine) == "" {
					if nlRel < 0 {
						break
					}
					lineStart = lineEnd + 1
					continue
				}
				if pemFullEndLineRE.MatchString(rawLine) {
					consumedEnd = lineEnd
					hasBody = true
					break
				}
				if !seenBase64 && pemArmorHeaderRE.MatchString(rawLine) {
					consumedEnd = lineEnd
					hasBody = true
				} else if pemBase64LineRE.MatchString(rawLine) {
					seenBase64 = true
					consumedEnd = lineEnd
					hasBody = true
				} else if pemPartialEndRE.MatchString(rawLine) {
					consumedEnd = lineEnd
					hasBody = true
					break
				} else {
					if m := pemTruncatedBase64RE.FindStringSubmatchIndex(rawLine); m != nil {
						consumedEnd = lineStart + m[3]
						hasBody = true
					}
					break
				}
				if nlRel < 0 {
					break
				}
				lineStart = lineEnd + 1
			}
			if hasBody && consumedEnd > afterBegin {
				spans = append(spans, [2]int{beginStart, consumedEnd})
				pos = consumedEnd
				continue
			}
		} else {
			// 4. Inline single-line truncated PEM with base64 body right after header.
			idx := afterBegin
			for idx < len(text) && (text[idx] == ' ' || text[idx] == '\t') {
				idx++
			}
			bodyStart := idx
			for idx < len(text) && isPEMBase64Byte(text[idx]) {
				idx++
			}
			if idx-bodyStart >= 8 {
				spans = append(spans, [2]int{beginStart, idx})
				pos = idx
				continue
			}
		}

		pos = afterBegin
	}
	return spans
}

func redactPrivateKeyBlocks(text string) (string, int) {
	spans := findPrivateKeySpans(text)
	if len(spans) == 0 {
		return text, 0
	}
	var b strings.Builder
	b.Grow(len(text))
	cursor := 0
	for _, sp := range spans {
		if sp[0] > cursor {
			b.WriteString(text[cursor:sp[0]])
		}
		b.WriteString("[REDACTED:PRIVATE_KEY]")
		if sp[1] > cursor {
			cursor = sp[1]
		}
	}
	b.WriteString(text[cursor:])
	return b.String(), len(spans)
}

var secretRules = []secretRule{
	{
		kind:       "ANTHROPIC_KEY",
		hint:       hintAnthropicKey,
		mayMatch:   func(s string) bool { return strings.Contains(s, "sk-ant-") },
		re:         lazyre.New(`(?:^|[^A-Za-z0-9])(sk-ant-[A-Za-z0-9_-]{20,})\b`),
		matchGroup: 1,
		replace:    func(string, []string, string, int) string { return "[REDACTED:ANTHROPIC_KEY]" },
	},
	{
		kind:       "OPENAI_KEY",
		hint:       hintOpenAIKey,
		mayMatch:   func(s string) bool { return strings.Contains(s, "sk-") },
		re:         lazyre.New(`(?:^|[^A-Za-z0-9])(sk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{20,})\b`),
		matchGroup: 1,
		replace:    func(string, []string, string, int) string { return "[REDACTED:OPENAI_KEY]" },
	},
	{
		kind:       "STRIPE_KEY",
		hint:       hintStripeKey,
		mayMatch:   func(s string) bool { return strings.Contains(s, "_live_") },
		re:         lazyre.New(`(?:^|[^A-Za-z0-9])((?:sk|rk)_live_[A-Za-z0-9]{16,})\b`),
		matchGroup: 1,
		replace:    func(string, []string, string, int) string { return "[REDACTED:STRIPE_KEY]" },
	},
	{
		kind: "GITHUB_TOKEN",
		hint: hintGitHubToken,
		mayMatch: func(s string) bool {
			return strings.Contains(s, "ghp_") ||
				strings.Contains(s, "gho_") ||
				strings.Contains(s, "ghu_") ||
				strings.Contains(s, "ghs_") ||
				strings.Contains(s, "ghr_") ||
				strings.Contains(s, "github_pat_")
		},
		re:         lazyre.New(`(?:^|[^A-Za-z0-9])((?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}))\b`),
		matchGroup: 1,
		replace:    func(string, []string, string, int) string { return "[REDACTED:GITHUB_TOKEN]" },
	},
	{
		kind:       "GOOGLE_API_KEY",
		hint:       hintGoogleAPIKey,
		mayMatch:   func(s string) bool { return strings.Contains(s, "AIza") },
		re:         lazyre.New(`(?:^|[^A-Za-z0-9])(AIza[0-9A-Za-z_-]{30,})\b`),
		matchGroup: 1,
		replace:    func(string, []string, string, int) string { return "[REDACTED:GOOGLE_API_KEY]" },
	},
	{
		kind:       "AWS_ACCESS_KEY",
		hint:       hintAWSAccessKey,
		mayMatch:   func(s string) bool { return strings.Contains(s, "AKIA") || strings.Contains(s, "ASIA") },
		re:         lazyre.New(`(?:^|[^A-Za-z0-9])((?:AKIA|ASIA)[0-9A-Z]{16})\b`),
		matchGroup: 1,
		replace:    func(string, []string, string, int) string { return "[REDACTED:AWS_ACCESS_KEY]" },
	},
	{
		kind:       "SLACK_TOKEN",
		hint:       hintSlackToken,
		mayMatch:   func(s string) bool { return strings.Contains(s, "xox") },
		re:         lazyre.New(`(?:^|[^A-Za-z0-9])(xox[baprs]-[0-9A-Za-z-]{10,})\b`),
		matchGroup: 1,
		replace:    func(string, []string, string, int) string { return "[REDACTED:SLACK_TOKEN]" },
	},
	{
		kind:       "HF_TOKEN",
		hint:       hintHFToken,
		mayMatch:   func(s string) bool { return strings.Contains(s, "hf_") },
		re:         lazyre.New(`(?:^|[^A-Za-z0-9])(hf_[A-Za-z0-9]{25,})\b`),
		matchGroup: 1,
		replace:    func(string, []string, string, int) string { return "[REDACTED:HF_TOKEN]" },
	},
	{
		kind:       "NPM_TOKEN",
		hint:       hintNPMToken,
		mayMatch:   func(s string) bool { return strings.Contains(s, "npm_") },
		re:         lazyre.New(`(?:^|[^A-Za-z0-9])(npm_[A-Za-z0-9]{30,})\b`),
		matchGroup: 1,
		replace:    func(string, []string, string, int) string { return "[REDACTED:NPM_TOKEN]" },
	},
	{
		kind:       "PYPI_TOKEN",
		hint:       hintPyPIToken,
		mayMatch:   func(s string) bool { return strings.Contains(s, "pypi-") },
		re:         lazyre.New(`(?:^|[^A-Za-z0-9])(pypi-[A-Za-z0-9_-]{30,})\b`),
		matchGroup: 1,
		replace:    func(string, []string, string, int) string { return "[REDACTED:PYPI_TOKEN]" },
	},
	{
		kind:     "BEARER_TOKEN",
		hint:     hintBearerToken,
		mayMatch: func(s string) bool { return containsASCIIFold(s, "bearer") },
		re:       lazyre.New(`(?i)(\bAuthorization\s*:\s*Bearer\s+)([A-Za-z0-9._~+/-]{20,}=*)`),
		replace: func(match string, sub []string, _ string, _ int) string {
			if placeholderValueRE.MatchString(sub[2]) {
				return match
			}
			return sub[1] + "[REDACTED:BEARER_TOKEN]"
		},
	},
	{
		kind:     "JWT",
		hint:     hintJWT,
		mayMatch: func(s string) bool { return strings.Contains(s, "eyJ") },
		re:       lazyre.New(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{16,}\b`),
		replace:  func(string, []string, string, int) string { return "[REDACTED:JWT]" },
	},
	{
		kind:     "DB_URL_PASSWORD",
		hint:     hintDBURLPassword,
		mayMatch: func(s string) bool { return strings.Contains(s, "://") && strings.Contains(s, "@") },
		re:       lazyre.New(`(?i)(\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|rediss?|amqps?):\/\/[^:\s/@]{1,64}:)([^@\s/]{4,})(@)`),
		replace: func(match string, sub []string, _ string, _ int) string {
			if placeholderValueRE.MatchString(sub[2]) {
				return match
			}
			return sub[1] + "[REDACTED:DB_PASS]" + sub[3]
		},
	},
	{
		kind:     "URL_PASSWORD",
		hint:     hintURLPassword,
		mayMatch: func(s string) bool { return strings.Contains(s, "://") && strings.Contains(s, "@") },
		re:       lazyre.New(`(?i)(\b(?:https?|socks(?:4a?|5h?)?):\/\/[^:\s/@"'\x60]{0,64}:)([^@\s/"'\x60]+)(@[^\s/"'\x60,;)\]])`),
		replace: func(match string, sub []string, _ string, _ int) string {
			if placeholderValueRE.MatchString(sub[2]) {
				return match
			}
			return sub[1] + "[REDACTED:URL_PASS]" + sub[3]
		},
	},
	{
		kind:     "ENV_SECRET",
		hint:     hintEnvSecret,
		mayMatch: hasEnvSecretHint,
		re:       lazyre.New(`(?im)((?:^|[\s,{(:])["']?(?:[A-Za-z][A-Za-z0-9_-]{0,40}[_-])?(?:api[_-]?key|secret[_-]?key|access[_-]?key|auth[_-]?key|auth[_-]?token|private[_-]?key|client[_-]?secret|api[_-]?secret|signing[_-]?secret|jwt[_-]?secret|webhook[_-]?secret|session[_-]?secret|cookie[_-]?secret|app[_-]?secret|token[_-]?secret|encryption[_-]?key|master[_-]?key|access[_-]?token|refresh[_-]?token|session[_-]?token|bearer[_-]?token|api[_-]?token|secret[_-]?token|(?:db|database|redis|mysql|postgres(?:ql)?|mongo(?:db)?|smtp|admin|root|auth|app|master)[_-]?pass(?:word|wd)?)["']?\s*[:=]\s*["']?)([^\s"'\x60,;}\r\n]{12,})(["']?)`),
		replace: func(match string, sub []string, fullText string, matchEnd int) string {
			if isSeparateDiagnostic(sub[1], sub[2], sub[3], fullText, matchEnd) {
				return match
			}
			val := sub[2]
			if placeholderValueRE.MatchString(val) ||
				codeExprValueRE.MatchString(val) ||
				codeCallValueRE.MatchString(val) ||
				strings.HasPrefix(val, "[REDACTED:") {
				return match
			}
			return sub[1] + "[REDACTED:SECRET]" + sub[3]
		},
	},
}

// StripANSI removes ANSI CSI, OSC, and escape sequences from s.
func StripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	plain, _ := stripANSIWithMap(s)
	return plain
}

func stripANSIWithMap(s string) (plain string, plainToRaw []int) {
	var b strings.Builder
	b.Grow(len(s))
	plainToRaw = make([]int, 0, len(s))

	for i := 0; i < len(s); {
		if s[i] != '\x1b' {
			b.WriteByte(s[i])
			plainToRaw = append(plainToRaw, i)
			i++
			continue
		}
		if i+1 >= len(s) {
			b.WriteByte(s[i])
			plainToRaw = append(plainToRaw, i)
			i++
			continue
		}
		switch s[i+1] {
		case '[':
			j := i + 2
			for j < len(s) && s[j] >= 0x30 && s[j] <= 0x3F {
				j++
			}
			for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2F {
				j++
			}
			if j < len(s) && s[j] >= 0x40 && s[j] <= 0x7E {
				i = j + 1
				continue
			}
		case ']':
			j := i + 2
			oscEnd := -1
			for j < len(s) {
				if s[j] == '\x07' {
					oscEnd = j + 1
					break
				}
				if s[j] == '\x1b' {
					if j+1 < len(s) && s[j+1] == '\\' {
						oscEnd = j + 2
					}
					break
				}
				j++
			}
			if oscEnd >= 0 {
				i = oscEnd
				continue
			}
		default:
			if s[i+1] >= 0x20 && s[i+1] <= 0x2F {
				j := i + 1
				for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2F {
					j++
				}
				if j < len(s) && s[j] >= 0x30 && s[j] <= 0x7E {
					i = j + 1
					continue
				}
			}
		}
		i += 2
	}
	return b.String(), plainToRaw
}

func applyRulePlain(out string, rule secretRule) (string, int, bool) {
	if rule.mayMatch != nil && !rule.mayMatch(out) {
		return out, 0, false
	}
	matches := rule.re.FindAllStringSubmatchIndex(out, -1)
	if len(matches) == 0 {
		return out, 0, false
	}
	var b strings.Builder
	b.Grow(len(out))
	last := 0
	hits := 0
	for _, idx := range matches {
		g := rule.matchGroup
		startIdx, endIdx := idx[2*g], idx[2*g+1]
		if startIdx < 0 || endIdx <= startIdx {
			continue
		}
		b.WriteString(out[last:startIdx])
		full := out[startIdx:endIdx]
		sub := make([]string, len(idx)/2)
		for i := 0; i < len(idx)/2; i++ {
			if idx[2*i] >= 0 {
				sub[i] = out[idx[2*i]:idx[2*i+1]]
			}
		}
		rep := rule.replace(full, sub, out, endIdx)
		if rep != full {
			hits++
		}
		b.WriteString(rep)
		last = endIdx
	}
	b.WriteString(out[last:])
	return b.String(), hits, hits > 0
}

func Redact(s string) (out string, hits int) {
	if len(s) < 11 {
		return s, 0
	}
	if !strings.ContainsRune(s, '\x1b') {
		mask := scanSecretHints(s)
		if mask == 0 {
			return s, 0
		}
		if mask&hintPEM != 0 {
			out, hits = redactPrivateKeyBlocks(s)
		} else {
			out = s
		}
		for _, rule := range secretRules {
			if mask&rule.hint == 0 {
				continue
			}
			nextOut, ruleHits, _ := applyRulePlain(out, rule)
			out = nextOut
			hits += ruleHits
		}
		return out, hits
	}

	plain, plainToRaw := stripANSIWithMap(s)
	out = s
	if len(plain) >= 11 {
		plainMask := scanSecretHints(plain)
		if plainMask != 0 {
			outHasESC := true
			var outMask uint32
			if plainMask&hintPEM != 0 {
				if pemSpans := findPrivateKeySpans(plain); len(pemSpans) > 0 {
					var b strings.Builder
					b.Grow(len(out))
					last := 0
					changed := false
					for _, sp := range pemSpans {
						if sp[0] < 0 || sp[1] <= sp[0] {
							continue
						}
						rawStart := plainToRaw[sp[0]]
						rawEnd := plainToRaw[sp[1]-1] + 1
						if rawEnd > len(out) || rawEnd <= rawStart {
							continue
						}
						if rawStart < last {
							rawStart = last
						}
						if rawEnd <= rawStart {
							continue
						}
						b.WriteString(out[last:rawStart])
						b.WriteString("[REDACTED:PRIVATE_KEY]")
						last = rawEnd
						hits++
						changed = true
					}
					if changed {
						b.WriteString(out[last:])
						out = b.String()
						outHasESC = strings.ContainsRune(out, '\x1b')
						if outHasESC {
							plain, plainToRaw = stripANSIWithMap(out)
							plainMask = scanSecretHints(plain)
						} else {
							outMask = scanSecretHints(out)
						}
					}
				}
			}
			for _, rule := range secretRules {
				if !outHasESC {
					if outMask&rule.hint == 0 {
						continue
					}
					nextOut, ruleHits, _ := applyRulePlain(out, rule)
					out = nextOut
					hits += ruleHits
					continue
				}
				if plainMask&rule.hint == 0 {
					continue
				}
				if rule.mayMatch != nil && !rule.mayMatch(plain) {
					continue
				}
				matches := rule.re.FindAllStringSubmatchIndex(plain, -1)
				if len(matches) == 0 {
					continue
				}
				var b strings.Builder
				b.Grow(len(out))
				last := 0
				changed := false
				for _, idx := range matches {
					g := rule.matchGroup
					startIdx, endIdx := idx[2*g], idx[2*g+1]
					if startIdx < 0 || endIdx <= startIdx {
						continue
					}
					full := plain[startIdx:endIdx]
					sub := make([]string, len(idx)/2)
					for i := 0; i < len(idx)/2; i++ {
						if idx[2*i] >= 0 {
							sub[i] = plain[idx[2*i]:idx[2*i+1]]
						}
					}
					rep := rule.replace(full, sub, plain, endIdx)
					if rep == full {
						continue
					}
					rawStart := plainToRaw[startIdx]
					rawEnd := plainToRaw[endIdx-1] + 1
					if rawStart < last || rawEnd > len(out) || rawEnd <= rawStart {
						continue
					}
					b.WriteString(out[last:rawStart])
					b.WriteString(rep)
					last = rawEnd
					hits++
					changed = true
				}
				if !changed {
					continue
				}
				b.WriteString(out[last:])
				out = b.String()
				outHasESC = strings.ContainsRune(out, '\x1b')
				if outHasESC {
					plain, plainToRaw = stripANSIWithMap(out)
					plainMask = scanSecretHints(plain)
				} else {
					outMask = scanSecretHints(out)
				}
			}
		}
	}
	// Second pass directly on raw text catches secrets embedded inside OSC payloads
	// (e.g. OSC 8 hyperlinks or OSC 0 titles) or immediately following an unrecognized ESC.
	rawMask := scanSecretHints(out)
	if rawMask != 0 {
		if rawMask&hintPEM != 0 {
			nextOut, pemHits := redactPrivateKeyBlocks(out)
			out = nextOut
			hits += pemHits
		}
		for _, rule := range secretRules {
			if rawMask&rule.hint == 0 {
				continue
			}
			nextOut, ruleHits, _ := applyRulePlain(out, rule)
			out = nextOut
			hits += ruleHits
		}
	}
	if hits == 0 {
		return s, 0
	}
	return out, hits
}
