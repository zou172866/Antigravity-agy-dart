package transcript

import (
	"agy-dart/internal/ignore"
	"agy-dart/internal/lazyre"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	defaultMaxActiveSkills    = 4
	defaultMaxHotCandidates   = 24
	defaultMaxProbeHotFiles   = 8
	defaultMaxProbeCandidates = 24
	maxHashProbeBytes         = 4 * 1024 * 1024
	maxInlinePerFileTokens    = 3500
	maxInlineHotFiles         = 3
	maxScanLineBytes          = 32 * 1024 * 1024
	approxBytesPerToken       = 4
)

type DiskStatus string

const (
	DiskStatusUnknown          DiskStatus = ""
	DiskStatusOK               DiskStatus = "OK"
	DiskStatusUnchanged        DiskStatus = "UNCHANGED"
	DiskStatusModifiedExternal DiskStatus = "MODIFIED_EXTERNALLY"
	DiskStatusOutsideWorkspace DiskStatus = "OUTSIDE_WORKSPACE"
)

type ActiveSkill struct {
	Path         string `json:"path"`
	AbsPath      string `json:"-"`
	LastReadStep int    `json:"lastReadStep"`
	ReadCount    int    `json:"readCount,omitempty"`
}

type HotFile struct {
	Path          string     `json:"path"`
	AbsPath       string     `json:"-"`
	Role          string     `json:"role"`
	EditCount     int        `json:"editCount,omitempty"`
	ReadCount     int        `json:"readCount,omitempty"`
	MentionCount  int        `json:"mentionCount,omitempty"`
	LastStep      int        `json:"lastStep"`
	LastStartLine int        `json:"lastStartLine,omitempty"`
	LastEndLine   int        `json:"lastEndLine,omitempty"`
	Score         float64    `json:"-"`
	DiskStatus    DiskStatus `json:"diskStatus,omitempty"`
	FileSize      int64      `json:"-"`
}

// LineRange formats LastStartLine-LastEndLine as "L10-L80" (or "" if no range was recorded).
func (h HotFile) LineRange() string {
	if h.LastStartLine <= 0 {
		return ""
	}
	if h.LastEndLine >= h.LastStartLine {
		return fmt.Sprintf("L%d-L%d", h.LastStartLine, h.LastEndLine)
	}
	return fmt.Sprintf("L%d", h.LastStartLine)
}

type SegmentScanOptions struct {
	WorkspaceRoot   string
	Cwd             string
	MaxActiveSkills int
	MaxHotFiles     int
}

type SegmentReport struct {
	ActiveSkills         []ActiveSkill
	HotFiles             []HotFile
	OpenTasks            []string
	OpenTasksOmitted     bool
	ActiveArtifact       string
	LatestCompactionStep int
	PrevCompactionStep   int
	HasCompaction        bool
	AlreadyLoadedAfterCP map[string]bool
}

type rawStepLine struct {
	StepIndex     json.RawMessage `json:"step_index"`
	StepIdx       json.RawMessage `json:"step_idx"`
	StepIndexC    json.RawMessage `json:"stepIndex"`
	StepIdxC      json.RawMessage `json:"stepIdx"`
	Type          string          `json:"type"`
	Role          string          `json:"role"`
	Status        string          `json:"status"`
	Source        string          `json:"source"`
	Content       json.RawMessage `json:"content"`
	Text          json.RawMessage `json:"text"`
	UserInput     json.RawMessage `json:"user_input"`
	UserInputC    json.RawMessage `json:"userInput"`
	ToolCalls     []rawToolCall   `json:"tool_calls"`
	ToolCallID    string          `json:"tool_call_id"`
	CallID        string          `json:"call_id"`
	ToolCallIDC   string          `json:"toolCallId"`
	IsError       bool            `json:"isError"`
	IsErrorS      bool            `json:"is_error"`
	Failed        bool            `json:"failed"`
	Success       *bool           `json:"success"`
	ExitCode      json.RawMessage `json:"exit_code"`
	ExitCodeC     json.RawMessage `json:"exitCode"`
	Compacted     bool            `json:"compacted"`
	IsCompact     bool            `json:"isCompaction"`
	IsCompactS    bool            `json:"is_compaction"`
	Subagent      bool            `json:"subagent"`
	IsSub         bool            `json:"is_subagent"`
	IsSubC        bool            `json:"isSubagent"`
	IsSide        bool            `json:"isSidechain"`
	SubID         string          `json:"subagent_id"`
	SubIDC        string          `json:"subagentId"`
	Agent         string          `json:"agent"`
	AgentName     string          `json:"agent_name"`
	AgentNameC    string          `json:"agentName"`
	IsSwarmWorker bool            `json:"isSwarmWorker"`
	IsSwarmWorkS  bool            `json:"is_swarm_worker"`
	SwarmWorker   bool            `json:"swarmWorker"`
	IsCtxWorker   bool            `json:"isContextWorker"`
	IsCtxWorkerS  bool            `json:"is_context_worker"`
	Swarm         json.RawMessage `json:"swarm"`
	SwarmRole     string          `json:"swarmRole"`
	SwarmRoleS    string          `json:"swarm_role"`
	Common        json.RawMessage `json:"common"`
	Metadata      json.RawMessage `json:"metadata"`
}

type rawToolCall struct {
	ID         string                     `json:"id"`
	ToolCallID string                     `json:"tool_call_id"`
	CallID     string                     `json:"call_id"`
	Name       string                     `json:"name"`
	Function   *rawToolFunction           `json:"function"`
	Args       map[string]json.RawMessage `json:"args"`
	Arguments  json.RawMessage            `json:"arguments"`
	Input      map[string]json.RawMessage `json:"input"`
}

type rawToolFunction struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolOpKind uint8

const (
	toolOpRead toolOpKind = iota + 1
	toolOpEdit
)

type parsedToolOp struct {
	kind        toolOpKind
	absPath     string
	normKey     string
	startLine   int
	endLine     int
	isFullRead  bool
	isFullWrite bool
}

type parsedToolCallGroup struct {
	callID           string
	ops              []*parsedToolOp
	openTasks        []string
	openTasksOmitted bool
	hasSteps         bool
	resolved         bool
	succeeded        bool
}

type parsedStep struct {
	stepIdx      int
	isCompaction bool
	isResult     bool
	resultCallID string
	resultFailed bool
	plannerFail  bool
	callGroups   []*parsedToolCallGroup
	mentions     []string
}

var (
	rePathMention = lazyre.New(`(?i)(?:[a-z]:[\\/]|[./~]|[\w.-]+[\\/])[\w./\\-]+\.[a-z0-9]{1,10}\b`)
	reNamedFile   = lazyre.New(`(?:^|[\s` + "`" + `"'(\[])((?:[\w.-]+[\\/])*(?:SKILL\.md|AGENTS\.md|GEMINI\.md|Makefile|Dockerfile|go\.mod|package\.json|Cargo\.toml|pyproject\.toml))(?:$|[\s` + "`" + `"'),;:!?\]])`)
	reRangeSuffix = lazyre.New(`^\d+(?:-\d+)?(?:,\d+(?:-\d+)?)*$`)
)

// ScanActiveSegment streams txPath once, prunes abandoned rewind branches,
// isolates tool activity to the just-compacted segment (prevCP, latestCP],
// tracks alreadyLoadedAfterCP, preserves decayed cross-segment user mentions,
// and ranks ActiveSkills and HotFiles independently.
func ScanActiveSegment(txPath pathutil.Abs, opts SegmentScanOptions) (SegmentReport, error) {
	if txPath == "" {
		return SegmentReport{}, errors.New("transcript: empty path")
	}
	f, err := os.Open(string(txPath))
	if err != nil {
		return SegmentReport{}, err
	}
	defer f.Close()

	maxSkills := opts.MaxActiveSkills
	if maxSkills <= 0 {
		maxSkills = defaultMaxActiveSkills
	}
	maxHot := opts.MaxHotFiles
	if maxHot <= 0 {
		maxHot = defaultMaxHotCandidates
	}

	wsRoot := cleanAbsDir(opts.WorkspaceRoot)
	cwdDir := cleanAbsDir(opts.Cwd)
	if cwdDir == "" {
		cwdDir = wsRoot
	}
	nativeInjectedKeys := buildNativeInjectedKeys(wsRoot, cwdDir)

	var branch []parsedStep
	lastStep := -1

	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		lineBytes, readErr := reader.ReadBytes('\n')
		if len(lineBytes) > 0 && len(lineBytes) <= maxScanLineBytes {
			trimmed := trimJSONLine(lineBytes)
			if len(trimmed) > 0 && trimmed[0] == '{' {
				var raw rawStepLine
				if json.Unmarshal(trimmed, &raw) == nil {
					if !raw.isContextWorker() {
						stepIdx, hasIdx := raw.explicitStepIndex()
						if hasIdx {
							if stepIdx <= lastStep {
								branch = pruneBranchFrom(branch, stepIdx)
							}
							lastStep = stepIdx
						} else {
							lastStep++
							stepIdx = lastStep
						}
						branch = append(branch, buildParsedStep(&raw, stepIdx, wsRoot, cwdDir))
					}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return SegmentReport{}, readErr
		}
	}

	resolveToolOutcomes(branch)

	// Locate primary compaction boundaries on the surviving active branch.
	// Coalesce consecutive compaction markers with no intervening tool calls (e.g. a
	// /compact USER_INPUT immediately followed by its CHECKPOINT step) into one episode.
	var cpPositions []int
	for i, st := range branch {
		if !st.isCompaction {
			continue
		}
		if len(cpPositions) > 0 {
			prev := cpPositions[len(cpPositions)-1]
			hasWorkBetween := false
			for k := prev + 1; k < i; k++ {
				if len(branch[k].callGroups) > 0 {
					hasWorkBetween = true
					break
				}
			}
			if !hasWorkBetween {
				cpPositions[len(cpPositions)-1] = i
				continue
			}
		}
		cpPositions = append(cpPositions, i)
	}

	report := SegmentReport{
		AlreadyLoadedAfterCP: make(map[string]bool),
	}

	segStart := 0
	segEnd := len(branch)
	if len(cpPositions) > 0 {
		latestPos := cpPositions[len(cpPositions)-1]
		report.HasCompaction = true
		report.LatestCompactionStep = branch[latestPos].stepIdx
		segEnd = latestPos + 1
		if len(cpPositions) >= 2 {
			prevPos := cpPositions[len(cpPositions)-2]
			report.PrevCompactionStep = branch[prevPos].stepIdx
			segStart = prevPos + 1
		}
	}

	// Build segment index for each position (0 = current segment, 1 = one compaction ago, ...).
	// Used for cross-segment user-mention weight decay.
	cpCountBefore := make([]int, len(branch))
	if len(cpPositions) > 0 {
		seenCPs := 0
		for i := range branch {
			cpCountBefore[i] = seenCPs
			if branch[i].isCompaction {
				seenCPs++
			}
		}
	}
	latestSegNum := 0
	if len(cpPositions) > 0 {
		latestSegNum = len(cpPositions) - 1
	}

	// Track files already reloaded in full after latestCP.
	if report.HasCompaction {
		for i := segEnd; i < len(branch); i++ {
			st := branch[i]
			if st.plannerFail {
				continue
			}
			for _, grp := range st.callGroups {
				if grp.resolved && !grp.succeeded {
					continue
				}
				for _, op := range grp.ops {
					if op.normKey == "" {
						continue
					}
					if (op.kind == toolOpRead && op.isFullRead) || (op.kind == toolOpEdit && op.isFullWrite) {
						report.AlreadyLoadedAfterCP[op.normKey] = true
					}
				}
			}
		}
	}

	type skillAcc struct {
		displayPath string
		absPath     string
		lastStep    int
		readCount   int
	}
	type fileAcc struct {
		displayPath   string
		absPath       string
		editCount     int
		readCount     int
		mentionCount  int
		mentionWeight float64
		lastStep      int
		lastStartLine int
		lastEndLine   int
	}

	skillsMap := make(map[string]*skillAcc)
	filesMap := make(map[string]*fileAcc)
	var latestArtifactPath string
	latestArtifactStep := -1

	// Collect cross-segment user mentions with exponential decay per compaction age.
	for i := 0; i < segEnd; i++ {
		st := branch[i]
		if len(st.mentions) == 0 {
			continue
		}
		age := latestSegNum - cpCountBefore[i]
		if age < 0 {
			age = 0
		}
		weight := 3.0 * math.Pow(0.5, float64(age))
		if weight < 0.3 {
			weight = 0.3
		}
		for _, mPath := range st.mentions {
			absPath, displayPath, normKey := normalizeCandidatePath(mPath, wsRoot, cwdDir)
			if normKey == "" || shouldAlwaysSkipPath(absPath, displayPath, nativeInjectedKeys) {
				continue
			}
			if isActiveSkillPath(absPath, displayPath) {
				continue
			}
			acc := filesMap[normKey]
			if acc == nil {
				acc = &fileAcc{displayPath: displayPath, absPath: absPath}
				filesMap[normKey] = acc
			}
			acc.mentionCount++
			acc.mentionWeight += weight
			if st.stepIdx > acc.lastStep {
				acc.lastStep = st.stepIdx
			}
		}
	}

	// Collect tool reads, edits, and latest open tasks strictly within the active segment (prevCP, latestCP].
	segStepMin := -1
	segStepMax := -1
	var latestOpenTasks []string
	var latestOpenTasksOmitted bool
	for i := segStart; i < segEnd; i++ {
		st := branch[i]
		if segStepMin < 0 || st.stepIdx < segStepMin {
			segStepMin = st.stepIdx
		}
		if st.stepIdx > segStepMax {
			segStepMax = st.stepIdx
		}
		if st.plannerFail {
			continue
		}
		for _, grp := range st.callGroups {
			if grp.resolved && !grp.succeeded {
				continue
			}
			if grp.hasSteps {
				latestOpenTasks = grp.openTasks
				latestOpenTasksOmitted = grp.openTasksOmitted
			}
			for _, op := range grp.ops {
				absPath, displayPath, normKey := normalizeCandidatePath(op.absPath, wsRoot, cwdDir)
				if normKey == "" {
					continue
				}
				if isBuiltinSkillPath(absPath, displayPath) {
					continue
				}
				if isActiveSkillPath(absPath, displayPath) {
					if op.kind == toolOpRead {
						sa := skillsMap[normKey]
						if sa == nil {
							sa = &skillAcc{displayPath: displayPath, absPath: absPath}
							skillsMap[normKey] = sa
						}
						sa.readCount++
						if st.stepIdx >= sa.lastStep {
							sa.lastStep = st.stepIdx
						}
					}
					continue
				}
				if shouldAlwaysSkipPath(absPath, displayPath, nativeInjectedKeys) {
					continue
				}
				if isActiveArtifactPath(absPath, displayPath) && st.stepIdx >= latestArtifactStep {
					latestArtifactStep = st.stepIdx
					latestArtifactPath = absPath
				}
				acc := filesMap[normKey]
				if acc == nil {
					acc = &fileAcc{displayPath: displayPath, absPath: absPath}
					filesMap[normKey] = acc
				}
				switch op.kind {
				case toolOpEdit:
					acc.editCount++
				case toolOpRead:
					acc.readCount++
					if op.startLine > 0 {
						acc.lastStartLine = op.startLine
						acc.lastEndLine = op.endLine
					} else if op.isFullRead {
						acc.lastStartLine = 0
						acc.lastEndLine = 0
					}
				}
				if st.stepIdx >= acc.lastStep {
					acc.lastStep = st.stepIdx
				}
			}
		}
	}
	report.OpenTasks = latestOpenTasks
	report.OpenTasksOmitted = latestOpenTasksOmitted

	// Rank ActiveSkills independently by LastReadStep descending.
	activeSkills := make([]ActiveSkill, 0, len(skillsMap))
	for _, sa := range skillsMap {
		activeSkills = append(activeSkills, ActiveSkill{
			Path:         sa.displayPath,
			AbsPath:      sa.absPath,
			LastReadStep: sa.lastStep,
			ReadCount:    sa.readCount,
		})
	}
	sort.Slice(activeSkills, func(i, j int) bool {
		if activeSkills[i].LastReadStep != activeSkills[j].LastReadStep {
			return activeSkills[i].LastReadStep > activeSkills[j].LastReadStep
		}
		return activeSkills[i].Path < activeSkills[j].Path
	})
	if len(activeSkills) > maxSkills {
		activeSkills = activeSkills[:maxSkills]
	}
	report.ActiveSkills = activeSkills
	report.ActiveArtifact = latestArtifactPath

	// Rank HotFiles independently, skipping alreadyLoadedAfterCP and skills.
	stepSpan := float64(max(1, segStepMax-segStepMin))
	hotFiles := make([]HotFile, 0, len(filesMap))
	for normKey, acc := range filesMap {
		if report.AlreadyLoadedAfterCP[normKey] {
			continue
		}
		if _, isSkill := skillsMap[normKey]; isSkill {
			continue
		}
		score := min(25.0, float64(acc.editCount)*5.0)
		score += min(12.0, float64(acc.readCount)*1.5)
		if acc.readCount >= 2 {
			score += 1.0
		}
		mentionCap := 9.0
		if acc.editCount == 0 && acc.readCount == 0 {
			mentionCap = 4.5
		}
		score += min(mentionCap, acc.mentionWeight)
		if isPrecisionConfigFile(acc.displayPath) {
			score += 1.5
		}
		if segStepMin >= 0 && acc.lastStep >= segStepMin {
			score += 2.0 * (float64(acc.lastStep-segStepMin+1) / (stepSpan + 1.0))
		}
		role := "mentioned"
		if acc.editCount > 0 {
			role = "edited"
		} else if acc.readCount > 0 {
			role = "read"
		}
		hotFiles = append(hotFiles, HotFile{
			Path:          acc.displayPath,
			AbsPath:       acc.absPath,
			Role:          role,
			EditCount:     acc.editCount,
			ReadCount:     acc.readCount,
			MentionCount:  acc.mentionCount,
			LastStep:      acc.lastStep,
			LastStartLine: acc.lastStartLine,
			LastEndLine:   acc.lastEndLine,
			Score:         score,
		})
	}
	sort.Slice(hotFiles, func(i, j int) bool {
		if math.Abs(hotFiles[i].Score-hotFiles[j].Score) > 1e-6 {
			return hotFiles[i].Score > hotFiles[j].Score
		}
		if hotFiles[i].LastStep != hotFiles[j].LastStep {
			return hotFiles[i].LastStep > hotFiles[j].LastStep
		}
		return hotFiles[i].Path < hotFiles[j].Path
	})
	if len(hotFiles) > maxHot {
		hotFiles = hotFiles[:maxHot]
	}
	report.HotFiles = hotFiles

	return report, nil
}

// ProbeActiveSkillsOnDisk drops active skills whose files no longer exist on disk
// (such as removed worktrees) and normalizes paths relative to workspaceRoot when inside it.
func ProbeActiveSkillsOnDisk(skills []ActiveSkill, workspaceRoot string) []ActiveSkill {
	if len(skills) == 0 {
		return nil
	}
	wsAbs := resolveAbsOrEmpty(workspaceRoot)
	out := make([]ActiveSkill, 0, len(skills))
	for _, sk := range skills {
		p := sk.AbsPath
		if p == "" {
			if filepath.IsAbs(sk.Path) {
				p = sk.Path
			} else if workspaceRoot != "" {
				p = filepath.Join(workspaceRoot, sk.Path)
			} else {
				p = sk.Path
			}
		}
		info, err := os.Stat(p)
		if err != nil || info.IsDir() || info.Size() == 0 {
			continue
		}
		if wsAbs != "" {
			if abs, err := pathutil.Resolve("", p); err == nil && pathutil.Contains(wsAbs, abs) {
				if rel, err := filepath.Rel(string(wsAbs), string(abs)); err == nil && !strings.HasPrefix(rel, "..") {
					sk.Path = filepath.ToSlash(rel)
				}
			}
		}
		sk.AbsPath = p
		out = append(out, sk)
	}
	return out
}

// ProbeHotFilesOnDisk checks candidates on disk, pruning deleted/missing, empty, or binary files.
// It inspects up to 24 ranked candidates until it collects up to 8 existing files (capping SHA-256
// hashing to 8 existing in-workspace files <= 4 MiB).
// Files outside workspaceRoot are marked OUTSIDE_WORKSPACE and never hashed or inlined.
func ProbeHotFilesOnDisk(files []HotFile, workspaceRoot string, snapshotHashes map[string]string) []HotFile {
	if len(files) == 0 {
		return nil
	}
	candLimit := min(defaultMaxProbeCandidates, len(files))
	wsAbs := resolveAbsOrEmpty(workspaceRoot)
	var wsReal pathutil.Abs
	if wsAbs != "" {
		if r, err := pathutil.Real(wsAbs); err == nil {
			wsReal = r
		}
	}

	out := make([]HotFile, 0, defaultMaxProbeHotFiles)
	for i := 0; i < candLimit && len(out) < defaultMaxProbeHotFiles; i++ {
		hf := files[i]
		p := hf.AbsPath
		if p == "" {
			if filepath.IsAbs(hf.Path) {
				p = hf.Path
			} else if workspaceRoot != "" {
				p = filepath.Join(workspaceRoot, hf.Path)
			} else {
				p = hf.Path
			}
		}
		if isSensitiveRehydratePath(p) || isSensitiveRehydratePath(hf.Path) {
			continue
		}
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		hf.FileSize = info.Size()
		hf.AbsPath = p

		abs, absErr := pathutil.Resolve("", p)
		insideWS := true
		var realPath string
		if absErr == nil {
			if rp, rErr := pathutil.Real(abs); rErr == nil {
				realPath = string(rp)
				if isSensitiveRehydratePath(realPath) {
					continue
				}
			}
		}
		if wsAbs != "" {
			insideWS = absErr == nil && pathutil.Contains(wsAbs, abs)
			if insideWS && wsReal != "" && realPath != "" {
				insideWS = pathutil.Contains(wsReal, pathutil.Abs(realPath))
			}
		}
		if !insideWS {
			hf.DiskStatus = DiskStatusOutsideWorkspace
			out = append(out, hf)
			continue
		}
		if wsAbs != "" && absErr == nil {
			if rel, rErr := filepath.Rel(string(wsAbs), string(abs)); rErr == nil && !strings.HasPrefix(rel, "..") {
				hf.Path = filepath.ToSlash(rel)
			}
		}

		f, err := os.Open(p)
		if err != nil {
			continue
		}
		var head [512]byte
		n, _ := f.Read(head[:])
		if n > 0 && ignore.LikelyBinary(head[:n]) {
			_ = f.Close()
			continue
		}

		// Snapshot hashes are captured only on reads; after the agent edits a file,
		// comparing against a pre-edit read snapshot would falsely flag its own edit
		// as MODIFIED_EXTERNALLY. Only compare read-only files (EditCount == 0).
		baseline, hasBaseline := lookupSnapshotHash(snapshotHashes, p, hf.Path)
		if hf.EditCount == 0 && hasBaseline && info.Size() <= maxHashProbeBytes {
			h := sha256.New()
			_, _ = h.Write(head[:n])
			_, copyErr := io.Copy(h, io.LimitReader(f, maxHashProbeBytes-int64(n)))
			_ = f.Close()
			if copyErr != nil {
				hf.DiskStatus = DiskStatusOK
			} else if strings.EqualFold(hex.EncodeToString(h.Sum(nil)), baseline) {
				hf.DiskStatus = DiskStatusUnchanged
			} else {
				hf.DiskStatus = DiskStatusModifiedExternal
			}
		} else {
			_ = f.Close()
			hf.DiskStatus = DiskStatusOK
		}
		out = append(out, hf)
	}
	return out
}

// BuildInlineRehydration renders opt-in bounded inline file snapshots for
// up to 1 active .md artifact plus up to 3 top in-workspace non-sensitive hot files.
// Per-file cap is <= 3500 est. tokens; total output cap is <= maxTokens est. tokens.
func BuildInlineRehydration(files []HotFile, artifactPath string, maxTokens int) string {
	if maxTokens <= 0 {
		return ""
	}
	totalBudgetBytes := maxTokens * approxBytesPerToken
	perFileBudgetBytes := min(maxInlinePerFileTokens*approxBytesPerToken, totalBudgetBytes)

	type inlineTarget struct {
		absPath     string
		displayPath string
		status      string
	}
	var targets []inlineTarget
	seen := make(map[string]bool)

	if artifactPath != "" && strings.EqualFold(filepath.Ext(artifactPath), ".md") && !isSensitiveRehydratePath(artifactPath) {
		if info, err := os.Stat(artifactPath); err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= maxHashProbeBytes {
			k := canonicalPathKey(artifactPath)
			seen[k] = true
			targets = append(targets, inlineTarget{
				absPath:     artifactPath,
				displayPath: filepath.ToSlash(artifactPath),
				status:      "artifact",
			})
		}
	}

	addedHot := 0
	for _, hf := range files {
		if addedHot >= maxInlineHotFiles {
			break
		}
		if hf.DiskStatus == DiskStatusOutsideWorkspace {
			continue
		}
		p := hf.AbsPath
		if p == "" {
			p = hf.Path
		}
		if p == "" || isSensitiveRehydratePath(p) || isSensitiveRehydratePath(hf.Path) {
			continue
		}
		k := canonicalPathKey(p)
		if seen[k] {
			continue
		}
		seen[k] = true
		st := string(hf.DiskStatus)
		if st == "" {
			st = string(DiskStatusOK)
		}
		targets = append(targets, inlineTarget{
			absPath:     p,
			displayPath: hf.Path,
			status:      st,
		})
		addedHot++
	}

	if len(targets) == 0 {
		return ""
	}

	const inlineRedactReadMargin = 16 * 1024
	var sb strings.Builder
	remaining := totalBudgetBytes
	for _, tgt := range targets {
		if remaining < 128 {
			break
		}
		// Read well past perFileBudgetBytes so multi-hundred-byte secrets or PEM headers
		// spanning the display cap are seen intact by security.Redact before truncation.
		readLimit := min(max(perFileBudgetBytes+inlineRedactReadMargin, perFileBudgetBytes*2), maxHashProbeBytes)
		data, err := readFileBounded(tgt.absPath, readLimit)
		if err != nil || len(data) == 0 || ignore.LikelyBinary(data[:min(512, len(data))]) {
			continue
		}
		content, _ := security.Redact(string(data))
		tag := chooseSafeTag(content, "rehydrated_file")
		openTag := fmt.Sprintf("<%s path=%q status=%q>\n", tag, tgt.displayPath, tgt.status)
		closeTag := fmt.Sprintf("\n</%s>\n", tag)
		overhead := len(openTag) + len(closeTag)
		if remaining <= overhead+32 {
			break
		}
		bodyCap := min(perFileBudgetBytes, remaining-overhead)
		truncated := false
		if len(content) > bodyCap {
			const suffix = "\n... [truncated]"
			if bodyCap > len(suffix)+16 {
				content = utf8cap.Truncate(content, bodyCap-len(suffix)) + suffix
			} else {
				content = utf8cap.Truncate(content, bodyCap)
			}
			truncated = true
		}
		_ = truncated
		block := openTag + content + closeTag
		if len(block) > remaining {
			continue
		}
		sb.WriteString(block)
		remaining -= len(block)
	}
	return strings.TrimRight(sb.String(), "\n")
}

func chooseSafeTag(content, base string) string {
	lower := strings.ToLower(content)
	tag := base
	for i := 1; i <= 100; i++ {
		if !strings.Contains(lower, "</"+strings.ToLower(tag)+">") {
			return tag
		}
		tag = fmt.Sprintf("%s_%d", base, i)
	}
	return base + "_safe"
}

func readFileBounded(p string, limit int) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(limit)))
}

func trimJSONLine(b []byte) []byte {
	s := strings.TrimSpace(string(b))
	return []byte(s)
}

func (r *rawStepLine) isSubagent() bool {
	if r.Subagent || r.IsSub || r.IsSubC || r.IsSide || r.SubID != "" || r.SubIDC != "" {
		return true
	}
	src := strings.ToUpper(strings.TrimSpace(r.Source))
	role := strings.ToLower(strings.TrimSpace(r.Role))
	if src == "SUBAGENT" || src == "SUB_AGENT" || role == "subagent" || role == "sub_agent" {
		return true
	}
	planner := normalizeStepType(r.Type) == "PLANNER_RESPONSE"
	for _, nm := range []string{r.AgentName, r.Agent} {
		n := strings.ToLower(strings.TrimSpace(nm))
		if n != "" && n != "primary" && n != "main" && n != "antigravity" && n != "default" && !(planner && n == "orchestrator") {
			return true
		}
	}
	return false
}

func (r *rawStepLine) isContextWorker() bool {
	if r.isSubagent() {
		return true
	}
	if r.IsSwarmWorker || r.IsSwarmWorkS || r.SwarmWorker || r.IsCtxWorker || r.IsCtxWorkerS {
		return true
	}
	for _, val := range []string{r.SwarmRole, r.SwarmRoleS, r.Role, r.AgentNameC} {
		if val != "" && reSwarmWorkerRole.MatchString(val) {
			return true
		}
	}
	if len(r.Swarm) > 0 {
		var swarm map[string]any
		if json.Unmarshal(r.Swarm, &swarm) == nil && hasSwarmWorkerMarker(map[string]any{"swarm": swarm}) {
			return true
		}
	}
	for _, raw := range []json.RawMessage{r.Common, r.Metadata} {
		if len(raw) == 0 {
			continue
		}
		var bag map[string]any
		if json.Unmarshal(raw, &bag) == nil && hasSwarmWorkerMarker(bag) {
			return true
		}
	}
	return false
}

func (r *rawStepLine) explicitStepIndex() (int, bool) {
	for _, raw := range []json.RawMessage{r.StepIndex, r.StepIndexC, r.StepIdx, r.StepIdxC} {
		if len(raw) == 0 {
			continue
		}
		var v any
		if json.Unmarshal(raw, &v) == nil {
			if n, ok := toNonNegInt(v); ok {
				return n, true
			}
		}
	}
	return 0, false
}

func (r *rawStepLine) extractContentText() string {
	for _, raw := range []json.RawMessage{r.Content, r.UserInput, r.Text} {
		if len(raw) == 0 {
			continue
		}
		var v any
		if json.Unmarshal(raw, &v) == nil {
			if s := extractStepText(v); strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	if len(r.UserInputC) > 0 {
		var ui map[string]any
		if json.Unmarshal(r.UserInputC, &ui) == nil && ui != nil {
			topText := strings.TrimSpace(extractStepText(ui["text"]))
			itemsText := strings.TrimSpace(extractStepText(ui["items"]))
			if merged := MergeUserInputText(topText, itemsText); merged != "" {
				return merged
			}
		}
	}
	return ""
}

func (r *rawStepLine) isCompactionBoundary() bool {
	typeUpper := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(r.Type)), "CORTEX_STEP_TYPE_")
	roleLower := strings.ToLower(strings.TrimSpace(r.Role))

	if typeUpper == "USER_INPUT" || roleLower == "user" {
		txt := r.extractContentText()
		return IsSlashCompactText(txt)
	}

	txt := ""
	if len(r.Content) > 0 || len(r.Text) > 0 {
		txt = r.extractContentText()
		trimmed := strings.TrimSpace(txt)
		if strings.HasPrefix(trimmed, "# Browser Session Checkpoint") ||
			strings.Contains(trimmed, "\n# Browser Session Checkpoint") {
			return false
		}
	}

	if reExplicitCompact.MatchString(r.Type) {
		return true
	}
	if r.Compacted || r.IsCompact || r.IsCompactS {
		return true
	}
	if len(r.Metadata) > 0 {
		var meta map[string]any
		if json.Unmarshal(r.Metadata, &meta) == nil && meta != nil {
			for _, k := range []string{"compacted", "isCompaction", "is_compaction"} {
				if b, _ := meta[k].(bool); b {
					return true
				}
			}
		}
	}
	if strings.EqualFold(typeUpper, "SYSTEM_MESSAGE") && txt != "" && reCompactionSystem.MatchString(txt) {
		return true
	}
	return false
}

func (r *rawStepLine) isFailedStatus() bool {
	if r.IsError || r.IsErrorS || r.Failed {
		return true
	}
	if r.Success != nil && !*r.Success {
		return true
	}
	for _, raw := range []json.RawMessage{r.ExitCode, r.ExitCodeC} {
		if len(raw) == 0 {
			continue
		}
		var v any
		if json.Unmarshal(raw, &v) == nil {
			if code, ok := toNonNegInt(v); ok && code != 0 {
				return true
			}
		}
	}
	return failedStatus(r.Status)
}

func failedStatus(status string) bool {
	st := strings.ToUpper(strings.TrimSpace(status))
	return st != "" && st != "DONE" && st != "COMPLETED" && st != "SUCCESS" && st != "OK"
}

func buildParsedStep(r *rawStepLine, stepIdx int, wsRoot, cwdDir string) parsedStep {
	typeUpper := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(r.Type)), "CORTEX_STEP_TYPE_")
	roleLower := strings.ToLower(strings.TrimSpace(r.Role))

	ps := parsedStep{
		stepIdx:      stepIdx,
		isCompaction: r.isCompactionBoundary(),
	}

	if typeUpper == "USER_INPUT" || roleLower == "user" {
		txt := UnwrapUserRequestText(r.extractContentText())
		if txt != "" && !IsSlashCompactText(txt) {
			ps.mentions = extractMentionedPaths(txt)
		}
		return ps
	}

	if typeUpper == "TOOL_RESULT" || typeUpper == "GENERIC" {
		ps.isResult = true
		ps.resultCallID = firstNonEmptyStr(strings.TrimSpace(r.ToolCallID), strings.TrimSpace(r.CallID), strings.TrimSpace(r.ToolCallIDC))
		ps.resultFailed = r.isFailedStatus()
		return ps
	}

	if len(r.ToolCalls) > 0 {
		ps.plannerFail = r.isFailedStatus()
		for _, tc := range r.ToolCalls {
			grp := extractToolCallGroup(tc, wsRoot, cwdDir)
			ps.callGroups = append(ps.callGroups, grp)
		}
	}
	return ps
}

func pruneBranchFrom(branch []parsedStep, stepIdx int) []parsedStep {
	cut := len(branch)
	for cut > 0 && branch[cut-1].stepIdx >= stepIdx {
		cut--
	}
	return branch[:cut]
}

// PendingCalls pairs receipts within one compaction episode. Calls without
// IDs occupy FIFO positions even when the consumer ignores that tool.
type PendingCalls[T any] struct {
	byID map[string]T
	fifo []T
}

func (q *PendingCalls[T]) add(id string, v T) {
	if id == "" {
		q.fifo = append(q.fifo, v)
		return
	}
	if q.byID == nil {
		q.byID = make(map[string]T)
	}
	q.byID[id] = v
}

func (q *PendingCalls[T]) take(id string) (v T, ok bool) {
	if id != "" {
		v, ok = q.byID[id]
		delete(q.byID, id)
	} else if len(q.fifo) > 0 {
		v, ok = q.fifo[0], true
		q.fifo = q.fifo[1:]
	}
	return
}

func (q *PendingCalls[T]) Track(call map[string]any, v T) {
	q.add(extractToolCallID(call), v)
}

// Rejected consumes one result, returning true only for a matched failure.
func (q *PendingCalls[T]) Rejected(result map[string]any) (T, bool) {
	v, ok := q.take(extractResultCallID(result))
	return v, ok && (isFailedStepMap(result) || failedStatus(strField(result, "status")))
}

func resolveToolOutcomes(branch []parsedStep) {
	var pending PendingCalls[*parsedToolCallGroup]
	for i := range branch {
		st := &branch[i]
		if st.isCompaction {
			pending = PendingCalls[*parsedToolCallGroup]{}
			continue
		}
		for _, grp := range st.callGroups {
			pending.add(grp.callID, grp)
		}
		if st.isResult {
			if grp, ok := pending.take(st.resultCallID); ok {
				grp.resolved = true
				grp.succeeded = !st.resultFailed
			}
		}
	}
}

func extractToolCallGroup(tc rawToolCall, wsRoot, cwdDir string) *parsedToolCallGroup {
	callID := firstNonEmptyStr(strings.TrimSpace(tc.ID), strings.TrimSpace(tc.ToolCallID), strings.TrimSpace(tc.CallID))
	grp := &parsedToolCallGroup{callID: callID}

	name := strings.TrimSpace(tc.Name)
	if name == "" && tc.Function != nil {
		name = strings.TrimSpace(tc.Function.Name)
	}
	if name == "" {
		return grp
	}
	args := decodeToolCallArgs(tc)
	if args == nil {
		return grp
	}

	normName := normalizeToolName(name)
	if normName == "update_steps" {
		grp.hasSteps = true
		for _, item := range unpackSliceArg(args["steps"]) {
			sm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			status := strings.ToLower(strings.TrimSpace(firstAnyStr(sm, "status")))
			title := strings.TrimSpace(firstAnyStr(sm, "title"))
			if title != "" && (status == "in_progress" || status == "pending") {
				if len(grp.openTasks) >= 4 {
					grp.openTasksOmitted = true
					break
				}
				grp.openTasks = append(grp.openTasks, title)
			}
		}
		return grp
	}

	grp.ops = extractOpsFromDecodedCall(normName, args, wsRoot, cwdDir)
	return grp
}

func extractOpsFromDecodedCall(normName string, args map[string]any, wsRoot, cwdDir string) []*parsedToolOp {
	if normName == "call_mcp_tool" {
		srv := unpackStringArg(args["ServerName"])
		tname := unpackStringArg(args["ToolName"])
		if (srv == "agy-dart_fast" || srv == "agy-dart" || srv == "agy-dart_unified" || srv == "agy-dart_agy-dart") && tname != "" {
			normName = normalizeToolName(tname)
			if inner := unpackMapArg(args["Arguments"]); inner != nil {
				args = inner
			}
		}
	}

	baseCwd := firstNonEmptyStr(unpackStringArg(args["cwd"]), cwdDir, wsRoot)

	var ops []*parsedToolOp
	addOp := func(kind toolOpKind, rawPath string, startLine, endLine int, isFullRead, isFullWrite bool) {
		p := cleanRawArgPath(rawPath)
		if p == "" {
			return
		}
		abs := resolveWithBase(p, baseCwd)
		ops = append(ops, &parsedToolOp{
			kind:        kind,
			absPath:     abs,
			normKey:     canonicalPathKey(abs),
			startLine:   startLine,
			endLine:     endLine,
			isFullRead:  isFullRead,
			isFullWrite: isFullWrite,
		})
	}

	switch normName {
	case "read_file", "view_file", "read":
		rawPath := firstArgStr(args, "Path", "AbsolutePath", "path", "filePath", "absolutePath", "file_path")
		if rawPath == "" {
			return nil
		}
		startLine, hasStart := firstArgInt(args, "StartLine", "startLine", "offset")
		endLine, hasEnd := firstArgInt(args, "EndLine", "endLine")
		limitVal, hasLimit := firstArgInt(args, "limit")
		if !hasEnd && hasLimit && limitVal > 0 {
			baseStart := startLine
			if baseStart <= 0 {
				baseStart = 1
			}
			endLine = baseStart + limitVal - 1
			hasEnd = true
		}
		_, hasByteOffset := firstArgInt(args, "ByteOffset", "byteOffset")
		isFull := !hasStart && !hasEnd && !hasLimit && !hasByteOffset
		addOp(toolOpRead, rawPath, startLine, endLine, isFull, false)

	case "read_slices":
		for _, item := range unpackSliceArg(args["lineRanges"]) {
			s, ok := item.(string)
			if !ok {
				continue
			}
			fp, st, en := splitLineRangeSpec(s)
			if fp != "" {
				addOp(toolOpRead, fp, st, en, false, false)
			}
		}
		for _, item := range unpackSliceArg(args["outlines"]) {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				addOp(toolOpRead, s, 0, 0, false, false)
			}
		}
		for _, item := range unpackSliceArg(args["slices"]) {
			sm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			fp := firstAnyStr(sm, "path", "Path")
			if fp == "" {
				continue
			}
			st, en := extractSlicePairBounds(sm["ranges"])
			addOp(toolOpRead, fp, st, en, false, false)
		}

	case "edit_file", "replace_file_content", "multi_replace_file_content", "edit", "str_replace_editor":
		rawPath := firstArgStr(args, "Path", "path", "TargetFile", "target_file", "file_path", "filePath", "AbsolutePath")
		if rawPath != "" {
			addOp(toolOpEdit, rawPath, 0, 0, false, false)
		}

	case "write_file", "write_to_file", "write":
		rawPath := firstArgStr(args, "Path", "path", "TargetFile", "target_file", "file_path", "filePath", "AbsolutePath")
		if rawPath != "" {
			isAppend := firstArgBool(args, "Append", "append")
			addOp(toolOpEdit, rawPath, 0, 0, false, !isAppend)
		}

	case "apply_edits":
		if firstArgBool(args, "dryRun", "dry_run") {
			return nil
		}
		for _, item := range unpackSliceArg(args["edits"]) {
			em, ok := item.(map[string]any)
			if !ok {
				continue
			}
			fp := firstAnyStr(em, "path", "Path")
			if fp == "" {
				continue
			}
			createStr, _ := em["create"].(string)
			hunks, _ := em["hunks"].([]any)
			isFullWrite := createStr != "" && len(hunks) == 0
			addOp(toolOpEdit, fp, 0, 0, false, isFullWrite)
		}
	}

	return ops
}

func normalizeToolName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	if idx := strings.LastIndex(s, ":"); idx >= 0 {
		s = s[idx+1:]
	}
	for _, pref := range []string{
		"mcp_agy-dart_fast_",
		"mcp__agy-dart_fast__",
		"mcp_agy-dart_unified_",
		"mcp__agy-dart_unified__",
		"mcp_agy-dart_agy-dart_",
		"mcp__agy-dart_agy-dart__",
		"mcp_agy-dart_",
		"mcp__agy-dart__",
		"agy-dart_fast_",
		"agy-dart_unified_",
		"agy-dart_",
	} {
		if strings.HasPrefix(s, pref) {
			return strings.TrimPrefix(s, pref)
		}
	}
	return s
}

func decodeToolCallArgs(tc rawToolCall) map[string]any {
	fields := tc.Args
	if len(fields) == 0 {
		fields = tc.Input
	}
	if len(fields) > 0 {
		out := make(map[string]any, len(fields))
		for k, v := range fields {
			out[k] = unpackRawArg(v)
		}
		return out
	}
	rawArgs := tc.Arguments
	if len(rawArgs) == 0 && tc.Function != nil {
		rawArgs = tc.Function.Arguments
	}
	if len(rawArgs) == 0 {
		return nil
	}
	unpacked := unpackRawArg(rawArgs)
	if m, ok := unpacked.(map[string]any); ok {
		for k, v := range m {
			m[k] = unpackAnyArg(v)
		}
		return m
	}
	return nil
}

func unpackRawArg(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	return unpackAnyArg(v)
}

func unpackAnyArg(v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 {
		return s
	}
	first, last := trimmed[0], trimmed[len(trimmed)-1]
	looksJSON := (first == '"' && last == '"') ||
		(first == '[' && last == ']') ||
		(first == '{' && last == '}') ||
		trimmed == "true" || trimmed == "false"
	if !looksJSON {
		if _, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			looksJSON = true
		}
	}
	if !looksJSON {
		return s
	}
	var inner any
	if err := json.Unmarshal([]byte(trimmed), &inner); err == nil && inner != nil {
		return inner
	}
	return s
}

func unpackStringArg(v any) string {
	v = unpackAnyArg(v)
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func unpackMapArg(v any) map[string]any {
	v = unpackAnyArg(v)
	m, _ := v.(map[string]any)
	if m != nil {
		for k, val := range m {
			m[k] = unpackAnyArg(val)
		}
	}
	return m
}

func unpackSliceArg(v any) []any {
	v = unpackAnyArg(v)
	sl, _ := v.([]any)
	return sl
}

func firstArgStr(args map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := unpackStringArg(args[k]); s != "" {
			return s
		}
	}
	return ""
}

func firstAnyStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func firstArgInt(args map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		v, ok := args[k]
		if !ok || v == nil {
			continue
		}
		if n, ok := toNonNegInt(unpackAnyArg(v)); ok {
			return n, true
		}
	}
	return 0, false
}

func firstArgBool(args map[string]any, keys ...string) bool {
	for _, k := range keys {
		v, ok := args[k]
		if !ok || v == nil {
			continue
		}
		switch b := unpackAnyArg(v).(type) {
		case bool:
			return b
		case string:
			if strings.EqualFold(strings.TrimSpace(b), "true") {
				return true
			}
		}
	}
	return false
}

func splitLineRangeSpec(spec string) (string, int, int) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return "", 0, 0
	}
	idx := strings.LastIndex(s, ":")
	if idx <= 0 {
		return s, 0, 0
	}
	right := strings.TrimSpace(s[idx+1:])
	if !reRangeSuffix.MatchString(right) {
		return s, 0, 0
	}
	fp := strings.TrimSpace(s[:idx])
	firstSeg := right
	if comma := strings.IndexByte(right, ','); comma >= 0 {
		firstSeg = right[:comma]
	}
	if dash := strings.IndexByte(firstSeg, '-'); dash > 0 {
		st, _ := strconv.Atoi(firstSeg[:dash])
		en, _ := strconv.Atoi(firstSeg[dash+1:])
		return fp, st, en
	}
	st, _ := strconv.Atoi(firstSeg)
	return fp, st, st
}

func extractSlicePairBounds(raw any) (int, int) {
	ranges, ok := raw.([]any)
	if !ok || len(ranges) == 0 {
		return 0, 0
	}
	pair, ok := ranges[0].([]any)
	if !ok || len(pair) == 0 {
		return 0, 0
	}
	st, _ := toNonNegInt(pair[0])
	en := 0
	if len(pair) > 1 {
		en, _ = toNonNegInt(pair[1])
	}
	return st, en
}

func extractMentionedPaths(text string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(cand string) {
		c := strings.Trim(strings.TrimSpace(cand), "`\"'()[]{}<>,;:")
		if c == "" || len(c) > 260 {
			return
		}
		lower := strings.ToLower(c)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "file://") {
			return
		}
		if strings.Contains(c, "..") {
			return
		}
		if !seen[lower] {
			seen[lower] = true
			out = append(out, c)
		}
	}
	for _, m := range rePathMention.FindAllString(text, 64) {
		add(m)
	}
	for _, m := range reNamedFile.FindAllStringSubmatch(text, 32) {
		if len(m) > 1 {
			add(m[1])
		}
	}
	return out
}

func cleanRawArgPath(p string) string {
	s := strings.TrimSpace(p)
	s = strings.Trim(s, `"'`)
	if s == "" || strings.ContainsAny(s, "\x00\r\n") {
		return ""
	}
	return s
}

func cleanAbsDir(dir string) string {
	s := strings.TrimSpace(dir)
	if s == "" {
		return ""
	}
	if abs, err := pathutil.Resolve("", s); err == nil {
		return string(abs)
	}
	return filepath.Clean(s)
}

func resolveAbsOrEmpty(dir string) pathutil.Abs {
	s := strings.TrimSpace(dir)
	if s == "" {
		return ""
	}
	abs, err := pathutil.Resolve("", s)
	if err != nil {
		return ""
	}
	return abs
}

func resolveWithBase(rawPath, baseDir string) string {
	if filepath.IsAbs(rawPath) || isWindowsDrivePath(rawPath) {
		return filepath.Clean(rawPath)
	}
	if baseDir != "" {
		return filepath.Clean(filepath.Join(baseDir, rawPath))
	}
	return filepath.Clean(rawPath)
}

func isWindowsDrivePath(p string) bool {
	return len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}
