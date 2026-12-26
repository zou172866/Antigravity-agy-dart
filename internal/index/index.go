package index

import (
	"agy-dart/internal/ignore"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	DefaultFullBudgetBytes = 48 * 1024 * 1024
	DefaultMaxWorkspaces   = 4
	MaxFileBytes           = 4 * 1024 * 1024
	DefaultWalkTimeout     = 12 * time.Second
	DefaultWalkMaxDirs     = 20_000
	snapshotMagicV2        = "AGYFST02"
	snapshotMagic          = "AGYFST03"
)

type Mode string

const (
	ModeFull        Mode = "full"
	ModeTrigramOnly Mode = "trigram-only"
)

type FileRecord struct {
	RelPosix    string
	AbsPath     pathutil.Abs
	Size        int64
	ModTime     int64
	ChangeTime  int64
	Sensitive   bool
	HasNonASCII bool
	Encoding    string
	Content     []byte
}

type WalkOptions struct {
	Timeout time.Duration
	MaxDirs int
}

type WalkResult struct {
	Files     []string
	Matcher   *ignore.Matcher
	Truncated bool
}

type Stats struct {
	Root        string  `json:"root"`
	Mode        Mode    `json:"mode"`
	FileCount   int     `json:"fileCount"`
	CorpusBytes int64   `json:"corpusBytes"`
	TrigramKeys int     `json:"trigramKeys"`
	BuildMs     float64 `json:"buildMs"`
	WalkMs      float64 `json:"walkMs"`
	HeapAllocMB float64 `json:"heapAllocMB"`
	SysMB       float64 `json:"sysMB"`
	CacheHits   uint64  `json:"cacheHits"`
}

type fileStatKey struct {
	modTime int64
	size    int64
}

type ignoreStatKey struct {
	modTime    int64
	size       int64
	changeTime int64
}

func ignoreStatChanged(prev, cur ignoreStatKey) bool {
	if prev.modTime != cur.modTime || prev.size != cur.size {
		return true
	}
	return prev.changeTime != 0 && cur.changeTime != 0 && prev.changeTime != cur.changeTime
}

type Workspace struct {
	rebuildMu         sync.Mutex
	mu                sync.RWMutex
	id                uint64
	root              pathutil.Abs
	budgetBytes       int64
	mode              Mode
	files             []FileRecord
	byRel             map[string]int
	skippedBinary     map[string]fileStatKey
	ignoreFiles       map[string]ignoreStatKey
	postings          map[uint32][]uint32
	nonASCIIFids      []uint32
	asciiFoldFids     []uint32
	orderDirty        bool
	corpusBytes       int64
	buildMs           float64
	walkMs            float64
	cacheHits         uint64
	lastSeq           uint64
	generation        uint64
	snapHasChangeTime bool
	matcher           *ignore.Matcher
	watcher           *dirWatcher
	buildFileReads    int64
	syncFileReads     atomic.Int64
}

var nextWorkspaceID atomic.Uint64

func DefaultBudgetFromEnv() int64 {
	raw := strings.TrimSpace(os.Getenv("AGY_FAST_FULL_BUDGET_MIB"))
	if raw == "" {
		return DefaultFullBudgetBytes
	}
	mib, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || mib <= 0 {
		return DefaultFullBudgetBytes
	}
	return mib * 1024 * 1024
}

func NormalizeRoot(root pathutil.Abs) string {
	resolved, err := pathutil.Resolve("", string(root))
	if err != nil {
		resolved = root
	}
	k := pathutil.Key(resolved)
	if runtime.GOOS == "windows" {
		return strings.ToLower(k)
	}
	return k
}

const gitInfoExcludeRel = ".git/info/exclude"

func statGitInfoExclude(root string) (ignoreStatKey, bool) {
	abs := filepath.Join(root, ".git", "info", "exclude")
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return ignoreStatKey{}, false
	}
	return ignoreStatKey{
		modTime:    info.ModTime().UnixNano(),
		size:       info.Size(),
		changeTime: fileChangeTime(abs, info),
	}, true
}

func hasHiddenDirSegment(relPosix string) bool {
	dir := path.Dir(relPosix)
	if dir == "." || dir == "" {
		return false
	}
	for _, seg := range strings.Split(dir, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func collectIgnoreFiles(root string, matcher *ignore.Matcher) map[string]ignoreStatKey {
	out := make(map[string]ignoreStatKey)
	if key, ok := statGitInfoExclude(root); ok {
		out[gitInfoExcludeRel] = key
	}
	pruned := ignore.Pruned(ignore.ProfileWalk)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || p == root {
			return nil
		}
		base := d.Name()
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		relPosix := filepath.ToSlash(rel)
		if d.IsDir() {
			if _, skip := pruned[base]; skip || strings.HasPrefix(base, ".") || (matcher != nil && matcher.Ignored(relPosix, true)) {
				return filepath.SkipDir
			}
			return nil
		}
		if ignore.IsIgnoreFile(base) {
			if info, iErr := d.Info(); iErr == nil && info.Mode().IsRegular() {
				out[relPosix] = ignoreStatKey{
					modTime:    info.ModTime().UnixNano(),
					size:       info.Size(),
					changeTime: fileChangeTime(p, info),
				}
			}
		}
		return nil
	})
	return out
}

func WalkWorkspaceFiles(root pathutil.Abs, includeHidden bool) ([]string, *ignore.Matcher, error) {
	res, err := WalkWorkspaceFilesCtx(context.Background(), root, includeHidden, WalkOptions{})
	return res.Files, res.Matcher, err
}

func WalkWorkspaceFilesCtx(ctx context.Context, root pathutil.Abs, includeHidden bool, opts WalkOptions) (WalkResult, error) {
	res, _, err := walkWorkspaceFilesCtxInternal(ctx, root, includeHidden, opts, false)
	return res, err
}

func walkWorkspaceFilesCtxInternal(ctx context.Context, root pathutil.Abs, includeHidden bool, opts WalkOptions, collectIgnore bool) (WalkResult, map[string]ignoreStatKey, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultWalkTimeout
	}
	maxDirs := opts.MaxDirs
	if maxDirs <= 0 {
		maxDirs = DefaultWalkMaxDirs
	}
	walkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	absRoot, err := pathutil.Resolve("", string(root))
	if err != nil {
		return WalkResult{}, nil, err
	}
	rootStr := string(absRoot)
	matcher := ignore.Load(rootStr, ignore.ProfileWalk)
	matcher.SetIncludeHidden(includeHidden)

	var ignoreFiles map[string]ignoreStatKey
	if collectIgnore {
		ignoreFiles = make(map[string]ignoreStatKey)
		if key, ok := statGitInfoExclude(rootStr); ok {
			ignoreFiles[gitInfoExcludeRel] = key
		}
	}

	var rels []string
	dirsVisited := 0
	truncated := false
	err = filepath.WalkDir(rootStr, func(p string, d fs.DirEntry, walkErr error) error {
		if walkCtx.Err() != nil {
			truncated = true
			return filepath.SkipAll
		}
		if walkErr != nil {
			return nil
		}
		if p == rootStr {
			dirsVisited++
			if dirsVisited > maxDirs {
				truncated = true
				return filepath.SkipAll
			}
			return nil
		}
		name := d.Name()
		rel, err := filepath.Rel(rootStr, p)
		if err != nil {
			return nil
		}
		relPosix := filepath.ToSlash(rel)
		if d.IsDir() {
			if matcher.Ignored(relPosix, true) {
				return filepath.SkipDir
			}
			dirsVisited++
			if dirsVisited > maxDirs {
				truncated = true
				return filepath.SkipAll
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if collectIgnore && ignore.IsIgnoreFile(name) && !hasHiddenDirSegment(relPosix) {
			if info, iErr := d.Info(); iErr == nil && info.Mode().IsRegular() {
				ignoreFiles[relPosix] = ignoreStatKey{
					modTime:    info.ModTime().UnixNano(),
					size:       info.Size(),
					changeTime: fileChangeTime(p, info),
				}
			}
		}
		if !includeHidden && strings.HasPrefix(name, ".") {
			return nil
		}
		if matcher.Ignored(relPosix, false) {
			return nil
		}
		rels = append(rels, relPosix)
		return nil
	})
	sort.Strings(rels)
	return WalkResult{
		Files:     rels,
		Matcher:   matcher,
		Truncated: truncated,
	}, ignoreFiles, err
}

func hasNonASCIIBytes(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return true
		}
	}
	return false
}

var (
	// Exhaustive set of non-ASCII UTF-8 runes that case-fold to ASCII under Go's
	// unicode.SimpleFold / strings.ToLower: U+0130 ('İ'->'i'), U+017F ('ſ'->'s'), U+212A ('K'->'k').
	utf8DottedCapI = []byte{0xc4, 0xb0}
	utf8LongS      = []byte{0xc5, 0xbf}
	utf8KelvinSign = []byte{0xe2, 0x84, 0xaa}
)

func hasASCIIFoldNonASCIIBytes(b []byte) bool {
	return bytes.Contains(b, utf8KelvinSign) || bytes.Contains(b, utf8LongS) || bytes.Contains(b, utf8DottedCapI)
}

func needleHasASCIIFoldTarget(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case 'i', 'I', 'k', 'K', 's', 'S':
			return true
		}
	}
	return false
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

var asciiLowerTab = func() [256]byte {
	var t [256]byte
	for i := 0; i < 256; i++ {
		if i >= 'A' && i <= 'Z' {
			t[i] = byte(i + 32)
		} else {
			t[i] = byte(i)
		}
	}
	return t
}()

func asciiLower(b byte) byte {
	return asciiLowerTab[b]
}

// trigramBitset accelerates per-file trigram deduplication for 7-bit ASCII trigrams
// (128^3 = 2,097,152 bits = 256 KiB, resident in L2 cache) while tracking dirty words
// so reset is O(unique trigrams in file) instead of clearing 256 KiB.
type trigramBitset struct {
	words [1 << 15]uint64
	dirty []uint32
}

func (tb *trigramBitset) reset() {
	for _, idx := range tb.dirty {
		tb.words[idx] = 0
	}
	tb.dirty = tb.dirty[:0]
}

func extractFileTrigramsFast(b []byte, tb *trigramBitset, seen map[uint32]int, stamp int, dst map[uint32][]uint32, fid uint32) {
	if len(b) < 3 {
		return
	}
	tb.reset()
	b0 := asciiLowerTab[b[0]]
	b1 := asciiLowerTab[b[1]]
	for i := 2; i < len(b); i++ {
		b2 := asciiLowerTab[b[i]]
		if (b0 | b1 | b2) < 0x80 {
			code := uint32(b0)<<14 | uint32(b1)<<7 | uint32(b2)
			wIdx := code >> 6
			mask := uint64(1) << (code & 63)
			w := tb.words[wIdx]
			if w&mask == 0 {
				if w == 0 {
					tb.dirty = append(tb.dirty, wIdx)
				}
				tb.words[wIdx] = w | mask
				tri := uint32(b0)<<16 | uint32(b1)<<8 | uint32(b2)
				dst[tri] = append(dst[tri], fid)
			}
		} else {
			tri := uint32(b0)<<16 | uint32(b1)<<8 | uint32(b2)
			if seen[tri] != stamp {
				seen[tri] = stamp
				dst[tri] = append(dst[tri], fid)
			}
		}
		b0, b1 = b1, b2
	}
}

func extractFileTrigrams(b []byte, seen map[uint32]int, stamp int, dst map[uint32][]uint32, fid uint32) {
	for i := 0; i+2 < len(b); i++ {
		tri := uint32(asciiLowerTab[b[i]])<<16 | uint32(asciiLowerTab[b[i+1]])<<8 | uint32(asciiLowerTab[b[i+2]])
		if seen[tri] != stamp {
			seen[tri] = stamp
			dst[tri] = append(dst[tri], fid)
		}
	}
}

func BuildWorkspace(root pathutil.Abs, budgetBytes int64) (*Workspace, error) {
	return buildWorkspaceInternal(root, budgetBytes, false)
}

func buildWorkspaceInternal(root pathutil.Abs, budgetBytes int64, enableWatch bool) (*Workspace, error) {
	if budgetBytes <= 0 {
		budgetBytes = DefaultBudgetFromEnv()
	}
	absRoot, err := pathutil.Resolve("", string(root))
	if err != nil {
		return nil, err
	}
	var watcher *dirWatcher
	if enableWatch {
		watcher = startDirWatcher(absRoot)
	}
	t0 := time.Now()
	walkRes, ignoreFiles, err := walkWorkspaceFilesCtxInternal(context.Background(), absRoot, false, WalkOptions{}, true)
	if err != nil {
		if watcher != nil {
			watcher.Close()
		}
		return nil, err
	}
	rels := walkRes.Files
	matcher := walkRes.Matcher
	tWalk := time.Since(t0)

	type fileMeta struct {
		rel        string
		abs        pathutil.Abs
		size       int64
		modTime    int64
		changeTime int64
		valid      bool
		sensitive  bool
	}
	metas := make([]fileMeta, len(rels))
	var totalEstimated int64
	for i, rel := range rels {
		abs := pathutil.Abs(filepath.Join(string(absRoot), filepath.FromSlash(rel)))
		st, statErr := os.Stat(string(abs))
		if statErr != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > MaxFileBytes {
			continue
		}
		metas[i] = fileMeta{
			rel:        rel,
			abs:        abs,
			size:       st.Size(),
			modTime:    st.ModTime().UnixNano(),
			changeTime: fileChangeTime(string(abs), st),
			valid:      true,
			sensitive:  security.IsSensitivePath(rel),
		}
		totalEstimated += st.Size()
	}

	mode := ModeFull
	keepContent := true
	if totalEstimated > budgetBytes {
		mode = ModeTrigramOnly
		keepContent = false
	}

	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers < 1 {
		workers = 1
	}

	validIndices := make([]int, 0, len(metas))
	for i := range metas {
		if metas[i].valid {
			validIndices = append(validIndices, i)
		}
	}

	files := make([]FileRecord, len(validIndices))
	asciiFoldFlags := make([]bool, len(validIndices))
	jobs := make(chan int, len(validIndices))
	for fid := range validIndices {
		jobs <- fid
	}
	close(jobs)

	localMaps := make([]map[uint32][]uint32, workers)
	localSkipped := make([]map[string]fileStatKey, workers)
	var corpusBytes int64
	var buildReads atomic.Int64
	var bytesMu sync.Mutex
	var wg sync.WaitGroup

	for w := 0; w < workers; w++ {
		localMaps[w] = make(map[uint32][]uint32, 4096)
		wg.Add(1)
		go func(wid int) {
			defer wg.Done()
			lm := localMaps[wid]
			tb := &trigramBitset{dirty: make([]uint32, 0, 512)}
			seen := make(map[uint32]int, 64)
			var localBytes int64
			for fid := range jobs {
				m := metas[validIndices[fid]]
				buildReads.Add(1)
				data, readErr := os.ReadFile(string(m.abs))
				if readErr != nil || len(data) == 0 || len(data) > MaxFileBytes {
					continue
				}
				dec, decErr := utf8cap.DecodeText(data)
				if decErr != nil {
					if errors.Is(decErr, utf8cap.ErrBinaryFile) {
						if localSkipped[wid] == nil {
							localSkipped[wid] = make(map[string]fileStatKey)
						}
						localSkipped[wid][m.rel] = fileStatKey{modTime: m.modTime, size: m.size}
					}
					continue
				}
				textBytes := dec.Data
				localBytes += int64(len(textBytes))
				rec := FileRecord{
					RelPosix:    m.rel,
					AbsPath:     m.abs,
					Size:        m.size,
					ModTime:     m.modTime,
					ChangeTime:  m.changeTime,
					Sensitive:   m.sensitive,
					HasNonASCII: hasNonASCIIBytes(textBytes),
					Encoding:    dec.Encoding,
				}
				if keepContent {
					rec.Content = textBytes
				}
				files[fid] = rec
				if rec.HasNonASCII && hasASCIIFoldNonASCIIBytes(textBytes) {
					asciiFoldFlags[fid] = true
				}
				extractFileTrigramsFast(textBytes, tb, seen, fid+1, lm, uint32(fid))
			}
			bytesMu.Lock()
			corpusBytes += localBytes
			bytesMu.Unlock()
		}(w)
	}
	wg.Wait()

	compact := make([]FileRecord, 0, len(files))
	remap := make([]int32, len(files))
	byRel := make(map[string]int, len(files))
	var nonASCIIFids []uint32
	var asciiFoldFids []uint32
	for oldIdx, rec := range files {
		if rec.RelPosix == "" {
			remap[oldIdx] = -1
			continue
		}
		newIdx := len(compact)
		remap[oldIdx] = int32(newIdx)
		byRel[rec.RelPosix] = newIdx
		if rec.HasNonASCII {
			nonASCIIFids = append(nonASCIIFids, uint32(newIdx))
		}
		if asciiFoldFlags[oldIdx] {
			asciiFoldFids = append(asciiFoldFids, uint32(newIdx))
		}
		compact = append(compact, rec)
	}

	postings := make(map[uint32][]uint32, 32768)
	for _, lm := range localMaps {
		for tri, fids := range lm {
			dst := postings[tri]
			for _, oldFid := range fids {
				nf := remap[oldFid]
				if nf >= 0 {
					dst = append(dst, uint32(nf))
				}
			}
			postings[tri] = dst
		}
	}
	for tri, fids := range postings {
		if len(fids) > 1 {
			sort.Slice(fids, func(i, j int) bool { return fids[i] < fids[j] })
		}
		postings[tri] = fids
	}

	skippedBinary := make(map[string]fileStatKey)
	for _, ls := range localSkipped {
		for rel, key := range ls {
			skippedBinary[rel] = key
		}
	}

	return &Workspace{
		id:             nextWorkspaceID.Add(1),
		root:           absRoot,
		budgetBytes:    budgetBytes,
		mode:           mode,
		files:          compact,
		byRel:          byRel,
		skippedBinary:  skippedBinary,
		ignoreFiles:    ignoreFiles,
		postings:       postings,
		nonASCIIFids:   nonASCIIFids,
		asciiFoldFids:  asciiFoldFids,
		corpusBytes:    corpusBytes,
		buildMs:        float64(time.Since(t0).Microseconds()) / 1000.0,
		walkMs:         float64(tWalk.Microseconds()) / 1000.0,
		generation:     1,
		matcher:        matcher,
		watcher:        watcher,
		buildFileReads: buildReads.Load(),
	}, nil
}

// StartWatch enables OS directory change monitoring on ws when supported while
// Sync always runs a full StatSweep so async watcher lag cannot serve stale reads.
func (ws *Workspace) StartWatch() bool {
	if ws == nil {
		return false
	}
	ws.mu.Lock()
	if ws.watcher != nil {
		ws.mu.Unlock()
		return true
	}
	root := ws.root
	ws.mu.Unlock()

	w := startDirWatcher(root)
	if w == nil {
		return false
	}
	ws.mu.Lock()
	if ws.watcher != nil {
		ws.mu.Unlock()
		w.Close()
		return true
	}
	ws.watcher = w
	ws.mu.Unlock()
	// Drain before walking so events arriving during the walk remain queued for the next Sync.
	_, _ = w.Drain()
	_ = ws.syncFullWalk()
	return true
}

// Close releases background watcher resources associated with ws.
func (ws *Workspace) Close() {
	if ws == nil {
		return
	}
	ws.mu.Lock()
	w := ws.watcher
	ws.watcher = nil
	ws.mu.Unlock()
	if w != nil {
		w.Close()
	}
}

func (ws *Workspace) ID() uint64 {
	if ws == nil {
		return 0
	}
	return ws.id
}

func (ws *Workspace) Root() pathutil.Abs {
	return ws.root
}

func (ws *Workspace) Generation() uint64 {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	return ws.generation
}

func (ws *Workspace) Mode() Mode {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	return ws.mode
}

func (ws *Workspace) Matcher() *ignore.Matcher {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	return ws.matcher
}

func (ws *Workspace) Stats() Stats {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return Stats{
		Root:        string(ws.root),
		Mode:        ws.mode,
		FileCount:   len(ws.files),
		CorpusBytes: ws.corpusBytes,
		TrigramKeys: len(ws.postings),
		BuildMs:     ws.buildMs,
		WalkMs:      ws.walkMs,
		HeapAllocMB: float64(ms.HeapAlloc) / (1024 * 1024),
		SysMB:       float64(ms.Sys) / (1024 * 1024),
		CacheHits:   ws.cacheHits,
	}
}

func (ws *Workspace) RecordHit() {
	ws.mu.Lock()
	ws.cacheHits++
	ws.mu.Unlock()
}

func (ws *Workspace) OrderDirty() bool {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	return ws.orderDirty
}

func (ws *Workspace) FilesSnapshot() []FileRecord {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	out := make([]FileRecord, len(ws.files))
	copy(out, ws.files)
	return out
}

func (ws *Workspace) LookupByRel(relPosix string) (int, bool) {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	fid, ok := ws.byRel[relPosix]
	return fid, ok
}

// LookupCandidates returns sorted file indices containing every trigram in needle (ASCII-lowered).
// For case-insensitive queries, non-ASCII needles fall back to full scan, and ASCII needles union
// in any file with non-ASCII bytes (covering Unicode case folding such as Kelvin sign U+212A -> k).
func (ws *Workspace) LookupCandidates(needle string, caseSensitive bool) ([]uint32, bool) {
	if len(needle) < 3 {
		return nil, false
	}
	if !caseSensitive && !isASCIIString(needle) {
		return nil, false
	}
	ws.mu.RLock()
	defer ws.mu.RUnlock()

	needFoldFallback := !caseSensitive && len(ws.asciiFoldFids) > 0 && needleHasASCIIFoldTarget(needle)
	var lists [][]uint32
	seenTri := make(map[uint32]bool, len(needle))
	for i := 0; i+2 < len(needle); i++ {
		tri := uint32(asciiLower(needle[i]))<<16 | uint32(asciiLower(needle[i+1]))<<8 | uint32(asciiLower(needle[i+2]))
		if seenTri[tri] {
			continue
		}
		seenTri[tri] = true
		l := ws.postings[tri]
		if len(l) == 0 {
			if needFoldFallback {
				out := make([]uint32, len(ws.asciiFoldFids))
				copy(out, ws.asciiFoldFids)
				return out, true
			}
			return []uint32{}, true
		}
		lists = append(lists, l)
	}
	if len(lists) == 0 {
		return nil, false
	}
	sort.Slice(lists, func(i, j int) bool { return len(lists[i]) < len(lists[j]) })
	cur := make([]uint32, len(lists[0]))
	copy(cur, lists[0])
	for i := 1; i < len(lists) && len(cur) > 0; i++ {
		cur = intersectSorted(cur, lists[i])
	}
	if needFoldFallback {
		cur = unionSorted(cur, ws.asciiFoldFids)
	}
	return cur, true
}

func unionSorted(a, b []uint32) []uint32 {
	out := make([]uint32, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			out = append(out, a[i])
			i++
			j++
		} else if a[i] < b[j] {
			out = append(out, a[i])
			i++
		} else {
			out = append(out, b[j])
			j++
		}
	}
	out = append(out, a[i:]...)
	out = append(out, b[j:]...)
	return out
}

// intersectSorted computes the sorted intersection of a and b in-place into a[:0],
// using 1976 Bentley-Yao galloping (exponential) search when len(b) >> len(a).
func intersectSorted(a, b []uint32) []uint32 {
	if len(a) == 0 || len(b) == 0 {
		return a[:0]
	}
	out := a[:0]
	if len(b) >= len(a)*4 {
		j := 0
		nb := len(b)
		for _, target := range a {
			if j >= nb {
				break
			}
			if b[j] < target {
				step := 1
				for j+step < nb && b[j+step] < target {
					j += step
					step <<= 1
				}
				hi := j + step
				if hi >= nb {
					hi = nb - 1
				}
				lo := j + 1
				for lo < hi {
					mid := lo + (hi-lo)>>1
					if b[mid] < target {
						lo = mid + 1
					} else {
						hi = mid
					}
				}
				j = lo
			}
			if j < nb && b[j] == target {
				out = append(out, target)
				j++
			}
		}
		return out
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			out = append(out, a[i])
			i++
			j++
		} else if a[i] < b[j] {
			i++
		} else {
			j++
		}
	}
	return out
}

func (ws *Workspace) ReadFreshContent(fid int) (FileRecord, []byte, bool) {
	ws.mu.RLock()
	if fid < 0 || fid >= len(ws.files) {
		ws.mu.RUnlock()
		return FileRecord{}, nil, false
	}
	rec := ws.files[fid]
	ws.mu.RUnlock()

	st, err := os.Stat(string(rec.AbsPath))
	if err != nil || !st.Mode().IsRegular() || st.Size() > MaxFileBytes {
		return rec, nil, false
	}
	if rec.Content != nil && st.Size() == rec.Size && st.ModTime().UnixNano() == rec.ModTime &&
		(rec.ChangeTime == 0 || fileChangeTime(string(rec.AbsPath), st) == rec.ChangeTime) {
		return rec, rec.Content, true
	}
	data, err := os.ReadFile(string(rec.AbsPath))
	if err != nil || len(data) == 0 {
		return rec, nil, false
	}
	dec, decErr := utf8cap.DecodeText(data)
	if decErr != nil {
		return rec, nil, false
	}
	rec.Encoding = dec.Encoding
	return rec, dec.Data, true
}

func (ws *Workspace) toRelPosix(raw pathutil.Abs) (pathutil.Abs, string, bool) {
	resolved, err := pathutil.Resolve(string(ws.root), string(raw))
	if err != nil {
		return "", "", false
	}
	if !pathutil.Contains(ws.root, resolved) {
		return "", "", false
	}
	rel, err := filepath.Rel(string(ws.root), string(resolved))
	if err != nil {
		return "", "", false
	}
	relPosix := filepath.ToSlash(rel)
	if relPosix == ".." || strings.HasPrefix(relPosix, "../") {
		return "", "", false
	}
	return resolved, relPosix, true
}

func pathsContainIgnoreFile(paths []pathutil.Abs) bool {
	for _, p := range paths {
		slash := filepath.ToSlash(string(p))
		if ignore.IsIgnoreFile(slash) || strings.HasSuffix(strings.ToLower(slash), "/"+gitInfoExcludeRel) || strings.EqualFold(slash, gitInfoExcludeRel) {
			return true
		}
	}
	return false
}

func (ws *Workspace) Sync() error {
	ws.mu.RLock()
	w := ws.watcher
	ws.mu.RUnlock()
	if w != nil {
		_, _ = w.Drain()
	}
	return ws.syncFullWalk()
}

type walkDirTask struct {
	absDir string
	relDir string
}

func readDirUnsorted(dir string) ([]fs.DirEntry, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	entries, readErr := f.ReadDir(-1)
	closeErr := f.Close()
	if readErr != nil {
		return entries, readErr
	}
	return entries, closeErr
}

func joinAbsChild(dir, base string) string {
	if len(dir) > 0 && (dir[len(dir)-1] == os.PathSeparator || dir[len(dir)-1] == '/') {
		return dir + base
	}
	return dir + string(os.PathSeparator) + base
}

func joinCleanRel(rootPrefix, cleanRoot, relPosix string) string {
	if strings.Contains(relPosix, "//") || strings.HasPrefix(relPosix, "./") || strings.Contains(relPosix, "/./") || strings.HasSuffix(relPosix, "/.") || strings.HasSuffix(relPosix, "/") || strings.ContainsRune(relPosix, '\\') {
		return filepath.Join(cleanRoot, filepath.FromSlash(relPosix))
	}
	if os.PathSeparator == '/' || !strings.ContainsRune(relPosix, '/') {
		return rootPrefix + relPosix
	}
	buf := make([]byte, len(rootPrefix)+len(relPosix))
	copy(buf, rootPrefix)
	n := len(rootPrefix)
	for i := 0; i < len(relPosix); i++ {
		c := relPosix[i]
		if c == '/' {
			c = os.PathSeparator
		}
		buf[n+i] = c
	}
	return string(buf)
}

func (ws *Workspace) syncFullWalk() error {
	changed, ignoreChanged := ws.collectFullWalkChanges()
	if ignoreChanged {
		return ws.Invalidate(nil)
	}
	if len(changed) == 0 {
		return nil
	}
	if len(changed) > 1 {
		sort.Slice(changed, func(i, j int) bool { return changed[i] < changed[j] })
	}
	return ws.Invalidate(changed)
}

func (ws *Workspace) collectFullWalkChanges() ([]pathutil.Abs, bool) {
	ws.mu.RLock()
	defer ws.mu.RUnlock()

	root := string(ws.root)
	matcher := ws.matcher
	files := ws.files
	byRel := ws.byRel
	skippedBin := ws.skippedBinary
	ignoreFiles := ws.ignoreFiles
	pruned := ignore.Pruned(ignore.ProfileWalk)

	seenIgnoreCount := 0
	if key, ok := statGitInfoExclude(root); ok {
		prev, existed := ignoreFiles[gitInfoExcludeRel]
		if !existed || ignoreStatChanged(prev, key) {
			return nil, true
		}
		seenIgnoreCount++
	} else if _, existed := ignoreFiles[gitInfoExcludeRel]; existed {
		return nil, true
	}

	seen := make([]atomic.Bool, len(files))
	var ignoreChanged atomic.Bool

	walkOneDir := func(task walkDirTask, localChanged *[]pathutil.Abs, localSkipped *[]string, localIgnoreCount *int) []walkDirTask {
		if ignoreChanged.Load() {
			return nil
		}
		entries, err := readDirUnsorted(task.absDir)
		if err != nil && len(entries) == 0 {
			return nil
		}
		var childDirs []walkDirTask
		for _, d := range entries {
			if ignoreChanged.Load() {
				return nil
			}
			base := d.Name()
			var relPosix string
			if task.relDir == "" {
				relPosix = base
			} else {
				relPosix = task.relDir + "/" + base
			}
			if d.IsDir() {
				if _, skip := pruned[base]; skip || (matcher == nil && strings.HasPrefix(base, ".") && base != ".agents") || (matcher != nil && matcher.Ignored(relPosix, true)) {
					continue
				}
				childDirs = append(childDirs, walkDirTask{
					absDir: joinAbsChild(task.absDir, base),
					relDir: relPosix,
				})
				continue
			}
			if ignore.IsIgnoreFile(base) && !hasHiddenDirSegment(relPosix) {
				info, iErr := d.Info()
				if iErr == nil && info.Mode().IsRegular() {
					absChild := joinAbsChild(task.absDir, base)
					cur := ignoreStatKey{
						modTime:    info.ModTime().UnixNano(),
						size:       info.Size(),
						changeTime: fileChangeTime(absChild, info),
					}
					prev, existed := ignoreFiles[relPosix]
					if !existed || ignoreStatChanged(prev, cur) {
						ignoreChanged.Store(true)
						return nil
					}
					*localIgnoreCount++
				}
				continue
			}
			if strings.HasPrefix(base, ".") || (matcher != nil && matcher.Ignored(relPosix, false)) {
				continue
			}
			info, iErr := d.Info()
			if iErr != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > MaxFileBytes {
				if fid, ok := byRel[relPosix]; ok && files[fid].Size >= 0 {
					seen[fid].Store(true)
					*localChanged = append(*localChanged, pathutil.Abs(joinAbsChild(task.absDir, base)))
				} else if _, ok := skippedBin[relPosix]; ok {
					*localSkipped = append(*localSkipped, relPosix)
					*localChanged = append(*localChanged, pathutil.Abs(joinAbsChild(task.absDir, base)))
				}
				continue
			}
			mt := info.ModTime().UnixNano()
			sz := info.Size()
			if fid, ok := byRel[relPosix]; ok {
				seen[fid].Store(true)
				if files[fid].Size < 0 {
					if sk, isBin := skippedBin[relPosix]; isBin {
						*localSkipped = append(*localSkipped, relPosix)
						if sk.modTime == mt && sk.size == sz {
							continue
						}
					}
					*localChanged = append(*localChanged, pathutil.Abs(joinAbsChild(task.absDir, base)))
				} else if files[fid].ModTime != mt || files[fid].Size != sz {
					*localChanged = append(*localChanged, pathutil.Abs(joinAbsChild(task.absDir, base)))
				} else if files[fid].ChangeTime != 0 {
					absChild := joinAbsChild(task.absDir, base)
					if ct := fileChangeTime(absChild, info); ct != 0 && ct != files[fid].ChangeTime {
						*localChanged = append(*localChanged, pathutil.Abs(absChild))
					}
				}
			} else {
				if sk, isBin := skippedBin[relPosix]; isBin {
					*localSkipped = append(*localSkipped, relPosix)
					if sk.modTime == mt && sk.size == sz {
						continue
					}
				}
				*localChanged = append(*localChanged, pathutil.Abs(joinAbsChild(task.absDir, base)))
			}
		}
		return childDirs
	}

	var changed []pathutil.Abs
	var allSeenSkipped []string
	rootDirs := walkOneDir(walkDirTask{absDir: root, relDir: ""}, &changed, &allSeenSkipped, &seenIgnoreCount)

	if len(rootDirs) > 0 && !ignoreChanged.Load() {
		workers := runtime.NumCPU()
		if workers > 8 {
			workers = 8
		}
		if workers < 1 {
			workers = 1
		}
		if workers == 1 {
			for head := 0; head < len(rootDirs); head++ {
				if ignoreChanged.Load() {
					break
				}
				sub := walkOneDir(rootDirs[head], &changed, &allSeenSkipped, &seenIgnoreCount)
				if len(sub) > 0 {
					rootDirs = append(rootDirs, sub...)
				}
			}
		} else {
			var (
				qMu     sync.Mutex
				qCond   = sync.NewCond(&qMu)
				queue   = rootDirs
				head    = 0
				pending = len(rootDirs)
			)
			workerChanged := make([][]pathutil.Abs, workers)
			workerSkipped := make([][]string, workers)
			workerIgnoreCount := make([]int, workers)
			var wg sync.WaitGroup
			wg.Add(workers)
			for w := 0; w < workers; w++ {
				go func(wid int) {
					defer wg.Done()
					var localChanged []pathutil.Abs
					var localSkipped []string
					var localIgnoreCount int
					for {
						qMu.Lock()
						for head >= len(queue) && pending > 0 {
							qCond.Wait()
						}
						if head >= len(queue) {
							qMu.Unlock()
							break
						}
						task := queue[head]
						queue[head] = walkDirTask{}
						head++
						if head == len(queue) {
							queue = queue[:0]
							head = 0
						} else if head >= 64 && head*2 >= len(queue) {
							remaining := copy(queue, queue[head:])
							clear(queue[remaining:])
							queue = queue[:remaining]
							head = 0
						}
						qMu.Unlock()

						sub := walkOneDir(task, &localChanged, &localSkipped, &localIgnoreCount)

						qMu.Lock()
						if len(sub) > 0 {
							queue = append(queue, sub...)
							pending += len(sub)
						}
						pending--
						if pending == 0 {
							qCond.Broadcast()
						} else if len(sub) == 1 {
							qCond.Signal()
						} else if len(sub) > 1 {
							qCond.Broadcast()
						}
						qMu.Unlock()
					}
					workerChanged[wid] = localChanged
					workerSkipped[wid] = localSkipped
					workerIgnoreCount[wid] = localIgnoreCount
				}(w)
			}
			wg.Wait()
			for w := 0; w < workers; w++ {
				changed = append(changed, workerChanged[w]...)
				allSeenSkipped = append(allSeenSkipped, workerSkipped[w]...)
				seenIgnoreCount += workerIgnoreCount[w]
			}
		}
	}

	if ignoreChanged.Load() || seenIgnoreCount != len(ignoreFiles) {
		return nil, true
	}

	for fid, rec := range files {
		if !seen[fid].Load() && rec.Size >= 0 {
			changed = append(changed, rec.AbsPath)
		}
	}
	if len(skippedBin) > 0 {
		seenSkipped := make(map[string]struct{}, len(allSeenSkipped))
		for _, rel := range allSeenSkipped {
			seenSkipped[rel] = struct{}{}
		}
		if len(seenSkipped) < len(skippedBin) {
			cleanRoot := filepath.Clean(root)
			rootPrefix := cleanRoot
			if len(rootPrefix) > 0 && rootPrefix[len(rootPrefix)-1] != os.PathSeparator {
				rootPrefix += string(os.PathSeparator)
			}
			for relPosix := range skippedBin {
				if _, ok := seenSkipped[relPosix]; !ok {
					changed = append(changed, pathutil.Abs(joinCleanRel(rootPrefix, cleanRoot, relPosix)))
				}
			}
		}
	}
	return changed, false
}

func (ws *Workspace) markFileDeletedLocked(fid int) bool {
	if ws.files[fid].Size < 0 {
		return false
	}
	ws.corpusBytes -= ws.files[fid].Size
	if ws.corpusBytes < 0 {
		ws.corpusBytes = 0
	}
	ws.files[fid].Content = nil
	ws.files[fid].Size = -1
	ws.files[fid].ModTime = 0
	ws.files[fid].ChangeTime = 0
	return true
}

func (ws *Workspace) Invalidate(paths []pathutil.Abs) error {
	// Serialize full rebuilds against incremental updates without blocking readers during BuildWorkspace.
	ws.rebuildMu.Lock()
	defer ws.rebuildMu.Unlock()

	if len(paths) == 0 || pathsContainIgnoreFile(paths) {
		rebuilt, err := BuildWorkspace(ws.root, ws.budgetBytes)
		if err != nil {
			return err
		}
		ws.mu.Lock()
		ws.mode = rebuilt.mode
		ws.files = rebuilt.files
		ws.byRel = rebuilt.byRel
		ws.skippedBinary = rebuilt.skippedBinary
		ws.ignoreFiles = rebuilt.ignoreFiles
		ws.postings = rebuilt.postings
		ws.nonASCIIFids = rebuilt.nonASCIIFids
		ws.asciiFoldFids = rebuilt.asciiFoldFids
		ws.orderDirty = false
		ws.corpusBytes = rebuilt.corpusBytes
		ws.buildMs = rebuilt.buildMs
		ws.walkMs = rebuilt.walkMs
		ws.generation++
		ws.matcher = rebuilt.matcher
		ws.syncFileReads.Add(rebuilt.buildFileReads)
		ws.mu.Unlock()
		return nil
	}

	ws.mu.Lock()
	defer ws.mu.Unlock()
	if ws.skippedBinary == nil {
		ws.skippedBinary = make(map[string]fileStatKey)
	}
	confirmedRoot, rootErr := pathutil.ConfirmRoot(string(ws.root))
	var verifiedDirs map[string]pathutil.Abs
	var badDirs map[string]bool
	if rootErr == nil {
		verifiedDirs = map[string]pathutil.Abs{
			filepath.Clean(string(ws.root)): confirmedRoot.Real(),
		}
		badDirs = make(map[string]bool)
	}
	changedAny := false
	for _, raw := range paths {
		abs, relPosix, ok := ws.toRelPosix(raw)
		if !ok {
			continue
		}
		fid, exists := ws.byRel[relPosix]
		base := path.Base(relPosix)
		if strings.HasPrefix(base, ".") || (ws.matcher != nil && ws.matcher.Ignored(relPosix, false)) {
			if exists && ws.markFileDeletedLocked(fid) {
				changedAny = true
			}
			if _, wasBin := ws.skippedBinary[relPosix]; wasBin {
				delete(ws.skippedBinary, relPosix)
				changedAny = true
			}
			continue
		}
		st, statErr := os.Lstat(string(abs))
		if statErr != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > MaxFileBytes {
			if exists && ws.markFileDeletedLocked(fid) {
				changedAny = true
			}
			if _, wasBin := ws.skippedBinary[relPosix]; wasBin {
				delete(ws.skippedBinary, relPosix)
				changedAny = true
			}
			continue
		}
		if rootErr != nil {
			continue
		}
		parentDir := filepath.Clean(filepath.Dir(string(abs)))
		if badDirs[parentDir] {
			if exists && ws.markFileDeletedLocked(fid) {
				changedAny = true
			}
			if _, wasBin := ws.skippedBinary[relPosix]; wasBin {
				delete(ws.skippedBinary, relPosix)
				changedAny = true
			}
			continue
		}
		realParent, ok := verifiedDirs[parentDir]
		if !ok {
			safeParent, safeErr := confirmedRoot.ResolveSafe(parentDir)
			if safeErr != nil {
				badDirs[parentDir] = true
				if exists && ws.markFileDeletedLocked(fid) {
					changedAny = true
				}
				if _, wasBin := ws.skippedBinary[relPosix]; wasBin {
					delete(ws.skippedBinary, relPosix)
					changedAny = true
				}
				continue
			}
			realParent = safeParent.Real()
			verifiedDirs[parentDir] = realParent
		}
		realPath := pathutil.Abs(filepath.Join(string(realParent), filepath.Base(string(abs))))
		if !pathutil.Contains(confirmedRoot.Real(), realPath) {
			if exists && ws.markFileDeletedLocked(fid) {
				changedAny = true
			}
			if _, wasBin := ws.skippedBinary[relPosix]; wasBin {
				delete(ws.skippedBinary, relPosix)
				changedAny = true
			}
			continue
		}
		ws.syncFileReads.Add(1)
		data, readErr := os.ReadFile(string(realPath))
		if readErr != nil || len(data) == 0 {
			if exists && ws.markFileDeletedLocked(fid) {
				changedAny = true
			}
			continue
		}
		dec, decErr := utf8cap.DecodeText(data)
		if decErr != nil {
			if errors.Is(decErr, utf8cap.ErrBinaryFile) {
				key := fileStatKey{modTime: st.ModTime().UnixNano(), size: st.Size()}
				if prev, wasBin := ws.skippedBinary[relPosix]; !wasBin || prev != key {
					ws.skippedBinary[relPosix] = key
					changedAny = true
				}
			}
			if exists && ws.markFileDeletedLocked(fid) {
				changedAny = true
			}
			continue
		}
		delete(ws.skippedBinary, relPosix)
		changedAny = true
		textBytes := dec.Data
		nonASCII := hasNonASCIIBytes(textBytes)
		ct := fileChangeTime(string(realPath), st)
		if !exists {
			fid = len(ws.files)
			ws.byRel[relPosix] = fid
			ws.orderDirty = true
			ws.files = append(ws.files, FileRecord{
				RelPosix:    relPosix,
				AbsPath:     abs,
				Size:        st.Size(),
				ModTime:     st.ModTime().UnixNano(),
				ChangeTime:  ct,
				Sensitive:   security.IsSensitivePath(relPosix),
				HasNonASCII: nonASCII,
				Encoding:    dec.Encoding,
			})
			ws.corpusBytes += st.Size()
		} else {
			oldSize := ws.files[fid].Size
			if oldSize < 0 {
				oldSize = 0
			}
			ws.corpusBytes += st.Size() - oldSize
			if ws.corpusBytes < 0 {
				ws.corpusBytes = 0
			}
			ws.files[fid].Size = st.Size()
			ws.files[fid].ModTime = st.ModTime().UnixNano()
			ws.files[fid].ChangeTime = ct
			ws.files[fid].Sensitive = security.IsSensitivePath(relPosix)
			ws.files[fid].HasNonASCII = nonASCII
			ws.files[fid].Encoding = dec.Encoding
		}
		if nonASCII {
			ws.nonASCIIFids = insertSortedUnique(ws.nonASCIIFids, uint32(fid))
			if hasASCIIFoldNonASCIIBytes(textBytes) {
				ws.asciiFoldFids = insertSortedUnique(ws.asciiFoldFids, uint32(fid))
			}
		}
		if ws.mode == ModeFull {
			ws.files[fid].Content = textBytes
		} else {
			ws.files[fid].Content = nil
		}
		seen := make(map[uint32]int, 256)
		tmp := make(map[uint32][]uint32, 256)
		extractFileTrigrams(textBytes, seen, 1, tmp, uint32(fid))
		for tri := range tmp {
			ws.postings[tri] = insertSortedUnique(ws.postings[tri], uint32(fid))
		}
	}
	if changedAny {
		ws.generation++
	}
	return nil
}

func insertSortedUnique(list []uint32, val uint32) []uint32 {
	idx := sort.Search(len(list), func(i int) bool { return list[i] >= val })
	if idx < len(list) && list[idx] == val {
		return list
	}
	list = append(list, 0)
	copy(list[idx+1:], list[idx:])
	list[idx] = val
	return list
}

func isValidSnapshotRel(rel string) bool {
	return rel != "" && rel != ".." && !strings.HasPrefix(rel, "../") && !strings.Contains(rel, "/../") && !filepath.IsAbs(rel)
}

const (
	defaultMaxSnapshotBytes    = 32 * 1024 * 1024
	defaultMaxSnapshotDirBytes = 128 * 1024 * 1024
	defaultMaxSnapshotFiles    = 16
	defaultMaxSnapshotAge      = 7 * 24 * time.Hour
)

var ErrSnapshotTooLarge = errors.New("index snapshot exceeds max size")

func (ws *Workspace) SaveSnapshot(filePath string) error {
	return ws.saveSnapshotV4WithLimit(filePath, defaultMaxSnapshotBytes)
}

func (ws *Workspace) saveSnapshotWithLimit(filePath string, maxBytes int) error {
	return ws.saveSnapshotV4WithLimit(filePath, maxBytes)
}

func (ws *Workspace) saveSnapshotV3WithLimit(filePath string, maxBytes int) error {
	ws.mu.RLock()
	rootStr := string(ws.root)
	var totalPostings uint64
	totalBytes := len(snapshotMagic) + 4 + len(rootStr) + 4
	for _, rec := range ws.files {
		totalBytes += 4 + len(rec.RelPosix) + 17
	}
	totalBytes += 12
	for _, fids := range ws.postings {
		totalPostings += uint64(len(fids))
		totalBytes += 8 + 4*len(fids)
	}
	totalBytes += 4
	for rel := range ws.skippedBinary {
		totalBytes += 4 + len(rel) + 16
	}
	if maxBytes > 0 && totalBytes > maxBytes {
		ws.mu.RUnlock()
		_ = os.Remove(filePath)
		return ErrSnapshotTooLarge
	}

	buf := make([]byte, totalBytes)
	pos := copy(buf, snapshotMagic)
	binary.LittleEndian.PutUint32(buf[pos:], uint32(len(rootStr)))
	pos += 4
	pos += copy(buf[pos:], rootStr)

	binary.LittleEndian.PutUint32(buf[pos:], uint32(len(ws.files)))
	pos += 4
	for _, rec := range ws.files {
		binary.LittleEndian.PutUint32(buf[pos:], uint32(len(rec.RelPosix)))
		pos += 4
		pos += copy(buf[pos:], rec.RelPosix)
		binary.LittleEndian.PutUint64(buf[pos:], uint64(rec.Size))
		binary.LittleEndian.PutUint64(buf[pos+8:], uint64(rec.ModTime))
		var flags uint8
		if rec.HasNonASCII {
			flags |= 1
		}
		buf[pos+16] = flags
		pos += 17
	}

	binary.LittleEndian.PutUint32(buf[pos:], uint32(len(ws.postings)))
	binary.LittleEndian.PutUint64(buf[pos+4:], totalPostings)
	pos += 12
	for tri, fids := range ws.postings {
		binary.LittleEndian.PutUint32(buf[pos:], tri)
		binary.LittleEndian.PutUint32(buf[pos+4:], uint32(len(fids)))
		pos += 8
		for _, fid := range fids {
			binary.LittleEndian.PutUint32(buf[pos:], fid)
			pos += 4
		}
	}

	binary.LittleEndian.PutUint32(buf[pos:], uint32(len(ws.skippedBinary)))
	pos += 4
	for rel, sk := range ws.skippedBinary {
		binary.LittleEndian.PutUint32(buf[pos:], uint32(len(rel)))
		pos += 4
		pos += copy(buf[pos:], rel)
		binary.LittleEndian.PutUint64(buf[pos:], uint64(sk.size))
		binary.LittleEndian.PutUint64(buf[pos+8:], uint64(sk.modTime))
		pos += 16
	}
	ws.mu.RUnlock()

	return writeSnapshotAtomic(filePath, buf)
}

var snapshotRenameStripes [64]sync.Mutex

func snapshotRenameLock(goos, filePath string) *sync.Mutex {
	key := filepath.Clean(filePath)
	if abs, err := filepath.Abs(filePath); err == nil {
		key = abs
	}
	if goos == "windows" || goos == "darwin" {
		key = strings.ToLower(key)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return &snapshotRenameStripes[h.Sum64()%uint64(len(snapshotRenameStripes))]
}

func writeSnapshotAtomic(filePath string, data []byte) error {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(filePath)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := renameSnapshotWithRetry(tmp, filePath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func renameSnapshotWithRetry(tmp, filePath string) error {
	mu := snapshotRenameLock(runtime.GOOS, filePath)
	mu.Lock()
	defer mu.Unlock()

	var lastErr error
	for attempt := 0; attempt <= 6; attempt++ {
		err := os.Rename(tmp, filePath)
		if err == nil {
			return nil
		}
		lastErr = err
		if !isTransientSnapshotRenameErr(err) || attempt == 6 {
			return err
		}
		time.Sleep(time.Duration(12*(attempt+1)) * time.Millisecond)
	}
	return lastErr
}

func isTransientWinErrno(code uintptr) bool {
	return code == 5 || code == 32
}

func sameSnapshotPath(a, b string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func readSnapshotRootHeader(filePath string) (string, bool) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()

	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return "", false
	}
	magic := string(hdr[:len(snapshotMagic)])
	if magic != snapshotMagicV4 && magic != snapshotMagic && magic != snapshotMagicV2 {
		return "", false
	}
	rootLen := binary.LittleEndian.Uint32(hdr[len(snapshotMagic):])
	if rootLen == 0 || rootLen > 16*1024 {
		return "", false
	}
	rootBuf := make([]byte, rootLen)
	if _, err := io.ReadFull(f, rootBuf); err != nil {
		return "", false
	}
	return string(rootBuf), true
}

// PruneSnapshots removes stale temp files, corrupt/oversized/expired snapshots,
// snapshots whose source workspace directory no longer exists, and oldest LRU
// entries exceeding maxFiles or maxTotalBytes.
func PruneSnapshots(dir, keepPath string, maxTotalBytes int64, maxFiles int, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	now := time.Now()
	cleanKeep := ""
	if keepPath != "" {
		cleanKeep = filepath.Clean(keepPath)
	}

	type snapItem struct {
		path    string
		size    int64
		modTime time.Time
		keep    bool
	}
	var kept []snapItem
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		full := filepath.Join(dir, name)
		info, iErr := e.Info()
		if iErr != nil {
			continue
		}
		if strings.HasSuffix(name, ".agyfst.tmp") || (strings.Contains(name, ".agyfst.") && strings.HasSuffix(name, ".tmp")) {
			if now.Sub(info.ModTime()) > 5*time.Minute {
				_ = os.Remove(full)
			}
			continue
		}
		if !strings.HasSuffix(name, ".agyfst") {
			continue
		}
		isKeep := cleanKeep != "" && sameSnapshotPath(filepath.Clean(full), cleanKeep)
		if !isKeep {
			if defaultMaxSnapshotBytes > 0 && info.Size() > defaultMaxSnapshotBytes {
				_ = os.Remove(full)
				continue
			}
			if maxAge > 0 && now.Sub(info.ModTime()) > maxAge {
				_ = os.Remove(full)
				continue
			}
			root, ok := readSnapshotRootHeader(full)
			if !ok {
				_ = os.Remove(full)
				continue
			}
			if st, sErr := os.Stat(root); sErr != nil || !st.IsDir() {
				_ = os.Remove(full)
				continue
			}
		}
		kept = append(kept, snapItem{
			path:    full,
			size:    info.Size(),
			modTime: info.ModTime(),
			keep:    isKeep,
		})
	}

	sort.Slice(kept, func(i, j int) bool {
		if kept[i].keep != kept[j].keep {
			return kept[i].keep
		}
		return kept[i].modTime.After(kept[j].modTime)
	})

	var totalBytes int64
	keptCount := 0
	for _, it := range kept {
		overCount := maxFiles > 0 && keptCount >= maxFiles
		overBytes := maxTotalBytes > 0 && totalBytes+it.size > maxTotalBytes
		if !it.keep && (overCount || overBytes) {
			_ = os.Remove(it.path)
			continue
		}
		totalBytes += it.size
		keptCount++
	}
}
