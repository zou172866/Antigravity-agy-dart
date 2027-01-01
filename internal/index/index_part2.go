package index

import (
	"agy-dart/internal/pathutil"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
	if len(data) < len(snapshotMagicV4) || string(data[:len(snapshotMagicV4)]) != snapshotMagicV4 {
		return nil, errors.New("invalid snapshot magic")
	}
	return loadSnapshotV4(data, expectedRoot, budgetBytes)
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
	evicted.Close()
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

func (p *Pool) startFlightLocked(key string, root pathutil.Abs) *buildFlight {
	if fl, ok := p.inflight[key]; ok {
		return fl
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
				evicted.Close()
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
	return fl
}

func (p *Pool) putLocked(key string, ws *Workspace) *Workspace {
	if p.revs == nil {
		p.revs = make(map[string]uint64)
	}
	var evicted *Workspace
	if prev, exists := p.entries[key]; exists && prev != ws {
		evicted = prev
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
			evicted = p.entries[oldestKey]
			delete(p.entries, oldestKey)
			p.revs[oldestKey]++
		}
	}
	p.seq++
	ws.lastSeq = p.seq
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
	fl := p.startFlightLocked(key, root)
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
	fl := p.startFlightLocked(key, root)
	p.mu.Unlock()
	<-fl.done
	return fl.ws, fl.err
}
