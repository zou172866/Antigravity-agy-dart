package hostapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
)

func TestParseLoopbackLSAddress(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"127.0.0.1:8080", true},
		{"localhost:9000", true},
		{"[::1]:5000", true},
		{"192.168.1.1:8080", false},
		{"example.com:8080", false},
		{"http://127.0.0.1:8080", false},
		{"127.0.0.1:0", false},
	}
	for _, tc := range cases {
		_, _, ok := ParseLoopbackLSAddress(tc.raw)
		if ok != tc.want {
			t.Fatalf("ParseLoopbackLSAddress(%q) = %v, want %v", tc.raw, ok, tc.want)
		}
	}
}

func TestConnectMetadataAnd64EntryLRU(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != conversationAPIMethodGet {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("x-antigravity-csrf-token") != "secret-csrf" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		hits.Add(1)
		var req struct {
			ConversationID string `json:"conversationId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"conversation": map[string]any{
				"id": req.ConversationID,
				"annotations": map[string]any{
					"title": "Test Conv",
				},
				"state": map[string]any{
					"runState": "RUN_STATE_RUNNING",
				},
			},
		})
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	c := New(Options{
		LSAddress: addr,
		CSRFToken: "secret-csrf",
	})

	ctx := context.Background()
	id1 := identity.ConvID("conv-001")
	m1, err := c.Metadata(ctx, id1)
	if err != nil || m1.Title != "Test Conv" || !m1.IsRunning {
		t.Fatalf("unexpected metadata: %+v err=%v", m1, err)
	}
	_, err = c.Metadata(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit due to LRU cache, got %d", hits.Load())
	}

	for i := 2; i <= 65; i++ {
		cid := identity.ConvID("conv-" + string(rune('a'+i/26)) + string(rune('a'+i%26)))
		if _, err := c.Metadata(ctx, cid); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Metadata(ctx, id1); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 66 {
		t.Fatalf("expected conv-001 to be evicted after 64 inserts, got %d hits", hits.Load())
	}
}

func TestReadOnlySummaryDBAndPbtxtBurst(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "conversation_summaries.db")
	db, err := sqlite.Open(dbPath, sqlite.Options{})
	if err != nil {
		t.Fatalf("sqlite open: %v", err)
	}
	_, err = db.Exec(`CREATE TABLE conversation_summaries (
		conversation_id TEXT PRIMARY KEY,
		title TEXT,
		workspace_uris TEXT,
		parent_conversation_id TEXT,
		nesting_depth INTEGER,
		agent_name TEXT,
		killed INTEGER,
		archived INTEGER,
		last_user_input_time TEXT
	);`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO conversation_summaries VALUES ('conv-abc', 'Fix bug', 'D:/repo', '', 0, '', 0, 0, '2026-12-09T01:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	dbAbs, _ := pathutil.Resolve("", dbPath)
	c := New(Options{SummaryDBPath: dbAbs})
	sum, ok := c.Summary("conv-abc")
	if !ok || !sum.Found || sum.Title != "Fix bug" || sum.Cwd != "D:/repo" || sum.Archived {
		t.Fatalf("unexpected summary: %+v ok=%v", sum, ok)
	}

	pbtxt := `
# comment archived: true
title: "Hello \"World\""
side_question_titles {
  archived: true
  title: "Nested"
}
archived: false
last_user_view_time {
  seconds: 1796800000
  nanos: 500000000
}
`
	arch, title, viewMs := ParseAnnotationViewMetadata(pbtxt)
	if arch == nil || *arch != false || title != `Hello "World"` || viewMs != 1796800000500 {
		t.Fatalf("unexpected pbtxt parse: arch=%v title=%q viewMs=%d", arch, title, viewMs)
	}

	tracker := NewBurstTracker(250)
	entries := []AnnotationEntry{
		{ConvID: "conv-A", ViewMs: 1796800000100, MtimeMs: 100},
		{ConvID: "conv-B", ViewMs: 1796800000000, MtimeMs: 90},
	}
	sel, ok := tracker.Select(entries, "conv-A")
	if !ok || sel.ConvID != "conv-B" {
		t.Fatalf("expected burst disambiguation to pick arriving conv-B, got %+v ok=%v", sel, ok)
	}
}

func TestUndeliveredNotice(t *testing.T) {
	tmp := t.TempDir()
	convID := identity.ConvID("11111111-2222-3333-4444-555555555555")
	msgDir := filepath.Join(tmp, string(convID), ".system_generated", "messages")
	undelivDir := filepath.Join(msgDir, "undelivered")
	if err := os.MkdirAll(undelivDir, 0o755); err != nil {
		t.Fatal(err)
	}

	uuid := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	if err := os.WriteFile(filepath.Join(undelivDir, uuid), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	payload := `{"id":"` + uuid + `","recipient":"` + string(convID) + `","sender":"system","content":"[Notice] The conversation has been idle for 7m with background tasks or subagents still running."}`
	if err := os.WriteFile(filepath.Join(msgDir, uuid+".json"), []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}

	brainAbs, _ := pathutil.Resolve("", tmp)
	notice, ok := UndeliveredNotice(brainAbs, convID)
	if !ok || !strings.Contains(notice, "idle for 7m") {
		t.Fatalf("unexpected undelivered notice: %q ok=%v", notice, ok)
	}

	_ = time.Second
}
