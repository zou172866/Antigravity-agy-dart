package contexttools

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"unicode/utf8"

	"agy-dart/internal/mcp"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

type shedReply struct {
	fields         stablejson.Ordered
	structured     json.RawMessage
	structuredKind string
	isError        bool
	previewFn      func(string, int) string
}

func newShedReply(fields stablejson.Ordered) *shedReply {
	return &shedReply{fields: fields}
}

func (r *shedReply) Fit(b utf8cap.Budget) mcp.Payload {
	budget := int(b)
	if budget < 0 {
		budget = 0
	}

	fields := cloneOrdered(r.fields)
	structured := r.structured

	fits := func(txt string, st json.RawMessage) bool {
		needed := utf8cap.EscapedLen(txt)
		if len(st) > 0 {
			needed += len(st) + len(`,"structuredContent":`)
		}
		return needed <= budget
	}

	render := func() string {
		raw, err := fields.MarshalJSON()
		if err != nil {
			return "{}"
		}
		return string(raw)
	}

	text := render()
	if fits(text, structured) {
		return mcp.Payload{Text: text, IsError: r.isError, Structured: structured}
	}

	if len(structured) > 0 {
		if r.structuredKind != "" {
			mini, _ := json.Marshal(map[string]any{
				"kind":          r.structuredKind,
				"wireTruncated": true,
			})
			structured = json.RawMessage(mini)
			if fits(text, structured) {
				return mcp.Payload{Text: text, IsError: r.isError, Structured: structured}
			}
		}
		structured = nil
		if fits(text, nil) {
			return mcp.Payload{Text: text, IsError: r.isError}
		}
	}

	origCheckpoint := cloneCheckpoint(getFieldCheckpoint(fields))
	if origCheckpoint != nil {
		setField(&fields, "wireTruncated", true)
		for _, arrKey := range []string{"recentEvents", "recentSources"} {
			for popFieldSlice(&fields, arrKey) {
				text = render()
				if fits(text, nil) {
					return mcp.Payload{Text: text, IsError: r.isError}
				}
			}
		}
		for sliceLen(getFieldVal(fields, "openTasks")) > 1 {
			if !popFieldSlice(&fields, "openTasks") {
				break
			}
			text = render()
			if fits(text, nil) {
				return mcp.Payload{Text: text, IsError: r.isError}
			}
		}
		if cp := getFieldCheckpoint(fields); cp != nil {
			compactCheckpointForBudget(cp, func() bool {
				setField(&fields, "sessionCheckpoint", cp)
				text = render()
				return !fits(text, nil)
			})
			text = render()
			if fits(text, nil) {
				return mcp.Payload{Text: text, IsError: r.isError}
			}
		}
	}

	sourceID, _ := getFieldVal(fields, "sourceId").(string)
	truncSuffix := "\n... [wire-capped <=8.8 KB]"
	if sourceID != "" {
		truncSuffix = fmt.Sprintf("\n... [wire-capped <=8.8 KB; use ctx_search(sourceId: %q)]", sourceID)
	}
	isCrushed, _ := getFieldVal(fields, "crushedJson").(bool)

	stringKeys := collectStringKeysForShed(fields)
	for _, key := range stringKeys {
		text = render()
		if fits(text, nil) {
			return mcp.Payload{Text: text, IsError: r.isError}
		}
		origVal, _ := getFieldVal(fields, key).(string)
		if key == "output" && isCrushed {
			var parsed any
			if json.Unmarshal([]byte(origVal), &parsed) == nil && parsed != nil {
				compact := marshalNoEscape(parsed)
				setField(&fields, "output", compact)
				if hasField(fields, "returnedBytes") {
					setField(&fields, "returnedBytes", len(compact))
				}
				setField(&fields, "wireTruncated", true)
				text = render()
				if fits(text, nil) {
					return mcp.Payload{Text: text, IsError: r.isError}
				}
			}
			minCrushed := map[string]any{"_crushed": true}
			if rb, ok := getFieldVal(fields, "rawBytes").(int); ok && rb > 0 {
				minCrushed["rawBytes"] = rb
			}
			if sourceID != "" {
				minCrushed["sourceId"] = sourceID
			}
			fallbackOut := marshalNoEscape(minCrushed)
			setField(&fields, "output", fallbackOut)
			if hasField(fields, "returnedBytes") {
				setField(&fields, "returnedBytes", len(fallbackOut))
			}
			setField(&fields, "wireTruncated", true)
			continue
		}

		preview := utf8cap.Truncate
		if (key == "output" || key == "content") && r.previewFn != nil {
			preview = r.previewFn
		}
		best := binarySearchWireString(origVal, truncSuffix, preview, func(cand string) bool {
			setField(&fields, key, cand)
			if hasField(fields, "returnedBytes") {
				setField(&fields, "returnedBytes", len(cand))
			}
			setField(&fields, "wireTruncated", true)
			return fits(render(), nil)
		})
		setField(&fields, key, best)
		if hasField(fields, "returnedBytes") {
			setField(&fields, "returnedBytes", len(best))
		}
		setField(&fields, "wireTruncated", true)
	}

	text = render()
	if fits(text, nil) {
		return mcp.Payload{Text: text, IsError: r.isError}
	}

	for {
		arrKey := longestSliceField(fields)
		if arrKey == "" {
			break
		}
		setField(&fields, "wireTruncated", true)
		for popFieldSlice(&fields, arrKey) {
			if arrKey == "userConstraints" {
				setField(&fields, "userConstraintsOmitted", true)
				if !hasField(fields, "userConstraintLookup") {
					setField(&fields, "userConstraintLookup", "Use ctx_search with a known instruction term before acting.")
				}
			}
			if (arrKey == "hits" || arrKey == "chunks") && hasField(fields, "returned") {
				setField(&fields, "returned", sliceLen(getFieldVal(fields, arrKey)))
			}
			text = render()
			if fits(text, nil) {
				return mcp.Payload{Text: text, IsError: r.isError}
			}
		}
		text = render()
		if fits(text, nil) {
			return mcp.Payload{Text: text, IsError: r.isError}
		}
	}

	minimal := buildMinimalFallback(fields, origCheckpoint)
	rawMin, _ := minimal.MarshalJSON()
	if fits(string(rawMin), nil) {
		return mcp.Payload{Text: string(rawMin), IsError: r.isError}
	}

	if origCheckpoint != nil {
		delField(&minimal, "stats")
		if rawMin, _ = minimal.MarshalJSON(); fits(string(rawMin), nil) {
			return mcp.Payload{Text: string(rawMin), IsError: r.isError}
		}
		setField(&minimal, "sessionCheckpoint", buildCompactCheckpointSummary(origCheckpoint, 3, 48, true))
		if rawMin, _ = minimal.MarshalJSON(); fits(string(rawMin), nil) {
			return mcp.Payload{Text: string(rawMin), IsError: r.isError}
		}
		setField(&minimal, "sessionCheckpoint", buildCompactCheckpointSummary(origCheckpoint, 0, 0, true))
		if rawMin, _ = minimal.MarshalJSON(); fits(string(rawMin), nil) {
			return mcp.Payload{Text: string(rawMin), IsError: r.isError}
		}
	}

	finalText := utf8cap.TruncateEscaped(string(rawMin), utf8cap.Budget(budget))
	return mcp.Payload{Text: finalText, IsError: r.isError}
}

func buildMinimalFallback(fields stablejson.Ordered, cp *store.SessionCheckpoint) stablejson.Ordered {
	var min stablejson.Ordered
	if receipt, ok := getFieldVal(fields, "executionReceipt").(string); ok && receipt != "" {
		min = append(min, stablejson.Field{Key: "executionReceipt", Value: receipt})
	}
	if sid, ok := getFieldVal(fields, "sessionId").(string); ok && sid != "" {
		min = append(min, stablejson.Field{Key: "sessionId", Value: utf8cap.Truncate(sid, 128)})
	}
	if src, ok := getFieldVal(fields, "sourceId").(string); ok && src != "" {
		min = append(min, stablejson.Field{Key: "sourceId", Value: src})
	}
	if hasField(fields, "ok") {
		min = append(min, stablejson.Field{Key: "ok", Value: getFieldVal(fields, "ok")})
	}
	if hasField(fields, "exitCode") {
		min = append(min, stablejson.Field{Key: "exitCode", Value: getFieldVal(fields, "exitCode")})
	}
	if st := getFieldVal(fields, "stats"); st != nil {
		min = append(min, stablejson.Field{Key: "stats", Value: st})
	}
	omitted, _ := getFieldVal(fields, "userConstraintsOmitted").(bool)
	if omitted || sliceLen(getFieldVal(fields, "userConstraints")) > 0 {
		min = append(min, stablejson.Field{Key: "userConstraintsOmitted", Value: true})
		lookup, _ := getFieldVal(fields, "userConstraintLookup").(string)
		if lookup == "" {
			lookup = "Use ctx_resume or search for the original instruction before acting."
		}
		min = append(min, stablejson.Field{Key: "userConstraintLookup", Value: lookup})
	}
	if cp != nil {
		min = append(min, stablejson.Field{Key: "sessionCheckpoint", Value: buildCompactCheckpointSummary(cp, 5, 80, false)})
	}
	min = append(min, stablejson.Field{Key: "wireTruncated", Value: true})
	return min
}

func binarySearchWireString(raw, suffix string, preview func(string, int) string, fits func(string) bool) string {
	if fits(raw) {
		return raw
	}
	if len(raw) == 0 {
		return ""
	}
	lo := 0
	hi := len(raw)
	best := ""
	for lo <= hi {
		mid := (lo + hi) / 2
		cand := preview(raw, mid) + suffix
		if fits(cand) {
			best = cand
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best == "" && fits(suffix) {
		return suffix
	}
	if best == "" {
		return ""
	}
	return best
}

func collectStringKeysForShed(fields stablejson.Ordered) []string {
	protected := map[string]bool{
		"sessionId":        true,
		"sourceId":         true,
		"executionReceipt": true,
	}
	preferred := map[string]int{
		"output":  0,
		"content": 1,
		"summary": 2,
		"brief":   3,
		"snippet": 4,
		"text":    5,
		"error":   6,
	}
	type item struct {
		key string
		pri int
		len int
	}
	var items []item
	for _, f := range fields {
		if protected[f.Key] {
			continue
		}
		s, ok := f.Value.(string)
		if !ok || len(s) == 0 {
			continue
		}
		pri, hasPri := preferred[f.Key]
		if !hasPri {
			pri = 999
		}
		items = append(items, item{key: f.Key, pri: pri, len: len(s)})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].pri != items[j].pri {
			return items[i].pri < items[j].pri
		}
		if items[i].len != items[j].len {
			return items[i].len > items[j].len
		}
		return items[i].key < items[j].key
	})
	keys := make([]string, len(items))
	for i, it := range items {
		keys[i] = it.key
	}
	return keys
}

func cloneOrdered(in stablejson.Ordered) stablejson.Ordered {
	out := make(stablejson.Ordered, len(in))
	copy(out, in)
	return out
}

func hasField(fields stablejson.Ordered, key string) bool {
	for _, f := range fields {
		if f.Key == key {
			return true
		}
	}
	return false
}

func getFieldVal(fields stablejson.Ordered, key string) any {
	for _, f := range fields {
		if f.Key == key {
			return f.Value
		}
	}
	return nil
}

func setField(fields *stablejson.Ordered, key string, val any) {
	for i := range *fields {
		if (*fields)[i].Key == key {
			(*fields)[i].Value = val
			return
		}
	}
	*fields = append(*fields, stablejson.Field{Key: key, Value: val})
}

func delField(fields *stablejson.Ordered, key string) {
	for i := range *fields {
		if (*fields)[i].Key == key {
			*fields = append((*fields)[:i], (*fields)[i+1:]...)
			return
		}
	}
}

func sliceLen(v any) int {
	if v == nil {
		return 0
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice {
		return 0
	}
	return rv.Len()
}

func popFieldSlice(fields *stablejson.Ordered, key string) bool {
	for i := range *fields {
		if (*fields)[i].Key != key || (*fields)[i].Value == nil {
			continue
		}
		rv := reflect.ValueOf((*fields)[i].Value)
		if rv.Kind() != reflect.Slice || rv.Len() == 0 {
			return false
		}
		(*fields)[i].Value = rv.Slice(0, rv.Len()-1).Interface()
		return true
	}
	return false
}

func longestSliceField(fields stablejson.Ordered) string {
	bestKey := ""
	bestBytes := 0
	for _, f := range fields {
		if f.Value == nil {
			continue
		}
		rv := reflect.ValueOf(f.Value)
		if rv.Kind() != reflect.Slice || rv.Len() == 0 {
			continue
		}
		b, err := json.Marshal(f.Value)
		if err != nil {
			continue
		}
		if len(b) > bestBytes {
			bestBytes = len(b)
			bestKey = f.Key
		}
	}
	return bestKey
}

func getFieldCheckpoint(fields stablejson.Ordered) *store.SessionCheckpoint {
	v := getFieldVal(fields, "sessionCheckpoint")
	if v == nil {
		return nil
	}
	switch cp := v.(type) {
	case *store.SessionCheckpoint:
		return cp
	case store.SessionCheckpoint:
		c := cp
		return &c
	}
	return nil
}

func cloneCheckpoint(cp *store.SessionCheckpoint) *store.SessionCheckpoint {
	if cp == nil {
		return nil
	}
	out := *cp
	if cp.ModifiedFiles != nil {
		out.ModifiedFiles = append([]string(nil), cp.ModifiedFiles...)
	}
	if cp.LastTest != nil {
		t := *cp.LastTest
		out.LastTest = &t
	}
	if cp.LastBuild != nil {
		b := *cp.LastBuild
		out.LastBuild = &b
	}
	return &out
}

func buildCompactCheckpointSummary(cp *store.SessionCheckpoint, maxFiles, maxPathBytes int, minimalSlots bool) *store.SessionCheckpoint {
	if cp == nil {
		return nil
	}
	out := &store.SessionCheckpoint{
		Worktree:          cp.Worktree,
		ModifiedFileCount: cp.ModifiedFileCount,
		UpdatedAt:         cp.UpdatedAt,
	}
	if maxFiles > 0 && len(cp.ModifiedFiles) > 0 {
		n := minInt(maxFiles, len(cp.ModifiedFiles))
		out.ModifiedFiles = make([]string, n)
		for i := 0; i < n; i++ {
			out.ModifiedFiles[i] = shortenTailPath(cp.ModifiedFiles[i], maxPathBytes)
		}
	} else {
		out.ModifiedFiles = []string{}
	}
	if cp.LastTest != nil {
		out.LastTest = compactSlot(cp.LastTest, minimalSlots)
	}
	if cp.LastBuild != nil {
		out.LastBuild = compactSlot(cp.LastBuild, minimalSlots)
	}
	return out
}

func compactSlot(slot *store.VerificationSlot, minimal bool) *store.VerificationSlot {
	if slot == nil {
		return nil
	}
	s := *slot
	if minimal {
		s.FailureExcerpt = ""
		s.Summary = ""
		s.Command = utf8cap.Truncate(s.Command, 64)
	} else {
		s.FailureExcerpt = utf8cap.Truncate(s.FailureExcerpt, 160)
		s.Summary = utf8cap.Truncate(s.Summary, 160)
	}
	return &s
}

func compactCheckpointForBudget(cp *store.SessionCheckpoint, isOver func() bool) {
	if cp == nil || !isOver() {
		return
	}
	for _, slot := range []*store.VerificationSlot{cp.LastTest, cp.LastBuild} {
		if slot != nil {
			slot.FailureExcerpt = ""
			slot.Summary = ""
			if !isOver() {
				return
			}
		}
	}
	for len(cp.ModifiedFiles) > 5 && isOver() {
		cp.ModifiedFiles = cp.ModifiedFiles[:len(cp.ModifiedFiles)-1]
	}
	for i, p := range cp.ModifiedFiles {
		if !isOver() {
			return
		}
		cp.ModifiedFiles[i] = shortenTailPath(p, 64)
	}
	for len(cp.ModifiedFiles) > 0 && isOver() {
		cp.ModifiedFiles = cp.ModifiedFiles[:len(cp.ModifiedFiles)-1]
	}
}

func shortenTailPath(p string, maxBytes int) string {
	if maxBytes <= 0 || len(p) <= maxBytes {
		return p
	}
	if maxBytes <= 4 {
		return utf8cap.Truncate(p, maxBytes)
	}
	keep := maxBytes - 3
	start := len(p) - keep
	for start < len(p) && !utf8.RuneStart(p[start]) {
		start++
	}
	return "..." + p[start:]
}
