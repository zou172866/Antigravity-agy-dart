package security

import (
	"regexp"
	"runtime"
	"strings"
)

type Shell uint8

const (
	ShellAuto Shell = iota
	ShellPosix
	ShellCmd
	ShellPowerShell
)

var (
	unsafeShellMetaRE = regexp.MustCompile("[\r\n\\x00|;&<>`$()%!{}]")
	unsafeAtSplatRE   = regexp.MustCompile(`(?:^|\s)@|@[({"']`)
	leadingSafeCDRE   = regexp.MustCompile(`(?i)^(cd(?:\s+/d)?\s+)("(?:[^"\x60$%()|;&<>!^{}@\x00\r\n]+)"|'(?:[^'\x60$%()|;&<>!^{}@\x00\r\n]+)'|[^\s"'\x60$%()|;&<>!^{}@\x00\r\n]+)(\s+&&\s+)([\s\S]+)$`)
	trailingStderrRE  = regexp.MustCompile(`^([\s\S]+?)\s+(2>&1)$`)
	winGluedCDRE      = regexp.MustCompile(`(?i)^/d(?:[A-Za-z]:|\\)`)
	winGluedCDExtraRE = regexp.MustCompile(`(?i)^/d[^/]`)
	gitCmdHeadRE      = regexp.MustCompile(`(?i)^git(?:\s+-\S+(?:\s+\S+)?)*\s+(diff|log|show)\b`)
)

func hasUnquotedHash(cmd string) bool {
	var q byte
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if q != 0 {
			if q == '"' && ch == '\\' && i+1 < len(cmd) {
				i++
				continue
			}
			if ch == q {
				q = 0
			}
		} else if ch == '\'' || ch == '"' {
			q = ch
		} else if ch == '#' {
			return true
		}
	}
	return false
}

func isBenignGitCaret(cmd string) bool {
	loc := gitCmdHeadRE.FindStringSubmatchIndex(cmd)
	if loc == nil {
		return false
	}
	subEnd := loc[1]
	if strings.ContainsRune(cmd[:subEnd], '^') {
		return false
	}
	rest := cmd[subEnd:]
	for i := 0; i < len(rest); i++ {
		if rest[i] != '^' {
			continue
		}
		if i == 0 {
			return false
		}
		prev := rest[i-1]
		isRefChar := (prev >= 'A' && prev <= 'Z') || (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || prev == '_' || prev == '.' || prev == '-'
		if !isRefChar {
			return false
		}
		j := i
		for j < len(rest) && rest[j] == '^' {
			j++
		}
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		if j < len(rest) && rest[j] != ' ' && rest[j] != '\t' && !(j+1 < len(rest) && rest[j] == '.' && rest[j+1] == '.') {
			return false
		}
		i = j - 1
	}
	return true
}

func ShellSafe(cmd string, _ Shell) bool {
	if cmd == "" {
		return false
	}
	if unsafeShellMetaRE.MatchString(cmd) {
		return false
	}
	if unsafeAtSplatRE.MatchString(cmd) {
		return false
	}
	if hasUnquotedHash(cmd) {
		return false
	}
	if strings.ContainsRune(cmd, '^') && !isBenignGitCaret(cmd) {
		return false
	}
	return true
}

func UnwrapSafeCompoundCommand(cmd string) (cdDir string, innerCmd string, hasStderrRedirect bool, ok bool) {
	if cmd == "" || strings.ContainsAny(cmd, "\r\n\x00") {
		return "", "", false, false
	}
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return "", "", false, false
	}

	rest := trimmed
	if m := leadingSafeCDRE.FindStringSubmatch(trimmed); m != nil {
		rawTarget := m[2]
		unquoted := rawTarget
		if len(rawTarget) >= 2 && ((rawTarget[0] == '"' && rawTarget[len(rawTarget)-1] == '"') || (rawTarget[0] == '\'' && rawTarget[len(rawTarget)-1] == '\'')) {
			unquoted = rawTarget[1 : len(rawTarget)-1]
		}
		if strings.TrimSpace(unquoted) == "" {
			return "", "", false, false
		}
		if strings.HasPrefix(unquoted, "-") {
			return "", "", false, false
		}
		if strings.HasPrefix(unquoted, "~") && unquoted != "~" && !strings.HasPrefix(unquoted, "~/") && !strings.HasPrefix(unquoted, `~\`) {
			return "", "", false, false
		}
		if strings.EqualFold(unquoted, "/d") || winGluedCDRE.MatchString(unquoted) || (runtime.GOOS == "windows" && winGluedCDExtraRE.MatchString(unquoted)) {
			return "", "", false, false
		}
		cdDir = unquoted
		rest = strings.TrimSpace(m[4])
	}

	innerCmd = rest
	if m := trailingStderrRE.FindStringSubmatch(rest); m != nil {
		innerCmd = strings.TrimSpace(m[1])
		hasStderrRedirect = true
	}

	if innerCmd == "" || !ShellSafe(innerCmd, ShellAuto) {
		return "", "", false, false
	}
	return cdDir, innerCmd, hasStderrRedirect, true
}
