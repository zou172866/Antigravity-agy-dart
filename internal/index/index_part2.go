package index

import (
	"agy-dart/internal/ignore"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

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
			Sensitive:   security.IsSensitivePath(rel),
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
			// Cap slice capacity to exact length so future append in Invalidate reallocates instead of overwriting adjacent postings.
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
	mu           sync.Mutex
	snapWG       sync.WaitGroup
	maxCount     int
	budgetBytes  int64
	watchEnabled bool
	snapshotDir  string
	closed       bool
	seq          uint64
	entries      map[string]*Workspace
	inflight     map[string]*buildFlight
	revs         map[string]uint64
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
	evicted := p.putLocked(key, ws)
	p.mu.Unlock()
	for _, old := range evicted {
		old.Close()
	}
}

func (p *Pool) EnableWatch() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.watchEnabled = true
	existing := make([]*Workspace, 0, len(p.entries))
	for _, ws := range p.entries {
		existing = append(existing, ws)
	}
	p.mu.Unlock()
	for _, ws := range existing {
		ws.StartWatch()
	}
}

func (p *Pool) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	toClose := make([]*Workspace, 0, len(p.entries))
	for k, ws := range p.entries {
		toClose = append(toClose, ws)
		delete(p.entries, k)
	}
	p.mu.Unlock()
	for _, ws := range toClose {
		ws.Close()
	}
	p.snapWG.Wait()
}

func (p *Pool) SetSnapshotDir(dir string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.snapshotDir = strings.TrimSpace(dir)
	p.mu.Unlock()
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
	watch := p.watchEnabled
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
					if err == nil && watch {
						ws.StartWatch()
					}
				} else if !watch || !ws.StartWatch() {
					_ = ws.syncFullWalk()
				}
				if err == nil && ws.Generation() > 1 {
					p.saveSnapshotAsync(ws, snapDir, snapPath)
				}
			}
		}
		if ws == nil {
			ws, err = buildWorkspaceInternal(root, budget, watch)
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
				ws.Close()
				close(fl.done)
				return
			}
			full := fl.pendingFullRebuild
			paths := fl.pendingInvalidates
			fl.pendingFullRebuild = false
			fl.pendingInvalidates = nil
			if !full && len(paths) == 0 {
				evicted := p.putLocked(key, ws)
				delete(p.inflight, key)
				fl.ws = ws
				p.mu.Unlock()
				for _, old := range evicted {
					old.Close()
				}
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

func (p *Pool) putLocked(key string, ws *Workspace) []*Workspace {
	var evicted []*Workspace
	if prev, exists := p.entries[key]; exists && prev != nil && prev != ws {
		evicted = append(evicted, prev)
	} else if !exists && len(p.entries) >= p.maxCount {
		var oldestKey string
		var oldestSeq uint64
		for k, v := range p.entries {
			if oldestKey == "" || v.lastSeq < oldestSeq {
				oldestKey = k
				oldestSeq = v.lastSeq
			}
		}
		if oldestKey != "" {
			if old := p.entries[oldestKey]; old != nil {
				evicted = append(evicted, old)
			}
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
	return evicted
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

func (p *Pool) WaitBrief(root pathutil.Abs, d time.Duration) *Workspace {
	if p == nil {
		return nil
	}
	key := NormalizeRoot(root)
	p.mu.Lock()
	if ws := p.entries[key]; ws != nil {
		p.seq++
		ws.lastSeq = p.seq
		p.mu.Unlock()
		return ws
	}
	fl, _ := p.startFlightLocked(key, root)
	p.mu.Unlock()
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-fl.done:
		if fl.err == nil {
			return fl.ws
		}
		return nil
	case <-timer.C:
		return nil
	}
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
