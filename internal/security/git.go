package security

import (
	"fmt"
	"regexp"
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

	tagNFlagRE   = regexp.MustCompile(`^-n\d*$`)
	remoteNameRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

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
		if forbiddenGitGlobalFlags[flagName] || forbiddenPrefix || (!isSortOrFormatVal && strings.HasPrefix(arg, "-c") && len(arg) > 2) {
			return nil, fmt.Errorf("flag %q is not allowed in read-only git query", arg)
		}
	}

	switch subcmd {
	case "status":
		for _, arg := range rest {
			if arg == "--" {
				break
			}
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
			if arg == "--" {
				break
			}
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
