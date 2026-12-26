package index

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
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

	"agy-dart/internal/ignore"
	"agy-dart/internal/pathutil"
)

const (
	DefaultFullBudgetBytes = 48 * 1024 * 1024
	DefaultMaxWorkspaces   = 4
	MaxFileBytes           = 4 * 1024 * 1024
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
	Content     []byte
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
	rels, matcher, _, err := walkWorkspaceFilesAndIgnore(root, includeHidden, false)
	return rels, matcher, err
}

func walkWorkspaceFilesAndIgnore(root pathutil.Abs, includeHidden, collectIgnore bool) ([]string, *ignore.Matcher, map[string]ignoreStatKey, error) {
	absRoot, err := pathutil.Resolve("", string(root))
	if err != nil {
		return nil, nil, nil, err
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
	err = filepath.WalkDir(rootStr, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == rootStr {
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
	return rels, matcher, ignoreFiles, err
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
	if budgetBytes <= 0 {
		budgetBytes = DefaultBudgetFromEnv()
	}
	absRoot, err := pathutil.Resolve("", string(root))
	if err != nil {
		return nil, err
	}
	t0 := time.Now()
	rels, matcher, ignoreFiles, err := walkWorkspaceFilesAndIgnore(absRoot, false, true)
	if err != nil {
		return nil, err
	}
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
			sensitive:  isSensitivePath(rel),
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
				data, readErr := os.ReadFile(string(m.abs))
				if readErr != nil || len(data) == 0 || len(data) > MaxFileBytes {
					continue
				}
				if ignore.LikelyBinary(data) {
					if localSkipped[wid] == nil {
						localSkipped[wid] = make(map[string]fileStatKey)
					}
					localSkipped[wid][m.rel] = fileStatKey{modTime: m.modTime, size: m.size}
					continue
				}
				localBytes += int64(len(data))
				rec := FileRecord{
					RelPosix:    m.rel,
					AbsPath:     m.abs,
					Size:        int64(len(data)),
					ModTime:     m.modTime,
					ChangeTime:  m.changeTime,
					Sensitive:   m.sensitive,
					HasNonASCII: hasNonASCIIBytes(data),
				}
				if keepContent {
					rec.Content = data
				}
				files[fid] = rec
				if rec.HasNonASCII && hasASCIIFoldNonASCIIBytes(data) {
					asciiFoldFlags[fid] = true
				}
				extractFileTrigramsFast(data, tb, seen, fid+1, lm, uint32(fid))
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
		id:            nextWorkspaceID.Add(1),
		root:          absRoot,
		budgetBytes:   budgetBytes,
		mode:          mode,
		files:         compact,
		byRel:         byRel,
		skippedBinary: skippedBinary,
		ignoreFiles:   ignoreFiles,
		postings:      postings,
		nonASCIIFids:  nonASCIIFids,
		asciiFoldFids: asciiFoldFids,
		corpusBytes:   corpusBytes,
		buildMs:       float64(time.Since(t0).Microseconds()) / 1000.0,
		walkMs:        float64(tWalk.Microseconds()) / 1000.0,
		generation:    1,
		matcher:       matcher,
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
	if err != nil || len(data) == 0 || ignore.LikelyBinary(data) {
		return rec, nil, false
	}
	return rec, data, true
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
				if _, skip := pruned[base]; skip || strings.HasPrefix(base, ".") || (matcher != nil && matcher.Ignored(relPosix, true)) {
					continue
				}
				childDirs = append(childDirs, walkDirTask{
					absDir: joinAbsChild(task.absDir, base),
					relDir: relPosix,
				})
				continue
			}
			if ignore.IsIgnoreFile(base) {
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

func (ws *Workspace) Invalidate(paths []pathutil.Abs) error {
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
				ws.files[fid].ChangeTime = 0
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
				ws.files[fid].ChangeTime = 0
				changedAny = true
			}
			if _, wasBin := ws.skippedBinary[relPosix]; wasBin {
				delete(ws.skippedBinary, relPosix)
				changedAny = true
			}
			continue
		}
		data, readErr := os.ReadFile(string(abs))
		if readErr != nil || len(data) == 0 {
			if exists && ws.files[fid].Size >= 0 {
				ws.files[fid].Content = nil
				ws.files[fid].Size = -1
				ws.files[fid].ModTime = 0
				ws.files[fid].ChangeTime = 0
				changedAny = true
			}
			continue
		}
		if ignore.LikelyBinary(data) {
			key := fileStatKey{modTime: st.ModTime().UnixNano(), size: st.Size()}
			if prev, wasBin := ws.skippedBinary[relPosix]; !wasBin || prev != key {
				ws.skippedBinary[relPosix] = key
				changedAny = true
			}
			if exists && ws.files[fid].Size >= 0 {
				ws.files[fid].Content = nil
				ws.files[fid].Size = -1
				ws.files[fid].ModTime = 0
				ws.files[fid].ChangeTime = 0
				changedAny = true
			}
			continue
		}
		delete(ws.skippedBinary, relPosix)
		changedAny = true
		nonASCII := hasNonASCIIBytes(data)
		ct := fileChangeTime(string(abs), st)
		if !exists {
			fid = len(ws.files)
			ws.byRel[relPosix] = fid
			ws.orderDirty = true
			ws.files = append(ws.files, FileRecord{
				RelPosix:    relPosix,
				AbsPath:     abs,
				Size:        int64(len(data)),
				ModTime:     st.ModTime().UnixNano(),
				ChangeTime:  ct,
				Sensitive:   isSensitivePath(relPosix),
				HasNonASCII: nonASCII,
			})
		} else {
			ws.files[fid].Size = int64(len(data))
			ws.files[fid].ModTime = st.ModTime().UnixNano()
			ws.files[fid].ChangeTime = ct
			ws.files[fid].HasNonASCII = nonASCII
		}
		if nonASCII {
			ws.nonASCIIFids = insertSortedUnique(ws.nonASCIIFids, uint32(fid))
			if hasASCIIFoldNonASCIIBytes(data) {
				ws.asciiFoldFids = insertSortedUnique(ws.asciiFoldFids, uint32(fid))
			}
		}
		if ws.mode == ModeFull {
			ws.files[fid].Content = data
		} else {
			ws.files[fid].Content = nil
		}
		seen := make(map[uint32]int, 256)
		tmp := make(map[uint32][]uint32, 256)
		extractFileTrigrams(data, seen, 1, tmp, uint32(fid))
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

func LoadSnapshot(filePath string, expectedRoot pathutil.Abs, budgetBytes int64) (*Workspace, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	if len(data) < len(snapshotMagic) {
		return nil, errors.New("invalid snapshot magic")
	}
	var isV3 bool
	switch string(data[:len(snapshotMagic)]) {
	case snapshotMagicV4:
		return loadSnapshotV4(data, expectedRoot, budgetBytes)
	case snapshotMagic:
		isV3 = true
	case snapshotMagicV2:
		isV3 = false
	default:
		return nil, errors.New("invalid snapshot magic")
	}
	pos := len(snapshotMagic)

	readU32 := func() (uint32, error) {
		if len(data)-pos < 4 {
			return 0, io.ErrUnexpectedEOF
		}
		v := binary.LittleEndian.Uint32(data[pos:])
		pos += 4
		return v, nil
	}
	readU64 := func() (uint64, error) {
		if len(data)-pos < 8 {
			return 0, io.ErrUnexpectedEOF
		}
		v := binary.LittleEndian.Uint64(data[pos:])
		pos += 8
		return v, nil
	}
	readStr := func() (string, error) {
		n, err := readU32()
		if err != nil {
			return "", err
		}
		if n > 16*1024 {
			return "", errors.New("corrupt string length")
		}
		if uint64(n) > uint64(len(data)-pos) {
			return "", io.ErrUnexpectedEOF
		}
		s := string(data[pos : pos+int(n)])
		pos += int(n)
		return s, nil
	}

	rawRoot, err := readStr()
	if err != nil {
		return nil, err
	}
	root := pathutil.Abs(rawRoot)
	if expectedRoot != "" && NormalizeRoot(root) != NormalizeRoot(expectedRoot) {
		return nil, errors.New("snapshot root mismatch")
	}

	fileCount, err := readU32()
	if err != nil {
		return nil, err
	}
	if fileCount > 500000 {
		return nil, errors.New("snapshot fileCount exceeds safety limit")
	}
	if uint64(fileCount)*21 > uint64(len(data)-pos) {
		return nil, io.ErrUnexpectedEOF
	}

	cleanRoot := filepath.Clean(string(root))
	rootPrefix := cleanRoot
	if len(rootPrefix) > 0 && rootPrefix[len(rootPrefix)-1] != os.PathSeparator {
		rootPrefix += string(os.PathSeparator)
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
		if !isValidSnapshotRel(rel) {
			return nil, errors.New("invalid relative path in snapshot")
		}
		if len(data)-pos < 17 {
			return nil, io.ErrUnexpectedEOF
		}
		sz := int64(binary.LittleEndian.Uint64(data[pos:]))
		mt := int64(binary.LittleEndian.Uint64(data[pos+8:]))
		flags := data[pos+16]
		pos += 17
		hasNonASCII := (flags & 1) != 0
		files[i] = FileRecord{
			RelPosix:    rel,
			AbsPath:     pathutil.Abs(joinCleanRel(rootPrefix, cleanRoot, rel)),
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

	triCount, err := readU32()
	if err != nil {
		return nil, err
	}
	if triCount > 2000000 {
		return nil, errors.New("snapshot triCount exceeds safety limit")
	}
	if uint64(triCount)*8 > uint64(len(data)-pos) {
		return nil, io.ErrUnexpectedEOF
	}

	postings := make(map[uint32][]uint32, triCount)
	if isV3 {
		totalPostings, err := readU64()
		if err != nil {
			return nil, err
		}
		if totalPostings > uint64(len(data)-pos)/4 {
			return nil, io.ErrUnexpectedEOF
		}
		arena := make([]uint32, totalPostings)
		arenaPos := 0
		for i := uint32(0); i < triCount; i++ {
			if len(data)-pos < 8 {
				return nil, io.ErrUnexpectedEOF
			}
			tri := binary.LittleEndian.Uint32(data[pos:])
			n := binary.LittleEndian.Uint32(data[pos+4:])
			pos += 8
			if n > fileCount {
				return nil, errors.New("snapshot posting list exceeds fileCount")
			}
			if uint64(n) > uint64(len(data)-pos)/4 {
				return nil, io.ErrUnexpectedEOF
			}
			if int(n) > len(arena)-arenaPos {
				return nil, errors.New("snapshot posting total mismatch")
			}
			fids := arena[arenaPos : arenaPos+int(n) : arenaPos+int(n)]
			arenaPos += int(n)
			for j := 0; j < int(n); j++ {
				fid := binary.LittleEndian.Uint32(data[pos:])
				pos += 4
				if fid >= fileCount {
					return nil, errors.New("snapshot fid out of range")
				}
				fids[j] = fid
			}
			postings[tri] = fids
		}
		if arenaPos != len(arena) {
			return nil, errors.New("snapshot posting total mismatch")
		}
	} else {
		var slab []uint32
		slabPos := 0
		for i := uint32(0); i < triCount; i++ {
			if len(data)-pos < 8 {
				return nil, io.ErrUnexpectedEOF
			}
			tri := binary.LittleEndian.Uint32(data[pos:])
			n := binary.LittleEndian.Uint32(data[pos+4:])
			pos += 8
			if n > fileCount {
				return nil, errors.New("snapshot posting list exceeds fileCount")
			}
			if uint64(n) > uint64(len(data)-pos)/4 {
				return nil, io.ErrUnexpectedEOF
			}
			if len(slab)-slabPos < int(n) {
				remU32 := (len(data) - pos) / 4
				allocN := int(n)
				if allocN < 16384 {
					allocN = 16384
				}
				if allocN > remU32 {
					allocN = remU32
				}
				slab = make([]uint32, allocN)
				slabPos = 0
			}
			fids := slab[slabPos : slabPos+int(n) : slabPos+int(n)]
			slabPos += int(n)
			for j := 0; j < int(n); j++ {
				fid := binary.LittleEndian.Uint32(data[pos:])
				pos += 4
				if fid >= fileCount {
					return nil, errors.New("snapshot fid out of range")
				}
				fids[j] = fid
			}
			postings[tri] = fids
		}
	}

	var skippedBinary map[string]fileStatKey
	if isV3 {
		skippedCount, err := readU32()
		if err != nil {
			return nil, err
		}
		if skippedCount > 500000 {
			return nil, errors.New("snapshot skippedBinary exceeds safety limit")
		}
		if uint64(skippedCount)*20 > uint64(len(data)-pos) {
			return nil, io.ErrUnexpectedEOF
		}
		skippedBinary = make(map[string]fileStatKey, skippedCount)
		for i := uint32(0); i < skippedCount; i++ {
			rel, err := readStr()
			if err != nil {
				return nil, err
			}
			if !isValidSnapshotRel(rel) {
				return nil, errors.New("invalid relative path in snapshot")
			}
			if len(data)-pos < 16 {
				return nil, io.ErrUnexpectedEOF
			}
			sz := int64(binary.LittleEndian.Uint64(data[pos:]))
			mt := int64(binary.LittleEndian.Uint64(data[pos+8:]))
			pos += 16
			skippedBinary[rel] = fileStatKey{modTime: mt, size: sz}
		}
	} else {
		skippedBinary = make(map[string]fileStatKey)
	}

	if budgetBytes <= 0 {
		budgetBytes = DefaultBudgetFromEnv()
	}
	matcher := ignore.Load(string(root), ignore.ProfileWalk)
	return &Workspace{
		id:            nextWorkspaceID.Add(1),
		root:          root,
		budgetBytes:   budgetBytes,
		mode:          ModeTrigramOnly,
		files:         files,
		byRel:         byRel,
		skippedBinary: skippedBinary,
		ignoreFiles:   collectIgnoreFiles(string(root), matcher),
		postings:      postings,
		nonASCIIFids:  nonASCIIFids,
		asciiFoldFids: nonASCIIFids,
		corpusBytes:   corpusBytes,
		generation:    1,
		matcher:       matcher,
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
	snapshotDir string
	closed      bool
	snapWG      sync.WaitGroup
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

func (p *Pool) SetSnapshotDir(dir string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.snapshotDir = strings.TrimSpace(dir)
	p.mu.Unlock()
}

func (p *Pool) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	for k := range p.entries {
		delete(p.entries, k)
	}
	p.mu.Unlock()
	p.snapWG.Wait()
}

func snapshotPathForKey(dir, key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".agyfst")
}

func (ws *Workspace) hasSnapChangeTime() bool {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	return ws.snapHasChangeTime
}

func (ws *Workspace) hasIgnoredIndexedFile() bool {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	if ws.matcher == nil {
		return false
	}
	for i := range ws.files {
		rec := &ws.files[i]
		if rec.Size >= 0 && ws.matcher.Ignored(rec.RelPosix, false) {
			return true
		}
	}
	return false
}

func (p *Pool) saveSnapshotAsync(ws *Workspace, snapDir, snapPath string) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.snapWG.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.snapWG.Done()
		_ = ws.SaveSnapshot(snapPath)
		PruneSnapshots(snapDir, snapPath, defaultMaxSnapshotDirBytes, defaultMaxSnapshotFiles, defaultMaxSnapshotAge)
	}()
}

func (p *Pool) startFlightLocked(key string, root pathutil.Abs) (*buildFlight, bool) {
	if fl, ok := p.inflight[key]; ok {
		return fl, false
	}
	fl := &buildFlight{done: make(chan struct{})}
	p.inflight[key] = fl
	budget := p.budgetBytes
	snapDir := p.snapshotDir
	go func() {
		var (
			ws       *Workspace
			err      error
			fromSnap bool
			snapPath string
		)
		if snapDir != "" {
			snapPath = snapshotPathForKey(snapDir, key)
			if loaded, loadErr := LoadSnapshot(snapPath, root, budget); loadErr == nil && loaded != nil && loaded.hasSnapChangeTime() {
				ws = loaded
				fromSnap = true
				now := time.Now()
				_ = os.Chtimes(snapPath, now, now)
				if ws.hasIgnoredIndexedFile() {
					err = ws.Invalidate(nil)
				} else {
					_ = ws.syncFullWalk()
				}
				if err == nil && ws.Generation() > 1 {
					p.saveSnapshotAsync(ws, snapDir, snapPath)
				}
			}
		}
		if ws == nil {
			ws, err = BuildWorkspace(root, budget)
		}
		if err == nil && ws != nil && snapPath != "" && !fromSnap {
			p.saveSnapshotAsync(ws, snapDir, snapPath)
		}
		for err == nil && ws != nil {
			p.mu.Lock()
			if p.closed {
				delete(p.inflight, key)
				fl.ws = nil
				fl.err = errors.New("index pool closed")
				p.mu.Unlock()
				close(fl.done)
				return
			}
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

// WaitBrief returns the loaded workspace immediately if warm. Otherwise it only waits up to
// maxWait when a persisted snapshot file exists on disk so cold builds never block callers.
func (p *Pool) WaitBrief(root pathutil.ConfirmedRoot, maxWait time.Duration) *Workspace {
	if p == nil {
		return nil
	}
	realRoot := root.Real()
	if realRoot == "" {
		return nil
	}
	key := NormalizeRoot(realRoot)
	p.mu.Lock()
	if ws := p.entries[key]; ws != nil {
		p.seq++
		ws.lastSeq = p.seq
		p.mu.Unlock()
		return ws
	}
	snapDir := p.snapshotDir
	p.mu.Unlock()

	if snapDir == "" || maxWait <= 0 {
		return nil
	}
	snapPath := snapshotPathForKey(snapDir, key)
	if st, err := os.Stat(snapPath); err != nil || st.IsDir() {
		return nil
	}

	p.mu.Lock()
	if ws := p.entries[key]; ws != nil {
		p.seq++
		ws.lastSeq = p.seq
		p.mu.Unlock()
		return ws
	}
	fl, _ := p.startFlightLocked(key, realRoot)
	p.mu.Unlock()

	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	select {
	case <-fl.done:
		if fl.err != nil {
			return nil
		}
		p.mu.Lock()
		if ws := p.entries[key]; ws != nil {
			p.seq++
			ws.lastSeq = p.seq
			p.mu.Unlock()
			return ws
		}
		p.mu.Unlock()
		return fl.ws
	case <-timer.C:
		return nil
	}
}
