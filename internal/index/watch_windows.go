//go:build windows

package index

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"agy-dart/internal/ignore"
	"agy-dart/internal/pathutil"
)

const (
	watchBufBytes     = 64 * 1024
	watchNotifyFilter = windows.FILE_NOTIFY_CHANGE_FILE_NAME |
		windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE |
		windows.FILE_NOTIFY_CHANGE_LAST_WRITE |
		windows.FILE_NOTIFY_CHANGE_CREATION
	maxWatchDirtyEntries = 256

	watchKeyIO   uintptr = 1
	watchKeyStop uintptr = 2
)

type dirWatcher struct {
	root      string
	dirHandle windows.Handle
	iocp      windows.Handle
	pruned    map[string]struct{}

	// Heap-anchored I/O state: must never live on a movable goroutine stack
	// while an overlapped ReadDirectoryChangesW IRP is in flight in the kernel.
	buf []byte
	ov  windows.Overlapped
	ret uint32

	mu       sync.Mutex
	dirty    map[string]struct{}
	overflow bool
	failed   bool
	closed   bool

	closeOnce sync.Once
	done      chan struct{}
}

func startDirWatcher(root pathutil.Abs) *dirWatcher {
	raw := filepath.Clean(string(root))
	openPath := raw
	if len(openPath) >= 248 && !strings.HasPrefix(openPath, `\\?\`) {
		if strings.HasPrefix(openPath, `\\`) {
			openPath = `\\?\UNC\` + openPath[2:]
		} else if filepath.IsAbs(openPath) {
			openPath = `\\?\` + openPath
		}
	}
	u, err := windows.UTF16PtrFromString(openPath)
	if err != nil {
		return nil
	}
	h, err := windows.CreateFile(
		u,
		windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED,
		0,
	)
	if err != nil {
		return nil
	}
	iocp, err := windows.CreateIoCompletionPort(h, 0, watchKeyIO, 0)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil
	}

	w := &dirWatcher{
		root:      raw,
		dirHandle: h,
		iocp:      iocp,
		pruned:    ignore.Pruned(ignore.ProfileWalk),
		buf:       make([]byte, watchBufBytes),
		dirty:     make(map[string]struct{}, 16),
		done:      make(chan struct{}),
	}

	armed := make(chan bool, 1)
	go w.loop(armed)
	if !<-armed {
		w.Close()
		return nil
	}
	return w
}

func (w *dirWatcher) loop(armed chan<- bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(w.done)

	sentArmed := false
	signalArmed := func(ok bool) {
		if !sentArmed {
			sentArmed = true
			armed <- ok
		}
	}

	for {
		w.ov = windows.Overlapped{}
		w.ret = 0
		err := windows.ReadDirectoryChanges(
			w.dirHandle,
			&w.buf[0],
			uint32(len(w.buf)),
			true,
			watchNotifyFilter,
			&w.ret,
			&w.ov,
			0,
		)
		if err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
			if errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR) {
				signalArmed(true)
				w.markOverflow()
				continue
			}
			w.markFailed()
			signalArmed(false)
			return
		}
		signalArmed(true)

		var qty uint32
		var key uintptr
		var gotOv *windows.Overlapped
		gErr := windows.GetQueuedCompletionStatus(w.iocp, &qty, &key, &gotOv, windows.INFINITE)
		if key == watchKeyStop {
			if cErr := windows.CancelIoEx(w.dirHandle, &w.ov); cErr == nil {
				var dq uint32
				var dk uintptr
				var dov *windows.Overlapped
				_ = windows.GetQueuedCompletionStatus(w.iocp, &dq, &dk, &dov, 500)
			}
			runtime.KeepAlive(w)
			return
		}
		if gErr != nil {
			if errors.Is(gErr, windows.ERROR_NOTIFY_ENUM_DIR) {
				w.markOverflow()
				continue
			}
			w.mu.Lock()
			wasClosed := w.closed
			w.mu.Unlock()
			if wasClosed && errors.Is(gErr, windows.ERROR_OPERATION_ABORTED) {
				return
			}
			w.markFailed()
			return
		}
		if qty == 0 {
			w.markOverflow()
			continue
		}
		w.recordEvents(w.buf[:qty])
	}
}

func (w *dirWatcher) isPrunedRel(relPosix string) bool {
	if relPosix == "" {
		return false
	}
	if strings.EqualFold(relPosix, gitInfoExcludeRel) {
		return false
	}
	parts := strings.Split(relPosix, "/")
	for i, seg := range parts {
		if seg == "" {
			continue
		}
		if _, skip := w.pruned[seg]; skip {
			return true
		}
		isDirSeg := i < len(parts)-1
		if isDirSeg && strings.HasPrefix(seg, ".") && seg != ".agents" {
			return true
		}
	}
	return false
}

func (w *dirWatcher) recordEvents(data []byte) {
	const headerSize = int(unsafe.Offsetof(windows.FileNotifyInformation{}.FileName))
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.overflow {
		return
	}
	for offset := 0; offset+headerSize <= len(data); {
		info := (*windows.FileNotifyInformation)(unsafe.Pointer(&data[offset]))
		nameBytes := int(info.FileNameLength)
		if nameBytes > 0 && offset+headerSize+nameBytes <= len(data) {
			u16 := unsafe.Slice(&info.FileName, nameBytes/2)
			rel := filepath.ToSlash(windows.UTF16ToString(u16))
			rel = strings.TrimPrefix(rel, "./")
			if rel != "" && !w.isPrunedRel(rel) {
				if len(w.dirty) >= maxWatchDirtyEntries {
					w.overflow = true
					w.dirty = make(map[string]struct{}, 16)
					return
				}
				w.dirty[rel] = struct{}{}
			}
		}
		if info.NextEntryOffset == 0 {
			break
		}
		next := offset + int(info.NextEntryOffset)
		if next <= offset || next > len(data) {
			break
		}
		offset = next
	}
}

func (w *dirWatcher) markOverflow() {
	w.mu.Lock()
	w.overflow = true
	w.dirty = make(map[string]struct{}, 16)
	w.mu.Unlock()
}

func (w *dirWatcher) markFailed() {
	w.mu.Lock()
	w.failed = true
	w.overflow = true
	w.dirty = nil
	w.mu.Unlock()
}

// Drain returns all relative POSIX paths modified since the previous Drain.
// If needFullSync is true, the caller must perform a full directory walk sync.
func (w *dirWatcher) Drain() (rels []string, needFullSync bool) {
	if w == nil {
		return nil, true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed || w.closed {
		return nil, true
	}
	if w.overflow {
		w.overflow = false
		w.dirty = make(map[string]struct{}, 16)
		return nil, true
	}
	if len(w.dirty) == 0 {
		return nil, false
	}
	rels = make([]string, 0, len(w.dirty))
	for rel := range w.dirty {
		rels = append(rels, rel)
	}
	w.dirty = make(map[string]struct{}, 16)
	return rels, false
}

func (w *dirWatcher) Close() {
	if w == nil {
		return
	}
	w.closeOnce.Do(func() {
		w.mu.Lock()
		w.closed = true
		w.mu.Unlock()
		_ = windows.PostQueuedCompletionStatus(w.iocp, 0, watchKeyStop, nil)
		<-w.done
		_ = windows.CloseHandle(w.dirHandle)
		_ = windows.CloseHandle(w.iocp)
	})
}
