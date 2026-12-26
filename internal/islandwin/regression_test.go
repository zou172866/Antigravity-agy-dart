package islandwin

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNetClientRejectsRedirectsAndTokenLeak(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		route  string
		invoke func(c *NetClient)
	}{
		{"POST_307", http.StatusTemporaryRedirect, "/api/handoff", func(c *NetClient) {
			c.PostJSONTaggedAsync(1, "/api/handoff", `{"secret":"payload"}`, 2000)
		}},
		{"GET_state_302", http.StatusFound, "/api/island-state", func(c *NetClient) {
			c.FetchSnapshotNowAsync(false)
		}},
		{"SSE_stream_302", http.StatusFound, "/api/island-stream", func(c *NetClient) {
			c.StartStream(true, "")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hit atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hit.Add(1)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"ok":true}`)
			}))
			defer target.Close()

			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.route {
					http.Redirect(w, r, target.URL+"/steal", tc.status)
					return
				}
				http.NotFound(w, r)
			}))
			defer origin.Close()

			host, port := hostPort(t, origin.URL)
			w := newEventWaiter()
			c := NewNetClient(host, port, "tok-secret-csrf", w.onNotify)
			w.client = c
			defer c.Stop()

			tc.invoke(c)
			_, _, _ = w.waitFor(500*time.Millisecond, func(e NetEvent) bool {
				return e.Kind == NetEventPostResult || e.Kind == NetEventSnapshot || e.Kind == NetEventError
			})
			if hit.Load() > 0 {
				t.Fatalf("followed %d redirect(s) to %s", hit.Load(), target.URL)
			}
		})
	}
}

func TestSseParserFull1MiBSnapshotNotTruncated(t *testing.T) {
	prefix := `{"ok":true,"activeConversationId":"conv-1m","activeConversationTitle":"`
	suffix := `"}`
	snap := prefix + strings.Repeat("a", maxSnapshotJSONBytes-len(prefix)-len(suffix)) + suffix
	if !NewIslandState().ApplySnapshotJSON(snap, 1700000000000).Applied {
		t.Fatal("direct ApplySnapshotJSON rejected 1 MiB snapshot")
	}

	var p SseParser
	frame := []byte("event: snapshot\ndata: " + snap + "\n\n")
	evs := p.FeedBytes(frame)
	if len(evs) != 1 || len(evs[0]) != len(snap) {
		t.Fatalf("single-chunk SSE got %d events len=%d want=%d", len(evs), len(evs[0]), len(snap))
	}
	if !NewIslandState().ApplySnapshotJSON(evs[0], 1700000000000).Applied {
		t.Fatal("ApplySnapshotJSON rejected 1 MiB snapshot after SSE parsing")
	}

	p.Reset()
	var chunked []string
	chunked = append(chunked, p.FeedBytes(frame[:19])...)
	chunked = append(chunked, p.FeedBytes(frame[19:25])...)
	chunked = append(chunked, p.FeedBytes(frame[25:])...)
	if len(chunked) != 1 || len(chunked[0]) != len(snap) {
		t.Fatalf("split-prefix SSE got %d events", len(chunked))
	}
}

func TestIslandStateSeqMonotonicityInvalidTitleAndFloatClamps(t *testing.T) {
	st := NewIslandState()
	st.ApplySnapshotJSON(`{"ok":true,"status":{"prefsSeq":5,"focusSeq":2,"palette":"macaron","theme":"light","lang":"zh"}}`, 1000)
	ocB := st.ApplySnapshotJSON(`{"ok":true,"status":{"prefsSeq":6,"focusSeq":3,"palette":"kairos","theme":"mocha","lang":"en"}}`, 1100)
	if !ocB.FocusRequested || st.ThemeKey != "kairos:mocha" {
		t.Fatalf("setup failed: ocB=%+v theme=%q", ocB, st.ThemeKey)
	}
	st.ApplySnapshotJSON(`{"ok":true,"status":{"prefsSeq":4,"focusSeq":1,"palette":"macaron","theme":"light","lang":"zh"}}`, 1200)
	ocReplay := st.ApplySnapshotJSON(`{"ok":true,"status":{"prefsSeq":5,"focusSeq":2,"palette":"sakura","theme":"light","lang":"zh"}}`, 1300)
	if ocReplay.FocusRequested || ocReplay.ThemeChanged || ocReplay.LangChanged {
		t.Fatalf("out-of-order seq replayed changes: %+v theme=%q lang=%q", ocReplay, st.ThemeKey, st.Lang)
	}

	st2 := NewIslandState()
	st2.ActiveConvID = "valid-conv"
	st2.ActiveConvTitle = "Valid Title"
	st2.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"../bad","activeConversationTitle":"Spoofed Title"}`, 1700000000000)
	if st2.ActiveConvID != "" || st2.ActiveConvTitle != "" {
		t.Fatalf("invalid activeConversationId left id=%q title=%q", st2.ActiveConvID, st2.ActiveConvTitle)
	}

	st3 := NewIslandState()
	st3.ApplySnapshotJSON(`{"ok":true,"quota":{"available":true,"gemini":{"fiveHour":{"remainingPct":2147483648,"level":"ok"},"weekly":{"remainingPct":1e20,"level":"ok"}}}}`, 1700000000000)
	if st3.Quota5hPct != 100 || st3.QuotaWkPct != 100 {
		t.Fatalf("quotaBucket overflow: 5h=%d wk=%d", st3.Quota5hPct, st3.QuotaWkPct)
	}
	merged := st3.BuildLegacyMergedSnapshot(nil, WatchdogPickResult{BestID: "c1", ActivePhase: "IDLE"}, map[string]any{
		"transcriptFound":      true,
		"turnsWithUsage":       1,
		"currentContextTokens": 21474837,
		"ttlRemainingSec":      2147483648.0,
		"modelProfile":         map[string]any{"windowTokens": 1},
	})
	if merged["contextPct"] != 100 || merged["ttlRemainingSec"] != 2147483647 {
		t.Fatalf("BuildLegacyMergedSnapshot overflow: pct=%v ttl=%v", merged["contextPct"], merged["ttlRemainingSec"])
	}

	unconfSnap := mustSnap(t, `{"ok":false,"scope":"global","confirmedConversation":false,"anchors":{"confirmed":true,"conversationId":"c1","workspace":"/w"}}`)
	if got := BuildPromptFromHandoff(unconfSnap, false); got != "" {
		t.Fatalf("BuildPromptFromHandoff returned %d bytes on unconfirmed failed global snapshot", len(got))
	}
}

func TestNetClientDropsStaleFetchAndLegacyPollAfterRetarget(t *testing.T) {
	t.Run("sse_plus_async_fetch", func(t *testing.T) {
		releaseA := make(chan struct{})
		inA := make(chan struct{}, 1)
		mux := http.NewServeMux()
		mux.HandleFunc("/api/island-stream", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			conv := r.URL.Query().Get("conversationId")
			toks := 11111
			if conv == "conv-B" {
				toks = 22222
			}
			fmt.Fprintf(w, "data: {\"ok\":true,\"activeConversationId\":%q,\"activeConversationTitle\":\"Title-%s\",\"hasUsage\":true,\"contextTokens\":%d}\n\n", conv, conv, toks)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		})
		mux.HandleFunc("/api/island-state", func(w http.ResponseWriter, r *http.Request) {
			conv := r.URL.Query().Get("conversationId")
			if conv == "conv-A" {
				inA <- struct{}{}
				select {
				case <-releaseA:
				case <-r.Context().Done():
					return
				}
			}
			fmt.Fprintf(w, `{"ok":true,"activeConversationId":%q,"activeConversationTitle":"Title-%s","hasUsage":true,"contextTokens":11111}`, conv, conv)
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()

		host, port := hostPort(t, srv.URL)
		w := newEventWaiter()
		c := NewNetClient(host, port, "tok", w.onNotify)
		w.client = c
		defer c.Stop()

		c.StartStream(false, "conv-A")
		if _, _, ok := w.waitFor(2*time.Second, func(e NetEvent) bool { return e.Kind == NetEventSnapshot && strings.Contains(e.Payload, `"conv-A"`) }); !ok {
			t.Fatal("missing conv-A")
		}
		c.FetchSnapshotNowAsync(false)
		<-inA

		c.UpdateStreamTarget(false, "conv-B")
		if _, _, ok := w.waitFor(2*time.Second, func(e NetEvent) bool { return e.Kind == NetEventSnapshot && strings.Contains(e.Payload, `"conv-B"`) }); !ok {
			t.Fatal("missing conv-B")
		}
		close(releaseA)
		if ev, _, ok := w.waitFor(250*time.Millisecond, func(e NetEvent) bool { return e.Kind == NetEventSnapshot && strings.Contains(e.Payload, `"conv-A"`) }); ok {
			t.Fatalf("stale conv-A async fetch dispatched after retarget: %s", ev.Payload)
		}
	})

	t.Run("legacy_poll", func(t *testing.T) {
		releaseOld := make(chan struct{})
		oldEntered := make(chan struct{}, 1)
		var oldOnce sync.Once
		mux := http.NewServeMux()
		mux.HandleFunc("/api/island-stream", func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
		mux.HandleFunc("/api/island-state", func(w http.ResponseWriter, r *http.Request) {
			cid := r.URL.Query().Get("conversationId")
			if cid == "conv-old" {
				oldOnce.Do(func() { oldEntered <- struct{}{} })
				select {
				case <-releaseOld:
				case <-r.Context().Done():
					return
				}
				fmt.Fprint(w, `{"ok":true,"activeConversationId":"conv-old"}`)
				return
			}
			fmt.Fprintf(w, `{"ok":true,"activeConversationId":%q}`, cid)
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()

		host, port := hostPort(t, srv.URL)
		w := newEventWaiter()
		c := NewNetClient(host, port, "", w.onNotify)
		w.client = c
		defer c.Stop()

		c.StartStream(false, "conv-old")
		<-oldEntered
		c.UpdateStreamTarget(false, "conv-new")
		ev1, _, ok1 := w.waitFor(500*time.Millisecond, isKind(NetEventSnapshot))
		if !ok1 || !strings.Contains(ev1.Payload, "conv-new") {
			t.Fatalf("expected immediate conv-new after retarget, ok=%v ev=%+v", ok1, ev1)
		}
		close(releaseOld)
		if ev2, _, ok2 := w.waitFor(250*time.Millisecond, func(e NetEvent) bool { return e.Kind == NetEventSnapshot && strings.Contains(e.Payload, "conv-old") }); ok2 {
			t.Fatalf("stale conv-old poll dispatched after retarget: %s", ev2.Payload)
		}
	})
}

func TestLiveSidecarAllThreeCopyButtonsUnmodifiedResponse(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping live sidecar binary test in -short mode")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "agy-dart")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "./cmd/agy-dart")
	build.Dir = repoRoot
	build.Env = append(build.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build failed: %v\n%s", err, out)
	}

	tmp := t.TempDir()
	cmd := exec.Command(bin, "sidecar")
	cmd.Dir = tmp
	cmd.Env = liveSidecarEnv(tmp)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
	})

	portCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if m := listenLineRE.FindStringSubmatch(sc.Text()); m != nil {
				portCh <- m[1]
				return
			}
		}
		close(portCh)
	}()
	var portStr string
	select {
	case portStr = <-portCh:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for sidecar")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 {
		t.Fatalf("bad port %q", portStr)
	}
	pc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := pc.Get("http://127.0.0.1:" + portStr + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	pc.CloseIdleConnections()
	tok := string(tokenMetaRE.FindSubmatch(page)[1])

	w := newEventWaiter()
	nc := NewNetClient("127.0.0.1", uint16(port), tok, w.onNotify)
	w.client = nc
	defer nc.Stop()

	st := NewIslandState()
	st.AutoFollow = false
	st.LockedConvID = "conv-live-target-all3"
	st.Lang = "en"

	for i, tc := range []struct {
		name string
		btn  FlashButtonID
	}{
		{"CopyPrompt", FlashButtonCopyPrompt},
		{"CopyBrief", FlashButtonCopyBrief},
		{"CopyCompact", FlashButtonCopyCompact},
	} {
		ctrl := NewCopyActionController()
		var copied string
		writeClip := func(s string) bool { copied = s; return true }
		trig := ctrl.Trigger(tc.btn, st, true, writeClip)
		body, err := json.Marshal(trig.Request.Payload)
		if err != nil {
			t.Fatal(err)
		}
		reqID := i + 1
		nc.PostJSONTaggedAsync(reqID, trig.Request.Route, string(body), 5000)
		ev, _, ok := w.waitFor(5*time.Second, func(e NetEvent) bool {
			return e.Kind == NetEventPostResult && e.ReqID == reqID
		})
		if !ok || !ev.OK {
			t.Fatalf("%s: HTTP failed: ok=%v ev=%+v", tc.name, ok, ev)
		}
		var raw map[string]any
		if err := json.Unmarshal([]byte(ev.Payload), &raw); err != nil {
			t.Fatal(err)
		}
		eff := ctrl.OnHTTPResponse(trig.Request.OpSeq, raw, st, writeClip)
		if strings.TrimSpace(copied) == "" || strings.Contains(eff.FlashText, "Failed") {
			t.Errorf("%s failed: flash=%q copiedLen=%d resp=%.200s", tc.name, eff.FlashText, len(copied), ev.Payload)
		}
	}
}
