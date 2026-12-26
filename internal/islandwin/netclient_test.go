package islandwin

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// eventWaiter collects NetClient events, woken by the onNotify callback.
type eventWaiter struct {
	notify chan struct{}
	client *NetClient
}

func newEventWaiter() *eventWaiter {
	return &eventWaiter{notify: make(chan struct{}, 1)}
}

func (w *eventWaiter) onNotify() {
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

// waitFor drains events until match returns true or the timeout passes. It
// returns the matching event and every event drained on the way.
func (w *eventWaiter) waitFor(timeout time.Duration, match func(NetEvent) bool) (NetEvent, []NetEvent, bool) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	var seen []NetEvent
	for {
		for _, ev := range w.client.DrainEvents() {
			seen = append(seen, ev)
			if match(ev) {
				return ev, seen, true
			}
		}
		select {
		case <-w.notify:
		case <-deadline.C:
			for _, ev := range w.client.DrainEvents() {
				seen = append(seen, ev)
				if match(ev) {
					return ev, seen, true
				}
			}
			return NetEvent{}, seen, false
		}
	}
}

func isKind(k NetEventKind) func(NetEvent) bool {
	return func(ev NetEvent) bool { return ev.Kind == k }
}

// waitGoroutines polls until runtime.NumGoroutine() <= baseline.
func waitGoroutines(t *testing.T, baseline int, within time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(within)
	n := runtime.NumGoroutine()
	for n > baseline && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		n = runtime.NumGoroutine()
	}
	if n > baseline {
		buf := make([]byte, 1<<20)
		buf = buf[:runtime.Stack(buf, true)]
		t.Fatalf("goroutine leak: %d running, baseline %d\n%s", n, baseline, buf)
	}
	return n
}

func hostPort(t *testing.T, rawURL string) (string, uint16) {
	t.Helper()
	hp := strings.TrimPrefix(rawURL, "http://")
	host, portStr, err := net.SplitHostPort(hp)
	if err != nil {
		t.Fatalf("split %q: %v", rawURL, err)
	}
	p, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("port %q: %v", portStr, err)
	}
	return host, uint16(p)
}

func TestSseCapAndCancel(t *testing.T) {
	t.Run("URLEncodeComponent", func(t *testing.T) {
		cases := map[string]string{
			"":                  "",
			"AZaz09-_.~":        "AZaz09-_.~",
			"conv a/b":          "conv%20a%2Fb",
			"a&b=c?d#e":         "a%26b%3Dc%3Fd%23e",
			"\xe4\xb8\xad":      "%E4%B8%AD",
			"%":                 "%25",
			"\x00\xff":          "%00%FF",
			"conv-live-target1": "conv-live-target1",
		}
		for in, want := range cases {
			if got := URLEncodeComponent(in); got != want {
				t.Errorf("URLEncodeComponent(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("SnapshotDeduplicator", func(t *testing.T) {
		var d SnapshotDeduplicator
		if d.ShouldDispatch("", false) || d.ShouldDispatch("", true) {
			t.Fatal("empty payload must never dispatch")
		}
		if !d.ShouldDispatch(`{"a":1}`, false) {
			t.Fatal("first payload must dispatch")
		}
		if d.ShouldDispatch(`{"a":1}`, false) {
			t.Fatal("identical payload must be suppressed")
		}
		if !d.ShouldDispatch(`{"a":1}`, true) {
			t.Fatal("force must dispatch identical payload")
		}
		if !d.ShouldDispatch(`{"a":2}`, false) {
			t.Fatal("changed payload must dispatch")
		}
		d.Reset()
		if !d.ShouldDispatch(`{"a":2}`, false) {
			t.Fatal("payload after Reset must dispatch")
		}

		var cd SnapshotDeduplicator
		var dispatched atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < 64; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 100; j++ {
					if cd.ShouldDispatch(`{"same":true}`, false) {
						dispatched.Add(1)
					}
				}
			}()
		}
		wg.Wait()
		if got := dispatched.Load(); got != 1 {
			t.Fatalf("concurrent identical payloads dispatched %d times, want 1", got)
		}
	})

	t.Run("SseParserFraming", func(t *testing.T) {
		var p SseParser
		var got []string
		stream := ": keepalive\n" +
			"event: snapshot\n" +
			"data: {\"a\":1}\n\n" +
			"data:line1\r\n" +
			"data: line2\r\n" +
			"id: 7\r\n" +
			"\r\n" +
			": ping\n\n" +
			"event: snapshot\n" +
			"data: tail\n\n"
		// Feed one byte at a time to exercise chunk boundaries.
		for i := 0; i < len(stream); i++ {
			got = append(got, p.FeedBytes([]byte{stream[i]})...)
		}
		want := []string{`{"a":1}`, "line1\nline2", "tail"}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("events = %q, want %q", got, want)
		}

		got = p.FeedBytes([]byte("data: partial"))
		if len(got) != 0 {
			t.Fatalf("partial line produced %q", got)
		}
		p.Reset()
		got = p.FeedBytes([]byte("\ndata: fresh\n\n"))
		if fmt.Sprint(got) != fmt.Sprint([]string{"fresh"}) {
			t.Fatalf("after Reset events = %q, want [fresh]", got)
		}
	})

	t.Run("SseParserLineCap", func(t *testing.T) {
		var p SseParser
		huge := "data: " + strings.Repeat("x", MaxSSELineBytes+100*1024) + "\n"
		var got []string
		// Several chunks so the cap must hold across FeedBytes calls.
		for off := 0; off < len(huge); off += 10000 {
			end := off + 10000
			if end > len(huge) {
				end = len(huge)
			}
			got = append(got, p.FeedBytes([]byte(huge[off:end]))...)
		}
		if cap(p.lineBuf) > 2*MaxSSELineBytes {
			t.Fatalf("line buffer grew to %d bytes, want bounded near %d", cap(p.lineBuf), MaxSSELineBytes)
		}
		got = append(got, p.FeedBytes([]byte("\ndata: next\n\n"))...)
		if len(got) != 1 || got[0] != "next" {
			t.Fatalf("got %q, want [next] (oversized line must be dropped)", got)
		}

		for _, ending := range []string{"\n", "\r\n"} {
			for _, payloadLen := range []int{MaxSSELineBytes - 5, MaxSSELineBytes} {
				payload := strings.Repeat("a", payloadLen)
				evs := p.FeedBytes([]byte("data: " + payload + ending + ending))
				if len(evs) != 1 || len(evs[0]) != payloadLen {
					gotLen := -1
					if len(evs) > 0 {
						gotLen = len(evs[0])
					}
					t.Fatalf("ending=%q len=%d: got %d events (len=%d), want 1 intact event", ending, payloadLen, len(evs), gotLen)
				}
			}
		}

		for _, line := range []string{
			"data: " + strings.Repeat("b", MaxSSELineBytes+1) + "\n\n",
			"data:" + strings.Repeat("b", MaxSSELineBytes+1) + "\n\n",
			"data: " + strings.Repeat("b", MaxSSELineBytes+1) + "\r\n\r\n",
			"data: ok\ndata: " + strings.Repeat("b", MaxSSELineBytes+10) + "\n\n",
			"data: " + strings.Repeat("b", MaxSSELineBytes+10) + "\ndata: trailing\n\n",
		} {
			if evs := p.FeedBytes([]byte(line)); len(evs) != 0 {
				t.Fatalf("oversized data line emitted %d event(s) (first len=%d), want 0", len(evs), len(evs[0]))
			}
		}

		comment := ": " + strings.Repeat("c", MaxSSELineBytes+100) + "\ndata: after-comment\n\n"
		if evs := p.FeedBytes([]byte(comment)); fmt.Sprint(evs) != "[after-comment]" {
			t.Fatalf("after oversized comment got %q, want [after-comment]", evs)
		}
	})

	t.Run("SseParserEventCap", func(t *testing.T) {
		var p SseParser
		full := MaxSSELineBytes - len("data:")
		// 2 full 1 MiB lines plus separators leave room for exactly one more short
		// line: 2*full + 1 + 1 + rest == MaxResponseBytes.
		rest := MaxResponseBytes - (2*full + 1) - 1
		if rest <= 0 || rest > full {
			t.Fatalf("bad fixture arithmetic: rest=%d", rest)
		}
		var got []string
		line := []byte("data:" + strings.Repeat("y", full) + "\n")
		for i := 0; i < 2; i++ {
			got = append(got, p.FeedBytes(line)...)
		}
		got = append(got, p.FeedBytes([]byte("data:"+strings.Repeat("z", rest)+"\n"))...)
		// One more (empty) data line needs a separator byte past the cap; then
		// another full line and the event terminator.
		got = append(got, p.FeedBytes([]byte("data:\n"))...)
		got = append(got, p.FeedBytes(line)...)
		got = append(got, p.FeedBytes([]byte("\n"))...)
		if len(got) != 1 {
			t.Fatalf("got %d events, want 1", len(got))
		}
		if n := len(got[0]); n != MaxResponseBytes {
			t.Fatalf("event length %d, want exactly %d", n, MaxResponseBytes)
		}
		if !strings.HasSuffix(got[0], "\n"+strings.Repeat("z", rest)) {
			t.Fatal("event must end with the last line that fit")
		}
		if got := p.FeedBytes([]byte("data: small\n\n")); fmt.Sprint(got) != "[small]" {
			t.Fatalf("event after capped event = %q, want [small]", got)
		}
	})

	t.Run("LargeSingleLineSnapshotPasses1MiB", func(t *testing.T) {
		var p SseParser
		bigTitle := strings.Repeat("s", 128*1024)
		snapJSON := fmt.Sprintf(`{"ok":true,"activeConversationId":"conv-big","activeConversationTitle":"%s","hasUsage":true,"contextTokens":42000,"windowTokens":200000,"contextPct":21}`, bigTitle)
		evs := p.FeedBytes([]byte("event: snapshot\ndata: " + snapJSON + "\n\n"))
		if len(evs) != 1 || len(evs[0]) != len(snapJSON) {
			t.Fatalf("expected intact 128 KiB snapshot, got %d events (len=%d vs %d)", len(evs), len(evs[0]), len(snapJSON))
		}
		st := NewIslandState()
		oc := st.ApplySnapshotJSON(evs[0], 1700000000000)
		if !oc.Applied || st.ActiveConvID != "conv-big" || len(st.ActiveConvTitle) != len(bigTitle) {
			t.Fatalf("ApplySnapshotJSON failed on 128 KiB SSE frame: oc=%+v conv=%q titleLen=%d", oc, st.ActiveConvID, len(st.ActiveConvTitle))
		}
	})

	t.Run("ProxyBypass", func(t *testing.T) {
		t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
		t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
		t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
		t.Setenv("NO_PROXY", "")

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/island-stream":
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				fmt.Fprint(w, "data: {\"ok\":true,\"proxyBypass\":true}\n\n")
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				<-r.Context().Done()
			case "/api/handoff":
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"ok":true}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		host, port := hostPort(t, srv.URL)
		w := newEventWaiter()
		c := NewNetClient(host, port, "tok", w.onNotify)
		w.client = c
		defer c.Stop()

		if c.transport == nil || c.client.Transport != c.transport {
			t.Fatalf("NetClient must use its dedicated transport, got client.Transport=%T transport=%p", c.client.Transport, c.transport)
		}
		if c.transport.Proxy != nil {
			t.Fatal("NetClient transport.Proxy must be nil (must not fall back to http.ProxyFromEnvironment)")
		}

		c.StartStream(true, "")
		ev, seen, ok := w.waitFor(2*time.Second, isKind(NetEventSnapshot))
		if !ok || !strings.Contains(ev.Payload, `"proxyBypass":true`) {
			t.Fatalf("SSE did not bypass broken proxy: ok=%v ev=%+v seen=%+v", ok, ev, seen)
		}
		c.PostJSONTaggedAsync(7, "/api/handoff", `{}`, 2000)
		postEv, seen, ok := w.waitFor(2*time.Second, isKind(NetEventPostResult))
		if !ok || postEv.ReqID != 7 || !postEv.OK {
			t.Fatalf("POST did not bypass broken proxy: ok=%v ev=%+v seen=%+v", ok, postEv, seen)
		}
	})

	t.Run("RedirectBlocked", func(t *testing.T) {
		var targetHits atomic.Int32
		var leakedToken atomic.Bool
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			if r.Header.Get("X-Agy-Dart-Token") != "" {
				leakedToken.Store(true)
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"redirected":true}`)
		}))
		defer target.Close()

		redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/leak", http.StatusFound)
		}))
		defer redirector.Close()

		host, port := hostPort(t, redirector.URL)
		w := newEventWaiter()
		c := NewNetClient(host, port, "secret-token", w.onNotify)
		w.client = c
		defer c.Stop()

		status, _, ok := c.httpRequest(http.MethodGet, "/api/island-state", nil, 2*time.Second)
		if ok || status != http.StatusFound {
			t.Fatalf("GET redirect = (status=%d ok=%v), want (302, false)", status, ok)
		}
		status, _, ok = c.httpRequest(http.MethodPost, "/api/handoff", []byte(`{}`), 2*time.Second)
		if ok || status != http.StatusFound {
			t.Fatalf("POST redirect = (status=%d ok=%v), want (302, false)", status, ok)
		}
		c.StartStream(true, "")
		if _, seen, gotErr := w.waitFor(2*time.Second, isKind(NetEventError)); !gotErr {
			t.Fatalf("SSE 302 did not report error: seen=%+v", seen)
		}
		if hits := targetHits.Load(); hits != 0 {
			t.Fatalf("redirect target received %d request(s) (leakedToken=%v), want 0", hits, leakedToken.Load())
		}
	})

	t.Run("PushEventCoalescingAndCap", func(t *testing.T) {
		c := NewNetClient("127.0.0.1", 8765, "", nil)
		defer c.Stop()

		for i := 0; i < 20; i++ {
			c.pushEvent(NetEvent{Kind: NetEventSnapshot, OK: true, Payload: fmt.Sprintf(`{"n":%d}`, i)})
		}
		c.pushEvent(NetEvent{Kind: NetEventError})
		c.pushEvent(NetEvent{Kind: NetEventError})
		c.pushEvent(NetEvent{Kind: NetEventLegacyFallback})
		c.pushEvent(NetEvent{Kind: NetEventLegacyFallback})
		c.pushEvent(NetEvent{Kind: NetEventPostResult, ReqID: 1, OK: true, Payload: "p1"})
		c.pushEvent(NetEvent{Kind: NetEventSnapshot, OK: true, Payload: `{"n":99}`})
		c.pushEvent(NetEvent{Kind: NetEventPostResult, ReqID: 2, OK: true, Payload: "p2"})

		evs := c.DrainEvents()
		want := []NetEvent{
			{Kind: NetEventError},
			{Kind: NetEventLegacyFallback},
			{Kind: NetEventPostResult, ReqID: 1, OK: true, Payload: "p1"},
			{Kind: NetEventSnapshot, OK: true, Payload: `{"n":99}`},
			{Kind: NetEventPostResult, ReqID: 2, OK: true, Payload: "p2"},
		}
		if fmt.Sprint(evs) != fmt.Sprint(want) {
			t.Fatalf("coalesced events = %+v, want %+v", evs, want)
		}

		for i := 1; i <= maxPendingPostResults+10; i++ {
			c.pushEvent(NetEvent{Kind: NetEventPostResult, ReqID: i, OK: true})
		}
		evs = c.DrainEvents()
		if len(evs) != maxPendingPostResults {
			t.Fatalf("post-result queue len = %d, want %d", len(evs), maxPendingPostResults)
		}
		if evs[0].ReqID != 11 || evs[len(evs)-1].ReqID != maxPendingPostResults+10 {
			t.Fatalf("post-result window = [%d..%d], want [11..%d]", evs[0].ReqID, evs[len(evs)-1].ReqID, maxPendingPostResults+10)
		}
	})

	t.Run("ShortStreamBackoffEscalates", func(t *testing.T) {
		var mu sync.Mutex
		var hits []time.Time
		done := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/island-stream" {
				http.NotFound(w, r)
				return
			}
			mu.Lock()
			hits = append(hits, time.Now())
			n := len(hits)
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if n == 4 {
				close(done)
			}
		}))
		defer srv.Close()

		host, port := hostPort(t, srv.URL)
		c := NewNetClient(host, port, "", nil)
		c.StartStream(true, "")
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for 4 short-lived stream attempts")
		}
		c.Stop()

		mu.Lock()
		defer mu.Unlock()
		gap1 := hits[1].Sub(hits[0])
		gap2 := hits[2].Sub(hits[1])
		gap3 := hits[3].Sub(hits[2])
		// Immediate 200+EOF must escalate (base 350ms -> 750ms -> 1150ms, ±20% jitter)
		// instead of dropping the first wait or resetting to 350ms on every attempt.
		if gap1 < 250*time.Millisecond || gap2 < 550*time.Millisecond || gap3 < 850*time.Millisecond {
			t.Fatalf("short-lived stream did not escalate backoff: gap1=%v gap2=%v gap3=%v", gap1, gap2, gap3)
		}
	})

	t.Run("JitterBoundedAndHealthyStreamResetsBackoff", func(t *testing.T) {
		const base = 1000 * time.Millisecond
		seen := make(map[time.Duration]bool)
		for i := 0; i < 32; i++ {
			d := jitterDuration(base)
			if d < 800*time.Millisecond || d > 1200*time.Millisecond {
				t.Fatalf("jitterDuration(%v) = %v, want [800ms, 1200ms]", base, d)
			}
			seen[d] = true
		}
		if len(seen) < 2 {
			t.Fatalf("jitterDuration produced only %d distinct value(s) across 32 draws", len(seen))
		}

		var mu sync.Mutex
		var hits []time.Time
		done := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/island-stream" {
				http.NotFound(w, r)
				return
			}
			mu.Lock()
			hits = append(hits, time.Now())
			n := len(hits)
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			switch n {
			case 3:
				// Hold the 3rd stream open past streamHealthyWindow so backoff resets.
				time.Sleep(80 * time.Millisecond)
			case 4:
				close(done)
			}
		}))
		defer srv.Close()

		host, port := hostPort(t, srv.URL)
		c := NewNetClient(host, port, "", nil)
		c.streamHealthyWindow = 50 * time.Millisecond
		c.StartStream(true, "")
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for healthy-reset stream attempts")
		}
		c.Stop()

		mu.Lock()
		defer mu.Unlock()
		gapAfterHealthy := hits[3].Sub(hits[2]) - 80*time.Millisecond
		if gapAfterHealthy > 500*time.Millisecond {
			t.Fatalf("backoff did not reset after healthy stream: wait=%v (want <= 500ms)", gapAfterHealthy)
		}
	})

	t.Run("IPv6Host", func(t *testing.T) {
		c := NewNetClient("::1", 8765, "", nil)
		defer c.Stop()
		if got := c.BaseURL(); got != "http://[::1]:8765" {
			t.Fatalf("BaseURL = %q, want http://[::1]:8765", got)
		}
		d := NewNetClient("", 8765, "", nil)
		defer d.Stop()
		d.PostJSONTaggedAsync(3, "/api/x", "{}", 0)
		evs := d.DrainEvents()
		if len(evs) != 1 || evs[0].Kind != NetEventPostResult || evs[0].OK || evs[0].ReqID != 3 {
			t.Fatalf("disabled client POST events = %+v", evs)
		}
	})

	t.Run("CancelStreamAndPost", func(t *testing.T) {
		var streamReqs atomic.Int32
		streamURLs := make(chan string, 16)
		postStarted := make(chan struct{}, 4)
		release := make(chan struct{})
		var tokenOK atomic.Bool
		tokenOK.Store(true)
		mux := http.NewServeMux()
		mux.HandleFunc("/api/island-stream", func(w http.ResponseWriter, r *http.Request) {
			streamReqs.Add(1)
			if r.Header.Get("X-Agy-Dart-Token") != "tok" || r.Header.Get("Accept") != "text/event-stream" {
				tokenOK.Store(false)
			}
			streamURLs <- r.URL.RequestURI()
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			conv := r.URL.Query().Get("conversationId")
			fmt.Fprintf(w, ": hello\n\nevent: snapshot\ndata: {\"ok\":true,\"conv\":%q}\n\n", conv)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		mux.HandleFunc("/api/slow", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") != "application/json; charset=utf-8" || r.Header.Get("X-Agy-Dart-Token") != "tok" {
				tokenOK.Store(false)
			}
			// net/http only watches for client disconnect once the body is consumed.
			_, _ = io.Copy(io.Discard, r.Body)
			postStarted <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()
		defer close(release)

		baseline := runtime.NumGoroutine()
		host, port := hostPort(t, srv.URL)
		w := newEventWaiter()
		c := NewNetClient(host, port, "tok", w.onNotify)
		w.client = c

		c.StartStream(true, "")
		ev, _, ok := w.waitFor(2*time.Second, isKind(NetEventSnapshot))
		if !ok || ev.Payload != `{"ok":true,"conv":""}` {
			t.Fatalf("initial snapshot = %+v ok=%v", ev, ok)
		}
		if u := <-streamURLs; u != "/api/island-stream?autoFollow=1" {
			t.Fatalf("first stream URL = %q", u)
		}

		start := time.Now()
		c.UpdateStreamTarget(false, "conv a/b")
		select {
		case u := <-streamURLs:
			if u != "/api/island-stream?autoFollow=0&conversationId=conv%20a%2Fb" {
				t.Fatalf("retargeted stream URL = %q", u)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("UpdateStreamTarget did not reconnect within 500ms")
		}
		ev, _, ok = w.waitFor(500*time.Millisecond, isKind(NetEventSnapshot))
		if !ok || ev.Payload != `{"ok":true,"conv":"conv a/b"}` {
			t.Fatalf("retargeted snapshot = %+v ok=%v", ev, ok)
		}
		t.Logf("UpdateStreamTarget reconnect + snapshot in %v", time.Since(start))

		// Same target again is a no-op: no new connection.
		c.UpdateStreamTarget(false, "conv a/b")
		select {
		case u := <-streamURLs:
			t.Fatalf("unchanged target reconnected: %q", u)
		case <-time.After(100 * time.Millisecond):
		}

		c.PostJSONTaggedAsync(9, "/api/slow", `{"x":1}`, 10000)
		select {
		case <-postStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("slow POST never reached the server")
		}

		start = time.Now()
		c.Stop()
		elapsed := time.Since(start)
		if elapsed >= 500*time.Millisecond {
			t.Fatalf("Stop took %v, want < 500ms", elapsed)
		}
		t.Logf("Stop with live SSE + blocked POST returned in %v", elapsed)
		c.Stop() // idempotent
		if evs := c.DrainEvents(); len(evs) > 0 {
			for _, e := range evs {
				if e.Kind == NetEventPostResult {
					t.Fatalf("aborted POST must not report after Stop: %+v", e)
				}
			}
		}
		c.FetchSnapshotNowAsync(false)
		c.PostJSONTaggedAsync(1, "/api/slow", "{}", 0)
		c.StartStream(true, "")
		if evs := c.DrainEvents(); len(evs) != 0 {
			t.Fatalf("calls after Stop queued events: %+v", evs)
		}
		if !tokenOK.Load() {
			t.Fatal("request headers missing token, Accept or Content-Type")
		}
		if n := streamReqs.Load(); n != 2 {
			t.Fatalf("stream connections = %d, want 2", n)
		}
		waitGoroutines(t, baseline, 2*time.Second)
	})

	t.Run("LegacyFallbackAndFetchSnapshot", func(t *testing.T) {
		var stateStatus atomic.Int32
		stateStatus.Store(http.StatusOK)
		var stateReqs atomic.Int32
		var lastStateURI atomic.Value
		mux := http.NewServeMux()
		mux.HandleFunc("/api/island-stream", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "nope", http.StatusNotFound)
		})
		mux.HandleFunc("/api/island-state", func(w http.ResponseWriter, r *http.Request) {
			stateReqs.Add(1)
			lastStateURI.Store(r.URL.RequestURI())
			st := int(stateStatus.Load())
			if st != http.StatusOK {
				http.Error(w, "x", st)
				return
			}
			fmt.Fprint(w, `{"ok":true,"legacy":true}`)
		})
		mux.HandleFunc("/api/echo", func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			fmt.Fprintf(w, `{"ok":true,"echo":%s}`, b)
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()

		baseline := runtime.NumGoroutine()
		host, port := hostPort(t, srv.URL)
		w := newEventWaiter()
		c := NewNetClient(host, port, "", w.onNotify)
		w.client = c

		c.StartStream(false, "conv-1")
		ev, seen, ok := w.waitFor(2*time.Second, isKind(NetEventSnapshot))
		if !ok || ev.Payload != `{"ok":true,"legacy":true}` {
			t.Fatalf("legacy poll snapshot = %+v ok=%v seen=%+v", ev, ok, seen)
		}
		if u, _ := lastStateURI.Load().(string); u != "/api/island-state?autoFollow=0&conversationId=conv-1" {
			t.Fatalf("legacy poll URI = %q", u)
		}
		// The next poll (1.5 s later) returns the same payload: deduplicated.
		before := stateReqs.Load()
		deadline := time.Now().Add(3 * time.Second)
		for stateReqs.Load() == before && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if stateReqs.Load() == before {
			t.Fatal("legacy fallback did not poll again")
		}
		time.Sleep(50 * time.Millisecond)
		for _, e := range c.DrainEvents() {
			if e.Kind == NetEventSnapshot {
				t.Fatalf("duplicate legacy snapshot dispatched: %+v", e)
			}
		}

		// A target change interrupts the 1.5 s poll wait immediately.
		before = stateReqs.Load()
		start := time.Now()
		c.UpdateStreamTarget(true, "")
		for stateReqs.Load() == before && time.Since(start) < time.Second {
			time.Sleep(5 * time.Millisecond)
		}
		if waited := time.Since(start); waited >= 500*time.Millisecond {
			t.Fatalf("legacy poll after retarget took %v, want < 500ms", waited)
		}

		// FetchSnapshotNowAsync: forced fetch always dispatches, deduped does not.
		w.waitFor(300*time.Millisecond, func(NetEvent) bool { return false })
		c.FetchSnapshotNowAsync(false)
		if ev, _, ok := w.waitFor(2*time.Second, isKind(NetEventSnapshot)); !ok || !ev.OK {
			t.Fatalf("forced fetch snapshot = %+v ok=%v", ev, ok)
		}
		c.FetchSnapshotNowAsync(true)
		if ev, _, ok := w.waitFor(300*time.Millisecond, isKind(NetEventSnapshot)); ok {
			t.Fatalf("deduped fetch dispatched duplicate %+v", ev)
		}

		stateStatus.Store(http.StatusMethodNotAllowed)
		c.FetchSnapshotNowAsync(false)
		if _, seen, ok := w.waitFor(2*time.Second, isKind(NetEventLegacyFallback)); !ok {
			t.Fatalf("405 did not yield LegacyFallback: %+v", seen)
		}
		stateStatus.Store(http.StatusInternalServerError)
		c.FetchSnapshotNowAsync(false)
		if _, seen, ok := w.waitFor(2*time.Second, isKind(NetEventError)); !ok {
			t.Fatalf("500 did not yield Error: %+v", seen)
		}

		c.PostJSONTaggedAsync(5, "/api/echo", "", 0)
		ev, _, ok = w.waitFor(2*time.Second, isKind(NetEventPostResult))
		if !ok || ev.ReqID != 5 || !ev.OK || ev.Payload != `{"ok":true,"echo":{}}` {
			t.Fatalf("POST result = %+v ok=%v", ev, ok)
		}
		c.PostJSONTaggedAsync(6, "/api/missing", "{}", 0)
		ev, _, ok = w.waitFor(2*time.Second, isKind(NetEventPostResult))
		if !ok || ev.ReqID != 6 || ev.OK || ev.Payload != "" {
			t.Fatalf("failed POST result = %+v ok=%v", ev, ok)
		}

		start = time.Now()
		c.Stop()
		if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
			t.Fatalf("Stop during legacy polling took %v", elapsed)
		}
		waitGoroutines(t, baseline, 2*time.Second)
	})
}

var listenLineRE = regexp.MustCompile(`\[agy-dart dashboard\] standalone server listening at http://127\.0\.0\.1:(\d+)`)
var tokenMetaRE = regexp.MustCompile(`<meta name="agy-dart-token" content="([^"]+)">`)

func liveSidecarEnv(tmp string) []string {
	skip := map[string]bool{
		"HOME": true, "USERPROFILE": true, "HOMEDRIVE": true, "HOMEPATH": true,
		"AGY_DART_DB_PATH": true, "AGY_DART_CONFIG_PATH": true, "AGY_DART_SANDBOX_TMP": true,
		"AGY_DART_DASHBOARD_PORT": true, "PORT": true, "SIDECAR_FORCE_HTTP": true,
		"ANTIGRAVITY_LS_ADDRESS": true, "ANTIGRAVITY_CSRF_TOKEN": true,
		"ANTIGRAVITY_SIDECAR_WEB_PORT": true, "ANTIGRAVITY_SIDECAR_UI_TOKEN": true,
		"ANTIGRAVITY_CONVERSATION_ID": true, "ANTIGRAVITY_ROOT_CONVERSATION_ID": true,
		"ANTIGRAVITY_PARENT_CONVERSATION_ID": true,
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || skip[strings.ToUpper(k)] {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"HOME="+tmp,
		"USERPROFILE="+tmp,
		"AGY_DART_DB_PATH="+filepath.Join(tmp, "context.db"),
		"AGY_DART_CONFIG_PATH="+filepath.Join(tmp, "config.json"),
		"AGY_DART_DISABLE_LIVENESS_GUARD=1",
		"AGY_DART_DISABLE_POPOUT_SPAWN=1",
		"PORT=0",
	)
}

func TestNetClientLiveSidecarStream(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real agy-dart sidecar")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go tool not on PATH: %v", err)
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "agy-dart")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command(goTool, "build", "-o", bin, "./cmd/agy-dart")
	build.Dir = repoRoot
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/agy-dart: %v\n%s", err, out)
	}

	tmp := t.TempDir()
	// The sidecar has no --port flag; PORT=0 selects an ephemeral port.
	cmd := exec.Command(bin, "sidecar")
	cmd.Dir = tmp
	cmd.Env = liveSidecarEnv(tmp)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	var stderrMu sync.Mutex
	cmd.Stderr = writerFunc(func(p []byte) (int, error) {
		stderrMu.Lock()
		defer stderrMu.Unlock()
		return stderr.Write(p)
	})
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sidecar: %v", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		select {
		case err := <-exited:
			t.Logf("sidecar exited: %v", err)
		case <-time.After(10 * time.Second):
			t.Errorf("sidecar pid %d did not exit after Kill", cmd.Process.Pid)
		}
	})

	portCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		found := false
		for sc.Scan() {
			if !found {
				if m := listenLineRE.FindStringSubmatch(sc.Text()); m != nil {
					found = true
					portCh <- m[1]
				}
			}
		}
		if !found {
			close(portCh)
		}
	}()
	var portStr string
	select {
	case portStr = <-portCh:
	case <-time.After(20 * time.Second):
		stderrMu.Lock()
		defer stderrMu.Unlock()
		t.Fatalf("timed out waiting for listen line (stderr=%q)", stderr.String())
	}
	if portStr == "" {
		stderrMu.Lock()
		defer stderrMu.Unlock()
		t.Fatalf("sidecar exited without listen line (stderr=%q)", stderr.String())
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		t.Fatalf("bad port %q", portStr)
	}
	base := "http://127.0.0.1:" + portStr

	pageClient := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := pageClient.Get(base + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	pageClient.CloseIdleConnections()
	m := tokenMetaRE.FindSubmatch(page)
	if resp.StatusCode != http.StatusOK || m == nil {
		t.Fatalf("GET / status %d, token meta missing", resp.StatusCode)
	}
	token := string(m[1])
	t.Logf("sidecar listening on port %d, token meta found (%d chars)", port, len(token))

	time.Sleep(100 * time.Millisecond) // let page-fetch connection goroutines settle
	baseline := runtime.NumGoroutine()

	w := newEventWaiter()
	c := NewNetClient("127.0.0.1", uint16(port), token, w.onNotify)
	w.client = c
	stopped := false
	defer func() {
		if !stopped {
			c.Stop()
		}
	}()

	type snapshot struct {
		OK                   bool   `json:"ok"`
		AutoFollow           bool   `json:"autoFollow"`
		ActiveConversationID string `json:"activeConversationId"`
	}

	// 1. Initial snapshot within 500 ms.
	start := time.Now()
	c.StartStream(true, "")
	ev, seen, ok := w.waitFor(500*time.Millisecond, isKind(NetEventSnapshot))
	if !ok {
		t.Fatalf("no initial snapshot within 500ms; events=%+v", seen)
	}
	t.Logf("step 1: initial snapshot after %v (%d bytes)", time.Since(start), len(ev.Payload))
	var snap snapshot
	if err := json.Unmarshal([]byte(ev.Payload), &snap); err != nil || !snap.OK || !strings.Contains(ev.Payload, `"ok":true`) {
		t.Fatalf("initial snapshot not ok: err=%v payload=%.300s", err, ev.Payload)
	}

	// 2. The sidecar re-sends the unchanged snapshot every 1 s; dedupe drops it.
	_, seen, _ = w.waitFor(1300*time.Millisecond, func(NetEvent) bool { return false })
	for _, e := range seen {
		if e.Kind == NetEventSnapshot || e.Kind == NetEventError {
			t.Fatalf("step 2: unexpected %v event after poll tick: %.300s", e.Kind, e.Payload)
		}
	}
	t.Logf("step 2: no duplicate snapshot across 1.3s of sidecar poll ticks (%d events)", len(seen))

	// 3. Retarget: new snapshot for the locked conversation within 500 ms.
	start = time.Now()
	c.UpdateStreamTarget(false, "conv-live-target-1")
	ev, seen, ok = w.waitFor(500*time.Millisecond, func(e NetEvent) bool {
		if e.Kind != NetEventSnapshot {
			return false
		}
		var s snapshot
		return json.Unmarshal([]byte(e.Payload), &s) == nil && s.ActiveConversationID == "conv-live-target-1"
	})
	if !ok {
		t.Fatalf("step 3: no retargeted snapshot within 500ms; events=%+v", seen)
	}
	t.Logf("step 3: retargeted snapshot after %v: %.200s", time.Since(start), ev.Payload)

	st := NewIslandState()
	st.AutoFollow = false
	st.LockedConvID = "conv-live-target-1"
	oc := st.ApplySnapshotJSON(ev.Payload, NowUTCMs())
	if !oc.Applied || st.ResolveTargetConvID() != "conv-live-target-1" {
		t.Fatalf("step 3: ApplySnapshotJSON on live sidecar frame failed: oc=%+v target=%q", oc, st.ResolveTargetConvID())
	}

	// 4. Tagged POST to /api/handoff wired through CopyActionController.
	ctrl := NewCopyActionController()
	var copiedText string
	writeClip := func(text string) bool {
		copiedText = text
		return true
	}
	trig := ctrl.Trigger(FlashButtonCopyBrief, st, true, writeClip)
	if !trig.StartRequest || trig.Request.Route != "/api/handoff" {
		t.Fatalf("step 4: CopyActionController.Trigger = %+v", trig)
	}
	reqBody, err := json.Marshal(trig.Request.Payload)
	if err != nil {
		t.Fatalf("step 4: marshal copy payload: %v", err)
	}
	start = time.Now()
	c.PostJSONTaggedAsync(42, trig.Request.Route, string(reqBody), 5000)
	ev, seen, ok = w.waitFor(6*time.Second, isKind(NetEventPostResult))
	if !ok {
		t.Fatalf("step 4: no PostResult; events=%+v", seen)
	}
	if ev.ReqID != 42 || !ev.OK || !strings.Contains(ev.Payload, `"ok":true`) {
		t.Fatalf("step 4: PostResult = {ReqID:%d OK:%v Payload:%.300s}", ev.ReqID, ev.OK, ev.Payload)
	}
	var handoffResp map[string]any
	if err := json.Unmarshal([]byte(ev.Payload), &handoffResp); err != nil {
		t.Fatalf("step 4: unmarshal live handoff response: %v", err)
	}
	copyDone := ctrl.OnHTTPResponse(trig.Request.OpSeq, handoffResp, st, writeClip)
	if ctrl.IsPending() || !copyDone.HasFlash {
		t.Fatalf("step 4: CopyActionController.OnHTTPResponse did not settle: pending=%v eff=%+v", ctrl.IsPending(), copyDone)
	}
	if md, _ := handoffResp["markdown"].(string); strings.TrimSpace(md) != "" && copiedText != md {
		t.Fatalf("step 4: clipboard text mismatch: got %d bytes, want %d bytes", len(copiedText), len(md))
	}
	t.Logf("step 4: handoff PostResult reqID=%d ok=%v after %v (%d bytes, copied=%d bytes)", ev.ReqID, ev.OK, time.Since(start), len(ev.Payload), len(copiedText))

	// 5. Stop returns promptly and every client goroutine exits.
	start = time.Now()
	c.Stop()
	stopped = true
	elapsed := time.Since(start)
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("step 5: Stop took %v", elapsed)
	}
	n := waitGoroutines(t, baseline, 3*time.Second)
	t.Logf("step 5: Stop in %v; goroutines %d (baseline %d)", elapsed, n, baseline)
}

func TestNetClientConcurrentStress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/island-stream":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			cid := r.URL.Query().Get("conversationId")
			fmt.Fprintf(w, "data: {\"ok\":true,\"activeConversationId\":%q}\n\n", cid)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			<-r.Context().Done()
		case "/api/island-state":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"activeConversationId":"state-1"}`)
		case "/api/handoff":
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	time.Sleep(50 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	host, port := hostPort(t, srv.URL)
	var notified atomic.Int64
	notifyCh := make(chan struct{}, 1)
	c := NewNetClient(host, port, "stress-tok", func() {
		if notified.Add(1) == 1 {
			select {
			case notifyCh <- struct{}{}:
			default:
			}
		}
	})
	c.StartStream(true, "")

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				c.UpdateStreamTarget(i%2 == 0, fmt.Sprintf("conv-%d-%d", id, i))
				c.FetchSnapshotNowAsync(i%3 == 0)
				c.PostJSONTaggedAsync(id*100+i+1, "/api/handoff", `{"mode":"full"}`, 2000)
				_ = c.DrainEvents()
				time.Sleep(2 * time.Millisecond)
			}
		}(g)
	}
	wg.Wait()

	// Wait briefly for at least one async notification from in-flight traffic
	// before concurrent Stop() drops pending events under CI/-race contention.
	// Existing 2s Stop() and 3s goroutine-exit wall-clock bounds remain intact.
	if notified.Load() == 0 {
		t1 := time.NewTimer(50 * time.Millisecond)
		select {
		case <-notifyCh:
			t1.Stop()
		case <-t1.C:
			c.FetchSnapshotNowAsync(true)
			t2 := time.NewTimer(2 * time.Second)
			select {
			case <-notifyCh:
			case <-t2.C:
			}
			t2.Stop()
		}
	}

	var stopWg sync.WaitGroup
	start := time.Now()
	for i := 0; i < 2; i++ {
		stopWg.Add(1)
		go func() {
			defer stopWg.Done()
			c.Stop()
		}()
	}
	stopWg.Wait()
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatalf("concurrent Stop took %v", elapsed)
	}
	if notified.Load() == 0 {
		t.Error("expected at least one notification during stress run")
	}
	waitGoroutines(t, baseline+2, 3*time.Second)
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestSseParserCountsDroppedOversizedEvents(t *testing.T) {
	p := SseParser{MaxLineBytes: 64, MaxEventBytes: 128}
	oversizedLine := "data: " + strings.Repeat("x", 128) + "\n\n"
	valid := "data: {\"ok\":true}\n\n"

	got := p.FeedBytes([]byte(oversizedLine + valid))
	if p.DroppedEvents() != 1 || p.TruncatedEvents() != 0 {
		t.Fatalf("expected DroppedEvents() == 1 and TruncatedEvents() == 0 after oversized line, got dropped=%d truncated=%d", p.DroppedEvents(), p.TruncatedEvents())
	}
	if len(got) != 1 || got[0] != `{"ok":true}` {
		t.Fatalf("expected valid event after drop, got %v", got)
	}

	// Event cap overflow across multiple valid-length lines emits the truncated
	// prefix, increments TruncatedEvents (not DroppedEvents) once, and still
	// delivers the subsequent valid event intact.
	multiLine := "data: " + strings.Repeat("a", 50) + "\ndata: " + strings.Repeat("b", 50) + "\ndata: " + strings.Repeat("c", 50) + "\n\n"
	got2 := p.FeedBytes([]byte(multiLine + valid))
	if p.DroppedEvents() != 1 || p.TruncatedEvents() != 1 {
		t.Fatalf("expected DroppedEvents() == 1 and TruncatedEvents() == 1 after event overflow, got dropped=%d truncated=%d", p.DroppedEvents(), p.TruncatedEvents())
	}
	if len(got2) == 0 || got2[len(got2)-1] != `{"ok":true}` {
		t.Fatalf("expected trailing valid event after event overflow, got %v", got2)
	}

	t.Run("truncated_then_oversized_line", func(t *testing.T) {
		lines := []string{
			"data: " + strings.Repeat("a", 50) + "\n",
			"data: " + strings.Repeat("b", 50) + "\n",
			"data: " + strings.Repeat("c", 50) + "\n",
			"data: " + strings.Repeat("x", 128) + "\n",
			"\n",
			"data: {\"after\":true}\n\n",
		}
		// Single-chunk feed.
		var p1 SseParser
		p1.MaxLineBytes = 64
		p1.MaxEventBytes = 128
		got := p1.FeedBytes([]byte(strings.Join(lines, "")))
		if len(got) != 1 || got[0] != `{"after":true}` {
			t.Fatalf("single-chunk got=%v, want [{\"after\":true}]", got)
		}
		if p1.DroppedEvents() != 1 || p1.TruncatedEvents() != 0 {
			t.Fatalf("single-chunk dropped=%d truncated=%d, want dropped=1 truncated=0", p1.DroppedEvents(), p1.TruncatedEvents())
		}

		// Line-by-line / cross-chunk feed: counters stay 0 until event end so
		// TruncatedEvents never increments then decrements across chunks.
		var p2 SseParser
		p2.MaxLineBytes = 64
		p2.MaxEventBytes = 128
		var gotChunked []string
		for i, line := range lines {
			gotChunked = append(gotChunked, p2.FeedBytes([]byte(line))...)
			if i < 4 && (p2.DroppedEvents() != 0 || p2.TruncatedEvents() != 0) {
				t.Fatalf("line %d: counters changed before event terminator: dropped=%d truncated=%d", i, p2.DroppedEvents(), p2.TruncatedEvents())
			}
		}
		if len(gotChunked) != 1 || gotChunked[0] != `{"after":true}` {
			t.Fatalf("chunked got=%v, want [{\"after\":true}]", gotChunked)
		}
		if p2.DroppedEvents() != 1 || p2.TruncatedEvents() != 0 {
			t.Fatalf("chunked dropped=%d truncated=%d, want dropped=1 truncated=0", p2.DroppedEvents(), p2.TruncatedEvents())
		}
	})

	t.Run("truncated_then_part_exceeds_line_cap", func(t *testing.T) {
		var p3 SseParser
		p3.MaxLineBytes = 64
		p3.MaxEventBytes = 128
		// No space after "data:" keeps raw length (5+65=70) <= rawLineCap (64+6+1=71)
		// so lineOverflow is false and the len(part) > p.lineCap() branch triggers.
		stream := "data: " + strings.Repeat("a", 50) + "\n" +
			"data: " + strings.Repeat("b", 50) + "\n" +
			"data: " + strings.Repeat("c", 50) + "\n" +
			"data:" + strings.Repeat("d", 65) + "\n" +
			"\n" +
			"data: {\"after\":true}\n\n"
		got := p3.FeedBytes([]byte(stream))
		if len(got) != 1 || got[0] != `{"after":true}` {
			t.Fatalf("got=%v, want [{\"after\":true}]", got)
		}
		if p3.DroppedEvents() != 1 || p3.TruncatedEvents() != 0 {
			t.Fatalf("dropped=%d truncated=%d, want dropped=1 truncated=0", p3.DroppedEvents(), p3.TruncatedEvents())
		}
	})
}

func TestNetClientLogsSSEAnomalyRateLimited(t *testing.T) {
	origPath := GetCrashLogPath()
	t.Cleanup(func() {
		defaultCrashLog.mu.Lock()
		defaultCrashLog.path = origPath
		defaultCrashLog.mu.Unlock()
	})
	logPath := filepath.Join(t.TempDir(), "crash.log")
	ConfigureCrashLog(logPath)

	oversized := "data: " + strings.Repeat("x", MaxSSELineBytes+16) + "\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/island-stream" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, oversized)
		_, _ = io.WriteString(w, oversized)
		_, _ = io.WriteString(w, "data: {\"ok\":true}\n\n")
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	host, port := hostPort(t, srv.URL)
	w := newEventWaiter()
	c := NewNetClient(host, port, "", w.onNotify)
	w.client = c
	defer c.Stop()

	c.StartStream(true, "")
	if _, _, ok := w.waitFor(2*time.Second, isKind(NetEventSnapshot)); !ok {
		t.Fatal("timed out waiting for valid snapshot after oversized SSE events")
	}
	if got := c.DroppedEvents(); got != 2 {
		t.Fatalf("DroppedEvents() = %d, want 2", got)
	}

	// Trigger additional anomalies immediately; must remain rate-limited.
	c.truncatedEvents.Add(1)
	c.logSSEAnomaly(false)
	c.droppedEvents.Add(1)
	c.logSSEAnomaly(false)
	c.droppedEvents.Add(1)
	c.logSSEAnomaly(false)

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("expected crash log to be written at %s: %v", logPath, err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly 1 rate-limited crash log line, got %d:\n%s", len(lines), string(raw))
	}
	var firstDrops int64
	switch {
	case strings.Contains(lines[0], "dropped=1 truncated=0 (+dropped=1 +truncated=0)"):
		firstDrops = 1
	case strings.Contains(lines[0], "dropped=2 truncated=0 (+dropped=2 +truncated=0)"):
		firstDrops = 2
	default:
		t.Fatalf("unexpected crash log line: %q", lines[0])
	}
	if !strings.Contains(lines[0], "[NetClient.SSE]") {
		t.Fatalf("unexpected crash log line: %q", lines[0])
	}

	// Backdate sseLogAt past the 30s window; next anomaly should log cumulative suppressed deltas.
	c.sseLogMu.Lock()
	c.sseLogAt = time.Now().Add(-sseAnomalyLogInterval - time.Second)
	c.sseLogMu.Unlock()
	c.logSSEAnomaly(false)
	raw2, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read crash log after window elapsed: %v", err)
	}
	lines2 := strings.Split(strings.TrimSpace(string(raw2)), "\n")
	if len(lines2) != 2 {
		t.Fatalf("expected 2 crash log lines after rate-limit window elapsed, got %d:\n%s", len(lines2), string(raw2))
	}
	wantSecond := fmt.Sprintf("dropped=4 truncated=1 (+dropped=%d +truncated=1)", 4-firstDrops)
	if !strings.Contains(lines2[1], wantSecond) {
		t.Fatalf("second log line = %q, want substring %q", lines2[1], wantSecond)
	}
}

func TestSseParserFlushSettlesMidEventAnomalies(t *testing.T) {
	t.Run("truncated_then_oversized_mid_event", func(t *testing.T) {
		p := SseParser{MaxLineBytes: 64, MaxEventBytes: 128}
		got := p.FeedBytes([]byte(
			"data: " + strings.Repeat("a", 50) + "\n" +
				"data: " + strings.Repeat("b", 50) + "\n" +
				"data: " + strings.Repeat("c", 50) + "\n" +
				"data: " + strings.Repeat("x", 128) + "\n",
		))
		if len(got) != 0 {
			t.Fatalf("expected no emitted payload before terminator, got %v", got)
		}
		if p.DroppedEvents() != 0 || p.TruncatedEvents() != 0 {
			t.Fatalf("expected zero counters before Flush, got dropped=%d truncated=%d", p.DroppedEvents(), p.TruncatedEvents())
		}
		p.Flush()
		if p.DroppedEvents() != 1 || p.TruncatedEvents() != 0 {
			t.Fatalf("expected dropped=1 truncated=0 after Flush, got dropped=%d truncated=%d", p.DroppedEvents(), p.TruncatedEvents())
		}
		p.Flush()
		if p.DroppedEvents() != 1 || p.TruncatedEvents() != 0 {
			t.Fatalf("expected idempotent Flush, got dropped=%d truncated=%d", p.DroppedEvents(), p.TruncatedEvents())
		}
	})

	t.Run("truncated_only_mid_event", func(t *testing.T) {
		p := SseParser{MaxLineBytes: 64, MaxEventBytes: 128}
		got := p.FeedBytes([]byte(
			"data: " + strings.Repeat("a", 50) + "\n" +
				"data: " + strings.Repeat("b", 50) + "\n" +
				"data: " + strings.Repeat("c", 50) + "\n",
		))
		if len(got) != 0 {
			t.Fatalf("expected no emitted payload before terminator, got %v", got)
		}
		p.Flush()
		if p.DroppedEvents() != 0 || p.TruncatedEvents() != 1 {
			t.Fatalf("expected dropped=0 truncated=1 after Flush, got dropped=%d truncated=%d", p.DroppedEvents(), p.TruncatedEvents())
		}
		p.Flush()
		if p.DroppedEvents() != 0 || p.TruncatedEvents() != 1 {
			t.Fatalf("expected idempotent Flush, got dropped=%d truncated=%d", p.DroppedEvents(), p.TruncatedEvents())
		}
	})

	t.Run("incomplete_valid_event_not_dispatched", func(t *testing.T) {
		p := SseParser{MaxLineBytes: 64, MaxEventBytes: 128}
		got := p.FeedBytes([]byte(`data: {"partial":true}` + "\n"))
		if len(got) != 0 {
			t.Fatalf("expected no emitted payload for unterminated event, got %v", got)
		}
		p.Flush()
		if p.DroppedEvents() != 0 || p.TruncatedEvents() != 0 {
			t.Fatalf("expected zero anomaly counters for normal partial event, got dropped=%d truncated=%d", p.DroppedEvents(), p.TruncatedEvents())
		}
	})
}

func TestNetClientFlushesSSEAnomalyOnEOF(t *testing.T) {
	origPath := GetCrashLogPath()
	t.Cleanup(func() {
		defaultCrashLog.mu.Lock()
		defaultCrashLog.path = origPath
		defaultCrashLog.mu.Unlock()
	})
	logPath := filepath.Join(t.TempDir(), "crash.log")
	ConfigureCrashLog(logPath)

	oversizedTerminated := "data: " + strings.Repeat("x", MaxSSELineBytes+16) + "\n\n"
	oversizedUnterminated := "data: " + strings.Repeat("y", MaxSSELineBytes+16) + "\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/island-stream" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, oversizedTerminated)
		_, _ = io.WriteString(w, oversizedUnterminated)
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
	}))
	defer srv.Close()

	host, port := hostPort(t, srv.URL)
	c := NewNetClient(host, port, "", nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	_, connected, hadError, _ := c.runStream(ctx, cancel, c.streamGen.Load(), "/api/island-stream?autoFollow=1")
	if !connected || hadError {
		t.Fatalf("runStream connected=%v hadError=%v, want connected=true hadError=false", connected, hadError)
	}
	if got := c.DroppedEvents(); got != 2 {
		t.Fatalf("DroppedEvents() = %d, want 2 (1 terminated + 1 flushed at EOF)", got)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("expected crash log to be written at %s: %v", logPath, err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 crash log lines (initial + EOF flush), got %d:\n%s", len(lines), string(raw))
	}
	if !strings.Contains(lines[0], "dropped=1 truncated=0 (+dropped=1 +truncated=0)") {
		t.Fatalf("first log line = %q, want initial +1 drop", lines[0])
	}
	if !strings.Contains(lines[1], "dropped=2 truncated=0 (+dropped=1 +truncated=0)") {
		t.Fatalf("second log line = %q, want flushed +1 drop", lines[1])
	}
}

func TestNetClientFlushesSuppressedSSEAnomalyOnPing(t *testing.T) {
	origPath := GetCrashLogPath()
	t.Cleanup(func() {
		defaultCrashLog.mu.Lock()
		defaultCrashLog.path = origPath
		defaultCrashLog.mu.Unlock()
	})
	logPath := filepath.Join(t.TempDir(), "crash.log")
	ConfigureCrashLog(logPath)

	oversized := "data: " + strings.Repeat("x", MaxSSELineBytes+16) + "\n\n"
	sendPing := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/island-stream" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, oversized)
		_, _ = io.WriteString(w, oversized)
		if fl != nil {
			fl.Flush()
		}
		select {
		case <-sendPing:
			_, _ = io.WriteString(w, ": ping\n\n")
			if fl != nil {
				fl.Flush()
			}
		case <-r.Context().Done():
			return
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	host, port := hostPort(t, srv.URL)
	c := NewNetClient(host, port, "", nil)
	defer c.Stop()
	c.StartStream(true, "")

	deadline := time.Now().Add(2 * time.Second)
	for c.DroppedEvents() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := c.DroppedEvents(); got != 2 {
		t.Fatalf("DroppedEvents() = %d, want 2", got)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read initial crash log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 initial crash log line during cooldown, got %d:\n%s", len(lines), string(raw))
	}

	c.sseLogMu.Lock()
	c.sseLogAt = time.Now().Add(-sseAnomalyLogInterval - time.Second)
	c.sseLogMu.Unlock()
	close(sendPing)

	var lines2 []string
	flushDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(flushDeadline) {
		if raw2, rErr := os.ReadFile(logPath); rErr == nil {
			lines2 = strings.Split(strings.TrimSpace(string(raw2)), "\n")
			if len(lines2) >= 2 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(lines2) != 2 {
		t.Fatalf("expected suppressed SSE anomaly to flush on keepalive ping while stream stays open, got %d line(s): %v", len(lines2), lines2)
	}
	if !strings.Contains(lines2[1], "dropped=2 truncated=0 (+dropped=1 +truncated=0)") {
		t.Fatalf("second log line = %q, want flushed +1 drop", lines2[1])
	}
}

func TestFetchSnapshotNowAsyncDropsStaleRetargetedSnapshot(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	defer closeRelease()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/island-stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			<-r.Context().Done()
			return
		}
		if r.URL.Path == "/api/island-state" && r.URL.Query().Get("conversationId") == "conv-old" {
			close(started)
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-release:
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"ok":true,"activeConversationId":"conv-old","activeConversationTitle":"Stale"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"ok":true,"activeConversationId":"conv-new","activeConversationTitle":"Fresh"}`)
	}))
	defer srv.Close()

	host, port := hostPort(t, srv.URL)
	c := NewNetClient(host, port, "tok", nil)
	defer c.Stop()
	c.StartStream(false, "conv-old")
	c.FetchSnapshotNowAsync(false)

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("stale snapshot request did not start")
	}

	c.UpdateStreamTarget(false, "conv-new")

	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected UpdateStreamTarget to cancel in-flight stale snapshot request")
	}
	closeRelease()
	c.Stop()

	for _, ev := range c.DrainEvents() {
		if ev.Kind == NetEventSnapshot && strings.Contains(ev.Payload, `"conv-old"`) {
			t.Fatalf("stale snapshot leaked after retarget: %+v", ev)
		}
	}
}
