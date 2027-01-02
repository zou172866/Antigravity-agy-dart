package handoff

import (
	"agy-dart/internal/security"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
	"io"
	"os"
	"runtime"
	"strings"
)

type parseCheckpoint struct {
	rulesLen       int
	itemsLen       int
	conditional    bool
	prerequisite   bool
	qualifiedGrant bool
	hasPermission  bool
}

type reportState struct {
	indent     int
	heading    bool
	blank      bool
	hasListInd bool
	listIndent int
}

type parsedInstructionMessage struct {
	rules               []*parsedRule
	listItems           []string
	prerequisite        bool
	qualifiedGrant      bool
	previousTurnExample string
	lastSentence        parseCheckpoint
}

func parseInstructions(rawText string) parsedInstructionMessage {
	var msg parsedInstructionMessage
	var fence *fenceState
	inList := false
	var report *reportState
	conditional := false
	hasPermission := false

	checkpoint := func() parseCheckpoint {
		return parseCheckpoint{
			rulesLen:       len(msg.rules),
			itemsLen:       len(msg.listItems),
			conditional:    conditional,
			prerequisite:   msg.prerequisite,
			qualifiedGrant: msg.qualifiedGrant,
			hasPermission:  hasPermission,
		}
	}
	initial := checkpoint()
	var previous *parseCheckpoint

	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(rawText, "\r\n", "\n"), "\r", "\n"), "\n")
	for _, rawLine := range lines {
		nextFence, isBoundary := stepFenceState(fence, rawLine)
		if isBoundary {
			fence = nextFence
			if report != nil && fence == nil {
				report.heading = false
			}
			inList = false
			continue
		}
		if fence != nil {
			continue
		}
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			if report != nil {
				report.blank = true
			}
			inList = false
			continue
		}

		itemBody, isBullet := stripBulletPrefix(trimmed)
		indent := len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
		if report != nil {
			// Loose Markdown lists keep their scope across paragraph breaks.
			// A heading can also be followed by a blank before its first example.
			sibling := isBullet && report.hasListInd && indent >= report.listIndent
			if !report.blank || report.heading || sibling || indent > report.indent {
				if isBullet && !report.hasListInd {
					report.hasListInd = true
					report.listIndent = indent
				}
				report.blank = false
				report.heading = false
				continue
			}
			report = nil
		}

		list := inList && isBullet && itemBody != ""
		lineTarget := trimmed
		if list {
			lineTarget = itemBody
		}
		q := maskQuotedSpansForLine(lineTarget)
		triggerLine := strings.TrimSpace(q.toTriggerText(q.masked))
		inList = list || isConstraintListHeader(triggerLine)

		for _, sub := range splitInlineMixedBullets(q.masked) {
			subClean, _ := stripBulletPrefix(sub)
			for _, sent := range splitMaskedLineSentencesWithMeta(subClean) {
				part := sent.text
				sentence := triggerLine
				if part != q.masked {
					sentence = strings.TrimSpace(q.toTriggerText(part))
				}
				partChanged := false
				header := sentence
				if hb, ok := stripBulletPrefix(sentence); ok && hb != "" {
					header = hb
				}
				header = strings.TrimSpace(strings.TrimLeft(header, "#"))
				if strings.HasPrefix(header, "**") && strings.HasSuffix(header, "**") && len(header) >= 4 {
					header = strings.TrimSpace(header[2 : len(header)-2])
				}

				if !sent.question {
					if scope := exampleScope(header); scope != "" {
						if previous == nil {
							msg.previousTurnExample = scope
						}
						before := initial
						if scope == "sentence" && previous != nil {
							before = *previous
						}
						msg.rules = msg.rules[:before.rulesLen]
						msg.listItems = msg.listItems[:before.itemsLen]
						conditional = before.conditional
						msg.prerequisite = before.prerequisite
						msg.qualifiedGrant = before.qualifiedGrant
						hasPermission = before.hasPermission
						previous = &before
						inList = false
						continue
					}
				}
				snap := checkpoint()
				previous = &snap

				if isReportedStatementHeader(header) {
					intro := reReportedProse.FindStringIndex(q.masked)
					bodyAfter := ""
					if intro != nil {
						bodyAfter = strings.TrimLeft(q.masked[intro[1]:], " \t")
					}
					_, bodyHasBullet := stripBulletPrefix(bodyAfter)
					report = &reportState{
						indent:     indent,
						heading:    strings.HasSuffix(header, ":") || strings.HasSuffix(header, "："),
						blank:      false,
						hasListInd: bodyHasBullet,
						listIndent: indent,
					}
					inList = false

					labelIdx := -1
					if loc := reReportedProse.FindStringIndex(part); loc != nil {
						labelIdx = loc[0]
					}
					comma := -1
					if labelIdx > 0 {
						comma = max(strings.LastIndex(part[:labelIdx], "，"), strings.LastIndex(part[:labelIdx], ","))
					}
					if sent.question || comma <= 0 {
						break
					}
					part = strings.TrimSpace(part[:comma])
					partChanged = true
					prior, priorOK := ClassifyRecoveryInstruction(q.toOriginalText(part))
					if !priorOK || (prior.Kind != transcript.InstructionRestriction && prior.Kind != transcript.InstructionRevocation) {
						break
					}
				}

				trigger := sentence
				if partChanged {
					trigger = strings.TrimSpace(q.toTriggerText(part))
				}
				seg := strings.TrimSpace(q.toOriginalText(part))
				if sent.question || trigger == "" || seg == "" {
					continue
				}

				if !strings.HasSuffix(trimmed, "。") && !strings.HasSuffix(trimmed, "！") &&
					!strings.HasSuffix(trimmed, "？") && !strings.HasSuffix(trimmed, ".") &&
					!strings.HasSuffix(trimmed, "!") && !strings.HasSuffix(trimmed, "?") {
					hBody := restrictionBody(header)
					if (hasNonASCII(hBody) && reConditionalHeadZH.MatchString(hBody)) || reConditionalHeadEN.MatchString(hBody) {
						conditional = true
					}
				}
				clause := restrictionBody(trigger)
				clauseNonASCII := hasNonASCII(clause)
				if needsConfirmation(clause) {
					msg.prerequisite = true
				}
				if (clauseNonASCII && reQualifiedIfZH.MatchString(clause)) || reQualifiedIfEN.MatchString(clause) {
					msg.qualifiedGrant = true
				}
				if (hasNonASCII(trigger) && rePrerequisiteZH.MatchString(trigger)) ||
					rePrerequisiteEN.MatchString(trigger) ||
					(clauseNonASCII && reWaitApprovalZH.MatchString(clause)) ||
					(!clauseNonASCII && reWaitApprovalEN.MatchString(clause)) ||
					(strings.Contains(trigger, "只有") && !reOnlyException.MatchString(trigger)) {
					msg.prerequisite = true
				}

				for _, span := range decisionClauses(part, q) {
					spanTrig := trigger
					text := seg
					if span != part {
						spanTrig = strings.TrimSpace(q.toTriggerText(span))
						text = strings.TrimSpace(q.toOriginalText(span))
					}
					if text == "" {
						continue
					}
					dec, hasDec := classifyClause(q, span)
					if hasDec && (dec.Kind == transcript.InstructionGrant || dec.Kind == transcript.InstructionScope) {
						hasPermission = true
					}
					if hasDec && len(dec.Targets) > 0 {
						for _, t := range dec.Targets {
							dCopy := dec
							dCopy.Targets = nil
							dCopy.File = t.File
							msg.rules = append(msg.rules, &parsedRule{
								seg:         t.Text,
								decision:    dCopy,
								hasDecision: true,
								conditional: conditional,
							})
						}
					} else if hasDec ||
						(hasPermission && needsConfirmation(spanTrig)) ||
						(((clauseNonASCII && reWaitApprovalZH.MatchString(clause)) || (!clauseNonASCII && reWaitApprovalEN.MatchString(clause))) && !strings.HasSuffix(clause, ":") && !strings.HasSuffix(clause, "：")) {
						msg.rules = append(msg.rules, &parsedRule{
							seg:         text,
							decision:    dec,
							hasDecision: hasDec,
							conditional: conditional,
						})
					} else if list && !conditional {
						msg.listItems = append(msg.listItems, text)
					}
				}
				if report != nil {
					break
				}
			}
		}
	}
	if previous != nil {
		msg.lastSentence = *previous
	} else {
		msg.lastSentence = initial
	}
	return msg
}

func isUserDecisionKind(k transcript.InstructionKind) bool {
	switch k {
	case transcript.InstructionGrant, transcript.InstructionScope, transcript.InstructionRevocation,
		"test-status", "phase-status":
		return true
	}
	return false
}

// ExtractUserConstraintsWithMeta runs superseding user-constraint extraction
// with conditional-scope tracking, literal whitespace preservation, and long-instruction byte budgets.
func ExtractUserConstraintsWithMeta(texts []string, detail bool) ConstraintsResult {
	return extractUserConstraints(texts, detail, false)
}

func extractUserConstraints(texts []string, detail bool, forceAuthorityUnverified bool) ConstraintsResult {
	maxItemBytes := previewItemByteLimit
	maxTotalBytes := previewTotalByteLimit
	itemLimit := maxConstraints
	if detail {
		maxItemBytes = MaxRecoveryLineBytes
		maxTotalBytes = MaxRecoveryLineBytes
		itemLimit = 256
	}

	var res ConstraintsResult
	if forceAuthorityUnverified {
		res.Incomplete = true
		res.AuthorityUnverified = true
	}
	if !res.AuthorityUnverified {
		for _, rawText := range texts {
			if len(rawText) <= MaxRecoveryLineBytes {
				continue
			}
			for _, ln := range strings.Split(rawText, "\n") {
				if len(ln) > MaxRecoveryLineBytes {
					res.Incomplete = true
					res.AuthorityUnverified = true
					break
				}
			}
			if res.AuthorityUnverified {
				break
			}
		}
	}
	latestFiles := make(map[string]*parsedRule)
	windowsFiles := make(map[string]*parsedRule)
	latestReleases := make(map[string]*parsedRule)
	phaseStates := make(map[string]string)
	conditionalPhases := make(map[string]bool)
	unresolvedWithdrawals := make(map[string]bool)
	newerExclusiveScope := false
	newerTestStatus := false
	prevSrcRevoked := false
	prevSrcRevokedPriorTurns := false
	reported := "" // "", "sentence", "block"

	claim := func(idx map[string]*parsedRule, key string, rule *parsedRule) {
		newer, exists := idx[key]
		if !exists {
			idx[key] = rule
		} else if rule.permission || !newer.permission {
			rule.skip = true
		} else {
			rule.replacedBy = newer
		}
	}

	seen := make(map[string]bool)
	var keptRev []string
	var listItemsRev []string
	listSeen := make(map[string]bool)
	usedBytes := 0
	overflow := false
	maxSubjects := max(32, itemLimit*2)

	acceptCandidate := func(seg string, permission bool) bool {
		remaining := totalCapRemain(maxTotalBytes, usedBytes)
		capForItem := min(maxItemBytes, remaining)
		if !detail && (len(keptRev) >= itemLimit || (capForItem < 24 && len(keptRev) > 0)) {
			return false
		}
		whole := detail || permission
		budget := capForItem
		if whole {
			budget = 0
		}
		flat := InstructionLine(seg, budget)
		if flat == "" {
			return false
		}
		dedupKey := normalizeConstraintDedupKey(flat)
		if dedupKey == "" {
			dedupKey = flat
		}
		if seen[dedupKey] {
			return true
		}
		if len(keptRev) >= itemLimit {
			overflow = true
			res.Incomplete = true
			return false
		}
		if whole && len(flat) > capForItem {
			res.Incomplete = true
			return false
		}
		if usedBytes+len(flat) > maxTotalBytes {
			return false
		}
		seen[dedupKey] = true
		usedBytes += len(flat)
		keptRev = append(keptRev, flat)
		return true
	}

	// Process newest turn to oldest turn.
	for tIdx := len(texts) - 1; tIdx >= 0; tIdx-- {
		rawText := texts[tIdx]
		if strings.TrimSpace(rawText) == "" {
			continue
		}

		msg := parseInstructions(rawText)
		turnRules := msg.rules
		turnListItems := msg.listItems
		turnPrereq := msg.prerequisite
		turnQualGrant := msg.qualifiedGrant
		if reported == "block" {
			turnRules = nil
			turnListItems = nil
		} else if reported == "sentence" {
			turnRules = msg.rules[:msg.lastSentence.rulesLen]
			turnListItems = msg.listItems[:msg.lastSentence.itemsLen]
			turnPrereq = msg.lastSentence.prerequisite
			turnQualGrant = msg.lastSentence.qualifiedGrant
		}
		reported = msg.previousTurnExample

		revokedSourceInThisTurn := false

		for i := len(turnRules) - 1; i >= 0; i-- {
			rule := turnRules[i]
			if !rule.hasDecision {
				continue
			}
			d := rule.decision
			rule.permission = d.Kind == transcript.InstructionGrant || d.Kind == transcript.InstructionScope

			if d.Uncertain {
				res.Incomplete = true
			}
			if d.Unresolved {
				unresolvedWithdrawals[d.Action] = true
				res.Incomplete = true
				res.AuthorityUnverified = true
				continue
			}
			conditionalRule := turnPrereq || rule.conditional || (d.Kind == transcript.InstructionGrant && turnQualGrant)
			if d.Hold || (rule.permission && conditionalRule) {
				barrier := &parsedRule{decision: d, permission: true, skip: true}
				if d.Action == "release" {
					if d.Target != "" {
						claim(latestReleases, d.Target, barrier)
					} else {
						unresolvedWithdrawals["release"] = true
					}
				}
				if d.File != "" {
					key := d.Action + "\x00" + d.File
					claim(latestFiles, key, barrier)
					if runtime.GOOS == "windows" {
						lower := strings.ToLower(key)
						if _, exists := windowsFiles[lower]; !exists {
							windowsFiles[lower] = barrier
						}
					}
				}
				if d.Hold {
					continue
				}
			}
			if rule.permission && (forceAuthorityUnverified || res.AuthorityUnverified || d.Uncertain || conditionalRule) {
				if d.Exclusive {
					newerExclusiveScope = true
				}
				rule.skip = true
				res.Incomplete = true
				continue
			}
			if rule.permission && (unresolvedWithdrawals["all"] || unresolvedWithdrawals[d.Action] ||
				(unresolvedWithdrawals["file"] && (d.Action == "edit" || d.Action == "read"))) {
				rule.skip = true
				continue
			}

			switch {
			case d.Action == "phase":
				if d.Kind == "scope-condition" {
					conditionalPhases[d.Target] = true
					if stSeg, ok := phaseStates[d.Target]; ok && stSeg != "" {
						acceptCandidate(stSeg, false)
					}
				} else {
					if _, exists := phaseStates[d.Target]; exists {
						rule.skip = true
						continue
					}
					if len(phaseStates) < maxSubjects {
						phaseStates[d.Target] = rule.seg
					} else {
						res.Incomplete = true
					}
					rule.skip = !conditionalPhases[d.Target]
				}
			case d.Kind == "test-status":
				rule.skip = newerTestStatus
				newerTestStatus = true
			case d.Action == "all":
				unresolvedWithdrawals["all"] = true
			case d.Action == "previous-source-edit":
				prevSrcRevoked = true
				revokedSourceInThisTurn = true
			case d.Action == "append":
				unresolvedWithdrawals["append"] = true
			case d.Action == "release" && (rule.permission || d.Kind == transcript.InstructionRevocation):
				if rule.permission {
					if unresolvedWithdrawals["release"] {
						rule.skip = true
					}
					if r1 := latestReleases[d.ReleaseType]; r1 != nil && r1.decision.Kind == transcript.InstructionRevocation {
						rule.skip = true
					}
					if r2 := latestReleases[""]; r2 != nil && r2.decision.Kind == transcript.InstructionRevocation {
						rule.skip = true
					}
				}
				claim(latestReleases, d.Target, rule)
			case d.Action == "edit" || d.Action == "read" || d.Action == "file":
				edit := d.Action == "edit"
				if d.Append && unresolvedWithdrawals["append"] {
					rule.skip = true
				}
				if edit && d.Grant && newerExclusiveScope {
					rule.skip = true
				}
				var members []RecoveryScopeMember
				if d.Scope != nil && len(d.Scope.Members) > 0 {
					members = d.Scope.Members
				} else if len(d.Files) > 0 {
					for _, p := range d.Files {
						members = append(members, RecoveryScopeMember{File: p})
					}
				} else if d.File != "" {
					members = []RecoveryScopeMember{{File: d.File}}
				}
				var kept []RecoveryScopeMember
				for _, member := range members {
					p := member.File
					key := d.Action + "\x00" + p
					lower := strings.ToLower(key)
					isDoc := reDocPath.MatchString(p)
					if edit && d.Grant && !isDoc {
						if (d.Exclusive && prevSrcRevokedPriorTurns) || (!d.Exclusive && prevSrcRevoked) {
							continue
						}
					}
					if d.Grant {
						if _, ok := latestFiles["file\x00"+p]; ok {
							continue
						} else if runtime.GOOS == "windows" {
							if _, ok := windowsFiles["file\x00"+strings.ToLower(p)]; ok {
								continue
							}
						}
					}
					newer := latestFiles[key]
					reaffirmed := newer
					if reaffirmed == nil && runtime.GOOS == "windows" {
						reaffirmed = windowsFiles[lower]
					}
					if d.Exclusive && !d.Append && reaffirmed != nil && reaffirmed.permission && !reaffirmed.skip {
						kept = append(kept, member)
						continue
					}
					if runtime.GOOS == "windows" {
						if prevWinRule, exists := windowsFiles[lower]; exists && (d.Grant || !prevWinRule.permission) {
							continue
						}
						if !d.Grant || func() bool { _, ok := windowsFiles[lower]; return !ok }() {
							windowsFiles[lower] = rule
						}
					}
					if d.Grant && newer != nil {
						continue
					}
					claim(latestFiles, key, rule)
					kept = append(kept, member)
				}
				if len(members) > 0 && len(kept) == 0 {
					rule.skip = true
				} else if d.Scope != nil && len(kept) < len(members) {
					var b strings.Builder
					b.WriteString(d.Scope.Lead)
					for idx, m := range kept {
						if idx > 0 {
							b.WriteString(m.Separator)
						}
						b.WriteString(m.Name)
					}
					b.WriteString(d.Scope.Suffix)
					rule.seg = b.String()
				}
				if d.Exclusive {
					newerExclusiveScope = true
				}
			}
		}

		if revokedSourceInThisTurn {
			prevSrcRevokedPriorTurns = true
		}

		render := func(rule *parsedRule) {
			rule.visible = !rule.skip && acceptCandidate(rule.seg, rule.permission)
			if rule.visible && rule.hasDecision && isUserDecisionKind(rule.decision.Kind) {
				res.HasUserDecision = true
			}
		}
		for _, rule := range turnRules {
			if rule.replacedBy == nil {
				render(rule)
			}
		}
		for _, rule := range turnRules {
			if rule.replacedBy != nil && !rule.replacedBy.visible {
				render(rule)
			}
		}

		if len(latestFiles)+len(latestReleases)+len(conditionalPhases) >= maxSubjects {
			res.Incomplete = true
			break
		}
		if overflow || len(keptRev) >= itemLimit || (!detail && len(keptRev) > 0 && maxTotalBytes-usedBytes < 24) {
			break
		}

		for _, seg := range turnListItems {
			flat := InstructionLine(seg, func() int {
				if detail {
					return 0
				}
				return maxItemBytes
			}())
			dk := normalizeConstraintDedupKey(flat)
			if dk == "" || listSeen[dk] || seen[dk] {
				continue
			}
			listSeen[dk] = true
			listItemsRev = append(listItemsRev, flat)
		}
	}

	for _, flat := range listItemsRev {
		if len(keptRev) >= itemLimit || usedBytes+len(flat) > maxTotalBytes {
			if len(keptRev) >= itemLimit {
				res.Incomplete = true
			}
			break
		}
		dk := normalizeConstraintDedupKey(flat)
		if !seen[dk] {
			seen[dk] = true
			usedBytes += len(flat)
			keptRev = append(keptRev, flat)
		}
	}

	res.Rules = keptRev
	return res
}

func totalCapRemain(total, used int) int {
	if total <= used {
		return 0
	}
	return total - used
}

// TaskMdResult holds parsed open checklist tasks from task.md with partial-evidence tracking.
type TaskMdResult struct {
	Tasks            []string
	TotalOpenInFile  int
	Partial          bool
	OpenTasksOmitted bool
}

// ReadTaskMdPartial parses unchecked Markdown checklist items from task.md,
// skipping fenced code blocks and joining indented continuation lines before
// applying the 140-byte item cap.
func ReadTaskMdPartial(filePath string, limit int) TaskMdResult {
	if limit <= 0 {
		limit = 6
	}
	const (
		maxSample       = 64 * 1024
		redactionMargin = 16 * 1024
	)
	f, err := os.Open(filePath)
	if err != nil {
		return TaskMdResult{}
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxSample+redactionMargin))
	_ = f.Close()
	if err != nil || len(raw) == 0 {
		return TaskMdResult{}
	}
	partial := len(raw) > maxSample
	// Redact the bounded read (with margin) before truncating so secrets spanning maxSample never leak.
	text, _ := security.Redact(string(raw))
	if partial && len(text) > maxSample {
		text = utf8cap.Truncate(text, maxSample)
	}

	type openTask struct {
		indent int
		raw    string
	}
	var openItems []*openTask
	var current *openTask
	var openFence *fenceState

	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for _, line := range lines {
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		nextOpen, isBoundary := stepFenceState(openFence, line)
		if isBoundary {
			openFence = nextOpen
			if current != nil && indent <= current.indent {
				current = nil
			}
			continue
		}
		if openFence != nil {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			current = nil
			continue
		}
		if m := reTaskChecklist.FindStringSubmatch(line); len(m) == 4 {
			mark := strings.TrimSpace(m[2])
			itemIndent := len(m[1])
			body := strings.TrimSpace(m[3])
			if mark == "" || mark == "/" || mark == "-" {
				t := &openTask{indent: itemIndent, raw: body}
				openItems = append(openItems, t)
				current = t
			} else {
				current = nil
			}
			continue
		}
		if current != nil && indent > current.indent &&
			!strings.HasPrefix(trimmed, ">") &&
			!strings.HasPrefix(trimmed, "#") &&
			!reSiblingList.MatchString(line) {
			current.raw = strings.TrimSpace(current.raw + " " + trimmed)
		} else {
			current = nil
		}
	}

	res := TaskMdResult{
		TotalOpenInFile: len(openItems),
		Partial:         partial,
	}
	for _, it := range openItems {
		if len(res.Tasks) >= limit {
			res.OpenTasksOmitted = true
			break
		}
		clean, _ := security.Redact(strings.TrimSpace(it.raw))
		if clean == "" {
			continue
		}
		if len(clean) > 140 {
			clean = utf8cap.Truncate(clean, 137) + "..."
			res.OpenTasksOmitted = true
		}
		res.Tasks = append(res.Tasks, clean)
	}
	if partial && len(res.Tasks) > 0 {
		res.OpenTasksOmitted = true
	}
	return res
}
