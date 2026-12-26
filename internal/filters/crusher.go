package filters

import (
	"agy-dart/internal/lazyre"
	"bytes"
	stdjson "encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unsafe"

	json "github.com/goccy/go-json"

	"agy-dart/internal/utf8cap"
)

const (
	maxCrusherParseBytes = 20 * 1024 * 1024
	minJSONLLines        = 5
	maxTrackedKeys       = 80
	maxSinglePassItems   = 50000
	maxScoredKeys        = 60
)

var (
	crErrorValRE  = lazyre.New(`(?i)\b(?:error|err|fail|failed|exception|fatal)\b`)
	crBenignErrRE = lazyre.New(`(?i)\b(?:no|zero|0|without)\s+(?:err|error|errors|fail|failed|failures|exceptions?)\b|\berror[-_ ]?free\b`)
)

func asciiLowerSmall(s string) string {
	hasUpper := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			hasUpper = true
			break
		}
	}
	if !hasUpper {
		return s
	}
	return strings.ToLower(s)
}

func isCrErrorKey(k string) bool {
	if len(k) < 3 || len(k) > 13 {
		return false
	}
	switch asciiLowerSmall(k) {
	case "err", "error", "errors", "exception", "fatal", "fail", "failed", "failure", "failures",
		"errmsg", "err_msg", "errormsg", "error_msg", "errormessage", "error_message",
		"errorcode", "error_code", "stack", "traceback":
		return true
	}
	return false
}

func isCrStatusKey(k string) bool {
	if len(k) < 6 || len(k) > 11 {
		return false
	}
	switch asciiLowerSmall(k) {
	case "status", "statuscode", "status_code", "httpstatus", "http_status", "httpcode", "http_code":
		return true
	}
	return false
}

func isCrOKBoolKey(k string) bool {
	if len(k) < 2 || len(k) > 7 {
		return false
	}
	switch asciiLowerSmall(k) {
	case "ok", "success", "passed", "healthy", "valid":
		return true
	}
	return false
}

func isCrLevelKey(k string) bool {
	if len(k) < 4 || len(k) > 9 {
		return false
	}
	switch asciiLowerSmall(k) {
	case "level", "severity", "status", "state", "result", "outcome", "kind", "type", "loglevel", "log_level":
		return true
	}
	return false
}

func isCrLevelBadVal(v string) bool {
	if len(v) < 3 || len(v) > 9 {
		return false
	}
	switch asciiLowerSmall(v) {
	case "err", "error", "fail", "failed", "failure", "exception", "fatal",
		"critical", "crit", "panic", "crash", "crashed", "unhealthy",
		"timeout", "timed_out", "aborted", "rejected":
		return true
	}
	return false
}

func isCrBenignVal(v string) bool {
	if len(v) < 1 || len(v) > 5 {
		return false
	}
	switch asciiLowerSmall(v) {
	case "none", "null", "ok", "false", "0", "n/a":
		return true
	}
	return false
}

func isCrThreeDigits(v string) bool {
	return len(v) == 3 &&
		v[0] >= '0' && v[0] <= '9' &&
		v[1] >= '0' && v[1] <= '9' &&
		v[2] >= '0' && v[2] <= '9'
}

func isCrErrCodeStr(v string) bool {
	if len(v) < 4 {
		return false
	}
	c0 := v[0]
	if c0 == 'e' || c0 == 'E' {
		c1, c2, c3 := v[1], v[2], v[3]
		if (c1 == 'r' || c1 == 'R') && (c2 == 'r' || c2 == 'R') && c3 == '_' {
			return true
		}
		isAlpha := func(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }
		if isAlpha(c1) && isAlpha(c2) && isAlpha(c3) {
			return true
		}
		return false
	}
	if c0 == 'f' || c0 == 'F' {
		lo := asciiLowerSmall(v[:minInt(len(v), 5)])
		return strings.HasPrefix(lo, "fail") || strings.HasPrefix(lo, "fatal")
	}
	return false
}

type CrushOptions struct {
	MaxBytes         int
	HeadItems        int
	TailItems        int
	MaxAnomalyItems  int
	SourceID         string
	CaptureTruncated bool
	EmittedRawBytes  int
}

type CrushStats struct {
	Format          string  `json:"format"`
	TotalItems      int     `json:"totalItems,omitempty"`
	TopLevelKeys    int     `json:"topLevelKeys,omitempty"`
	KeptHead        int     `json:"keptHead,omitempty"`
	KeptTail        int     `json:"keptTail,omitempty"`
	KeptAnomalies   int     `json:"keptAnomalies,omitempty"`
	TotalAnomalies  int     `json:"totalAnomalies,omitempty"`
	CrushedArrays   int     `json:"crushedArrays,omitempty"`
	CrushedStrings  int     `json:"crushedStrings,omitempty"`
	CrushedObjects  int     `json:"crushedObjects,omitempty"`
	FallbackMinimal bool    `json:"fallbackMinimal,omitempty"`
	SavedBytes      int     `json:"savedBytes"`
	SavingsPct      float64 `json:"savingsPct"`
}

type CrushedResult struct {
	Crushed      bool       `json:"crushed"`
	Format       string     `json:"format"`
	Text         string     `json:"text"`
	RawBytes     int        `json:"rawBytes"`
	CrushedBytes int        `json:"crushedBytes"`
	Stats        CrushStats `json:"stats"`
}

type parsedJSON struct {
	format       string
	data         any
	isArray      bool
	invalidLines int
}

func validJSONString(s string) bool {
	if len(s) == 0 {
		return false
	}
	return stdjson.Valid(unsafe.Slice(unsafe.StringData(s), len(s)))
}

func isJSONLLike(trimmed string) bool {
	nonEmptyCount := 0
	rem := trimmed
	for {
		var line string
		if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
			line = rem[:nl]
			rem = rem[nl+1:]
		} else {
			line = rem
			rem = ""
		}
		lt := strings.TrimSpace(line)
		if lt != "" {
			if nonEmptyCount == 0 && (lt[0] != '{' || lt[len(lt)-1] != '}') {
				return false
			}
			nonEmptyCount++
		}
		if len(rem) == 0 {
			break
		}
	}
	if nonEmptyCount < minJSONLLines {
		return false
	}
	validObjects := 0
	invalidLines := 0
	maxInvalid := nonEmptyCount / 10
	rem = trimmed
	for {
		var line string
		if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
			line = rem[:nl]
			rem = rem[nl+1:]
		} else {
			line = rem
			rem = ""
		}
		lt := strings.TrimSpace(line)
		if lt != "" {
			if lt[0] != '{' || lt[len(lt)-1] != '}' || !validJSONString(lt) {
				invalidLines++
				if invalidLines > maxInvalid {
					return false
				}
			} else {
				validObjects++
			}
		}
		if len(rem) == 0 {
			break
		}
	}
	return validObjects >= minJSONLLines && float64(validObjects)/float64(nonEmptyCount) >= 0.9
}

func IsJSONLike(raw string) bool {
	if len(raw) == 0 || len(raw) > maxCrusherParseBytes {
		return false
	}
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false
	}
	first := trimmed[0]
	last := trimmed[len(trimmed)-1]
	if first != '{' && first != '[' {
		return false
	}
	if (first == '{' && last == '}') || (first == '[' && last == ']') {
		if validJSONString(trimmed) {
			return true
		}
	}
	if first == '{' {
		return isJSONLLike(trimmed)
	}
	return false
}

func CrushJSON(raw string, maxBytes int) (CrushedResult, bool) {
	return CrushJSONWithOptions(raw, CrushOptions{MaxBytes: maxBytes})
}

func CrushJSONWithOptions(raw string, opts CrushOptions) (CrushedResult, bool) {
	parsed := parseJSONInput(raw)
	if parsed == nil {
		return CrushedResult{}, false
	}

	rawBytes := len(raw)
	effectiveMax := opts.MaxBytes
	if effectiveMax <= 0 {
		effectiveMax = 6800
	}
	safeHead := opts.HeadItems
	if safeHead <= 0 {
		safeHead = 3
	}
	safeTail := opts.TailItems
	if safeTail <= 0 {
		safeTail = 2
	}
	safeAnom := opts.MaxAnomalyItems
	if safeAnom <= 0 {
		safeAnom = 8
	}

	totalEmitted := rawBytes
	if opts.EmittedRawBytes > rawBytes {
		totalEmitted = opts.EmittedRawBytes
	}

	var hint string
	if opts.SourceID != "" {
		if opts.CaptureTruncated {
			hint = fmt.Sprintf("Output exceeded capture limit; only first %dB of %dB captured/indexed as %s (tail truncated). Query captured prefix via ctx_search(queries: [...], sourceId: %q).",
				rawBytes, totalEmitted, opts.SourceID, opts.SourceID)
		} else {
			hint = fmt.Sprintf("Full raw %s (%dB) indexed as %s. Query via ctx_search(queries: [...], sourceId: %q).",
				strings.ToUpper(parsed.format), rawBytes, opts.SourceID, opts.SourceID)
		}
	}

	profiles := []crushProfile{
		{headItems: safeHead, tailItems: safeTail, maxAnomalyItems: safeAnom, nestedHead: minInt(3, safeHead), nestedTail: minInt(2, safeTail), nestedAnomalies: minInt(4, safeAnom), nestedArrayByteThreshold: 900, maxStringBytes: 280, maxSchemaKeys: 24, maxTopKeys: 40, maxObjKeys: 24, maxDepth: 4},
		{headItems: safeHead, tailItems: safeTail, maxAnomalyItems: safeAnom, nestedHead: minInt(2, safeHead), nestedTail: minInt(1, safeTail), nestedAnomalies: minInt(3, safeAnom), nestedArrayByteThreshold: 600, maxStringBytes: 160, maxSchemaKeys: 16, maxTopKeys: 28, maxObjKeys: 16, maxDepth: 3},
		{headItems: safeHead, tailItems: safeTail, maxAnomalyItems: safeAnom, nestedHead: minInt(2, safeHead), nestedTail: minInt(1, safeTail), nestedAnomalies: minInt(3, safeAnom), nestedArrayByteThreshold: 500, maxStringBytes: 160, maxSchemaKeys: 16, maxTopKeys: 24, maxObjKeys: 14, maxDepth: 3},
		{headItems: minInt(2, safeHead), tailItems: minInt(1, safeTail), maxAnomalyItems: minInt(3, safeAnom), nestedHead: 1, nestedTail: 1, nestedAnomalies: minInt(2, safeAnom), nestedArrayByteThreshold: 320, maxStringBytes: 100, maxSchemaKeys: 12, maxTopKeys: 14, maxObjKeys: 10, maxDepth: 2},
		{headItems: minInt(1, safeHead), tailItems: minInt(1, safeTail), maxAnomalyItems: minInt(2, safeAnom), nestedHead: 1, nestedTail: 0, nestedAnomalies: minInt(1, safeAnom), nestedArrayByteThreshold: 200, maxStringBytes: 64, maxSchemaKeys: 8, maxTopKeys: 8, maxObjKeys: 6, maxDepth: 2},
		{headItems: minInt(1, safeHead), tailItems: 0, maxAnomalyItems: minInt(1, safeAnom), nestedHead: 1, nestedTail: 0, nestedAnomalies: 0, nestedArrayByteThreshold: 120, maxStringBytes: 40, maxSchemaKeys: 5, maxTopKeys: 5, maxObjKeys: 4, maxDepth: 1},
	}

	var chosenText string
	var chosenStats CrushStats
	found := false
	for _, prof := range profiles {
		text, st := buildCrushedRoot(parsed, rawBytes, prof, hint)
		if len(text) <= effectiveMax {
			chosenText = text
			chosenStats = st
			found = true
			break
		}
	}

	if !found {
		formatName := "json_object"
		if parsed.format == "jsonl" {
			formatName = "jsonl"
		} else if parsed.isArray {
			formatName = "json_array"
		}
		minMap := map[string]any{
			"_crushed": true,
			"format":   formatName,
			"rawBytes": rawBytes,
		}
		if parsed.isArray {
			if arr, ok := parsed.data.([]any); ok {
				minMap["totalItems"] = len(arr)
			}
		} else if obj, ok := parsed.data.(map[string]any); ok {
			minMap["topLevelKeys"] = len(obj)
		}
		if opts.SourceID != "" {
			minMap["sourceId"] = opts.SourceID
		}
		candidates := []string{
			marshalNoEscape(minMap),
			marshalNoEscape(map[string]any{"_crushed": true, "rawBytes": rawBytes}),
			`{"_crushed":true}`,
			`{}`,
		}
		chosenText = ""
		for _, c := range candidates {
			if len(c) <= effectiveMax {
				chosenText = c
				break
			}
		}
		if chosenText == "" && effectiveMax >= 1 {
			chosenText = "0"
		}
		chosenStats = CrushStats{
			Format:          formatName,
			FallbackMinimal: true,
		}
		if arr, ok := parsed.data.([]any); ok && parsed.isArray {
			chosenStats.TotalItems = len(arr)
		} else if obj, ok := parsed.data.(map[string]any); ok {
			chosenStats.TopLevelKeys = len(obj)
		}
	}

	crushedBytes := len(chosenText)
	savedBytes := maxInt(0, rawBytes-crushedBytes)
	savingsPct := 0.0
	if rawBytes > 0 {
		savingsPct = math.Round((float64(savedBytes)/float64(rawBytes))*1000) / 10
	}
	chosenStats.SavedBytes = savedBytes
	chosenStats.SavingsPct = savingsPct

	return CrushedResult{
		Crushed:      true,
		Format:       parsed.format,
		Text:         chosenText,
		RawBytes:     rawBytes,
		CrushedBytes: crushedBytes,
		Stats:        chosenStats,
	}, true
}

func parseJSONInput(raw string) *parsedJSON {
	if len(raw) == 0 || len(raw) > maxCrusherParseBytes {
		return nil
	}
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	first := trimmed[0]
	last := trimmed[len(trimmed)-1]
	if first != '{' && first != '[' {
		return nil
	}

	if (first == '{' && last == '}') || (first == '[' && last == ']') {
		var parsed any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil && parsed != nil {
			switch v := parsed.(type) {
			case []any:
				return &parsedJSON{format: "json", data: v, isArray: true}
			case map[string]any:
				return &parsedJSON{format: "json", data: v, isArray: false}
			}
		}
	}

	if first == '{' {
		lines := strings.Split(trimmed, "\n")
		nonEmpty := make([]string, 0, len(lines))
		for _, line := range lines {
			lt := strings.TrimSpace(line)
			if lt != "" {
				nonEmpty = append(nonEmpty, lt)
			}
		}
		if len(nonEmpty) < minJSONLLines {
			return nil
		}
		firstLine := nonEmpty[0]
		if firstLine[0] != '{' || firstLine[len(firstLine)-1] != '}' {
			return nil
		}
		objects := make([]any, 0, len(nonEmpty))
		invalidLines := 0
		maxInvalid := len(nonEmpty) / 10
		for _, line := range nonEmpty {
			if line[0] != '{' || line[len(line)-1] != '}' {
				invalidLines++
				if invalidLines > maxInvalid {
					return nil
				}
				continue
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(line), &obj); err != nil || obj == nil {
				invalidLines++
				if invalidLines > maxInvalid {
					return nil
				}
				continue
			}
			objects = append(objects, obj)
		}
		if len(objects) >= minJSONLLines && float64(len(objects))/float64(len(nonEmpty)) >= 0.9 {
			return &parsedJSON{
				format:       "jsonl",
				data:         objects,
				isArray:      true,
				invalidLines: invalidLines,
			}
		}
	}

	return nil
}

type crushProfile struct {
	headItems                int
	tailItems                int
	maxAnomalyItems          int
	nestedHead               int
	nestedTail               int
	nestedAnomalies          int
	nestedArrayByteThreshold int
	maxStringBytes           int
	maxSchemaKeys            int
	maxTopKeys               int
	maxObjKeys               int
	maxDepth                 int
}

type crushContext struct {
	crushProfile
	rawBytes     int
	rootFormat   string
	invalidLines int
	hint         string
	stats        *CrushStats
}

func buildCrushedRoot(parsed *parsedJSON, rawBytes int, prof crushProfile, hint string) (string, CrushStats) {
	formatName := "json_object"
	if parsed.format == "jsonl" {
		formatName = "jsonl"
	} else if parsed.isArray {
		formatName = "json_array"
	}
	stats := CrushStats{Format: formatName}
	ctx := &crushContext{
		crushProfile: prof,
		rawBytes:     rawBytes,
		rootFormat:   formatName,
		invalidLines: parsed.invalidLines,
		hint:         hint,
		stats:        &stats,
	}

	var payload any
	if parsed.isArray {
		stats.CrushedArrays++
		arr, _ := parsed.data.([]any)
		payload = buildCrushedArrayNode(arr, ctx, 0, true)
	} else {
		obj, _ := parsed.data.(map[string]any)
		stats.TopLevelKeys = len(obj)
		compacted := compactObject(obj, ctx, 0)
		meta := map[string]any{
			"format":       "json_object",
			"rawBytes":     rawBytes,
			"topLevelKeys": len(obj),
		}
		if hint != "" {
			meta["hint"] = hint
		}
		compacted["_crushed"] = meta
		payload = compacted
	}

	return marshalNoEscape(payload), stats
}

type fieldInfo struct {
	types   map[string]bool
	present int
	nulls   int
}

type anomalyMatch struct {
	index  int
	score  int
	reason string
	item   any
}

func valueTypeName(v any) string {
	if v == nil {
		return "null"
	}
	switch v.(type) {
	case bool:
		return "boolean"
	case float64, int, int64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return "unknown"
	}
}

func isNonEmptyErrorVal(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		t := strings.TrimSpace(x)
		if t == "" || isCrBenignVal(t) || ((containsFoldASCII(t, "err") || containsFoldASCII(t, "fail") || containsFoldASCII(t, "except")) && crBenignErrRE.MatchString(t)) {
			return false
		}
		return true
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

func mightContainErrorWord(s string) bool {
	if len(s) < 3 || len(s) > 4000 {
		return false
	}
	if !containsFoldASCII(s, "err") && !containsFoldASCII(s, "fail") && !containsFoldASCII(s, "except") && !containsFoldASCII(s, "fatal") {
		return false
	}
	return crErrorValRE.MatchString(s) && !crBenignErrRE.MatchString(s)
}

func scoreItemAnomaly(item any, nonNullableKeys map[string]bool) (int, string, bool) {
	var reasons []string
	score := 0
	addReason := func(r string, pts int) {
		reasons = append(reasons, r)
		score += pts
	}

	var visit func(val any, depth int)
	visit = func(val any, depth int) {
		if val == nil {
			return
		}
		switch x := val.(type) {
		case string:
			if depth == 0 && mightContainErrorWord(x) {
				addReason("error_text", 6)
			}
		case []any:
			if depth >= 3 {
				return
			}
			limit := minInt(len(x), 15)
			for i := 0; i < limit; i++ {
				visit(x[i], depth+1)
			}
		case map[string]any:
			keys := sortedMapKeys(x)
			if len(keys) > maxScoredKeys {
				keys = keys[:maxScoredKeys]
			}
			for _, k := range keys {
				v := x[k]
				if depth == 0 && v == nil && nonNullableKeys[k] {
					addReason(fmt.Sprintf("unexpected_null(%s)", k), 5)
					continue
				}
				isStatus := isCrStatusKey(k)
				isCode := !isStatus && (k == "code" || k == "errCode" || k == "error_code")
				isOKBool := isCrOKBoolKey(k)
				isErrKey := isCrErrorKey(k)
				isLevel := isCrLevelKey(k)

				if isStatus {
					num := math.NaN()
					switch nv := v.(type) {
					case float64:
						num = nv
					case string:
						vt := strings.TrimSpace(nv)
						if isCrThreeDigits(vt) {
							if parsed, err := strconv.Atoi(vt); err == nil {
								num = float64(parsed)
							}
						}
					}
					if !math.IsNaN(num) && num >= 400 {
						addReason(fmt.Sprintf("%s=%d", k, int(num)), 10)
					}
				} else if isCode {
					switch cv := v.(type) {
					case float64:
						if cv >= 400 && cv < 600 {
							addReason(fmt.Sprintf("%s=%d", k, int(cv)), 8)
						}
					case string:
						vt := strings.TrimSpace(cv)
						if len(vt) >= 3 && isCrErrCodeStr(vt) {
							addReason(fmt.Sprintf("%s=%s", k, vt), 8)
						}
					}
				}

				if isOKBool {
					if b, ok := v.(bool); ok && !b {
						addReason(fmt.Sprintf("%s=false", k), 10)
					}
				}
				if isErrKey && isNonEmptyErrorVal(v) {
					addReason(k, 10)
				}
				if isLevel {
					if sv, ok := v.(string); ok {
						vt := strings.TrimSpace(sv)
						if len(vt) >= 3 && isCrLevelBadVal(vt) {
							addReason(fmt.Sprintf("%s=%s", k, vt), 10)
						}
					}
				}
				if sv, ok := v.(string); ok && !isErrKey && !isLevel && mightContainErrorWord(sv) {
					addReason(fmt.Sprintf("match(%s)", k), 6)
				}
				if depth < 3 {
					switch v.(type) {
					case map[string]any, []any:
						visit(v, depth+1)
					}
				}
			}
		}
	}

	visit(item, 0)
	if score == 0 {
		return 0, "", false
	}
	seen := make(map[string]bool, len(reasons))
	unique := make([]string, 0, minInt(4, len(reasons)))
	for _, r := range reasons {
		if !seen[r] {
			seen[r] = true
			unique = append(unique, r)
			if len(unique) >= 4 {
				break
			}
		}
	}
	return score, strings.Join(unique, ", "), true
}

func analyzeArray(arr []any, maxSchemaKeys int) (map[string]any, map[string]bool) {
	total := len(arr)
	typeCounts := make(map[string]int)
	fieldMap := make(map[string]*fieldInfo)
	objectCount := 0
	extraKeyCount := 0

	stride := 1
	if total > maxSinglePassItems {
		stride = (total + maxSinglePassItems - 1) / maxSinglePassItems
	}

	for i := 0; i < total; i += stride {
		item := arr[i]
		t := valueTypeName(item)
		typeCounts[t]++
		if obj, ok := item.(map[string]any); ok {
			objectCount++
			for _, k := range sortedMapKeys(obj) {
				info, exists := fieldMap[k]
				if !exists {
					if len(fieldMap) >= maxTrackedKeys {
						extraKeyCount++
						continue
					}
					info = &fieldInfo{types: make(map[string]bool)}
					fieldMap[k] = info
				}
				info.present++
				vt := valueTypeName(obj[k])
				info.types[vt] = true
				if vt == "null" {
					info.nulls++
				}
			}
		}
	}

	nonNullable := make(map[string]bool)
	if objectCount >= 5 {
		maxRareNulls := maxInt(2, int(float64(objectCount)*0.15))
		for k, info := range fieldMap {
			if isCrErrorKey(k) {
				continue
			}
			nonNull := info.present - info.nulls
			if float64(info.present)/float64(objectCount) >= 0.8 &&
				float64(nonNull)/float64(objectCount) >= 0.8 &&
				info.nulls >= 1 &&
				info.nulls <= maxRareNulls {
				nonNullable[k] = true
			}
		}
	}

	if objectCount == 0 {
		return map[string]any{"_elementTypes": typeCounts}, nonNullable
	}

	type kv struct {
		k    string
		info *fieldInfo
	}
	sorted := make([]kv, 0, len(fieldMap))
	for k, info := range fieldMap {
		sorted = append(sorted, kv{k: k, info: info})
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].info.present != sorted[j].info.present {
			return sorted[i].info.present > sorted[j].info.present
		}
		return sorted[i].k < sorted[j].k
	})

	shown := sorted
	if len(shown) > maxSchemaKeys {
		shown = shown[:maxSchemaKeys]
	}
	schema := make(map[string]any, len(shown)+1)
	for _, entry := range shown {
		typeNames := make([]string, 0, len(entry.info.types))
		for t := range entry.info.types {
			typeNames = append(typeNames, t)
		}
		sort.Strings(typeNames)
		typeStr := strings.Join(typeNames, "|")
		missing := maxInt(0, objectCount-entry.info.present)
		var notes []string
		if entry.info.nulls > 0 {
			notes = append(notes, fmt.Sprintf("null:%d", entry.info.nulls))
		}
		if missing > 0 {
			notes = append(notes, fmt.Sprintf("missing:%d", missing))
		}
		if len(notes) > 0 {
			schema[entry.k] = fmt.Sprintf("%s (%s)", typeStr, strings.Join(notes, ", "))
		} else {
			schema[entry.k] = typeStr
		}
	}
	omittedKeys := len(sorted) - len(shown) + extraKeyCount
	if omittedKeys > 0 {
		schema["..."] = fmt.Sprintf("+%d more keys", omittedKeys)
	}
	return schema, nonNullable
}

func findArrayAnomalies(arr []any, nonNullable map[string]bool, headCount, tailCount, maxAnomalyItems int) (int, []anomalyMatch) {
	if maxAnomalyItems <= 0 || len(arr) == 0 {
		return 0, nil
	}
	total := len(arr)
	var matches []anomalyMatch
	for i, item := range arr {
		score, reason, ok := scoreItemAnomaly(item, nonNullable)
		if !ok {
			continue
		}
		isMiddle := i >= headCount && i < total-tailCount
		if isMiddle {
			score++
		}
		matches = append(matches, anomalyMatch{
			index:  i,
			score:  score,
			reason: reason,
			item:   item,
		})
	}
	if len(matches) == 0 {
		return 0, nil
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].index < matches[j].index
	})
	totalAnom := len(matches)
	if len(matches) > maxAnomalyItems {
		matches = matches[:maxAnomalyItems]
	}
	sort.Slice(matches, func(i, j int) bool {
		return matches[i].index < matches[j].index
	})
	return totalAnom, matches
}

func buildCrushedArrayNode(arr []any, ctx *crushContext, depth int, isRoot bool) map[string]any {
	total := len(arr)
	hCount := minInt(ctx.headItems, total)
	tCount := minInt(ctx.tailItems, maxInt(0, total-hCount))

	schema, nonNullable := analyzeArray(arr, ctx.maxSchemaKeys)
	totalAnom, selected := findArrayAnomalies(arr, nonNullable, hCount, tCount, ctx.maxAnomalyItems)

	head := make([]any, 0, hCount)
	for i := 0; i < hCount; i++ {
		head = append(head, compactValue(arr[i], ctx, depth+1))
	}
	tail := make([]any, 0, tCount)
	tailStart := total - tCount
	for i := tailStart; i < total; i++ {
		tail = append(tail, compactValue(arr[i], ctx, depth+1))
	}

	anomalies := make([]map[string]any, 0, len(selected))
	shownIndices := make(map[int]bool, hCount+tCount+len(selected))
	for i := 0; i < hCount; i++ {
		shownIndices[i] = true
	}
	for i := tailStart; i < total; i++ {
		shownIndices[i] = true
	}
	for _, a := range selected {
		shownIndices[a.index] = true
		anomalies = append(anomalies, map[string]any{
			"index":  a.index,
			"reason": a.reason,
			"item":   compactValue(a.item, ctx, depth+1),
		})
	}
	omittedItems := maxInt(0, total-len(shownIndices))

	if isRoot {
		ctx.stats.TotalItems = total
		ctx.stats.KeptHead = len(head)
		ctx.stats.KeptTail = len(tail)
	}
	ctx.stats.KeptAnomalies += len(anomalies)
	ctx.stats.TotalAnomalies += totalAnom

	node := make(map[string]any, 10)
	if isRoot {
		node["_crushed"] = true
		node["format"] = ctx.rootFormat
		node["totalItems"] = total
		node["rawBytes"] = ctx.rawBytes
	} else {
		node["_crushedArray"] = true
		node["totalItems"] = total
	}
	node["schema"] = schema
	node["head"] = head
	if len(anomalies) > 0 {
		node["anomalies"] = anomalies
		if totalAnom > len(anomalies) {
			node["anomaliesTotal"] = totalAnom
		}
	}
	if len(tail) > 0 {
		node["tail"] = tail
	}
	if omittedItems > 0 {
		node["omittedItems"] = omittedItems
	}
	if isRoot && ctx.invalidLines > 0 {
		node["skippedInvalidLines"] = ctx.invalidLines
	}
	if isRoot && ctx.hint != "" {
		node["hint"] = ctx.hint
	}
	return node
}

func compactValue(val any, ctx *crushContext, depth int) any {
	if val == nil {
		return nil
	}
	switch x := val.(type) {
	case bool, float64, int, int64:
		return x
	case string:
		if len(x) > ctx.maxStringBytes {
			ctx.stats.CrushedStrings++
			suffix := fmt.Sprintf("... [truncated, %dB]", len(x))
			keep := maxInt(16, ctx.maxStringBytes-len(suffix))
			return utf8cap.Truncate(x, keep) + suffix
		}
		return x
	case []any:
		if depth >= ctx.maxDepth {
			ctx.stats.CrushedArrays++
			return fmt.Sprintf("[Array(%d)]", len(x))
		}
		needCrush := len(x) > ctx.nestedHead+ctx.nestedTail+2 ||
			(len(x) > 0 && estimateQuickBytes(x, ctx.nestedArrayByteThreshold+1) > ctx.nestedArrayByteThreshold)
		if needCrush && len(x) > 0 {
			ctx.stats.CrushedArrays++
			nestedCtx := *ctx
			nestedCtx.headItems = minInt(ctx.nestedHead, ctx.headItems)
			nestedCtx.tailItems = minInt(ctx.nestedTail, ctx.tailItems)
			nestedCtx.maxAnomalyItems = minInt(ctx.nestedAnomalies, ctx.maxAnomalyItems)
			nestedCtx.maxSchemaKeys = minInt(ctx.maxSchemaKeys, 16)
			return buildCrushedArrayNode(x, &nestedCtx, depth+1, false)
		}
		out := make([]any, len(x))
		for i, el := range x {
			out[i] = compactValue(el, ctx, depth+1)
		}
		return out
	case map[string]any:
		if depth >= ctx.maxDepth {
			ctx.stats.CrushedObjects++
			keys := sortedMapKeys(x)
			preview := keys
			more := ""
			if len(keys) > 5 {
				preview = keys[:5]
				more = ", ..."
			}
			if len(preview) > 0 {
				return fmt.Sprintf("[Object(%d keys: %s%s)]", len(keys), strings.Join(preview, ", "), more)
			}
			return fmt.Sprintf("[Object(%d keys)]", len(keys))
		}
		return compactObject(x, ctx, depth)
	default:
		return fmt.Sprint(x)
	}
}

func compactObject(obj map[string]any, ctx *crushContext, depth int) map[string]any {
	keys := sortedMapKeys(obj)
	maxKeys := ctx.maxObjKeys
	if depth == 0 {
		maxKeys = ctx.maxTopKeys
	}
	out := make(map[string]any, minInt(len(keys), maxKeys)+1)
	if len(keys) <= maxKeys {
		for _, k := range keys {
			out[k] = compactValue(obj[k], ctx, depth+1)
		}
		return out
	}

	ctx.stats.CrushedObjects++
	headCount := maxInt(2, maxKeys/2)
	tailCount := maxInt(1, minInt(2, maxKeys-headCount))
	anomalySlots := maxInt(0, maxKeys-headCount-tailCount)

	selected := make(map[string]bool, maxKeys)
	for i := 0; i < minInt(headCount, len(keys)); i++ {
		selected[keys[i]] = true
	}
	if anomalySlots > 0 {
		added := 0
		for i := headCount; i < len(keys)-tailCount && added < anomalySlots; i++ {
			k := keys[i]
			v := obj[k]
			isAnom := (isCrErrorKey(k) && isNonEmptyErrorVal(v)) ||
				(isCrOKBoolKey(k) && v == false)
			if !isAnom {
				_, _, isAnom = scoreItemAnomaly(v, nil)
			}
			if isAnom {
				selected[k] = true
				added++
			}
		}
	}
	for i := maxInt(headCount, len(keys)-tailCount); i < len(keys); i++ {
		selected[keys[i]] = true
	}
	for _, k := range keys {
		if selected[k] {
			out[k] = compactValue(obj[k], ctx, depth+1)
		}
	}
	omitted := len(keys) - len(selected)
	if omitted > 0 {
		out["_omittedKeys"] = omitted
	}
	return out
}

func estimateQuickBytes(val any, limit int) int {
	acc := 0
	var walk func(v any, d int)
	walk = func(v any, d int) {
		if acc >= limit {
			return
		}
		if v == nil {
			acc += 4
			return
		}
		switch x := v.(type) {
		case string:
			acc += len(x) + 2
		case bool, float64, int, int64:
			acc += 6
		case []any:
			if d > 4 {
				acc += 32
				return
			}
			acc += 2
			for _, el := range x {
				if acc >= limit {
					break
				}
				walk(el, d+1)
				acc++
			}
		case map[string]any:
			if d > 4 {
				acc += 32
				return
			}
			acc += 2
			for k, el := range x {
				if acc >= limit {
					break
				}
				acc += len(k) + 4
				walk(el, d+1)
			}
		}
	}
	walk(val, 0)
	return acc
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func marshalNoEscape(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(buf.String(), "\n")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
