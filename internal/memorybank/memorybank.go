package memorybank

import (
	"agy-dart/internal/lazyre"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
)

const (
	IndexFilename     = "MEMORY.md"
	TopicsDirname     = "topics"
	LockFilename      = ".memory.lock"
	reclaimLockFile   = ".memory.lock.reclaim.lock"
	MaxSyncTopicFiles = 64
	MaxSyncFileBytes  = 256 * 1024

	DefaultMaxIndexLines  = 200
	DefaultMaxIndexBytes  = 25 * 1024
	DefaultMaxTopicBytes  = 32768
	DefaultWarnRatio      = 0.75
	DefaultLockTimeout    = 2500 * time.Millisecond
	DefaultStaleLockAge   = 15000 * time.Millisecond
	DefaultStalePIDGrace  = 2000 * time.Millisecond
	DefaultReclaimLockAge = 5000 * time.Millisecond
	DefaultCASMaxRetries  = 4
	DefaultEntryDupThresh = 0.55
)

var (
	ErrInvalidRoot   = errors.New("memorybank: invalid root directory")
	ErrUnsafePath    = errors.New("memorybank: unsafe or escaping path")
	ErrSensitivePath = errors.New("memorybank: sensitive file path")
	ErrInvalidTarget = errors.New("memorybank: invalid target file (symlink or non-regular)")
	ErrLockTimeout   = errors.New("memorybank: lock acquisition timed out")
	ErrCASConflict   = errors.New("memorybank: CAS revision mismatch")
	ErrInvalidSlug   = errors.New("memorybank: invalid topic slug")
)

var (
	validTopicSlugRE = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	validWsHashRE    = lazyre.New(`^[0-9a-f]{12}$`)
	memoryHeaderRE   = lazyre.New(`^<!--\s*agy-dart-memory\s+rev:(\d+)\s+sha256:([0-9a-f]{12})\s+updated:([^\s>]+)(?:\s+workspace:([^\s>]+))?(?:\s+ws:([0-9a-f]{12}))?\s*-->\r?\n?`)
	entryMetaRE      = lazyre.New(`(?m)^<!--\s*entry:([0-9a-f]{12})((?:\s+(?:slot:[a-z0-9][a-z0-9:._-]{0,63}|ws:[0-9a-f]{12}))*)\s*-->\s*$`)
	relativeTimeRE   = lazyre.New(`(?i)\b(?:yesterday|today|tomorrow|last\s+(?:week|month|year)|this\s+(?:week|month|morning|afternoon)|ago)\b`)
)

type CASConflictError struct {
	ExpectedRev int
	ActualRev   int
}

func (e *CASConflictError) Error() string {
	return fmt.Sprintf("%s: expected rev %d, got %d", ErrCASConflict.Error(), e.ExpectedRev, e.ActualRev)
}

func (e *CASConflictError) Unwrap() error { return ErrCASConflict }

type Option func(*Bank)

func WithLockTimeout(d time.Duration) Option   { return func(b *Bank) { b.lockTimeout = d } }
func WithStaleLockAge(d time.Duration) Option  { return func(b *Bank) { b.staleLockAge = d } }
func WithStalePIDGrace(d time.Duration) Option { return func(b *Bank) { b.stalePIDGrace = d } }
func WithClock(fn func() time.Time) Option     { return func(b *Bank) { b.nowFn = fn } }
func WithAliveFunc(fn func(int) bool) Option   { return func(b *Bank) { b.aliveFn = fn } }
func WithMaxIndexLines(n int) Option           { return func(b *Bank) { b.maxIndexLines = n } }
func WithMaxIndexBytes(n int) Option           { return func(b *Bank) { b.maxIndexBytes = n } }
func WithMaxTopicBytes(n int) Option           { return func(b *Bank) { b.maxTopicBytes = n } }
func WithWorkspace(slug, hash12 string) Option {
	return func(b *Bank) {
		b.workspaceSlug = sanitizeSlug(slug, "")
		if validWsHashRE.MatchString(hash12) {
			b.workspaceHash = hash12
		}
	}
}

type Bank struct {
	root           pathutil.Abs
	lockTimeout    time.Duration
	staleLockAge   time.Duration
	stalePIDGrace  time.Duration
	nowFn          func() time.Time
	aliveFn        func(int) bool
	maxIndexLines  int
	maxIndexBytes  int
	maxTopicBytes  int
	workspaceSlug  string
	workspaceHash  string
	evalSymlinksFn func(string) (string, error)

	syncMu     sync.Mutex
	syncedHash map[string]string
}

func New(dir string, opts ...Option) (*Bank, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) {
		return nil, ErrInvalidRoot
	}
	abs, err := pathutil.Resolve("", trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRoot, err)
	}
	if isFilesystemRoot(string(abs)) {
		return nil, ErrInvalidRoot
	}
	if hasSymlinkComponent(string(abs)) {
		return nil, ErrInvalidRoot
	}

	b := &Bank{
		root:          abs,
		lockTimeout:   DefaultLockTimeout,
		staleLockAge:  DefaultStaleLockAge,
		stalePIDGrace: DefaultStalePIDGrace,
		nowFn:         time.Now,
		aliveFn:       proc.Alive,
		maxIndexLines: DefaultMaxIndexLines,
		maxIndexBytes: DefaultMaxIndexBytes,
		maxTopicBytes: DefaultMaxTopicBytes,
		syncedHash:    make(map[string]string),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	if b.lockTimeout < 0 {
		b.lockTimeout = DefaultLockTimeout
	}
	if b.staleLockAge <= 0 {
		b.staleLockAge = DefaultStaleLockAge
	}
	if b.stalePIDGrace < 0 {
		b.stalePIDGrace = DefaultStalePIDGrace
	}
	if b.nowFn == nil {
		b.nowFn = time.Now
	}
	if b.aliveFn == nil {
		b.aliveFn = proc.Alive
	}
	return b, nil
}

func (b *Bank) Root() pathutil.Abs { return b.root }

func SanitizeTopicSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, ".md")
	var out strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			if r == '-' {
				if prevDash {
					continue
				}
				prevDash = true
			} else {
				prevDash = false
			}
			out.WriteRune(r)
		} else if !prevDash {
			out.WriteByte('-')
			prevDash = true
		}
		if out.Len() >= 48 {
			break
		}
	}
	clean := strings.Trim(out.String(), "-_")
	if len(clean) > 48 {
		clean = clean[:48]
	}
	if !validTopicSlugRE.MatchString(clean) {
		return ""
	}
	return clean
}

func sanitizeSlug(raw, fallback string) string {
	s := SanitizeTopicSlug(raw)
	if s == "" {
		return fallback
	}
	if len(s) > 32 {
		s = s[:32]
	}
	return s
}

type FileState struct {
	Exists        bool
	HasHeader     bool
	Rev           int
	HeaderSHA     string
	UpdatedAt     string
	WorkspaceSlug string
	WorkspaceHash string
	Body          string
	DiskSHA256    string
	Size          int64
}

func ParseHeader(raw string) FileState {
	norm := strings.TrimPrefix(raw, "\uFEFF")
	norm = strings.ReplaceAll(norm, "\r\n", "\n")
	sum := sha256.Sum256([]byte(norm))
	diskHash := hex.EncodeToString(sum[:])

	m := memoryHeaderRE.FindStringSubmatchIndex(norm)
	if m == nil {
		return FileState{
			Exists:     true,
			Body:       norm,
			DiskSHA256: diskHash,
		}
	}
	sub := memoryHeaderRE.FindStringSubmatch(norm)
	rev, _ := strconv.Atoi(sub[1])
	return FileState{
		Exists:        true,
		HasHeader:     true,
		Rev:           rev,
		HeaderSHA:     sub[2],
		UpdatedAt:     sub[3],
		WorkspaceSlug: sub[4],
		WorkspaceHash: sub[5],
		Body:          norm[m[1]:],
		DiskSHA256:    diskHash,
	}
}

func FormatWithHeader(body string, rev int, updated time.Time, wsSlug, wsHash string) string {
	if rev < 1 {
		rev = 1
	}
	cleanBody := strings.ReplaceAll(body, "\r\n", "\n")
	cleanBody = strings.TrimLeft(cleanBody, "\n")
	if cleanBody != "" && !strings.HasSuffix(cleanBody, "\n") {
		cleanBody += "\n"
	}
	sum := sha256.Sum256([]byte(cleanBody))
	sha12 := hex.EncodeToString(sum[:])[:12]

	var sb strings.Builder
	sb.WriteString("<!-- agy-dart-memory rev:")
	sb.WriteString(strconv.Itoa(rev))
	sb.WriteString(" sha256:")
	sb.WriteString(sha12)
	sb.WriteString(" updated:")
	sb.WriteString(updated.UTC().Format(time.RFC3339))
	if slug := sanitizeSlug(wsSlug, ""); slug != "" {
		sb.WriteString(" workspace:")
		sb.WriteString(slug)
	}
	if validWsHashRE.MatchString(wsHash) {
		sb.WriteString(" ws:")
		sb.WriteString(wsHash)
	}
	sb.WriteString(" -->\n")
	if cleanBody != "" {
		sb.WriteString(cleanBody)
	}
	return sb.String()
}

func (b *Bank) resolveSafeChild(rel string) (pathutil.Abs, string, error) {
	cleanRel := filepath.ToSlash(strings.TrimSpace(rel))
	if cleanRel == "" || strings.HasPrefix(cleanRel, "/") || strings.ContainsRune(cleanRel, 0) {
		return "", "", ErrUnsafePath
	}
	target, err := pathutil.Resolve(string(b.root), rel)
	if err != nil {
		return "", "", ErrUnsafePath
	}
	if !pathutil.Contains(b.root, target) || target == b.root {
		return "", "", ErrUnsafePath
	}
	if !b.ensureSafeChildInRoot(string(b.root), string(target)) {
		return "", "", ErrUnsafePath
	}
	if security.IsSensitivePath(cleanRel) {
		return "", "", ErrSensitivePath
	}
	return target, cleanRel, nil
}

func (b *Bank) resolveDeepestExistingCanonical(targetPath string) (string, bool) {
	eval := b.evalSymlinksFn
	if eval == nil {
		eval = filepath.EvalSymlinks
	}
	cursor := filepath.Clean(targetPath)
	var tail []string
	for {
		realBase, err := eval(cursor)
		if err == nil {
			if runtime.GOOS == "windows" && strings.HasPrefix(realBase, `\\?\`) && len(realBase) >= 7 && realBase[5] == ':' && realBase[6] == '\\' {
				realBase = realBase[4:]
			}
			for i := len(tail) - 1; i >= 0; i-- {
				realBase = filepath.Join(realBase, tail[i])
			}
			return filepath.Clean(realBase), true
		}
		if errors.Is(err, os.ErrNotExist) || isTransientWinLockErr(err) {
			if st, lerr := os.Lstat(cursor); lerr == nil && st.Mode()&os.ModeSymlink != 0 {
				return "", false
			}
			parent := filepath.Dir(cursor)
			if parent == cursor {
				return "", false
			}
			tail = append(tail, filepath.Base(cursor))
			cursor = parent
			continue
		}
		return "", false
	}
}

func (b *Bank) ensureSafeChildInRoot(memoryRoot, targetPath string) bool {
	realRoot, ok := b.resolveDeepestExistingCanonical(memoryRoot)
	if !ok {
		return false
	}
	realTarget, ok := b.resolveDeepestExistingCanonical(targetPath)
	if !ok {
		return false
	}
	return pathutil.Contains(pathutil.Abs(realRoot), pathutil.Abs(realTarget))
}

func (b *Bank) ReadState(rel string) (FileState, error) {
	target, _, err := b.resolveSafeChild(rel)
	if err != nil {
		return FileState{}, err
	}
	return readFileState(string(target))
}

func readFileState(filePath string) (FileState, error) {
	st, err := os.Lstat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			empty := sha256.Sum256(nil)
			return FileState{Exists: false, DiskSHA256: hex.EncodeToString(empty[:])}, nil
		}
		return FileState{}, err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return FileState{}, ErrInvalidTarget
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return FileState{}, err
	}
	fsState := ParseHeader(string(data))
	fsState.Size = st.Size()
	return fsState, nil
}

type UpdateResult struct {
	Changed    bool
	Rev        int
	Path       string
	Redactions int
}

// UpdateWithCAS performs a revision-checked, lock-protected, secret-redacted atomic write.
// If expectedRev is non-nil and the on-disk revision does not match, it returns *CASConflictError.
func (b *Bank) UpdateWithCAS(rel string, expectedRev *int, mutator func(FileState) (newBody string, changed bool, err error)) (UpdateResult, error) {
	if mutator == nil {
		return UpdateResult{}, errors.New("memorybank: nil mutator")
	}
	target, _, err := b.resolveSafeChild(rel)
	if err != nil {
		return UpdateResult{}, err
	}

	for attempt := 0; attempt < DefaultCASMaxRetries; attempt++ {
		before, err := readFileState(string(target))
		if err != nil {
			return UpdateResult{}, err
		}
		if expectedRev != nil && before.Rev != *expectedRev {
			return UpdateResult{}, &CASConflictError{ExpectedRev: *expectedRev, ActualRev: before.Rev}
		}

		newBody, changed, err := mutator(before)
		if err != nil {
			return UpdateResult{}, err
		}
		if !changed {
			return UpdateResult{Changed: false, Rev: before.Rev, Path: string(target)}, nil
		}

		redactedBody, hits := security.Redact(newBody)

		var outcome UpdateResult
		var retry bool
		err = b.withLock(func() error {
			current, err := readFileState(string(target))
			if err != nil {
				return err
			}
			if current.Rev != before.Rev || current.DiskSHA256 != before.DiskSHA256 {
				if expectedRev != nil {
					return &CASConflictError{ExpectedRev: *expectedRev, ActualRev: current.Rev}
				}
				retry = true
				return nil
			}
			nextRev := current.Rev + 1
			wsSlug := b.workspaceSlug
			if wsSlug == "" {
				wsSlug = current.WorkspaceSlug
			}
			wsHash := b.workspaceHash
			if wsHash == "" {
				wsHash = current.WorkspaceHash
			}
			formatted := FormatWithHeader(redactedBody, nextRev, b.nowFn(), wsSlug, wsHash)
			if err := writeFileAtomic(string(target), []byte(formatted)); err != nil {
				return err
			}
			outcome = UpdateResult{
				Changed:    true,
				Rev:        nextRev,
				Path:       string(target),
				Redactions: hits,
			}
			return nil
		})
		if err != nil {
			return UpdateResult{}, err
		}
		if !retry {
			return outcome, nil
		}
	}
	return UpdateResult{}, ErrCASConflict
}

func (b *Bank) WriteIndex(expectedRev *int, mutator func(FileState) (string, bool, error)) (UpdateResult, error) {
	return b.UpdateWithCAS(IndexFilename, expectedRev, mutator)
}

func (b *Bank) WriteTopic(slug string, expectedRev *int, mutator func(FileState) (string, bool, error)) (UpdateResult, error) {
	clean := SanitizeTopicSlug(slug)
	if clean == "" {
		return UpdateResult{}, ErrInvalidSlug
	}
	return b.UpdateWithCAS(TopicsDirname+"/"+clean+".md", expectedRev, mutator)
}

type lockPayload struct {
	PID        int    `json:"pid"`
	Token      string `json:"token"`
	AcquiredAt int64  `json:"acquiredAt"`
}

func (b *Bank) withLock(fn func() error) error {
	release, err := b.acquireLock()
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

func (b *Bank) acquireLock() (func(), error) {
	if hasSymlinkComponent(string(b.root)) {
		return nil, ErrInvalidRoot
	}
	if err := os.MkdirAll(string(b.root), 0o755); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(string(b.root), LockFilename)
	reclaimGuardPath := filepath.Join(string(b.root), reclaimLockFile)
	if !b.ensureSafeChildInRoot(string(b.root), lockPath) {
		return nil, ErrUnsafePath
	}

	token := randomHex(12)
	deadline := b.nowFn().Add(b.lockTimeout)
	pid := os.Getpid()

	for attempt := 0; ; attempt++ {
		now := b.nowFn()
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			payload, _ := json.Marshal(lockPayload{
				PID:        pid,
				Token:      token,
				AcquiredAt: now.UnixMilli(),
			})
			_, werr := f.Write(payload)
			if werr == nil {
				_ = f.Sync()
			}
			_ = f.Close()
			if werr != nil {
				_ = os.Remove(lockPath)
				return nil, werr
			}
			var once sync.Once
			return func() {
				once.Do(func() {
					snap, err := readLockSnapshot(lockPath)
					if err == nil && !snap.isSymlink && snap.payload.Token == token {
						removeWithWinRetry(lockPath, 5)
					}
				})
			}, nil
		}

		reclaimed := false
		if errors.Is(err, os.ErrExist) {
			snap, rerr := readLockSnapshot(lockPath)
			if rerr == nil {
				if snap.isSymlink {
					return nil, ErrInvalidTarget
				}
				if b.isLockStale(snap, now, pid) {
					if b.tryReclaimStaleLock(lockPath, reclaimGuardPath, snap, token) {
						reclaimed = true
					}
				}
			} else if errors.Is(rerr, os.ErrNotExist) {
				reclaimed = true
			}
		} else if !isTransientWinLockErr(err) {
			return nil, err
		}

		remaining := deadline.Sub(b.nowFn())
		if remaining <= 0 {
			return nil, ErrLockTimeout
		}
		if reclaimed {
			continue
		}
		wait := time.Duration(10*(1<<min(attempt, 3))) * time.Millisecond
		if wait > 80*time.Millisecond {
			wait = 80 * time.Millisecond
		}
		if wait > remaining {
			wait = remaining
		}
		time.Sleep(wait)
	}
}

type lockSnapshot struct {
	isSymlink bool
	info      os.FileInfo
	modTime   time.Time
	payload   lockPayload
}

func readLockSnapshot(lockPath string) (lockSnapshot, error) {
	st, err := os.Lstat(lockPath)
	if err != nil {
		return lockSnapshot{}, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return lockSnapshot{isSymlink: true, info: st}, nil
	}
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return lockSnapshot{}, err
	}
	var p lockPayload
	_ = json.Unmarshal(raw, &p)
	if p.AcquiredAt == 0 {
		p.AcquiredAt = st.ModTime().UnixMilli()
	}
	return lockSnapshot{info: st, modTime: st.ModTime(), payload: p}, nil
}

func (b *Bank) isLockStale(snap lockSnapshot, now time.Time, selfPID int) bool {
	age := now.Sub(time.UnixMilli(snap.payload.AcquiredAt))
	if age < 0 {
		age = 0
	}
	if age >= b.staleLockAge {
		return true
	}
	owner := snap.payload.PID
	return owner > 0 && owner != selfPID && age >= b.stalePIDGrace && !b.aliveFn(owner)
}

func sameLockIdentity(want, got lockSnapshot, err error) bool {
	if err != nil || got.isSymlink {
		return false
	}
	if want.payload.Token != "" {
		return got.payload.Token == want.payload.Token
	}
	return got.payload.Token == "" && got.modTime.Equal(want.modTime)
}

func guardOwned(guardPath string, guardInfo os.FileInfo, token string) bool {
	cur, err := readLockSnapshot(guardPath)
	if err != nil || cur.isSymlink || cur.payload.Token != token {
		return false
	}
	return guardInfo == nil || (cur.info != nil && os.SameFile(guardInfo, cur.info))
}

func (b *Bank) tryReclaimStaleLock(lockPath, guardPath string, snap lockSnapshot, token string) bool {
	guardInfo, ok := tryAcquireReclaimGuardWithInfo(guardPath, b.nowFn(), token)
	if !ok {
		return false
	}
	defer func() {
		if guardOwned(guardPath, guardInfo, token) {
			removeWithWinRetry(guardPath, 3)
		}
	}()

	cur, err := readLockSnapshot(lockPath)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	if !sameLockIdentity(snap, cur, nil) || !b.isLockStale(cur, b.nowFn(), os.Getpid()) {
		return false
	}
	if !guardOwned(guardPath, guardInfo, token) {
		return false
	}
	reclaimPath := lockPath + ".reclaim." + token
	if err := os.Rename(lockPath, reclaimPath); err != nil {
		return false
	}
	moved, merr := readLockSnapshot(reclaimPath)
	if !sameLockIdentity(snap, moved, merr) {
		if merr == nil && !moved.isSymlink {
			_ = os.Link(reclaimPath, lockPath)
		}
		removeWithWinRetry(reclaimPath, 3)
		return false
	}
	removeWithWinRetry(reclaimPath, 3)
	return true
}

func tryAcquireReclaimGuard(guardPath string, now time.Time, token string) bool {
	_, ok := tryAcquireReclaimGuardWithInfo(guardPath, now, token)
	return ok
}

func tryAcquireReclaimGuardWithInfo(guardPath string, now time.Time, token string) (os.FileInfo, bool) {
	for i := 0; i < 2; i++ {
		f, err := os.OpenFile(guardPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			payload, _ := json.Marshal(lockPayload{PID: os.Getpid(), Token: token, AcquiredAt: now.UnixMilli()})
			_, _ = f.Write(payload)
			info, _ := f.Stat()
			_ = f.Close()
			return info, true
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, false
		}
		snap, serr := readLockSnapshot(guardPath)
		if serr != nil {
			if errors.Is(serr, os.ErrNotExist) {
				continue
			}
			return nil, false
		}
		if snap.isSymlink {
			return nil, false
		}
		if now.Sub(time.UnixMilli(snap.payload.AcquiredAt)) < DefaultReclaimLockAge {
			return nil, false
		}
		reclaimPath := guardPath + ".stale." + token + "." + randomHex(4)
		if err := os.Rename(guardPath, reclaimPath); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, false
		}
		moved, merr := readLockSnapshot(reclaimPath)
		if !sameLockIdentity(snap, moved, merr) {
			if merr == nil && !moved.isSymlink {
				_ = os.Link(reclaimPath, guardPath)
			}
			removeWithWinRetry(reclaimPath, 3)
			return nil, false
		}
		removeWithWinRetry(reclaimPath, 3)
	}
	return nil, false
}

type SyncResult struct {
	Indexed   int
	Unchanged int
	Skipped   int
}

func (b *Bank) SyncToFTS(ctx context.Context, db *store.DB, sessionID identity.SessionID) (SyncResult, error) {
	if db == nil {
		return SyncResult{}, errors.New("memorybank: nil store.DB")
	}
	if sessionID == "" {
		sessionID = "memory:default"
	}

	files, skipped, err := b.discoverMarkdownFiles()
	if err != nil {
		return SyncResult{}, err
	}

	type pendingFile struct {
		relPosix string
		sourceID string
		content  string
		hash     string
	}

	var toIndex []pendingFile
	var unchanged int

	b.syncMu.Lock()
	for _, f := range files {
		raw, err := os.ReadFile(f.absPath)
		if err != nil {
			skipped++
			continue
		}
		safeText, _ := security.Redact(string(raw))
		sum := sha256.Sum256([]byte(safeText))
		hashHex := hex.EncodeToString(sum[:])
		srcID := fmt.Sprintf("mem:%s:%s", string(sessionID), f.relPosix)

		if prev, ok := b.syncedHash[srcID]; ok && prev == hashHex {
			unchanged++
			continue
		}
		toIndex = append(toIndex, pendingFile{
			relPosix: f.relPosix,
			sourceID: srcID,
			content:  safeText,
			hash:     hashHex,
		})
	}
	b.syncMu.Unlock()

	if len(toIndex) == 0 {
		return SyncResult{Unchanged: unchanged, Skipped: skipped}, nil
	}

	isMD := true
	err = db.Update(ctx, func(tx *store.Tx) error {
		for _, pf := range toIndex {
			if _, err := tx.IndexContent(store.IndexInput{
				SourceID:   pf.sourceID,
				SessionID:  sessionID,
				Worktree:   string(b.root),
				Agent:      "memory-bank",
				Kind:       "memory",
				Label:      "memory:" + pf.relPosix,
				Content:    pf.content,
				IsMarkdown: &isMD,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return SyncResult{}, err
	}

	b.syncMu.Lock()
	for _, pf := range toIndex {
		b.syncedHash[pf.sourceID] = pf.hash
	}
	b.syncMu.Unlock()

	return SyncResult{
		Indexed:   len(toIndex),
		Unchanged: unchanged,
		Skipped:   skipped,
	}, nil
}

type discoveredFile struct {
	absPath  string
	relPosix string
}

func (b *Bank) discoverMarkdownFiles() ([]discoveredFile, int, error) {
	var out []discoveredFile
	var skipped int

	if _, err := os.Lstat(string(b.root)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	if hasSymlinkComponent(string(b.root)) {
		return nil, 0, ErrInvalidRoot
	}

	collect := func(absPath, relPosix string) bool {
		if security.IsSensitivePath(relPosix) {
			skipped++
			return false
		}
		st, err := os.Lstat(absPath)
		if err != nil {
			return false
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > MaxSyncFileBytes {
			skipped++
			return false
		}
		out = append(out, discoveredFile{absPath: absPath, relPosix: relPosix})
		return true
	}

	collect(filepath.Join(string(b.root), IndexFilename), IndexFilename)

	topicsDir := filepath.Join(string(b.root), TopicsDirname)
	if st, err := os.Lstat(topicsDir); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
		entries, err := os.ReadDir(topicsDir)
		if err == nil {
			sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
			count := 0
			for _, ent := range entries {
				name := ent.Name()
				if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".md") {
					continue
				}
				if collect(filepath.Join(topicsDir, name), TopicsDirname+"/"+name) {
					count++
					if count >= MaxSyncTopicFiles {
						break
					}
				}
			}
		}
	}
	return out, skipped, nil
}

type TopicAudit struct {
	Slug             string
	RelPath          string
	Rev              int
	Bytes            int64
	MaxBytes         int
	OverQuota        bool
	EntryCount       int
	DuplicateEntries int
	RelativeTimeHits int
}

type AuditReport struct {
	IndexExists        bool
	IndexRev           int
	IndexLines         int
	IndexBytes         int64
	NeedsConsolidation bool
	Topics             []TopicAudit
}

func (b *Bank) Audit() (AuditReport, error) {
	var rep AuditReport
	idxState, err := b.ReadState(IndexFilename)
	if err == nil && idxState.Exists {
		rep.IndexExists = true
		rep.IndexRev = idxState.Rev
		rep.IndexBytes = idxState.Size
		trimmed := strings.TrimSuffix(idxState.Body, "\n")
		lines := 0
		if trimmed != "" {
			lines = strings.Count(trimmed, "\n") + 1
		}
		if idxState.HasHeader {
			lines++
		}
		rep.IndexLines = lines
		if float64(lines)/float64(b.maxIndexLines) >= DefaultWarnRatio ||
			float64(idxState.Size)/float64(b.maxIndexBytes) >= DefaultWarnRatio {
			rep.NeedsConsolidation = true
		}
	}

	topicsDir := filepath.Join(string(b.root), TopicsDirname)
	entries, err := os.ReadDir(topicsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return rep, nil
		}
		return rep, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		rel := TopicsDirname + "/" + name
		st, err := b.ReadState(rel)
		if err != nil || !st.Exists {
			continue
		}
		matches := entryMetaRE.FindAllStringSubmatch(st.Body, -1)
		seenFP := make(map[string]int, len(matches))
		dups := 0
		for _, m := range matches {
			seenFP[m[1]]++
			if seenFP[m[1]] > 1 {
				dups++
			}
		}
		relHits := len(relativeTimeRE.FindAllString(st.Body, -1))
		overQuota := st.Size > int64(b.maxTopicBytes)
		if overQuota || dups > 0 {
			rep.NeedsConsolidation = true
		}
		rep.Topics = append(rep.Topics, TopicAudit{
			Slug:             strings.TrimSuffix(name, filepath.Ext(name)),
			RelPath:          rel,
			Rev:              st.Rev,
			Bytes:            st.Size,
			MaxBytes:         b.maxTopicBytes,
			OverQuota:        overQuota,
			EntryCount:       len(matches),
			DuplicateEntries: dups,
			RelativeTimeHits: relHits,
		})
	}
	return rep, nil
}

type ConsolidateReport struct {
	DryRun        bool
	Changed       bool
	TopicsScanned int
	TopicsChanged int
	RemovedCount  int
	BeforeBytes   int
	AfterBytes    int
}

func (b *Bank) Consolidate(dryRun bool) (ConsolidateReport, error) {
	var rep ConsolidateReport
	rep.DryRun = dryRun

	topicsDir := filepath.Join(string(b.root), TopicsDirname)
	entries, err := os.ReadDir(topicsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return rep, nil
		}
		return rep, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		rel := TopicsDirname + "/" + name
		st, err := b.ReadState(rel)
		if err != nil || !st.Exists {
			continue
		}
		rep.TopicsScanned++
		rep.BeforeBytes += len(st.Body)

		cleaned, removed := deduplicateEntryBlocks(st.Body)
		rep.AfterBytes += len(cleaned)
		if cleaned == st.Body {
			continue
		}
		rep.Changed = true
		rep.TopicsChanged++
		rep.RemovedCount += removed

		if !dryRun {
			rev := st.Rev
			if _, err := b.UpdateWithCAS(rel, &rev, func(cur FileState) (string, bool, error) {
				next, _ := deduplicateEntryBlocks(cur.Body)
				return next, next != cur.Body, nil
			}); err != nil {
				return rep, err
			}
		}
	}
	return rep, nil
}

func deduplicateEntryBlocks(body string) (string, int) {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	var out []string
	seen := make(map[string]bool)
	removed := 0
	var fence *fenceState

	i := 0
	for i < len(lines) {
		if fence != nil {
			out = append(out, lines[i])
			fence = updateFenceState(lines[i], fence)
			i++
			continue
		}
		var m []string
		end := i + 1
		if strings.HasPrefix(lines[i], "### ") && i+1 < len(lines) {
			if hm := entryMetaRE.FindStringSubmatch(lines[i+1]); hm != nil {
				m = hm
				end = i + 2
			}
		}
		if m == nil {
			m = entryMetaRE.FindStringSubmatch(lines[i])
		}
		if m == nil {
			out = append(out, lines[i])
			fence = updateFenceState(lines[i], fence)
			i++
			continue
		}
		fp := m[1]
		var bodyFence *fenceState
		for end < len(lines) {
			if bodyFence == nil {
				if strings.HasPrefix(lines[end], "# ") || strings.HasPrefix(lines[end], "## ") || strings.HasPrefix(lines[end], "### ") {
					break
				}
				if entryMetaRE.MatchString(lines[end]) {
					break
				}
			}
			bodyFence = updateFenceState(lines[end], bodyFence)
			end++
		}
		if seen[fp] {
			removed++
			i = end
			continue
		}
		seen[fp] = true
		out = append(out, lines[i:end]...)
		fence = bodyFence
		i = end
	}
	joined := strings.TrimRight(strings.Join(out, "\n"), "\n")
	if joined != "" {
		joined += "\n"
	}
	return joined, removed
}

func writeFileAtomic(filePath string, content []byte) error {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpPath := filepath.Join(dir, fmt.Sprintf(".%s.tmp.%d.%s", filepath.Base(filePath), os.Getpid(), randomHex(4)))
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return err
	}
	_ = f.Sync()
	if err := f.Close(); err != nil {
		return err
	}

	var lastErr error
	for attempt := 0; attempt <= 6; attempt++ {
		err := os.Rename(tmpPath, filePath)
		if err == nil {
			cleanup = false
			return nil
		}
		lastErr = err
		if !isTransientWinLockErr(err) || attempt == 6 {
			return err
		}
		time.Sleep(time.Duration(12*(attempt+1)) * time.Millisecond)
	}
	return lastErr
}

func removeWithWinRetry(p string, maxRetries int) {
	for i := 0; i <= maxRetries; i++ {
		err := os.Remove(p)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		if !isTransientWinLockErr(err) || i == maxRetries {
			return
		}
		time.Sleep(time.Duration(10*(i+1)) * time.Millisecond)
	}
}

func isTransientWinLockErr(err error) bool {
	if runtime.GOOS != "windows" || err == nil {
		return false
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		msg := strings.ToLower(pathErr.Err.Error())
		return strings.Contains(msg, "access is denied") ||
			strings.Contains(msg, "permission denied") ||
			strings.Contains(msg, "being used by another process") ||
			strings.Contains(msg, "sharing violation") ||
			strings.Contains(msg, "locked a portion")
	}
	return errors.Is(err, fs.ErrPermission)
}

func isFilesystemRoot(p string) bool {
	clean := filepath.Clean(p)
	vol := filepath.VolumeName(clean)
	rest := strings.TrimPrefix(clean, vol)
	return rest == string(filepath.Separator) || rest == "/"
}

func hasSymlinkComponent(p string) bool {
	clean := filepath.Clean(p)
	vol := filepath.VolumeName(clean)
	rest := strings.TrimPrefix(clean, vol)
	parts := strings.Split(rest, string(filepath.Separator))
	cur := vol
	if strings.HasPrefix(rest, string(filepath.Separator)) {
		cur += string(filepath.Separator)
	}
	for _, part := range parts {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				break
			}
			return true
		}
		if st.Mode()&os.ModeSymlink != 0 {
			if runtime.GOOS == "darwin" && cur != clean && (cur == "/var" || cur == "/tmp" || cur == "/etc") {
				continue
			}
			return true
		}
	}
	return false
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
