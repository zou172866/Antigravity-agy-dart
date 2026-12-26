package transcript

import (
	"agy-dart/internal/lazyre"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"agy-dart/internal/checkid"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const (
	errorScanMaxChars            = 8192
	compactOversizedDefaultChars = 4096
)

// CheckErrorDetails holds the redacted first error line and bounded excerpt from a failed command.
type CheckErrorDetails struct {
	FirstErrorLine string
	ErrorExcerpt   string
}

// CompactCommandEvidence captures diagnostic facts from an oversized command step before
// its content preview is truncated.
type CompactCommandEvidence struct {
	Canceled     bool
	BgLaunch     bool
	TimeoutOnly  bool
	Failed       bool
	ExitCode     *int
	ErrorDetails *CheckErrorDetails
}

// StepRecord pairs a raw JSON step with optional pre-truncation evidence captured during
// streaming/compaction.
type StepRecord struct {
	Raw           json.RawMessage
	Evidence      *CompactCommandEvidence
	OversizedStub bool
}

var (
	commandFailureLineRE = lazyre.New(
		`(?m)^[^\S\r\n\x{2028}\x{2029}]*(?:AssertionError|TypeError|SyntaxError|ReferenceError|ImportError|ModuleNotFoundError|ValueError|NameError|AttributeError|KeyError|IndexError|FileNotFoundError|RuntimeError|IndentationError|ZeroDivisionError|ZodError|✖\s+|not ok\s+\d+|FAIL\s+\S)`,
	)
	harnessExitCodeRE = lazyre.New(
		`(?i)(?:^|\n)\s*(?:Command\s+)?exited with code\s+(\d+)\.?(?:\s*(?:</SYSTEM_MESSAGE>)?\s*(?:\n|$))`,
	)
	harnessOutputSplitRE = lazyre.New(`(?i)(?:^|\n)(?:Log output|Command output):\s*(?:\n|$)`)
	explicitRunCmdErrRE  = lazyre.New(`(?i)^(?:error|failed|failure)$`)
	canceledStatusRE     = lazyre.New(`(?i)^(?:cancelled|canceled|aborted|interrupted)$`)
	pendingStatusRE      = lazyre.New(`(?i)^(?:RUNNING|PENDING|QUEUED|IN_PROGRESS)$`)
	stepCanceledTextRE   = lazyre.New(
		`(?i)(?:tool execution was cancel(?:ed|led)|user cancel(?:ed|led)|operation (?:was )?cancel(?:ed|led)|command (?:was )?cancel(?:ed|led)|request (?:was )?(?:cancel(?:ed|led)|aborted)|execution (?:was )?(?:cancel(?:ed|led)|aborted))`,
	)
	harnessCanceledLineRE = lazyre.New(
		`(?i)^\s*(?:(?:the\s+)?(?:tool\s+execution|operation|command|request|execution)\s+(?:was\s+)?(?:cancel(?:ed|led)|aborted)|user\s+cancel(?:ed|led))\b`,
	)
	harnessTimeoutLineRE = lazyre.New(
		`(?i)^\s*(?:(?:error:\s*)?(?:(?:command|execution|operation|process|request|task)\s+timed\s*out\b|timed\s*out\s+after\b)|(?:error:\s*)?(?:context\s+)?deadline\s+exceeded\b|TIMED\s*OUT\b|Status:\s*(?:TIMED_OUT|TIMEOUT)\b|(?:命令|执行|操作|进程|任务|检查)(?:已|在\s*\d+\s*[秒sS]后)?超时|\d+\s*(?:秒|s|ms)\s*超时|Verify\s*\[TIMEOUT\b|##\s*\[TIMEOUT\b)`,
	)
	stepPureTimeoutTextRE = lazyre.New(
		`(?i)(?:^|\n)\s*(?:(?:error:\s*)?(?:(?:command|execution|operation|process|request|task)\s+)?timed\s*out\b|(?:error:\s*)?(?:context\s+)?deadline\s+exceeded\b|TIMED\s*OUT\b|Status:\s*(?:TIMED_OUT|TIMEOUT)\b|(?:(?:命令|执行|操作|进程|任务|检查)(?:已|在\s*\d+\s*[秒sS]后)?超时|(?:\d+\s*(?:秒|s|ms)\s*)?超时(?:\s*[（(][^)\n]*[）)])?)\s*[.。!！]?\s*(?:\n|$))`,
	)
	bgTaskLaunchLineRE = lazyre.New(
		`(?i)^\s*(?:tool is running as a background task|command is still running in the background|running as a background task|background task with task id)\b`,
	)
	bgTaskIDFromLaunchRE = lazyre.New(`(?i)\btask\s+id\s*[:=]\s*["']?([^\s"'<>]+)["']?`)
	bgTaskSystemFinishRE = lazyre.New(`(?i)Task\s+id\s+"([^"]+)"\s+(finished with result|failed with error|was cancel(?:ed|led) with result)\s*:`)
	bgTaskSenderRE       = lazyre.New(`(?i)\bsender=([^\s\]]+/task-[^\s\]]+)`)
	bgSegmentSplitRE     = lazyre.New(`(?i)(?:^|\n)\s*(?:\[Message\]\s+(?:timestamp|sender|priority|content)=|Task\s+id\s+"[^"]+"\s+(?:finished|failed|was cancel(?:ed|led))\b)`)
	realCodeErrorTextRE  = lazyre.New(
		`(?m)(?:Encountered error in step execution|Atomic edit aborted|Partial edit applied|Tool error \(|Verify \[FAIL|## \[FAIL|## \[ERROR|(?:^|\n)\s*(?:AssertionError|TypeError|SyntaxError|ReferenceError|RangeError|ImportError|ModuleNotFoundError|ValueError|NameError|AttributeError|KeyError|IndexError|FileNotFoundError|RuntimeError|IndentationError|ZeroDivisionError|ZodError|ValidationError|CompileError|ParseError|✖\s+(?:[^0]|0\s*[^p\s])|✘\s*\[ERROR\]|not ok\s+\d+|FAIL(?:ED)?\s+\S|E\s+assert\b|Assertion\s+failed\b|Traceback \(most recent call last\):|FATAL ERROR:|Compilation failed\b|Build failed\b|Transform failed\b|error(?:\[E\d{4}\]|\s+(?:TS|CS)\d{4})\s*:|Syntax error\b|ℹ\s+fail\s+[1-9]\d*\b)|(?:^|\n)\s*[^\n]+?(?:\(\d+,\d+\)|:\d+(?::\d+)?)\s*[-:]\s*error(?:\s+[A-Z]+\d+)?\s*:|(?:^|\n)\s*Error:\s+)`,
	)
	errorFallbackLineRE   = lazyre.New(`(?i)\b(?:error|fail(?:ed|ure)?|exception|assert|panic|fatal)\b`)
	zeroErrFailedLineRE   = lazyre.New(`(?i)\b0\s+(?:errors?|failed|failures?)\b`)
	positiveFailedCountRE = lazyre.New(`(?i)\b([1-9]\d*)\s+failed\b`)
	exitCodeTextRE        = lazyre.New(`(?i)(?:exit(?:ed)?(?:\s+with)?\s+code|FAIL\s*\(exit)\s*:?\s*[1-9]\d*`)
	logMetaLineRE         = lazyre.New(`(?i)^Log:\s+(?:file:///?.+|\[[^\]]+\]\(file://[^)]+\)|(?:[a-zA-Z]:[\\/]|/)[^\n]*\.(?:log|txt))$`)
	createdCompletedRE    = lazyre.New(`(?i)^(?:Created At|Completed At):\s+`)
	headerMetaPrefixRE    = lazyre.New(`(?i)^(?:Created At|Completed At|Task|Status|Task Description):`)
	headerMsgPrefixRE     = lazyre.New(`(?i)^\[Message\]`)
	headerHookPrefixRE    = lazyre.New(`(?i)^A pre-tool hook changed`)
	headerTruncPrefixRE   = lazyre.New(`(?i)^(?:The tool's output was truncated|Here is a preview)`)
	headerNoOutputRE      = lazyre.New(`(?i)^No output from the command\.?$`)
	headerExitLineRE      = lazyre.New(`(?i)^(?:Command\s+)?exited with code\s+\d+\.?$`)
	headerOutputLabelRE   = lazyre.New(`(?i)^(?:Command output|Log output):\s*$`)
	killedByUserRE        = lazyre.New(`(?i)\b(?:was killed|killed by user|terminated by user)\b`)
	trustedCancelStatusRE = lazyre.New(`(?im)^\s*Status:\s*(?:CANCELED|CANCELLED|KILLED|ABORTED)\b`)
	stripSysMsgTagRE      = lazyre.New(`(?i)</?SYSTEM_MESSAGE>`)
	zeroMatchCmdRE        = lazyre.New(`(?i)^(?:grep|rg|ripgrep|ag|ack|findstr|select-string|diff|cmp)(?:\.exe)?(?:\s|$)`)
	timeoutExit124RE      = lazyre.New(`(?i)\bexit\s+(\d+)\b`)
	readOnlyTools         = map[string]bool{
		"read_file": true, "view_file": true, "read_slices": true, "batch_search": true,
		"grep_search": true, "find_by_name": true, "list_dir": true, "view_file_outline": true,
		"view_code_item": true, "ctx_search": true, "ctx_stats": true, "ctx_doctor": true,
		"search_web": true, "read_url_content": true,
	}
	nonConvergingReadOnlyHeadRE = lazyre.New(`(?i)^(?:echo|printf|cat|type|head|tail|more|less|ls|dir|pwd|whoami|date|which|where|env|printenv|true|false|grep|rg|ripgrep|ag|ack|findstr|select-string|git\s+(?:status|diff|log|show|rev-parse|branch|tag|ls-files|remote|config\s+--get)|test\s+-[a-z]|wc|stat|file|du|df)(?:\s|$)`)
	filterStageCmdRE            = lazyre.New(`(?i)^(?:head|tail|grep|rg|ripgrep|findstr|select-string|wc|cut|awk|sed|jq|sort|uniq|tr|more|less)(?:\s|$)`)
)

func hasExplicitToolError(step map[string]any, bareTool string) bool {
	if step == nil {
		return false
	}
	status := strField(step, "status")
	if status == "ERROR" {
		return true
	}
	if b, _ := step["is_error"].(bool); b {
		return true
	}
	if b, _ := step["isError"].(bool); b {
		return true
	}
	if bareTool == "run_command" && explicitRunCmdErrRE.MatchString(status) {
		return true
	}
	return false
}

func finiteExitCode(step map[string]any) (int, bool) {
	if step == nil {
		return 0, false
	}
	for _, k := range []string{"exit_code", "exitCode"} {
		v, ok := step[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case float64:
			if !math.IsNaN(x) && !math.IsInf(x, 0) {
				return int(math.Round(x)), true
			}
		case int:
			return x, true
		case int64:
			return int(x), true
		case json.Number:
			if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				return int(math.Round(f)), true
			}
		}
	}
	return 0, false
}

func sliceHeadTailUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	sep := "\n...\n"
	if maxBytes <= len(sep)+2 {
		return utf8cap.Truncate(s, maxBytes)
	}
	headBudget := (maxBytes - len(sep)) / 2
	tailBudget := maxBytes - len(sep) - headBudget
	return utf8cap.Truncate(s, headBudget) + sep + utf8cap.TruncateTail(s, tailBudget)
}

func redactBeforeSliceHeadTail(s string, maxBytes int) string {
	if maxBytes <= 0 || s == "" {
		return ""
	}
	const redactMargin = 16384
	if len(s) <= maxBytes {
		redacted, _ := security.Redact(s)
		return redacted
	}
	sep := "\n...\n"
	if maxBytes <= len(sep)+2 {
		redacted, _ := security.Redact(utf8cap.Truncate(s, maxBytes+redactMargin))
		return utf8cap.Truncate(redacted, maxBytes)
	}
	if len(s) <= maxBytes+2*redactMargin {
		redacted, _ := security.Redact(s)
		return sliceHeadTailUTF8(redacted, maxBytes)
	}
	headBudget := (maxBytes - len(sep)) / 2
	tailBudget := maxBytes - len(sep) - headBudget
	headRedacted, _ := security.Redact(utf8cap.Truncate(s, headBudget+redactMargin))
	tailRedacted, _ := security.Redact(utf8cap.TruncateTail(s, tailBudget+redactMargin))
	return utf8cap.Truncate(headRedacted, headBudget) + sep + utf8cap.TruncateTail(tailRedacted, tailBudget)
}

func redactWindowFrom(s string, start, maxBytes int) string {
	if maxBytes <= 0 || s == "" || start >= len(s) {
		return ""
	}
	const redactMargin = 16384
	padded := sliceUTF8From(s, start, maxBytes+redactMargin)
	redacted, _ := security.Redact(padded)
	return utf8cap.Truncate(redacted, maxBytes)
}

func sliceUTF8From(s string, start, maxBytes int) string {
	if start < 0 {
		start = 0
	}
	if start >= len(s) {
		return ""
	}
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return utf8cap.Truncate(s[start:], maxBytes)
}

func normalizeLineEndings(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

func stripHarnessMetaLinesForErrorScan(rawText string) string {
	if rawText == "" {
		return ""
	}
	cleaned := normalizeLineEndings(security.StripANSI(rawText))
	lines := strings.Split(cleaned, "\n")
	kept := make([]string, 0, len(lines))
	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		if headerMetaPrefixRE.MatchString(trimmed) && !strings.HasPrefix(strings.ToLower(trimmed), "task:") {
			// Skip Created At / Completed At / Status / Task Description metadata lines.
			continue
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "task: ") ||
			headerMsgPrefixRE.MatchString(trimmed) ||
			headerHookPrefixRE.MatchString(trimmed) ||
			headerTruncPrefixRE.MatchString(trimmed) ||
			headerExitLineRE.MatchString(trimmed) ||
			headerOutputLabelRE.MatchString(trimmed) ||
			headerNoOutputRE.MatchString(trimmed) ||
			logMetaLineRE.MatchString(trimmed) {
			continue
		}
		kept = append(kept, rawLine)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

type headerOutputSplit struct {
	headerPart       string
	outputPart       string
	hasOutputSection bool
}

func splitHarnessHeaderAndOutput(text string) headerOutputSplit {
	norm := normalizeLineEndings(text)
	loc := harnessOutputSplitRE.FindStringIndex(norm)
	if loc == nil {
		return headerOutputSplit{headerPart: norm, outputPart: norm, hasOutputSection: false}
	}
	return headerOutputSplit{
		headerPart:       norm[:loc[0]],
		outputPart:       norm[loc[1]:],
		hasOutputSection: true,
	}
}

type trustedSplit struct {
	trustedHeader string
	bodyText      string
}

func splitTrustedHarnessMetadataAndBody(rawText string, hasOutputSection bool, headerPart, outputPart string) trustedSplit {
	if hasOutputSection {
		return trustedSplit{
			trustedHeader: headerPart,
			bodyText:      stripHarnessMetaLinesForErrorScan(outputPart),
		}
	}
	lines := strings.Split(normalizeLineEndings(rawText), "\n")
	var headerLines, bodyLines []string
	inHeader := true
	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if inHeader {
			if trimmed == "" {
				continue
			}
			if headerMetaPrefixRE.MatchString(trimmed) ||
				headerMsgPrefixRE.MatchString(trimmed) ||
				headerHookPrefixRE.MatchString(trimmed) ||
				headerTruncPrefixRE.MatchString(trimmed) ||
				headerNoOutputRE.MatchString(trimmed) ||
				headerExitLineRE.MatchString(trimmed) ||
				logMetaLineRE.MatchString(trimmed) ||
				harnessTimeoutLineRE.MatchString(trimmed) ||
				harnessCanceledLineRE.MatchString(trimmed) ||
				killedByUserRE.MatchString(trimmed) {
				headerLines = append(headerLines, trimmed)
				continue
			}
			inHeader = false
		}
		bodyLines = append(bodyLines, rawLine)
	}
	return trustedSplit{
		trustedHeader: strings.Join(headerLines, "\n"),
		bodyText:      stripHarnessMetaLinesForErrorScan(strings.Join(bodyLines, "\n")),
	}
}

func extractHarnessExitCodeFromHeader(headerPart string) *int {
	if headerPart == "" {
		return nil
	}
	m := harnessExitCodeRE.FindStringSubmatch(headerPart)
	if len(m) < 2 {
		return nil
	}
	code, err := strconv.Atoi(m[1])
	if err != nil {
		return nil
	}
	return &code
}

func hasRealCodeErrorInCleanedText(cleaned string) bool {
	if cleaned == "" {
		return false
	}
	if positiveFailedCountRE.MatchString(cleaned) {
		return true
	}
	for _, line := range strings.Split(cleaned, "\n") {
		if realCodeErrorTextRE.MatchString(line) {
			if strings.HasPrefix(strings.TrimSpace(line), "Error:") {
				low := strings.ToLower(line)
				if strings.Contains(low, "timed out") || strings.Contains(low, "timeout") ||
					strings.Contains(low, "deadline exceeded") || strings.Contains(low, "超时") {
					continue
				}
			}
			return true
		}
	}
	return false
}

func hasRealCodeErrorOutput(rawBody string) bool {
	if rawBody == "" {
		return false
	}
	scanBody := rawBody
	if len(scanBody) > errorScanMaxChars {
		scanBody = sliceHeadTailUTF8(scanBody, errorScanMaxChars)
	}
	return hasRealCodeErrorInCleanedText(stripHarnessMetaLinesForErrorScan(scanBody))
}

func extractCheckErrorDetails(rawBody string) CheckErrorDetails {
	capped := redactBeforeSliceHeadTail(rawBody, errorScanMaxChars*2)
	cleaned := stripHarnessMetaLinesForErrorScan(capped)
	if cleaned == "" {
		return CheckErrorDetails{}
	}
	redacted, _ := security.Redact(cleaned)
	var lines []string
	for _, rawLine := range strings.Split(redacted, "\n") {
		l := strings.TrimRight(rawLine, " \t")
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return CheckErrorDetails{}
	}

	anchorIdx := -1
	for i, l := range lines {
		if hasRealCodeErrorInCleanedText(l) {
			anchorIdx = i
			break
		}
	}
	if anchorIdx < 0 {
		for i, l := range lines {
			if errorFallbackLineRE.MatchString(l) && !zeroErrFailedLineRE.MatchString(l) {
				anchorIdx = i
				break
			}
		}
	}
	firstIdx := anchorIdx
	if firstIdx < 0 {
		firstIdx = 0
	}
	firstErrorLine := utf8cap.Truncate(strings.TrimSpace(lines[firstIdx]), 220)

	startIdx := firstIdx - 1
	if startIdx < 0 {
		startIdx = 0
	}
	var selected []string
	charBudget := 0
	for i := startIdx; i < len(lines) && len(selected) < 10; i++ {
		line := utf8cap.Truncate(lines[i], 260)
		if charBudget+len(line)+1 > 1000 && len(selected) > 0 {
			break
		}
		selected = append(selected, line)
		charBudget += len(line) + 1
	}
	return CheckErrorDetails{
		FirstErrorLine: firstErrorLine,
		ErrorExcerpt:   strings.Join(selected, "\n"),
	}
}

type stepScanContext struct {
	step                map[string]any
	rawContent          string
	cmdErrIdxComputed   bool
	cmdErrIdx           int
	scanTextComputed    bool
	scanText            string
	splitComputed       bool
	split               headerOutputSplit
	trustedComputed     bool
	trusted             trustedSplit
	bodyErrComputed     bool
	bodyHasErr          bool
	hdrErrComputed      bool
	hdrHasErr           bool
	hdrExitComputed     bool
	hdrExit             *int
	trustedExitComputed bool
	trustedExit         *int
	cmdExitComputed     bool
	cmdExit             *int
}

func newStepScanContext(step map[string]any) *stepScanContext {
	var content string
	if step != nil {
		if s, ok := step["content"].(string); ok {
			content = s
		}
	}
	return &stepScanContext{step: step, rawContent: content, cmdErrIdx: -1}
}

func (c *stepScanContext) getCommandErrorIndex() int {
	if !c.cmdErrIdxComputed {
		c.cmdErrIdxComputed = true
		if c.rawContent != "" {
			if loc := commandFailureLineRE.FindStringIndex(c.rawContent); loc != nil {
				c.cmdErrIdx = loc[0]
			}
		}
	}
	return c.cmdErrIdx
}

func (c *stepScanContext) getCommandErrorDetails() CheckErrorDetails {
	i := c.getCommandErrorIndex()
	body := c.rawContent
	if i < errorScanMaxChars || i >= len(body)-errorScanMaxChars {
		return extractCheckErrorDetails(body)
	}
	window := redactWindowFrom(body, i, errorScanMaxChars)
	return extractCheckErrorDetails(window)
}

func (c *stepScanContext) getScanText() string {
	if !c.scanTextComputed {
		c.scanTextComputed = true
		text := c.rawContent
		if text == "" {
			c.scanText = ""
			return ""
		}
		if len(text) <= errorScanMaxChars {
			c.scanText = text
			return text
		}
		typeUpper := strings.ToUpper(strField(c.step, "type"))
		if typeUpper == "" || typeUpper == "GENERIC" || typeUpper == "TOOL_RESULT" {
			c.scanText = sliceHeadTailUTF8(text, errorScanMaxChars)
			return c.scanText
		}
		c.scanText = text
	}
	return c.scanText
}

func (c *stepScanContext) getSplitHeaderBody() headerOutputSplit {
	if !c.splitComputed {
		c.splitComputed = true
		c.split = splitHarnessHeaderAndOutput(c.getScanText())
	}
	return c.split
}

func (c *stepScanContext) getTrustedSplit() trustedSplit {
	if !c.trustedComputed {
		c.trustedComputed = true
		s := c.getSplitHeaderBody()
		c.trusted = splitTrustedHarnessMetadataAndBody(c.getScanText(), s.hasOutputSection, s.headerPart, s.outputPart)
	}
	return c.trusted
}

func (c *stepScanContext) getHeaderExitCode() *int {
	if !c.hdrExitComputed {
		c.hdrExitComputed = true
		c.hdrExit = extractHarnessExitCodeFromHeader(c.getSplitHeaderBody().headerPart)
	}
	return c.hdrExit
}

func (c *stepScanContext) getTrustedHeaderExitCode() *int {
	if !c.trustedExitComputed {
		c.trustedExitComputed = true
		c.trustedExit = extractHarnessExitCodeFromHeader(c.getTrustedSplit().trustedHeader)
	}
	return c.trustedExit
}

func (c *stepScanContext) getCommandExitCode() *int {
	if code, ok := finiteExitCode(c.step); ok {
		return &code
	}
	if !c.cmdExitComputed {
		c.cmdExitComputed = true
		sp := c.getSplitHeaderBody()
		if sp.hasOutputSection {
			// A quoted "Command output:" in stdout cannot turn arbitrary preceding
			// text into a host header. Only accept leading metadata lines.
			lead := splitTrustedHarnessMetadataAndBody(sp.headerPart, false, "", "")
			c.cmdExit = extractHarnessExitCodeFromHeader(lead.trustedHeader)
		} else {
			c.cmdExit = c.getTrustedHeaderExitCode()
		}
	}
	return c.cmdExit
}

func (c *stepScanContext) getBodyHasRealError() bool {
	if !c.bodyErrComputed {
		c.bodyErrComputed = true
		c.bodyHasErr = hasRealCodeErrorInCleanedText(c.getTrustedSplit().bodyText)
	}
	return c.bodyHasErr
}

func (c *stepScanContext) getHeaderHasRealError() bool {
	if !c.hdrErrComputed {
		c.hdrErrComputed = true
		c.hdrHasErr = hasRealCodeErrorOutput(c.getTrustedSplit().trustedHeader)
	}
	return c.hdrHasErr
}

func isStepCanceledResult(step map[string]any, bareTool string, ctx *stepScanContext) bool {
	if step == nil {
		return false
	}
	for _, k := range []string{"aborted", "cancelled", "canceled"} {
		if b, _ := step[k].(bool); b {
			return true
		}
	}
	st := firstNonEmptyStr(strField(step, "status"), strField(step, "stop_reason"), strField(step, "stopReason"))
	if canceledStatusRE.MatchString(st) {
		return true
	}
	if bareTool != "" && readOnlyTools[bareTool] {
		return false
	}
	if code, ok := finiteExitCode(step); ok && code != 0 {
		return false
	}
	if ctx == nil {
		ctx = newStepScanContext(step)
	}
	if ctx.getScanText() == "" {
		return false
	}
	if hdrCode := ctx.getTrustedHeaderExitCode(); hdrCode != nil && *hdrCode != 0 {
		return false
	}
	if ctx.getBodyHasRealError() || ctx.getHeaderHasRealError() {
		return false
	}
	return ctx.getTrustedSplit().trustedHeader != "" && stepCanceledTextRE.MatchString(ctx.getTrustedSplit().trustedHeader)
}

func isStepBackgroundLaunchResult(step map[string]any, bareTool string, ctx *stepScanContext) bool {
	if step == nil || bareTool != "run_command" {
		return false
	}
	if hasExplicitToolError(step, bareTool) {
		return false
	}
	if _, ok := finiteExitCode(step); ok {
		return false
	}
	if ctx == nil {
		ctx = newStepScanContext(step)
	}
	if ctx.getScanText() == "" {
		return false
	}
	if ctx.getHeaderExitCode() != nil {
		return false
	}
	lines := strings.Split(ctx.getSplitHeaderBody().headerPart, "\n")
	for i := 0; i < len(lines) && i < 6; i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" || createdCompletedRE.MatchString(line) {
			continue
		}
		if bgTaskLaunchLineRE.MatchString(line) {
			return true
		}
	}
	return false
}

func extractBackgroundTaskIDFromLaunch(step map[string]any) string {
	text, _ := step["content"].(string)
	if text == "" {
		return ""
	}
	sp := splitHarnessHeaderAndOutput(text)
	m := bgTaskIDFromLaunchRE.FindStringSubmatch(sp.headerPart)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(m[1]), ".,;)]")
}

type classifiedCheckOutcome struct {
	outcome  string
	exitCode *int
	body     string
}

func classifyCheckCompletionOutcome(verb, rawText string, sp headerOutputSplit, explicitExit *int, trusted *trustedSplit, bodyHasErr *bool, hdrExit **int) *classifiedCheckOutcome {
	var ts trustedSplit
	if trusted != nil {
		ts = *trusted
	} else {
		ts = splitTrustedHarnessMetadataAndBody(rawText, sp.hasOutputSection, sp.headerPart, sp.outputPart)
	}
	lowerVerb := strings.ToLower(verb)
	if strings.Contains(lowerVerb, "cancel") ||
		stepCanceledTextRE.MatchString(ts.trustedHeader) ||
		trustedCancelStatusRE.MatchString(ts.trustedHeader) ||
		killedByUserRE.MatchString(ts.trustedHeader) {
		return &classifiedCheckOutcome{outcome: "canceled", body: ts.bodyText}
	}

	var exitCode *int
	switch {
	case explicitExit != nil:
		exitCode = explicitExit
	case hdrExit != nil:
		exitCode = *hdrExit
	default:
		exitCode = extractHarnessExitCodeFromHeader(ts.trustedHeader)
	}

	hasTrustedTimeout := harnessTimeoutLineRE.MatchString(ts.trustedHeader)
	if sp.hasOutputSection && !hasTrustedTimeout {
		hasTrustedTimeout = stepPureTimeoutTextRE.MatchString(ts.trustedHeader)
	}
	hasRealErr := false
	if bodyHasErr != nil {
		hasRealErr = *bodyHasErr
	} else {
		hasRealErr = hasRealCodeErrorInCleanedText(ts.bodyText)
	}

	if hasTrustedTimeout {
		if hasRealErr {
			c := 1
			if exitCode != nil && *exitCode > 0 {
				c = *exitCode
			}
			return &classifiedCheckOutcome{outcome: "fail", exitCode: &c, body: ts.bodyText}
		}
		if exitCode == nil || *exitCode == 124 {
			var tCode *int
			if exitCode != nil && *exitCode == 124 {
				c := 124
				tCode = &c
			}
			return &classifiedCheckOutcome{outcome: "timeout", exitCode: tCode, body: ts.bodyText}
		}
	}

	if strings.Contains(lowerVerb, "failed with error") {
		c := 1
		if exitCode != nil && *exitCode > 0 {
			c = *exitCode
		}
		return &classifiedCheckOutcome{outcome: "fail", exitCode: &c, body: ts.bodyText}
	}
	if exitCode != nil && *exitCode == 0 {
		z := 0
		return &classifiedCheckOutcome{outcome: "pass", exitCode: &z, body: ts.bodyText}
	}
	if exitCode != nil && *exitCode > 0 {
		c := *exitCode
		return &classifiedCheckOutcome{outcome: "fail", exitCode: &c, body: ts.bodyText}
	}
	return nil
}

type bgTaskCompletion struct {
	taskID   string
	outcome  string
	exitCode *int
	body     string
}

var bgTaskMessageLineRE = lazyre.New(`(?i)^\s*\[Message\][^\n]*(?:\n|$)`)

func parseBackgroundTaskCompletions(msgText string) []bgTaskCompletion {
	if msgText == "" {
		return nil
	}
	stripped := stripSysMsgTagRE.ReplaceAllString(normalizeLineEndings(msgText), "\n")
	locs := bgSegmentSplitRE.FindAllStringIndex(stripped, -1)
	var segments []string
	if len(locs) == 0 {
		segments = []string{stripped}
	} else {
		if locs[0][0] > 0 {
			segments = append(segments, stripped[:locs[0][0]])
		}
		for i, loc := range locs {
			end := len(stripped)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}
			segments = append(segments, stripped[loc[0]:end])
		}
	}
	var out []bgTaskCompletion
	for _, seg := range segments {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		var taskID, verb, afterBanner string
		fm := bgTaskSystemFinishRE.FindStringSubmatchIndex(seg)
		if fm != nil {
			taskID = strings.TrimSpace(seg[fm[2]:fm[3]])
			verb = strings.ToLower(seg[fm[4]:fm[5]])
			afterBanner = seg[fm[1]:]
		} else {
			sm := bgTaskSenderRE.FindStringSubmatch(seg)
			if len(sm) < 2 {
				continue
			}
			taskID = strings.TrimSpace(sm[1])
			afterBanner = seg
		}
		if taskID == "" {
			continue
		}
		sp := splitHarnessHeaderAndOutput(afterBanner)
		cmdOut := sp.outputPart
		if !sp.hasOutputSection && fm == nil {
			cmdOut = bgTaskMessageLineRE.ReplaceAllString(cmdOut, "")
		}
		sp.outputPart = cmdOut
		classified := classifyCheckCompletionOutcome(verb, afterBanner, sp, nil, nil, nil, nil)
		if classified == nil {
			continue
		}
		out = append(out, bgTaskCompletion{
			taskID:   taskID,
			outcome:  classified.outcome,
			exitCode: classified.exitCode,
			body:     classified.body,
		})
	}
	return out
}

func isStepTimeoutOnlyResult(step map[string]any, bareTool string, ctx *stepScanContext, preBgLaunch *bool) bool {
	if step == nil {
		return false
	}
	if ctx == nil {
		ctx = newStepScanContext(step)
	}
	bgLaunch := false
	if preBgLaunch != nil {
		bgLaunch = *preBgLaunch
	} else {
		bgLaunch = isStepBackgroundLaunchResult(step, bareTool, ctx)
	}
	if bgLaunch {
		return false
	}
	text := ctx.getScanText()
	if text != "" && (strings.Contains(text, "Atomic edit aborted") ||
		strings.Contains(text, "Partial edit applied") ||
		strings.Contains(text, "Tool error (") ||
		strings.Contains(text, "Verify [FAIL") ||
		strings.Contains(text, "## [FAIL") ||
		strings.Contains(text, "## [ERROR")) {
		return false
	}
	if text != "" && (strings.Contains(text, "Verify [TIMEOUT") || strings.Contains(text, "Verify [NOT RUN:")) {
		after := ""
		if idx := strings.Index(text, "Verify [TIMEOUT"); idx >= 0 {
			after = text[idx:]
			if nl := strings.IndexByte(after, '\n'); nl >= 0 {
				after = after[nl+1:]
			} else {
				after = ""
			}
		}
		return !hasRealCodeErrorOutput(after)
	}
	if text != "" && (strings.Contains(text, "## [TIMEOUT") || strings.Contains(text, "## [SKIPPED]")) {
		return !hasRealCodeErrorOutput(text)
	}
	var explicitCode *int
	if c, ok := finiteExitCode(step); ok {
		explicitCode = &c
	}
	timedOut, _ := step["timed_out"].(bool)
	if !timedOut {
		timedOut, _ = step["timedOut"].(bool)
	}
	if timedOut {
		return !hasRealCodeErrorOutput(text) && (explicitCode == nil || *explicitCode == 124)
	}
	if text != "" && (bareTool == "" || !readOnlyTools[bareTool]) {
		sp := ctx.getSplitHeaderBody()
		ts := ctx.getTrustedSplit()
		bodyErr := ctx.getBodyHasRealError()
		hdrExit := ctx.getTrustedHeaderExitCode()
		classified := classifyCheckCompletionOutcome("", text, sp, explicitCode, &ts, &bodyErr, &hdrExit)
		if classified != nil && classified.outcome == "timeout" {
			return true
		}
	}
	return false
}

func isStepFailureResult(step map[string]any, bareTool string, ctx *stepScanContext, ev *CompactCommandEvidence) bool {
	if ev != nil && bareTool == "run_command" {
		return ev.Failed
	}
	if step == nil {
		return false
	}
	if ctx == nil {
		ctx = newStepScanContext(step)
	}
	canceled := isStepCanceledResult(step, bareTool, ctx)
	if canceled {
		return false
	}
	bgLaunch := isStepBackgroundLaunchResult(step, bareTool, ctx)
	if bgLaunch {
		return false
	}
	if isStepTimeoutOnlyResult(step, bareTool, ctx, &bgLaunch) {
		return false
	}
	if hasExplicitToolError(step, bareTool) {
		return true
	}
	var code *int
	if bareTool == "run_command" {
		code = ctx.getCommandExitCode()
	} else if c, ok := finiteExitCode(step); ok {
		code = &c
	}
	if code != nil && *code != 0 {
		return true
	}
	text := ctx.getScanText()
	if text == "" {
		return false
	}
	if strings.Contains(text, "Encountered error in step execution") ||
		strings.Contains(text, "Atomic edit aborted") ||
		strings.Contains(text, "Partial edit applied") ||
		strings.Contains(text, "Tool error (") ||
		strings.Contains(text, "Verify [FAIL") ||
		strings.Contains(text, "## [FAIL") ||
		strings.Contains(text, "## [ERROR") {
		return true
	}
	if (code != nil && *code == 0) || strField(step, "status") == "SUCCESS" {
		return false
	}
	if bareTool != "" && readOnlyTools[bareTool] {
		return false
	}
	if exitCodeTextRE.MatchString(text) {
		return true
	}
	if bareTool == "run_command" {
		if ctx.getCommandErrorIndex() >= 0 {
			return true
		}
	} else if commandFailureLineRE.MatchString(text) {
		return true
	}
	return positiveFailedCountRE.MatchString(text)
}

// CompactOversizedStep compacts oversized content/output/result fields on TOOL_RESULT / GENERIC
// steps while capturing pre-truncation CompactCommandEvidence for run_command diagnostics.
func CompactOversizedStep(raw json.RawMessage, maxFieldChars int) StepRecord {
	if maxFieldChars <= 0 {
		maxFieldChars = compactOversizedDefaultChars
	}
	var step map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &step) != nil || step == nil {
		return StepRecord{Raw: raw}
	}
	typeUpper := strings.ToUpper(strField(step, "type"))
	if typeUpper != "GENERIC" && typeUpper != "TOOL_RESULT" {
		return StepRecord{Raw: raw}
	}
	origContent, hasContent := step["content"].(string)
	if !hasContent || len(origContent) <= maxFieldChars {
		return StepRecord{Raw: raw}
	}
	ctx := newStepScanContext(step)
	canceled := isStepCanceledResult(step, "run_command", ctx)
	bgLaunch := isStepBackgroundLaunchResult(step, "run_command", ctx)
	timeoutOnly := isStepTimeoutOnlyResult(step, "run_command", ctx, &bgLaunch)
	failed := isStepFailureResult(step, "run_command", ctx, nil)
	ev := &CompactCommandEvidence{
		Canceled:    canceled,
		BgLaunch:    bgLaunch,
		TimeoutOnly: timeoutOnly,
		Failed:      failed,
		ExitCode:    ctx.getCommandExitCode(),
	}
	if failed {
		d := ctx.getCommandErrorDetails()
		ev.ErrorDetails = &d
	}
	step["content"] = redactBeforeSliceHeadTail(origContent, maxFieldChars)
	step["_origContentBytes"] = len(origContent)
	for _, k := range []string{"output", "result"} {
		if s, ok := step[k].(string); ok && len(s) > maxFieldChars {
			step[k] = redactBeforeSliceHeadTail(s, maxFieldChars)
		}
	}
	compacted, err := json.Marshal(step)
	if err != nil {
		return StepRecord{Raw: raw, Evidence: ev}
	}
	return StepRecord{Raw: compacted, Evidence: ev}
}

func isZeroMatchFilterExit(cmd, output string, step map[string]any) bool {
	code, ok := finiteExitCode(step)
	if !ok {
		sp := splitHarnessHeaderAndOutput(sliceHeadTailUTF8(output, errorScanMaxChars))
		hc := extractHarnessExitCodeFromHeader(sp.headerPart)
		if hc == nil {
			return false
		}
		code = *hc
	}
	if code != 1 {
		return false
	}
	clauses, _ := checkid.SplitShellClauses(strings.TrimSpace(cmd))
	if len(clauses) == 0 {
		return false
	}
	last := strings.TrimSpace(clauses[len(clauses)-1])
	if !zeroMatchCmdRE.MatchString(last) {
		return false
	}
	for _, rawLine := range strings.Split(normalizeLineEndings(output), "\n") {
		line := strings.TrimSpace(stripSysMsgTagRE.ReplaceAllString(rawLine, ""))
		if line == "" ||
			createdCompletedRE.MatchString(line) ||
			headerHookPrefixRE.MatchString(line) ||
			strings.HasPrefix(line, "$ ") ||
			headerExitLineRE.MatchString(line) ||
			headerOutputLabelRE.MatchString(line) ||
			headerNoOutputRE.MatchString(line) ||
			line == "(no output)" ||
			logMetaLineRE.MatchString(line) {
			continue
		}
		return false
	}
	return true
}

func isConvergingVerifyCommand(cmd string) bool {
	clauses, hasOr := checkid.SplitShellClauses(strings.TrimSpace(cmd))
	if len(clauses) == 0 || hasOr {
		return false
	}
	last := clauses[len(clauses)-1]
	if !checkid.IsRealVerifyCommand(last) {
		return false
	}
	return !clauseHasFilterPipe(last)
}

func isNonConvergingPassCommand(cmd string) bool {
	clauses, hasOr := checkid.SplitShellClauses(strings.TrimSpace(cmd))
	if len(clauses) == 0 {
		return false
	}
	if hasOr {
		return true
	}
	for _, c := range clauses {
		t := strings.TrimSpace(c)
		if t == "" {
			continue
		}
		if !nonConvergingReadOnlyHeadRE.MatchString(t) && !clauseHasFilterPipe(t) {
			return false
		}
	}
	return true
}

func clauseHasFilterPipe(clause string) bool {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(clause); i++ {
		ch := clause[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble && ch == '|' {
			if i+1 < len(clause) && clause[i+1] == '|' {
				i++
				continue
			}
			tail := strings.TrimSpace(clause[i+1:])
			if filterStageCmdRE.MatchString(tail) {
				return true
			}
		}
	}
	return false
}

func extractToolCallArgs(tc map[string]any) map[string]any {
	if tc == nil {
		return nil
	}
	for _, k := range []string{"args", "arguments", "input"} {
		switch v := tc[k].(type) {
		case map[string]any:
			return v
		case string:
			var m map[string]any
			if json.Unmarshal([]byte(v), &m) == nil && m != nil {
				return m
			}
		}
	}
	if fn := mapField(tc, "function"); fn != nil {
		return extractToolCallArgs(fn)
	}
	return nil
}

func extractToolCallName(tc map[string]any) string {
	if tc == nil {
		return ""
	}
	if n := strField(tc, "name"); n != "" {
		return n
	}
	return strField(mapField(tc, "function"), "name")
}

func extractToolCallID(tc map[string]any) string {
	if tc == nil {
		return ""
	}
	return firstNonEmptyStr(strField(tc, "id"), strField(tc, "tool_call_id"), strField(tc, "call_id"), strField(tc, "toolCallId"))
}

func extractResultCallID(row map[string]any) string {
	if row == nil {
		return ""
	}
	return firstNonEmptyStr(strField(row, "tool_call_id"), strField(row, "call_id"), strField(row, "toolCallId"))
}

func unwrapEffectiveCall(tc map[string]any) (rawName, bareTool string, args map[string]any) {
	rawName = extractToolCallName(tc)
	bareTool = stripTXHostNamespace(rawName)
	args = extractToolCallArgs(tc)
	if bareTool == "call_mcp_tool" && args != nil {
		tn := firstNonEmptyStr(strField(args, "ToolName"), strField(args, "toolName"))
		if tn != "" {
			bareTool = stripTXHostNamespace(tn)
		}
		if inner, ok := args["Arguments"].(map[string]any); ok {
			args = inner
		} else if inner, ok := args["arguments"].(map[string]any); ok {
			args = inner
		} else if s, ok := args["Arguments"].(string); ok {
			var m map[string]any
			if json.Unmarshal([]byte(s), &m) == nil && m != nil {
				args = m
			}
		} else if s, ok := args["arguments"].(string); ok {
			var m map[string]any
			if json.Unmarshal([]byte(s), &m) == nil && m != nil {
				args = m
			}
		}
	}
	return rawName, bareTool, args
}

func extractApplyEditsVerifyCmd(args map[string]any) string {
	if args == nil {
		return ""
	}
	switch v := args["verify"].(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		return strings.TrimSpace(strField(v, "command"))
	}
	return ""
}

func extractRunCommandLine(args map[string]any) string {
	if args == nil {
		return ""
	}
	return firstNonEmptyStr(strField(args, "CommandLine"), strField(args, "commandLine"), strField(args, "command"))
}

func isTruthyArg(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(strings.TrimSpace(x), "true")
	}
	return false
}

func isCheckOrVerifyCall(tc map[string]any) bool {
	_, bare, args := unwrapEffectiveCall(tc)
	if bare == "run_checks" || strings.HasSuffix(bare, "_run_checks") {
		return true
	}
	if bare == "run_command" {
		return checkid.IsRealVerifyCommand(extractRunCommandLine(args))
	}
	if (bare == "apply_edits" || strings.HasSuffix(bare, "_apply_edits")) &&
		args != nil && !isTruthyArg(args["dryRun"]) && extractApplyEditsVerifyCmd(args) != "" {
		return true
	}
	return false
}

func unprefixFastCheckTool(name string) string {
	n := strings.TrimSpace(name)
	for _, p := range []string{"mcp__agy-dart_fast__", "mcp_agy-dart_fast_", "mcp__agy_dart_fast__", "mcp_agy_dart_fast_"} {
		if strings.HasPrefix(n, p) {
			rest := strings.TrimPrefix(n, p)
			if rest == "run_checks" || rest == "apply_edits" {
				return rest
			}
		}
	}
	return n
}

func matchesDisplacedCheck(call map[string]any, row map[string]any, ev *CompactCommandEvidence) bool {
	if !isCheckOrVerifyCall(call) {
		return false
	}
	rawName, bareTool, _ := unwrapEffectiveCall(call)
	rowTool := firstNonEmptyStr(strField(row, "tool_name"), strField(row, "toolName"), strField(row, "tool"), strField(row, "name"))
	if rowTool != "" {
		return rowTool == rawName || unprefixFastCheckTool(rowTool) == unprefixFastCheckTool(bareTool)
	}
	// A plain GENERIC note is not evidence of a successful retry.
	if strings.EqualFold(strField(row, "type"), "TOOL_RESULT") {
		return true
	}
	if _, ok := finiteExitCode(row); ok {
		return true
	}
	return isStepFailureResult(row, bareTool, nil, ev)
}

type turnResultPairing struct {
	ids       []string
	owners    []int
	byCall    []int
	ambiguous map[string]bool
}

// indexTurnResults pairs a turn's tool_calls with its following TOOL_RESULT / GENERIC rows.
// Explicit IDs take precedence; duplicate IDs are marked ambiguous. When all other IDs match
// one-to-one, a single displaced ID-less receipt may claim the sole unmatched check call.
func indexTurnResults(calls []map[string]any, results []map[string]any, evidences []*CompactCommandEvidence) turnResultPairing {
	ids := make([]string, len(calls))
	byID := make(map[string]int, len(calls))
	var ambiguous map[string]bool
	markAmbiguous := func(id string) {
		if ambiguous == nil {
			ambiguous = make(map[string]bool)
		}
		ambiguous[id] = true
	}
	for i, c := range calls {
		id := extractToolCallID(c)
		ids[i] = id
		if id != "" {
			if _, exists := byID[id]; exists {
				markAmbiguous(id)
			}
			byID[id] = i
		}
	}

	byCall := make([]int, len(calls))
	for i := range byCall {
		byCall[i] = -1
	}
	owners := make([]int, len(results))
	for i, r := range results {
		id := extractResultCallID(r)
		if id != "" {
			if idx, ok := byID[id]; ok {
				if byCall[idx] >= 0 {
					markAmbiguous(id)
				}
				byCall[idx] = i
				owners[i] = idx
				continue
			}
			if i < len(ids) && ids[i] != "" {
				owners[i] = -1
				continue
			}
		}
		owners[i] = -2 // unassigned
	}

	if len(ambiguous) == 0 && len(calls) > 1 && len(calls) == len(results) {
		unassignedIdx := -1
		allOthersMatched := true
		for j, o := range owners {
			if o == -2 {
				if unassignedIdx >= 0 {
					allOthersMatched = false
					break
				}
				unassignedIdx = j
			} else if o < 0 {
				allOthersMatched = false
				break
			}
		}
		if unassignedIdx >= 0 && allOthersMatched && byCall[unassignedIdx] >= 0 {
			unmatchedCall := -1
			for j, rIdx := range byCall {
				if rIdx < 0 {
					unmatchedCall = j
					break
				}
			}
			if unmatchedCall >= 0 {
				var ev *CompactCommandEvidence
				if unassignedIdx < len(evidences) {
					ev = evidences[unassignedIdx]
				}
				if matchesDisplacedCheck(calls[unmatchedCall], results[unassignedIdx], ev) {
					owners[unassignedIdx] = unmatchedCall
					byCall[unmatchedCall] = unassignedIdx
				}
			}
		}
	}

	for i := 0; i < len(results) && i < len(calls); i++ {
		if owners[i] != -2 || byCall[i] >= 0 {
			continue
		}
		owners[i] = i
		byCall[i] = i
	}
	return turnResultPairing{ids: ids, owners: owners, byCall: byCall, ambiguous: ambiguous}
}

func formatCheckPreviewCommand(cmd, checkKey string) string {
	if cmd == "" {
		return ""
	}
	redacted, _ := security.Redact(cmd)
	return utf8cap.CheckCommandPreview(redacted, 140, checkKey)
}

func formatCheckDisplayName(name, cmd string) string {
	clean := strings.TrimSpace(name)
	if clean != "" {
		redacted, _ := security.Redact(clean)
		return utf8cap.Truncate(redacted, 80)
	}
	flat := strings.Join(strings.Fields(cmd), " ")
	if flat != "" {
		redacted, _ := security.Redact(flat)
		return utf8cap.Truncate(redacted, 80)
	}
	return "check"
}

func extractApplyEditsVerifyBody(bodyText string, matchIdx []int) string {
	if matchIdx == nil {
		return ""
	}
	after := bodyText[matchIdx[1]:]
	bannerRest := after
	afterNL := ""
	if nl := strings.IndexByte(after, '\n'); nl >= 0 {
		bannerRest = after[:nl]
		afterNL = after[nl+1:]
	}
	inline := ""
	trimmed := strings.TrimSpace(bannerRest)
	if strings.HasPrefix(trimmed, "`") {
		if end := strings.Index(trimmed[1:], "`"); end >= 0 {
			rest := strings.TrimSpace(trimmed[end+2:])
			if strings.HasPrefix(rest, ":") {
				inline = strings.TrimSpace(rest[1:])
			}
		}
	} else if strings.HasPrefix(trimmed, ":") {
		inline = strings.TrimSpace(trimmed[1:])
	}
	if inline != "" && afterNL != "" {
		return strings.TrimSpace(inline + "\n" + afterNL)
	}
	if inline != "" {
		return inline
	}
	return strings.TrimSpace(afterNL)
}
