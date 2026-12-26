package sandbox

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const snapshotEdgeBytes = 32768

// SnapshotSink persists or removes an in-flight execution snapshot without
// coupling internal/sandbox directly to internal/store.
type SnapshotSink interface {
	SaveSnapshot(id, label, content string) error
	DiscardSnapshot(id string) error
}

type streamWindow struct {
	buf      []byte
	total    int
	openLine bool
}

func (w *streamWindow) append(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	if w.buf == nil {
		w.buf = make([]byte, 2*snapshotEdgeBytes)
	}
	if w.total < snapshotEdgeBytes {
		first := snapshotEdgeBytes - w.total
		if first > len(chunk) {
			first = len(chunk)
		}
		copy(w.buf[w.total:], chunk[:first])
	}
	prevTotal := w.total
	w.total += len(chunk)
	if w.total <= snapshotEdgeBytes {
		return
	}
	start := 0
	if prevTotal < snapshotEdgeBytes {
		start = snapshotEdgeBytes - prevTotal
	}
	if len(chunk)-start > snapshotEdgeBytes {
		start = len(chunk) - snapshotEdgeBytes
	}
	tail := chunk[start:]
	cursor := (w.total - len(tail)) % snapshotEdgeBytes
	copied := copy(w.buf[snapshotEdgeBytes+cursor:], tail)
	if copied < len(tail) {
		copy(w.buf[snapshotEdgeBytes:], tail[copied:])
	}
}

func (w *streamWindow) excerpt() string {
	if w.total == 0 || len(w.buf) == 0 {
		return ""
	}
	firstLen := w.total
	if firstLen > snapshotEdgeBytes {
		firstLen = snapshotEdgeBytes
	}
	first := utf8cap.WellFormed(string(w.buf[:firstLen]))
	text := first[:SafeLineBreak(first)]
	if w.total > snapshotEdgeBytes {
		tailBytes := w.ringBytes()
		tailStr := SafeArchiveTail(utf8cap.WellFormed(string(tailBytes)))
		if tailStr != "" {
			if text != "" {
				text += "\n... [in-flight output truncated] ...\n" + tailStr
			} else {
				text = tailStr
			}
		}
	}
	return text
}

func (w *streamWindow) ringBytes() []byte {
	if w.total <= snapshotEdgeBytes {
		return nil
	}
	tailLen := w.total - snapshotEdgeBytes
	if tailLen > snapshotEdgeBytes {
		tailLen = snapshotEdgeBytes
	}
	if tailLen < snapshotEdgeBytes {
		// Written starting at cursor 0.
		out := make([]byte, tailLen)
		copy(out, w.buf[snapshotEdgeBytes:snapshotEdgeBytes+tailLen])
		return out
	}
	cursor := w.total % snapshotEdgeBytes
	out := make([]byte, snapshotEdgeBytes)
	n := copy(out, w.buf[snapshotEdgeBytes+cursor:])
	copy(out[n:], w.buf[snapshotEdgeBytes:snapshotEdgeBytes+cursor])
	return out
}

// ExecutionSnapshot periodically flushes redacted, complete-line excerpts of
// an in-flight command so an interrupted execution leaves searchable evidence.
type ExecutionSnapshot struct {
	flushMu      sync.Mutex
	mu           sync.Mutex
	id           string
	sink         SnapshotSink
	streams      map[string]*streamWindow
	timer        *time.Timer
	saved        bool
	stopped      bool
	initialDelay time.Duration
	repeatDelay  time.Duration
}

// NewExecutionSnapshot creates a bounded in-flight execution snapshot writer.
func NewExecutionSnapshot(sink SnapshotSink) *ExecutionSnapshot {
	var rb [16]byte
	_, _ = rand.Read(rb[:])
	return &ExecutionSnapshot{
		id:   "partial_" + hex.EncodeToString(rb[:]),
		sink: sink,
		streams: map[string]*streamWindow{
			"stdout": {},
			"stderr": {},
		},
		initialDelay: 150 * time.Millisecond,
		repeatDelay:  1000 * time.Millisecond,
	}
}

func (s *ExecutionSnapshot) ID() string {
	if s == nil {
		return ""
	}
	return s.id
}

func (s *ExecutionSnapshot) Push(streamName string, chunk []byte) {
	if s == nil || s.sink == nil || len(chunk) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	w, ok := s.streams[streamName]
	if !ok {
		w = &streamWindow{}
		s.streams[streamName] = w
	}
	w.append(chunk)
	w.openLine = chunk[len(chunk)-1] != '\n'
	if s.timer == nil {
		delay := s.initialDelay
		if s.saved {
			delay = s.repeatDelay
		}
		if delay <= 0 {
			delay = 150 * time.Millisecond
		}
		s.timer = time.AfterFunc(delay, s.Flush)
	}
}

// EndCommand marks command EOF by terminating any open line per stream so
// batched commands flush complete lines without merging stdout/stderr.
func (s *ExecutionSnapshot) EndCommand() {
	if s == nil {
		return
	}
	s.mu.Lock()
	var open []string
	for name, w := range s.streams {
		if w.openLine {
			open = append(open, name)
		}
	}
	s.mu.Unlock()
	for _, name := range open {
		s.Push(name, []byte{'\n'})
	}
}

func (s *ExecutionSnapshot) Flush() {
	if s == nil || s.sink == nil {
		return
	}
	// Serialize Flush and Discard so Discard never misses an in-flight SaveSnapshot.
	s.flushMu.Lock()
	defer s.flushMu.Unlock()

	s.mu.Lock()
	s.timer = nil
	if s.stopped {
		s.mu.Unlock()
		return
	}
	outEx := s.streams["stdout"].excerpt()
	errEx := s.streams["stderr"].excerpt()
	s.mu.Unlock()

	var parts []string
	if outEx != "" {
		parts = append(parts, outEx)
	}
	if errEx != "" {
		parts = append(parts, "[stderr]\n"+errEx)
	}
	if len(parts) == 0 {
		return
	}
	joined := strings.Join(parts, "\n")
	redacted, _ := security.Redact(joined)
	if strings.TrimSpace(redacted) == "" {
		return
	}
	content := "[Incomplete snapshot " + s.id + "]\n" + redacted
	if err := s.sink.SaveSnapshot(s.id, "Incomplete command output (snapshot)", content); err == nil {
		s.mu.Lock()
		stopped := s.stopped
		if !stopped {
			s.saved = true
		}
		s.mu.Unlock()
		if stopped {
			_ = s.sink.DiscardSnapshot(s.id)
		}
	}
}

func (s *ExecutionSnapshot) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.stopped = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.mu.Unlock()
}

func (s *ExecutionSnapshot) Discard() {
	if s == nil || s.sink == nil {
		return
	}
	s.Stop()
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	s.mu.Lock()
	wasSaved := s.saved
	s.saved = false
	s.mu.Unlock()
	if !wasSaved {
		return
	}
	_ = s.sink.DiscardSnapshot(s.id)
}
