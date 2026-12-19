package installer

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
)

const (
	defaultFreshLockGrace = 2 * time.Second
	defaultStaleLockAge   = 10 * time.Minute
	defaultLockRetryDelay = 25 * time.Millisecond
	defaultLockMaxRetries = 12
)

type lockPayload struct {
	PID       int      `json:"pid"`
	StartedAt int64    `json:"startedAt"`
	Token     string   `json:"token"`
	Action    string   `json:"action,omitempty"`
	Targets   []string `json:"targets,omitempty"`
}

type LockOptions struct {
	Action         string
	Targets        []string
	Now            func() time.Time
	FreshLockGrace time.Duration
	StaleLockAge   time.Duration
	RetryDelay     time.Duration
	MaxRetries     int
	ProbePID       func(pid int) bool
	Sleep          func(time.Duration)
}

type LockHandle struct {
	path  string
	token string
	file  *os.File
}

type lockStatus uint8

const (
	lockMissing lockStatus = iota
	lockActive
	lockInitializing
	lockStale
	lockEperm
)

type lockInspection struct {
	status    lockStatus
	pid       int
	startedAt int64
	action    string
	reason    string
}

func newUUIDv4() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		now := time.Now().UnixNano()
		return fmt.Sprintf("fallback-%d", now)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return string(out[:])
}

func isDarwinSystemRootSymlink(cur, target string) bool {
	if runtime.GOOS != "darwin" || cur == target {
		return false
	}
	return cur == "/var" || cur == "/tmp" || cur == "/etc"
}

func guardNoSymlinkChain(p string) error {
	cleaned := filepath.Clean(p)
	for cur := cleaned; ; {
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 && !isDarwinSystemRootSymlink(cur, cleaned) {
				return fmt.Errorf("refusing symlinked path: %s", cur)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return nil
}

func parseLockPayload(raw []byte) (lockPayload, string) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
	if trimmed == "" {
		return lockPayload{}, "empty"
	}
	if pid, err := strconv.Atoi(trimmed); err == nil && pid > 0 {
		return lockPayload{PID: pid}, "valid"
	}
	var p lockPayload
	if err := json.Unmarshal([]byte(trimmed), &p); err == nil && p.PID > 0 {
		return p, "valid"
	}
	return lockPayload{}, "corrupt"
}

func inspectLockFile(lockPath string, now func() time.Time, freshGrace, staleAge time.Duration, probePID func(int) bool) (lockInspection, error) {
	st, err := os.Lstat(lockPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return lockInspection{status: lockMissing}, nil
		}
		return lockInspection{}, err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return lockInspection{}, fmt.Errorf("refusing non-regular lock path: %s", lockPath)
	}
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return lockInspection{status: lockMissing}, nil
		}
		if errors.Is(err, os.ErrPermission) {
			return lockInspection{status: lockEperm}, nil
		}
		return lockInspection{}, err
	}
	age := now().Sub(st.ModTime())
	if age < 0 {
		age = 0
	}
	parsed, kind := parseLockPayload(raw)
	if kind == "empty" || kind == "corrupt" {
		if age < freshGrace {
			return lockInspection{status: lockInitializing}, nil
		}
		return lockInspection{status: lockStale, reason: kind}, nil
	}
	if parsed.PID == os.Getpid() {
		return lockInspection{
			status:    lockActive,
			pid:       parsed.PID,
			startedAt: parsed.StartedAt,
			action:    parsed.Action,
		}, nil
	}
	if probePID(parsed.PID) {
		holderAge := age
		if parsed.StartedAt > 0 {
			holderAge = now().Sub(time.UnixMilli(parsed.StartedAt))
			if holderAge < 0 {
				holderAge = 0
			}
		}
		if holderAge > staleAge {
			return lockInspection{
				status: lockStale,
				pid:    parsed.PID,
				reason: "expired",
			}, nil
		}
		return lockInspection{
			status:    lockActive,
			pid:       parsed.PID,
			startedAt: parsed.StartedAt,
			action:    parsed.Action,
		}, nil
	}
	return lockInspection{
		status: lockStale,
		pid:    parsed.PID,
		reason: "dead_pid",
	}, nil
}

func createLockExclusive(lockPath string, opts LockOptions) (*LockHandle, error) {
	token := newUUIDv4()
	payload := lockPayload{
		PID:       os.Getpid(),
		StartedAt: opts.Now().UnixMilli(),
		Token:     token,
		Action:    opts.Action,
		Targets:   opts.Targets,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')

	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		_ = os.Remove(lockPath)
		return nil, werr
	}
	return &LockHandle{path: lockPath, token: token, file: f}, nil
}

func AcquireTargetsLock(lockPath pathutil.Abs, opts LockOptions) (*LockHandle, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.FreshLockGrace <= 0 {
		opts.FreshLockGrace = defaultFreshLockGrace
	}
	if opts.StaleLockAge <= 0 {
		opts.StaleLockAge = defaultStaleLockAge
	}
	if opts.RetryDelay <= 0 {
		opts.RetryDelay = defaultLockRetryDelay
	}
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = defaultLockMaxRetries
	}
	if opts.ProbePID == nil {
		opts.ProbePID = proc.Alive
	}
	if opts.Sleep == nil {
		opts.Sleep = time.Sleep
	}

	lp := string(lockPath)
	if err := guardNoSymlinkChain(lp); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(lp), 0o755); err != nil {
		return nil, err
	}
	reclaimPath := lp + ".reclaim"

	for attempt := 0; attempt <= opts.MaxRetries; attempt++ {
		h, err := createLockExclusive(lp, opts)
		if err == nil {
			return h, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}

		info, ierr := inspectLockFile(lp, opts.Now, opts.FreshLockGrace, opts.StaleLockAge, opts.ProbePID)
		if ierr != nil {
			return nil, ierr
		}
		switch info.status {
		case lockMissing:
			continue
		case lockActive:
			startedHint := ""
			if info.startedAt > 0 {
				startedHint = ", started " + time.UnixMilli(info.startedAt).UTC().Format(time.RFC3339)
			}
			actionHint := ""
			if info.action != "" {
				actionHint = ", action=" + info.action
			}
			return nil, fmt.Errorf(
				"another agy-dart target operation is already in progress (PID %d%s%s, lock: %s)",
				info.pid, actionHint, startedHint, lp,
			)
		case lockEperm:
			return nil, fmt.Errorf("cannot inspect or reclaim target lock held by inaccessible process at %s", lp)
		case lockInitializing:
			if attempt < opts.MaxRetries {
				opts.Sleep(opts.RetryDelay)
				continue
			}
			return nil, fmt.Errorf("target lock %s is currently being initialized by another process", lp)
		case lockStale:
			if err := guardNoSymlinkChain(reclaimPath); err != nil {
				return nil, err
			}
			reclaimOpts := opts
			reclaimOpts.Action = "reclaim"
			reclaimOpts.Targets = nil
			reclaimHandle, rerr := createLockExclusive(reclaimPath, reclaimOpts)
			if rerr != nil {
				if !errors.Is(rerr, os.ErrExist) {
					return nil, rerr
				}
				rinfo, _ := inspectLockFile(reclaimPath, opts.Now, opts.FreshLockGrace, opts.StaleLockAge, opts.ProbePID)
				if rinfo.status == lockStale {
					_ = os.Remove(reclaimPath)
				}
				if attempt < opts.MaxRetries {
					opts.Sleep(opts.RetryDelay)
					continue
				}
				return nil, fmt.Errorf("timed out waiting for stale target lock reclamation at %s", lp)
			}

			confirmed, cerr := inspectLockFile(lp, opts.Now, opts.FreshLockGrace, opts.StaleLockAge, opts.ProbePID)
			if cerr == nil && confirmed.status == lockStale {
				if remErr := os.Remove(lp); remErr != nil && !errors.Is(remErr, os.ErrNotExist) {
					reclaimHandle.Release()
					return nil, remErr
				}
				h, createErr := createLockExclusive(lp, opts)
				reclaimHandle.Release()
				if createErr == nil {
					return h, nil
				}
				if !errors.Is(createErr, os.ErrExist) {
					return nil, createErr
				}
				continue
			}
			reclaimHandle.Release()
		}
	}

	return nil, fmt.Errorf("unable to acquire target lock at %s after %d retries", lp, opts.MaxRetries)
}

func (h *LockHandle) Release() {
	if h == nil {
		return
	}
	if h.file != nil {
		_ = h.file.Close()
		h.file = nil
	}
	if h.path == "" {
		return
	}
	if h.token != "" {
		if raw, err := os.ReadFile(h.path); err == nil {
			parsed, kind := parseLockPayload(raw)
			if kind == "valid" && parsed.Token != "" && parsed.Token != h.token {
				return
			}
		}
	}
	_ = os.Remove(h.path)
}
