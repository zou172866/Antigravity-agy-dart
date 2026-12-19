package contexttools

import (
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/ignore"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func reconcileRHOccurrences(files [][]*rhPair) {
	byGroup := make(map[string][][]*rhPair)
	for _, filePairs := range files {
		perFile := make(map[string][]*rhPair)
		for _, p := range filePairs {
			if p.read != nil {
				perFile[p.read.group] = append(perFile[p.read.group], p)
			}
		}
		for g, entries := range perFile {
			byGroup[g] = append(byGroup[g], entries)
		}
	}

	for key, copies := range byGroup {
		if len(copies) == 0 {
			continue
		}
		primary := copies[0]
		for _, c := range copies[1:] {
			if len(c) > len(primary) {
				primary = c
			}
		}
		if len(primary) == 1 {
			for _, c := range copies {
				for _, p := range c {
					p.occurrence = key
				}
			}
			continue
		}

		coords := make(map[string]string)
		coordDup := make(map[string]bool)
		unnumbered := make(map[string]int)
		timeSlots := make(map[int64]string)
		timeDup := make(map[int64]bool)
		primaryDated := true

		for _, p := range primary {
			var tVal, sVal any
			if p.read.time != nil {
				tVal = *p.read.time
			} else {
				primaryDated = false
			}
			if p.read.step != nil {
				sVal = *p.read.step
			}
			coord := rhDigestJSON([]any{key, tVal, sVal})
			if p.read.time == nil && p.read.step == nil {
				p.occurrence = key
			} else {
				p.occurrence = coord
			}
			if p.read.step == nil && len(p.ref) > 4 && p.ref[4] == groupBatchIndex {
				rank := unnumbered[coord]
				if rank > 0 {
					p.occurrence = rhDigestJSON([]any{coord, rank})
				}
				unnumbered[coord] = rank + 1
			}
			if unnumbered[coord] > 1 {
				coordDup[coord] = true
			} else {
				coords[coord] = p.occurrence
			}
			if p.read.time != nil {
				tv := *p.read.time
				if _, seen := timeSlots[tv]; seen {
					timeDup[tv] = true
				} else {
					timeSlots[tv] = p.occurrence
				}
			}
		}

		for _, copyEntries := range copies {
			if len(copyEntries) == len(primary) && &copyEntries[0] == &primary[0] {
				continue
			}
			if len(copyEntries) == len(primary) {
				exactSeq := true
				for i, p := range copyEntries {
					pr := primary[i]
					isGrp := len(p.ref) > 4 && p.ref[4] == groupBatchIndex
					sameTime := (p.read.time == nil && pr.read.time == nil) || (p.read.time != nil && pr.read.time != nil && *p.read.time == *pr.read.time)
					sameStep := (p.read.step == nil && pr.read.step == nil) || (p.read.step != nil && pr.read.step != nil && *p.read.step == *pr.read.step)
					if (p.read.step == nil && !isGrp) || !sameTime || !sameStep {
						exactSeq = false
						break
					}
				}
				if exactSeq {
					for i, p := range copyEntries {
						p.occurrence = primary[i].occurrence
					}
					continue
				}
			}

			for _, p := range copyEntries {
				var tVal, sVal any
				if p.read.time != nil {
					tVal = *p.read.time
				}
				if p.read.step != nil {
					sVal = *p.read.step
				}
				coord := rhDigestJSON([]any{key, tVal, sVal})
				if occ, ok := coords[coord]; ok && !coordDup[coord] {
					p.occurrence = occ
					continue
				}
				if p.read.time != nil {
					if occ, ok := timeSlots[*p.read.time]; ok && !timeDup[*p.read.time] && !primaryDated {
						p.occurrence = occ
					}
				}
			}
		}
	}
}

func rhConfirmsOtherWorkspace(planner, call, result map[string]any, cwd string) bool {
	dt := rhDeclaredTargets(call)
	if dt == nil || dt.cwd == "" || !filepath.IsAbs(dt.cwd) || rhSameCwd(cwd, dt.cwd) {
		return false
	}
	if rhFailedStep(planner) || rhFailedStep(call) {
		return false
	}
	if tn := rhStripDefaultAPI(strMapStr(result, "tool_name")); tn != "" && tn != rhNormalizeCallName(call) && tn != dt.name {
		return false
	}
	t := &rhTarget{name: dt.name, paths: dt.paths}
	return rhDeliveredBody(result, t, dt.cwd) != ""
}

func rhStepIsCompactionBoundary(step map[string]any, tUpper string) bool {
	if reCompactionStep.MatchString(tUpper) {
		return true
	}
	if b, ok := step["compacted"].(bool); ok && b {
		return true
	}
	return false
}

type rhMeasuredTurn struct {
	offset        int64
	stepIndex     int
	hasStepIndex  bool
	timeMs        int64
	hasTime       bool
	model         string
	contextTokens int
}

func rhMeasuredTurnFromStep(step map[string]any, raw []byte, offset int64) *rhMeasuredTurn {
	if step == nil || rhFailedStep(step) {
		return nil
	}
	u := transcript.ExtractStepUsage(raw)
	if u.ContextTokens <= 0 {
		return nil
	}
	stepIdx, hasIdx := rhStepIndex(step)
	tMs, hasT := rhStepTimeMs(step)
	var msgModel string
	if msg, ok := step["message"].(map[string]any); ok {
		msgModel = strMapStr(msg, "model")
	}
	model := firstNonEmptyRH(strMapStr(step, "model"), strMapStr(step, "model_name"), msgModel)
	return &rhMeasuredTurn{
		offset:        offset,
		stepIndex:     stepIdx,
		hasStepIndex:  hasIdx,
		timeMs:        tMs,
		hasTime:       hasT,
		model:         model,
		contextTokens: u.ContextTokens,
	}
}

func rhDetectContextShrink(prevTokens, currTokens int) bool {
	if prevTokens <= 0 || currTokens <= 0 {
		return false
	}
	severe := prevTokens >= transcript.MinCacheableContextTokens && float64(currTokens) < float64(prevTokens)*transcript.BustDropRatio
	mild := prevTokens >= 12000 && float64(currTokens) < float64(prevTokens)*0.85 && (prevTokens-currTokens) >= 8000
	return severe || mild
}

func rhLatestMeasuredBoundary(turns []*rhMeasuredTurn) *rhMeasuredTurn {
	if len(turns) < 2 {
		return nil
	}
	first := make(map[int]*rhMeasuredTurn, len(turns))
	normalized := make([]*rhMeasuredTurn, 0, len(turns))
	seen := make(map[int]int, len(turns))
	for _, turn := range turns {
		if !turn.hasStepIndex {
			normalized = append(normalized, turn)
			continue
		}
		if _, ok := first[turn.stepIndex]; !ok {
			first[turn.stepIndex] = turn
		}
		if pos, exists := seen[turn.stepIndex]; exists {
			normalized[pos] = turn
		} else {
			seen[turn.stepIndex] = len(normalized)
			normalized = append(normalized, turn)
		}
	}

	var prev *rhMeasuredTurn
	activeModel := ""
	var boundary *rhMeasuredTurn
	for _, turn := range normalized {
		if prev != nil && !(activeModel != "" && turn.model != "" && turn.model != activeModel) {
			if rhDetectContextShrink(prev.contextTokens, turn.contextTokens) {
				if turn.hasStepIndex {
					if f, ok := first[turn.stepIndex]; ok {
						boundary = f
					} else {
						boundary = turn
					}
				} else {
					boundary = turn
				}
			}
		}
		if turn.model != "" {
			activeModel = turn.model
		}
		prev = turn
	}
	return boundary
}

func scanTranscriptFileForRH(txPath pathutil.Abs, location int, isCompact bool, convID, wsKey, cwd string, ig *ignore.Matcher, mirrors map[string]*rhMirrorEntry) (readHistoryLogMeta, []*rhPair, int64, int64, int64, bool, bool) {
	f, err := os.Open(string(txPath))
	if err != nil {
		return readHistoryLogMeta{}, nil, -1, 0, 0, false, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return readHistoryLogMeta{}, nil, -1, 0, 0, false, false
	}

	type rhPendingLaunch struct {
		plannerOffset int64
		plannerLen    int
		plannerRaw    []byte
		planner       map[string]any
		callIdx       int
		resultOffset  int64
		resultLen     int
		resultRaw     []byte
		result        map[string]any
	}
	pendingLaunches := make(map[string]*rhPendingLaunch)

	var pairs []*rhPair
	var turns []*rhMeasuredTurn
	var batch *rhBatch
	var boundary int64 = -1
	var boundaryTime int64
	var fileCheckpointTime int64
	ambiguousWS := false
	reader := bufio.NewReaderSize(f, 64*1024)
	var offset int64
	for {
		lineBytes, readErr := reader.ReadBytes('\n')
		lineLen := len(lineBytes)
		if lineLen > 0 {
			rawTrim := bytes.TrimRight(lineBytes, "\r\n")
			trimmed := bytes.TrimSpace(rawTrim)
			if len(trimmed) > 0 && trimmed[0] == '{' {
				var step map[string]any
				if json.Unmarshal(trimmed, &step) == nil && step != nil {
					if !rhOwnedStep(step, convID) {
						batch = nil
					} else {
						if stepCwd := strMapStr(step, "cwd"); stepCwd != "" && filepath.IsAbs(stepCwd) && !rhSameCwd(cwd, stepCwd) {
							ambiguousWS = true
						}
						tUpper := strings.TrimPrefix(strings.ToUpper(strMapStr(step, "type")), "CORTEX_STEP_TYPE_")
						switch {
						case rhStepIsCompactionBoundary(step, tUpper):
							batch = nil
							turns = turns[:0]
							boundary = offset
							if tMs, ok := rhStepTimeMs(step); ok {
								boundaryTime = tMs
								if tMs > fileCheckpointTime {
									fileCheckpointTime = tMs
								}
							}
						case tUpper == "PLANNER_RESPONSE":
							if turn := rhMeasuredTurnFromStep(step, rawTrim, offset); turn != nil {
								turns = append(turns, turn)
							}
							batch = newRHBatch(offset, rawTrim, step)
						case tUpper == "SYSTEM_MESSAGE":
							verified := false
							if dChild, _, dOk := rhHostDelivery(step, convID); dOk {
								if launch := pendingLaunches[dChild]; launch != nil && rhSameCwd(cwd, strMapStr(step, "cwd")) {
									verified = true
									rec := buildReadReceipt(launch.planner, launch.callIdx, launch.result, convID, wsKey, cwd, ig, step)
									if rec != nil {
										proof := rhSha256Hex(launch.plannerRaw, launch.resultRaw)
										msgProof := rhSha256Hex(rawTrim)
										ref := []any{
											launch.plannerOffset, launch.plannerLen,
											launch.resultOffset, launch.resultLen,
											launch.callIdx, proof,
											offset, len(rawTrim), msgProof,
										}
										var tMs int64
										var hasT bool
										if rec.time != nil {
											tMs = *rec.time
											hasT = true
										}
										pairs = append(pairs, &rhPair{
											base:     rec.base,
											read:     rec.read,
											timeMs:   tMs,
											hasTime:  hasT,
											step:     rec.step,
											relative: rec.rel,
											ref:      ref,
										})
									}
								}
							}
							if verified && batch != nil && !batch.grouped {
								batch.requireID = true
							} else {
								batch = nil
							}
						case batch != nil && (tUpper == "GENERIC" || tUpper == "TOOL_RESULT"):
							idx, matched, clear := rhMatchReply(batch, step, cwd)
							if clear {
								batch = nil
							} else if matched {
								if !ambiguousWS && idx >= 0 && idx < len(batch.calls) {
									ambiguousWS = rhConfirmsOtherWorkspace(batch.planner, batch.calls[idx], step, cwd)
								}
								proof := rhSha256Hex(batch.plannerRaw, rawTrim)
								ref := []any{batch.plannerOffset, batch.plannerLen, offset, len(rawTrim), idx, proof}
								if idx >= 0 && idx < len(batch.calls) {
									if child, _, ok := rhLaunchedChild(batch.calls[idx], step, convID); ok &&
										!rhFailedStep(batch.planner) && rhSameCwd(cwd, strMapStr(batch.planner, "cwd")) && rhSameCwd(cwd, strMapStr(step, "cwd")) {
										prev, hasPrev := pendingLaunches[child]
										if hasPrev && (prev == nil || prev.plannerOffset != batch.plannerOffset || prev.callIdx != idx) {
											pendingLaunches[child] = nil
										} else {
											pRawCopy := make([]byte, len(batch.plannerRaw))
											copy(pRawCopy, batch.plannerRaw)
											rRawCopy := make([]byte, len(rawTrim))
											copy(rRawCopy, rawTrim)
											pendingLaunches[child] = &rhPendingLaunch{
												plannerOffset: batch.plannerOffset,
												plannerLen:    batch.plannerLen,
												plannerRaw:    pRawCopy,
												planner:       batch.planner,
												callIdx:       idx,
												resultOffset:  offset,
												resultLen:     len(rawTrim),
												resultRaw:     rRawCopy,
												result:        step,
											}
										}
									}
								}
								rec := buildReadReceipt(batch.planner, idx, step, convID, wsKey, cwd, ig, nil)
								if rec != nil {
									var tMs int64
									var hasT bool
									if rec.time != nil {
										tMs = *rec.time
										hasT = true
									}
									pair := &rhPair{
										base:     rec.base,
										read:     rec.read,
										timeMs:   tMs,
										hasTime:  hasT,
										step:     rec.step,
										relative: rec.rel,
										ref:      ref,
									}
									registerRHMirror(mirrors, location, pair, rec, step, isCompact)
									if idx == groupBatchIndex {
										batch.receipts = append(batch.receipts, pair)
									} else {
										pairs = append(pairs, pair)
									}
								}
								if idx == groupBatchIndex {
									if rec == nil {
										batch = nil
									} else if len(batch.receipts) >= len(batch.calls) {
										pairs = append(pairs, batch.receipts...)
										batch = nil
									}
								} else {
									delete(batch.pending, idx)
									if len(batch.pending) == 0 {
										batch = nil
									}
								}
							}
						default:
							batch = nil
						}
					}
				}
			}
		}
		offset += int64(lineLen)
		if readErr != nil {
			break
		}
	}

	if measured := rhLatestMeasuredBoundary(turns); measured != nil {
		boundary = measured.offset
		if measured.hasTime {
			boundaryTime = measured.timeMs
			if measured.timeMs > fileCheckpointTime {
				fileCheckpointTime = measured.timeMs
			}
		} else {
			boundaryTime = 0
		}
	}

	logMeta := readHistoryLogMeta{
		Location: location,
		Size:     st.Size(),
		MtimeMs:  float64(st.ModTime().UnixNano()) / 1e6,
	}
	return logMeta, pairs, boundary, boundaryTime, fileCheckpointTime, ambiguousWS, true
}

var rhTranscriptCandidates = [][]string{
	{".system_generated", "logs", "transcript.jsonl"},
	{".system_generated", "logs", "transcript_full.jsonl"},
	{".system_generated", "transcript.jsonl"},
	{".system_generated", "transcript_full.jsonl"},
	{"transcript.jsonl"},
	{"transcript_full.jsonl"},
}

func resolveTranscriptLocations(convID identity.ConvID, extraRoots []pathutil.Abs, includeDefault bool) []struct {
	path      pathutil.Abs
	location  int
	isCompact bool
} {
	dir, ok := handoff.ResolveConversationBrainDir(convID, extraRoots, includeDefault)
	if !ok {
		return nil
	}
	var out []struct {
		path      pathutil.Abs
		location  int
		isCompact bool
	}
	for idx, segs := range rhTranscriptCandidates {
		cand, err := pathutil.Resolve(string(dir.RealConvDir), filepath.Join(segs...))
		if err != nil || !pathutil.Contains(dir.RealConvDir, cand) {
			continue
		}
		realCand, err := pathutil.Real(cand)
		if err != nil || !pathutil.Contains(dir.RealConvDir, realCand) {
			continue
		}
		st, err := os.Stat(string(realCand))
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			continue
		}
		isCompact := filepath.Base(string(realCand)) == "transcript.jsonl"
		out = append(out, struct {
			path      pathutil.Abs
			location  int
			isCompact bool
		}{path: realCand, location: idx, isCompact: isCompact})
	}
	return out
}

func prepareReadHistory(db *store.DB, convID identity.ConvID, cwd string, extraRoots []pathutil.Abs, includeDefault bool) bool {
	preserve := false
	if db != nil && !convID.IsDefaultOrEmpty() {
		if rawOld, ok := db.Q.GetReadHistoryMeta(string(convID)); ok {
			if oldMeta, decOK := decodeReadHistoryMeta(rawOld); decOK {
				preserve = oldMeta.HasUserInstructions
			}
		}
	}
	avail, _ := indexReadHistory(db, convID, cwd, extraRoots, includeDefault, preserve)
	return avail
}

func indexReadHistory(db *store.DB, convID identity.ConvID, cwd string, extraRoots []pathutil.Abs, includeDefault, hasUserInstructions bool) (available bool, incomplete bool) {
	if db == nil || convID.IsDefaultOrEmpty() || cwd == "" {
		return false, false
	}
	locs := resolveTranscriptLocations(convID, extraRoots, includeDefault)
	if len(locs) == 0 {
		return false, false
	}
	wsKey := rhWorkspaceKey(cwd)
	ambiguousWorkspace := false
	hasOld := false
	if rawOld, ok := db.Q.GetReadHistoryMeta(string(convID)); ok {
		if oldMeta, decOK := decodeReadHistoryMeta(rawOld); decOK {
			hasOld = true
			if oldMeta.AmbiguousWorkspace || (oldMeta.Ws != "" && oldMeta.Ws != wsKey) {
				ambiguousWorkspace = true
			}
		}
	}

	ig := ignore.Load(cwd, ignore.ProfileWalk)
	mirrors := make(map[string]*rhMirrorEntry)

	type scannedFile struct {
		lm           readHistoryLogMeta
		pairs        []*rhPair
		boundary     int64
		boundaryTime int64
	}
	var scanned []scannedFile
	var latestCheckpointTime int64
	for _, loc := range locs {
		lm, pairs, boundary, boundaryTime, fileCpTime, fileAmb, ok := scanTranscriptFileForRH(loc.path, loc.location, loc.isCompact, string(convID), wsKey, cwd, ig, mirrors)
		if !ok {
			continue
		}
		if fileAmb {
			ambiguousWorkspace = true
		}
		if fileCpTime > latestCheckpointTime {
			latestCheckpointTime = fileCpTime
		}
		scanned = append(scanned, scannedFile{
			lm:           lm,
			pairs:        pairs,
			boundary:     boundary,
			boundaryTime: boundaryTime,
		})
	}

	var fileLogs []readHistoryLogMeta
	var filePairs [][]*rhPair
	for _, sf := range scanned {
		var kept []*rhPair
		for _, p := range sf.pairs {
			var replyOffset int64 = -1
			if len(p.ref) > 6 {
				if v, ok := refInt64(p.ref[6]); ok {
					replyOffset = v
				}
			}
			if replyOffset < 0 && len(p.ref) > 2 {
				if v, ok := refInt64(p.ref[2]); ok {
					replyOffset = v
				}
			}
			historical := (sf.boundary >= 0 && replyOffset >= 0 && replyOffset < sf.boundary) ||
				(p.timeMs > 0 && p.timeMs < latestCheckpointTime &&
					(sf.boundary < 0 || (sf.boundaryTime > 0 && sf.boundaryTime < latestCheckpointTime && p.timeMs >= sf.boundaryTime)))
			if historical && ambiguousWorkspace && p.relative {
				incomplete = true
				continue
			}
			if historical {
				kept = append(kept, p)
			}
		}
		if len(kept) == 0 {
			continue
		}
		fileLogs = append(fileLogs, sf.lm)
		filePairs = append(filePairs, kept)
	}

	if len(filePairs) > 0 {
		reconcileRHOccurrences(filePairs)
	}

	var finalLogs []readHistoryLogMeta
	for i, lm := range fileLogs {
		pairs := filePairs[i]
		hasPref := false
		for _, p := range pairs {
			var tVal, sVal any
			if p.hasTime {
				tVal = p.timeMs
			}
			if p.step != nil {
				sVal = *p.step
			}
			lm.Order = append(lm.Order, []any{tVal, sVal})
			lm.Refs = append(lm.Refs, p.ref)
			lm.Occurrences = append(lm.Occurrences, p.occurrence)
			var handles []string
			if p.base != "" {
				handles = append(handles, p.base)
				if p.occurrence != "" && p.read != nil {
					handles = append(handles, rhSourceID([]any{p.base, p.occurrence}))
					handles = append(handles, rhSourceID([]any{p.base, p.read.group}))
				}
			}
			lm.Handles = append(lm.Handles, handles)
			if p.preferred != nil && p.preferred.occurrence != "" {
				hasPref = true
			}
		}
		if hasPref {
			lm.Preferred = make([]string, len(pairs))
			for j, p := range pairs {
				if p.preferred != nil && p.preferred.occurrence != "" {
					lm.Preferred[j] = rhSourceID([]any{p.preferred.base, p.preferred.occurrence})
				}
			}
		}
		finalLogs = append(finalLogs, lm)
	}

	if len(finalLogs) > 0 || hasOld || ambiguousWorkspace || hasUserInstructions {
		meta := readHistoryMeta{
			Ws:                  wsKey,
			AmbiguousWorkspace:  ambiguousWorkspace,
			HasUserInstructions: hasUserInstructions,
			FileIdentity:        "fstat",
			Logs:                finalLogs,
		}
		if encoded, err := encodeReadHistoryMeta(meta, time.Now().UnixMilli()); err == nil {
			_ = db.Q.SetReadHistoryMeta(string(convID), encoded)
		}
	}
	return len(finalLogs) > 0, incomplete
}

func readFileSlice(f *os.File, offset int64, length int) ([]byte, bool) {
	if offset < 0 || length <= 0 || length > 512*1024 {
		return nil, false
	}
	buf := make([]byte, length)
	n, err := f.ReadAt(buf, offset)
	if err != nil && err != io.EOF {
		return nil, false
	}
	if n != length {
		return nil, false
	}
	return buf, true
}

func refInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(x), true
	case int64:
		return x, true
	case int:
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	}
	return 0, false
}

func loadDeliveredReads(db *store.DB, convID identity.ConvID, cwd, requestedSourceID string, extraRoots []pathutil.Abs, includeDefault bool) []rhDeliveredItem {
	if db == nil || convID.IsDefaultOrEmpty() || cwd == "" {
		return nil
	}
	rawMeta, ok := db.Q.GetReadHistoryMeta(string(convID))
	var meta readHistoryMeta
	metaOK := false
	if ok {
		meta, metaOK = decodeReadHistoryMeta(rawMeta)
	}
	if !metaOK {
		if !prepareReadHistory(db, convID, cwd, extraRoots, includeDefault) {
			return nil
		}
		rawMeta, ok = db.Q.GetReadHistoryMeta(string(convID))
		if !ok {
			return nil
		}
		meta, metaOK = decodeReadHistoryMeta(rawMeta)
	}
	if !metaOK || meta.Ws != rhWorkspaceKey(cwd) {
		return nil
	}

	dir, hasDir := handoff.ResolveConversationBrainDir(convID, extraRoots, includeDefault)
	if !hasDir {
		return nil
	}
	for _, lm := range meta.Logs {
		if lm.Location < 0 || lm.Location >= len(rhTranscriptCandidates) {
			continue
		}
		segs := rhTranscriptCandidates[lm.Location]
		cand, err := pathutil.Resolve(string(dir.RealConvDir), filepath.Join(segs...))
		if err != nil || !pathutil.Contains(dir.RealConvDir, cand) {
			continue
		}
		if st, err := os.Stat(string(cand)); err == nil && st.Size() != lm.Size {
			if prepareReadHistory(db, convID, cwd, extraRoots, includeDefault) {
				if raw2, ok2 := db.Q.GetReadHistoryMeta(string(convID)); ok2 {
					if m2, dec2 := decodeReadHistoryMeta(raw2); dec2 && m2.Ws == rhWorkspaceKey(cwd) {
						meta = m2
					}
				}
			}
			break
		}
	}
	ig := ignore.Load(cwd, ignore.ProfileWalk)

	type openLog struct {
		log readHistoryLogMeta
		f   *os.File
	}
	var openLogs []*openLog
	defer func() {
		for _, ol := range openLogs {
			_ = ol.f.Close()
		}
	}()

	type workItem struct {
		log       readHistoryLogMeta
		f         *os.File
		n         int
		ref       []any
		timeMs    int64
		step      int
		hasStep   bool
		preferred string
	}
	var items []workItem

	for _, lm := range meta.Logs {
		if lm.Location < 0 || lm.Location >= len(rhTranscriptCandidates) {
			continue
		}
		segs := rhTranscriptCandidates[lm.Location]
		cand, err := pathutil.Resolve(string(dir.RealConvDir), filepath.Join(segs...))
		if err != nil || !pathutil.Contains(dir.RealConvDir, cand) {
			continue
		}
		f, err := os.Open(string(cand))
		if err != nil {
			continue
		}
		openLogs = append(openLogs, &openLog{log: lm, f: f})

		for n, ref := range lm.Refs {
			if requestedSourceID != "" && requestedSourceID != "read-history:"+string(convID) && n < len(lm.Handles) && len(lm.Handles[n]) > 0 {
				found := false
				for _, h := range lm.Handles[n] {
					if h == requestedSourceID {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			}
			var tMs int64
			var sVal int
			var hasStep bool
			if n < len(lm.Order) && len(lm.Order[n]) >= 2 {
				if tv, ok := refInt64(lm.Order[n][0]); ok {
					tMs = tv
				}
				if sv, ok := refInt64(lm.Order[n][1]); ok {
					sVal = int(sv)
					hasStep = true
				}
			}
			pref := ""
			if n < len(lm.Preferred) {
				pref = lm.Preferred[n]
			}
			items = append(items, workItem{
				log:       lm,
				f:         f,
				n:         n,
				ref:       ref,
				timeMs:    tMs,
				step:      sVal,
				hasStep:   hasStep,
				preferred: pref,
			})
		}
	}

	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.timeMs != b.timeMs {
			return a.timeMs < b.timeMs
		}
		sa, sb := int(^uint(0)>>1), int(^uint(0)>>1)
		if a.hasStep {
			sa = a.step
		}
		if b.hasStep {
			sb = b.step
		}
		if sa != sb {
			return sa < sb
		}
		pa, pb := 0, 0
		if a.preferred != "" {
			pa = 1
		}
		if b.preferred != "" {
			pb = 1
		}
		if pa != pb {
			return pa < pb
		}
		if len(a.log.Refs) != len(b.log.Refs) {
			return len(a.log.Refs) > len(b.log.Refs)
		}
		return a.n < b.n
	})

	seen := make(map[string]bool)
	checkedPaths := make(map[string]bool)
	var out []rhDeliveredItem

	for _, it := range items {
		if requestedSourceID == "" && it.preferred != "" && seen[it.preferred] {
			continue
		}
		if len(it.ref) < 6 {
			continue
		}
		startCall, ok1 := refInt64(it.ref[0])
		lenCall, ok2 := refInt64(it.ref[1])
		startReply, ok3 := refInt64(it.ref[2])
		lenReply, ok4 := refInt64(it.ref[3])
		callIdx64, ok5 := refInt64(it.ref[4])
		proof, _ := it.ref[5].(string)
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || proof == "" {
			continue
		}
		rawCall, ok := readFileSlice(it.f, startCall, int(lenCall))
		if !ok {
			continue
		}
		rawReply, ok := readFileSlice(it.f, startReply, int(lenReply))
		if !ok {
			continue
		}
		if rhSha256Hex(rawCall, rawReply) != proof {
			continue
		}
		var planner, result, message map[string]any
		if json.Unmarshal(rawCall, &planner) != nil || json.Unmarshal(rawReply, &result) != nil {
			continue
		}
		if rid, hasID := rhResultID(result); hasID {
			rawCalls, _ := planner["tool_calls"].([]any)
			calls := make([]map[string]any, len(rawCalls))
			for i, rc := range rawCalls {
				calls[i], _ = rc.(map[string]any)
			}
			uIdx, unique, exists := rhUniqueCallIndex(calls, rid)
			if !exists || !unique || uIdx != int(callIdx64) {
				continue
			}
		}
		if len(it.ref) >= 9 {
			startMsg, okM1 := refInt64(it.ref[6])
			lenMsg, okM2 := refInt64(it.ref[7])
			msgProof, _ := it.ref[8].(string)
			if !okM1 || !okM2 || msgProof == "" {
				continue
			}
			rawMsg, ok := readFileSlice(it.f, startMsg, int(lenMsg))
			if !ok || rhSha256Hex(rawMsg) != msgProof {
				continue
			}
			if json.Unmarshal(rawMsg, &message) != nil {
				continue
			}
		}
		rec := buildReadReceipt(planner, int(callIdx64), result, string(convID), meta.Ws, cwd, ig, message)
		if rec == nil {
			continue
		}
		pathKey := strings.Join(rec.paths, "\x00")
		if len(rec.paths) > 0 && !checkedPaths[pathKey] {
			if vis := rhVisibleTargets(rec.paths, cwd, ig); len(vis) == 0 {
				continue
			}
			checkedPaths[pathKey] = true
		}

		sourceID := rec.base
		var groupSourceID string
		if rec.read != nil && it.n < len(it.log.Occurrences) {
			occ := it.log.Occurrences[it.n]
			if occ == "" {
				continue
			}
			sourceID = rhSourceID([]any{rec.base, occ})
			groupSourceID = rhSourceID([]any{rec.base, rec.read.group})
		}
		if seen[sourceID] {
			continue
		}
		seen[sourceID] = true

		srcName := strings.Join(rec.paths, ", ")
		itemKind := "read_history"
		if rec.child != "" {
			srcName = rec.child
			itemKind = "subagent_report"
		} else if rec.group {
			srcName = "file unconfirmed"
		} else {
			srcName, _ = security.Redact(srcName)
		}
		when := ""
		if rec.time != nil {
			when = time.UnixMilli(*rec.time).UTC().Format(time.RFC3339Nano)
		}
		pos := ""
		if rec.step != nil {
			pos = fmt.Sprintf("step %d", *rec.step)
		}
		var metaParts []string
		if when != "" {
			metaParts = append(metaParts, when)
		}
		if pos != "" {
			metaParts = append(metaParts, pos)
		}
		suffix := "historical content"
		if len(metaParts) > 0 {
			suffix = strings.Join(metaParts, ", ")
		}
		label := fmt.Sprintf("Pre-compaction %s · %s · %s", rec.name, srcName, suffix)
		contentLabel := fmt.Sprintf("Pre-compaction %s · %s · historical content (occurrence unspecified)", rec.name, srcName)

		out = append(out, rhDeliveredItem{
			sourceId:     sourceID,
			legacyId:     rec.base,
			groupId:      groupSourceID,
			label:        label,
			contentLabel: contentLabel,
			kind:         itemKind,
			body:         rec.body,
			paths:        rec.paths,
			noOccurrence: rec.child == "" && (it.n >= len(it.log.Occurrences) || (when == "" && pos == "")),
		})
	}
	return out
}

func searchReadHistory(db *store.DB, convID identity.ConvID, cwd, sourceID string, queries []string, offset, limit int, existingMatches int, extraRoots []pathutil.Abs, includeDefault bool) (hits []store.Hit, totalAdded int) {
	items := loadDeliveredReads(db, convID, cwd, sourceID, extraRoots, includeDefault)
	if len(items) == 0 {
		return nil, 0
	}
	var lowTerms []string
	maxTermLen := 0
	seenTerm := make(map[string]bool)
	for _, q := range queries {
		t := strings.ToLower(strings.TrimSpace(q))
		if t == "" || seenTerm[t] {
			continue
		}
		seenTerm[t] = true
		lowTerms = append(lowTerms, t)
		if len(t) > maxTermLen {
			maxTermLen = len(t)
		}
	}
	if len(lowTerms) == 0 {
		return nil, 0
	}

	skip := offset - existingMatches
	if skip < 0 {
		skip = 0
	}
	matchesSeen := 0

	for _, item := range items {
		occAlias := sourceID != "" && item.sourceId != sourceID && (sourceID == item.legacyId || sourceID == item.groupId)
		allowPrefix := sourceID == "" || sourceID == "read-history:"+string(convID) || item.sourceId == sourceID || occAlias
		if !allowPrefix {
			continue
		}
		label := item.label
		if occAlias {
			label = item.contentLabel
		}
		text := strings.ReplaceAll(item.body, "\r\n", "\n")
		chunks := store.ChunkContentDetailed(text, readHistoryChunkBytes, "", nil)
		searchPos := 0
		for i, ch := range chunks {
			start := -1
			if searchPos <= len(text) {
				if rel := strings.Index(text[searchPos:], ch.Body); rel >= 0 {
					start = searchPos + rel
					searchPos = start + len(ch.Body)
				}
			}
			cnt, snip, matched := handoff.MatchRecoveryBody(ch.Body, text, start, lowTerms, maxTermLen)
			if !matched {
				continue
			}
			matchesSeen++
			if matchesSeen <= skip || len(hits) >= limit {
				continue
			}
			outID := item.sourceId
			if sourceID != "" && sourceID != "read-history:"+string(convID) {
				outID = sourceID
			}
			hits = append(hits, store.Hit{
				SourceID: outID,
				Ord:      i,
				Title:    label,
				RRFScore: 0,
				Matches:  cnt,
				Snippet:  snip,
			})
		}
	}
	return hits, matchesSeen
}

func expandReadHistoryWindow(db *store.DB, convID identity.ConvID, cwd, sourceID string, ord, contextChunks int, extraRoots []pathutil.Abs, includeDefault bool) (*store.ChunkWindowResult, bool) {
	items := loadDeliveredReads(db, convID, cwd, sourceID, extraRoots, includeDefault)
	for _, item := range items {
		occAlias := item.sourceId != sourceID && (sourceID == item.legacyId || sourceID == item.groupId)
		if item.sourceId != sourceID && !occAlias {
			continue
		}
		label := item.label
		if occAlias {
			label = item.contentLabel
		}
		text := strings.ReplaceAll(item.body, "\r\n", "\n")
		rawChunks := store.ChunkContentDetailed(text, readHistoryChunkBytes, "", nil)
		if ord < 0 || ord >= len(rawChunks) {
			return nil, false
		}
		if contextChunks < 0 {
			contextChunks = 0
		}
		if contextChunks > 3 {
			contextChunks = 3
		}
		startOrd := ord - contextChunks
		if startOrd < 0 {
			startOrd = 0
		}
		endOrd := ord + contextChunks
		if endOrd >= len(rawChunks) {
			endOrd = len(rawChunks) - 1
		}
		chunks := make([]store.Chunk, 0, endOrd-startOrd+1)
		for i := startOrd; i <= endOrd; i++ {
			chunks = append(chunks, store.Chunk{
				Ord:   i,
				Title: label,
				Body:  utf8cap.Truncate(rawChunks[i].Body, readHistoryChunkBytes),
			})
		}
		return &store.ChunkWindowResult{
			SourceID:   sourceID,
			Label:      label,
			Kind:       item.kind,
			ChunkCount: len(rawChunks),
			Ord:        ord,
			StartOrd:   startOrd,
			EndOrd:     endOrd,
			HasPrev:    startOrd > 0,
			HasNext:    endOrd+1 < len(rawChunks),
			Chunks:     chunks,
		}, true
	}
	return nil, false
}
