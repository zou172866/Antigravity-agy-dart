package fasttools

import (
	"container/list"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
	"unsafe"

	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/outline"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/slice"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

const (
	maxOutlines         = 40
	maxSliceFiles       = 30
	outlineCacheVersion = "go-v2"
	maxOutlineL1Entries = 128
	maxReadCacheBytes   = 4 * 1024 * 1024
	maxSliceCacheFileB  = 256 * 1024
	maxOutlineReadBytes = 10 * 1024 * 1024
)

type readSlicesArgs struct {
	Cwd        string                  `json:"cwd"`
	Outlines   mcp.HostArray[string]   `json:"outlines"`
	Slices     mcp.HostArray[sliceArg] `json:"slices"`
	LineRanges mcp.HostArray[string]   `json:"lineRanges"`
	Mode       string                  `json:"mode"`
	Symbols    mcp.HostArray[string]   `json:"symbols"`
	MaxChars   *int                    `json:"maxChars"`
}

type sliceArg struct {
	Path   string   `json:"path"`
	Ranges [][2]int `json:"ranges"`
}

// The requested filename selects the parser, even for aliases of the same file.
type outlineStamp struct {
	index.FileStamp
	name string
}

type readEntry[S comparable, V any] struct {
	key   string
	stamp S
	value V
	bytes int
}

// The two caches have separate budgets. Entries are immutable after insertion,
// so a caller may keep using a value after it is evicted.
type readCache[S comparable, V any] struct {
	mu         sync.Mutex
	order      list.List
	items      map[string]*list.Element
	bytes      int
	maxEntries int
}

func newReadCache[S comparable, V any](maxEntries int) *readCache[S, V] {
	return &readCache[S, V]{maxEntries: maxEntries, items: make(map[string]*list.Element)}
}

func (c *readCache[S, V]) get(key string, stamp S) *V {
	c.mu.Lock()
	defer c.mu.Unlock()
	el := c.items[key]
	if el == nil {
		return nil
	}
	it := el.Value.(*readEntry[S, V])
	if it.stamp != stamp {
		c.removeLocked(el)
		return nil
	}
	c.order.MoveToBack(el)
	return &it.value
}

func (c *readCache[S, V]) removeLocked(el *list.Element) {
	it := c.order.Remove(el).(*readEntry[S, V])
	delete(c.items, it.key)
	c.bytes -= it.bytes
}

func (c *readCache[S, V]) put(key string, stamp S, value V, cost int) {
	cost += len(key) + int(unsafe.Sizeof(readEntry[S, V]{})+unsafe.Sizeof(list.Element{}))
	if cost > maxReadCacheBytes {
		return
	}
	it := &readEntry[S, V]{key, stamp, value, cost}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.items[key]; el != nil {
		c.bytes -= el.Value.(*readEntry[S, V]).bytes
		el.Value = it
		c.order.MoveToBack(el)
	} else {
		c.items[key] = c.order.PushBack(it)
	}
	c.bytes += cost
	for c.bytes > maxReadCacheBytes || (c.maxEntries > 0 && c.order.Len() > c.maxEntries) {
		c.removeLocked(c.order.Front())
	}
}

func (c *readCache[S, V]) invalidate(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.items[key]; el != nil {
		c.removeLocked(el)
	}
}

type cachedOutline struct {
	lineCount int
	encoding  string
	symbols   []outline.Symbol
}

type cachedSlice struct {
	encoding string
	text     string // Lines, when requested, are slices of this same decoded text.
	lines    []string
}

var (
	outlineL1 = newReadCache[outlineStamp, cachedOutline](maxOutlineL1Entries)
	sliceL1   = newReadCache[index.FileStamp, cachedSlice](0)
)

// Name and Kind can refer to substrings of the whole source. Cache just
// their text in one allocation per sibling list. Signatures and details
// are built separately by the extractors. Estimate retained bytes during the walk.
func prepareCachedSymbols(syms []outline.Symbol) int {
	cost := cap(syms) * int(unsafe.Sizeof(outline.Symbol{}))
	var b strings.Builder
	n := 0
	for i := range syms {
		cost += len(syms[i].Signature) + len(syms[i].Detail)
		n += len(syms[i].Name) + len(syms[i].Kind)
	}
	b.Grow(n)
	for i := range syms {
		s := &syms[i]
		start := b.Len()
		b.WriteString(s.Name)
		b.WriteString(s.Kind)
		fields := b.String()[start:]
		s.Name, s.Kind = fields[:len(s.Name)], fields[len(s.Name):]
		if len(s.Children) > 0 {
			cost += prepareCachedSymbols(s.Children)
		}
	}
	return cost + n
}

func putOutlineL1(key string, stamp outlineStamp, lineCount int, encoding string, syms []outline.Symbol) {
	cost := prepareCachedSymbols(syms) + len(stamp.name)
	outlineL1.put(key, stamp, cachedOutline{lineCount, encoding, syms}, cost)
}

func putSliceL1(key string, stamp index.FileStamp, encoding, text string, lines []string) {
	if len(text) > maxSliceCacheFileB {
		return
	}
	cost := len(text) + cap(lines)*int(unsafe.Sizeof(""))
	sliceL1.put(key, stamp, cachedSlice{encoding, text, lines}, cost)
}

func invalidateFileL1(absPath string) {
	key := normalizeCacheKey(absPath)
	outlineL1.invalidate(key)
	sliceL1.invalidate(key)
}

func newReadSlicesTool(d Deps) mcp.Tool {
	return mcp.Tool{
		Name:        "read_slices",
		Description: "Outline/skeleton files, symbols, or lineRanges 'p:1-5' (cwd; <=8800)",
		Schema:      readSlicesSchema(),
		Timeout:     d.Budget,
		Call: func(ctx context.Context, c mcp.Call) mcp.Reply {
			return runReadSlices(ctx, d, c)
		},
	}
}

func runReadSlices(ctx context.Context, d Deps, c mcp.Call) mcp.Reply {
	reply, _ := runReadSlicesOutcome(ctx, d, c)
	return reply
}

func runReadSlicesOutcome(ctx context.Context, d Deps, c mcp.Call) (mcp.Reply, bool) {
	var args readSlicesArgs
	if err := json.Unmarshal(c.Args, &args); err != nil {
		return mcp.Errorf("Error: invalid read_slices arguments (%v).", err), true
	}
	if len(args.LineRanges) > maxSliceFiles {
		return mcp.Errorf("Error: limits exceeded (max %d lineRanges entries per call).", maxSliceFiles), true
	}
	if len(args.Symbols) > maxSliceFiles {
		return mcp.Errorf("Error: limits exceeded (max %d symbols entries per call).", maxSliceFiles), true
	}

	outlineMode := strings.ToLower(strings.TrimSpace(args.Mode))
	if outlineMode == "" {
		outlineMode = "outline"
	}
	if outlineMode != "outline" && outlineMode != "skeleton" {
		return mcp.Errorf("Error: invalid mode %q (expected 'outline' or 'skeleton').", args.Mode), true
	}

	parsedSymbols := make([]symbolSpec, 0, len(args.Symbols))
	for i, spec := range args.Symbols {
		parsed, err := parseSymbolSpec(spec)
		if err != nil {
			return mcp.Errorf("Error in symbols[%d]: %v", i, err), true
		}
		parsedSymbols = append(parsedSymbols, parsed)
	}

	parsedSlices := make([]slice.Request, 0, len(args.Slices)+len(args.LineRanges))
	for _, sa := range args.Slices {
		ranges := make([]slice.Range, 0, len(sa.Ranges))
		for _, r := range sa.Ranges {
			ranges = append(ranges, slice.Range{Start: r[0], End: r[1]})
		}
		parsedSlices = append(parsedSlices, slice.Request{
			Path:   sa.Path,
			Ranges: ranges,
		})
	}
	for i, spec := range args.LineRanges {
		p, ranges, err := slice.ParseLineRangeSpec(spec)
		if err != nil {
			return mcp.Errorf("Error in lineRanges[%d]: %v", i, err), true
		}
		parsedSlices = append(parsedSlices, slice.Request{
			Path:   p,
			Ranges: ranges,
		})
	}

	if len(args.Outlines) == 0 && len(parsedSlices) == 0 && len(parsedSymbols) == 0 {
		return mcp.Errorf("Error: provide at least one entry in 'outlines', 'slices', 'lineRanges', or 'symbols'."), true
	}
	if len(args.Outlines) > maxOutlines || len(parsedSlices) > maxSliceFiles {
		return mcp.Errorf("Error: limits exceeded (max %d outlines and %d slice files per call).", maxOutlines, maxSliceFiles), true
	}

	root, confirmed, err := d.resolveWorkspace(ctx, c, args.Cwd, false)
	if err != nil {
		return mcp.Errorf("Error: %v", err), true
	}
	cfg := d.currentConfig()
	if confirmed {
		cfg = d.currentConfigFor(string(root.Logical()))
	}
	maxChars := clampIntPtr(args.MaxChars, 8500, 1000, defaultInlineCap)
	denySensitive := denySensitiveFor(cfg)
	guardReason := cfg.SensitiveFileGuardReason()
	useOutlineDB := cfg.OutlineDB
	sessID := d.sessionID(c, root)

	var ws *index.Workspace
	if d.Pool != nil {
		ws = d.Pool.Get(root.Real())
	}

	seen := make(map[string]bool)
	var measuredNames []string
	recordMeasured := func(key string, sz int64, rel string) {
		if sz > 0 && rel != "" && len(measuredNames) < 4 && !seen[key] {
			seen[key] = true
			measuredNames = append(measuredNames, rel)
		}
	}

	var sections []string
	var successCount, failCount int

	if len(args.Outlines) > 0 {
		poolBudget := maxChars - (len(args.Outlines)-1)*2
		if len(parsedSlices) > 0 || len(parsedSymbols) > 0 {
			poolBudget = max(600, maxChars*55/100)
		}
		// A single file already has its final budget. Across files we need
		// the rendered lengths to redistribute unused space.
		initialBudget := defaultInlineCap
		if len(args.Outlines) == 1 {
			initialBudget = poolBudget
		}
		results := make([]singleOutlineResult, len(args.Outlines))
		wants := make([]int, len(results))
		var wg sync.WaitGroup
		for i, p := range args.Outlines {
			wg.Go(func() {
				r := outlineOneFile(d, root, ws, p, denySensitive, guardReason, useOutlineDB, outlineMode)
				if r.ok {
					r.preview = r.render(outlineMode, initialBudget)
				}
				wants[i] = utf8cap.EscapedLen(r.preview)
				results[i] = r
			})
		}
		wg.Wait()

		allocs := utf8cap.WaterFill(wants, poolBudget)
		for i, r := range results {
			if r.ok {
				successCount++
				recordMeasured(r.cacheKey, r.stamp.Size, r.relPath)
				if wants[i] > allocs[i] {
					r.preview = r.render(outlineMode, max(160, allocs[i]))
				}
			} else {
				failCount++
			}
			sections = append(sections, r.preview)
		}
	}

	sliceSectionStart := len(sections)

	if count := len(parsedSlices) + len(parsedSymbols); count > 0 {
		type sliceResult struct {
			blocks   []string
			key, rel string
			size     int64
			ok, fail int
		}
		results := make([]sliceResult, count)
		var wg sync.WaitGroup
		for i, req := range parsedSlices {
			wg.Go(func() {
				req.Root, req.DenySensitive = root, denySensitive
				r := &results[i]
				r.blocks, r.key, r.size, r.rel = readOneSlice(ws, req)
				if r.key != "" {
					r.ok = 1
				} else {
					r.fail = 1
				}
			})
		}
		wg.Wait()
		for i, spec := range parsedSymbols {
			wg.Go(func() {
				r := &results[len(parsedSlices)+i]
				r.blocks, r.key, r.size, r.rel, r.ok, r.fail = readOneSymbolSpec(d, root, ws, spec, denySensitive, guardReason, useOutlineDB)
			})
		}
		wg.Wait()
		// Keep the event's file list in the same order as the reply.
		for _, r := range results {
			sections = append(sections, r.blocks...)
			recordMeasured(r.key, r.size, r.rel)
			successCount += r.ok
			failCount += r.fail
		}
	}

	var modeParts []string
	if len(args.Outlines) > 0 {
		modeParts = append(modeParts, outlineMode)
	}
	if len(parsedSlices) > 0 {
		modeParts = append(modeParts, "slice")
	}
	if len(parsedSymbols) > 0 {
		modeParts = append(modeParts, "symbol")
	}
	modeKey := strings.Join(modeParts, "+")

	customFits := make([]func(int) string, len(sections))
	for i := sliceSectionStart; i < len(sections); i++ {
		sec := sections[i]
		customFits[i] = func(alloc int) string {
			return fitToolText(sec, alloc, alloc, true, false)
		}
	}

	allFailed := failCount > 0 && successCount == 0
	return d.eventReply(c, store.Event{
		SessionID: sessID,
		Worktree:  string(root.Real()),
		Kind:      "fast_read",
		Tool:      "read_slices",
		Key:       modeKey,
		Path:      utf8cap.Truncate(strings.Join(measuredNames, ", "), 120),
		OK:        !allFailed,
	}, func(b utf8cap.Budget) mcp.Payload {
		text := fitSectionsWaterFillCustom(sections, customFits, maxChars, b, "\n\n")
		return mcp.Payload{Text: text}
	}), allFailed
}

type singleOutlineResult struct {
	cachedOutline
	ok       bool
	relPath  string
	safePath pathutil.SafePath
	cacheKey string
	stamp    index.FileStamp
	data     []byte
	preview  string
}

func loadOutlineSourceText(ws *index.Workspace, sp pathutil.SafePath) ([]byte, string, error) {
	if rec, data, ok := ws.ReadFreshByRel(sp.Rel()); ok {
		return data, rec.Encoding, nil
	}
	b, rErr := os.ReadFile(string(sp.Real()))
	if rErr != nil {
		return nil, "", rErr
	}
	dec, decErr := utf8cap.DecodeText(b)
	if decErr != nil {
		return nil, "", decErr
	}
	return dec.Data, dec.Encoding, nil
}

func (r *singleOutlineResult) render(mode string, budget int) string {
	if mode == "skeleton" {
		return outline.RenderSkeletonWithEncoding(r.relPath, r.encoding, r.data, r.symbols, utf8cap.Budget(budget))
	}
	return outline.RenderWithEncoding(r.relPath, r.encoding, r.lineCount, r.symbols, utf8cap.Budget(budget))
}

func outlineOneFile(d Deps, root pathutil.ConfirmedRoot, ws *index.Workspace, rawPath string, denySensitive bool, guardReason string, useOutlineDB bool, mode string) singleOutlineResult {
	sp, err := root.ResolveSafe(rawPath)
	if err != nil {
		rel := filepath.ToSlash(rawPath)
		return singleOutlineResult{relPath: rel, preview: fmt.Sprintf("## Outline: %s\nERROR: %v", rel, err)}
	}
	rel := sp.Rel()
	if denySensitive && (security.IsSensitivePath(rel) || security.IsSensitivePath(string(sp.Real()))) {
		return singleOutlineResult{relPath: rel, safePath: sp, preview: fmt.Sprintf("## Outline: %s\nERROR: blocked sensitive file because %s", rel, guardReason)}
	}
	st, sErr := os.Stat(string(sp.Real()))
	if sErr != nil {
		return singleOutlineResult{relPath: rel, safePath: sp, preview: fmt.Sprintf("## Outline: %s\nERROR: %v", rel, sErr)}
	}
	if !st.Mode().IsRegular() {
		return singleOutlineResult{relPath: rel, safePath: sp, preview: fmt.Sprintf("## Outline: %s\nERROR: not a regular file", rel)}
	}
	if st.Size() > maxOutlineReadBytes {
		return singleOutlineResult{relPath: rel, safePath: sp, preview: fmt.Sprintf("## Outline: %s\nERROR: file exceeds 10 MiB outline limit", rel)}
	}

	ck := normalizeCacheKey(string(sp.Real()))
	stamp := outlineStamp{index.Stamp(string(sp.Real()), st), filepath.Base(rel)}
	stat := store.FileStat{MtimeMs: float64(st.ModTime().UnixMilli()), FileSize: st.Size()}
	res := singleOutlineResult{relPath: rel, safePath: sp, cacheKey: ck, stamp: stamp.FileStamp}
	var cached bool
	var db *store.DB
	var version string
	if hit := outlineL1.get(ck, stamp); hit != nil {
		res.cachedOutline, cached = *hit, true
	} else if useOutlineDB && d.Store != nil {
		if opened, dbErr := d.Store(); dbErr == nil && opened != nil {
			db = opened
			// The database stores coarse mtimes. Check the full stamp before reuse.
			version = fmt.Sprintf("%s:%d:%d:%s", outlineCacheVersion, stamp.ModTime, stamp.ChangeTime, stamp.name)
			raw, lines, ok := db.GetOutline(sp.Real(), stat, version)
			if ok && json.Unmarshal(raw, &res.symbols) == nil {
				res.lineCount, res.encoding, cached = lines, "utf-8", true
				putOutlineL1(ck, stamp, lines, res.encoding, res.symbols)
			}
		}
	}

	if !cached || mode == "skeleton" {
		if hit := sliceL1.get(ck, res.stamp); hit != nil {
			res.data, res.encoding = []byte(hit.text), hit.encoding
		} else {
			res.data, res.encoding, err = loadOutlineSourceText(ws, sp)
			if err != nil {
				label := "Outline"
				if cached {
					label = "Skeleton"
				}
				return singleOutlineResult{relPath: rel, safePath: sp, preview: fmt.Sprintf("## %s: %s\nERROR: %v", label, rel, err)}
			}
			if len(res.data) <= maxSliceCacheFileB {
				putSliceL1(ck, res.stamp, res.encoding, string(res.data), nil)
			}
		}
	}
	if !cached {
		res.symbols = outline.Symbols(rel, res.data, 0)
		res.lineCount = countLinesSlice(res.data)
		putOutlineL1(ck, stamp, res.lineCount, res.encoding, res.symbols)
		if db != nil && res.encoding == "utf-8" {
			raw, err := json.Marshal(struct {
				Version string           `json:"version"`
				Symbols []outline.Symbol `json:"symbols"`
			}{Version: version, Symbols: res.symbols})
			if err == nil {
				_, _ = db.PutOutline(sp.Real(), stat, res.lineCount, raw, 512)
			}
		}
	}
	res.ok = true
	return res
}

func readOneSlice(ws *index.Workspace, req slice.Request) ([]string, string, int64, string) {
	sp, err := req.Root.ResolveSafe(req.Path)
	if err != nil {
		return []string{fmt.Sprintf("## Slice: %s\nERROR: %v", req.Path, err)}, "", 0, ""
	}
	rel := sp.Rel()
	if req.DenySensitive && (security.IsSensitivePath(rel) || security.IsSensitivePath(string(sp.Real()))) {
		return []string{fmt.Sprintf("## Slice: %s\nERROR: sensitive file denied", rel)}, "", 0, ""
	}
	if len(req.Ranges) == 0 {
		return []string{fmt.Sprintf("## Slice: %s\nERROR: 'ranges' must be a non-empty array", rel)}, "", 0, ""
	}

	ck := normalizeCacheKey(string(sp.Real()))
	st, err := os.Stat(string(sp.Real()))
	if err != nil {
		return []string{fmt.Sprintf("## Slice: %s\nERROR: %v", rel, err)}, "", 0, ""
	}
	if !st.Mode().IsRegular() {
		return []string{fmt.Sprintf("## Slice: %s\nERROR: target is not a regular file", rel)}, "", 0, ""
	}
	stamp := index.Stamp(string(sp.Real()), st)
	lines, enc, err := loadSliceLines(ws, sp, ck, stamp, nil, "", req.DenySensitive)
	if err != nil {
		return []string{fmt.Sprintf("## Slice: %s\nERROR: %v", rel, err)}, "", 0, ""
	}
	return formatSliceBlocks(rel, enc, lines, req.Ranges), ck, stamp.Size, rel
}

// Both callers resolve and guard the path before consulting the line cache.
func loadSliceLines(ws *index.Workspace, sp pathutil.SafePath, key string, stamp index.FileStamp, data []byte, enc string, denySensitive bool) ([]string, string, error) {
	if stamp.Size > slice.MaxFileBytes {
		return nil, "", slice.ErrTooLarge
	}
	var text string
	if hit := sliceL1.get(key, stamp); hit != nil {
		if hit.lines != nil {
			return hit.lines, hit.encoding, nil
		}
		text, enc = hit.text, hit.encoding
	} else if data != nil {
		text = string(data)
	} else {
		var err error
		text, enc, _, err = slice.ReadText(ws, sp, denySensitive)
		if err != nil {
			return nil, "", err
		}
	}
	lines := slice.SplitLines(text)
	putSliceL1(key, stamp, enc, text, lines)
	return lines, enc, nil
}

func formatSliceBlocks(rel, encoding string, lines []string, ranges []slice.Range) []string {
	total := len(lines)
	encSuffix := ""
	if tag := utf8cap.FormatReadOnlyEncodingTag(encoding); tag != "" {
		encSuffix = " " + tag
	}
	blocks := make([]string, 0, len(ranges))
	for i, r := range ranges {
		s, e := r.Start, r.End
		if s < 1 {
			s = 1
		}
		if e <= 0 || e > total {
			e = total
		}
		var b strings.Builder
		if i == 0 {
			fmt.Fprintf(&b, "## Slice: %s (%d lines)%s\n", rel, total, encSuffix)
		}
		fmt.Fprintf(&b, "--- L%d-L%d (of %d) ---", s, e, total)
		blocks = append(blocks, renderSliceRange(&b, lines, s, e))
	}
	return blocks
}

func boundSliceLine(line string) string {
	const edge = defaultInlineCap
	if len(line) <= 2*edge {
		return line
	}
	headEnd := edge
	for headEnd < len(line) && !utf8.RuneStart(line[headEnd]) {
		headEnd++
	}
	tailStart := len(line) - edge
	for tailStart > headEnd && !utf8.RuneStart(line[tailStart]) {
		tailStart--
	}
	if tailStart <= headEnd {
		return line
	}
	return line[:headEnd] + " ...[omitted]... " + line[tailStart:]
}

func renderSliceRange(b *strings.Builder, lines []string, start, end int) string {
	if start > end || start > len(lines) {
		return b.String()
	}
	// fitToolText balances rune counts. Either side may use more than
	// half the wire budget, so retain up to one budget on each side.
	width := len(strconv.Itoa(end))
	rowPrefix := width + len("\n: ")
	digits := make([]byte, 0, width)
	writeRow := func(ln int) {
		n := strconv.AppendInt(digits, int64(ln), 10)
		text := boundSliceLine(lines[ln-1])
		b.Grow(rowPrefix + len(text))
		b.WriteByte('\n')
		b.WriteString(strings.Repeat(" ", width-len(n)))
		b.Write(n)
		b.WriteString(": ")
		b.WriteString(text)
	}
	next := start
	for next <= end && b.Len() < defaultInlineCap {
		writeRow(next)
		next++
	}
	// Locate the tail by row size, then write it once in source order.
	tail := end + 1
	for size := 0; tail > next && size < defaultInlineCap; {
		tail--
		size += rowPrefix + len(lines[tail-1])
	}
	if tail > next {
		fmt.Fprintf(b, "\n... [%d lines omitted]", tail-next)
	}
	for ln := tail; ln <= end; ln++ {
		writeRow(ln)
	}
	return b.String()
}

func countLinesSlice(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := 1
	for _, b := range data {
		if b == '\n' {
			n++
		}
	}
	if data[len(data)-1] == '\n' {
		n--
	}
	return n
}
