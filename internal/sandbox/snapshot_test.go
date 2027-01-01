package sandbox

import (
	"strings"
	"sync"
	"testing"
	"time"
)

type memSnapshotSink struct {
	mu        sync.Mutex
	saved     map[string]string
	discarded []string
}

func (m *memSnapshotSink) SaveSnapshot(id, label, content string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saved == nil {
		m.saved = make(map[string]string)
	}
	m.saved[id] = content
	return nil
}

func (m *memSnapshotSink) DiscardSnapshot(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.saved, id)
	m.discarded = append(m.discarded, id)
	return nil
}

func TestRetainedOutputEdgesSingleLineSafety(t *testing.T) {
	head := "status=ok result=ready " + strings.Repeat("x", 100) + " api_key=sk-ant-12345678901234567890123456"
	tail := "truncfrag DB_PASS=super_secret_password_9999 done_marker"
	out := RetainedOutputEdges(head, tail, "\n[gap]\n")
	if strings.Contains(out, "sk-ant-12345678901234567890123456") {
		t.Fatalf("head secret leaked: %q", out)
	}
	if strings.Contains(out, "super_secret_password_9999") {
		t.Fatalf("tail secret leaked: %q", out)
	}
	if !strings.Contains(out, "status=ok") || !strings.Contains(out, "done_marker") {
		t.Fatalf("expected safe edges preserved, got %q", out)
	}
}

func TestExecutionSnapshotFlushEndCommandAndDiscard(t *testing.T) {
	sink := &memSnapshotSink{}
	snap := NewExecutionSnapshot(sink)
	snap.initialDelay = 20 * time.Millisecond
	snap.Push("stdout", []byte("line one\napi_key=SuperSecretValue123456\npartial_unterminated"))
	snap.EndCommand()

	var content string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sink.mu.Lock()
		content = sink.saved[snap.ID()]
		sink.mu.Unlock()
		if content != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(content, "line one") || !strings.Contains(content, "partial_unterminated") {
		t.Fatalf("expected EndCommand to flush open line, got %q", content)
	}
	if strings.Contains(content, "SuperSecretValue123456") {
		t.Fatalf("expected secret redacted in snapshot, got %q", content)
	}
	snap.Discard()
	sink.mu.Lock()
	_, stillThere := sink.saved[snap.ID()]
	sink.mu.Unlock()
	if stillThere {
		t.Fatal("expected Discard to remove saved snapshot")
	}
}

func TestNewSnapshotStreamIndependentFiltersAndFlush(t *testing.T) {
	sink := &memSnapshotSink{}
	snap := NewExecutionSnapshot(sink)
	snap.initialDelay = time.Hour
	defer snap.Stop()

	writeOut, flushOut := newSnapshotStream(snap, "stdout")
	writeErr, flushErr := newSnapshotStream(snap, "stderr")

	writeOut([]byte("stdout-before\n-----BEGIN PRIVATE KEY-----\nTOP_SECRET_KEY_BODY\n"))
	writeErr([]byte("stderr-intact\n"))
	writeErr([]byte("trailing\n-----BEGIN "))

	snap.Flush()
	sink.mu.Lock()
	beforeFlush := sink.saved[snap.ID()]
	sink.mu.Unlock()
	if strings.Contains(beforeFlush, "-----BEGIN") {
		t.Fatalf("expected partial PEM prefix buffered until stream flush, got %q", beforeFlush)
	}

	flushOut()
	flushErr()
	snap.EndCommand()
	snap.Flush()

	sink.mu.Lock()
	afterFlush := sink.saved[snap.ID()]
	sink.mu.Unlock()
	if !strings.Contains(afterFlush, "stdout-before") || !strings.Contains(afterFlush, "[REDACTED:PRIVATE_KEY]") {
		t.Fatalf("expected redacted stdout in snapshot, got %q", afterFlush)
	}
	if strings.Contains(afterFlush, "TOP_SECRET_KEY_BODY") {
		t.Fatalf("expected PEM body redacted from stdout snapshot, got %q", afterFlush)
	}
	if !strings.Contains(afterFlush, "stderr-intact") {
		t.Fatalf("expected independent stderr stream unaffected by stdout PEM state, got %q", afterFlush)
	}
	if !strings.Contains(afterFlush, "trailing\n-----BEGIN ") {
		t.Fatalf("expected buffered stderr carry emitted on flush, got %q", afterFlush)
	}
}
