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
	maxSliceCacheBytes  = 4 * 1024 * 1024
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

type outlineCacheItem struct {
	key       string
	mtimeNs   int64
	size      int64
	lineCount int
	encoding  string
	symbols   []outline.Symbol
}

type sliceCacheItem struct {
	key      string
	mtimeNs  int64
	size     int64
	encoding string
	lines    []string
	bytes    int
}

var (
	outlineL1Mu    sync.Mutex
	outlineL1Order = list.New()
	outlineL1Map   = make(map[string]*list.Element)

	sliceL1Mu    sync.Mutex
	sliceL1Order = list.New()
	sliceL1Map   = make(map[string]*list.Element)
	sliceL1Bytes int
)

func getOutlineL1(key string, mtimeNs, size int64) (int, string, []outline.Symbol, bool) {
	outlineL1Mu.Lock()
	defer outlineL1Mu.Unlock()
	el, ok := outlineL1Map[key]
	if !ok {
		return 0, "", nil, false
	}
	it := el.Value.(*outlineCacheItem)
	if it.mtimeNs != mtimeNs || it.size != size {
		outlineL1Order.Remove(el)
		delete(outlineL1Map, key)
		return 0, "", nil, false
	}
	outlineL1Order.MoveToBack(el)
	return it.lineCount, it.encoding, it.symbols, true
}

func putOutlineL1(key string, mtimeNs, size int64, lineCount int, encoding string, syms []outline.Symbol) {
	outlineL1Mu.Lock()
	defer outlineL1Mu.Unlock()
	if el, ok := outlineL1Map[key]; ok {
		it := el.Value.(*outlineCacheItem)
		it.mtimeNs = mtimeNs
		it.size = size
		it.lineCount = lineCount
		it.encoding = encoding
		it.symbols = syms
		outlineL1Order.MoveToBack(el)
		return
	}
	for outlineL1Order.Len() >= maxOutlineL1Entries {
		front := outlineL1Order.Front()
		if front == nil {
			break
		}
		old := front.Value.(*outlineCacheItem)
		outlineL1Order.Remove(front)
		delete(outlineL1Map, old.key)
	}
	el := outlineL1Order.PushBack(&outlineCacheItem{
		key:       key,
		mtimeNs:   mtimeNs,
		size:      size,
		lineCount: lineCount,
		encoding:  encoding,
		symbols:   syms,
	})
	outlineL1Map[key] = el
}

func getSliceL1(key string, mtimeNs, size int64) ([]string, string, bool) {
	sliceL1Mu.Lock()
	defer sliceL1Mu.Unlock()
	el, ok := sliceL1Map[key]
	if !ok {
		return nil, "", false
	}
	it := el.Value.(*sliceCacheItem)
	if it.mtimeNs != mtimeNs || it.size != size {
		sliceL1Order.Remove(el)
		delete(sliceL1Map, key)
		sliceL1Bytes -= it.bytes
		return nil, "", false
	}
	sliceL1Order.MoveToBack(el)
	return it.lines, it.encoding, true
}

func putSliceL1(key string, mtimeNs, size int64, encoding string, lines []string, rawBytes int) {
	if rawBytes > maxSliceCacheFileB {
		return
	}
	sliceL1Mu.Lock()
	defer sliceL1Mu.Unlock()
	if el, ok := sliceL1Map[key]; ok {
		it := el.Value.(*sliceCacheItem)
		sliceL1Bytes -= it.bytes
		it.mtimeNs = mtimeNs
		it.size = size
		it.encoding = encoding
		it.lines = lines
		it.bytes = rawBytes
		sliceL1Bytes += rawBytes
		sliceL1Order.MoveToBack(el)
	} else {
		el := sliceL1Order.PushBack(&sliceCacheItem{
			key:      key,
			mtimeNs:  mtimeNs,
			size:     size,
			encoding: encoding,
			lines:    lines,
			bytes:    rawBytes,
		})
		sliceL1Map[key] = el
		sliceL1Bytes += rawBytes
	}
	for sliceL1Bytes > maxSliceCacheBytes {
		front := sliceL1Order.Front()
		if front == nil {
			break
		}
		old := front.Value.(*sliceCacheItem)
		sliceL1Order.Remove(front)
		delete(sliceL1Map, old.key)
		sliceL1Bytes -= old.bytes
	}
}

func newReadSlicesTool(d Deps) mcp.Tool {
	return mcp.Tool{
		Name:        "read_slices",
		Description: "Outline files or lineRanges 'path:1-5,9-12' (cwd; maxChars<=8800)",
		Schema:      readSlicesSchema(),
		Timeout:     d.Budget,
		Call: func(ctx context.Context, c mcp.Call) mcp.Reply {
			return runReadSlices(ctx, d, c)
		},
	}
}

func runReadSlices(ctx context.Context, d Deps, c mcp.Call) mcp.Reply {
	var args readSlicesArgs
	if err := json.Unmarshal(c.Args, &args); err != nil {
		return mcp.Errorf("Error: invalid read_slices arguments (%v).", err)
	}
	if len(args.LineRanges) > maxSliceFiles {
		return mcp.Errorf("Error: limits exceeded (max %d lineRanges entries per call).", maxSliceFiles)
	}
	if len(args.Symbols) > maxSliceFiles {
		return mcp.Errorf("Error: limits exceeded (max %d symbols entries per call).", maxSliceFiles)
	}

	outlineMode := strings.ToLower(strings.TrimSpace(args.Mode))
	if outlineMode == "" {
		outlineMode = "outline"
	}
	if outlineMode != "outline" && outlineMode != "skeleton" {
		return mcp.Errorf("Error: invalid mode %q (expected 'outline' or 'skeleton').", args.Mode)
	}

	parsedSymbols := make([]symbolSpec, 0, len(args.Symbols))
	for i, spec := range args.Symbols {
		parsed, err := parseSymbolSpec(spec)
		if err != nil {
			return mcp.Errorf("Error in symbols[%d]: %v", i, err)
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
			return mcp.Errorf("Error in lineRanges[%d]: %v", i, err)
		}
		parsedSlices = append(parsedSlices, slice.Request{
			Path:   p,
			Ranges: ranges,
		})
	}

	if len(args.Outlines) == 0 && len(parsedSlices) == 0 && len(parsedSymbols) == 0 {
		return mcp.Errorf("Error: provide at least one entry in 'outlines', 'slices', 'lineRanges', or 'symbols'.")
	}
	if len(args.Outlines) > maxOutlines || len(parsedSlices) > maxSliceFiles {
		return mcp.Errorf("Error: limits exceeded (max %d outlines and %d slice files per call).", maxOutlines, maxSliceFiles)
	}

	root, err := d.resolveWorkspace(ctx, c, args.Cwd, false)
	if err != nil {
		return mcp.Errorf("Error: %v", err)
	}
	maxChars := clampIntPtr(args.MaxChars, 8500, 1000, defaultInlineCap)
	denySensitive := d.denySensitive()
	useOutlineDB := d.currentConfig().OutlineDB
	sessID := d.sessionID(c, root)

	var ws *index.Workspace
	if d.Pool != nil {
		ws = d.Pool.Get(root.Real())
	}

	measured := make(map[string]int64)
	var measuredNames []string
	recordMeasured := func(key string, sz int64, rel string) {
		if sz <= 0 {
			return
		}
		if prev, ok := measured[key]; !ok {
			measured[key] = sz
			if rel != "" && len(measuredNames) < 4 {
				measuredNames = append(measuredNames, rel)
			}
		} else if sz > prev {
			measured[key] = sz
		}
	}

	var sections []string

	if len(args.Outlines) > 0 {
		type outlineRes struct {
			ok        bool
			relPath   string
			encoding  string
			lineCount int
			symbols   []outline.Symbol
			data      []byte
			preview   string
		}
		results := make([]outlineRes, len(args.Outlines))
		var wg sync.WaitGroup
		var mu sync.Mutex
		for i, rawPath := range args.Outlines {
			wg.Add(1)
			go func(idx int, p string) {
				defer wg.Done()
				res := outlineOneFile(d, root, ws, p, denySensitive, useOutlineDB, outlineMode)
				results[idx] = outlineRes{
					ok:        res.ok,
					relPath:   res.relPath,
					encoding:  res.encoding,
					lineCount: res.lineCount,
					symbols:   res.symbols,
					data:      res.data,
					preview:   res.preview,
				}
				if res.ok {
					mu.Lock()
					recordMeasured(res.cacheKey, res.fileSize, res.relPath)
					mu.Unlock()
				}
			}(i, rawPath)
		}
		wg.Wait()

		poolBudget := maxChars - max(0, len(args.Outlines)-1)*2
		if len(parsedSlices) > 0 || len(parsedSymbols) > 0 {
			poolBudget = max(600, maxChars*55/100)
		} else if poolBudget < 600 {
			poolBudget = 600
		}
		wants := make([]int, len(results))
		for i, r := range results {
			wants[i] = utf8cap.EscapedLen(r.preview)
		}
		allocs := utf8cap.WaterFill(wants, poolBudget)
		for i, r := range results {
			if !r.ok {
				sections = append(sections, r.preview)
				continue
			}
			b := allocs[i]
			if b < 160 {
				b = 160
			}
			if outlineMode == "skeleton" {
				sections = append(sections, outline.RenderSkeletonWithEncoding(r.relPath, r.encoding, r.data, r.symbols, utf8cap.Budget(b)))
			} else {
				sections = append(sections, outline.RenderWithEncoding(r.relPath, r.encoding, r.lineCount, r.symbols, utf8cap.Budget(b)))
			}
		}
	}

	if len(parsedSlices) > 0 {
		sliceBlocks := make([][]string, len(parsedSlices))
		var wg sync.WaitGroup
		var mu sync.Mutex
		for i, req := range parsedSlices {
			wg.Add(1)
			go func(idx int, r slice.Request) {
				defer wg.Done()
				r.Root = root
				r.DenySensitive = denySensitive
				blocks, ck, sz, rel := readOneSlice(ws, r)
				sliceBlocks[idx] = blocks
				if sz > 0 {
					mu.Lock()
					recordMeasured(ck, sz, rel)
					mu.Unlock()
				}
			}(i, req)
		}
		wg.Wait()
		for _, blocks := range sliceBlocks {
			sections = append(sections, blocks...)
		}
	}

	if len(parsedSymbols) > 0 {
		symBlocks := make([][]string, len(parsedSymbols))
		var wg sync.WaitGroup
		var mu sync.Mutex
		for i, spec := range parsedSymbols {
			wg.Add(1)
			go func(idx int, s symbolSpec) {
				defer wg.Done()
				blocks, ck, sz, rel := readOneSymbolSpec(d, root, ws, s, denySensitive, useOutlineDB)
				symBlocks[idx] = blocks
				if sz > 0 {
					mu.Lock()
					recordMeasured(ck, sz, rel)
					mu.Unlock()
				}
			}(i, spec)
		}
		wg.Wait()
		for _, blocks := range symBlocks {
			sections = append(sections, blocks...)
		}
	}

	var totalRawBytes int64
	for _, sz := range measured {
		totalRawBytes += sz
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
	if modeKey == "" {
		modeKey = "slice"
	}

	return mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
		text := fitSectionsWaterFill(sections, maxChars, b, "\n\n")
		d.recordEvent(store.Event{
			SessionID:     sessID,
			Worktree:      string(root.Real()),
			Kind:          "fast_read",
			Tool:          "read_slices",
			Key:           modeKey,
			Path:          utf8cap.Truncate(strings.Join(measuredNames, ", "), 120),
			OK:            true,
			Bytes:         int(totalRawBytes),
			ReturnedBytes: len(text),
		})
		return mcp.Payload{Text: text}
	})
}

type singleOutlineResult struct {
	ok        bool
	relPath   string
	safePath  pathutil.SafePath
	encoding  string
	cacheKey  string
	fileSize  int64
	lineCount int
	symbols   []outline.Symbol
	data      []byte
	preview   string
}

func loadOutlineSourceText(ws *index.Workspace, sp pathutil.SafePath, rel string) ([]byte, string, error) {
	if ws != nil {
		if fid, ok := ws.LookupByRel(rel); ok {
			if rec, fresh, freshOk := ws.ReadFreshContent(fid); freshOk {
				enc := "utf-8"
				if rec.Encoding != "" {
					enc = rec.Encoding
				}
				return fresh, enc, nil
			}
		}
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

func renderOutlinePreview(rel, encoding string, lineCount int, syms []outline.Symbol, data []byte, mode string) string {
	if mode == "skeleton" {
		return outline.RenderSkeletonWithEncoding(rel, encoding, data, syms, utf8cap.Budget(defaultInlineCap))
	}
	return outline.RenderWithEncoding(rel, encoding, lineCount, syms, utf8cap.Budget(defaultInlineCap))
}

func outlineOneFile(d Deps, root pathutil.ConfirmedRoot, ws *index.Workspace, rawPath string, denySensitive, useOutlineDB bool, mode string) singleOutlineResult {
	sp, err := root.ResolveSafe(rawPath)
	if err != nil {
		rel := filepath.ToSlash(rawPath)
		return singleOutlineResult{relPath: rel, preview: fmt.Sprintf("## Outline: %s\nERROR: %v", rel, err)}
	}
	rel := sp.Rel()
	if denySensitive && (security.IsSensitivePath(rel) || security.IsSensitivePath(string(sp.Real()))) {
		return singleOutlineResult{relPath: rel, safePath: sp, preview: fmt.Sprintf("## Outline: %s\nERROR: blocked sensitive file because sensitiveFileGuard is set to 'deny'", rel)}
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
	mtimeNs := st.ModTime().UnixNano()
	mtimeMs := float64(st.ModTime().UnixMilli())
	fSize := st.Size()

	if lc, enc, syms, ok := getOutlineL1(ck, mtimeNs, fSize); ok {
		var data []byte
		if mode == "skeleton" {
			var lErr error
			data, _, lErr = loadOutlineSourceText(ws, sp, rel)
			if lErr != nil {
				return singleOutlineResult{relPath: rel, safePath: sp, preview: fmt.Sprintf("## Skeleton: %s\nERROR: %v", rel, lErr)}
			}
		}
		return singleOutlineResult{
			ok:        true,
			relPath:   rel,
			safePath:  sp,
			encoding:  enc,
			cacheKey:  ck,
			fileSize:  fSize,
			lineCount: lc,
			symbols:   syms,
			data:      data,
			preview:   renderOutlinePreview(rel, enc, lc, syms, data, mode),
		}
	}

	var db *store.DB
	if useOutlineDB && d.Store != nil {
		if opened, dbErr := d.Store(); dbErr == nil && opened != nil {
			db = opened
			if rawJSON, lc, ok := db.GetOutline(sp.Real(), store.FileStat{MtimeMs: mtimeMs, FileSize: fSize}, outlineCacheVersion); ok {
				var syms []outline.Symbol
				if json.Unmarshal(rawJSON, &syms) == nil {
					putOutlineL1(ck, mtimeNs, fSize, lc, "utf-8", syms)
					var data []byte
					if mode == "skeleton" {
						var lErr error
						data, _, lErr = loadOutlineSourceText(ws, sp, rel)
						if lErr != nil {
							return singleOutlineResult{relPath: rel, safePath: sp, preview: fmt.Sprintf("## Skeleton: %s\nERROR: %v", rel, lErr)}
						}
					}
					return singleOutlineResult{
						ok:        true,
						relPath:   rel,
						safePath:  sp,
						encoding:  "utf-8",
						cacheKey:  ck,
						fileSize:  fSize,
						lineCount: lc,
						symbols:   syms,
						data:      data,
						preview:   renderOutlinePreview(rel, "utf-8", lc, syms, data, mode),
					}
				}
			}
		}
	}

	var data []byte
	encoding := "utf-8"
	if ws != nil {
		if fid, ok := ws.LookupByRel(rel); ok {
			if rec, fresh, freshOk := ws.ReadFreshContent(fid); freshOk {
				data = fresh
				if rec.Encoding != "" {
					encoding = rec.Encoding
				}
			}
		}
	}
	if data == nil {
		b, rErr := os.ReadFile(string(sp.Real()))
		if rErr != nil {
			return singleOutlineResult{relPath: rel, preview: fmt.Sprintf("## Outline: %s\nERROR: %v", rel, rErr)}
		}
		dec, decErr := utf8cap.DecodeText(b)
		if decErr != nil {
			return singleOutlineResult{relPath: rel, preview: fmt.Sprintf("## Outline: %s\nERROR: %v", rel, decErr)}
		}
		data = dec.Data
		encoding = dec.Encoding
	}

	syms := outline.Symbols(rel, data, 0)
	lc := countLinesSlice(data)
	putOutlineL1(ck, mtimeNs, fSize, lc, encoding, syms)

	if db != nil && encoding == "utf-8" {
		if envBytes, mErr := json.Marshal(struct {
			Version string           `json:"version"`
			Symbols []outline.Symbol `json:"symbols"`
		}{Version: outlineCacheVersion, Symbols: syms}); mErr == nil {
			_, _ = db.PutOutline(sp.Real(), store.FileStat{MtimeMs: mtimeMs, FileSize: fSize}, lc, envBytes, 512)
		}
	}

	return singleOutlineResult{
		ok:        true,
		relPath:   rel,
		safePath:  sp,
		encoding:  encoding,
		cacheKey:  ck,
		fileSize:  fSize,
		lineCount: lc,
		symbols:   syms,
		data:      data,
		preview:   renderOutlinePreview(rel, encoding, lc, syms, data, mode),
	}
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
	st, sErr := os.Stat(string(sp.Real()))
	if sErr == nil && st.Mode().IsRegular() {
		if cachedLines, enc, ok := getSliceL1(ck, st.ModTime().UnixNano(), st.Size()); ok {
			return formatSliceBlocks(rel, enc, cachedLines, req.Ranges), ck, st.Size(), rel
		}
	}

	resp, rErr := slice.ReadSafe(ws, sp, req.Ranges, req.DenySensitive)
	if rErr != nil {
		return []string{fmt.Sprintf("## Slice: %s\nERROR: %v", rel, rErr)}, "", 0, ""
	}
	var sz int64
	if sErr == nil {
		sz = st.Size()
		if sz <= maxSliceCacheFileB {
			if raw, err := os.ReadFile(string(sp.Real())); err == nil {
				if dec, decErr := utf8cap.DecodeText(raw); decErr == nil {
					lines := splitLinesSlice(dec.Text)
					putSliceL1(ck, st.ModTime().UnixNano(), sz, dec.Encoding, lines, len(dec.Data))
				}
			}
		}
	}

	encSuffix := ""
	if tag := utf8cap.FormatReadOnlyEncodingTag(resp.Encoding); tag != "" {
		encSuffix = " " + tag
	}
	blocks := make([]string, 0, len(resp.Segments))
	for i, seg := range resp.Segments {
		var b strings.Builder
		if i == 0 {
			fmt.Fprintf(&b, "## Slice: %s (%d lines)%s\n", resp.File, resp.TotalLines, encSuffix)
		}
		fmt.Fprintf(&b, "--- L%d-L%d (of %d) ---", seg.Start, seg.End, resp.TotalLines)
		width := len(strconv.Itoa(seg.End))
		for j, line := range seg.Lines {
			fmt.Fprintf(&b, "\n%*d: %s", width, seg.Start+j, line)
		}
		blocks = append(blocks, b.String())
	}
	return blocks, ck, sz, rel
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
		if s <= e && s <= total {
			width := len(strconv.Itoa(e))
			for ln := s; ln <= e; ln++ {
				fmt.Fprintf(&b, "\n%*d: %s", width, ln, lines[ln-1])
			}
		}
		blocks = append(blocks, b.String())
	}
	return blocks
}

func splitLinesSlice(s string) []string {
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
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
