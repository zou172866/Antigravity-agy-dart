package memorybank

import (
	"agy-dart/internal/lazyre"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"agy-dart/internal/identity"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

const (
	autoSectionMarker        = "## Auto-Distilled Entries"
	autoSectionCommentMarker = "<!-- agy-dart:auto-entries -->"
	headerOverheadBytes      = 180
	minTopicBudgetBytes      = 4096
	maxTopicBudgetBytes      = 262144
)

var (
	validEntrySlotRE = lazyre.New(`^[a-z0-9][a-z0-9:._-]{0,63}$`)
	entrySlotAttrRE  = lazyre.New(`\bslot:([a-z0-9][a-z0-9:._-]{0,63})\b`)
	entryWsAttrRE    = lazyre.New(`\bws:([0-9a-f]{12})\b`)
	entryMetaLineRE  = lazyre.New(`^\s*<!--\s*entry:[0-9a-f]{12}(?:\s+(?:slot:[a-z0-9][a-z0-9:._-]{0,63}|ws:[0-9a-f]{12}))*\s*-->\s*$`)
	occurrencesRE    = lazyre.New(`(?i)^-\s+\*\*Occurrences\*\*:\s*[×x](\d+)\s*\(first\s+(\d{4}-\d{2}-\d{2}|unknown),\s*last\s+(\d{4}-\d{2}-\d{2}|unknown)\)\s*$`)
	isoDatePrefixRE  = lazyre.New(`^(\d{4}-\d{2}-\d{2})\b`)
	isoDateStripRE   = lazyre.New(`^\d{4}-\d{2}-\d{2}\s*[·\-—:|]\s*`)
	isoDateExactRE   = lazyre.New(`^\d{4}-\d{2}-\d{2}$`)
	fenceOpenRE      = lazyre.New("^\\s{0,3}(`{3,}|~{3,})")
	fenceCloseRE     = lazyre.New("^\\s{0,3}(`{3,}|~{3,})\\s*$")

	anchorTSRE       = lazyre.New(`(?i)\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`)
	anchorTimeRE     = lazyre.New(`\b\d{2}:\d{2}:\d{2}(?:\.\d+)?\b`)
	anchorUUIDRE     = lazyre.New(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	anchorWinTmpRE   = lazyre.New(`(?i)[A-Za-z]:[\\/](?:Users[\\/][^\\/\s]+[\\/]AppData[\\/]Local[\\/]Temp|Windows[\\/]Temp|tmp)[\\/][^\s:'")\]>` + "`" + `]+`)
	anchorUnixTmpRE  = lazyre.New(`(?i)/(?:private/tmp|tmp|var/folders/[^\s/]+/[^\s/]+/T)/[^\s:'")\]>` + "`" + `]+`)
	anchorDurRE      = lazyre.New(`(?i)\b\d+(?:\.\d+)?\s*(?:ms|µs|us|ns|secs?|seconds?)\b`)
	anchorDurShortRE = lazyre.New(`\b\d+(?:\.\d+)?s\b`)
	anchorHashLineRE = lazyre.New(`(?i)#L\d+(?:-L?\d+)?\b`)
	anchorColLineRE  = lazyre.New(`:\d+(?::\d+)+\b`)
	anchorFileLineRE = lazyre.New(`([A-Za-z0-9_.\-/\\]+):\d+\b`)
	anchorWordLineRE = lazyre.New(`(?i)\bline\s+\d+\b`)
	anchorHexRE      = lazyre.New(`(?i)\b0x[0-9a-f]{4,}\b`)
	multiSpaceRE     = lazyre.New(`\s+`)

	reservedConvIDs = map[string]bool{
		"":            true,
		"default":     true,
		"all":         true,
		"lifetime":    true,
		"app":         true,
		"__unbound__": true,
		"unknown":     true,
		"none":        true,
		"null":        true,
		"undefined":   true,
	}

	topicDescriptions = map[string]string{
		"decisions": "Approved plans, architecture choices & walkthrough conclusions",
		"pitfalls":  "Verification failures, error anchors & stall diagnostics",
		"sessions":  "Session milestones, modified files & verification verdicts",
	}
)

type StallContext struct {
	CauseID    string
	CauseLabel string
	Phase      string
	SilentSec  *float64
}

type GitInfo struct {
	Branch  string
	HeadOID string
}

type DistillInput struct {
	Trigger        string
	ConversationID string
	WorkspaceHash  string
	// Checkpoint is expected to already have legacy recovery applied by the caller (e.g. L5 hooks/stop.go).
	Checkpoint *store.SessionCheckpoint
	BrainSig   string
	Stall      *StallContext
	Git        *GitInfo
	Now        time.Time
}

type DistillEntry struct {
	FP      string
	Slot    string
	WS      string
	DateTag string
	Block   string
}

type DistillEntries struct {
	Pitfalls []DistillEntry
	Sessions []DistillEntry
}

type DistillResult struct {
	OK            bool
	Skipped       bool
	Changed       bool
	Reason        string
	WrittenTopics []string
	StateFP       string
}

func sha256Hex12(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

func sha256Hex16(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

func flattenUnbounded(val string) string {
	if val == "" {
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(val))
	prevSpace := false
	for _, r := range val {
		if r == '\r' || r == '\n' || r == '\t' || r <= 0x1f || (r >= 0x7f && r <= 0x9f) || unicode.IsSpace(r) {
			if !prevSpace && sb.Len() > 0 {
				sb.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		sb.WriteRune(r)
		prevSpace = false
	}
	cleaned := strings.TrimSpace(sb.String())
	if cleaned == "" {
		return ""
	}
	redacted, _ := security.Redact(cleaned)
	return strings.TrimSpace(redacted)
}

func flattenLine(val string, maxBytes int) string {
	cleaned := flattenUnbounded(val)
	if cleaned == "" || maxBytes <= 0 {
		return ""
	}
	return strings.TrimSpace(utf8cap.Truncate(cleaned, maxBytes))
}

func wrapInlineCode(text string) string {
	if text == "" {
		return "``"
	}
	maxRun := 0
	run := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '`' {
			run++
			if run > maxRun {
				maxRun = run
			}
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", maxRun+1)
	pad := ""
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		pad = " "
	}
	return fence + pad + text + pad + fence
}

func pickAnchorText(excerpt, summary string) string {
	raw := strings.TrimSpace(excerpt)
	if raw == "" {
		raw = strings.TrimSpace(summary)
	}
	if raw == "" {
		return ""
	}
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	for _, line := range strings.Split(norm, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			return flattenLine(trimmed, 180)
		}
	}
	return ""
}

func PickFailureAnchor(slot *store.VerificationSlot) string {
	if slot == nil {
		return ""
	}
	return pickAnchorText(slot.FailureExcerpt, slot.Summary)
}

func PickUnresolvedAnchor(uf store.UnresolvedFailure) string {
	return pickAnchorText(uf.FailureExcerpt, uf.Summary)
}

// NormalizePitfallAnchor replaces volatile tokens (timestamps, clock times, UUIDs,
// temp paths, durations, line/col numbers, hex addresses, whitespace) so recurring
// failure anchors map to a stable pitfall slot.
func NormalizePitfallAnchor(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	out := s
	out = anchorTSRE.ReplaceAllString(out, "<ts>")
	out = anchorTimeRE.ReplaceAllString(out, "<time>")
	out = anchorUUIDRE.ReplaceAllString(out, "<uuid>")
	out = anchorWinTmpRE.ReplaceAllString(out, "<tmp>")
	out = anchorUnixTmpRE.ReplaceAllString(out, "<tmp>")
	out = anchorDurRE.ReplaceAllString(out, "<dur>")
	out = anchorDurShortRE.ReplaceAllString(out, "<dur>")
	out = anchorHashLineRE.ReplaceAllString(out, "#L<line>")
	out = anchorColLineRE.ReplaceAllString(out, ":<line>")
	out = anchorFileLineRE.ReplaceAllString(out, "$1:<line>")
	out = anchorWordLineRE.ReplaceAllString(out, "line <line>")
	out = anchorHexRE.ReplaceAllString(out, "<hex>")
	out = multiSpaceRE.ReplaceAllString(out, " ")
	return strings.ToLower(strings.TrimSpace(out))
}

// ComputePitfallSlot derives a stable pitfall slot identifier. When checkKey is non-empty,
// it is used verbatim so case-sensitive test selectors remain distinct even with equal errors.
func ComputePitfallSlot(kindLabel, cmd, anchor, checkKey string) string {
	normKind := strings.ToLower(strings.TrimSpace(kindLabel))
	if normKind == "" {
		normKind = "pitfall"
	}
	normCmd := checkKey
	if normCmd == "" {
		normCmd = NormalizePitfallAnchor(cmd)
	}
	normAnchor := NormalizePitfallAnchor(anchor)
	return "pitfall:" + sha256Hex12(normKind+"|"+normCmd+"|"+normAnchor)
}

type parsedOccurrences struct {
	count     int
	firstDate string
	lastDate  string
}

type parsedEntryMeta struct {
	fp           string
	slot         string
	ws           string
	date         string
	headingTitle string
	occurrences  *parsedOccurrences
}

func isISODate(val string) bool {
	return isoDateExactRE.MatchString(val)
}

func earliestISODate(a, b string) string {
	if isISODate(a) && isISODate(b) {
		if a <= b {
			return a
		}
		return b
	}
	if isISODate(a) {
		return a
	}
	if isISODate(b) {
		return b
	}
	return ""
}

func latestISODate(a, b string) string {
	if isISODate(a) && isISODate(b) {
		if a >= b {
			return a
		}
		return b
	}
	if isISODate(a) {
		return a
	}
	if isISODate(b) {
		return b
	}
	return ""
}

func formatEntryMetaComment(fp, slot, ws string) string {
	parts := []string{"entry:" + fp}
	if validEntrySlotRE.MatchString(slot) {
		parts = append(parts, "slot:"+slot)
	}
	if validWsHashRE.MatchString(ws) {
		parts = append(parts, "ws:"+ws)
	}
	return "<!-- " + strings.Join(parts, " ") + " -->"
}

func parseEntryMetaComment(text string) (fp, slot, ws string) {
	m := entryMetaRE.FindStringSubmatch(text)
	if m == nil {
		return "", "", ""
	}
	fp = m[1]
	attrs := m[2]
	if sm := entrySlotAttrRE.FindStringSubmatch(attrs); sm != nil {
		slot = sm[1]
	}
	if wm := entryWsAttrRE.FindStringSubmatch(attrs); wm != nil {
		ws = wm[1]
	}
	return fp, slot, ws
}

func extractEntryMeta(block string) parsedEntryMeta {
	norm := strings.ReplaceAll(block, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	headingLine := ""
	if len(lines) > 0 {
		headingLine = lines[0]
	}
	headingText := strings.TrimSpace(headingLine)
	if strings.HasPrefix(headingLine, "### ") {
		headingText = strings.TrimSpace(headingLine[4:])
	}
	date := ""
	if dm := isoDatePrefixRE.FindStringSubmatch(headingText); dm != nil {
		date = dm[1]
	}
	headingTitle := strings.TrimSpace(isoDateStripRE.ReplaceAllString(headingText, ""))
	if headingTitle == "" {
		headingTitle = headingText
	}
	fp, slot, ws := parseEntryMetaComment(norm)

	var occ *parsedOccurrences
	for i := 1; i < len(lines); i++ {
		if om := occurrencesRE.FindStringSubmatch(strings.TrimSpace(lines[i])); om != nil {
			count, err := strconv.Atoi(om[1])
			if err != nil || count < 1 {
				count = 1
			}
			firstDate := ""
			if isISODate(om[2]) {
				firstDate = om[2]
			}
			lastDate := ""
			if isISODate(om[3]) {
				lastDate = om[3]
			}
			occ = &parsedOccurrences{
				count:     count,
				firstDate: firstDate,
				lastDate:  lastDate,
			}
			break
		}
	}

	return parsedEntryMeta{
		fp:           fp,
		slot:         slot,
		ws:           ws,
		date:         date,
		headingTitle: headingTitle,
		occurrences:  occ,
	}
}

// MergePitfallBlocks folds a recurring pitfall block into an existing slot block,
// incrementing its occurrence count and tracking first/last seen ISO dates.
func MergePitfallBlocks(existingBlock, incomingBlock, fallbackSlot string) string {
	prevMeta := extractEntryMeta(existingBlock)
	nextMeta := extractEntryMeta(incomingBlock)

	prevCount := 1
	if prevMeta.occurrences != nil {
		prevCount = prevMeta.occurrences.count
	}
	nextCount := 1
	if nextMeta.occurrences != nil {
		nextCount = nextMeta.occurrences.count
	}
	totalCount := prevCount + nextCount

	prevFirst := prevMeta.date
	prevLast := prevMeta.date
	if prevMeta.occurrences != nil {
		if prevMeta.occurrences.firstDate != "" {
			prevFirst = prevMeta.occurrences.firstDate
		}
		if prevMeta.occurrences.lastDate != "" {
			prevLast = prevMeta.occurrences.lastDate
		}
	}
	nextFirst := nextMeta.date
	nextLast := nextMeta.date
	if nextMeta.occurrences != nil {
		if nextMeta.occurrences.firstDate != "" {
			nextFirst = nextMeta.occurrences.firstDate
		}
		if nextMeta.occurrences.lastDate != "" {
			nextLast = nextMeta.occurrences.lastDate
		}
	}

	firstDate := earliestISODate(prevFirst, nextFirst)
	if firstDate == "" {
		firstDate = prevMeta.date
	}
	if firstDate == "" {
		firstDate = nextMeta.date
	}
	lastDate := latestISODate(prevLast, nextLast)
	if lastDate == "" {
		lastDate = nextMeta.date
	}
	if lastDate == "" {
		lastDate = prevMeta.date
	}

	title := nextMeta.headingTitle
	if title == "" {
		title = prevMeta.headingTitle
	}
	if title == "" {
		title = "pitfall"
	}
	heading := "### " + title
	if firstDate != "" {
		heading = "### " + firstDate + " · " + title
	}
	slot := nextMeta.slot
	if slot == "" {
		slot = prevMeta.slot
	}
	if slot == "" {
		slot = fallbackSlot
	}
	ws := nextMeta.ws
	if ws == "" {
		ws = prevMeta.ws
	}
	fp := nextMeta.fp
	if fp == "" {
		fp = prevMeta.fp
	}
	if fp == "" {
		fp = sha256Hex12(slot + "|" + title + "|" + strconv.Itoa(totalCount))
	}
	comment := formatEntryMetaComment(fp, slot, ws)

	normIncoming := strings.ReplaceAll(incomingBlock, "\r\n", "\n")
	rawLines := strings.Split(normIncoming, "\n")
	bodyLines := make([]string, 0, len(rawLines))
	for i := 1; i < len(rawLines); i++ {
		t := strings.TrimSpace(rawLines[i])
		if t == "" || entryMetaLineRE.MatchString(t) || occurrencesRE.MatchString(t) {
			continue
		}
		bodyLines = append(bodyLines, rawLines[i])
	}

	occFirst := firstDate
	if occFirst == "" {
		occFirst = "unknown"
	}
	occLast := lastDate
	if occLast == "" {
		occLast = occFirst
	}
	occLine := fmt.Sprintf("- **Occurrences**: ×%d (first %s, last %s)", totalCount, occFirst, occLast)

	out := make([]string, 0, len(bodyLines)+3)
	out = append(out, heading, comment)
	out = append(out, bodyLines...)
	out = append(out, occLine)
	return strings.Join(out, "\n")
}

func previewCommand(command, name, fallback string, budget int, checkKey string) string {
	raw := command
	if strings.TrimSpace(raw) == "" {
		raw = name
	}
	if strings.TrimSpace(raw) == "" {
		raw = fallback
	}
	return utf8cap.CheckCommandPreview(flattenUnbounded(raw), budget, checkKey)
}

func NormalizeDistillEntries(in DistillInput) DistillEntries {
	trigger := strings.TrimSpace(in.Trigger)
	if trigger == "" {
		trigger = "stop"
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	dateTag := now.UTC().Format("2006-01-02")

	convTrim := strings.TrimSpace(in.ConversationID)
	validConv := ""
	if convTrim != "" && !reservedConvIDs[strings.ToLower(convTrim)] {
		validConv = convTrim
	}
	shortConv := validConv
	if len(shortConv) > 8 {
		shortConv = shortConv[:8]
	}
	convFpID := ""
	if validConv != "" {
		convFpID = sha256Hex12(validConv)
	}
	safeWsHash := ""
	if validWsHashRE.MatchString(in.WorkspaceHash) {
		safeWsHash = in.WorkspaceHash
	}

	var out DistillEntries
	makeEntry := func(topic, heading string, lines []string, fpSeed, slot string) {
		cleanHeading := flattenLine(heading, 110)
		cleanLines := make([]string, 0, len(lines))
		for _, l := range lines {
			if cl := flattenLine(l, 200); cl != "" {
				cleanLines = append(cleanLines, cl)
			}
		}
		if cleanHeading == "" || len(cleanLines) == 0 {
			return
		}
		seed := topic + "|"
		if safeWsHash != "" {
			seed += safeWsHash + "|"
		}
		seed += fpSeed
		fp := sha256Hex12(seed)
		safeSlot := ""
		if validEntrySlotRE.MatchString(slot) {
			safeSlot = slot
		}
		metaComment := formatEntryMetaComment(fp, safeSlot, safeWsHash)
		blockLines := make([]string, 0, len(cleanLines)+2)
		blockLines = append(blockLines, "### "+dateTag+" · "+cleanHeading, metaComment)
		for _, l := range cleanLines {
			blockLines = append(blockLines, "- "+l)
		}
		entry := DistillEntry{
			FP:      fp,
			Slot:    safeSlot,
			WS:      safeWsHash,
			DateTag: dateTag,
			Block:   strings.Join(blockLines, "\n"),
		}
		switch topic {
		case "pitfalls":
			out.Pitfalls = append(out.Pitfalls, entry)
		case "sessions":
			out.Sessions = append(out.Sessions, entry)
		}
	}

	cp := in.Checkpoint
	var modifiedFiles []string
	if cp != nil {
		for _, f := range cp.ModifiedFiles {
			if strings.TrimSpace(f) != "" {
				modifiedFiles = append(modifiedFiles, f)
			}
		}
	}

	type slotPair struct {
		kind string
		slot *store.VerificationSlot
	}
	var slots []slotPair
	if cp != nil {
		slots = []slotPair{
			{kind: "test", slot: cp.LastTest},
			{kind: "build", slot: cp.LastBuild},
		}
	}
	for _, sp := range slots {
		if sp.slot == nil {
			continue
		}
		kindLabel := sp.kind
		slot := sp.slot
		pending := slot.UnresolvedFailures

		var primary *store.UnresolvedFailure
		if slot.CheckKey != "" {
			for i := range pending {
				if pending[i].CheckKey == slot.CheckKey {
					primary = &pending[i]
					break
				}
			}
		}

		if !slot.OK {
			headingPrefix := kindLabel + " failure: "
			headingBudget := max(40, 110-len(headingPrefix))
			var cmd, headingCmd string
			if primary != nil {
				cmd = previewCommand(primary.Command, primary.Name, kindLabel, 110, primary.CheckKey)
				headingCmd = previewCommand(primary.Command, primary.Name, kindLabel, headingBudget, primary.CheckKey)
			} else {
				cmd = previewCommand(slot.Command, slot.Name, kindLabel, 110, slot.CheckKey)
				headingCmd = previewCommand(slot.Command, slot.Name, kindLabel, headingBudget, slot.CheckKey)
			}
			anchor := PickFailureAnchor(slot)
			exitSuffix := ""
			exitSeed := ""
			if slot.ExitCode != nil {
				exitSuffix = fmt.Sprintf(" (exit %d)", *slot.ExitCode)
				exitSeed = strconv.Itoa(*slot.ExitCode)
			}
			lines := []string{fmt.Sprintf("**Check**: %s FAIL%s %s", strings.ToUpper(kindLabel), exitSuffix, wrapInlineCode(cmd))}
			if anchor != "" {
				lines = append(lines, "**Root Cause Anchor**: "+anchor)
			}
			if len(modifiedFiles) > 0 {
				limit := min(len(modifiedFiles), 6)
				touched := make([]string, 0, limit)
				for _, f := range modifiedFiles[:limit] {
					touched = append(touched, wrapInlineCode(flattenLine(f, 80)))
				}
				lines = append(lines, "**Touched Files**: "+strings.Join(touched, ", "))
			}
			// Seed fingerprint and slot with the pre-abbreviated identity so equal-error long commands stay distinct.
			idSeed := slot.CheckKey
			if idSeed == "" {
				idSeed = cmd
			}
			makeEntry(
				"pitfalls",
				headingPrefix+headingCmd,
				lines,
				fmt.Sprintf("fail|%s|%s|%s|%s|%s|%s", kindLabel, idSeed, exitSeed, anchor, convFpID, dateTag),
				ComputePitfallSlot(kindLabel, cmd, anchor, slot.CheckKey),
			)
		}

		limit := min(len(pending), 2)
		for i := 0; i < limit; i++ {
			uf := pending[i]
			if !slot.OK {
				same := false
				if uf.CheckKey != "" && slot.CheckKey != "" {
					same = uf.CheckKey == slot.CheckKey
				} else {
					same = uf.Command == slot.Command
				}
				if same {
					continue
				}
			}
			uPrefix := "unresolved " + kindLabel + ": "
			uCmd := previewCommand(uf.Command, uf.Name, kindLabel, 100, uf.CheckKey)
			uHeadingCmd := previewCommand(uf.Command, uf.Name, kindLabel, max(40, 110-len(uPrefix)), uf.CheckKey)
			uAnchor := PickUnresolvedAnchor(uf)
			uLines := []string{fmt.Sprintf("**Unresolved %s**: %s", strings.ToUpper(kindLabel), wrapInlineCode(uCmd))}
			if uAnchor != "" {
				uLines = append(uLines, "**Error**: "+uAnchor)
			}
			idSeed := uf.CheckKey
			if idSeed == "" {
				idSeed = uCmd
			}
			makeEntry(
				"pitfalls",
				uPrefix+uHeadingCmd,
				uLines,
				fmt.Sprintf("unres|%s|%s|%s|%s|%s", kindLabel, idSeed, uAnchor, convFpID, dateTag),
				ComputePitfallSlot("unres-"+kindLabel, uCmd, uAnchor, uf.CheckKey),
			)
		}
	}

	if in.Stall != nil && strings.TrimSpace(in.Stall.CauseID) != "" {
		cause := flattenLine(in.Stall.CauseLabel, 110)
		if cause == "" {
			cause = flattenLine(in.Stall.CauseID, 110)
		}
		phase := flattenLine(in.Stall.Phase, 32)
		if phase == "" {
			phase = "unknown"
		}
		lines := []string{
			fmt.Sprintf("**Stall Phase**: %s (%s)", wrapInlineCode(phase), wrapInlineCode(flattenLine(in.Stall.CauseID, 48))),
			"**Diagnosis**: " + cause,
		}
		if in.Stall.SilentSec != nil {
			secs := int(*in.Stall.SilentSec)
			if secs < 0 {
				secs = 0
			}
			lines = append(lines, fmt.Sprintf("**Silent Duration**: %ds", secs))
		}
		makeEntry(
			"pitfalls",
			"stall: "+in.Stall.CauseID,
			lines,
			fmt.Sprintf("stall|%s|%s|%s|%s", phase, in.Stall.CauseID, convFpID, dateTag),
			ComputePitfallSlot("stall", phase, in.Stall.CauseID, ""),
		)
	}

	if cp != nil && (len(modifiedFiles) > 0 || cp.LastTest != nil || cp.LastBuild != nil) {
		metaBits := []string{"trigger=" + trigger}
		if shortConv != "" {
			metaBits = append(metaBits, "conv="+shortConv)
		}
		if in.Git != nil {
			if br := flattenLine(in.Git.Branch, 48); br != "" {
				metaBits = append(metaBits, "branch="+br)
			}
			if oid := flattenLine(in.Git.HeadOID, 12); oid != "" {
				metaBits = append(metaBits, "head="+oid)
			}
		}
		lines := []string{"**Context**: " + strings.Join(metaBits, " | ")}
		if len(modifiedFiles) > 0 {
			limit := min(len(modifiedFiles), 8)
			shown := make([]string, 0, limit)
			for _, f := range modifiedFiles[:limit] {
				shown = append(shown, wrapInlineCode(flattenLine(f, 96)))
			}
			extra := ""
			if len(modifiedFiles) > len(shown) {
				extra = fmt.Sprintf(" (+%d more)", len(modifiedFiles)-len(shown))
			}
			lines = append(lines, fmt.Sprintf("**Modified (%d)**: %s%s", len(modifiedFiles), strings.Join(shown, ", "), extra))
		}
		testOKSeed := ""
		testCmdSeed := ""
		if cp.LastTest != nil {
			verdict := "FAIL"
			if cp.LastTest.OK {
				verdict = "PASS"
			}
			testOKSeed = strconv.FormatBool(cp.LastTest.OK)
			testCmdSeed = cp.LastTest.Command
			cmdLabel := cp.LastTest.Command
			if cmdLabel == "" {
				cmdLabel = "test"
			}
			lines = append(lines, fmt.Sprintf("**Test**: %s %s", verdict, wrapInlineCode(flattenLine(cmdLabel, 96))))
		}
		buildOKSeed := ""
		buildCmdSeed := ""
		if cp.LastBuild != nil {
			verdict := "FAIL"
			if cp.LastBuild.OK {
				verdict = "PASS"
			}
			buildOKSeed = strconv.FormatBool(cp.LastBuild.OK)
			buildCmdSeed = cp.LastBuild.Command
			cmdLabel := cp.LastBuild.Command
			if cmdLabel == "" {
				cmdLabel = "build"
			}
			lines = append(lines, fmt.Sprintf("**Build**: %s %s", verdict, wrapInlineCode(flattenLine(cmdLabel, 96))))
		}
		titleSuffix := "session " + trigger
		if len(modifiedFiles) > 0 {
			titleSuffix = fmt.Sprintf("%d file(s) updated", len(modifiedFiles))
		} else if cp.LastTest != nil {
			if cp.LastTest.OK {
				titleSuffix = "test PASS"
			} else {
				titleSuffix = "test FAIL"
			}
		}
		headLimit := min(len(modifiedFiles), 8)
		sessionSlot := ""
		if convFpID != "" {
			sessionSlot = "session:" + convFpID
		}
		makeEntry(
			"sessions",
			titleSuffix,
			lines,
			fmt.Sprintf("session|%s|%s|%s|%s|%s|%s||", convFpID, strings.Join(modifiedFiles[:headLimit], ","), testOKSeed, testCmdSeed, buildOKSeed, buildCmdSeed),
			sessionSlot,
		)
	}

	return out
}

type distillStatePayload struct {
	Root     string      `json:"root"`
	CpAt     string      `json:"cpAt"`
	CpMod    int         `json:"cpMod"`
	TAt      string      `json:"tAt"`
	BAt      string      `json:"bAt"`
	Checks   [][]*string `json:"checks,omitempty"`
	BrainSig string      `json:"brainSig"`
	Stall    string      `json:"stall"`
}

// ComputeDistillStateFingerprint hashes the session checkpoint and artifact state.
// It includes top-2 unresolved failure checkKeys so legacy pending checks trigger
// re-distillation once without invalidating unrelated memories.
func ComputeDistillStateFingerprint(rootDir string, cp *store.SessionCheckpoint, brainSig, stallCauseID string) string {
	p := distillStatePayload{
		Root:     rootDir,
		BrainSig: brainSig,
		Stall:    stallCauseID,
	}
	if cp != nil {
		p.CpAt = cp.UpdatedAt
		p.CpMod = cp.ModifiedFileCount
		if cp.LastTest != nil {
			p.TAt = cp.LastTest.At
		}
		if cp.LastBuild != nil {
			p.BAt = cp.LastBuild.At
		}
		extractKeys := func(slot *store.VerificationSlot) []*string {
			if slot == nil || len(slot.UnresolvedFailures) == 0 {
				return []*string{}
			}
			n := min(len(slot.UnresolvedFailures), 2)
			keys := make([]*string, n)
			for i := 0; i < n; i++ {
				if slot.UnresolvedFailures[i].CheckKey != "" {
					k := slot.UnresolvedFailures[i].CheckKey
					keys[i] = &k
				}
			}
			return keys
		}
		testKeys := extractKeys(cp.LastTest)
		buildKeys := extractKeys(cp.LastBuild)
		if len(testKeys) > 0 || len(buildKeys) > 0 {
			p.Checks = [][]*string{testKeys, buildKeys}
		}
	}
	raw, _ := json.Marshal(p)
	return sha256Hex16(string(raw))
}

type fenceState struct {
	ch  byte
	len int
}

func updateFenceState(line string, cur *fenceState) *fenceState {
	m := fenceOpenRE.FindStringSubmatch(line)
	if m == nil {
		return cur
	}
	seq := m[1]
	ch := seq[0]
	if cur == nil {
		return &fenceState{ch: ch, len: len(seq)}
	}
	if cur.ch == ch && len(seq) >= cur.len && fenceCloseRE.MatchString(line) {
		return nil
	}
	return cur
}

type splitTopicResult struct {
	markerLine string
	preamble   string
	entries    []string
	postamble  string
}

func splitTopicAutoEntries(body, topicName string) splitTopicResult {
	norm := strings.ReplaceAll(strings.TrimPrefix(body, "\uFEFF"), "\r\n", "\n")
	lines := strings.Split(norm, "\n")

	var fence *fenceState
	commentIdx := -1
	headingIdx := -1
	for i, line := range lines {
		if fence == nil {
			trimmed := strings.TrimSpace(line)
			if commentIdx == -1 && trimmed == autoSectionCommentMarker {
				commentIdx = i
				break
			}
			if headingIdx == -1 && trimmed == autoSectionMarker {
				headingIdx = i
			}
		}
		fence = updateFenceState(line, fence)
	}

	markerIdx := commentIdx
	if markerIdx == -1 {
		markerIdx = headingIdx
	}
	if markerIdx == -1 {
		trimmed := strings.TrimSpace(norm)
		if trimmed == "" {
			desc := topicDescriptions[topicName]
			if desc == "" {
				desc = "Structured cross-window memory notes."
			}
			trimmed = "# Topic: " + topicName + "\n\n" + desc
		}
		return splitTopicResult{
			markerLine: autoSectionMarker,
			preamble:   trimmed,
		}
	}

	markerLine := strings.TrimSpace(lines[markerIdx])
	preamble := strings.TrimRightFunc(strings.Join(lines[:markerIdx], "\n"), unicode.IsSpace)
	tailLines := lines[markerIdx+1:]

	var entries []string
	var current []string
	postStartIdx := -1
	var tailFence *fenceState
	for i, line := range tailLines {
		if tailFence == nil && (strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "## ")) {
			postStartIdx = i
			break
		}
		if tailFence == nil && strings.HasPrefix(line, "### ") {
			if len(current) > 0 {
				if joined := strings.TrimSpace(strings.Join(current, "\n")); joined != "" {
					entries = append(entries, joined)
				}
			}
			current = []string{line}
		} else {
			current = append(current, line)
		}
		tailFence = updateFenceState(line, tailFence)
	}
	if len(current) > 0 {
		if joined := strings.TrimSpace(strings.Join(current, "\n")); joined != "" {
			entries = append(entries, joined)
		}
	}

	postamble := ""
	if postStartIdx >= 0 {
		postamble = strings.TrimSpace(strings.Join(tailLines[postStartIdx:], "\n"))
	}
	return splitTopicResult{
		markerLine: markerLine,
		preamble:   preamble,
		entries:    entries,
		postamble:  postamble,
	}
}

func renderTopicAutoBody(s splitTopicResult, entries []string) string {
	var parts []string
	if s.preamble != "" {
		parts = append(parts, s.preamble)
	}
	marker := s.markerLine
	if marker == "" {
		marker = autoSectionMarker
	}
	parts = append(parts, marker)
	if len(entries) > 0 {
		parts = append(parts, strings.Join(entries, "\n\n"))
	}
	if s.postamble != "" {
		parts = append(parts, s.postamble)
	}
	return strings.Join(parts, "\n\n") + "\n"
}

func collectExistingFingerprints(body string) map[string]bool {
	fps := make(map[string]bool)
	for _, m := range entryMetaRE.FindAllStringSubmatch(body, -1) {
		fps[m[1]] = true
	}
	return fps
}

func canMergeWS(existingWS, incomingWS string) bool {
	return existingWS == "" || incomingWS == "" || existingWS == incomingWS
}

func trimSingleEntryToBudget(entryBlock string, maxBytes int) string {
	lines := strings.Split(entryBlock, "\n")
	if len(lines) <= 2 {
		budget := maxBytes
		if budget < 64 {
			budget = 64
		}
		return strings.TrimRightFunc(utf8cap.Truncate(entryBlock, budget), unicode.IsSpace)
	}
	kept := []string{lines[0], lines[1]}
	used := len(kept[0]) + 1 + len(kept[1])
	for i := 2; i < len(lines); i++ {
		add := 1 + len(lines[i])
		if used+add <= maxBytes {
			kept = append(kept, lines[i])
			used += add
		} else {
			break
		}
	}
	return strings.TrimRightFunc(strings.Join(kept, "\n"), unicode.IsSpace)
}

func mergeEntriesIntoTopicBody(currentBody, topicName string, incoming []DistillEntry, maxTopicBytes int, wsHash string) (string, bool) {
	if len(incoming) == 0 {
		return currentBody, false
	}
	existingFps := collectExistingFingerprints(currentBody)
	novel := make([]DistillEntry, 0, len(incoming))
	for _, e := range incoming {
		if e.FP == "" || existingFps[e.FP] {
			continue
		}
		existingFps[e.FP] = true
		novel = append(novel, e)
	}
	if len(novel) == 0 {
		return currentBody, false
	}

	split := splitTopicAutoEntries(currentBody, topicName)
	combined := append([]string(nil), split.entries...)
	for _, e := range novel {
		matchIdx := -1
		if e.Slot != "" {
			for i := len(combined) - 1; i >= 0; i-- {
				meta := extractEntryMeta(combined[i])
				if meta.slot == e.Slot && canMergeWS(meta.ws, e.WS) {
					matchIdx = i
					break
				}
			}
		}
		if matchIdx >= 0 {
			if topicName == "pitfalls" || strings.HasPrefix(e.Slot, "pitfall:") {
				combined[matchIdx] = MergePitfallBlocks(combined[matchIdx], e.Block, e.Slot)
			} else if topicName == "sessions" || strings.HasPrefix(e.Slot, "session:") {
				combined = append(combined[:matchIdx], combined[matchIdx+1:]...)
				combined = append(combined, e.Block)
			} else {
				combined[matchIdx] = e.Block
			}
		} else {
			combined = append(combined, e.Block)
		}
	}

	rawBudget := maxTopicBytes
	if rawBudget <= 0 {
		rawBudget = DefaultMaxTopicBytes
	}
	if rawBudget < minTopicBudgetBytes {
		rawBudget = minTopicBudgetBytes
	}
	if rawBudget > maxTopicBudgetBytes {
		rawBudget = maxTopicBudgetBytes
	}
	bodyBudget := rawBudget - headerOverheadBytes
	if bodyBudget < 1024 {
		bodyBudget = 1024
	}

	for len(combined) > 1 && len(renderTopicAutoBody(split, combined)) > bodyBudget {
		dropIdx := -1
		for idx := 0; idx < len(combined)-1; idx++ {
			if canMergeWS(extractEntryMeta(combined[idx]).ws, wsHash) {
				dropIdx = idx
				break
			}
		}
		if dropIdx < 0 {
			return currentBody, false
		}
		combined = append(combined[:dropIdx], combined[dropIdx+1:]...)
	}

	finalBody := renderTopicAutoBody(split, combined)
	if len(finalBody) > bodyBudget {
		if !canMergeWS(extractEntryMeta(combined[0]).ws, wsHash) {
			return currentBody, false
		}
		shellBytes := len(renderTopicAutoBody(split, []string{""}))
		avail := bodyBudget - shellBytes
		if avail < 128 {
			return currentBody, false
		}
		combined[0] = trimSingleEntryToBudget(combined[0], avail)
		finalBody = renderTopicAutoBody(split, combined)
		if len(finalBody) > bodyBudget {
			return currentBody, false
		}
	}
	return finalBody, true
}

func readDistillFP(ctx context.Context, db *store.DB, convID string) string {
	if convID == "" || db == nil || ctx.Err() != nil {
		return ""
	}
	v, ok, err := store.GetMeta(db.Q, store.KeyMemoryDistillFP(identity.ConvID(convID)))
	if err != nil || !ok {
		return ""
	}
	return strings.TrimSpace(v.V)
}

func writeDistillFP(ctx context.Context, db *store.DB, convID, fp string, nowMs int64) error {
	if convID == "" || db == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return db.Update(ctx, func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyMemoryDistillFP(identity.ConvID(convID)), store.Timed[string]{
			V:  fp,
			Ts: nowMs,
		})
	})
}

// DistillSession extracts verification pitfalls and session milestones from an
// already-restored checkpoint into the memory bank with fingerprint-gated fast skips.
func (b *Bank) DistillSession(ctx context.Context, db *store.DB, in DistillInput) (DistillResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	trigger := strings.ToLower(strings.TrimSpace(in.Trigger))
	if trigger == "" {
		trigger = "stop"
	}
	now := in.Now
	if now.IsZero() {
		now = b.nowFn()
	}
	convID := strings.TrimSpace(in.ConversationID)
	wsHash := in.WorkspaceHash
	if wsHash == "" {
		wsHash = b.workspaceHash
	}
	stallCauseID := ""
	if in.Stall != nil {
		stallCauseID = in.Stall.CauseID
	}

	stateFP := ComputeDistillStateFingerprint(string(b.root), in.Checkpoint, in.BrainSig, stallCauseID)
	if (trigger == "stop" || trigger == "handoff") && convID != "" && db != nil {
		if readDistillFP(ctx, db, convID) == stateFP {
			return DistillResult{
				OK:      true,
				Skipped: true,
				Changed: false,
				Reason:  "unchanged_fingerprint",
				StateFP: stateFP,
			}, nil
		}
	}

	in.Trigger = trigger
	in.WorkspaceHash = wsHash
	in.Now = now
	entries := NormalizeDistillEntries(in)

	type topicBatch struct {
		slug    string
		entries []DistillEntry
	}
	var batches []topicBatch
	if len(entries.Pitfalls) > 0 {
		batches = append(batches, topicBatch{slug: "pitfalls", entries: entries.Pitfalls})
	}
	if len(entries.Sessions) > 0 {
		batches = append(batches, topicBatch{slug: "sessions", entries: entries.Sessions})
	}
	if len(batches) == 0 {
		if (trigger == "stop" || trigger == "handoff") && convID != "" && db != nil {
			if err := writeDistillFP(ctx, db, convID, stateFP, now.UnixMilli()); err != nil {
				return DistillResult{}, err
			}
		}
		return DistillResult{
			OK:      true,
			Skipped: true,
			Changed: false,
			Reason:  "no_distillable_facts",
			StateFP: stateFP,
		}, nil
	}

	var written []string
	for _, batch := range batches {
		res, err := b.WriteTopic(batch.slug, nil, func(st FileState) (string, bool, error) {
			next, changed := mergeEntriesIntoTopicBody(st.Body, batch.slug, batch.entries, b.maxTopicBytes, wsHash)
			return next, changed, nil
		})
		if err != nil {
			return DistillResult{}, err
		}
		if res.Changed {
			written = append(written, batch.slug)
		}
	}

	if convID != "" && db != nil {
		if err := writeDistillFP(ctx, db, convID, stateFP, now.UnixMilli()); err != nil {
			return DistillResult{}, err
		}
	}

	reason := "distilled"
	if len(written) == 0 {
		reason = "no_new_entries"
	}
	return DistillResult{
		OK:            true,
		Skipped:       false,
		Changed:       len(written) > 0,
		Reason:        reason,
		WrittenTopics: written,
		StateFP:       stateFP,
	}, nil
}
