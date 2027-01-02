package hostapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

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

func TestLocalhostMetadataIPv4Listener(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Host, "localhost:") || r.Header.Get("x-antigravity-csrf-token") != "fixture" {
			t.Error("host or authentication header changed")
		}
		fmt.Fprint(w, `{"conversation":{"id":"conv-1","metadata":{"projectId":"project-1"}}}`)
	}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c := New(Options{CSRFToken: "fixture"}).(*client)
	meta, err := c.getViaHTTP(context.Background(), "localhost:"+port, "conv-1")
	if err != nil || meta.ProjectID != "project-1" {
		t.Fatalf("localhost metadata: %+v err=%v", meta, err)
	}
}

func TestOrderLoopbackIPs(t *testing.T) {
	v6 := net.IPAddr{IP: net.ParseIP("::1")}
	v4 := net.IPAddr{IP: net.ParseIP("127.0.0.1")}
	v4Mapped := net.IPAddr{IP: net.ParseIP("::ffff:127.0.0.1")}

	got := orderLoopbackIPs("localhost", []net.IPAddr{v6, v4, v4Mapped, v6})
	if len(got) != 2 || got[0].String() != "127.0.0.1" || got[1].String() != "::1" {
		t.Fatalf("localhost ordering/dedup: got %v, want [127.0.0.1 ::1]", got)
	}

	gotExplicitV6 := orderLoopbackIPs("::1", []net.IPAddr{v6, v4})
	if len(gotExplicitV6) != 2 || gotExplicitV6[0].String() != "::1" || gotExplicitV6[1].String() != "127.0.0.1" {
		t.Fatalf("explicit ::1 must preserve order, got %v", gotExplicitV6)
	}

	gotSingleV6 := orderLoopbackIPs("localhost", []net.IPAddr{v6})
	if len(gotSingleV6) != 1 || gotSingleV6[0].String() != "::1" {
		t.Fatalf("single ::1: got %v", gotSingleV6)
	}
}

func TestLocalhostMetadataIPv6Listener(t *testing.T) {
	ips, err := net.DefaultResolver.LookupIPAddr(context.Background(), "localhost")
	if err != nil {
		t.Skipf("localhost lookup unavailable: %v", err)
	}
	hasV6 := false
	for _, ip := range ips {
		if ip.IP.Equal(net.IPv6loopback) {
			hasV6 = true
			break
		}
	}
	if !hasV6 {
		t.Skip("localhost does not resolve ::1 in this environment")
	}

	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback listener unavailable: %v", err)
	}
	srv := &httptest.Server{
		Listener: ln,
		Config: &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.Host, "localhost:") || r.Header.Get("x-antigravity-csrf-token") != "fixture" {
					t.Error("host or authentication header changed")
				}
				fmt.Fprint(w, `{"conversation":{"id":"conv-v6","metadata":{"projectId":"project-v6"}}}`)
			}),
		},
	}
	srv.Start()
	defer srv.Close()

	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c := New(Options{CSRFToken: "fixture"}).(*client)
	meta, err := c.getViaHTTP(context.Background(), "localhost:"+port, "conv-v6")
	if err != nil || meta.ProjectID != "project-v6" {
		t.Fatalf("localhost IPv6 fallback metadata: %+v err=%v", meta, err)
	}
}

func TestLoopbackDialContextCanceledNotNonLoopback(t *testing.T) {
	hc := newLoopbackHTTPClient(100 * time.Millisecond)
	tr := hc.Transport.(*http.Transport)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := tr.DialContext(ctx, "tcp", "localhost:1")
	if err == nil {
		t.Fatal("expected canceled dial to fail")
	}
	if strings.Contains(err.Error(), ErrNonLoopback.Error()) {
		t.Fatalf("canceled dial must not report ErrNonLoopback, got %v", err)
	}
}

func TestConversationMetadataFormats(t *testing.T) {
	for _, tc := range []struct {
		fields string
		child  bool
	}{
		{`"rootConversationId":"parent"`, true},
		{`"rootConversationId":"parent","isBattleModeFork":true`, false},
		{`"subagentSpec":{"name":"self"}`, true},
	} {
		raw := `{"response":{"conversationMetadata":{"metadata":{` + tc.fields + `,"projectId":"p"}}}}`
		m, err := parseConversationMetaJSON([]byte(raw), "a")
		if err != nil || m.IsSubagent != tc.child || m.ProjectID != "p" {
			t.Errorf("incorrect attribution for %s: %+v err=%v", raw, m, err)
		}
	}
	for _, input := range []string{
		`{"conversation":{"id":"a","metadata":{"projectId":"p","parentConversationId":"b"},"state":{"runState":"RUN_STATE_CANCELLING"}}}`,
		`{"response":{"conversationMetadata":{"conversationId":"a","metadata":{"projectId":"p","parentConversationId":"b"},"runState":"RUN_STATE_CANCELLING"}}}`,
		`{"response":{"conversation_metadata":{"metadata":{"project_id":"p","parent_conversation_id":"b"},"run_state":"RUN_STATE_CANCELLING"}}}`,
	} {
		m, err := parseConversationMetaJSON([]byte(input), "a")
		if err != nil || m.ID != "a" || m.ProjectID != "p" || !m.IsSubagent || !m.IsCancelling {
			t.Errorf("lost identity or status: %+v err=%v", m, err)
		}
	}
	for _, input := range []string{
		`{"response":{"conversationMetadata":{}}}`,
		`{"error":"failed","response":{"conversationMetadata":{"metadata":{"projectId":"p"}}}}`,
		`{"response":{"conversation_metadata":{"conversation_id":"other","metadata":{"project_id":"p"}}}}`,
		`{"id":"a","conversationId":"other","metadata":{"projectId":"p"}}`,
	} {
		if m, err := parseConversationMetaJSON([]byte(input), "a"); err == nil {
			t.Errorf("accepted invalid metadata: %+v", m)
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
	if !ok || !sum.Found || !sum.IdentityKnown || sum.Title != "Fix bug" || sum.Cwd != "D:/repo" || sum.Archived {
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

	annDir := filepath.Join(tmp, "annotations")
	if err := os.MkdirAll(annDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pathA := filepath.Join(annDir, "conv-A.pbtxt")
	pathB := filepath.Join(annDir, "conv-B.pbtxt")
	if err := os.WriteFile(pathA, []byte("archived: false\nlast_user_view_time { seconds: 1796800000 nanos: 100000000 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pathB, []byte("archived: false\nlast_user_view_time { seconds: 1796800000 nanos: 0 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tB := time.Unix(1796800000, 0)
	tA := tB.Add(time.Second)
	if err := os.Chtimes(pathA, tA, tA); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(pathB, tB, tB); err != nil {
		t.Fatal(err)
	}
	annAbs, err := pathutil.Resolve("", annDir)
	if err != nil {
		t.Fatal(err)
	}
	tracker := NewBurstTracker(250)
	sel, ok := tracker.ActiveView(annAbs, "conv-A", nil)
	if !ok || sel.ConvID != "conv-B" {
		t.Fatalf("expected burst disambiguation to pick arriving conv-B, got %+v ok=%v", sel, ok)
	}
}

func TestHostapiNonLoopbackStartErrorUTF8AndBoundedPbtxt(t *testing.T) {
	t.Run("ErrNonLoopback does not fall through to agentapi", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "agentapi-called")
		fakeExe := filepath.Join(t.TempDir(), "fake-agentapi.sh")
		script := "#!/bin/sh\necho called > '" + marker + "'\nexit 0\n"
		if err := os.WriteFile(fakeExe, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		c := New(Options{
			LSAddress:   "example.com:8080",
			CSRFToken:   "tok",
			AgentAPIExe: fakeExe,
		})
		_, err := c.Metadata(context.Background(), "conv-123")
		if err == nil || !strings.Contains(err.Error(), ErrNonLoopback.Error()) {
			t.Fatalf("expected ErrNonLoopback, got %v", err)
		}
		if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
			t.Fatalf("agentapi must not run after ErrNonLoopback")
		}
	})

	t.Run("Start returns unmarshal error on invalid JSON stdout", func(t *testing.T) {
		fakeExe := filepath.Join(t.TempDir(), "fake-agentapi-badjson.sh")
		script := "#!/bin/sh\nprintf '{not-json'\nexit 0\n"
		if err := os.WriteFile(fakeExe, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		c := New(Options{AgentAPIExe: fakeExe})
		if _, err := c.Start(context.Background(), "hi", StartOptions{}); err == nil {
			t.Fatalf("expected json unmarshal error from Start, got nil")
		}
	})

	t.Run("truncateStr preserves UTF-8 boundaries", func(t *testing.T) {
		got := truncateStr(strings.Repeat("中", 10), 10)
		if !utf8.ValidString(got) || len(got) > 10 || got != "中中中" {
			t.Fatalf("unexpected truncateStr result: %q (%d bytes)", got, len(got))
		}
	})

	t.Run("querySummaryRow surfaces non-schema SQL error", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "broken.db")
		db, err := sqlite.Open(dbPath, sqlite.Options{})
		if err != nil {
			t.Fatal(err)
		}
		// Close DB to force a non-ErrNoRows, non-schema error ("sql: database is closed").
		_ = db.Close()
		if _, ok, qerr := querySummaryRow(db, "conv-1", nil); ok || qerr == nil {
			t.Fatalf("expected SQL error from closed DB, got ok=%v err=%v", ok, qerr)
		}
	})

	t.Run("querySummaryRow falls back on missing columns", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "minimal.db")
		db, err := sqlite.Open(dbPath, sqlite.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, title TEXT, workspace_uris TEXT);`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO conversation_summaries VALUES ('conv-min', 'Min Title', '/repo')`); err != nil {
			t.Fatal(err)
		}
		sum, ok, qerr := querySummaryRow(db, "conv-min", nil)
		if qerr != nil || !ok || sum.IdentityKnown || sum.Title != "Min Title" {
			t.Fatalf("expected schema fallback to succeed, got sum=%+v ok=%v err=%v", sum, ok, qerr)
		}
	})

	t.Run("ActiveView bounds oversized pbtxt reads", func(t *testing.T) {
		annDir := t.TempDir()
		huge := "title: \"ok\"\narchived: false\n" + strings.Repeat(" ", maxAnnotationFileBytes+1024) + "\narchived: true\nlast_user_view_time { seconds: 1796800000 nanos: 0 }\n"
		if err := os.WriteFile(filepath.Join(annDir, "conv-huge.pbtxt"), []byte(huge), 0o644); err != nil {
			t.Fatal(err)
		}
		absDir, _ := pathutil.Resolve("", annDir)
		// Because read is bounded to maxAnnotationFileBytes, trailing last_user_view_time is outside the cap.
		if view, ok := NewBurstTracker(250).ActiveView(absDir, "", nil); ok {
			t.Fatalf("expected oversized trailing timestamp to be beyond bounded read, got %+v", view)
		}
	})

	t.Run("loopbackHTTPClient is reused across requests", func(t *testing.T) {
		c := New(Options{}).(*client)
		h1 := c.loopbackHTTPClient()
		h2 := c.loopbackHTTPClient()
		if h1 == nil || h1 != h2 || h1.Transport != h2.Transport {
			t.Fatalf("expected shared loopback http.Client/Transport, got %p vs %p", h1, h2)
		}
	})
}

func TestSummaryLRUCacheAndDiskStampInvalidation(t *testing.T) {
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
	_, err = db.Exec(`INSERT INTO conversation_summaries VALUES ('conv-hot', 'Hot Conv', 'D:/repo', '', 0, '', 0, 0, '2026-12-09T01:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	dbAbs, _ := pathutil.Resolve("", dbPath)
	c := New(Options{SummaryDBPath: dbAbs}).(*client)

	// Repeated lookup on unchanged disk hits LRU cache without reopening SQLite.
	s1, ok1 := c.Summary("conv-hot")
	if !ok1 || !s1.Found || s1.Archived {
		t.Fatalf("initial summary unexpected: %+v ok=%v", s1, ok1)
	}
	if opens := c.summaryLRU.opens.Load(); opens != 1 {
		t.Fatalf("expected 1 SQLite open after first lookup, got %d", opens)
	}
	s2, ok2 := c.Summary("conv-hot")
	if !ok2 || s2.Title != "Hot Conv" {
		t.Fatalf("cached summary unexpected: %+v ok=%v", s2, ok2)
	}
	if opens := c.summaryLRU.opens.Load(); opens != 1 {
		t.Fatalf("expected cached lookup to avoid reopening SQLite, got opens=%d", opens)
	}

	// Updating annotations/<id>.pbtxt changes the disk stamp and invalidates cache immediately.
	annDir := filepath.Join(tmp, "annotations")
	if err := os.MkdirAll(annDir, 0o755); err != nil {
		t.Fatal(err)
	}
	annFile := filepath.Join(annDir, "conv-hot.pbtxt")
	if err := os.WriteFile(annFile, []byte("archived: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s3, ok3 := c.Summary("conv-hot")
	if !ok3 || !s3.Archived {
		t.Fatalf("expected disk stamp invalidation to pick up archived=true, got %+v ok=%v", s3, ok3)
	}
	if opens := c.summaryLRU.opens.Load(); opens != 2 {
		t.Fatalf("expected 2nd SQLite open after annotation change, got %d", opens)
	}

	// Verify LRU capacity stays bounded at summaryCacheMaxEntries and preserves hot entries.
	lru := newSummaryLRU(4)
	now := time.Now()
	paths := []string{dbPath}
	for i := 0; i < 4; i++ {
		cid := identity.ConvID(fmt.Sprintf("c-%d", i))
		lru.put(cid, paths, buildSummaryDiskStamp(paths, cid), now, Summary{Found: true}, true)
	}
	// Touch c-0 so c-1 becomes the least recently used.
	if _, _, hit := lru.get("c-0", now); !hit {
		t.Fatal("expected c-0 hit")
	}
	lru.put("c-4", paths, buildSummaryDiskStamp(paths, "c-4"), now, Summary{Found: true}, true)
	if lru.len() != 4 {
		t.Fatalf("expected LRU len=4, got %d", lru.len())
	}
	if _, _, hit := lru.get("c-0", now); !hit {
		t.Fatal("hot c-0 should survive eviction")
	}
	if _, _, hit := lru.get("c-1", now); hit {
		t.Fatal("cold c-1 should have been evicted")
	}
}
