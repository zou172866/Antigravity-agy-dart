package cli

import (
	"fmt"
	"strconv"
	"strings"
)

type EditHunkSpec struct {
	Target      string
	Replacement string
	HasRepl     bool
	ReplaceAll  bool
	StartLine   int
	EndLine     int
}

type EditFileSpec struct {
	Path  string
	Hunks []EditHunkSpec
}

func parseFastToolCLI(cmd *Command, rest []string) error {
	var (
		hasJSONInput    bool
		jsonSourceCount int
		hasInlineEdit   bool
		hasSearchMods   bool
		hasSliceFlags   bool
		afterDash       bool

		activeEditPath  string
		hasActivePath   bool
		activeEditHunks []EditHunkSpec
		pendingHunk     *EditHunkSpec
	)

	flushHunk := func() error {
		if pendingHunk == nil {
			return nil
		}
		if !pendingHunk.HasRepl {
			return fmt.Errorf("'--old' requires a matching '--new <replacement>'")
		}
		activeEditHunks = append(activeEditHunks, *pendingHunk)
		pendingHunk = nil
		return nil
	}

	flushEditFile := func() error {
		if err := flushHunk(); err != nil {
			return err
		}
		if !hasActivePath {
			return nil
		}
		if len(activeEditHunks) == 0 {
			return fmt.Errorf("'--path %s' requires at least one '--old <target> --new <replacement>' hunk", activeEditPath)
		}
		merged := false
		for i := range cmd.EditSpecs {
			if cmd.EditSpecs[i].Path == activeEditPath {
				cmd.EditSpecs[i].Hunks = append(cmd.EditSpecs[i].Hunks, activeEditHunks...)
				merged = true
				break
			}
		}
		if !merged {
			cmd.EditSpecs = append(cmd.EditSpecs, EditFileSpec{
				Path:  activeEditPath,
				Hunks: activeEditHunks,
			})
		}
		activeEditPath = ""
		hasActivePath = false
		activeEditHunks = nil
		return nil
	}

	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		if afterDash {
			cmd.Positionals = append(cmd.Positionals, arg)
			continue
		}
		if arg == "--" {
			afterDash = true
			continue
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			cmd.Positionals = append(cmd.Positionals, arg)
			continue
		}

		name, val, hasEq := strings.Cut(arg, "=")
		nextVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(rest) {
				return "", fmt.Errorf("flag %s requires a value", name)
			}
			i++
			return rest[i], nil
		}
		parseBoolFlag := func(defaultVal bool) (bool, error) {
			if !hasEq {
				return defaultVal, nil
			}
			switch strings.ToLower(strings.TrimSpace(val)) {
			case "1", "true", "yes", "on":
				return true, nil
			case "0", "false", "no", "off":
				return false, nil
			default:
				return false, fmt.Errorf("invalid boolean value %q for %s", val, name)
			}
		}

		switch name {
		case "--cwd":
			v, err := nextVal()
			if err != nil {
				return err
			}
			if strings.TrimSpace(v) == "" {
				return fmt.Errorf("--cwd must be a non-empty directory path")
			}
			cmd.Cwd = v
		case "--sandbox-tmp":
			cmd.SandboxTmp = true
		case "--max-chars":
			v, err := nextVal()
			if err != nil {
				return err
			}
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 1 {
				return fmt.Errorf("invalid --max-chars %q", v)
			}
			cmd.MaxChars = n
			cmd.HasMaxChars = true
		case "--json":
			if cmd.JSONRawSet {
				return fmt.Errorf("cannot pass --json more than once")
			}
			v, err := nextVal()
			if err != nil {
				return err
			}
			cmd.JSONRaw = v
			cmd.JSONRawSet = true
			hasJSONInput = true
			jsonSourceCount++
		case "--json-b64":
			if cmd.JSONB64Set {
				return fmt.Errorf("cannot pass --json-b64 more than once")
			}
			v, err := nextVal()
			if err != nil {
				return err
			}
			cmd.JSONB64 = v
			cmd.JSONB64Set = true
			hasJSONInput = true
			jsonSourceCount++
		case "--from-file", "--file":
			if cmd.FromFileSet {
				return fmt.Errorf("cannot pass --from-file/--file more than once")
			}
			v, err := nextVal()
			if err != nil {
				return err
			}
			if strings.TrimSpace(v) == "" {
				return fmt.Errorf("missing file path after %s", name)
			}
			cmd.FromFile = v
			cmd.FromFileSet = true
			hasJSONInput = true
			jsonSourceCount++
		case "--stdin":
			if cmd.Stdin {
				return fmt.Errorf("cannot pass --stdin more than once")
			}
			cmd.Stdin = true
			hasJSONInput = true
			jsonSourceCount++
		default:
			switch cmd.Role {
			case RoleSearch:
				switch name {
				case "--type":
					v, err := nextVal()
					if err != nil {
						return err
					}
					t := strings.ToLower(strings.TrimSpace(v))
					switch t {
					case "text", "regex", "glob", "symbol", "git", "fuzzy", "related":
						cmd.SearchType = t
					default:
						return fmt.Errorf("invalid --type %q (expected text|regex|glob|symbol|git|fuzzy|related)", v)
					}
					hasSearchMods = true
				case "--pattern", "--query", "-q":
					v, err := nextVal()
					if err != nil {
						return err
					}
					cmd.Positionals = append(cmd.Positionals, v)
				case "--path", "-p":
					v, err := nextVal()
					if err != nil {
						return err
					}
					cmd.SearchPath = v
					hasSearchMods = true
				case "--glob", "-g":
					v, err := nextVal()
					if err != nil {
						return err
					}
					cmd.SearchGlob = v
					hasSearchMods = true
				case "--file-type":
					v, err := nextVal()
					if err != nil {
						return err
					}
					cmd.SearchFileType = v
					hasSearchMods = true
				case "--output-mode":
					v, err := nextVal()
					if err != nil {
						return err
					}
					m := strings.ToLower(strings.TrimSpace(v))
					switch m {
					case "content", "files_with_matches", "count":
						cmd.SearchOutputMode = m
					default:
						return fmt.Errorf("invalid --output-mode %q", v)
					}
					hasSearchMods = true
				case "--sort-by":
					v, err := nextVal()
					if err != nil {
						return err
					}
					s := strings.ToLower(strings.TrimSpace(v))
					switch s {
					case "path", "mtime":
						cmd.SearchSortBy = s
					default:
						return fmt.Errorf("invalid --sort-by %q", v)
					}
					hasSearchMods = true
				case "--context", "-C":
					v, err := nextVal()
					if err != nil {
						return err
					}
					n, err := strconv.Atoi(strings.TrimSpace(v))
					if err != nil || n < 0 {
						return fmt.Errorf("invalid %s %q", name, v)
					}
					cmd.SearchContext = n
					cmd.SearchHasContext = true
					hasSearchMods = true
				case "--max-results":
					v, err := nextVal()
					if err != nil {
						return err
					}
					n, err := strconv.Atoi(strings.TrimSpace(v))
					if err != nil || n < 1 {
						return fmt.Errorf("invalid --max-results %q", v)
					}
					cmd.SearchMaxResults = n
					cmd.SearchHasMaxResults = true
					hasSearchMods = true
				case "--ignore-case", "-i":
					cmd.SearchIgnoreCase = true
					hasSearchMods = true
				case "--case-sensitive":
					cmd.SearchCaseSensitive = true
					hasSearchMods = true
				case "--multiline":
					cmd.SearchMultiline = true
					hasSearchMods = true
				case "--enclosing":
					cmd.SearchEnclosing = true
					hasSearchMods = true
				default:
					return fmt.Errorf("unknown flag %q for search", name)
				}

			case RoleSlice:
				switch name {
				case "--outline", "-o":
					v, err := nextVal()
					if err != nil {
						return err
					}
					if strings.TrimSpace(v) == "" {
						return fmt.Errorf("missing file path after %s", name)
					}
					cmd.SliceOutlines = append(cmd.SliceOutlines, v)
					hasSliceFlags = true
				case "--symbol", "-s":
					v, err := nextVal()
					if err != nil {
						return err
					}
					if strings.TrimSpace(v) == "" {
						return fmt.Errorf("missing symbol spec after %s", name)
					}
					cmd.SliceSymbols = append(cmd.SliceSymbols, v)
					hasSliceFlags = true
				case "--mode":
					v, err := nextVal()
					if err != nil {
						return err
					}
					m := strings.ToLower(strings.TrimSpace(v))
					if m != "outline" && m != "skeleton" {
						return fmt.Errorf("invalid --mode %q (expected outline|skeleton)", v)
					}
					cmd.SliceMode = m
				default:
					return fmt.Errorf("unknown flag %q for slice", name)
				}

			case RoleEdit:
				switch name {
				case "--path":
					if err := flushEditFile(); err != nil {
						return err
					}
					v, err := nextVal()
					if err != nil {
						return err
					}
					if strings.TrimSpace(v) == "" {
						return fmt.Errorf("missing file path after --path")
					}
					activeEditPath = v
					hasActivePath = true
					hasInlineEdit = true
				case "--old":
					hasInlineEdit = true
					if !hasActivePath {
						return fmt.Errorf("'--old' requires a preceding '--path <file>'")
					}
					if err := flushHunk(); err != nil {
						return err
					}
					v, err := nextVal()
					if err != nil {
						return err
					}
					pendingHunk = &EditHunkSpec{Target: v}
				case "--new":
					hasInlineEdit = true
					if pendingHunk == nil || pendingHunk.HasRepl {
						return fmt.Errorf("'--new' must follow '--old <target>'")
					}
					v, err := nextVal()
					if err != nil {
						return err
					}
					pendingHunk.Replacement = v
					pendingHunk.HasRepl = true
				case "--replace-all":
					hasInlineEdit = true
					if pendingHunk == nil {
						return fmt.Errorf("'--replace-all' requires an active '--old <target>' hunk")
					}
					b, err := parseBoolFlag(true)
					if err != nil {
						return err
					}
					pendingHunk.ReplaceAll = b
				case "--start-line":
					hasInlineEdit = true
					if pendingHunk == nil {
						return fmt.Errorf("'--start-line' requires an active '--old <target>' hunk")
					}
					v, err := nextVal()
					if err != nil {
						return err
					}
					n, err := strconv.Atoi(strings.TrimSpace(v))
					if err != nil || n < 1 {
						return fmt.Errorf("invalid --start-line %q", v)
					}
					pendingHunk.StartLine = n
				case "--end-line":
					hasInlineEdit = true
					if pendingHunk == nil {
						return fmt.Errorf("'--end-line' requires an active '--old <target>' hunk")
					}
					v, err := nextVal()
					if err != nil {
						return err
					}
					n, err := strconv.Atoi(strings.TrimSpace(v))
					if err != nil || n < 1 {
						return fmt.Errorf("invalid --end-line %q", v)
					}
					pendingHunk.EndLine = n
				case "--diff":
					b, err := parseBoolFlag(true)
					if err != nil {
						return err
					}
					cmd.EditDiff = b
					cmd.EditDiffSet = true
				case "--dry-run":
					b, err := parseBoolFlag(true)
					if err != nil {
						return err
					}
					cmd.EditDryRun = b
					cmd.EditDryRunSet = true
				case "--best-effort":
					b, err := parseBoolFlag(true)
					if err != nil {
						return err
					}
					cmd.EditBestEffort = b
					cmd.EditBestEffortSet = true
				case "--verify":
					v, err := nextVal()
					if err != nil {
						return err
					}
					cmd.EditVerify = v
					cmd.EditVerifySet = true
				case "--verify-timeout":
					v, err := nextVal()
					if err != nil {
						return err
					}
					n, err := strconv.Atoi(strings.TrimSpace(v))
					if err != nil || n < 1 {
						return fmt.Errorf("invalid --verify-timeout %q", v)
					}
					cmd.EditVerifyTimeout = n
				case "--max-verify-chars":
					v, err := nextVal()
					if err != nil {
						return err
					}
					n, err := strconv.Atoi(strings.TrimSpace(v))
					if err != nil || n < 1 {
						return fmt.Errorf("invalid --max-verify-chars %q", v)
					}
					cmd.EditMaxVerifyChars = n
				default:
					return fmt.Errorf("unknown flag %q for edit", name)
				}

			case RoleCheck:
				switch name {
				case "--fail-fast":
					b, err := parseBoolFlag(true)
					if err != nil {
						return err
					}
					cmd.CheckFailFast = b
					cmd.CheckFailFastSet = true
				case "--compact":
					cmd.CheckOutputMode = "compact"
				case "--full":
					cmd.CheckOutputMode = "full"
				case "--output-mode":
					v, err := nextVal()
					if err != nil {
						return err
					}
					m := strings.ToLower(strings.TrimSpace(v))
					if m != "compact" && m != "full" {
						return fmt.Errorf("invalid --output-mode %q (expected compact|full)", v)
					}
					cmd.CheckOutputMode = m
				case "--concurrency":
					v, err := nextVal()
					if err != nil {
						return err
					}
					n, err := strconv.Atoi(strings.TrimSpace(v))
					if err != nil || n < 1 {
						return fmt.Errorf("invalid --concurrency %q", v)
					}
					cmd.CheckConcurrency = n
				case "--timeout":
					v, err := nextVal()
					if err != nil {
						return err
					}
					n, err := strconv.Atoi(strings.TrimSpace(v))
					if err != nil || n < 1 {
						return fmt.Errorf("invalid --timeout %q", v)
					}
					cmd.CheckTimeoutSec = n
				default:
					return fmt.Errorf("unknown flag %q for check", name)
				}
			}
		}
	}

	if cmd.Role == RoleEdit {
		if err := flushEditFile(); err != nil {
			return err
		}
	}

	if jsonSourceCount > 1 {
		return fmt.Errorf("cannot combine --json, --json-b64, --from-file/--file, and --stdin")
	}

	hasInlineOrPositional := len(cmd.Positionals) > 0 || hasInlineEdit || hasSearchMods || hasSliceFlags
	if hasJSONInput && hasInlineOrPositional {
		return fmt.Errorf("cannot combine JSON input (--json/--json-b64/--from-file/--stdin) with inline flags or positional arguments")
	}

	switch cmd.Role {
	case RoleSearch:
		if !hasJSONInput && len(cmd.Positionals) == 0 {
			return fmt.Errorf("search requires a pattern or JSON input (--json/--json-b64/--from-file/--stdin)")
		}
	case RoleSlice:
		if !hasJSONInput && len(cmd.Positionals) == 0 && len(cmd.SliceOutlines) == 0 && len(cmd.SliceSymbols) == 0 {
			return fmt.Errorf("slice requires line range specs, --outline <file>, --symbol <spec>, or JSON input")
		}
	case RoleEdit:
		if len(cmd.EditSpecs) > 0 && len(cmd.Positionals) > 0 {
			return fmt.Errorf("unexpected positional argument %q for edit (use --path <file>)", cmd.Positionals[0])
		}
		if !hasJSONInput && len(cmd.EditSpecs) == 0 {
			if len(cmd.Positionals) > 0 {
				return fmt.Errorf("unexpected positional argument %q for edit (use --path <file>)", cmd.Positionals[0])
			}
			return fmt.Errorf("edit requires --path <file> --old <target> --new <replacement> or JSON input")
		}
	case RoleCheck:
		if !hasJSONInput && len(cmd.Positionals) == 0 {
			return fmt.Errorf("check requires one or more command strings or JSON input")
		}
	}

	return nil
}
