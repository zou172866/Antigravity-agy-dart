package checkid

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

func splitNodeEvalArgs(args []string) (remaining, evalTargets []string) {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			remaining = append(remaining, args[i:]...)
			break
		}
		if tok == "-e" || tok == "-p" || tok == "--eval" || tok == "--print" {
			if i+1 < len(args) {
				if val := strings.TrimSpace(args[i+1]); val != "" {
					evalTargets = append(evalTargets, val)
				}
				i++
			}
			continue
		}
		if eq := strings.IndexByte(tok, '='); eq > 0 {
			flagName := tok[:eq]
			if flagName == "-e" || flagName == "-p" || flagName == "--eval" || flagName == "--print" {
				if val := strings.TrimSpace(tok[eq+1:]); val != "" {
					evalTargets = append(evalTargets, val)
				}
				continue
			}
		}
		remaining = append(remaining, tok)
	}
	return remaining, evalTargets
}

// ResolveClauseCwds walks chained shell clauses (&&, ;, subshell (...)) tracking
// cd, cd -, pushd/popd, Set-Location, and Push-Location/Pop-Location, returning each
// clause with its normalized stage and effective working directory.
func ResolveClauseCwds(cmd, cwd, base string) []ClauseWithCwd {
	resolved, _ := resolveClauseCwds(cmd, cwd, base)
	return resolved
}

func resolveClauseCwds(cmd, cwd, base string) ([]ClauseWithCwd, string) {
	eff := strings.TrimSpace(cwd)
	baseTrim := strings.TrimSpace(base)
	switch {
	case eff == "":
		eff = baseTrim
	case !filepath.IsAbs(eff) && baseTrim != "":
		eff = filepath.Join(baseTrim, eff)
	}
	prevEff := eff
	var dirStack []string
	type subshellState struct {
		eff      string
		prevEff  string
		stackLen int
	}
	var subshells []subshellState

	clauses, _ := SplitShellClauses(strings.TrimSpace(cmd))
	out := make([]ClauseWithCwd, 0, len(clauses))
	for _, c := range clauses {
		openParens, closeParens := countOuterParens(c)
		for p := 0; p < openParens; p++ {
			subshells = append(subshells, subshellState{
				eff:      eff,
				prevEff:  prevEff,
				stackLen: len(dirStack),
			})
		}
		stage := stripSubshellParens(stripEnvPrefix(firstPipeStage(c)))
		out = append(out, ClauseWithCwd{
			Clause: c,
			Stage:  stage,
			Cwd:    eff,
		})
		if stage != "" {
			toks := tokenizeArgs(stage)
			if len(toks) > 0 {
				head := strings.ToLower(toks[0])
				switch {
				case head == "popd" || head == "pop-location":
					if len(dirStack) > 0 {
						prevEff = eff
						eff = dirStack[len(dirStack)-1]
						dirStack = dirStack[:len(dirStack)-1]
					}
				case (head == "cd" || head == "chdir" || head == "set-location" || head == "sl") && len(toks) >= 2 && toks[1] == "-":
					if prevEff != "" {
						eff, prevEff = prevEff, eff
					}
				default:
					if dir, ok := ExtractCdTarget(stage); ok {
						if head == "pushd" || head == "push-location" {
							dirStack = append(dirStack, eff)
						}
						prevEff = eff
						dir = normalizeCheckPath(dir)
						dir = strings.ReplaceAll(dir, "\\", string(filepath.Separator))
						if filepath.IsAbs(dir) {
							eff = filepath.Clean(dir)
						} else if eff != "" {
							eff = filepath.Clean(filepath.Join(eff, dir))
						} else {
							eff = filepath.Clean(dir)
						}
					}
				}
			}
		}
		for p := 0; p < closeParens && len(subshells) > 0; p++ {
			st := subshells[len(subshells)-1]
			subshells = subshells[:len(subshells)-1]
			eff = st.eff
			prevEff = st.prevEff
			if st.stackLen <= len(dirStack) {
				dirStack = dirStack[:st.stackLen]
			}
		}
	}
	return out, eff
}

// ResolveCommandCwd resolves cd/pushd/popd/Set-Location/Push-Location/Pop-Location
// transitions across chained clauses up to the selected check command, relative to cwd/base.
func ResolveCommandCwd(cmd, cwd, base string) string {
	resolved, finalEff := resolveClauseCwds(cmd, cwd, base)
	lastVerifyIdx := -1
	lastNonSetupIdx := -1
	for i, item := range resolved {
		if item.Stage == "" || isSetupClause(item.Stage) {
			continue
		}
		lastNonSetupIdx = i
		if IsRealVerifyCommand(item.Stage) {
			lastVerifyIdx = i
		}
	}
	chosenIdx := lastNonSetupIdx
	if lastVerifyIdx >= 0 {
		chosenIdx = lastVerifyIdx
	}
	if chosenIdx >= 0 && chosenIdx < len(resolved) {
		return resolved[chosenIdx].Cwd
	}
	return finalEff
}

func hasNoDotDot(p string) bool {
	return !slices.Contains(strings.Split(p, "/"), "..")
}

func checkTargetCovers(passTarget, failTarget, directory string) bool {
	if passTarget == "" || failTarget == "" {
		return false
	}
	if passTarget == failTarget {
		return true
	}
	if typedTargetPrefixRE.MatchString(passTarget) || typedTargetPrefixRE.MatchString(failTarget) {
		return false
	}
	pBase, pSub := splitCheckTargetSubSelector(passTarget)
	fBase, fSub := splitCheckTargetSubSelector(failTarget)
	if pSub != "" {
		if fSub == "" {
			return false
		}
		if pSub != fSub && !strings.HasPrefix(fSub, pSub+"::") {
			return false
		}
	}
	if pBase == fBase {
		return true
	}
	if pSub == "" && strings.HasPrefix(fBase, pBase+"/") && hasNoDotDot(fBase) {
		return true
	}
	if directory != "" {
		pNative := filepath.FromSlash(pBase)
		fNative := filepath.FromSlash(fBase)
		pAbs := filepath.IsAbs(pNative)
		fAbs := filepath.IsAbs(fNative)
		if pAbs != fAbs {
			absNorm := strings.ReplaceAll(pBase, "\\", "/")
			relNorm := strings.ReplaceAll(fBase, "\\", "/")
			if fAbs {
				absNorm, relNorm = relNorm, absNorm
			}
			if strings.HasSuffix(absNorm, "/"+relNorm) {
				basePart := absNorm[:len(absNorm)-len(relNorm)]
				if CheckDirectoryKey(basePart, "") == directory {
					return true
				}
			}
		}
	}
	return false
}

func isOrderSensitiveRunner(tool string) bool {
	switch tool {
	case "node", "go-run", "deno-run", "python", "python3", "py", "tsx", "ts-node", "ruby", "perl", "bash", "sh", "pwsh", "powershell":
		return true
	}
	return false
}

func areCheckToolsCompatibleForBroadPass(pass, fail Identity) bool {
	if pass.Tool == fail.Tool {
		return true
	}
	if pass.Kind == "test" && pass.Tool == "pkg-test" {
		return jsTestTools[fail.Tool]
	}
	if pass.Kind == "build" && pass.Tool == "pkg-build" {
		return fail.Tool == "pkg-build" ||
			strings.HasSuffix(fail.Tool, "-build") ||
			fail.Tool == "webpack" ||
			fail.Tool == "rollup" ||
			fail.Tool == "esbuild" ||
			fail.Tool == "tsup"
	}
	return false
}

// DoesPassResolveFailure reports whether a passing check identity resolves a prior failing identity.
func DoesPassResolveFailure(pass, fail Identity) bool {
	if fail.IsMissingSummary {
		return false
	}
	if pass.Kind != "" && fail.Kind != "" && pass.Kind != fail.Kind {
		return false
	}
	dir := CheckDirectory(pass.CheckKey)
	if dir != CheckDirectory(fail.CheckKey) {
		return false
	}
	if pass.CheckKey != "" && pass.CheckKey == fail.CheckKey {
		return true
	}
	if IsDartTool(fail.Tool) {
		if pass.Tool != fail.Tool || len(fail.PathTargets) == 0 {
			return false
		}
		for _, file := range fail.PathTargets {
			covered := false
			for _, p := range pass.PathTargets {
				if p != "" && (p == file || strings.HasPrefix(file, p+"/")) {
					covered = true
					break
				}
			}
			if !covered {
				return false
			}
		}
		return true
	}
	for _, s := range fail.ScopeSelectors {
		if scopeBoundaryPrefixRE.MatchString(s) && !slices.Contains(pass.ScopeSelectors, s) {
			return false
		}
	}
	if pass.IsBroad {
		return areCheckToolsCompatibleForBroadPass(pass, fail)
	}
	if fail.IsBroad {
		return false
	}
	if pass.Tool != fail.Tool && pass.Tool != "named" && fail.Tool != "named" {
		return false
	}
	if pass.Tool == fail.Tool && isOrderSensitiveRunner(pass.Tool) &&
		pass.Subcommand != "" && fail.Subcommand != "" && pass.Subcommand != fail.Subcommand {
		return false
	}
	if len(pass.Filters) > 0 {
		if len(pass.Filters) != len(fail.Filters) {
			return false
		}
		for _, pf := range pass.Filters {
			if !slices.Contains(fail.Filters, pf) {
				return false
			}
		}
	}
	for _, ps := range pass.ScopeSelectors {
		if !slices.Contains(fail.ScopeSelectors, ps) {
			return false
		}
	}
	for _, fs := range fail.ScopeSelectors {
		if scriptOrNamePrefixRE.MatchString(fs) && !slices.Contains(pass.ScopeSelectors, fs) {
			return false
		}
	}
	if len(pass.PathTargets) > 0 {
		if len(fail.PathTargets) == 0 {
			return false
		}
		for _, ft := range fail.PathTargets {
			covered := false
			for _, pt := range pass.PathTargets {
				if checkTargetCovers(pt, ft, dir) {
					covered = true
					break
				}
			}
			if !covered {
				return false
			}
		}
	}
	if len(fail.PathTargets) == 0 && len(fail.ScopeSelectors) == 0 && len(fail.Filters) == 0 {
		return false
	}
	return true
}

// IsSelectionKey reports whether key uses the exact SHA-256 selection:<64hex> format.
func IsSelectionKey(key string) bool {
	return selectionKeyRE.MatchString(key)
}

// LossyLegacyKey reports whether key comes from a pre-v1.22.6 format that may have lost selectors or config flags.
func LossyLegacyKey(key string) bool {
	return !IsSelectionKey(key) && lossyLegacyKeyRE.MatchString(key)
}

// CheckFileScope computes an opaque file-scope proof independent of filter patterns or truncated displays.
func CheckFileScope(id Identity) string {
	if len(id.PathTargets) == 0 {
		return ""
	}
	payload := []any{
		id.Kind,
		id.Tool,
		CheckDirectory(id.CheckKey),
		nonNilSlice(id.ScopeSelectors),
		nonNilSlice(id.PathTargets),
	}
	return sha256Hex(jsonCompactNoEscape(payload))
}

// NeedsSingleEvidence reports whether a single stored failure requires full-command transcript recovery.
func NeedsSingleEvidence(f FailureRef) bool {
	if f.CheckKey == "" || f.MissingDetails || f.FileScope != "" || !LossyLegacyKey(f.CheckKey) {
		return false
	}
	size := len(f.Command)
	return size >= 509 && size <= 512 && !strings.Contains(f.Command, "…"+sha256Hex(f.CheckKey)[:8]+"…")
}

// LegacyIdentity re-keys a complete command only when it reproduces the known stored legacy key.
func LegacyIdentity(key, kind, name, command string, limit int) (Identity, bool) {
	if command == "" || len(command) >= limit-3 {
		return Identity{}, false
	}
	safeKind := strings.TrimSpace(kind)
	if safeKind == "" {
		safeKind = ClassifyVerificationKind(name + " " + command)
	}
	cwdKey := CheckDirectory(key)
	current := ExtractCheckIdentityWithOptions(safeKind, name, command, ExtractOptions{CwdKey: cwdKey})
	isOldDart := IsDartTool(current.Tool) && !strings.Contains(key, ":suite:") &&
		strings.HasPrefix(key, cwdKey+safeKind+":"+current.Tool+":")
	if isOldDart || current.CheckKey == key {
		return current, true
	}
	legacyScope := ExtractCheckIdentityWithOptions(safeKind, name, command, ExtractOptions{CwdKey: cwdKey, LegacyScope: true})
	if legacyScope.CheckKey == key {
		return current, true
	}
	if !IsSelectionKey(key) {
		legacySel := ExtractCheckIdentityWithOptions(safeKind, name, command, ExtractOptions{CwdKey: cwdKey, LegacySelection: true, LegacyScope: true})
		if legacySel.CheckKey == key {
			return current, true
		}
	}
	return Identity{}, false
}

// LegacyBatchSignature builds the canonical deduplication key for a missing-details batch.
func LegacyBatchSignature(batchKeys []string, batchCommands []BatchCommandRef, batchTotalCount, missingFailureCount int) string {
	cmds := make([][]string, 0, len(batchCommands))
	for _, c := range batchCommands {
		cmds = append(cmds, []string{c.Name, strings.TrimSpace(c.Command)})
	}
	payload := []any{
		nonNilSlice(batchKeys),
		cmds,
		batchTotalCount,
		missingFailureCount,
	}
	return jsonCompactNoEscape(payload)
}

func legacyBatchMembers(key string, commands []BatchCommandRef) []Identity {
	var out []Identity
	for _, c := range commands {
		if id, ok := LegacyIdentity(key, c.Kind, c.Name, c.Command, 120); ok {
			out = append(out, id)
		}
	}
	return out
}

// NeedsDirectoryEvidence reports whether two directories in a v1.22.6 batch shared a key suffix
// such that one preview cannot disambiguate which directory owned the scoped command.
func NeedsDirectoryEvidence(batchKeys []string, batchCommands []BatchCommandRef) bool {
	if len(batchKeys) < 2 || len(batchCommands) == 0 {
		return false
	}
	suffixes := make([]string, len(batchKeys))
	counts := make(map[string]int, len(batchKeys))
	for i, k := range batchKeys {
		suf := k[len(CheckDirectory(k)):]
		suffixes[i] = suf
		counts[suf]++
	}
	repeated := make(map[string]bool)
	for suf, n := range counts {
		if n > 1 {
			repeated[suf] = true
		}
	}
	if len(repeated) == 0 {
		return false
	}
	type unmatchedEntry struct {
		prior   string
		clipped bool
	}
	var unmatched []unmatchedEntry
	for _, c := range batchCommands {
		if c.Command == "" {
			continue
		}
		kind := c.Kind
		if kind == "" {
			kind = ClassifyVerificationKind(c.Name + " " + c.Command)
		}
		key := ExtractCheckIdentity(kind, c.Name, c.Command).CheckKey
		matched := false
		for i, suf := range suffixes {
			if suf == key {
				suffixes = append(suffixes[:i], suffixes[i+1:]...)
				matched = true
				break
			}
		}
		if !matched {
			prior := ExtractCheckIdentityWithOptions(kind, c.Name, c.Command, ExtractOptions{LegacyScope: true}).CheckKey
			if prior != key {
				unmatched = append(unmatched, unmatchedEntry{
					prior:   prior,
					clipped: len(c.Command) >= 117,
				})
			}
		}
	}
	for _, key := range suffixes {
		if !repeated[key] {
			continue
		}
		for _, u := range unmatched {
			if (u.clipped && strings.HasPrefix(key, u.prior)) || (!u.clipped && key == u.prior) {
				return true
			}
		}
	}
	return false
}

// NeedsBatchEvidence reports whether a missing-details batch requires transcript receipt recovery.
func NeedsBatchEvidence(batchKeys []string, batchCommands []BatchCommandRef, scopedBatch bool) bool {
	if NeedsDirectoryEvidence(batchKeys, batchCommands) {
		return true
	}
	if scopedBatch || len(batchKeys) == 0 || len(batchCommands) == 0 {
		return false
	}
	hasLong := false
	for _, c := range batchCommands {
		if len(c.Command) >= 117 {
			hasLong = true
			break
		}
	}
	if !hasLong {
		return false
	}
	for _, key := range batchKeys {
		if LossyLegacyKey(key) && !strings.Contains(key, ":suite:") {
			anyMatch := false
			for _, c := range batchCommands {
				if _, ok := LegacyIdentity(key, c.Kind, c.Name, c.Command, 120); ok {
					anyMatch = true
					break
				}
			}
			if !anyMatch {
				return true
			}
		}
	}
	return false
}

// HasLegacyChecks reports whether any failure entry requires historical transcript evidence.
func HasLegacyChecks(failures []FailureRef, forRetry bool) bool {
	for _, item := range failures {
		if item.MissingDetails {
			if forRetry && NeedsBatchEvidence(item.BatchKeys, item.BatchCommands, item.ScopedBatch) {
				return true
			}
		} else if NeedsSingleEvidence(item) {
			return true
		}
	}
	return false
}

// StoredFailureKey computes the deduplication key for a stored failure entry,
// re-authenticating complete batch members even when ScopedBatch is true.
func StoredFailureKey(f FailureRef, id Identity) string {
	key := f.CheckKey
	if NeedsSingleEvidence(f) {
		return jsonCompactNoEscape([]string{key, f.Command})
	}
	if f.MissingDetails {
		if len(f.BatchKeys) == 0 {
			return key
		}
		if len(f.BatchIdentities) == 0 && NeedsBatchEvidence(f.BatchKeys, f.BatchCommands, f.ScopedBatch) {
			return LegacyBatchSignature(f.BatchKeys, f.BatchCommands, f.BatchTotalCount, f.MissingFailureCount)
		}
		var batchKeys []string
		if len(f.BatchIdentities) > 0 {
			batchKeys = make([]string, 0, len(f.BatchIdentities))
			for _, bid := range f.BatchIdentities {
				batchKeys = append(batchKeys, bid.CheckKey)
			}
		} else {
			batchKeys = make([]string, 0, len(f.BatchKeys))
			for _, k := range f.BatchKeys {
				matches := legacyBatchMembers(k, f.BatchCommands)
				if len(matches) == 1 {
					batchKeys = append(batchKeys, matches[0].CheckKey)
				} else {
					batchKeys = append(batchKeys, k)
				}
			}
		}
		return ExtractCheckIdentityWithOptions(f.Kind, "", "", ExtractOptions{
			MissingDetails: true,
			BatchKeys:      batchKeys,
		}).CheckKey
	}
	if key == "" || (id.CheckKey != "" && key == id.CheckKey) {
		return key
	}
	if leg, ok := LegacyIdentity(key, f.Kind, f.Name, f.Command, 512); ok {
		return leg.CheckKey
	}
	return key
}

// ExtractBatchCheckIdentities extracts normalized identities and sorted batch keys for commands.
func ExtractBatchCheckIdentities(commands []BatchCommandRef, opts ExtractOptions) ([]Identity, []string) {
	seen := make(map[string]bool)
	var ids []Identity
	var keys []string
	for _, c := range commands {
		name := StripCheckDurationSuffix(c.Name)
		cmd := strings.TrimSpace(c.Command)
		if name == "" && cmd == "" {
			continue
		}
		kind := c.Kind
		if kind == "" {
			kind = ClassifyVerificationKind(name + " " + cmd)
		}
		itemOpts := opts
		if c.CwdKey != "" {
			itemOpts.CwdKey = c.CwdKey
		}
		id := ExtractCheckIdentityWithOptions(kind, name, cmd, itemOpts)
		if id.CheckKey != "" && !seen[id.CheckKey] {
			seen[id.CheckKey] = true
			ids = append(ids, id)
			keys = append(keys, id.CheckKey)
		}
	}
	sort.Strings(keys)
	return ids, keys
}

// CoversIdentity reports whether any passing identity in passes covers storedKey or id.
func CoversIdentity(passes []Identity, storedKey string, id Identity) bool {
	if storedKey != "" && id.CheckKey != storedKey {
		for _, p := range passes {
			if p.CheckKey == storedKey {
				return true
			}
		}
		return false
	}
	for _, p := range passes {
		if DoesPassResolveFailure(p, id) {
			return true
		}
	}
	return false
}

// DoesBatchPassResolveMissingFailure reports whether passBatchIds covers every member of a missing-details batch.
func DoesBatchPassResolveMissingFailure(passBatchIds []Identity, f FailureRef) bool {
	if len(passBatchIds) == 0 {
		return false
	}
	if len(f.BatchIdentities) == 0 && NeedsBatchEvidence(f.BatchKeys, f.BatchCommands, f.ScopedBatch) {
		return false
	}
	var ids []Identity
	if len(f.BatchIdentities) > 0 {
		ids = f.BatchIdentities
	} else {
		ids, _ = ExtractBatchCheckIdentities(f.BatchCommands, ExtractOptions{})
	}
	byKey := make(map[string]Identity, len(ids))
	for _, id := range ids {
		byKey[id.CheckKey] = id
	}
	var keys []string
	if len(f.BatchIdentities) > 0 || len(f.BatchKeys) == 0 {
		for k := range byKey {
			keys = append(keys, k)
		}
		sort.Strings(keys)
	} else {
		keys = f.BatchKeys
	}
	if len(keys) == 0 || len(keys) < f.BatchTotalCount {
		return false
	}
	for _, key := range keys {
		dir := CheckDirectory(key)
		id, hasID := byKey[key]
		if !hasID && dir != "" {
			if display, ok := byKey[key[len(dir):]]; ok {
				display.CheckKey = key
				id = display
				hasID = true
			}
		}
		if hasID || len(f.BatchIdentities) > 0 {
			if !CoversIdentity(passBatchIds, key, id) {
				return false
			}
			continue
		}
		prior := legacyBatchMembers(key, f.BatchCommands)
		if len(prior) > 0 {
			if len(prior) != 1 || !CoversIdentity(passBatchIds, "", prior[0]) {
				return false
			}
			continue
		}
		if !CoversIdentity(passBatchIds, key, Identity{}) {
			return false
		}
	}
	return true
}

// IsAdhocProbe reports whether a failure represents an explicit ad-hoc probe rather than a real check suite.
func IsAdhocProbe(kind, name, command string, missingDetails, afterSuite bool) bool {
	if name == "" || command == "" || name == command || missingDetails || kind == "build" || len(command) >= 140 {
		return false
	}
	explicit := adhocProbeNameRE.MatchString(name)
	validation := afterSuite && adhocValidationNameRE.MatchString(name)
	return (explicit || validation) && !IsRealVerifyCommand(command)
}

// CheckResolution returns a predicate indicating whether passes resolve a given failure.
func CheckResolution(passes []Identity, batch bool) func(FailureRef) bool {
	var suites []Identity
	for _, p := range passes {
		if (p.Kind == "" || p.Kind == "test") && p.IsBroad && testSuites[p.Tool] {
			suites = append(suites, p)
		}
	}
	var fileScopes map[string]bool
	return func(f FailureRef) bool {
		if f.MissingDetails {
			return batch && DoesBatchPassResolveMissingFailure(passes, f)
		}
		if f.FileScope != "" {
			if fileScopes == nil {
				fileScopes = make(map[string]bool)
				for _, p := range passes {
					if len(p.Filters) == 0 {
						if fs := CheckFileScope(p); fs != "" {
							fileScopes[fs] = true
						}
					}
				}
			}
			if fileScopes[f.FileScope] {
				return true
			}
		}
		cwdKey := CheckDirectory(f.CheckKey)
		for _, s := range suites {
			if CheckDirectory(s.CheckKey) == cwdKey && IsAdhocProbe(f.Kind, f.Name, f.Command, f.MissingDetails, true) {
				return true
			}
		}
		kind := f.Kind
		if kind == "" {
			kind = "test"
		}
		id := ExtractCheckIdentityWithOptions(kind, f.Name, f.Command, ExtractOptions{CwdKey: cwdKey})
		storedKey := StoredFailureKey(f, id)
		if storedKey != "" && id.CheckKey != storedKey && isTruncatedKeyResolvedByBroadPass(passes, kind, f) {
			return true
		}
		return CoversIdentity(passes, storedKey, id)
	}
}

// isTruncatedKeyResolvedByBroadPass handles commands shortened by redactAndPreviewCmd
// (marked with "…<sha256(checkKey)[:8]>…") so an unfiltered broad pass for the same
// directory/kind/tool still clears them when no scope-boundary selector is present.
func isTruncatedKeyResolvedByBroadPass(passes []Identity, kind string, f FailureRef) bool {
	if f.MissingDetails || f.CheckKey == "" || LossyLegacyKey(f.CheckKey) {
		return false
	}
	if !strings.Contains(f.Command, "…"+sha256Hex(f.CheckKey)[:8]+"…") {
		return false
	}
	rest := strings.TrimPrefix(f.CheckKey, CheckDirectory(f.CheckKey))
	parts := strings.SplitN(rest, ":", 3)
	if len(parts) < 3 {
		return false
	}
	keyKind, keyTool, keyTarget := parts[0], parts[1], parts[2]
	if keyTool == "" || strings.HasPrefix(keyTarget, "selection:") {
		return false
	}
	for _, seg := range strings.Split(keyTarget, "|") {
		if scopeBoundaryPrefixRE.MatchString(seg) {
			return false
		}
	}
	failStub := Identity{Kind: keyKind, Tool: keyTool}
	if failStub.Kind == "" {
		failStub.Kind = kind
	}
	dir := CheckDirectory(f.CheckKey)
	for _, p := range passes {
		if !p.IsBroad {
			continue
		}
		if p.Kind != "" && failStub.Kind != "" && p.Kind != failStub.Kind {
			continue
		}
		if CheckDirectory(p.CheckKey) != dir {
			continue
		}
		if areCheckToolsCompatibleForBroadPass(p, failStub) {
			return true
		}
	}
	return false
}
