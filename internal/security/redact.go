package security

import (
	"regexp"
	"strings"
)

type secretRule struct {
	kind    string
	re      *regexp.Regexp
	replace func(match string, sub []string) string
}

var (
	placeholderValueRE = regexp.MustCompile(`(?i)^(?:your[_-]|example|changeme|placeholder|dummy|fake[_-]|mock[_-]|sample[_-]|redacted|\[redacted|\$\{|\{\{|<[^>]+>|\*{4,}|x{6,}|0{8,}|123456)`)
	codeExprValueRE    = regexp.MustCompile(`(?i)^(?:process\.env\.|os\.environ|env\.|config\.|opts\.|options\.|args\.|this\.)`)
	anySecretHintRE    = regexp.MustCompile(`(?i)-----BEGIN |sk-|_live_|gh[pousr]_|github_pat_|AIza|A[KS]IA|xox[baprs]-|hf_|npm_|pypi-|Bearer\s|eyJ|:\/\/|(?:api_?key|secret_?key|access_?key|auth_?token|private_?key|client_?secret|db_?password|api_?secret|signing_?secret|access_?token|refresh_?token)`)
)

var secretRules = []secretRule{
	{
		kind: "PRIVATE_KEY",
		re:   regexp.MustCompile(`-----BEGIN (?:[A-Z0-9 ]{1,32} )?PRIVATE KEY(?: BLOCK)?-----[\s\S]+?-----END (?:[A-Z0-9 ]{1,32} )?PRIVATE KEY(?: BLOCK)?-----`),
		replace: func(match string, _ []string) string {
			if len(match) > 16512 {
				return match
			}
			return "[REDACTED:PRIVATE_KEY]"
		},
	},
	{
		kind:    "ANTHROPIC_KEY",
		re:      regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}\b`),
		replace: func(string, []string) string { return "[REDACTED:ANTHROPIC_KEY]" },
	},
	{
		kind:    "OPENAI_KEY",
		re:      regexp.MustCompile(`\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{20,}\b`),
		replace: func(string, []string) string { return "[REDACTED:OPENAI_KEY]" },
	},
	{
		kind:    "STRIPE_KEY",
		re:      regexp.MustCompile(`\b(?:sk|rk)_live_[A-Za-z0-9]{16,}\b`),
		replace: func(string, []string) string { return "[REDACTED:STRIPE_KEY]" },
	},
	{
		kind:    "GITHUB_TOKEN",
		re:      regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})\b`),
		replace: func(string, []string) string { return "[REDACTED:GITHUB_TOKEN]" },
	},
	{
		kind:    "GOOGLE_API_KEY",
		re:      regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}\b`),
		replace: func(string, []string) string { return "[REDACTED:GOOGLE_API_KEY]" },
	},
	{
		kind:    "AWS_ACCESS_KEY",
		re:      regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
		replace: func(string, []string) string { return "[REDACTED:AWS_ACCESS_KEY]" },
	},
	{
		kind:    "SLACK_TOKEN",
		re:      regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{10,}\b`),
		replace: func(string, []string) string { return "[REDACTED:SLACK_TOKEN]" },
	},
	{
		kind:    "HF_TOKEN",
		re:      regexp.MustCompile(`\bhf_[A-Za-z0-9]{25,}\b`),
		replace: func(string, []string) string { return "[REDACTED:HF_TOKEN]" },
	},
	{
		kind:    "NPM_TOKEN",
		re:      regexp.MustCompile(`\bnpm_[A-Za-z0-9]{30,}\b`),
		replace: func(string, []string) string { return "[REDACTED:NPM_TOKEN]" },
	},
	{
		kind:    "PYPI_TOKEN",
		re:      regexp.MustCompile(`\bpypi-[A-Za-z0-9_-]{30,}\b`),
		replace: func(string, []string) string { return "[REDACTED:PYPI_TOKEN]" },
	},
	{
		kind: "BEARER_TOKEN",
		re:   regexp.MustCompile(`(?i)(\bAuthorization\s*:\s*Bearer\s+)([A-Za-z0-9._~+/-]{20,}=*)`),
		replace: func(match string, sub []string) string {
			if placeholderValueRE.MatchString(sub[2]) {
				return match
			}
			return sub[1] + "[REDACTED:BEARER_TOKEN]"
		},
	},
	{
		kind:    "JWT",
		re:      regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
		replace: func(string, []string) string { return "[REDACTED:JWT]" },
	},
	{
		kind: "DB_URL_PASSWORD",
		re:   regexp.MustCompile(`(?i)(\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|rediss?|amqps?):\/\/[^:\s/@]{1,64}:)([^@\s/]{4,})(@)`),
		replace: func(match string, sub []string) string {
			if placeholderValueRE.MatchString(sub[2]) {
				return match
			}
			return sub[1] + "[REDACTED:DB_PASS]" + sub[3]
		},
	},
	{
		kind: "URL_PASSWORD",
		re:   regexp.MustCompile(`(?i)(\b(?:https?|socks(?:4a?|5h?)?):\/\/[^:\s/@"'\x60]{0,64}:)([^@\s/"'\x60]+)(@[^\s/"'\x60,;)\]])`),
		replace: func(match string, sub []string) string {
			if placeholderValueRE.MatchString(sub[2]) {
				return match
			}
			return sub[1] + "[REDACTED:URL_PASS]" + sub[3]
		},
	},
	{
		kind: "ENV_SECRET",
		re:   regexp.MustCompile(`(?im)((?:^|[\s,{])["']?(?:[A-Za-z][A-Za-z0-9_]{0,40}_)?(?:api_?key|secret_?key|access_?key|auth_?token|private_?key|client_?secret|db_?password|api_?secret|signing_?secret|access_?token|refresh_?token)["']?\s*[:=]\s*["']?)([^\s"',;}\r\n]{12,})(["']?)`),
		replace: func(match string, sub []string) string {
			val := sub[2]
			if placeholderValueRE.MatchString(val) ||
				codeExprValueRE.MatchString(val) ||
				strings.ContainsAny(val, "()") ||
				strings.HasPrefix(val, "[REDACTED:") {
				return match
			}
			return sub[1] + "[REDACTED:SECRET]" + sub[3]
		},
	},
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
	matches := rule.re.FindAllStringSubmatchIndex(out, -1)
	if len(matches) == 0 {
		return out, 0, false
	}
	var b strings.Builder
	b.Grow(len(out))
	last := 0
	hits := 0
	for _, idx := range matches {
		b.WriteString(out[last:idx[0]])
		full := out[idx[0]:idx[1]]
		sub := make([]string, len(idx)/2)
		for i := 0; i < len(idx)/2; i++ {
			if idx[2*i] >= 0 {
				sub[i] = out[idx[2*i]:idx[2*i+1]]
			}
		}
		rep := rule.replace(full, sub)
		if rep != full {
			hits++
		}
		b.WriteString(rep)
		last = idx[1]
	}
	b.WriteString(out[last:])
	return b.String(), hits, hits > 0
}

func Redact(s string) (out string, hits int) {
	if len(s) < 11 {
		return s, 0
	}
	if !strings.ContainsRune(s, '\x1b') {
		if !anySecretHintRE.MatchString(s) {
			return s, 0
		}
		out = s
		for _, rule := range secretRules {
			nextOut, ruleHits, _ := applyRulePlain(out, rule)
			out = nextOut
			hits += ruleHits
		}
		return out, hits
	}

	plain, plainToRaw := stripANSIWithMap(s)
	out = s
	if len(plain) >= 11 && anySecretHintRE.MatchString(plain) {
		for _, rule := range secretRules {
			if !strings.ContainsRune(out, '\x1b') {
				nextOut, ruleHits, _ := applyRulePlain(out, rule)
				out = nextOut
				hits += ruleHits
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
				if idx[0] < 0 || idx[1] <= idx[0] {
					continue
				}
				full := plain[idx[0]:idx[1]]
				sub := make([]string, len(idx)/2)
				for i := 0; i < len(idx)/2; i++ {
					if idx[2*i] >= 0 {
						sub[i] = plain[idx[2*i]:idx[2*i+1]]
					}
				}
				rep := rule.replace(full, sub)
				if rep == full {
					continue
				}
				rawStart := plainToRaw[idx[0]]
				rawEnd := plainToRaw[idx[1]-1] + 1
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
			if strings.ContainsRune(out, '\x1b') {
				plain, plainToRaw = stripANSIWithMap(out)
			}
		}
	}
	// Second pass directly on raw text catches secrets embedded inside OSC payloads
	// (e.g. OSC 8 hyperlinks or OSC 0 titles) or immediately following an unrecognized ESC.
	if anySecretHintRE.MatchString(out) {
		for _, rule := range secretRules {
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
