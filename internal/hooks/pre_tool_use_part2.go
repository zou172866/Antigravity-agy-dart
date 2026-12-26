package hooks

import (
	"agy-dart/internal/ignore"
	"agy-dart/internal/outline"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/textdiff"
	"agy-dart/internal/utf8cap"
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func isAgentInstructionFile(filePath, absPath string) bool {
	raw := absPath
	if raw == "" {
		raw = filePath
	}
	lower := strings.ToLower(strings.ReplaceAll(raw, "\\", "/"))
	base := strings.ToLower(filepath.Base(lower))
	switch base {
	case "skill.md", "agents.md", "gemini.md", "claude.md":
		return true
	}
	return strings.Contains(lower, "/.gemini/antigravity/builtin/") ||
		strings.Contains(lower, "/.gemini/config/skills/") ||
		strings.Contains(lower, "/.gemini/config/rules/") ||
		strings.Contains(lower, "/.gemini/config/agents/") ||
		strings.Contains(lower, "/.gemini/antigravity-cli/skills/") ||
		strings.Contains(lower, "/.gemini/skills/") ||
		strings.Contains(lower, "/.agents/skills/") ||
		strings.Contains(lower, "/.agents/rules/") ||
		strings.Contains(lower, "/.agents/agents/") ||
		agentPluginInstRE.MatchString(lower) ||
		legacyAgentInstRE.MatchString(lower)
}

func stripQuotedLiterals(cmd string) string {
	if !strings.ContainsAny(cmd, "\"'") {
		return cmd
	}
	var b strings.Builder
	b.Grow(len(cmd))
	for i := 0; i < len(cmd); {
		ch := cmd[i]
		if ch == '$' && i+1 < len(cmd) && cmd[i+1] == '\'' {
			b.WriteString(`""`)
			i = scanANSICQuotedEnd(cmd, i)
			continue
		}
		if ch == '"' || ch == '\'' {
			b.WriteString(`""`)
			i++
			for i < len(cmd) {
				if ch == '"' && (cmd[i] == '`' || cmd[i] == '\\') && i+1 < len(cmd) {
					i += 2
					continue
				}
				if cmd[i] == ch {
					i++
					break
				}
				i++
			}
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}

func extractFileDumpTargets(cmdAfterVerb, verb string) []string {
	var targets []string
	lowerVerb := strings.ToLower(verb)
	n := len(cmdAfterVerb)
	i := 0
	afterDoubleDash := false
	skipMode := ""

	isSpace := func(b byte) bool {
		return b == ' ' || b == '\t' || b == '\r' || b == '\n'
	}
	isDelim := func(b byte) bool {
		return b == ';' || b == '|' || b == '&' || b == '<' || b == '>'
	}
	skipToken := func() {
		for i < n && isSpace(cmdAfterVerb[i]) {
			i++
		}
		for i < n && !isSpace(cmdAfterVerb[i]) && !isDelim(cmdAfterVerb[i]) {
			c := cmdAfterVerb[i]
			if c == '$' && i+1 < n && cmdAfterVerb[i+1] == '\'' {
				i = scanANSICQuotedEnd(cmdAfterVerb, i)
			} else if c == '"' || c == '\'' {
				q := c
				i++
				for i < n && cmdAfterVerb[i] != q {
					i++
				}
				if i < n && cmdAfterVerb[i] == q {
					i++
				}
			} else if c == '\\' && i+1 < n {
				i += 2
			} else {
				i++
			}
		}
	}

	psPathFlags := map[string]bool{"-path": true, "-literalpath": true, "-lp": true, "-pspath": true}
	psCommonValueFlags := map[string]bool{
		"-encoding": true, "-delimiter": true, "-readcount": true, "-filter": true,
		"-include": true, "-exclude": true, "-erroraction": true, "-warningaction": true,
		"-informationaction": true, "-progressaction": true, "-errorvariable": true,
		"-warningvariable": true, "-informationvariable": true, "-outvariable": true,
		"-outbuffer": true, "-pipelinevariable": true, "-totalcount": true,
		"-head": true, "-first": true, "-tail": true, "-last": true,
	}
	psShortValueFlags := map[string]bool{
		"-ea": true, "-wa": true, "-infa": true, "-proga": true,
		"-ev": true, "-wv": true, "-iv": true, "-ov": true, "-ob": true, "-pv": true,
	}
	psActionShortFlags := map[string]bool{"-ea": true, "-wa": true, "-infa": true, "-proga": true}

	for i < n {
		for i < n && isSpace(cmdAfterVerb[i]) {
			i++
		}
		if i >= n || cmdAfterVerb[i] == ';' || cmdAfterVerb[i] == '|' || cmdAfterVerb[i] == '&' {
			break
		}

		redirPos := i
		if (cmdAfterVerb[i] == '0' || cmdAfterVerb[i] == '1') && i+1 < n && (cmdAfterVerb[i+1] == '<' || cmdAfterVerb[i+1] == '>') {
			redirPos = i + 1
		}
		if cmdAfterVerb[redirPos] == '>' {
			i = redirPos + 1
			if i < n && cmdAfterVerb[i] == '>' {
				i++
			}
			skipToken()
			continue
		}
		if cmdAfterVerb[redirPos] == '<' {
			if redirPos+1 < n && cmdAfterVerb[redirPos+1] == '<' {
				i = redirPos + 2
				if i < n && (cmdAfterVerb[i] == '-' || cmdAfterVerb[i] == '<') {
					i++
				}
				skipToken()
				continue
			}
			i = redirPos + 1
			for i < n && isSpace(cmdAfterVerb[i]) {
				i++
			}
			if i >= n || isDelim(cmdAfterVerb[i]) {
				continue
			}
		}

		var tok strings.Builder
		wasQuoted := false
		startedWithQuote := i < n && (cmdAfterVerb[i] == '"' || cmdAfterVerb[i] == '\'')
		for i < n && !isSpace(cmdAfterVerb[i]) && !isDelim(cmdAfterVerb[i]) {
			ch := cmdAfterVerb[i]
			if ch == '$' && i+1 < n && cmdAfterVerb[i+1] == '\'' {
				wasQuoted = true
				dec, end, _ := decodeANSICQuoted(cmdAfterVerb, i)
				tok.WriteString(dec)
				i = end
			} else if ch == '"' || ch == '\'' {
				wasQuoted = true
				q := ch
				i++
				for i < n && cmdAfterVerb[i] != q {
					tok.WriteByte(cmdAfterVerb[i])
					i++
				}
				if i < n && cmdAfterVerb[i] == q {
					i++
				}
			} else {
				tok.WriteByte(ch)
				i++
			}
		}

		t := tok.String()
		if skipMode != "" {
			if skipMode == "action-only" {
				skipMode = ""
				if (t != "" || wasQuoted) && psActionPrefRE.MatchString(t) {
					continue
				}
			} else if t != "" || wasQuoted {
				skipMode = ""
				continue
			}
		}
		if t == "" {
			continue
		}
		if !afterDoubleDash && !startedWithQuote {
			if t == "--" {
				afterDoubleDash = true
				continue
			}
			if strings.HasPrefix(t, "-") {
				lowerTok := strings.ToLower(t)
				if colonIdx := strings.IndexByte(lowerTok, ':'); colonIdx > 1 {
					flagName := lowerTok[:colonIdx]
					inlineVal := t[colonIdx+1:]
					if psPathFlags[flagName] && inlineVal != "" {
						targets = append(targets, inlineVal)
					}
					continue
				}
				if psPathFlags[lowerTok] {
					continue
				}
				if psCommonValueFlags[lowerTok] {
					skipMode = "value"
					continue
				}
				if psShortValueFlags[lowerTok] {
					if lowerVerb == "cat" {
						if psActionShortFlags[lowerTok] {
							skipMode = "action-only"
						}
						continue
					}
					skipMode = "value"
					continue
				}
				continue
			}
		}
		targets = append(targets, t)
	}
	return targets
}

const (
	antigravityMaxReadLines = 800
	antigravityMaxReadBytes = 46080
)

type readCtx struct {
	rt            *Runtime
	call          Call
	db            *store.DB
	abs           pathutil.Abs
	relPosix      string
	info          os.FileInfo
	startLine     int
	endLine       int
	dedupEndLine  int
	skipDedup     bool
	byteTruncated bool
	hasRange      bool
	isViewFile    bool
	isClaude      bool
	nowMs         int64
}

func handleReadSlow(rt *Runtime, c Call, db *store.DB) PreToolVerdict {
	rawPath := firstNonEmptyStr(c.Tool.Args, "Path", "path", "file_path", "filePath", "AbsolutePath", "absolutePath")
	cleaned := cleanHookPath(rawPath)
	if cleaned == "" {
		return Allow()
	}
	abs, err := pathutil.Resolve(c.CwdRaw, cleaned)
	if err != nil {
		return Allow()
	}

	relPosix := filepath.ToSlash(string(abs))
	if c.Cwd != "" {
		if rel, err := filepath.Rel(string(c.Cwd), string(abs)); err == nil && !strings.HasPrefix(rel, "..") {
			relPosix = filepath.ToSlash(rel)
		}
	}

	guard := strings.ToLower(strings.TrimSpace(rt.Config.SensitiveFileGuard))
	if guard == "warn" || guard == "deny" {
		if sens, reason := detectSensitiveResolved(string(abs)); sens {
			if guard == "deny" {
				return Deny(fmt.Sprintf("Sensitive file guard blocked read of %s (%s).", filepath.Base(string(abs)), reason))
			}
			confirmKey := store.KeySensitiveReadConfirm(string(c.ID.Session), abs)
			if prev, ok, _ := store.GetMeta(db.Q, confirmKey); !ok || rt.Now()-prev.Ts > defaultConfirmTTLMs {
				_ = store.SetMeta(db.Q, confirmKey, store.Timed[int]{V: 1, Ts: rt.Now()})
				return Deny(fmt.Sprintf("Sensitive file guard warning for %s (%s). Re-run the exact same read to confirm.", filepath.Base(string(abs)), reason))
			}
		}
	}

	info, err := os.Stat(string(abs))
	if err != nil || info.IsDir() {
		return Allow()
	}
	if isBenignZeroSQLiteRead(abs) {
		return Allow()
	}

	if byteOffset, hasByteOffset := firstIntVal(c.Tool.Args, "ByteOffset", "byteOffset"); hasByteOffset && byteOffset > 0 {
		return Allow()
	}

	startLine, hasStart := firstIntVal(c.Tool.Args, "StartLine", "startLine")
	endLine, hasEnd := firstIntVal(c.Tool.Args, "EndLine", "endLine")
	if startLine < 1 {
		startLine = 1
	}
	if hasEnd && endLine > 0 && endLine < startLine {
		return Allow()
	}
	if !hasEnd || endLine <= 0 {
		endLine = -1
	}

	isViewFile := c.Tool.Name == "view_file"
	isClaude := c.Dialect == ClaudeCode
	dedupEndLine := endLine
	skipDedup := false
	byteTruncated := false
	if !isClaude && !isViewFile {
		dedupEndLine, skipDedup, byteTruncated = capAntigravityReadEndLine(string(abs), startLine, endLine, antigravityMaxReadLines, antigravityMaxReadBytes)
	}

	rc := readCtx{
		rt:            rt,
		call:          c,
		db:            db,
		abs:           abs,
		relPosix:      relPosix,
		info:          info,
		startLine:     startLine,
		endLine:       endLine,
		dedupEndLine:  dedupEndLine,
		skipDedup:     skipDedup,
		byteTruncated: byteTruncated,
		hasRange:      hasStart || hasEnd,
		isViewFile:    isViewFile,
		isClaude:      isClaude,
		nowMs:         rt.Now(),
	}

	checks := []func(readCtx) (PreToolVerdict, bool){
		checkReadDedup,
		checkDiffRead,
		checkReadSizeGuard,
	}
	for _, fn := range checks {
		if v, stop := fn(rc); stop {
			return v
		}
	}

	recordAllowedRead(rc)
	return Allow()
}

func checkReadDedup(rc readCtx) (PreToolVerdict, bool) {
	if !rc.rt.Config.ReadDedup || rc.skipDedup {
		return PreToolVerdict{}, false
	}
	if rc.rt.Config.ReadDedupMinBytes > 0 && rc.info.Size() < int64(rc.rt.Config.ReadDedupMinBytes) {
		return PreToolVerdict{}, false
	}
	rk := store.ReadKey{
		SessionID: rc.call.ID.Session,
		FilePath:  rc.abs,
		StartLine: rc.startLine,
		EndLine:   rc.dedupEndLine,
		MtimeMs:   float64(rc.info.ModTime().UnixMilli()),
		FileSize:  rc.info.Size(),
	}
	win := store.DedupWindow{
		MaxAgeMs:       defaultDiffReadMaxAgeMs,
		MaxStepGap:     rc.rt.Config.ReadDedupMaxSteps,
		MaxTurnGap:     int64(rc.rt.Config.ReadDedupMaxTurns),
		MaxDeltaTokens: int64(rc.rt.Config.ReadDedupMaxDeltaTokens),
	}
	if rc.call.Turn.HasStepIdx {
		s := rc.call.Turn.StepIdx
		win.CurrentStepIdx = &s
	}
	convID := rc.call.ID.Direct
	if convID == "" {
		convID = "default"
	}
	if ts, ok, err := store.GetMeta(rc.db.Q, store.KeyTurnSeq(convID)); err == nil && ok && ts.V >= 0 {
		v := ts.V
		win.CurrentTurnSeq = &v
	}
	if rc.call.Turn.HasContextTokens && rc.call.Turn.ContextTokens > 0 {
		v := rc.call.Turn.ContextTokens
		win.CurrentContextTokens = &v
	} else if ct, ok, err := store.GetMeta(rc.db.Q, store.KeyCtxTokens(convID)); err == nil && ok && ct.V > 0 {
		v := ct.V
		win.CurrentContextTokens = &v
	}
	hit, err := rc.db.FindDuplicateRead(rk, win)
	if err != nil || hit == nil {
		return PreToolVerdict{}, false
	}
	if hit.BypassArmed {
		recordHookEvent(rc.db, rc.call, "dedup", rc.call.Tool.Name, "dedup_bypass", string(rc.abs), true, 0, 0)
		return PreToolVerdict{}, false
	}
	_ = rc.db.ArmReadBypass(rk)
	reason := fmt.Sprintf("Duplicate read blocked for %s (lines %d..%d unchanged in context). Re-run the exact same read to bypass.", rc.relPosix, rc.startLine, rc.dedupEndLine)
	recordHookEvent(rc.db, rc.call, "dedup", rc.call.Tool.Name, "read_dedup", string(rc.abs), true, nativeReadRawBytes(rc, nil), int64(len(reason)))
	return Deny(reason), true
}

func checkDiffRead(rc readCtx) (PreToolVerdict, bool) {
	if !rc.rt.Config.DiffRead {
		return PreToolVerdict{}, false
	}
	rk := store.ReadKey{
		SessionID: rc.call.ID.Session,
		FilePath:  rc.abs,
		StartLine: rc.startLine,
		EndLine:   rc.endLine,
	}
	maxAge := int64(rc.rt.Config.DiffReadMaxAgeMs)
	if maxAge <= 0 {
		maxAge = defaultDiffReadMaxAgeMs
	}
	snap, err := rc.db.GetSnapshot(rk, maxAge)
	if err != nil || snap == nil {
		return PreToolVerdict{}, false
	}
	if snap.MtimeMs == float64(rc.info.ModTime().UnixMilli()) && snap.FileSize == rc.info.Size() {
		return PreToolVerdict{}, false
	}
	data, err := os.ReadFile(string(rc.abs))
	if err != nil {
		return PreToolVerdict{}, false
	}
	curr := string(data)
	sum := sha256.Sum256(data)
	currSHA := hex.EncodeToString(sum[:])
	if currSHA == snap.SHA256 {
		return PreToolVerdict{}, false
	}
	diff := textdiff.Unified(snap.Content, curr, 1, 3)
	if diff == "" {
		return PreToolVerdict{}, false
	}
	maxBytes := rc.rt.Config.MaxReadBytes
	if maxBytes <= 0 {
		maxBytes = defaultSourceMaxBytes
	}
	if len(diff) >= maxBytes || len(diff) >= len(curr) {
		return PreToolVerdict{}, false
	}
	_, _ = rc.db.PutSnapshot(store.FileSnapshot{
		SessionID: rc.call.ID.Session,
		FilePath:  rc.abs,
		StartLine: rc.startLine,
		EndLine:   rc.endLine,
		SHA256:    currSHA,
		MtimeMs:   float64(rc.info.ModTime().UnixMilli()),
		FileSize:  rc.info.Size(),
		RawBytes:  len(data),
		Content:   curr,
		UpdatedTs: rc.nowMs,
	})
	reason := fmt.Sprintf("File %s changed since last read (compact unified diff):\n%s", rc.relPosix, diff)
	recordHookEvent(rc.db, rc.call, "dedup", rc.call.Tool.Name, "modified_diff", string(rc.abs), true, nativeReadRawBytes(rc, data), int64(len(reason)))
	return Deny(reason), true
}

func checkReadSizeGuard(rc readCtx) (PreToolVerdict, bool) {
	if isExemptRead(rc.rt.Config.ExemptPaths, rc.rt.Config.ExemptExtensions, rc.relPosix) {
		return PreToolVerdict{}, false
	}
	if rc.hasRange && rc.endLine > 0 {
		return PreToolVerdict{}, false
	}

	limit := readTierLimit(rc)
	if rc.info.Size() <= int64(limit) {
		return PreToolVerdict{}, false
	}

	data, err := os.ReadFile(string(rc.abs))
	if err != nil {
		return PreToolVerdict{}, false
	}
	lines := strings.Split(string(data), "\n")
	lineCount := len(lines)

	if rc.rt.Config.ReadGuardHeadOverwrite {
		headEnd := estimateHeadEndLine(lines, limit)
		return RewriteReadRange(1, headEnd, rc.isViewFile, rc.isClaude), true
	}

	outlineBudget := rc.rt.Config.InlineOutlineMaxBytes
	if outlineBudget <= 0 {
		outlineBudget = 2048
	}
	syms := outline.Symbols(rc.relPosix, data, 2)
	rendered := outline.Render(rc.relPosix, lineCount, syms, utf8cap.Budget(outlineBudget))
	headEnd := estimateHeadEndLine(lines, limit)

	msg := fmt.Sprintf(
		"Read size guard: %s is %d bytes (%d lines), exceeding %d byte tier limit. Read a bounded range (e.g. StartLine=1, EndLine=%d) or use read_slices.\n%s",
		rc.relPosix, rc.info.Size(), lineCount, limit, headEnd, rendered,
	)
	recordHookEvent(rc.db, rc.call, "interception", rc.call.Tool.Name, "read_size_guard", string(rc.abs), false, nativeReadRawBytes(rc, data), int64(len(msg)))
	_ = rc.db.RecordGhostInterception(store.GhostInterception{
		SessionID:   rc.call.ID.Session,
		FilePath:    rc.abs,
		FileSize:    rc.info.Size(),
		CutoffBytes: int64(limit),
		NowMs:       rc.nowMs,
	})
	return Deny(msg), true
}

func capNativeReadBytes(n int64) int64 {
	if n < 0 {
		return 0
	}
	if n > int64(store.DefaultCutoffBytes) {
		return int64(store.DefaultCutoffBytes)
	}
	return n
}

func nativeReadRawBytes(rc readCtx, loadedData []byte) int64 {
	if rc.byteTruncated {
		return capNativeReadBytes(antigravityMaxReadBytes)
	}
	size := rc.info.Size()
	effEnd := rc.endLine
	if rc.dedupEndLine > 0 && (effEnd <= 0 || rc.dedupEndLine < effEnd) {
		effEnd = rc.dedupEndLine
	}
	if effEnd > 0 {
		if loadedData != nil {
			return capNativeReadBytes(sliceRangeBytes(loadedData, rc.startLine, effEnd))
		}
		n, err := sliceRangeBytesFile(string(rc.abs), rc.startLine, effEnd, int64(store.DefaultCutoffBytes))
		if err != nil {
			return capNativeReadBytes(size)
		}
		return capNativeReadBytes(n)
	}
	return capNativeReadBytes(size)
}

func sliceRangeBytes(data []byte, startLine, endLine int) int64 {
	if startLine < 1 {
		startLine = 1
	}
	if endLine < startLine || len(data) == 0 {
		return 0
	}
	line := 1
	start := -1
	end := len(data)
	if startLine == 1 {
		start = 0
	}
	for i, b := range data {
		if b == '\n' {
			if line == endLine {
				end = i + 1
				break
			}
			line++
			if line == startLine {
				start = i + 1
			}
		}
	}
	if start < 0 || start >= end {
		return 0
	}
	return int64(end - start)
}

func sliceRangeBytesFile(path string, startLine, endLine int, capBytes int64) (int64, error) {
	if startLine < 1 {
		startLine = 1
	}
	if endLine < startLine || capBytes <= 0 {
		return 0, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()

	r := bufio.NewReader(f)
	var total int64
	line := 1
	for {
		chunk, err := r.ReadSlice('\n')
		if len(chunk) > 0 && line >= startLine && line <= endLine {
			total += int64(len(chunk))
			if total >= capBytes {
				return capBytes, nil
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == nil {
			if line == endLine {
				break
			}
			line++
			continue
		}
		if err == io.EOF {
			break
		}
		return 0, err
	}
	return total, nil
}

func readTierLimit(rc readCtx) int {
	ext := strings.ToLower(filepath.Ext(string(rc.abs)))
	base := strings.ToLower(filepath.Base(string(rc.abs)))

	if ext == ".patch" || ext == ".diff" {
		if rc.rt.Config.ReviewMaxReadBytes > 0 {
			return rc.rt.Config.ReviewMaxReadBytes
		}
		return defaultPatchMaxBytes
	}
	if ext == ".log" || ext == ".lock" || base == "package-lock.json" || base == "pnpm-lock.yaml" || base == "yarn.lock" {
		if rc.rt.Config.NoiseMaxReadBytes > 0 {
			return rc.rt.Config.NoiseMaxReadBytes
		}
		return defaultNoiseMaxBytes
	}
	if strings.Contains(strings.ToLower(rc.relPosix), "terminal") || strings.HasSuffix(base, ".out") {
		if rc.rt.Config.ShellDumpMaxBytes > 0 {
			return rc.rt.Config.ShellDumpMaxBytes
		}
		return defaultShellDumpMaxBytes
	}
	if rc.rt.Config.MaxReadBytes > 0 {
		return rc.rt.Config.MaxReadBytes
	}
	return defaultSourceMaxBytes
}

func estimateHeadEndLine(lines []string, byteBudget int) int {
	total := 0
	for i, l := range lines {
		total += len(l) + 1
		if total > byteBudget {
			if i == 0 {
				return 1
			}
			return i
		}
	}
	if len(lines) == 0 {
		return 1
	}
	return len(lines)
}

func isExemptRead(exemptPaths, exemptExts []string, relPosix string) bool {
	ext := strings.ToLower(filepath.Ext(relPosix))
	for _, e := range exemptExts {
		ne := strings.ToLower(strings.TrimSpace(e))
		if ne != "" && !strings.HasPrefix(ne, ".") {
			ne = "." + ne
		}
		if ext != "" && ext == ne {
			return true
		}
	}
	for _, pat := range exemptPaths {
		if ignore.GlobMatch(pat, relPosix) {
			return true
		}
	}
	return false
}

func recordAllowedRead(rc readCtx) {
	mtimeMs := float64(rc.info.ModTime().UnixMilli())
	var readStep *int
	if rc.call.Turn.HasStepIdx {
		s := rc.call.Turn.StepIdx
		readStep = &s
	}
	convID := rc.call.ID.Direct
	if convID == "" {
		convID = "default"
	}
	var readTurnSeq *int64
	if ts, ok, err := store.GetMeta(rc.db.Q, store.KeyTurnSeq(convID)); err == nil && ok && ts.V >= 0 {
		v := ts.V
		readTurnSeq = &v
	}
	var readCtxTokens *int64
	if rc.call.Turn.HasContextTokens && rc.call.Turn.ContextTokens > 0 {
		v := rc.call.Turn.ContextTokens
		readCtxTokens = &v
	} else if ct, ok, err := store.GetMeta(rc.db.Q, store.KeyCtxTokens(convID)); err == nil && ok && ct.V > 0 {
		v := ct.V
		readCtxTokens = &v
	}

	if rc.hasRange && rc.endLine > 0 {
		estBytes := rc.info.Size()
		if rc.rt.Config.MaxReadBytes > 0 && estBytes > int64(rc.rt.Config.MaxReadBytes) {
			estBytes = int64(rc.rt.Config.MaxReadBytes)
		}
		_, _ = rc.db.UpdateGhostRecall(rc.call.ID.Session, rc.abs, estBytes, rc.nowMs)
	}

	if rc.isClaude && rc.call.Tool.ToolUseID != "" {
		var endPtr *int
		if rc.endLine > 0 {
			v := rc.endLine
			endPtr = &v
		}
		_ = store.StageClaudeRead(rc.db.Q, rc.call.ID.Session, rc.call.Tool.ToolUseID, store.PendingRead{
			Ts:         rc.nowMs,
			TrackDedup: rc.rt.Config.ReadDedup,
			Offset:     rc.startLine,
			Read: store.PendingRange{
				SessionID:     string(rc.call.ID.Session),
				FilePath:      string(rc.abs),
				StartLine:     rc.startLine,
				EndLine:       endPtr,
				MtimeMs:       mtimeMs,
				FileSize:      rc.info.Size(),
				ByteEst:       rc.info.Size(),
				StepIdx:       readStep,
				TurnSeq:       readTurnSeq,
				ContextTokens: readCtxTokens,
			},
		})
		return
	}

	if rc.rt.Config.ReadDedup && !rc.skipDedup {
		_ = rc.db.RecordRead(store.FileRead{
			SessionID:         rc.call.ID.Session,
			FilePath:          string(rc.abs),
			StartLine:         rc.startLine,
			EndLine:           rc.dedupEndLine,
			MtimeMs:           mtimeMs,
			FileSize:          rc.info.Size(),
			ByteEst:           rc.info.Size(),
			ReadTs:            rc.nowMs,
			ReadStep:          readStep,
			ReadTurnSeq:       readTurnSeq,
			ReadContextTokens: readCtxTokens,
		})
	}
	if rc.rt.Config.DiffRead && rc.info.Size() <= 512*1024 {
		if data, err := os.ReadFile(string(rc.abs)); err == nil {
			sum := sha256.Sum256(data)
			_, _ = rc.db.PutSnapshot(store.FileSnapshot{
				SessionID: rc.call.ID.Session,
				FilePath:  rc.abs,
				StartLine: rc.startLine,
				EndLine:   rc.endLine,
				SHA256:    hex.EncodeToString(sum[:]),
				MtimeMs:   mtimeMs,
				FileSize:  rc.info.Size(),
				RawBytes:  len(data),
				Content:   string(data),
				UpdatedTs: rc.nowMs,
				ReadStep:  readStep,
			})
		}
	}
}

func capAntigravityReadEndLine(path string, startLine, requestedEndLine, maxLines int, maxBytes int64) (dedupEndLine int, skipDedup bool, byteTruncated bool) {
	if startLine < 1 {
		startLine = 1
	}
	if maxLines <= 0 || maxBytes <= 0 {
		return requestedEndLine, false, false
	}
	f, err := os.Open(path)
	if err != nil {
		return requestedEndLine, false, false
	}
	defer func() { _ = f.Close() }()

	lineCap := startLine + maxLines - 1
	r := bufio.NewReader(f)
	line := 1
	var cumBytes int64
	var lineBytes int64
	for {
		chunk, rErr := r.ReadSlice('\n')
		if line >= startLine {
			lineBytes += int64(len(chunk))
			if cumBytes+lineBytes > maxBytes {
				if line == startLine {
					return requestedEndLine, true, true
				}
				return line - 1, false, true
			}
		}
		if rErr == bufio.ErrBufferFull {
			continue
		}
		if rErr == nil {
			if line >= startLine {
				cumBytes += lineBytes
				lineBytes = 0
				if requestedEndLine > 0 && line == requestedEndLine {
					return requestedEndLine, false, false
				}
				if line == lineCap {
					if peek, pErr := r.Peek(1); pErr == nil && len(peek) > 0 {
						return lineCap, false, false
					}
					return requestedEndLine, false, false
				}
			}
			line++
			continue
		}
		return requestedEndLine, false, false
	}
}

func hasPageRange(args map[string]any) bool {
	for _, k := range []string{"StartPage", "EndPage", "startPage", "endPage"} {
		if v, ok := args[k]; ok && v != nil && fmt.Sprint(v) != "" {
			return true
		}
	}
	return false
}

func isBenignZeroSQLiteRead(abs pathutil.Abs) bool {
	p := string(abs)
	base := strings.ToLower(filepath.Base(p))
	if base == "skill.md" || base == "agents.md" {
		return true
	}
	slash := strings.ToLower(filepath.ToSlash(p))
	if strings.Contains(slash, "/.agents/skills/") || strings.Contains(slash, "/attachments/") {
		return true
	}
	f, err := os.Open(p)
	if err != nil {
		return true
	}
	defer func() { _ = f.Close() }()
	var head [512]byte
	n, _ := f.Read(head[:])
	return n > 0 && ignore.LikelyBinary(head[:n])
}
