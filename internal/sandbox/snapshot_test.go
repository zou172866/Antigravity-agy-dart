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
