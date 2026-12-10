package index

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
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

	"agy-dart/internal/ignore"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/utf8cap"
)

const (
	DefaultFullBudgetBytes = 48 * 1024 * 1024
	DefaultMaxWorkspaces   = 4
	MaxFileBytes           = 4 * 1024 * 1024
	DefaultWalkTimeout     = 12 * time.Second
	DefaultWalkMaxDirs     = 20_000
	snapshotMagic          = "AGYFST02"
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

type Workspace struct {
	mu             sync.RWMutex
	id             uint64
	root           pathutil.Abs
	budgetBytes    int64
	mode           Mode
	files          []FileRecord
	byRel          map[string]int
	skippedBinary  map[string]fileStatKey
	postings       map[uint32][]uint32
	nonASCIIFids   []uint32
	orderDirty     bool
	corpusBytes    int64
	buildMs        float64
	walkMs         float64
	cacheHits      uint64
	lastSeq        uint64
	generation     uint64
	matcher        *ignore.Matcher
	buildFileReads int64
	syncFileReads  atomic.Int64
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

func isSensitivePath(relPosix string) bool {
	base := strings.ToLower(path.Base(relPosix))
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return base != ".env.example" && base != ".env.template" && base != ".env.sample"
	}
	ext := path.Ext(base)
	switch ext {
	case ".pem", ".key", ".p12", ".pfx", ".jks", ".keystore":
		return true
	}
	if strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519") || strings.HasPrefix(base, "id_ecdsa") {
		return true
	}
	return strings.Contains(base, "credentials") || strings.Contains(base, "secrets.")
}

func WalkWorkspaceFiles(root pathutil.Abs, includeHidden bool) ([]string, *ignore.Matcher, error) {
	res, err := WalkWorkspaceFilesCtx(context.Background(), root, includeHidden, WalkOptions{})
	return res.Files, res.Matcher, err
}

func WalkWorkspaceFilesCtx(ctx context.Context, root pathutil.Abs, includeHidden bool, opts WalkOptions) (WalkResult, error) {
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
		return WalkResult{}, err
	}
	rootStr := string(absRoot)
	matcher := ignore.Load(rootStr, ignore.ProfileWalk)
	matcher.SetIncludeHidden(includeHidden)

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
	}, err
}

func hasNonASCIIBytes(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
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

func asciiLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + 32
	}
	return b
}

func extractFileTrigrams(b []byte, seen map[uint32]int, stamp int, dst map[uint32][]uint32, fid uint32) {
	for i := 0; i+2 < len(b); i++ {
		tri := uint32(asciiLower(b[i]))<<16 | uint32(asciiLower(b[i+1]))<<8 | uint32(asciiLower(b[i+2]))
		if seen[tri] != stamp {
			seen[tri] = stamp
			dst[tri] = append(dst[tri], fid)
		}
	}
}

func BuildWorkspace(root pathutil.Abs, budgetBytes int64) (*Workspace, error) {
	if budgetBytes <= 0 {
		budgetBytes = DefaultBudgetFromEnv()
	}
	absRoot, err := pathutil.Resolve("", string(root))
	if err != nil {
		return nil, err
	}
	t0 := time.Now()
	rels, matcher, err := WalkWorkspaceFiles(absRoot, false)
	if err != nil {
		return nil, err
	}
	tWalk := time.Since(t0)

	type fileMeta struct {
		rel       string
		abs       pathutil.Abs
		size      int64
		modTime   int64
		valid     bool
		sensitive bool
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
			rel:       rel,
			abs:       abs,
			size:      st.Size(),
			modTime:   st.ModTime().UnixNano(),
			valid:     true,
			sensitive: isSensitivePath(rel),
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
			seen := make(map[uint32]int, 512)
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
					Sensitive:   m.sensitive,
					HasNonASCII: hasNonASCIIBytes(textBytes),
					Encoding:    dec.Encoding,
				}
				if keepContent {
					rec.Content = textBytes
				}
				files[fid] = rec
				extractFileTrigrams(textBytes, seen, fid+1, lm, uint32(fid))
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
		postings:       postings,
		nonASCIIFids:   nonASCIIFids,
		corpusBytes:    corpusBytes,
		buildMs:        float64(time.Since(t0).Microseconds()) / 1000.0,
		walkMs:         float64(tWalk.Microseconds()) / 1000.0,
		generation:     1,
		matcher:        matcher,
		buildFileReads: buildReads.Load(),
	}, nil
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
			if !caseSensitive && len(ws.nonASCIIFids) > 0 {
				out := make([]uint32, len(ws.nonASCIIFids))
				copy(out, ws.nonASCIIFids)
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
	if !caseSensitive && len(ws.nonASCIIFids) > 0 {
		cur = unionSorted(cur, ws.nonASCIIFids)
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

func intersectSorted(a, b []uint32) []uint32 {
	out := a[:0]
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
	if rec.Content != nil && st.Size() == rec.Size && st.ModTime().UnixNano() == rec.ModTime {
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
		if ignore.IsIgnoreFile(filepath.ToSlash(string(p))) {
			return true
		}
	}
	return false
}

func (ws *Workspace) Sync() error {
	ws.mu.RLock()
	root := string(ws.root)
	matcher := ws.matcher
	snapshot := make([]FileRecord, len(ws.files))
	copy(snapshot, ws.files)
	byRel := make(map[string]int, len(ws.byRel))
	for k, v := range ws.byRel {
		byRel[k] = v
	}
	skippedBin := make(map[string]fileStatKey, len(ws.skippedBinary))
	for k, v := range ws.skippedBinary {
		skippedBin[k] = v
	}
	ws.mu.RUnlock()

	seen := make([]bool, len(snapshot))
	seenSkipped := make(map[string]bool, len(skippedBin))
	var changed []pathutil.Abs
	pruned := ignore.Pruned(ignore.ProfileWalk)

	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == root {
			return nil
		}
		rel, rErr := filepath.Rel(root, p)
		if rErr != nil {
			return nil
		}
		relPosix := filepath.ToSlash(rel)
		base := d.Name()
		if d.IsDir() {
			if _, skip := pruned[base]; skip || strings.HasPrefix(base, ".") || (matcher != nil && matcher.Ignored(relPosix, true)) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(base, ".") || (matcher != nil && matcher.Ignored(relPosix, false)) {
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > MaxFileBytes {
			if fid, ok := byRel[relPosix]; ok && snapshot[fid].Size >= 0 {
				seen[fid] = true
				changed = append(changed, pathutil.Abs(p))
			} else if _, ok := skippedBin[relPosix]; ok {
				seenSkipped[relPosix] = true
				changed = append(changed, pathutil.Abs(p))
			}
			return nil
		}
		if fid, ok := byRel[relPosix]; ok {
			seen[fid] = true
			if snapshot[fid].Size < 0 {
				if sk, isBin := skippedBin[relPosix]; isBin {
					seenSkipped[relPosix] = true
					if sk.modTime == info.ModTime().UnixNano() && sk.size == info.Size() {
						return nil
					}
				}
				changed = append(changed, pathutil.Abs(p))
			} else if snapshot[fid].ModTime != info.ModTime().UnixNano() || snapshot[fid].Size != info.Size() {
				changed = append(changed, pathutil.Abs(p))
			}
		} else {
			if sk, isBin := skippedBin[relPosix]; isBin {
				seenSkipped[relPosix] = true
				if sk.modTime == info.ModTime().UnixNano() && sk.size == info.Size() {
					return nil
				}
			}
			changed = append(changed, pathutil.Abs(p))
		}
		return nil
	})

	for fid, rec := range snapshot {
		if !seen[fid] && rec.Size >= 0 {
			changed = append(changed, rec.AbsPath)
		}
	}
	for relPosix := range skippedBin {
		if !seenSkipped[relPosix] {
			changed = append(changed, pathutil.Abs(filepath.Join(root, filepath.FromSlash(relPosix))))
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return ws.Invalidate(changed)
}

func (ws *Workspace) Invalidate(paths []pathutil.Abs) error {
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
		ws.postings = rebuilt.postings
		ws.nonASCIIFids = rebuilt.nonASCIIFids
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
	changedAny := false
	for _, raw := range paths {
		abs, relPosix, ok := ws.toRelPosix(raw)
		if !ok {
			continue
		}
		base := path.Base(relPosix)
		if strings.HasPrefix(base, ".") || (ws.matcher != nil && ws.matcher.Ignored(relPosix, false)) {
			if fid, exists := ws.byRel[relPosix]; exists && ws.files[fid].Size >= 0 {
				ws.files[fid].Content = nil
				ws.files[fid].Size = -1
				ws.files[fid].ModTime = 0
				changedAny = true
			}
			if _, wasBin := ws.skippedBinary[relPosix]; wasBin {
				delete(ws.skippedBinary, relPosix)
				changedAny = true
			}
			continue
		}
		st, statErr := os.Lstat(string(abs))
		fid, exists := ws.byRel[relPosix]
		if statErr != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > MaxFileBytes {
			if exists && ws.files[fid].Size >= 0 {
				ws.files[fid].Content = nil
				ws.files[fid].Size = -1
				ws.files[fid].ModTime = 0
				changedAny = true
			}
			if _, wasBin := ws.skippedBinary[relPosix]; wasBin {
				delete(ws.skippedBinary, relPosix)
				changedAny = true
			}
			continue
		}
		ws.syncFileReads.Add(1)
		data, readErr := os.ReadFile(string(abs))
		if readErr != nil || len(data) == 0 {
			if exists && ws.files[fid].Size >= 0 {
				ws.files[fid].Content = nil
				ws.files[fid].Size = -1
				ws.files[fid].ModTime = 0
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
			if exists && ws.files[fid].Size >= 0 {
				ws.files[fid].Content = nil
				ws.files[fid].Size = -1
				ws.files[fid].ModTime = 0
				changedAny = true
			}
			continue
		}
		delete(ws.skippedBinary, relPosix)
		changedAny = true
		textBytes := dec.Data
		nonASCII := hasNonASCIIBytes(textBytes)
		if !exists {
			fid = len(ws.files)
			ws.byRel[relPosix] = fid
			ws.orderDirty = true
			ws.files = append(ws.files, FileRecord{
				RelPosix:    relPosix,
				AbsPath:     abs,
				Size:        st.Size(),
				ModTime:     st.ModTime().UnixNano(),
				Sensitive:   isSensitivePath(relPosix),
				HasNonASCII: nonASCII,
				Encoding:    dec.Encoding,
			})
		} else {
			ws.files[fid].Size = st.Size()
			ws.files[fid].ModTime = st.ModTime().UnixNano()
			ws.files[fid].HasNonASCII = nonASCII
			ws.files[fid].Encoding = dec.Encoding
		}
		if nonASCII {
			ws.nonASCIIFids = insertSortedUnique(ws.nonASCIIFids, uint32(fid))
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

func (ws *Workspace) SaveSnapshot(filePath string) error {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return err
	}
	tmp := filePath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 64*1024)
	if _, err := bw.WriteString(snapshotMagic); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	writeStr := func(s string) error {
		if err := binary.Write(bw, binary.LittleEndian, uint32(len(s))); err != nil {
			return err
		}
		_, err := bw.WriteString(s)
		return err
	}
	if err := writeStr(string(ws.root)); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := binary.Write(bw, binary.LittleEndian, uint32(len(ws.files))); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	for _, rec := range ws.files {
		if err := writeStr(rec.RelPosix); err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
		if err := binary.Write(bw, binary.LittleEndian, rec.Size); err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
		if err := binary.Write(bw, binary.LittleEndian, rec.ModTime); err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
		var flags uint8
		if rec.HasNonASCII {
			flags |= 1
		}
		if err := binary.Write(bw, binary.LittleEndian, flags); err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
	}
	if err := binary.Write(bw, binary.LittleEndian, uint32(len(ws.postings))); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	for tri, fids := range ws.postings {
		if err := binary.Write(bw, binary.LittleEndian, tri); err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
		if err := binary.Write(bw, binary.LittleEndian, uint32(len(fids))); err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
		for _, fid := range fids {
			if err := binary.Write(bw, binary.LittleEndian, fid); err != nil {
				f.Close()
				os.Remove(tmp)
				return err
			}
		}
	}
	if err := bw.Flush(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, filePath)
}

func LoadSnapshot(filePath string, expectedRoot pathutil.Abs, budgetBytes int64) (*Workspace, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 64*1024)
	magic := make([]byte, len(snapshotMagic))
	if _, err := io.ReadFull(br, magic); err != nil || string(magic) != snapshotMagic {
		return nil, errors.New("invalid snapshot magic")
	}
	readStr := func() (string, error) {
		var n uint32
		if err := binary.Read(br, binary.LittleEndian, &n); err != nil {
			return "", err
		}
		if n > 16*1024 {
			return "", errors.New("corrupt string length")
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(br, buf); err != nil {
			return "", err
		}
		return string(buf), nil
	}
	rawRoot, err := readStr()
	if err != nil {
		return nil, err
	}
	root := pathutil.Abs(rawRoot)
	if expectedRoot != "" && NormalizeRoot(root) != NormalizeRoot(expectedRoot) {
		return nil, errors.New("snapshot root mismatch")
	}
	var fileCount uint32
	if err := binary.Read(br, binary.LittleEndian, &fileCount); err != nil {
		return nil, err
	}
	if fileCount > 500000 {
		return nil, errors.New("snapshot fileCount exceeds safety limit")
	}
	files := make([]FileRecord, fileCount)
	byRel := make(map[string]int, fileCount)
	var nonASCIIFids []uint32
	var corpusBytes int64
	for i := uint32(0); i < fileCount; i++ {
		rel, err := readStr()
		if err != nil {
			return nil, err
		}
		if rel == "" || rel == ".." || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../") || filepath.IsAbs(rel) {
			return nil, errors.New("invalid relative path in snapshot")
		}
		var sz, mt int64
		if err := binary.Read(br, binary.LittleEndian, &sz); err != nil {
			return nil, err
		}
		if err := binary.Read(br, binary.LittleEndian, &mt); err != nil {
			return nil, err
		}
		var flags uint8
		if err := binary.Read(br, binary.LittleEndian, &flags); err != nil {
			return nil, err
		}
		hasNonASCII := (flags & 1) != 0
		files[i] = FileRecord{
			RelPosix:    rel,
			AbsPath:     pathutil.Abs(filepath.Join(string(root), filepath.FromSlash(rel))),
			Size:        sz,
			ModTime:     mt,
			Sensitive:   isSensitivePath(rel),
			HasNonASCII: hasNonASCII,
		}
		if hasNonASCII {
			nonASCIIFids = append(nonASCIIFids, i)
		}
		byRel[rel] = int(i)
		corpusBytes += sz
	}
	var triCount uint32
	if err := binary.Read(br, binary.LittleEndian, &triCount); err != nil {
		return nil, err
	}
	if triCount > 2000000 {
		return nil, errors.New("snapshot triCount exceeds safety limit")
	}
	postings := make(map[uint32][]uint32, triCount)
	for i := uint32(0); i < triCount; i++ {
		var tri, n uint32
		if err := binary.Read(br, binary.LittleEndian, &tri); err != nil {
			return nil, err
		}
		if err := binary.Read(br, binary.LittleEndian, &n); err != nil {
			return nil, err
		}
		if n > fileCount {
			return nil, errors.New("snapshot posting list exceeds fileCount")
		}
		fids := make([]uint32, n)
		for j := uint32(0); j < n; j++ {
			if err := binary.Read(br, binary.LittleEndian, &fids[j]); err != nil {
				return nil, err
			}
			if fids[j] >= fileCount {
				return nil, errors.New("snapshot fid out of range")
			}
		}
		postings[tri] = fids
	}
	if budgetBytes <= 0 {
		budgetBytes = DefaultBudgetFromEnv()
	}
	return &Workspace{
		id:            nextWorkspaceID.Add(1),
		root:          root,
		budgetBytes:   budgetBytes,
		mode:          ModeTrigramOnly,
		files:         files,
		byRel:         byRel,
		skippedBinary: make(map[string]fileStatKey),
		postings:      postings,
		nonASCIIFids:  nonASCIIFids,
		corpusBytes:   corpusBytes,
		generation:    1,
		matcher:       ignore.Load(string(root), ignore.ProfileWalk),
	}, nil
}

type buildFlight struct {
	done               chan struct{}
	ws                 *Workspace
	err                error
	pendingFullRebuild bool
	pendingInvalidates []pathutil.Abs
}

type Pool struct {
	mu          sync.Mutex
	maxCount    int
	budgetBytes int64
	seq         uint64
	entries     map[string]*Workspace
	inflight    map[string]*buildFlight
	revs        map[string]uint64
}

func NewPool(maxCount int, budgetBytes int64) *Pool {
	if maxCount <= 0 {
		maxCount = DefaultMaxWorkspaces
	}
	if budgetBytes <= 0 {
		budgetBytes = DefaultBudgetFromEnv()
	}
	return &Pool{
		maxCount:    maxCount,
		budgetBytes: budgetBytes,
		entries:     make(map[string]*Workspace),
		inflight:    make(map[string]*buildFlight),
		revs:        make(map[string]uint64),
	}
}

func (p *Pool) Revision(root pathutil.Abs) uint64 {
	if p == nil {
		return 0
	}
	key := NormalizeRoot(root)
	p.mu.Lock()
	rev := p.revs[key]
	p.mu.Unlock()
	return rev
}

func (p *Pool) Get(root pathutil.Abs) *Workspace {
	key := NormalizeRoot(root)
	p.mu.Lock()
	defer p.mu.Unlock()
	ws := p.entries[key]
	if ws != nil {
		p.seq++
		ws.lastSeq = p.seq
	}
	return ws
}

func (p *Pool) Put(ws *Workspace) {
	key := NormalizeRoot(ws.root)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.putLocked(key, ws)
}

func (p *Pool) startFlightLocked(key string, root pathutil.Abs) (*buildFlight, bool) {
	if fl, ok := p.inflight[key]; ok {
		return fl, false
	}
	fl := &buildFlight{done: make(chan struct{})}
	p.inflight[key] = fl
	budget := p.budgetBytes
	go func() {
		ws, err := BuildWorkspace(root, budget)
		for err == nil && ws != nil {
			p.mu.Lock()
			full := fl.pendingFullRebuild
			paths := fl.pendingInvalidates
			fl.pendingFullRebuild = false
			fl.pendingInvalidates = nil
			if !full && len(paths) == 0 {
				p.putLocked(key, ws)
				delete(p.inflight, key)
				fl.ws = ws
				p.mu.Unlock()
				close(fl.done)
				return
			}
			p.mu.Unlock()
			if full {
				err = ws.Invalidate(nil)
			} else {
				err = ws.Invalidate(paths)
			}
		}
		p.mu.Lock()
		fl.ws = ws
		fl.err = err
		delete(p.inflight, key)
		p.mu.Unlock()
		close(fl.done)
	}()
	return fl, true
}

func (p *Pool) putLocked(key string, ws *Workspace) {
	if _, exists := p.entries[key]; !exists && len(p.entries) >= p.maxCount {
		var oldestKey string
		var oldestSeq uint64
		for k, v := range p.entries {
			if oldestKey == "" || v.lastSeq < oldestSeq {
				oldestKey = k
				oldestSeq = v.lastSeq
			}
		}
		if oldestKey != "" {
			delete(p.entries, oldestKey)
			if p.revs == nil {
				p.revs = make(map[string]uint64)
			}
			p.revs[oldestKey]++
		}
	}
	p.seq++
	ws.lastSeq = p.seq
	if p.revs == nil {
		p.revs = make(map[string]uint64)
	}
	p.revs[key]++
	p.entries[key] = ws
}

func (p *Pool) Invalidate(root pathutil.Abs, paths []pathutil.Abs) error {
	key := NormalizeRoot(root)
	p.mu.Lock()
	if fl, ok := p.inflight[key]; ok {
		if len(paths) == 0 || pathsContainIgnoreFile(paths) {
			fl.pendingFullRebuild = true
			fl.pendingInvalidates = nil
		} else if !fl.pendingFullRebuild {
			fl.pendingInvalidates = append(fl.pendingInvalidates, paths...)
		}
		p.mu.Unlock()
		return nil
	}
	ws := p.entries[key]
	p.mu.Unlock()
	if ws != nil {
		return ws.Invalidate(paths)
	}
	return nil
}

func (p *Pool) Warm(root pathutil.Abs) {
	p.EnsureAsync(root)
}

func (p *Pool) EnsureAsync(root pathutil.Abs) {
	key := NormalizeRoot(root)
	p.mu.Lock()
	if p.entries[key] != nil {
		p.mu.Unlock()
		return
	}
	p.startFlightLocked(key, root)
	p.mu.Unlock()
}

func (p *Pool) GetOrBuild(root pathutil.Abs) (*Workspace, error) {
	key := NormalizeRoot(root)
	p.mu.Lock()
	if ws := p.entries[key]; ws != nil {
		p.seq++
		ws.lastSeq = p.seq
		p.mu.Unlock()
		return ws, nil
	}
	fl, _ := p.startFlightLocked(key, root)
	p.mu.Unlock()
	<-fl.done
	return fl.ws, fl.err
}
