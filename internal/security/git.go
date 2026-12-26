package security

import (
	"agy-dart/internal/lazyre"
	"fmt"
	"strings"
)

var SafeGitConfigArgs = []string{
	"--no-optional-locks",
	"-c", "core.fsmonitor=false",
	"-c", "core.hooksPath=",
	"-c", "diff.external=",
	"-c", "status.verbose=false",
	"-c", "commit.verbose=false",
	"-c", "gpg.program=false",
	"-c", "gpg.openpgp.program=false",
	"-c", "gpg.ssh.program=false",
	"-c", "gpg.x509.program=false",
	"-c", "color.ui=never",
	"-c", "color.grep=never",
	"-c", "color.diff=never",
}

var readOnlyGitSubcommands = map[string]bool{
	"status":     true,
	"diff":       true,
	"log":        true,
	"show":       true,
	"blame":      true,
	"shortlog":   true,
	"describe":   true,
	"rev-parse":  true,
	"rev-list":   true,
	"merge-base": true,
	"cat-file":   true,
	"ls-files":   true,
	"ls-tree":    true,
	"grep":       true,
	"branch":     true,
	"tag":        true,
	"remote":     true,
}

var forbiddenGitGlobalFlags = map[string]bool{
	"-c":             true,
	"--config":       true,
	"--config-env":   true,
	"--exec-path":    true,
	"--ext-diff":     true,
	"--textconv":     true,
	"--no-index":     true,
	"--contents":     true,
	"--output":       true,
	"--exec":         true,
	"--upload-pack":  true,
	"--receive-pack": true,
	"--git-dir":      true,
	"--work-tree":    true,
}

var forbiddenGitLongPrefixes = []string{
	"--exec", "--upload", "--receive", "--ext", "--textc",
	"--contents", "--ou", "--no-ind", "--config", "--git-dir", "--work-tree",
}

var (
	allowedBranchBoolFlags     = map[string]bool{"--all": true, "--remotes": true, "--verbose": true, "--list": true, "--show-current": true, "--no-abbrev": true, "--no-color": true, "--ignore-case": true, "--omit-empty": true, "--no-column": true, "--quiet": true}
	allowedBranchOptArgFlags   = map[string]bool{"--abbrev": true, "--color": true, "--column": true}
	allowedBranchOptionalFlags = map[string]bool{"--merged": true, "--no-merged": true, "--contains": true, "--no-contains": true}
	allowedBranchValueFlags    = map[string]bool{"--points-at": true, "--sort": true, "--format": true}
	allowedBranchShortChars    = map[byte]bool{'a': true, 'r': true, 'v': true, 'l': true, 'q': true, 'i': true}

	allowedTagBoolFlags     = map[string]bool{"--list": true, "--no-color": true, "--ignore-case": true, "--omit-empty": true, "--no-column": true}
	allowedTagOptArgFlags   = map[string]bool{"--color": true, "--column": true}
	allowedTagOptionalFlags = map[string]bool{"--merged": true, "--no-merged": true, "--contains": true, "--no-contains": true, "--points-at": true}
	allowedTagValueFlags    = map[string]bool{"--sort": true, "--format": true}
	allowedTagShortChars    = map[byte]bool{'l': true, 'i': true}

	tagNFlagRE          = lazyre.New(`^-n\d*$`)
	remoteNameRE        = lazyre.New(`^[A-Za-z0-9._-]+$`)
	grepStickyNumRE     = lazyre.New(`^\d+[kKmMgG]?$`)
	grepSeparateNumRE   = lazyre.New(`^[+-]?\d+[kKmMgG]?$`)
	revListNumRE        = lazyre.New(`^\d+$`)
	allowedGrepLongBool = map[string]bool{
		"--cached": true, "--untracked": true, "--no-exclude-standard": true, "--exclude-standard": true,
		"--text": true, "--no-textconv": true, "--ignore-case": true, "--word-regexp": true,
		"--invert-match": true, "--full-name": true, "--extended-regexp": true, "--basic-regexp": true,
		"--perl-regexp": true, "--fixed-strings": true, "--line-number": true, "--no-line-number": true,
		"--column": true, "--no-column": true, "--files-with-matches": true, "--name-only": true,
		"--files-without-match": true, "--null": true, "--only-matching": true, "--count": true,
		"--all-match": true, "--quiet": true, "--heading": true, "--no-heading": true,
		"--break": true, "--no-break": true, "--show-function": true, "--function-context": true,
		"--recurse-submodules": true, "--no-recurse-submodules": true, "--recursive": true, "--no-recursive": true,
		"--and": true, "--or": true, "--not": true, "--no-color": true, "--line-buffered": true,
	}
	allowedGrepLongOptArg = map[string]bool{
		"--color": true,
	}
	allowedGrepLongNumeric = map[string]bool{
		"--context": true, "--before-context": true, "--after-context": true,
		"--max-count": true, "--max-depth": true, "--threads": true,
	}
	allowedGrepLongValue = map[string]bool{
		"--regexp": true, "--parent-basename": true,
	}
	allowedGrepShortBoolChars = map[byte]bool{
		'v': true, 'i': true, 'w': true, 'a': true, 'I': true, 'r': true,
		'E': true, 'G': true, 'F': true, 'P': true, 'n': true, 'h': true,
		'H': true, 'l': true, 'L': true, 'z': true, 'o': true, 'c': true,
		'p': true, 'W': true, 'q': true,
		'0': true, '1': true, '2': true, '3': true, '4': true,
		'5': true, '6': true, '7': true, '8': true, '9': true,
	}
	allowedCatFileShortFlags = map[string]bool{
		"-t": true, "-s": true, "-p": true, "-e": true,
	}
	allowedCatFileLongFlags = map[string]bool{
		"--allow-unknown-type": true, "--use-mailmap": true, "--no-use-mailmap": true,
		"--mailmap": true, "--no-mailmap": true,
	}
	allowedRevListLongBool = map[string]bool{
		"--all": true, "--branches": true, "--tags": true, "--remotes": true,
		"--first-parent": true, "--merges": true, "--no-merges": true, "--count": true,
		"--oneline": true, "--abbrev-commit": true, "--no-abbrev-commit": true, "--header": true,
		"--parents": true, "--children": true, "--left-right": true, "--cherry-pick": true,
		"--cherry-mark": true, "--cherry": true, "--boundary": true, "--topo-order": true,
		"--date-order": true, "--author-date-order": true, "--reverse": true, "--objects": true,
		"--objects-edge": true, "--objects-edge-aggressive": true, "--in-commit-order": true,
		"--not": true, "--ancestry-path": true, "--simplify-by-decoration": true, "--sparse": true,
		"--full-history": true, "--dense": true, "--remove-empty": true, "--follow": true,
		"--quiet": true, "--no-walk": true, "--do-walk": true, "--graph": true,
		"--timestamp": true, "--relative-date": true, "--all-match": true,
		"--regexp-ignore-case": true, "--extended-regexp": true, "--fixed-strings": true,
		"--invert-grep": true,
	}
	allowedRevListLongOptArg = map[string]bool{
		"--branches": true, "--tags": true, "--remotes": true, "--abbrev": true,
		"--pretty": true, "--no-walk": true,
	}
	allowedRevListLongNumeric = map[string]bool{
		"--max-count": true, "--skip": true, "--min-parents": true, "--max-parents": true,
	}
	allowedRevListLongValue = map[string]bool{
		"--since": true, "--after": true, "--until": true, "--before": true,
		"--author": true, "--committer": true, "--grep": true, "--format": true,
		"--encoding": true, "--date": true, "--glob": true, "--exclude": true,
	}
)

// TokenizeGitArgs splits a shell-style argument string while honoring single/double quotes.
// Backslashes are kept literal outside quotes and inside single quotes (preserving Windows paths
// such as lib\widget.go); inside double quotes, \" and \\ are unescaped.
func TokenizeGitArgs(input string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	hasCur := false
	var quote byte

	for i := 0; i < len(input); i++ {
		ch := input[i]
		if quote != 0 {
			if quote == '"' && ch == '\\' && i+1 < len(input) && (input[i+1] == '"' || input[i+1] == '\\') {
				cur.WriteByte(input[i+1])
				i++
				hasCur = true
				continue
			}
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			hasCur = true
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			hasCur = true
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			if hasCur {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasCur = false
			}
			continue
		}
		cur.WriteByte(ch)
		hasCur = true
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote in git query")
	}
	if hasCur {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

func ValidateReadOnlyGitArgs(rawArgs []string) ([]string, error) {
	tokens := rawArgs
	if len(tokens) > 0 && tokens[0] == "git" {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 {
		return nil, fmt.Errorf("empty git query")
	}
	subcmd := tokens[0]
	if strings.HasPrefix(subcmd, "-") {
		return nil, fmt.Errorf("git query must start with a read-only subcommand (got %q)", subcmd)
	}
	if !readOnlyGitSubcommands[subcmd] {
		return nil, fmt.Errorf("git subcommand %q is not allowed in read-only mode", subcmd)
	}

	rest := append([]string(nil), tokens[1:]...)
	for i, arg := range rest {
		if arg == "&&" || arg == "||" || arg == ";" || arg == "|" {
			return nil, fmt.Errorf("shell operator %q is not allowed in read-only git query", arg)
		}
		prev := ""
		if i > 0 {
			prev = rest[i-1]
		}
		isSortOrFormatVal := prev == "--sort" || prev == "--format"
		flagName := arg
		if eq := strings.IndexByte(arg, '='); eq != -1 {
			flagName = arg[:eq]
		}
		forbiddenPrefix := false
		if strings.HasPrefix(flagName, "--") {
			for _, p := range forbiddenGitLongPrefixes {
				if strings.HasPrefix(flagName, p) {
					forbiddenPrefix = true
					break
				}
			}
		}
		// `git grep` uses `-c` as `--count` (git only accepts `-c <key>=<val>` before the subcommand).
		isGrepCountShortFlag := subcmd == "grep" && strings.HasPrefix(arg, "-c") && !strings.Contains(arg, "=")
		if !isGrepCountShortFlag && (forbiddenGitGlobalFlags[flagName] || forbiddenPrefix || (!isSortOrFormatVal && strings.HasPrefix(arg, "-c") && len(arg) > 2)) {
			return nil, fmt.Errorf("flag %q is not allowed in read-only git query", arg)
		}
	}

	switch subcmd {
	case "diff", "log", "show", "shortlog":
		for _, arg := range rest {
			if isDiffOrderfileFlag(arg) {
				return nil, fmt.Errorf("flag %q is not allowed in read-only git %s query", arg, subcmd)
			}
		}
	case "status":
		for _, arg := range rest {
			flagName := arg
			if eq := strings.IndexByte(arg, '='); eq != -1 {
				flagName = arg[:eq]
			}
			if strings.HasPrefix(flagName, "--v") || (strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.ContainsRune(arg[1:], 'v')) {
				return nil, fmt.Errorf("flag %q is not allowed in read-only git status query", arg)
			}
		}
	case "blame":
		for _, arg := range rest {
			flagName := arg
			if eq := strings.IndexByte(arg, '='); eq != -1 {
				flagName = arg[:eq]
			}
			if (len(flagName) >= 4 && strings.HasPrefix("--contents", flagName)) ||
				strings.HasPrefix(flagName, "--ignore-revs") ||
				(strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.ContainsRune(arg[1:], 'S')) {
				return nil, fmt.Errorf("flag %q is not allowed in read-only git blame query", arg)
			}
		}
	case "ls-files":
		if err := validateLsFilesArgs(rest); err != nil {
			return nil, err
		}
	case "branch":
		if err := validateBranchArgs(rest); err != nil {
			return nil, err
		}
	case "tag":
		if err := validateTagArgs(rest); err != nil {
			return nil, err
		}
	case "remote":
		var err error
		rest, err = validateRemoteArgs(rest)
		if err != nil {
			return nil, err
		}
	case "grep":
		if err := validateGrepArgs(rest); err != nil {
			return nil, err
		}
	case "cat-file":
		if err := validateCatFileArgs(rest); err != nil {
			return nil, err
		}
	case "rev-list":
		if err := validateRevListArgs(rest); err != nil {
			return nil, err
		}
	}

	out := make([]string, 0, len(SafeGitConfigArgs)+len(rest)+5)
	out = append(out, SafeGitConfigArgs...)
	out = append(out, "--no-pager", subcmd)
	switch subcmd {
	case "status":
		out = append(out, "--no-verbose")
	case "diff", "log", "show", "shortlog":
		out = append(out, "--no-ext-diff", "--no-textconv")
	case "blame":
		out = append(out, "--no-textconv")
	}
	out = append(out, rest...)
	return out, nil
}

func validateLsFilesArgs(rest []string) error {
	expectVal := false
	for _, arg := range rest {
		if expectVal {
			expectVal = false
			continue
		}
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "--") {
			flagName := arg
			eq := strings.IndexByte(arg, '=')
			if eq != -1 {
				flagName = arg[:eq]
			}
			if (len(flagName) >= len("--exclude-f") && strings.HasPrefix("--exclude-from", flagName)) ||
				(len(flagName) >= len("--exclude-p") && strings.HasPrefix("--exclude-per-directory", flagName)) {
				return fmt.Errorf("flag %q is not allowed in read-only git ls-files query", arg)
			}
			if eq == -1 && (flagName == "--exclude" || flagName == "--format" || flagName == "--abbrev" || flagName == "--with-tree") {
				expectVal = true
			}
			continue
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			chars := arg[1:]
			for i := 0; i < len(chars); i++ {
				ch := chars[i]
				if ch == 'X' {
					return fmt.Errorf("flag %q is not allowed in read-only git ls-files query", arg)
				}
				if ch == 'x' {
					if i == len(chars)-1 {
						expectVal = true
					}
					break
				}
			}
		}
	}
	return nil
}

func validateBranchArgs(rest []string) error {
	hasList := false
	expectVal := ""
	optVal := ""
	for _, arg := range rest {
		if expectVal != "" {
			if strings.HasPrefix(arg, "-") && expectVal != "--sort" && expectVal != "--format" {
				return fmt.Errorf("flag %q is not allowed as value for %q in read-only git branch query", arg, expectVal)
			}
			expectVal = ""
			continue
		}
		if optVal != "" {
			optVal = ""
			if !strings.HasPrefix(arg, "-") {
				continue
			}
		}
		if arg == "--" {
			if !hasList {
				return fmt.Errorf("positional branch arguments are only allowed with --list in read-only mode")
			}
			break
		}
		if strings.HasPrefix(arg, "--") {
			eq := strings.IndexByte(arg, '=')
			flagName := arg
			if eq != -1 {
				flagName = arg[:eq]
			}
			if eq != -1 {
				if !allowedBranchOptArgFlags[flagName] && !allowedBranchOptionalFlags[flagName] && !allowedBranchValueFlags[flagName] {
					return fmt.Errorf("flag %q is not allowed in read-only git branch query", arg)
				}
			} else if allowedBranchOptArgFlags[flagName] {
			} else if allowedBranchOptionalFlags[flagName] {
				optVal = flagName
			} else if allowedBranchValueFlags[flagName] {
				expectVal = flagName
			} else if !allowedBranchBoolFlags[flagName] {
				return fmt.Errorf("flag %q is not allowed in read-only git branch query", arg)
			}
			if flagName == "--list" {
				hasList = true
			}
		} else if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			for i := 1; i < len(arg); i++ {
				if !allowedBranchShortChars[arg[i]] {
					return fmt.Errorf("flag %q is not allowed in read-only git branch query", arg)
				}
				if arg[i] == 'l' {
					hasList = true
				}
			}
		} else if !hasList {
			return fmt.Errorf("positional branch argument %q is only allowed with --list in read-only mode", arg)
		}
	}
	return nil
}

func validateTagArgs(rest []string) error {
	allowsPos := false
	expectVal := ""
	optVal := ""
	for _, arg := range rest {
		if expectVal != "" {
			if strings.HasPrefix(arg, "-") && expectVal != "--sort" && expectVal != "--format" {
				return fmt.Errorf("flag %q is not allowed as value for %q in read-only git tag query", arg, expectVal)
			}
			expectVal = ""
			continue
		}
		if optVal != "" {
			optVal = ""
			if !strings.HasPrefix(arg, "-") {
				continue
			}
		}
		if arg == "--" {
			if !allowsPos {
				return fmt.Errorf("positional tag arguments are only allowed with --list in read-only mode")
			}
			break
		}
		if strings.HasPrefix(arg, "--") {
			eq := strings.IndexByte(arg, '=')
			flagName := arg
			if eq != -1 {
				flagName = arg[:eq]
			}
			if eq != -1 {
				if !allowedTagOptArgFlags[flagName] && !allowedTagOptionalFlags[flagName] && !allowedTagValueFlags[flagName] {
					return fmt.Errorf("flag %q is not allowed in read-only git tag query", arg)
				}
			} else if allowedTagOptArgFlags[flagName] {
			} else if allowedTagOptionalFlags[flagName] {
				optVal = flagName
			} else if allowedTagValueFlags[flagName] {
				expectVal = flagName
			} else if !allowedTagBoolFlags[flagName] {
				return fmt.Errorf("flag %q is not allowed in read-only git tag query", arg)
			}
			if flagName == "--list" {
				allowsPos = true
			}
		} else if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			if tagNFlagRE.MatchString(arg) {
				allowsPos = true
			} else {
				for i := 1; i < len(arg); i++ {
					if !allowedTagShortChars[arg[i]] {
						return fmt.Errorf("flag %q is not allowed in read-only git tag query", arg)
					}
					if arg[i] == 'l' {
						allowsPos = true
					}
				}
			}
		} else if !allowsPos {
			return fmt.Errorf("positional tag argument %q is only allowed with --list in read-only mode", arg)
		}
	}
	return nil
}

func validateRemoteArgs(rest []string) ([]string, error) {
	remoteSub := ""
	hasOffline := false
	showIdx := -1
	for i, arg := range rest {
		if remoteSub == "" {
			if arg == "-v" || arg == "--verbose" {
				continue
			}
			if strings.HasPrefix(arg, "-") {
				return nil, fmt.Errorf("flag %q is not allowed in read-only git remote query", arg)
			}
			if arg != "show" && arg != "get-url" {
				return nil, fmt.Errorf("mutating git remote subcommand %q is not allowed", arg)
			}
			remoteSub = arg
			if arg == "show" {
				showIdx = i
			}
		} else if strings.HasPrefix(arg, "-") {
			okFlag := (remoteSub == "show" && arg == "-n") || (remoteSub == "get-url" && (arg == "--push" || arg == "--all"))
			if !okFlag {
				return nil, fmt.Errorf("flag %q is not allowed for read-only git remote %s", arg, remoteSub)
			}
			if arg == "-n" {
				hasOffline = true
			}
		} else if !remoteNameRE.MatchString(arg) || arg == "." || arg == ".." {
			return nil, fmt.Errorf("remote name %q is invalid in read-only git remote %s", arg, remoteSub)
		}
	}
	if remoteSub == "show" && !hasOffline && showIdx != -1 {
		out := make([]string, 0, len(rest)+1)
		out = append(out, rest[:showIdx+1]...)
		out = append(out, "-n")
		out = append(out, rest[showIdx+1:]...)
		return out, nil
	}
	return rest, nil
}

func isDiffOrderfileFlag(arg string) bool {
	if strings.HasPrefix(arg, "--") {
		flagName := arg
		if eq := strings.IndexByte(arg, '='); eq != -1 {
			flagName = arg[:eq]
		}
		return len(flagName) >= 4 && strings.HasPrefix("--orderfile", flagName)
	}
	if !strings.HasPrefix(arg, "-") || len(arg) < 2 {
		return false
	}
	chars := arg[1:]
	for i := 0; i < len(chars); i++ {
		ch := chars[i]
		if ch == 'O' {
			return true
		}
		if ch == '=' || (ch >= '0' && ch <= '9') {
			return false
		}
		switch ch {
		case 'S', 'G', 'L', 'U', 'X', 'I', 'l', 'n', 'M', 'C', 'B':
			return false
		}
	}
	return false
}

func validateGrepArgs(rest []string) error {
	expectValue := false
	expectNumericValue := false
	for _, arg := range rest {
		if expectValue {
			expectValue = false
			continue
		}
		if expectNumericValue {
			expectNumericValue = false
			if !grepSeparateNumRE.MatchString(arg) {
				return fmt.Errorf("flag %q is not allowed in read-only git grep query", arg)
			}
			continue
		}
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "--") {
			eqIdx := strings.IndexByte(arg, '=')
			flagName := arg
			val := ""
			if eqIdx != -1 {
				flagName = arg[:eqIdx]
				val = arg[eqIdx+1:]
			}
			if eqIdx != -1 {
				if allowedGrepLongNumeric[flagName] {
					if !grepStickyNumRE.MatchString(val) {
						return fmt.Errorf("flag %q is not allowed in read-only git grep query", arg)
					}
					continue
				}
				if !allowedGrepLongOptArg[flagName] && !allowedGrepLongValue[flagName] {
					return fmt.Errorf("flag %q is not allowed in read-only git grep query", arg)
				}
				continue
			}
			if allowedGrepLongNumeric[flagName] {
				expectNumericValue = true
				continue
			}
			if allowedGrepLongValue[flagName] {
				expectValue = true
				continue
			}
			if !allowedGrepLongBool[flagName] && !allowedGrepLongOptArg[flagName] {
				return fmt.Errorf("flag %q is not allowed in read-only git grep query", arg)
			}
			continue
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			chars := arg[1:]
			for i := 0; i < len(chars); i++ {
				ch := chars[i]
				if ch == 'A' || ch == 'B' || ch == 'C' || ch == 'm' {
					tail := chars[i+1:]
					if tail != "" {
						if !grepStickyNumRE.MatchString(tail) {
							return fmt.Errorf("flag %q is not allowed in read-only git grep query", arg)
						}
					} else {
						expectNumericValue = true
					}
					break
				}
				if ch == 'e' {
					if i == len(chars)-1 {
						expectValue = true
					}
					break
				}
				if !allowedGrepShortBoolChars[ch] {
					return fmt.Errorf("flag %q is not allowed in read-only git grep query", arg)
				}
			}
		}
	}
	if expectValue || expectNumericValue {
		return fmt.Errorf("git grep flag missing expected value")
	}
	return nil
}

func validateCatFileArgs(rest []string) error {
	for _, arg := range rest {
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "-") {
			if !allowedCatFileShortFlags[arg] && !allowedCatFileLongFlags[arg] {
				return fmt.Errorf("flag %q is not allowed in read-only git cat-file query", arg)
			}
		}
	}
	return nil
}

func validateRevListArgs(rest []string) error {
	expectValue := false
	expectNumericValue := false
	for _, arg := range rest {
		if expectValue {
			expectValue = false
			continue
		}
		if expectNumericValue {
			expectNumericValue = false
			if !revListNumRE.MatchString(arg) {
				return fmt.Errorf("flag %q is not allowed in read-only git rev-list query", arg)
			}
			continue
		}
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "--") {
			eqIdx := strings.IndexByte(arg, '=')
			flagName := arg
			val := ""
			if eqIdx != -1 {
				flagName = arg[:eqIdx]
				val = arg[eqIdx+1:]
			}
			if eqIdx != -1 {
				if allowedRevListLongNumeric[flagName] {
					if !revListNumRE.MatchString(val) {
						return fmt.Errorf("flag %q is not allowed in read-only git rev-list query", arg)
					}
					continue
				}
				if !allowedRevListLongOptArg[flagName] && !allowedRevListLongValue[flagName] {
					return fmt.Errorf("flag %q is not allowed in read-only git rev-list query", arg)
				}
				continue
			}
			if allowedRevListLongNumeric[flagName] {
				expectNumericValue = true
				continue
			}
			if allowedRevListLongValue[flagName] {
				expectValue = true
				continue
			}
			if !allowedRevListLongBool[flagName] && !allowedRevListLongOptArg[flagName] {
				return fmt.Errorf("flag %q is not allowed in read-only git rev-list query", arg)
			}
			continue
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			if arg == "-n" {
				expectNumericValue = true
				continue
			}
			if strings.HasPrefix(arg, "-n") && revListNumRE.MatchString(arg[2:]) {
				continue
			}
			if revListNumRE.MatchString(arg[1:]) {
				continue
			}
			return fmt.Errorf("flag %q is not allowed in read-only git rev-list query", arg)
		}
	}
	if expectValue || expectNumericValue {
		return fmt.Errorf("git rev-list flag missing expected value")
	}
	return nil
}
