package search

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
)

const defaultGitTimeout = 10 * time.Second

func isGitGrepCommand(safeArgs []string) bool {
	for i, a := range safeArgs {
		if a == "--no-pager" && i+1 < len(safeArgs) {
			return safeArgs[i+1] == "grep"
		}
	}
	return false
}

func extractGitSubcommandAndArgs(safeArgs []string) (string, []string) {
	for i, a := range safeArgs {
		if a == "--no-pager" && i+1 < len(safeArgs) {
			return safeArgs[i+1], safeArgs[i+2:]
		}
	}
	return "", nil
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isSensitivePathAny(p string) (bool, string) {
	if p == "" {
		return false, ""
	}
	if sens, reason := security.DetectSensitiveFile(p); sens {
		return true, reason
	}
	norm := strings.ReplaceAll(p, "\\", "/")
	cleaned := path.Clean(norm)
	if cleaned != p {
		if sens, reason := security.DetectSensitiveFile(cleaned); sens {
			return true, reason
		}
	}
	return false, ""
}

func checkSensitiveGitPath(p string) error {
	if sens, reason := isSensitivePathAny(p); sens {
		return fmt.Errorf("git query references sensitive file %q (%s), blocked while sensitiveFileGuard is active", p, reason)
	}
	return nil
}

func checkSensitiveGitArgSpec(arg string) error {
	if err := checkSensitiveGitPath(arg); err != nil {
		return err
	}
	if strings.HasPrefix(arg, ":(") {
		if closeIdx := strings.IndexByte(arg, ')'); closeIdx != -1 && closeIdx+1 < len(arg) {
			if err := checkSensitiveGitPath(arg[closeIdx+1:]); err != nil {
				return err
			}
		}
	}
	if idx := strings.IndexByte(arg, ':'); idx != -1 {
		if idx == 0 {
			rest := arg[1:]
			if len(rest) >= 2 && rest[0] >= '0' && rest[0] <= '3' && rest[1] == ':' {
				if err := checkSensitiveGitPath(rest[2:]); err != nil {
					return err
				}
			} else if err := checkSensitiveGitPath(rest); err != nil {
				return err
			}
		} else if idx != 1 || !isASCIIAlpha(arg[0]) {
			if err := checkSensitiveGitPath(arg[idx+1:]); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkDisallowedColorFlag(arg string) error {
	flagName := arg
	val := ""
	hasEq := false
	if eq := strings.IndexByte(arg, '='); eq != -1 {
		flagName = arg[:eq]
		val = arg[eq+1:]
		hasEq = true
	}
	if flagName == "--color" && (!hasEq || !strings.EqualFold(val, "never")) {
		return fmt.Errorf("flag %q is not allowed when sensitive file guard is enabled (only --color=never and --no-color are allowed)", arg)
	}
	return nil
}

func checkGitSensitiveArgs(subcmd string, subArgs []string) error {
	if subcmd == "grep" {
		afterDoubleDash := false
		sawPatternFlag := false
		expectPatternVal := false
		expectFileVal := false
		expectNumVal := false
		sawPositionalPattern := false

		for _, arg := range subArgs {
			if expectPatternVal {
				expectPatternVal = false
				continue
			}
			if expectFileVal {
				expectFileVal = false
				if err := checkSensitiveGitPath(arg); err != nil {
					return err
				}
				continue
			}
			if expectNumVal {
				expectNumVal = false
				continue
			}
			if !afterDoubleDash {
				if arg == "--" {
					afterDoubleDash = true
					continue
				}
				if strings.HasPrefix(arg, "--") {
					if err := checkDisallowedColorFlag(arg); err != nil {
						return err
					}
					flagName := arg
					val := ""
					hasEq := false
					if eq := strings.IndexByte(arg, '='); eq != -1 {
						flagName = arg[:eq]
						val = arg[eq+1:]
						hasEq = true
					}
					switch flagName {
					case "--no-exclude-standard":
						return fmt.Errorf("flag %q is not allowed when sensitive file guard is enabled", "--no-exclude-standard")
					case "--no-filename", "--heading":
						return fmt.Errorf("flag %q is not allowed when sensitive file guard is enabled (filename-omitting grep flags are blocked)", flagName)
					case "--regexp":
						sawPatternFlag = true
						if !hasEq {
							expectPatternVal = true
						}
					case "--file":
						sawPatternFlag = true
						if hasEq {
							if err := checkSensitiveGitPath(val); err != nil {
								return err
							}
						} else {
							expectFileVal = true
						}
					case "--parent-basename":
						if !hasEq {
							expectPatternVal = true
						}
					case "--context", "--before-context", "--after-context", "--max-count", "--max-depth", "--threads":
						if !hasEq {
							expectNumVal = true
						}
					}
					continue
				}
				if strings.HasPrefix(arg, "-") && len(arg) > 1 {
					chars := arg[1:]
					for j := 0; j < len(chars); j++ {
						ch := chars[j]
						if ch == 'h' {
							return fmt.Errorf("flag %q is not allowed when sensitive file guard is enabled (filename-omitting grep flags are blocked)", "-h")
						}
						if ch == 'e' {
							sawPatternFlag = true
							if j == len(chars)-1 {
								expectPatternVal = true
							}
							break
						}
						if ch == 'f' {
							sawPatternFlag = true
							if j == len(chars)-1 {
								expectFileVal = true
							} else if err := checkSensitiveGitPath(chars[j+1:]); err != nil {
								return err
							}
							break
						}
						if ch == 'A' || ch == 'B' || ch == 'C' || ch == 'm' {
							if j == len(chars)-1 {
								expectNumVal = true
							}
							break
						}
					}
					continue
				}
			}

			if !afterDoubleDash && !sawPatternFlag && !sawPositionalPattern {
				sawPositionalPattern = true
				continue
			}
			if err := checkSensitiveGitArgSpec(arg); err != nil {
				return err
			}
		}
		return nil
	}

	afterDoubleDash := false
	for _, arg := range subArgs {
		if !afterDoubleDash {
			if arg == "--" {
				afterDoubleDash = true
				continue
			}
			if strings.HasPrefix(arg, "-") {
				if err := checkDisallowedColorFlag(arg); err != nil {
					return err
				}
				continue
			}
		}
		if err := checkSensitiveGitArgSpec(arg); err != nil {
			return err
		}
	}
	return nil
}

func isGitCommitHeaderLine(ln string) bool {
	ln = security.StripANSI(ln)
	if !strings.HasPrefix(ln, "commit ") {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(ln, "commit "))
	hex := rest
	if sp := strings.IndexByte(rest, ' '); sp != -1 {
		hex = rest[:sp]
	}
	if len(hex) < 7 {
		return false
	}
	for i := 0; i < len(hex); i++ {
		c := hex[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func unquoteGitDiffPath(raw string) string {
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		if u, err := strconv.Unquote(raw); err == nil {
			return u
		}
		return raw[1 : len(raw)-1]
	}
	return raw
}

func diffGitHeaderIsSensitive(ln string) bool {
	ln = security.StripANSI(ln)
	rest := strings.TrimPrefix(ln, "diff --git ")
	if strings.HasPrefix(rest, `"`) {
		inEscape := false
		splitIdx := -1
		for i := 1; i < len(rest); i++ {
			if inEscape {
				inEscape = false
				continue
			}
			if rest[i] == '\\' {
				inEscape = true
				continue
			}
			if rest[i] == '"' {
				splitIdx = i + 1
				break
			}
		}
		if splitIdx > 0 && splitIdx <= len(rest) {
			aTok := unquoteGitDiffPath(rest[:splitIdx])
			bTok := unquoteGitDiffPath(strings.TrimSpace(rest[splitIdx:]))
			aPath := strings.TrimPrefix(aTok, "a/")
			bPath := strings.TrimPrefix(bTok, "b/")
			if sens, _ := isSensitivePathAny(aPath); sens {
				return true
			}
			if sens, _ := isSensitivePathAny(bPath); sens {
				return true
			}
			return false
		}
	}
	if idx := strings.Index(rest, " b/"); idx != -1 {
		aPath := strings.TrimPrefix(rest[:idx], "a/")
		bPath := rest[idx+3:]
		if sens, _ := isSensitivePathAny(aPath); sens {
			return true
		}
		if sens, _ := isSensitivePathAny(bPath); sens {
			return true
		}
		return false
	}
	for _, field := range strings.Fields(rest) {
		p := strings.TrimPrefix(strings.TrimPrefix(unquoteGitDiffPath(field), "a/"), "b/")
		if sens, _ := isSensitivePathAny(p); sens {
			return true
		}
	}
	return false
}

func filterSensitiveDiffSections(lines []string) []string {
	filtered := make([]string, 0, len(lines))
	skipSection := false
	for _, ln := range lines {
		clean := security.StripANSI(ln)
		switch {
		case strings.HasPrefix(clean, "diff --git "):
			skipSection = diffGitHeaderIsSensitive(clean)
			if skipSection {
				continue
			}
		case strings.HasPrefix(clean, "diff --cc "):
			p := unquoteGitDiffPath(strings.TrimPrefix(clean, "diff --cc "))
			skipSection, _ = isSensitivePathAny(p)
			if skipSection {
				continue
			}
		case strings.HasPrefix(clean, "diff --combined "):
			p := unquoteGitDiffPath(strings.TrimPrefix(clean, "diff --combined "))
			skipSection, _ = isSensitivePathAny(p)
			if skipSection {
				continue
			}
		case skipSection:
			if isGitCommitHeaderLine(clean) {
				skipSection = false
			} else {
				continue
			}
		}
		filtered = append(filtered, ln)
	}
	return filtered
}

func gitGrepPrefixHasSensitive(s string) bool {
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			break
		}
		if ch == ':' || ch == '\x00' || ch == '-' || ch == '=' {
			if i > 0 {
				if sens, _ := isSensitivePathAny(s[:i]); sens {
					return true
				}
			}
		}
	}
	return false
}

func gitGrepLineIsSensitive(line string) bool {
	line = security.StripANSI(line)
	if line == "" || line == "--" {
		return false
	}
	if gitGrepPrefixHasSensitive(line) {
		return true
	}
	sep := strings.IndexAny(line, ":\x00")
	if sep >= 0 {
		if sens, _ := isSensitivePathAny(line[:sep]); sens {
			return true
		}
		rest := line[sep+1:]
		if gitGrepPrefixHasSensitive(rest) {
			return true
		}
		if sep2 := strings.IndexAny(rest, ":\x00"); sep2 > 0 {
			if sens, _ := isSensitivePathAny(rest[:sep2]); sens {
				return true
			}
		}
	} else if sens, _ := isSensitivePathAny(line); sens {
		return true
	}
	limit := len(line)
	if sep >= 0 && sep < limit {
		limit = sep
	}
	for i := 0; i < limit; i++ {
		if line[i] != '-' {
			continue
		}
		j := i + 1
		for j < limit && line[j] >= '0' && line[j] <= '9' {
			j++
		}
		if j > i+1 && j < len(line) && line[j] == '-' {
			if sens, _ := isSensitivePathAny(line[:i]); sens {
				return true
			}
		}
	}
	return false
}

func RunGit(ctx context.Context, root pathutil.Abs, rawArgs []string, maxResults int, denySensitive bool) (Result, error) {
	if root == "" {
		return Result{}, fmt.Errorf("git search requires a workspace root")
	}
	safeArgs, err := security.ValidateReadOnlyGitArgs(rawArgs)
	if err != nil {
		return Result{}, err
	}
	subcmd, subArgs := extractGitSubcommandAndArgs(safeArgs)
	isGrep := subcmd == "grep"
	if denySensitive {
		if err := checkGitSensitiveArgs(subcmd, subArgs); err != nil {
			return Result{}, err
		}
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultGitTimeout)
		defer cancel()
	}
	out, err := proc.Run(ctx, proc.Spec{
		Path: "git",
		Args: safeArgs,
		Dir:  string(root),
	})
	if out.TimedOut {
		return Result{}, fmt.Errorf("git command timed out")
	}
	stdout := out.Stdout.String()
	stderr := strings.TrimSpace(out.Stderr.String())
	if out.ExitCode != 0 {
		// git grep exits 1 with empty stdout/stderr when no matches are found.
		var exitErr *exec.ExitError
		if out.ExitCode == 1 && stderr == "" && stdout == "" && isGitGrepCommand(safeArgs) && (err == nil || errors.As(err, &exitErr)) {
			return Result{Engine: "git"}, nil
		}
		if stderr != "" {
			return Result{}, fmt.Errorf("git exited %d: %s", out.ExitCode, stderr)
		}
		if err != nil {
			return Result{}, err
		}
		return Result{}, fmt.Errorf("git exited %d", out.ExitCode)
	}
	if err != nil {
		return Result{}, err
	}

	limit := clampInt(maxResults, 40, 1, 200)
	lines := strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if denySensitive {
		if isGrep {
			filtered := make([]string, 0, len(lines))
			for _, ln := range lines {
				if gitGrepLineIsSensitive(ln) {
					continue
				}
				filtered = append(filtered, ln)
			}
			lines = filtered
		} else if subcmd == "diff" || subcmd == "show" || subcmd == "log" {
			lines = filterSensitiveDiffSections(lines)
		}
	}
	truncated := false
	if len(lines) > limit*10 {
		lines = lines[:limit*10]
		truncated = true
	}
	gitOutput := strings.Join(lines, "\n")
	if denySensitive && gitOutput != "" {
		gitOutput, _ = security.Redact(gitOutput)
	}
	return Result{
		Engine:       "git",
		GitOutput:    gitOutput,
		TotalMatches: len(lines),
		Truncated:    truncated,
	}, nil
}
