package islandwin

import (
	"bytes"
	"context"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Size caps shared by the snapshot fetcher and the SSE parser.
const (
	// MaxResponseBytes caps a buffered HTTP response body and the total size of
	// one multi-line SSE event (including the "\n" separators between data lines).
	MaxResponseBytes = 2 * 1024 * 1024
	// MaxSSELineBytes caps one SSE "data:" payload at 1 MiB (matching
	// ApplySnapshotJSON's 1 MiB snapshot cap so single-line sidecar snapshots
	// are never truncated); the raw line buffer allows the "data: " prefix and
	// optional trailing "\r". Oversized data lines drop the entire event.
	MaxSSELineBytes = 1024 * 1024
)

const (
	streamBackoffStart    = 350 * time.Millisecond
	streamBackoffStep     = 400 * time.Millisecond
	streamBackoffMax      = 5000 * time.Millisecond
	streamHealthyDuration = 5 * time.Second
	legacyPollInterval    = 1500 * time.Millisecond
	snapshotFetchTimeout  = 2500 * time.Millisecond
	defaultPostTimeout    = 2500 * time.Millisecond
	minPostTimeoutMs      = 500
	streamConnectTimeout  = 5 * time.Second
	streamIdleTimeout     = 35 * time.Second
	streamReadChunkBytes  = 4096
	maxPendingPostResults = 64
	sseAnomalyLogInterval = 30 * time.Second
)

// URLEncodeComponent percent-encodes every byte outside the RFC 3986
// unreserved set (A-Z a-z 0-9 - _ . ~) as uppercase %XX.
func URLEncodeComponent(raw string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(raw) + 16)
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0x0F])
	}
	return b.String()
}

// SseParser turns a text/event-stream byte stream into the joined data payload
// of each event. Only "data:" lines contribute; comments, "event:", "id:" and
// "retry:" lines are ignored. A zero MaxLineBytes or MaxEventBytes uses
// MaxSSELineBytes or MaxResponseBytes.
type SseParser struct {
	MaxLineBytes  int
	MaxEventBytes int

	lineBuf         []byte
	dataBuf         []byte
	hasData         bool
	overflow        bool
	lineOverflow    bool
	eventDropped    bool
	droppedEvents   int64
	truncatedEvents int64
}

// DroppedEvents returns the cumulative count of SSE events completely dropped due to oversized data lines.
func (p *SseParser) DroppedEvents() int64 {
	return p.droppedEvents
}

// TruncatedEvents returns the cumulative count of multi-line SSE events truncated at MaxEventBytes.
func (p *SseParser) TruncatedEvents() int64 {
	return p.truncatedEvents
}

func (p *SseParser) lineCap() int {
	if p.MaxLineBytes > 0 {
		return p.MaxLineBytes
	}
	return MaxSSELineBytes
}

func (p *SseParser) eventCap() int {
	if p.MaxEventBytes > 0 {
		return p.MaxEventBytes
	}
	return MaxResponseBytes
}

// Reset drops any partial line and partial event.
func (p *SseParser) Reset() {
	p.lineBuf = p.lineBuf[:0]
	p.dataBuf = nil
	p.hasData = false
	p.overflow = false
	p.lineOverflow = false
	p.eventDropped = false
}

// Flush settles any pending anomaly counters from an unterminated event at
// stream EOF/close without dispatching the partial payload, then resets parser
// buffers. Safe to call repeatedly.
func (p *SseParser) Flush() {
	if p.eventDropped {
		p.droppedEvents++
	} else if p.overflow {
		p.truncatedEvents++
	}
	p.Reset()
}

// FeedBytes consumes chunk and returns the events completed by it.
func (p *SseParser) FeedBytes(chunk []byte) []string {
	var out []string
	rawLineCap := p.lineCap() + len("data: ") + 1
	for len(chunk) > 0 {
		nl := bytes.IndexByte(chunk, '\n')
		seg := chunk
		if nl >= 0 {
			seg = chunk[:nl]
		}
		room := rawLineCap - len(p.lineBuf)
		if room <= 0 {
			if len(seg) > 0 {
				p.lineOverflow = true
			}
		} else if len(seg) > room {
			p.lineBuf = append(p.lineBuf, seg[:room]...)
			p.lineOverflow = true
		} else {
			p.lineBuf = append(p.lineBuf, seg...)
		}
		if nl < 0 {
			break
		}
		lineOverflow := p.lineOverflow
		p.lineOverflow = false
		out = p.processLine(p.lineBuf, lineOverflow, out)
		p.lineBuf = p.lineBuf[:0]
		chunk = chunk[nl+1:]
	}
	return out
}

func (p *SseParser) markEventDropped() {
	p.hasData = true
	p.overflow = true
	p.eventDropped = true
	p.dataBuf = nil
}

func (p *SseParser) processLine(line []byte, lineOverflow bool, out []string) []string {
	if !lineOverflow {
		if n := len(line); n > 0 && line[n-1] == '\r' {
			line = line[:n-1]
		}
	}
	if len(line) == 0 {
		if p.eventDropped {
			p.droppedEvents++
		} else if p.overflow {
			p.truncatedEvents++
		}
		if p.hasData && !p.eventDropped {
			out = append(out, string(p.dataBuf))
		}
		p.dataBuf = nil
		p.hasData = false
		p.overflow = false
		p.eventDropped = false
		return out
	}
	if !bytes.HasPrefix(line, []byte("data:")) {
		return out
	}
	if lineOverflow {
		p.markEventDropped()
		return out
	}
	part := line[len("data:"):]
	if len(part) > 0 && part[0] == ' ' {
		part = part[1:]
	}
	if len(part) > p.lineCap() {
		p.markEventDropped()
		return out
	}
	sep := 0
	if p.hasData {
		sep = 1
	}
	p.hasData = true
	if p.overflow {
		return out
	}
	if len(p.dataBuf)+sep+len(part) > p.eventCap() {
		// Keep data lines contiguous: once one line does not fit, drop the rest
		// of this event instead of appending later, shorter lines out of order.
		p.overflow = true
		return out
	}
	if sep == 1 {
		p.dataBuf = append(p.dataBuf, '\n')
	}
	p.dataBuf = append(p.dataBuf, part...)
	return out
}

// SnapshotDeduplicator suppresses a snapshot payload identical to the last
// one dispatched.
type SnapshotDeduplicator struct {
	mu       sync.Mutex
	hasLast  bool
	lastJSON string
}

// ShouldDispatch reports whether rawJSON should be delivered and records it as
// the last payload. Empty payloads are never delivered; force skips the
// equality check.
func (d *SnapshotDeduplicator) ShouldDispatch(rawJSON string, force bool) bool {
	if rawJSON == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !force && d.hasLast && d.lastJSON == rawJSON {
		return false
	}
	d.lastJSON = rawJSON
	d.hasLast = true
	return true
}

// Reset forgets the last dispatched payload.
func (d *SnapshotDeduplicator) Reset() {
	d.mu.Lock()
	d.hasLast = false
	d.lastJSON = ""
	d.mu.Unlock()
}

// NetEventKind tags a NetEvent.
type NetEventKind int

const (
	NetEventSnapshot NetEventKind = iota
	NetEventLegacyFallback
	NetEventError
	NetEventPostResult
)

func (k NetEventKind) String() string {
	switch k {
	case NetEventSnapshot:
		return "snapshot"
	case NetEventLegacyFallback:
		return "legacy-fallback"
	case NetEventError:
		return "error"
	case NetEventPostResult:
		return "post-result"
	default:
		return "unknown(" + strconv.Itoa(int(k)) + ")"
	}
}

// NetEvent is one result queued for the UI thread.
type NetEvent struct {
	Kind    NetEventKind
	ReqID   int
	OK      bool
	Payload string
}

// NetClient talks to the loopback sidecar: one background SSE stream on
// /api/island-stream (with legacy polling of /api/island-state when the
// stream route is missing) plus fire-and-forget snapshot fetches and tagged
// POSTs. Results are queued and drained by the owner; onNotify, when set, is
// called after each push so a UI thread can wake up.
type NetClient struct {
	baseURL  string
	token    string
	onNotify func()
	enabled  bool

	transport *http.Transport
	client    *http.Client

	rootCtx    context.Context
	rootCancel context.CancelFunc

	lifeMu  sync.Mutex
	stopped atomic.Bool
	wg      sync.WaitGroup

	streamGen atomic.Int64
	wake      chan struct{}

	targetMu     sync.Mutex
	autoFollow   bool
	lockedConvID string

	dedupe SnapshotDeduplicator

	streamMu            sync.Mutex
	genCtx              context.Context
	genCancel           context.CancelFunc
	streamCancel        context.CancelFunc
	streamStarted       bool
	streamHealthyWindow time.Duration

	eventMu         sync.Mutex
	events          []NetEvent
	droppedEvents   atomic.Int64
	truncatedEvents atomic.Int64
	sseLogMu        sync.Mutex
	sseLogStarted   bool
	sseLogAt        time.Time
	sseLoggedDrops  int64
	sseLoggedTruncs int64
	sseLogPending   atomic.Bool
}

func (c *NetClient) logSSEAnomaly(force bool) {
	c.sseLogMu.Lock()
	defer c.sseLogMu.Unlock()
	if !force && c.sseLogStarted && time.Since(c.sseLogAt) < sseAnomalyLogInterval {
		if c.droppedEvents.Load() > c.sseLoggedDrops || c.truncatedEvents.Load() > c.sseLoggedTruncs {
			c.sseLogPending.Store(true)
		}
		return
	}
	totalDrops := c.droppedEvents.Load()
	totalTruncs := c.truncatedEvents.Load()
	dDrop := totalDrops - c.sseLoggedDrops
	dTrunc := totalTruncs - c.sseLoggedTruncs
	if dDrop == 0 && dTrunc == 0 {
		c.sseLogPending.Store(false)
		return
	}
	c.sseLogStarted = true
	c.sseLogAt = time.Now()
	c.sseLoggedDrops = totalDrops
	c.sseLoggedTruncs = totalTruncs
	c.sseLogPending.Store(false)

	var b strings.Builder
	b.Grow(64)
	b.WriteString("dropped=")
	b.WriteString(strconv.FormatInt(totalDrops, 10))
	b.WriteString(" truncated=")
	b.WriteString(strconv.FormatInt(totalTruncs, 10))
	b.WriteString(" (+dropped=")
	b.WriteString(strconv.FormatInt(dDrop, 10))
	b.WriteString(" +truncated=")
	b.WriteString(strconv.FormatInt(dTrunc, 10))
	b.WriteByte(')')
	LogCrash("NetClient.SSE", b.String())
}

// DroppedEvents returns the cumulative count of oversized SSE events completely dropped by the stream parser.
func (c *NetClient) DroppedEvents() int64 {
	return c.droppedEvents.Load()
}

// TruncatedEvents returns the cumulative count of multi-line SSE events truncated at MaxEventBytes by the stream parser.
func (c *NetClient) TruncatedEvents() int64 {
	return c.truncatedEvents.Load()
}

// NewNetClient builds a client for http://host:port. An empty host or a zero
// port yields a disabled client whose calls are no-ops (POSTs report failure).
func NewNetClient(host string, port uint16, token string, onNotify func()) *NetClient {
	host = strings.TrimSpace(host)
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   streamConnectTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:        4,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
		DisableCompression:  true,
	}
	ctx, cancel := context.WithCancel(context.Background())
	genCtx, genCancel := context.WithCancel(ctx)
	c := &NetClient{
		token:     token,
		onNotify:  onNotify,
		enabled:   host != "" && port != 0,
		transport: transport,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		rootCtx:             ctx,
		rootCancel:          cancel,
		genCtx:              genCtx,
		genCancel:           genCancel,
		wake:                make(chan struct{}, 1),
		autoFollow:          true,
		streamHealthyWindow: streamHealthyDuration,
	}
	if c.enabled {
		c.baseURL = "http://" + net.JoinHostPort(host, strconv.Itoa(int(port)))
	}
	return c
}

// BaseURL returns the http://host:port prefix, or "" for a disabled client.
func (c *NetClient) BaseURL() string { return c.baseURL }

func buildStatePath(route string, autoFollow bool, lockedConvID string) string {
	var b strings.Builder
	b.WriteString(route)
	b.WriteString("?autoFollow=")
	if autoFollow {
		b.WriteString("1")
	} else {
		b.WriteString("0")
		if lockedConvID != "" {
			b.WriteString("&conversationId=")
			b.WriteString(URLEncodeComponent(lockedConvID))
		}
	}
	return b.String()
}

// spawn runs fn on a goroutine tracked by Stop. It refuses after Stop.
func (c *NetClient) spawn(fn func()) bool {
	c.lifeMu.Lock()
	if c.stopped.Load() {
		c.lifeMu.Unlock()
		return false
	}
	c.wg.Add(1)
	c.lifeMu.Unlock()
	go func() {
		defer c.wg.Done()
		fn()
	}()
	return true
}

func (c *NetClient) removeEventAt(i int) {
	copy(c.events[i:], c.events[i+1:])
	last := len(c.events) - 1
	c.events[last] = NetEvent{}
	c.events = c.events[:last]
}

func (c *NetClient) pushEvent(ev NetEvent) {
	if c.stopped.Load() {
		return
	}
	c.eventMu.Lock()
	if ev.Kind == NetEventPostResult {
		postCount := 0
		oldestPost := -1
		for i := range c.events {
			if c.events[i].Kind == NetEventPostResult {
				if oldestPost < 0 {
					oldestPost = i
				}
				postCount++
			}
		}
		if postCount >= maxPendingPostResults && oldestPost >= 0 {
			c.removeEventAt(oldestPost)
		}
	} else {
		// Coalesce superseded snapshots/status events so modal UI loops cannot
		// pile up 1 MiB payloads while waiting to drain.
		for i := len(c.events) - 1; i >= 0; i-- {
			if c.events[i].Kind == ev.Kind {
				c.removeEventAt(i)
			}
		}
	}
	c.events = append(c.events, ev)
	c.eventMu.Unlock()
	if c.onNotify != nil {
		c.onNotify()
	}
}

// DrainEvents returns and clears the queued events.
func (c *NetClient) DrainEvents() []NetEvent {
	c.eventMu.Lock()
	out := c.events
	c.events = nil
	c.eventMu.Unlock()
	return out
}

func (c *NetClient) signalWake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// waitWake sleeps for d, returning early on a wake signal or Stop.
func (c *NetClient) waitWake(d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-c.wake:
	case <-c.rootCtx.Done():
	}
}

func (c *NetClient) target() (bool, string) {
	c.targetMu.Lock()
	defer c.targetMu.Unlock()
	return c.autoFollow, c.lockedConvID
}

func (c *NetClient) snapshotContext() (int64, context.Context) {
	c.streamMu.Lock()
	defer c.streamMu.Unlock()
	if c.genCtx == nil {
		return c.streamGen.Load(), c.rootCtx
	}
	return c.streamGen.Load(), c.genCtx
}

func (c *NetClient) abortActiveStream() {
	c.streamMu.Lock()
	cancel := c.streamCancel
	c.streamCancel = nil
	genCancel := c.genCancel
	if c.rootCtx != nil && !c.stopped.Load() {
		c.genCtx, c.genCancel = context.WithCancel(c.rootCtx)
	} else {
		c.genCancel = nil
	}
	c.streamMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if genCancel != nil {
		genCancel()
	}
}

// retarget resets dedupe, bumps the stream generation, cancels the live stream
// and wakes the stream loop, starting it if needed.
func (c *NetClient) retarget() {
	c.dedupe.Reset()
	c.streamGen.Add(1)
	c.abortActiveStream()
	c.streamMu.Lock()
	start := !c.streamStarted
	if start {
		c.streamStarted = true
	}
	c.streamMu.Unlock()
	if !start {
		c.signalWake()
		return
	}
	if !c.spawn(c.streamLoop) {
		c.streamMu.Lock()
		c.streamStarted = false
		c.streamMu.Unlock()
	}
}

// StartStream sets the stream target and starts (or restarts) the SSE loop.
func (c *NetClient) StartStream(autoFollow bool, lockedConvID string) {
	if c.stopped.Load() || !c.enabled {
		return
	}
	c.targetMu.Lock()
	c.autoFollow = autoFollow
	c.lockedConvID = lockedConvID
	c.targetMu.Unlock()
	c.retarget()
}

// UpdateStreamTarget switches the stream target. When it changed, the live
// stream is cancelled and reconnects immediately without backoff.
func (c *NetClient) UpdateStreamTarget(autoFollow bool, lockedConvID string) {
	changed := false
	c.targetMu.Lock()
	if c.autoFollow != autoFollow || c.lockedConvID != lockedConvID {
		c.autoFollow = autoFollow
		c.lockedConvID = lockedConvID
		changed = true
	}
	c.targetMu.Unlock()
	if changed && !c.stopped.Load() && c.enabled {
		c.retarget()
	}
}

// httpRequest performs one buffered request. ok is true only for a 2xx status
// with a body read completely within MaxResponseBytes.
func (c *NetClient) httpRequest(method, path string, body []byte, timeout time.Duration) (status int, payload string, ok bool) {
	return c.httpRequestWithContext(c.rootCtx, method, path, body, timeout)
}

func (c *NetClient) httpRequestWithContext(parentCtx context.Context, method, path string, body []byte, timeout time.Duration) (status int, payload string, ok bool) {
	if c.stopped.Load() || !c.enabled {
		return 0, "", false
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rd)
	if err != nil {
		return 0, "", false
	}
	if c.token != "" {
		req.Header.Set("X-Agy-Dart-Token", c.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return 0, "", false
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil || len(raw) > MaxResponseBytes {
		return resp.StatusCode, "", false
	}
	return resp.StatusCode, string(raw), resp.StatusCode >= 200 && resp.StatusCode < 300
}

// fetchSnapshotSync GETs /api/island-state and queues the outcome. It reports
// whether a snapshot was received.
func (c *NetClient) fetchSnapshotSync(parentCtx context.Context, myGen int64, dedupe, autoFollow bool, lockedConvID string) bool {
	if c.stopped.Load() || c.streamGen.Load() != myGen {
		return false
	}
	status, payload, ok := c.httpRequestWithContext(parentCtx, http.MethodGet, buildStatePath("/api/island-state", autoFollow, lockedConvID), nil, snapshotFetchTimeout)
	if c.stopped.Load() || c.streamGen.Load() != myGen {
		return false
	}
	if ok && payload != "" {
		if c.dedupe.ShouldDispatch(payload, !dedupe) {
			c.pushEvent(NetEvent{Kind: NetEventSnapshot, OK: true, Payload: payload})
		}
		return true
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		c.pushEvent(NetEvent{Kind: NetEventLegacyFallback})
		return false
	}
	c.dedupe.Reset()
	c.pushEvent(NetEvent{Kind: NetEventError})
	return false
}

// FetchSnapshotNowAsync fetches /api/island-state for the current target in
// the background. With dedupe false the result is always delivered.
func (c *NetClient) FetchSnapshotNowAsync(dedupe bool) {
	if c.stopped.Load() || !c.enabled {
		return
	}
	// Capture generation before target so UpdateStreamTarget can never pair a
	// stale target with the newer generation.
	myGen, genCtx := c.snapshotContext()
	af, locked := c.target()
	c.spawn(func() { c.fetchSnapshotSync(genCtx, myGen, dedupe, af, locked) })
}

// PostJSONTaggedAsync POSTs jsonBody to route in the background and queues a
// NetEventPostResult tagged with reqID (when reqID > 0). A timeoutMs below
// 500 uses 2500 ms.
func (c *NetClient) PostJSONTaggedAsync(reqID int, route string, jsonBody string, timeoutMs int) {
	if c.stopped.Load() {
		return
	}
	if !c.enabled {
		if reqID > 0 {
			c.pushEvent(NetEvent{Kind: NetEventPostResult, ReqID: reqID})
		}
		return
	}
	if jsonBody == "" {
		jsonBody = "{}"
	}
	timeout := defaultPostTimeout
	if timeoutMs >= minPostTimeoutMs {
		timeout = time.Duration(timeoutMs) * time.Millisecond
	}
	body := []byte(jsonBody)
	c.spawn(func() {
		_, resp, ok := c.httpRequest(http.MethodPost, route, body, timeout)
		if reqID > 0 && !c.stopped.Load() {
			if !ok {
				resp = ""
			}
			c.pushEvent(NetEvent{Kind: NetEventPostResult, ReqID: reqID, OK: ok, Payload: resp})
		}
	})
}

func (c *NetClient) healthyWindow() time.Duration {
	if c.streamHealthyWindow > 0 {
		return c.streamHealthyWindow
	}
	return streamHealthyDuration
}

func jitterDuration(base time.Duration) time.Duration {
	if base <= 0 {
		return 0
	}
	spread := base / 5
	if spread <= 0 {
		return base
	}
	return base - spread + time.Duration(rand.Int64N(int64(2*spread+1)))
}

func (c *NetClient) streamLoop() {
	backoff := streamBackoffStart
	for !c.stopped.Load() {
		myGen, genCtx := c.snapshotContext()
		af, locked := c.target()

		ctx, cancel := context.WithCancel(c.rootCtx)
		c.streamMu.Lock()
		if c.stopped.Load() || c.streamGen.Load() != myGen {
			c.streamMu.Unlock()
			cancel()
			continue
		}
		select {
		case <-c.wake:
		default:
		}
		c.streamCancel = cancel
		c.streamMu.Unlock()

		supported, connected, hadError, openFor := c.runStream(ctx, cancel, myGen, buildStatePath("/api/island-stream", af, locked))

		c.streamMu.Lock()
		c.streamCancel = nil
		c.streamMu.Unlock()
		cancel()

		if c.stopped.Load() {
			return
		}
		if c.streamGen.Load() != myGen {
			backoff = streamBackoffStart
			continue
		}
		if connected && openFor >= c.healthyWindow() {
			backoff = streamBackoffStart
		}

		if !supported {
			c.dedupe.Reset()
			for !c.stopped.Load() && c.streamGen.Load() == myGen {
				c.fetchSnapshotSync(genCtx, myGen, true, af, locked)
				if c.stopped.Load() || c.streamGen.Load() != myGen {
					break
				}
				c.waitWake(legacyPollInterval)
			}
			backoff = streamBackoffStart
			continue
		}

		if hadError {
			c.dedupe.Reset()
			c.pushEvent(NetEvent{Kind: NetEventError})
		}

		c.waitWake(jitterDuration(backoff))
		if c.streamGen.Load() == myGen {
			backoff += streamBackoffStep
			if backoff > streamBackoffMax {
				backoff = streamBackoffMax
			}
		} else {
			backoff = streamBackoffStart
		}
	}
}

// runStream holds one SSE connection open until EOF, error, idle timeout or
// cancellation. supported is false on 404/405; connected is true once a 2xx
// response arrived; hadError is true for failures not caused by Stop or a
// target change; openFor is how long a connected stream remained open.
func (c *NetClient) runStream(ctx context.Context, cancel context.CancelFunc, myGen int64, path string) (supported, connected, hadError bool, openFor time.Duration) {
	supported = true
	live := func() bool { return !c.stopped.Load() && c.streamGen.Load() == myGen }

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return supported, false, live(), 0
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.token != "" {
		req.Header.Set("X-Agy-Dart-Token", c.token)
	}

	// The watchdog cancels the request when the server goes silent: first for
	// the response headers, then between reads (the sidecar pings every 15 s).
	watchdog := time.AfterFunc(streamConnectTimeout, cancel)
	defer watchdog.Stop()

	resp, err := c.client.Do(req)
	if err != nil {
		return supported, false, live(), 0
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		return false, false, false, 0
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return supported, false, live(), 0
	}

	connected = true
	openedAt := time.Now()
	var parser SseParser
	var lastDrops int64
	var lastTruncated int64
	syncParserCounters := func(flushLog bool) bool {
		var dDrop, dTrunc int64
		if curDrops := parser.DroppedEvents(); curDrops > lastDrops {
			dDrop = curDrops - lastDrops
			c.droppedEvents.Add(dDrop)
			lastDrops = curDrops
		}
		if curTrunc := parser.TruncatedEvents(); curTrunc > lastTruncated {
			dTrunc = curTrunc - lastTruncated
			c.truncatedEvents.Add(dTrunc)
			lastTruncated = curTrunc
		}
		if flushLog && (dDrop > 0 || dTrunc > 0) {
			c.logSSEAnomaly(false)
			return true
		}
		return false
	}
	defer func() {
		parser.Flush()
		_ = syncParserCounters(false)
		c.logSSEAnomaly(true)
	}()
	buf := make([]byte, streamReadChunkBytes)
	for live() {
		watchdog.Reset(streamIdleTimeout)
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			events := parser.FeedBytes(buf[:n])
			if !syncParserCounters(true) && c.sseLogPending.Load() {
				c.logSSEAnomaly(false)
			}
			for _, ev := range events {
				if !live() {
					break
				}
				if c.dedupe.ShouldDispatch(ev, false) {
					c.pushEvent(NetEvent{Kind: NetEventSnapshot, OK: true, Payload: ev})
				}
			}
		}
		if rerr == io.EOF {
			return supported, connected, false, time.Since(openedAt)
		}
		if rerr != nil {
			return supported, connected, live(), time.Since(openedAt)
		}
	}
	return supported, connected, false, time.Since(openedAt)
}

// Stop cancels every request, waits for all background goroutines and closes
// idle connections. It is idempotent; the client cannot be restarted.
func (c *NetClient) Stop() {
	c.lifeMu.Lock()
	if c.stopped.Load() {
		c.lifeMu.Unlock()
		return
	}
	c.stopped.Store(true)
	c.lifeMu.Unlock()

	c.streamGen.Add(1)
	c.rootCancel()
	c.abortActiveStream()
	c.signalWake()
	c.wg.Wait()
	c.transport.CloseIdleConnections()
}
