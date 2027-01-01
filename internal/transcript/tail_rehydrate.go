package transcript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

const (
	CacheDiagFullReadMaxBytes       = 2 * 1024 * 1024
	CacheDiagCompactSiblingMaxBytes = 4 * 1024 * 1024
	CacheDiagStreamFullMaxBytes     = 32 * 1024 * 1024
	CacheDiagTailBytes              = 512 * 1024
	CacheDiagMaxLineBytes           = 1024 * 1024
)

// TranscriptSampling describes how a transcript was loaded for cache diagnostics.
type TranscriptSampling struct {
	Mode          string `json:"mode"`
	IsTailSampled bool   `json:"isTailSampled"`
	SourceBytes   int64  `json:"sourceBytes"`
	RetainedSteps int    `json:"retainedSteps"`
	DroppedSteps  int    `json:"droppedSteps"`
}

// LoadedTranscript holds the step records and sampling metadata loaded for cache diagnostics.
type LoadedTranscript struct {
	Path          pathutil.Abs
	Records       []StepRecord
	RawSteps      []json.RawMessage
	Sampling      TranscriptSampling
	SourceModTime time.Time
}

var cacheDiagFullRelPaths = [][]string{
	{".system_generated", "logs", "transcript_full.jsonl"},
	{".system_generated", "transcript_full.jsonl"},
	{"transcript_full.jsonl"},
	{".system_generated", "logs", "transcript.jsonl"},
	{".system_generated", "transcript.jsonl"},
	{"transcript.jsonl"},
}

// LocateTranscriptForCacheDiagWithEnv locates the richest transcript using an explicit home/env dir
// so isolated tests never inspect the real ~/.gemini/ directory.
func LocateTranscriptForCacheDiagWithEnv(convID identity.ConvID, homeDir, geminiEnvDir string) (primary pathutil.Abs, siblingCompact pathutil.Abs, err error) {
	safeID := identity.SanitizeConvID(string(convID))
	if safeID == "" {
		return "", "", errors.New("transcript: invalid conversation id")
	}
	var rawRoots []string
	if envDir := strings.TrimSpace(geminiEnvDir); envDir != "" {
		for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
			rawRoots = append(rawRoots, filepath.Join(envDir, sub, "brain"))
		}
	}
	if home := strings.TrimSpace(homeDir); home != "" {
		for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
			rawRoots = append(rawRoots, filepath.Join(home, ".gemini", sub, "brain"))
		}
	}
	for _, r := range rawRoots {
		rootAbs, err := pathutil.Resolve("", r)
		if err != nil {
			continue
		}
		realRoot, err := pathutil.Real(rootAbs)
		if err != nil {
			continue
		}
		convDir, err := pathutil.Resolve(string(realRoot), string(safeID))
		if err != nil || !pathutil.Contains(realRoot, convDir) {
			continue
		}
		realConv, err := pathutil.Real(convDir)
		if err != nil || !pathutil.Contains(realRoot, realConv) {
			continue
		}
		for _, segs := range cacheDiagFullRelPaths {
			rel := filepath.Join(segs...)
			cand, err := pathutil.Resolve(string(realConv), rel)
			if err != nil || !pathutil.Contains(realConv, cand) {
				continue
			}
			realCand, err := pathutil.Real(cand)
			if err != nil || !pathutil.Contains(realConv, realCand) {
				continue
			}
			st, err := os.Stat(string(realCand))
			if err == nil && st.Mode().IsRegular() {
				if filepath.Base(string(realCand)) == "transcript_full.jsonl" {
					sibCand, err := pathutil.Resolve(filepath.Dir(string(realCand)), "transcript.jsonl")
					if err == nil && pathutil.Contains(realConv, sibCand) {
						if realSib, err := pathutil.Real(sibCand); err == nil && pathutil.Contains(realConv, realSib) {
							if sst, err := os.Stat(string(realSib)); err == nil && sst.Mode().IsRegular() {
								siblingCompact = realSib
							}
						}
					}
				}
				return realCand, siblingCompact, nil
			}
		}
	}
	return "", "", os.ErrNotExist
}

type stepBounds struct {
	hasMinIdx bool
	minIdx    int
	hasMaxIdx bool
	maxIdx    int
	minTsMs   int64
	maxTsMs   int64
}

func parseStepMap(rec StepRecord) map[string]any {
	if len(rec.Raw) == 0 {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(rec.Raw, &m) != nil {
		return nil
	}
	return m
}

func parseStepCreatedAtMs(m map[string]any) (int64, bool) {
	ts := extractStepCreatedAt(m)
	if ts == "" {
		return 0, false
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return 0, false
	}
	ms := t.UnixMilli()
	if ms <= 0 {
		return 0, false
	}
	return ms, true
}

func getStepIndexBounds(records []StepRecord) stepBounds {
	var b stepBounds
	for _, rec := range records {
		m := parseStepMap(rec)
		if m == nil {
			continue
		}
		if !isSubagentStepMap(m) {
			if idx, ok := parseExplicitStepIndex(m); ok {
				if !b.hasMinIdx || idx < b.minIdx {
					b.hasMinIdx = true
					b.minIdx = idx
				}
				if !b.hasMaxIdx || idx > b.maxIdx {
					b.hasMaxIdx = true
					b.maxIdx = idx
				}
			}
		}
		if ms, ok := parseStepCreatedAtMs(m); ok {
			if b.minTsMs == 0 || ms < b.minTsMs {
				b.minTsMs = ms
			}
			if ms > b.maxTsMs {
				b.maxTsMs = ms
			}
		}
	}
	return b
}

// Return nil when the compact transcript and the tail cannot be joined without a gap.
func stitchNewerTailSteps(baseSteps, tailSteps []StepRecord) []StepRecord {
	baseBounds := getStepIndexBounds(baseSteps)
	tailBounds := getStepIndexBounds(tailSteps)
	if baseBounds.hasMaxIdx && tailBounds.hasMinIdx {
		if baseBounds.maxIdx+1 < tailBounds.minIdx {
			return nil
		}
	} else if tailBounds.minTsMs == 0 || baseBounds.maxTsMs < tailBounds.minTsMs {
		return nil
	}
	out := append([]StepRecord(nil), baseSteps...)

	boundaryNamedPos := make(map[string]int)
	boundaryUnidPos := make(map[string][]int)
	if baseBounds.hasMaxIdx {
		for i, rec := range out {
			m := parseStepMap(rec)
			if m == nil || isSubagentStepMap(m) {
				continue
			}
			idx, ok := parseExplicitStepIndex(m)
			if !ok || idx != baseBounds.maxIdx {
				continue
			}
			t := strings.ToUpper(strField(m, "type"))
			if t == "" {
				continue
			}
			if t == "GENERIC" || t == "TOOL_RESULT" {
				if cid := extractResultCallID(m); cid != "" {
					boundaryNamedPos[t+"|"+cid] = i
				} else {
					boundaryUnidPos[t] = append(boundaryUnidPos[t], i)
				}
			} else {
				boundaryNamedPos[t] = i
			}
		}
	}

	seenStrictlyNewer := baseBounds.hasMaxIdx && tailBounds.hasMinIdx && tailBounds.minIdx > baseBounds.maxIdx
	unidCursor := make(map[string]int)

	for _, rec := range tailSteps {
		m := parseStepMap(rec)
		if m == nil {
			continue
		}
		isSub := isSubagentStepMap(m)
		idx, hasIdx := parseExplicitStepIndex(m)
		tsMs, hasTs := parseStepCreatedAtMs(m)
		if !isSub {
			if baseBounds.hasMaxIdx && hasIdx {
				if idx > baseBounds.maxIdx {
					seenStrictlyNewer = true
				} else if idx == baseBounds.maxIdx && !seenStrictlyNewer {
					t := strings.ToUpper(strField(m, "type"))
					if t == "GENERIC" || t == "TOOL_RESULT" {
						if cid := extractResultCallID(m); cid != "" {
							if pos, ok := boundaryNamedPos[t+"|"+cid]; ok {
								out[pos] = rec
								continue
							}
						} else if arr := boundaryUnidPos[t]; unidCursor[t] < len(arr) {
							out[arr[unidCursor[t]]] = rec
							unidCursor[t]++
							continue
						}
					} else if pos, ok := boundaryNamedPos[t]; ok {
						out[pos] = rec
						continue
					}
					out = append(out, rec)
					continue
				} else if idx < baseBounds.maxIdx {
					continue
				}
			} else if !baseBounds.hasMaxIdx && baseBounds.maxTsMs > 0 && hasTs {
				if tsMs > baseBounds.maxTsMs {
					seenStrictlyNewer = true
				} else {
					continue
				}
			}
		}
		if seenStrictlyNewer {
			out = append(out, rec)
		}
	}
	return out
}

func stepHasCalls(m map[string]any) bool {
	if m == nil {
		return false
	}
	arr, ok := m["tool_calls"].([]any)
	return ok && len(arr) > 0
}

func stepOwnsCallID(m map[string]any, id string) bool {
	arr, ok := m["tool_calls"].([]any)
	if !ok {
		return false
	}
	for _, item := range arr {
		cm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if extractToolCallID(cm) == id {
			return true
		}
	}
	return false
}

func restoreReceiptKey(m map[string]any) (string, bool) {
	if m == nil || isSubagentStepMap(m) {
		return "", false
	}
	t := strings.ToUpper(strField(m, "type"))
	idxKey := ""
	if idx, ok := parseExplicitStepIndex(m); ok {
		idxKey = fmt.Sprintf("i:%d", idx)
	} else if at := extractStepCreatedAt(m); at != "" {
		idxKey = "t:" + at
	}
	cid := extractResultCallID(m)
	if idxKey == "" && cid == "" {
		return "", false
	}
	return t + "\x00" + idxKey + "\x00" + cid, true
}

// RestoreTailReceipts rehydrates raw tool calls and tool results from tailSteps back into steps.
// When compactSourceBytes > 0 and an unresolvable positional conflict occurs while
// compactSourceBytes <= CacheDiagStreamFullMaxBytes, it returns nil so callers fall back to stream_full.
func RestoreTailReceipts(steps, tailSteps []StepRecord, compactSourceBytes int64) []StepRecord {
	out := append([]StepRecord(nil), steps...)
	if len(tailSteps) == 0 {
		return out
	}
	tailMaps := make([]map[string]any, len(tailSteps))
	originals := make(map[string][]int)
	for i, rec := range tailSteps {
		m := parseStepMap(rec)
		tailMaps[i] = m
		if k, ok := restoreReceiptKey(m); ok {
			originals[k] = append(originals[k], i)
		}
	}

	matched := make(map[int]int) // tail index -> out index
	claimed := make(map[int]bool)
	// Only compact transcripts need earlier steps for positional matching.
	stepMaps := make([]map[string]any, len(out))
	for i := len(out) - 1; i >= 0 && (compactSourceBytes > 0 || len(originals) > 0); i-- {
		m := parseStepMap(out[i])
		stepMaps[i] = m
		k, ok := restoreReceiptKey(m)
		if !ok {
			continue
		}
		cands := originals[k]
		if len(cands) == 0 {
			continue
		}
		tIdx := cands[len(cands)-1]
		if len(cands) == 1 {
			delete(originals, k)
		} else {
			originals[k] = cands[:len(cands)-1]
		}
		matched[tIdx] = i
		claimed[i] = true
		rm := tailMaps[tIdx]
		if stepHasCalls(rm) {
			cp := make(map[string]any, len(m)+2)
			for fk, fv := range m {
				cp[fk] = fv
			}
			cp["tool_calls"] = rm["tool_calls"]
			if cwd, hasCwd := rm["cwd"]; hasCwd && cwd != nil {
				cp["cwd"] = cwd
			}
			if raw, err := json.Marshal(cp); err == nil {
				out[i] = StepRecord{Raw: raw, Evidence: out[i].Evidence, OversizedStub: out[i].OversizedStub}
				stepMaps[i] = cp
			}
		} else {
			rt := strings.ToUpper(strField(rm, "type"))
			if rt == "TOOL_RESULT" || rt == "GENERIC" {
				out[i] = tailSteps[tIdx]
				stepMaps[i] = rm
			}
		}
	}

	if compactSourceBytes <= 0 {
		return out
	}

	positionalLeft := make(map[int]int) // tailIdx -> anchor outIdx (-1 means unknown/conflict)
	remaining := 0
	anchor := -1
	for i, rm := range tailMaps {
		if rm == nil {
			remaining = 0
			continue
		}
		rt := strings.ToUpper(strField(rm, "type"))
		isSub := isSubagentStepMap(rm)
		if rt == "PLANNER_RESPONSE" && stepHasCalls(rm) && !isSub {
			calls, _ := rm["tool_calls"].([]any)
			remaining = len(calls)
			if pos, ok := matched[i]; ok {
				anchor = pos
			} else {
				anchor = -1
			}
		} else if remaining > 0 && (rt == "TOOL_RESULT" || rt == "GENERIC") && !isSub {
			remaining--
			if pos, ok := matched[i]; ok {
				anchor = pos
			} else if extractResultCallID(rm) == "" {
				positionalLeft[i] = anchor
			}
		} else {
			remaining = 0
			if rt == "TOOL_RESULT" && extractResultCallID(rm) == "" {
				positionalLeft[i] = -1
			}
		}
	}

	missing := make(map[int][]StepRecord)
	missingTailIdx := make(map[int][]int)
	before := len(out)
	for i := len(tailSteps) - 1; i >= 0; i-- {
		if pos, ok := matched[i]; ok {
			before = pos
			continue
		}
		rm := tailMaps[i]
		if rm == nil || isSubagentStepMap(rm) {
			continue
		}
		_, isPos := positionalLeft[i]
		hasID := extractResultCallID(rm) != ""
		hasCalls := stepHasCalls(rm)
		if !hasCalls && !hasID && !isPos {
			continue
		}
		var prior map[string]any
		if before > 0 {
			prior = stepMaps[before-1]
		}
		if isPos {
			left := positionalLeft[i]
			rawIdx, hasRawIdx := parseExplicitStepIndex(rm)
			priorIdx, hasPriorIdx := parseExplicitStepIndex(prior)
			rawTs, hasRawTs := parseStepCreatedAtMs(rm)
			priorTs, hasPriorTs := parseStepCreatedAtMs(prior)
			sameStep := hasRawIdx && hasPriorIdx && rawIdx == priorIdx && hasRawTs && hasPriorTs && rawTs == priorTs
			if prior != nil &&
				left == before-2 &&
				strings.EqualFold(strField(prior, "type"), strField(rm, "type")) &&
				!isSubagentStepMap(prior) &&
				!claimed[before-1] &&
				(sameStep || (extractResultCallID(prior) == "" && (!hasPriorIdx || !hasRawIdx))) {
				before--
				out[before] = tailSteps[i]
				stepMaps[before] = rm
				continue
			}
			if left != before-1 {
				if compactSourceBytes <= CacheDiagStreamFullMaxBytes {
					return nil
				}
				continue
			}
		}

		_, hasRawIdx := parseExplicitStepIndex(rm)
		_, hasPriorIdx := parseExplicitStepIndex(prior)
		if hasCalls && prior != nil &&
			strings.EqualFold(strField(prior, "type"), strField(rm, "type")) &&
			!claimed[before-1] &&
			!isSubagentStepMap(prior) &&
			(!hasRawIdx || !hasPriorIdx) {
			adjacent := false
			if i+1 < len(tailSteps) {
				if pos, ok := matched[i+1]; ok && pos == before {
					adjacent = true
				} else if arr := missingTailIdx[before]; len(arr) > 0 && arr[len(arr)-1] == i+1 {
					adjacent = true
				}
			}
			rawTs, hasRawTs := parseStepCreatedAtMs(rm)
			priorTs, hasPriorTs := parseStepCreatedAtMs(prior)
			sameTime := hasRawTs && hasPriorTs && rawTs == priorTs
			paired := false
			if adjacent {
				if nextID := extractResultCallID(tailMaps[i+1]); nextID != "" && stepOwnsCallID(rm, nextID) {
					if !stepHasCalls(prior) || (stepOwnsCallID(prior, nextID) && (!hasRawTs || !hasPriorTs)) {
						paired = true
					}
				}
			}
			if sameTime || paired {
				before--
				out[before] = tailSteps[i]
				stepMaps[before] = rm
				continue
			}
		}
		missing[before] = append(missing[before], tailSteps[i])
		missingTailIdx[before] = append(missingTailIdx[before], i)
	}

	if len(missing) == 0 {
		return out
	}
	restored := make([]StepRecord, 0, len(out)+len(tailSteps))
	for i := 0; i <= len(out); i++ {
		if arr := missing[i]; len(arr) > 0 {
			for j := len(arr) - 1; j >= 0; j-- {
				restored = append(restored, arr[j])
			}
		}
		if i < len(out) {
			restored = append(restored, out[i])
		}
	}
	return restored
}

func readJSONLRecordsStream(path pathutil.Abs, compactOversized bool) (records []StepRecord, dropped int, err error) {
	f, err := os.Open(string(path))
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64*1024)
	var lineBuf bytes.Buffer
	oversized := false
	flush := func() {
		if oversized {
			stubRaw := json.RawMessage(`{"type":"GENERIC","_oversizedStub":true}`)
			records = append(records, StepRecord{Raw: stubRaw, OversizedStub: true})
			oversized = false
			lineBuf.Reset()
			return
		}
		trimmed := bytes.TrimSpace(lineBuf.Bytes())
		lineBuf.Reset()
		if len(trimmed) == 0 {
			return
		}
		if trimmed[0] != '{' || !json.Valid(trimmed) {
			dropped++
			return
		}
		cp := bytes.Clone(trimmed)
		if compactOversized {
			records = append(records, CompactOversizedStep(json.RawMessage(cp), compactOversizedDefaultChars))
		} else {
			records = append(records, StepRecord{Raw: json.RawMessage(cp)})
		}
	}
	for {
		frag, readErr := r.ReadSlice('\n')
		if len(frag) > 0 && !oversized {
			if lineBuf.Len()+len(frag) > CacheDiagMaxLineBytes {
				oversized = true
				lineBuf.Reset()
			} else {
				lineBuf.Write(frag)
			}
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		if readErr == nil {
			flush()
			continue
		}
		if errors.Is(readErr, io.EOF) {
			flush()
			break
		}
		return nil, 0, readErr
	}
	return records, dropped, nil
}

// LoadTranscriptStepsForCacheDiag loads transcript steps using the upstream tiered strategy:
// full (<=2 MiB), compact_full (sibling compact <=4 MiB + RestoreTailReceipts),
// stream_full (<=32 MiB streaming with CompactOversizedStep), or tail (>32 MiB).
func LoadTranscriptStepsForCacheDiag(transcriptPath, siblingCompact pathutil.Abs) (LoadedTranscript, error) {
	st, err := os.Stat(string(transcriptPath))
	if err != nil {
		return LoadedTranscript{}, err
	}
	if !st.Mode().IsRegular() {
		return LoadedTranscript{}, errors.New("transcript: not a regular file")
	}
	fileSize := st.Size()

	fullResult := func(mode string, recs []StepRecord, dropped int) LoadedTranscript {
		raw := make([]json.RawMessage, len(recs))
		for i, r := range recs {
			raw[i] = r.Raw
		}
		return LoadedTranscript{
			Path:          transcriptPath,
			Records:       recs,
			RawSteps:      raw,
			SourceModTime: st.ModTime(),
			Sampling: TranscriptSampling{
				Mode:          mode,
				SourceBytes:   fileSize,
				RetainedSteps: len(recs),
				DroppedSteps:  dropped,
			},
		}
	}

	if fileSize <= CacheDiagFullReadMaxBytes {
		recs, dropped, err := readJSONLRecordsStream(transcriptPath, false)
		if err != nil {
			return LoadedTranscript{}, err
		}
		return fullResult("full", recs, dropped), nil
	}

	tail, _ := readTailWithLimit(transcriptPath, CacheDiagTailBytes, CacheDiagTailBytes)
	tailRecs := stepRecords(tail.Steps)

	if siblingCompact != "" {
		if sst, err := os.Stat(string(siblingCompact)); err == nil && sst.Mode().IsRegular() && sst.Size() <= CacheDiagCompactSiblingMaxBytes {
			if compactRecs, dropped, err := readJSONLRecordsStream(siblingCompact, false); err == nil && len(compactRecs) > 0 {
				if stitched := stitchNewerTailSteps(compactRecs, tailRecs); stitched != nil {
					if restored := RestoreTailReceipts(stitched, tailRecs, fileSize); restored != nil {
						return fullResult("compact_full", restored, dropped), nil
					}
				}
			}
		}
	}

	if fileSize <= CacheDiagStreamFullMaxBytes {
		streamRecs, dropped, err := readJSONLRecordsStream(transcriptPath, true)
		if err == nil && (len(streamRecs) > 0 || len(tailRecs) == 0) {
			restored := RestoreTailReceipts(streamRecs, tailRecs, 0)
			return fullResult("stream_full", restored, dropped), nil
		}
	}

	return LoadedTranscript{
		Path:          transcriptPath,
		Records:       tailRecs,
		RawSteps:      tail.Steps,
		SourceModTime: st.ModTime(),
		Sampling: TranscriptSampling{
			Mode:          "tail",
			IsTailSampled: true,
			SourceBytes:   fileSize,
			RetainedSteps: len(tailRecs),
			DroppedSteps:  0,
		},
	}, nil
}
