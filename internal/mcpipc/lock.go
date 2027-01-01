package mcpipc

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type FileLock struct {
	path  string
	pid   int
	nonce int64
	once  sync.Once
}

type lockRecord struct {
	PID       int   `json:"pid"`
	StartedAt int64 `json:"startedAt"`
	Nonce     int64 `json:"nonce"`
}

func AcquireLock(lockPath string, timeout, staleAfter time.Duration) (*FileLock, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if staleAfter == 0 {
		staleAfter = 20 * time.Second
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}

	deadline := time.Now().Add(timeout)
	pid := os.Getpid()
	delay := 10 * time.Millisecond

	for {
		nonce := time.Now().UnixNano()
		rec := lockRecord{
			PID:       pid,
			StartedAt: time.Now().UnixMilli(),
			Nonce:     nonce,
		}
		payload, _ := json.Marshal(rec)
		payload = append(payload, '\n')

		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, werr := f.Write(payload)
			cerr := f.Close()
			if werr != nil || cerr != nil {
				_ = os.Remove(lockPath)
				if werr != nil {
					return nil, werr
				}
				return nil, cerr
			}
			return &FileLock{path: lockPath, pid: pid, nonce: nonce}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}

		if shouldReclaimLock(lockPath, staleAfter) {
			staleTmp := fmt.Sprintf("%s.reclaim.%d.%d", lockPath, pid, time.Now().UnixNano())
			if rerr := os.Rename(lockPath, staleTmp); rerr == nil {
				_ = os.Remove(staleTmp)
				continue
			}
		}

		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timeout acquiring lock %s", lockPath)
		}
		time.Sleep(delay)
		if delay < 40*time.Millisecond {
			delay += 5 * time.Millisecond
		}
	}
}

func shouldReclaimLock(lockPath string, staleAfter time.Duration) bool {
	st, err := os.Lstat(lockPath)
	if err != nil {
		return false
	}
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return false
	}
	var rec lockRecord
	if err := json.Unmarshal(raw, &rec); err != nil || rec.PID <= 0 {
		// Grace period for concurrent writer finishing Write()+Close().
		return time.Since(st.ModTime()) > 2*time.Second
	}
	if rec.PID == os.Getpid() {
		return false
	}
	if !ProcessAlive(rec.PID) {
		return true
	}
	if staleAfter > 0 && time.Since(st.ModTime()) > staleAfter {
		return true
	}
	return false
}

func (l *FileLock) Release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		if raw, err := os.ReadFile(l.path); err == nil {
			var rec lockRecord
			if json.Unmarshal(raw, &rec) == nil && rec.PID == l.pid && rec.Nonce == l.nonce {
				_ = os.Remove(l.path)
			}
		}
	})
}
