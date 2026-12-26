package handoff

import (
	"agy-dart/internal/checkid"
	"agy-dart/internal/identity"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
	"encoding/json"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func extractLegacyStepText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, item := range x {
			if s := extractLegacyStepText(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if s, ok := x["text"].(string); ok {
			return s
		}
		if s, ok := x["content"].(string); ok {
			return s
		}
		if s, ok := x["output"].(string); ok {
			return s
		}
	}
	return ""
}

func firstNonEmptyLine(s string) string {
	for _, ln := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n") {
		if tr := strings.TrimSpace(ln); tr != "" {
			return tr
		}
	}
	return ""
}

func legacyResolveDir(base, sub string) string {
	cur := base
	if sub != "" {
		if filepath.IsAbs(sub) || cur == "" {
			cur = sub
		} else {
			cur = filepath.Join(cur, sub)
		}
	}
	return cur
}

func legacyFailureToRef(f store.UnresolvedFailure) checkid.FailureRef {
	cmds := make([]checkid.BatchCommandRef, 0, len(f.BatchCommands))
	for _, bc := range f.BatchCommands {
		cmds = append(cmds, checkid.BatchCommandRef{
			Kind:    checkid.ClassifyVerificationKind(bc.Name + " " + bc.Command),
			Name:    bc.Name,
			Command: bc.Command,
		})
	}
	return checkid.FailureRef{
		Kind:                f.Kind,
		Name:                f.Name,
		Command:             f.Command,
		CheckKey:            f.CheckKey,
		MissingDetails:      f.MissingDetails,
		FileScope:           f.FileScope,
		ScopedBatch:         f.ScopedBatch,
		BatchTotalCount:     f.BatchTotalCount,
		MissingFailureCount: f.MissingFailureCount,
		BatchKeys:           f.BatchKeys,
		BatchCommands:       cmds,
	}
}

func hasDirectoryEvidenceNeed(cp store.SessionCheckpoint) bool {
	for _, slot := range []*store.VerificationSlot{cp.LastTest, cp.LastBuild} {
		if slot == nil {
			continue
		}
		for _, f := range slot.UnresolvedFailures {
			if f.MissingDetails {
				ref := legacyFailureToRef(f)
				if checkid.NeedsDirectoryEvidence(ref.BatchKeys, ref.BatchCommands) {
					return true
				}
			}
		}
	}
	return false
}

func buildLegacyCandidate(rec legacyFailureRec, receipt legacyReceiptInfo, forRetry bool) (legacyCandidateEntry, bool) {
	if rec.missingDetails {
		if !forRetry || len(receipt.commands) == 0 || len(receipt.commands) != rec.batchTotalCount {
			return legacyCandidateEntry{}, false
		}
		redacted := make([]checkid.BatchCommandRef, len(receipt.commands))
		for i, c := range receipt.commands {
			rName, _ := security.Redact(c.Name)
			rCmd, _ := security.Redact(c.Command)
			redacted[i] = checkid.BatchCommandRef{
				Kind:    c.Kind,
				Name:    strings.TrimSpace(rName),
				Command: strings.TrimSpace(rCmd),
				CwdKey:  c.CwdKey,
			}
		}
		_, scopedKeys := checkid.ExtractBatchCheckIdentities(redacted, checkid.ExtractOptions{LegacyScope: true})
		// Match upstream old.batchCommands structure without overwriting CwdKey on preview.
		oldCmds := make([]checkid.BatchCommandRef, len(redacted))
		for i, c := range redacted {
			oldCmds[i] = checkid.BatchCommandRef{
				Kind:    c.Kind,
				Name:    utf8cap.Truncate(checkid.StripCheckDurationSuffix(c.Name), 60),
				Command: strings.TrimSpace(utf8cap.Truncate(c.Command, 120)),
			}
		}
		directoryOnly := checkid.NeedsDirectoryEvidence(scopedKeys, oldCmds)
		oldKeys := scopedKeys
		if !directoryOnly {
			_, oldKeys = checkid.ExtractBatchCheckIdentities(redacted, checkid.ExtractOptions{LegacySelection: true, LegacyScope: true})
		}
		if len(oldCmds) != rec.batchTotalCount || (!directoryOnly && !checkid.NeedsBatchEvidence(oldKeys, oldCmds, false)) {
			return legacyCandidateEntry{}, false
		}
		batchIDs, batchKeys := checkid.ExtractBatchCheckIdentities(redacted, checkid.ExtractOptions{})
		hiddenOption := false
		for i, c := range redacted {
			tailStart := len(strings.TrimRight(oldCmds[i].Command, " \t\r\n"))
			if tailStart < len(c.Command) && reLegacyHiddenFlag.MatchString(c.Command[tailStart:]) {
				hiddenOption = true
				break
			}
		}
		mfc := rec.missingFailureCount
		if mfc <= 0 {
			mfc = rec.batchTotalCount
		}
		key := checkid.LegacyBatchSignature(oldKeys, oldCmds, rec.batchTotalCount, mfc)
		return legacyCandidateEntry{
			key:             key,
			scope:           jsonCompactNoEscapeLocal(batchKeys),
			batchIdentities: batchIDs,
			hiddenOption:    hiddenOption,
		}, true
	}
	cwdKey := checkid.CheckDirectory(rec.checkKey)
	if cwdKey == "" || len(rec.command) < 509 {
		return legacyCandidateEntry{}, false
	}
	scope, _ := security.Redact(rec.command)
	legacy := checkid.ExtractCheckIdentityWithOptions(rec.kind, rec.name, scope, checkid.ExtractOptions{
		CwdKey:          cwdKey,
		LegacySelection: true,
		LegacyScope:     true,
	})
	key := jsonCompactNoEscapeLocal([]string{legacy.CheckKey, rec.name, utf8cap.Truncate(scope, 512)})
	return legacyCandidateEntry{
		key:   key,
		scope: scope,
	}, true
}

func confirmsSelector(id checkid.Identity, line, preview string) bool {
	if line == "" {
		return false
	}
	words := make(map[string]bool)
	for _, w := range reLegacyWordToken.FindAllString(line, -1) {
		words[w] = true
	}
	for _, filter := range id.Filters {
		if !strings.HasPrefix(filter, "[") {
			continue
		}
		var pair []string
		if json.Unmarshal([]byte(filter), &pair) != nil || len(pair) < 2 {
			continue
		}
		for _, seg := range strings.Split(pair[1], "|") {
			if seg != "" && words[seg] && !strings.Contains(preview, seg) {
				return true
			}
		}
	}
	return false
}

func scanLegacyTranscript(steps []map[string]any, convID, workspaceCwd string) (attempts []struct {
	rec     legacyFailureRec
	receipt legacyReceiptInfo
}, pending map[int]bool) {
	type pendingCall struct {
		name     string
		args     map[string]any
		launched int64
		hasAt    bool
	}
	pendingCalls := make(map[string]pendingCall)
	// Precompute next human USER_INPUT timestamp after each step index.
	nextUserTs := make([]int64, len(steps))
	hasNextUser := make([]bool, len(steps))
	var seenTs int64
	var hasSeen bool
	for i := len(steps) - 1; i >= 0; i-- {
		nextUserTs[i] = seenTs
		hasNextUser[i] = hasSeen
		m := steps[i]
		if !stepBelongsToConv(m, convID) || transcript.IsNonHumanSourceStep(m) {
			continue
		}
		tUpper := strings.TrimPrefix(strings.ToUpper(strAny(m["type"])), "CORTEX_STEP_TYPE_")
		role := strings.ToLower(strAny(m["role"]))
		if tUpper == "USER_INPUT" || (tUpper == "" && role == "user") {
			if ts, ok := parseStepTimeMs(m); ok {
				seenTs = ts
				hasSeen = true
			}
		}
	}

	type activeFail struct {
		rec legacyFailureRec
	}
	slots := make(map[string]activeFail)
	seq := 0
	missingSeq := 0

	resolvePass := func(passID checkid.Identity) {
		for k, af := range slots {
			if af.rec.missingDetails {
				continue
			}
			slotID := checkid.ExtractCheckIdentityWithCwd(af.rec.kind, af.rec.name, af.rec.command, checkid.CheckDirectory(af.rec.checkKey))
			slotID.CheckKey = af.rec.checkKey
			if checkid.DoesPassResolveFailure(passID, slotID) {
				delete(slots, k)
			}
		}
	}

	for stepIdx, m := range steps {
		if !stepBelongsToConv(m, convID) {
			continue
		}
		tUpper := strings.TrimPrefix(strings.ToUpper(strAny(m["type"])), "CORTEX_STEP_TYPE_")
		if tUpper == "PLANNER_RESPONSE" {
			launchedAt, hasLaunched := parseStepTimeMs(m)
			if calls, ok := m["tool_calls"].([]any); ok {
				for _, item := range calls {
					cm, _ := item.(map[string]any)
					if cm == nil {
						continue
					}
					cid := toolCallID(cm)
					bare, args := unwrapLegacyToolCall(cm)
					if cid != "" && bare != "" {
						pendingCalls[cid] = pendingCall{
							name:     bare,
							args:     args,
							launched: launchedAt,
							hasAt:    hasLaunched,
						}
					}
				}
			}
			continue
		}
		if tUpper != "TOOL_RESULT" && tUpper != "GENERIC" {
			continue
		}
		cid := stepCallID(m)
		pc, ok := pendingCalls[cid]
		if !ok {
			continue
		}
		delete(pendingCalls, cid)

		output := extractLegacyStepText(m["content"])
		if output == "" {
			output = extractLegacyStepText(m["output"])
		}
		if output == "" {
			continue
		}
		resAt, hasResAt := parseStepTimeMs(m)
		callCwd := workspaceCwd
		if pc.args != nil {
			if ac := strAny(pc.args["cwd"]); ac != "" {
				callCwd = legacyResolveDir(workspaceCwd, ac)
			}
		}
		bare := pc.name
		if bare == "apply_edits" || strings.HasSuffix(bare, "_apply_edits") {
			if pc.args == nil {
				continue
			}
			var vCmd, vSubCwd string
			switch v := pc.args["verify"].(type) {
			case string:
				vCmd = strings.TrimSpace(v)
			case map[string]any:
				vCmd = strings.TrimSpace(strAny(v["command"]))
				vSubCwd = strings.TrimSpace(strAny(v["cwd"]))
			}
			if vCmd == "" {
				continue
			}
			bm := reLegacyApplyVerifyBanner.FindStringSubmatchIndex(output)
			if len(bm) < 4 {
				continue
			}
			status := strings.ToUpper(output[bm[2]:bm[3]])
			vCwd := legacyResolveDir(callCwd, vSubCwd)
			effCwd := checkid.ResolveCommandCwd(vCmd, vCwd, workspaceCwd)
			cwdKey := checkid.CheckDirectoryKey(effCwd, workspaceCwd)
			kind := checkid.ClassifyVerificationKind(vCmd)
			redactedVCmd, _ := security.Redact(vCmd)
			id := checkid.ExtractCheckIdentityWithCwd(kind, "", redactedVCmd, cwdKey)
			seq++
			if status == "PASS" {
				resolvePass(id)
				delete(slots, id.CheckKey)
			} else if status == "FAIL" {
				one := 1
				excerpt := strings.TrimSpace(output[bm[1]:])
				rec := legacyFailureRec{
					kind:         kind,
					name:         utf8cap.Truncate(vCmd, 80),
					command:      vCmd,
					checkKey:     id.CheckKey,
					exitCode:     &one,
					errorExcerpt: excerpt,
					atMs:         pc.launched,
					hasAt:        pc.hasAt,
					seq:          seq,
				}
				slots[id.CheckKey] = activeFail{rec: rec}
				attempts = append(attempts, struct {
					rec     legacyFailureRec
					receipt legacyReceiptInfo
				}{
					rec: rec,
					receipt: legacyReceiptInfo{
						atMs:       resAt,
						hasAt:      hasResAt,
						nextTurnAt: nextUserTs[stepIdx],
						hasNext:    hasNextUser[stepIdx],
					},
				})
			}
			continue
		}

		if bare == "run_checks" || strings.HasSuffix(bare, "_run_checks") {
			if pc.args == nil {
				continue
			}
			var rawCmds []any
			switch rc := pc.args["commands"].(type) {
			case []any:
				rawCmds = rc
			case string:
				_ = json.Unmarshal([]byte(rc), &rawCmds)
			}
			specs := make([]checkid.RunCheckCommandSpec, 0, len(rawCmds))
			cmdRefs := make([]checkid.BatchCommandRef, 0, len(rawCmds))
			distinctDirs := make(map[string]bool)
			for idx, item := range rawCmds {
				var name, cmd, subCwd string
				switch v := item.(type) {
				case string:
					cmd = strings.TrimSpace(v)
				case map[string]any:
					name = strAny(v["name"])
					cmd = strAny(v["command"])
					subCwd = strAny(v["cwd"])
				}
				if name == "" && cmd == "" {
					continue
				}
				if name == "" {
					name = "check-" + strconv.Itoa(idx+1)
				}
				cDir := legacyResolveDir(callCwd, subCwd)
				effCwd := checkid.ResolveCommandCwd(cmd, cDir, workspaceCwd)
				ck := checkid.CheckDirectoryKey(effCwd, workspaceCwd)
				distinctDirs[ck] = true
				specs = append(specs, checkid.RunCheckCommandSpec{Name: name, Command: cmd, CwdKey: ck})
				cmdRefs = append(cmdRefs, checkid.BatchCommandRef{
					Kind:    checkid.ClassifyVerificationKind(name + " " + cmd),
					Name:    name,
					Command: cmd,
					CwdKey:  ck,
				})
			}
			blocks := checkid.ParseRunCheckBlocks(output, specs)
			ordered := len(blocks) == len(specs) && len(specs) > 0 && len(distinctDirs) > 1
			bound := checkid.BindCheckResults(specs, blocks, ordered)
			var batchPassIDs []checkid.Identity
			allPassed := false
			failedInHeader := 0
			if hm := reLegacyChecksHeader.FindStringSubmatch(strings.TrimSpace(output)); len(hm) == 4 {
				passedH, _ := strconv.Atoi(hm[1])
				totalH, _ := strconv.Atoi(hm[2])
				if hm[3] != "" {
					failedInHeader, _ = strconv.Atoi(hm[3])
				}
				if totalH > 0 && passedH == totalH && failedInHeader == 0 {
					allPassed = true
				}
			}
			hasFailBlock := false
			for _, b := range bound {
				if b.Kind == "fail" || b.Kind == "error" {
					hasFailBlock = true
				}
			}
			if allPassed && !hasFailBlock {
				passIDs, _ := checkid.ExtractBatchCheckIdentities(cmdRefs, checkid.ExtractOptions{})
				batchPassIDs = passIDs
				for _, pid := range batchPassIDs {
					resolvePass(pid)
					delete(slots, pid.CheckKey)
				}
				// Clear matching missing-details batches.
				for k, af := range slots {
					if !af.rec.missingDetails {
						continue
					}
					if checkid.DoesBatchPassResolveMissingFailure(batchPassIDs, checkid.FailureRef{
						Kind:            af.rec.kind,
						MissingDetails:  true,
						BatchTotalCount: af.rec.batchTotalCount,
						BatchCommands:   cmdRefs,
					}) {
						delete(slots, k)
					}
				}
				continue
			}
			if len(bound) == 0 && failedInHeader > 0 && len(cmdRefs) > 0 {
				seq++
				missingSeq++
				mKey := "missing:" + strconv.Itoa(missingSeq)
				_, bKeys := checkid.ExtractBatchCheckIdentities(cmdRefs, checkid.ExtractOptions{})
				mCheckKey := checkid.ExtractCheckIdentityWithOptions("test", "", "", checkid.ExtractOptions{
					MissingDetails: true,
					BatchKeys:      bKeys,
				}).CheckKey
				rec := legacyFailureRec{
					kind:                "test",
					command:             "run_checks",
					checkKey:            mCheckKey,
					missingDetails:      true,
					batchTotalCount:     len(cmdRefs),
					missingFailureCount: failedInHeader,
					atMs:                pc.launched,
					hasAt:               pc.hasAt,
					seq:                 seq,
				}
				slots[mKey] = activeFail{rec: rec}
				attempts = append(attempts, struct {
					rec     legacyFailureRec
					receipt legacyReceiptInfo
				}{
					rec: rec,
					receipt: legacyReceiptInfo{
						commands:   cmdRefs,
						atMs:       resAt,
						hasAt:      hasResAt,
						nextTurnAt: nextUserTs[stepIdx],
						hasNext:    hasNextUser[stepIdx],
					},
				})
				continue
			}
			for _, b := range bound {
				seq++
				kind := checkid.ClassifyVerificationKind(b.Name + " " + b.Command)
				if b.Kind == "pass" {
					if !b.CwdBound {
						continue
					}
					rName, _ := security.Redact(b.Name)
					rCmd, _ := security.Redact(b.Command)
					id := checkid.ExtractCheckIdentityWithCwd(kind, rName, rCmd, b.CwdKey)
					batchPassIDs = append(batchPassIDs, id)
					resolvePass(id)
					delete(slots, id.CheckKey)
				} else if b.Kind == "fail" || b.Kind == "error" {
					if !b.CwdBound {
						missingSeq++
						mKey := "missing:" + strconv.Itoa(missingSeq)
						rec := legacyFailureRec{
							kind:                kind,
							name:                b.Name,
							command:             b.Command,
							missingDetails:      true,
							batchTotalCount:     len(cmdRefs),
							missingFailureCount: 1,
							atMs:                pc.launched,
							hasAt:               pc.hasAt,
							seq:                 seq,
						}
						slots[mKey] = activeFail{rec: rec}
						attempts = append(attempts, struct {
							rec     legacyFailureRec
							receipt legacyReceiptInfo
						}{
							rec: rec,
							receipt: legacyReceiptInfo{
								commands:   cmdRefs,
								atMs:       resAt,
								hasAt:      hasResAt,
								nextTurnAt: nextUserTs[stepIdx],
								hasNext:    hasNextUser[stepIdx],
							},
						})
						continue
					}
					rName, _ := security.Redact(b.Name)
					rCmd, _ := security.Redact(b.Command)
					id := checkid.ExtractCheckIdentityWithCwd(kind, rName, rCmd, b.CwdKey)
					rec := legacyFailureRec{
						kind:         kind,
						name:         b.Name,
						command:      b.Command,
						checkKey:     id.CheckKey,
						exitCode:     b.ExitCode,
						errorExcerpt: b.Body,
						atMs:         pc.launched,
						hasAt:        pc.hasAt,
						seq:          seq,
					}
					slots[id.CheckKey] = activeFail{rec: rec}
					attempts = append(attempts, struct {
						rec     legacyFailureRec
						receipt legacyReceiptInfo
					}{
						rec: rec,
						receipt: legacyReceiptInfo{
							commands:   cmdRefs,
							atMs:       resAt,
							hasAt:      hasResAt,
							nextTurnAt: nextUserTs[stepIdx],
							hasNext:    hasNextUser[stepIdx],
						},
					})
				}
			}
		}
	}

	pending = make(map[int]bool, len(slots))
	for _, af := range slots {
		pending[af.rec.seq] = true
	}
	return attempts, pending
}

// LegacyCheckEvidence reconstructs verified full commands and batch identities from
// conversation-owned transcript tails so legacy lossy checkpoint rows can be authenticated
// before retries or read-only views consume them.
func LegacyCheckEvidence(id identity.ConvID, cp store.SessionCheckpoint, opts LegacyCheckEvidenceOptions) store.LegacyRestoreFn {
	if !isConfirmedConvID(id) {
		return nil
	}
	workspaceCwd := cp.Worktree
	workspaceKey := checkid.CheckDirectoryKey(workspaceCwd, "")
	files := legacyEvidenceFiles(id, opts)
	if len(files) == 0 {
		return nil
	}
	callID := strings.TrimSpace(opts.RetryCallID)
	excludeRetry := opts.ForRetry && callID != "" && hasDirectoryEvidenceNeed(cp)

	evidence := make(map[string]*legacyProof)
	for _, file := range files {
		steps, ok := readLegacyTranscriptSteps(file)
		if !ok {
			return nil
		}
		if excludeRetry {
			firstIdx := -1
			lastIdx := -1
			for i, s := range steps {
				tUpper := strings.TrimPrefix(strings.ToUpper(strAny(s["type"])), "CORTEX_STEP_TYPE_")
				if (tUpper == "TOOL_RESULT" || tUpper == "GENERIC") && stepCallID(s) == callID {
					if firstIdx < 0 {
						firstIdx = i
					}
					lastIdx = i
				}
			}
			if firstIdx >= 0 {
				if lastIdx != firstIdx {
					return nil
				}
				steps = append(steps[:firstIdx], steps[firstIdx+1:]...)
			}
		}
		attempts, pending := scanLegacyTranscript(steps, string(id), workspaceCwd)
		latest := make(map[string]struct {
			rec     legacyFailureRec
			receipt legacyReceiptInfo
		})
		for _, att := range attempts {
			cand, ok := buildLegacyCandidate(att.rec, att.receipt, opts.ForRetry)
			if !ok {
				continue
			}
			prior, exists := evidence[cand.key]
			if exists && (prior == nil || prior.scope != cand.scope) {
				evidence[cand.key] = nil
				continue
			}
			if !exists {
				evidence[cand.key] = &legacyProof{
					legacyCandidateEntry: cand,
					start:                math.Inf(-1),
					end:                  math.Inf(1),
				}
			}
			latest[cand.key] = att
		}
		for key, att := range latest {
			proof := evidence[key]
			if proof == nil {
				continue
			}
			if att.rec.hasAt {
				proof.start = math.Max(proof.start, float64(att.rec.atMs))
			}
			if att.receipt.hasNext {
				proof.end = math.Min(proof.end, float64(att.receipt.nextTurnAt-1))
			} else if !pending[att.rec.seq] {
				proof.end = math.Inf(-1)
			}
			if att.receipt.hasAt {
				proof.end = math.Min(proof.end, float64(att.receipt.atMs+5000))
			}
			proof.results = append(proof.results, legacyProofResult{
				resultAt:    att.receipt.atMs,
				hasResultAt: att.receipt.hasAt,
				exitCode:    att.rec.exitCode,
				excerpt:     att.rec.errorExcerpt,
			})
		}
	}
	if len(evidence) == 0 {
		return nil
	}

	return func(item store.UnresolvedFailure) (store.UnresolvedFailure, []checkid.Identity) {
		ref := legacyFailureToRef(item)
		if item.MissingDetails {
			if !checkid.NeedsBatchEvidence(ref.BatchKeys, ref.BatchCommands, ref.ScopedBatch) {
				return item, nil
			}
		} else if !checkid.NeedsSingleEvidence(ref) {
			return item, nil
		}
		key := item.CheckKey
		if checkid.CheckDirectory(key) == "" {
			key = workspaceKey + key
		}
		lookupKey := jsonCompactNoEscapeLocal([]string{key, item.Name, item.Command})
		if item.MissingDetails {
			mfc := item.MissingFailureCount
			if mfc <= 0 {
				mfc = 1
			}
			scopedBatchKeys := make([]string, len(ref.BatchKeys))
			for i, bk := range ref.BatchKeys {
				if workspaceKey != "" && checkid.CheckDirectory(bk) == "" {
					scopedBatchKeys[i] = workspaceKey + bk
				} else {
					scopedBatchKeys[i] = bk
				}
			}
			lookupKey = checkid.LegacyBatchSignature(scopedBatchKeys, ref.BatchCommands, ref.BatchTotalCount, mfc)
		}
		match := evidence[lookupKey]
		if match == nil {
			return item, nil
		}
		atTime, err := time.Parse(time.RFC3339Nano, item.At)
		if err != nil {
			atTime, err = time.Parse(time.RFC3339, item.At)
		}
		if err != nil {
			return item, nil
		}
		atMs := float64(atTime.UnixMilli())
		if atMs < match.start || atMs > match.end {
			return item, nil
		}
		uncertainTime := false
		for _, r := range match.results {
			if !r.hasResultAt || atMs > float64(r.resultAt) {
				uncertainTime = true
				break
			}
		}
		if item.MissingDetails {
			if uncertainTime && match.hiddenOption {
				return item, nil
			}
			return item, match.batchIdentities
		}
		full := match.scope
		line := firstNonEmptyLine(item.FailureExcerpt)
		for _, r := range match.results {
			if item.ExitCode != nil && (r.exitCode == nil || *item.ExitCode != *r.exitCode) {
				return item, nil
			}
			if line != "" && !strings.Contains(r.excerpt, line) {
				return item, nil
			}
		}
		cwdKey := checkid.CheckDirectory(item.CheckKey)
		if cwdKey == "" {
			cwdKey = workspaceKey
		}
		redactedItemName, _ := security.Redact(item.Name)
		redactedFull, _ := security.Redact(full)
		ident := checkid.ExtractCheckIdentityWithCwd(item.Kind, redactedItemName, redactedFull, cwdKey)
		if uncertainTime && (line != "" || func() bool {
			for _, r := range match.results {
				if atMs > float64(r.resultAt) {
					return true
				}
			}
			return false
		}()) && !confirmsSelector(ident, line, item.Command) {
			return item, nil
		}
		out := item
		out.CheckKey = ident.CheckKey
		out.Command = utf8cap.CheckCommandPreview(redactedFull, 512, ident.CheckKey)
		if opts.ForRetry {
			out.FileScope = checkid.CheckFileScope(ident)
		}
		return out, nil
	}
}

// RestoreLegacyCheckpoint returns a read-only view of cp with legacy lossy single-check
// entries enriched from verified conversation-owned transcripts without mutating SQLite.
func RestoreLegacyCheckpoint(id identity.ConvID, cp store.SessionCheckpoint, opts LegacyCheckEvidenceOptions) store.SessionCheckpoint {
	if opts.CheckpointSessionID != string(id) || !store.HasLegacyChecks(cp, false) {
		return cp
	}
	opts.ForRetry = false
	restore := LegacyCheckEvidence(id, cp, opts)
	if restore == nil {
		return cp
	}
	result := cp
	restoreSlot := func(slot *store.VerificationSlot) *store.VerificationSlot {
		if slot == nil || len(slot.UnresolvedFailures) == 0 {
			return slot
		}
		view := *slot
		ufs := make([]store.UnresolvedFailure, len(slot.UnresolvedFailures))
		headIdx := -1
		changed := false
		for i, f := range slot.UnresolvedFailures {
			if slot.CheckKey != "" && f.CheckKey == slot.CheckKey && headIdx < 0 {
				headIdx = i
			}
			if f.MissingDetails {
				ufs[i] = f
				continue
			}
			r, _ := restore(f)
			if r.CheckKey != f.CheckKey || r.Command != f.Command {
				changed = true
			}
			ufs[i] = r
		}
		if !changed {
			return slot
		}
		view.UnresolvedFailures = ufs
		if !slot.OK && headIdx >= 0 && (ufs[headIdx].CheckKey != slot.UnresolvedFailures[headIdx].CheckKey || ufs[headIdx].Command != slot.UnresolvedFailures[headIdx].Command) {
			view.Command = ufs[headIdx].Command
			view.CheckKey = ufs[headIdx].CheckKey
		}
		return &view
	}
	result.LastTest = restoreSlot(cp.LastTest)
	result.LastBuild = restoreSlot(cp.LastBuild)
	return result
}
