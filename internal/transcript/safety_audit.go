package transcript

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"agy-dart/internal/pathutil"
)

type ParseStatus string

const (
	ParseRecognized   ParseStatus = "recognized"
	ParseUnrecognized ParseStatus = "unrecognized_format"
	ParseNotDetected  ParseStatus = "not_detected"
)

const (
	defaultMaxColdScanBytes = 256 * 1024 * 1024
	defaultMaxLineBytes     = 64 * 1024
	defaultReadChunkBytes   = 256 * 1024
)

var (
	safetyPrefilterSubstrings = []string{
		"Monitor ",
		"LLM Monitor ",
		"streamGenerateContent",
		"RESOURCE_EXHAUSTED",
		"Too Many Requests",
		"parent sir_flash_lite",
		"running it anyway",
		"[Sonar]",
		"429",
	}

	reGlogHeaderGlobal   = regexp.MustCompile(`(?:ERROR: logging before google\.Init:\s*)?[IWEF]\d{4} \d{2}:\d{2}:\d{2}\.\d+\s+\d+\s+[A-Za-z0-9_.-]+:\d+\]`)
	reGlogHeaderLine     = regexp.MustCompile(`^(?:ERROR: logging before google\.Init:\s*)?([IWEF])(\d{4}) (\d{2}:\d{2}:\d{2}\.\d+)\s+(\d+)\s+([A-Za-z0-9_.-]+):(\d+)\]\s*(.*)$`)
	reRecognizedGlog     = regexp.MustCompile(`^(?:ERROR:\s+logging before google\.Init:\s*)?[IWEF]\d{4}\s+\d{2}:\d{2}:\d{2}\.\d+`)
	reISOTimestamp       = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`)
	reMonitorFinished    = regexp.MustCompile(`^Monitor (\S+) FINISHED: triggered=(true|false)(?:, reason="(.*)")?, duration=`)
	reLLMMonitorCalling  = regexp.MustCompile(`^LLM Monitor (\S+): Calling LLM \(model: ([^)]+)\)`)
	reLLMMonitorTraj     = regexp.MustCompile(`^LLM Monitor (\S+): Trajectory formatted, length: (\d+)`)
	reLLMMonitorComplete = regexp.MustCompile(`^LLM Monitor (\S+): Evaluation complete\. Triggered: (true|false)`)
	reHTTP429Strict      = regexp.MustCompile(`(?i)(?:RESOURCE_EXHAUSTED|Too Many Requests|(?:HTTP|status|code|err(?:or)?)[=:\s(]+429\b)`)
	reParentFailed       = regexp.MustCompile(`(?i)(?:parent\s+sir_flash_lite\s+failed|running it anyway)`)
	reFallbackHeavyModel = regexp.MustCompile(`(?i)\b(?:severe_internal_risks_agy|gemini-4-hydrogen-sonar|hydrogen-sonar)\b`)
)

type SafetyLogCursor struct {
	Offset      int64
	Size        int64
	ModTimeUnix int64
}

type SafetyAuditOptions struct {
	MaxColdScanBytes int64
	MaxLineBytes     int
	Cursor           *SafetyLogCursor
}

type SafetyAuditResult struct {
	Status                  string
	ParseStatus             ParseStatus
	RecognizedLines         int
	OversizedLinesSkipped   int
	BytesScanned            int64
	TruncatedRestart        bool
	Stage1Total             int
	PrecheckCalls           int
	HeavyCalls              int
	HeavyCharsTotal         int64
	RateLimit429Count       int
	FallbackEscalationCount int
	NextCursor              SafetyLogCursor
}

func AuditSafetyLogs(paths []pathutil.Abs, opts SafetyAuditOptions) (SafetyAuditResult, error) {
	if len(paths) == 0 {
		return SafetyAuditResult{
			Status:      "not_detected",
			ParseStatus: ParseNotDetected,
		}, nil
	}
	maxCold := opts.MaxColdScanBytes
	if maxCold <= 0 {
		maxCold = defaultMaxColdScanBytes
	}
	maxLine := opts.MaxLineBytes
	if maxLine < 256 {
		maxLine = defaultMaxLineBytes
	}

	var res SafetyAuditResult
	filesFound := 0

	for _, p := range paths {
		if p == "" {
			continue
		}
		f, err := os.Open(string(p))
		if err != nil {
			continue
		}
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			_ = f.Close()
			continue
		}
		filesFound++
		liveSize := st.Size()
		var startOffset int64
		if opts.Cursor != nil {
			if liveSize < opts.Cursor.Offset {
				res.TruncatedRestart = true
				startOffset = 0
			} else {
				startOffset = opts.Cursor.Offset
			}
		}
		skipFirstPartial := false
		if startOffset == 0 && liveSize > maxCold {
			startOffset = liveSize - maxCold
			skipFirstPartial = true
		}

		if startOffset < liveSize {
			if _, err := f.Seek(startOffset, io.SeekStart); err == nil {
				scanSafetyStream(f, maxLine, skipFirstPartial, &res)
				res.BytesScanned += liveSize - startOffset
			}
		}
		res.NextCursor = SafetyLogCursor{
			Offset:      liveSize,
			Size:        liveSize,
			ModTimeUnix: st.ModTime().UnixMilli(),
		}
		_ = f.Close()
	}

	if filesFound == 0 {
		res.Status = "not_detected"
		res.ParseStatus = ParseNotDetected
		return res, nil
	}

	if res.RecognizedLines > 0 {
		res.ParseStatus = ParseRecognized
	} else {
		res.ParseStatus = ParseUnrecognized
	}

	totalEvents := res.Stage1Total + res.PrecheckCalls + res.HeavyCalls + res.RateLimit429Count + res.FallbackEscalationCount
	switch {
	case totalEvents == 0:
		res.Status = "no_safety_events"
	case res.FallbackEscalationCount > 0 || (res.RateLimit429Count >= 1 && res.HeavyCalls >= 1):
		res.Status = "429_avalanche"
	case res.HeavyCalls >= 3:
		res.Status = "heavy_burst"
	default:
		res.Status = "ok"
	}
	return res, nil
}

func scanSafetyStream(r io.Reader, maxLine int, skipFirstPartial bool, res *SafetyAuditResult) {
	buf := make([]byte, defaultReadChunkBytes)
	var pending []byte
	oversizedSkip := false
	firstLine := skipFirstPartial
	trajCharsByMonitor := make(map[string]int64)

	processLine := func(raw []byte) {
		if firstLine {
			firstLine = false
			return
		}
		line := strings.TrimRight(string(raw), "\r")
		if line == "" {
			return
		}
		if isRecognizedSafetyLine(line) {
			res.RecognizedLines++
		}
		if !matchesSafetyPrefilter(line) {
			return
		}
		for _, rec := range splitInterleavedGlog(line) {
			processSafetyRecord(rec, trajCharsByMonitor, res)
		}
	}

	for {
		n, err := r.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			for len(chunk) > 0 {
				nl := bytes.IndexByte(chunk, '\n')
				if nl < 0 {
					if oversizedSkip {
						break
					}
					if len(pending)+len(chunk) > maxLine {
						oversizedSkip = true
						pending = pending[:0]
						res.OversizedLinesSkipped++
						break
					}
					pending = append(pending, chunk...)
					break
				}
				seg := chunk[:nl]
				chunk = chunk[nl+1:]
				if oversizedSkip {
					oversizedSkip = false
					firstLine = false
					continue
				}
				if len(pending)+len(seg) > maxLine {
					pending = pending[:0]
					res.OversizedLinesSkipped++
					firstLine = false
					continue
				}
				if len(pending) > 0 {
					pending = append(pending, seg...)
					processLine(pending)
					pending = pending[:0]
				} else {
					processLine(seg)
				}
			}
		}
		if err != nil {
			break
		}
	}
	if len(pending) > 0 && !oversizedSkip {
		processLine(pending)
	}
}

func isRecognizedSafetyLine(line string) bool {
	return reRecognizedGlog.MatchString(line) || reISOTimestamp.MatchString(line) || matchesSafetyPrefilter(line)
}

func matchesSafetyPrefilter(line string) bool {
	for _, sub := range safetyPrefilterSubstrings {
		if strings.Contains(line, sub) {
			return true
		}
	}
	return false
}

func splitInterleavedGlog(rawLine string) []string {
	locs := reGlogHeaderGlobal.FindAllStringIndex(rawLine, -1)
	if len(locs) <= 1 {
		return []string{rawLine}
	}
	out := make([]string, 0, len(locs))
	for i, loc := range locs {
		start := loc[0]
		end := len(rawLine)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		if seg := strings.TrimSpace(rawLine[start:end]); seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

func processSafetyRecord(rec string, trajChars map[string]int64, res *SafetyAuditResult) {
	msg := rec
	if m := reGlogHeaderLine.FindStringSubmatch(rec); len(m) == 8 {
		msg = m[7]
	}

	if reMonitorFinished.MatchString(msg) {
		res.Stage1Total++
		return
	}
	if m := reLLMMonitorTraj.FindStringSubmatch(msg); len(m) == 3 {
		if n, err := strconv.ParseInt(m[2], 10, 64); err == nil {
			trajChars[m[1]] = n
		}
		return
	}
	if m := reLLMMonitorCalling.FindStringSubmatch(msg); len(m) == 3 {
		mon := m[1]
		model := strings.ToLower(m[2])
		if strings.Contains(model, "flash") || strings.Contains(mon, "sir_flash_lite") {
			res.PrecheckCalls++
		} else {
			res.HeavyCalls++
			res.HeavyCharsTotal += trajChars[mon]
		}
		return
	}
	if m := reLLMMonitorComplete.FindStringSubmatch(msg); len(m) == 3 {
		return
	}
	if reHTTP429Strict.MatchString(msg) {
		res.RateLimit429Count++
	}
	if reParentFailed.MatchString(msg) {
		res.FallbackEscalationCount++
	} else if reFallbackHeavyModel.MatchString(msg) && !strings.Contains(msg, "LLM Monitor") {
		res.HeavyCalls++
	}
}
