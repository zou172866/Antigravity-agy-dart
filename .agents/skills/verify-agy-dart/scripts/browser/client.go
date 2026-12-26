// Package browser drives Chromium targets over the DevTools Protocol.
package browser

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const cdpCallTimeout = 15 * time.Second

type Target struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

func ListTargets(port int) ([]Target, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/json/list", port))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("/json/list HTTP %d", resp.StatusCode)
	}
	var targets []Target
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return nil, err
	}
	return targets, nil
}

func SelectTarget(targets []Target, positiveURLPrefix string) (*Target, error) {
	skipPrefixes := []string{"devtools://", "chrome-extension://", "edge://", "chrome://"}
	var fallback *Target
	for i := range targets {
		t := &targets[i]
		if t.Type != "page" || t.WebSocketDebuggerURL == "" {
			continue
		}
		skip := false
		for _, pre := range skipPrefixes {
			if strings.HasPrefix(t.URL, pre) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		if positiveURLPrefix != "" && strings.HasPrefix(t.URL, positiveURLPrefix) {
			return t, nil
		}
		if fallback == nil && t.URL == "about:blank" {
			fallback = t
		}
	}
	if fallback != nil && positiveURLPrefix == "" {
		return fallback, nil
	}
	return nil, fmt.Errorf("no matching page target for prefix %q; candidates=%+v", positiveURLPrefix, targets)
}

// Pure Go RFC6455 WebSocket client for CDP.
type wsConn struct {
	conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
}

func dialWS(rawURL string) (*wsConn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":80"
	}
	conn, err := net.DialTimeout("tcp", host, 5*time.Second)
	if err != nil {
		return nil, err
	}
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		_ = conn.Close()
		return nil, err
	}
	wsKey := base64.StdEncoding.EncodeToString(keyBytes)
	reqPath := u.RequestURI()
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		reqPath, u.Host, wsKey)
	if _, err := conn.Write([]byte(req)); err != nil {
		_ = conn.Close()
		return nil, err
	}

	br := bufio.NewReaderSize(conn, 64*1024)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !strings.Contains(statusLine, "101") {
		_ = conn.Close()
		return nil, fmt.Errorf("websocket upgrade failed: %q", strings.TrimSpace(statusLine))
	}
	var acceptHdr string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			break
		}
		if k, v, ok := strings.Cut(trimmed, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Sec-WebSocket-Accept") {
			acceptHdr = strings.TrimSpace(v)
		}
	}
	sum := sha1.Sum([]byte(wsKey + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	expectedAccept := base64.StdEncoding.EncodeToString(sum[:])
	if acceptHdr != expectedAccept {
		_ = conn.Close()
		return nil, fmt.Errorf("invalid Sec-WebSocket-Accept %q != %q", acceptHdr, expectedAccept)
	}
	return &wsConn{conn: conn, br: br}, nil
}

func (w *wsConn) close() {
	if w != nil && w.conn != nil {
		_ = w.conn.Close()
	}
}

func (w *wsConn) writeFrame(opcode byte, payload []byte) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()

	var hdr [14]byte
	hdr[0] = 0x80 | (opcode & 0x0f)
	n := len(payload)
	idx := 2
	switch {
	case n <= 125:
		hdr[1] = 0x80 | byte(n)
	case n <= 65535:
		hdr[1] = 0x80 | 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
		idx = 4
	default:
		hdr[1] = 0x80 | 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
		idx = 10
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	copy(hdr[idx:idx+4], mask[:])
	idx += 4

	masked := make([]byte, n)
	for i := 0; i < n; i++ {
		masked[i] = payload[i] ^ mask[i%4]
	}
	buf := make([]byte, idx+n)
	copy(buf[:idx], hdr[:idx])
	copy(buf[idx:], masked)
	_, err := w.conn.Write(buf)
	return err
}

func (w *wsConn) readMessage() (byte, []byte, error) {
	var msgBuf bytes.Buffer
	var msgOpcode byte
	for {
		var head [2]byte
		if _, err := io.ReadFull(w.br, head[:]); err != nil {
			return 0, nil, err
		}
		fin := (head[0] & 0x80) != 0
		opcode := head[0] & 0x0f
		masked := (head[1] & 0x80) != 0
		plen := uint64(head[1] & 0x7f)
		switch plen {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(w.br, ext[:]); err != nil {
				return 0, nil, err
			}
			plen = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(w.br, ext[:]); err != nil {
				return 0, nil, err
			}
			plen = binary.BigEndian.Uint64(ext[:])
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(w.br, mask[:]); err != nil {
				return 0, nil, err
			}
		}
		payload := make([]byte, plen)
		if plen > 0 {
			if _, err := io.ReadFull(w.br, payload); err != nil {
				return 0, nil, err
			}
			if masked {
				for i := range payload {
					payload[i] ^= mask[i%4]
				}
			}
		}

		if opcode == 0x8 {
			return opcode, payload, io.EOF
		}
		if opcode == 0x9 {
			_ = w.writeFrame(0xA, payload)
			continue
		}
		if opcode == 0xA {
			continue
		}
		if opcode != 0x0 {
			msgOpcode = opcode
		}
		msgBuf.Write(payload)
		if fin {
			return msgOpcode, msgBuf.Bytes(), nil
		}
	}
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cdpReply struct {
	Result json.RawMessage `json:"result"`
	Err    *cdpError       `json:"error"`
}

type Client struct {
	ws      *wsConn
	mu      sync.Mutex
	nextID  int
	pending map[int]chan cdpReply
	done    chan struct{}

	telMu          sync.Mutex
	consoleErrors  []string
	logErrors      []string
	exceptions     []string
	failedRequests []string
	httpErrors     []map[string]any
	requests       map[string]map[string]any
	loadEvents     int
}

func NewClient(wsURL string) (*Client, error) {
	ws, err := dialWS(wsURL)
	if err != nil {
		return nil, err
	}
	c := &Client{
		ws:       ws,
		pending:  make(map[int]chan cdpReply),
		done:     make(chan struct{}),
		requests: make(map[string]map[string]any),
	}
	go c.readLoop()
	return c, nil
}

func (c *Client) Close() {
	c.ws.close()
	<-c.done
}

func (c *Client) readLoop() {
	defer close(c.done)
	for {
		_, data, err := c.ws.readMessage()
		if err != nil {
			c.mu.Lock()
			for id, ch := range c.pending {
				ch <- cdpReply{Err: &cdpError{Code: -1, Message: err.Error()}}
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		var frame struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  *cdpError       `json:"error"`
		}
		if json.Unmarshal(data, &frame) != nil {
			continue
		}
		if frame.ID != 0 {
			c.mu.Lock()
			ch := c.pending[frame.ID]
			delete(c.pending, frame.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- cdpReply{Result: frame.Result, Err: frame.Error}
			}
			continue
		}
		if frame.Method != "" {
			c.handleEvent(frame.Method, frame.Params)
		}
	}
}

func (c *Client) handleEvent(method string, params json.RawMessage) {
	c.telMu.Lock()
	defer c.telMu.Unlock()

	switch method {
	case "Page.loadEventFired":
		c.loadEvents++
	case "Runtime.consoleAPICalled":
		var p struct {
			Type string `json:"type"`
			Args []struct {
				Type        string `json:"type"`
				Value       any    `json:"value"`
				Description string `json:"description"`
			} `json:"args"`
		}
		if json.Unmarshal(params, &p) == nil && p.Type == "error" {
			var parts []string
			for _, a := range p.Args {
				if a.Description != "" {
					parts = append(parts, a.Description)
				} else if a.Value != nil {
					parts = append(parts, fmt.Sprint(a.Value))
				}
			}
			c.consoleErrors = append(c.consoleErrors, strings.Join(parts, " "))
		}
	case "Log.entryAdded":
		var p struct {
			Entry struct {
				Source string `json:"source"`
				Level  string `json:"level"`
				Text   string `json:"text"`
				URL    string `json:"url"`
			} `json:"entry"`
		}
		if json.Unmarshal(params, &p) == nil {
			txt := strings.TrimSpace(p.Entry.Text)
			lower := strings.ToLower(txt)
			isCSP := strings.Contains(lower, "content security policy") || strings.Contains(lower, "refused to execute") || strings.Contains(lower, "refused to apply")
			if p.Entry.Level == "error" || p.Entry.Source == "security" || isCSP {
				msg := fmt.Sprintf("[%s/%s] %s", p.Entry.Source, p.Entry.Level, txt)
				if p.Entry.URL != "" {
					msg += " (" + p.Entry.URL + ")"
				}
				c.logErrors = append(c.logErrors, msg)
			}
		}
	case "Runtime.exceptionThrown":
		var p struct {
			ExceptionDetails struct {
				Text      string `json:"text"`
				Exception struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		if json.Unmarshal(params, &p) == nil {
			msg := p.ExceptionDetails.Text
			if p.ExceptionDetails.Exception.Description != "" {
				msg += ": " + p.ExceptionDetails.Exception.Description
			}
			c.exceptions = append(c.exceptions, msg)
		}
	case "Network.requestWillBeSent":
		var p struct {
			RequestID string `json:"requestId"`
			Request   struct {
				URL    string `json:"url"`
				Method string `json:"method"`
			} `json:"request"`
			Type string `json:"type"`
		}
		if json.Unmarshal(params, &p) == nil {
			c.requests[p.RequestID] = map[string]any{
				"url":    p.Request.URL,
				"method": p.Request.Method,
				"type":   p.Type,
			}
		}
	case "Network.responseReceived":
		var p struct {
			RequestID string `json:"requestId"`
			Response  struct {
				URL    string `json:"url"`
				Status int    `json:"status"`
			} `json:"response"`
		}
		if json.Unmarshal(params, &p) == nil {
			if rec := c.requests[p.RequestID]; rec != nil {
				rec["status"] = p.Response.Status
			}
			if p.Response.Status >= 400 {
				c.httpErrors = append(c.httpErrors, map[string]any{
					"url":    p.Response.URL,
					"status": p.Response.Status,
				})
			}
		}
	case "Network.loadingFailed":
		var p struct {
			RequestID string `json:"requestId"`
			ErrorText string `json:"errorText"`
			Canceled  bool   `json:"canceled"`
		}
		if json.Unmarshal(params, &p) == nil && !p.Canceled {
			urlStr := p.RequestID
			if rec := c.requests[p.RequestID]; rec != nil {
				if u, _ := rec["url"].(string); u != "" {
					urlStr = u
				}
			}
			c.failedRequests = append(c.failedRequests, fmt.Sprintf("%s: %s", urlStr, p.ErrorText))
		}
	}
}

func (c *Client) Call(method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan cdpReply, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	payload, err := json.Marshal(map[string]any{
		"id":     id,
		"method": method,
		"params": params,
	})
	if err != nil {
		return nil, err
	}
	if err := c.ws.writeFrame(0x1, payload); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case rep := <-ch:
		if rep.Err != nil {
			return nil, fmt.Errorf("CDP %s error %d: %s", method, rep.Err.Code, rep.Err.Message)
		}
		return rep.Result, nil
	case <-time.After(cdpCallTimeout):
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("CDP %s timed out", method)
	}
}

func (c *Client) Eval(expr string) (any, error) {
	raw, err := c.Call("Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  true,
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Result struct {
			Type        string `json:"type"`
			Value       any    `json:"value"`
			Description string `json:"description"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if resp.ExceptionDetails != nil {
		return nil, fmt.Errorf("JS eval exception: %s %s", resp.ExceptionDetails.Text, resp.ExceptionDetails.Exception.Description)
	}
	return resp.Result.Value, nil
}

func (c *Client) WaitUntil(desc string, expr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastVal any
	for time.Now().Before(deadline) {
		val, err := c.Eval(expr)
		if err == nil {
			lastVal = val
			if b, ok := val.(bool); ok && b {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for %s (last=%v)", desc, lastVal)
}

func (c *Client) CaptureScreenshot(outPath string) error {
	raw, err := c.Call("Page.captureScreenshot", map[string]any{
		"format":                "png",
		"captureBeyondViewport": false,
	})
	if err != nil {
		return err
	}
	var resp struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}
	pngBytes, err := base64.StdEncoding.DecodeString(resp.Data)
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, pngBytes, 0o644)
}

type axNode struct {
	NodeID  string `json:"nodeId"`
	Ignored bool   `json:"ignored"`
	Role    struct {
		Value any `json:"value"`
	} `json:"role"`
	Name struct {
		Value any `json:"value"`
	} `json:"name"`
	ChildIDs []string `json:"childIds"`
}

func (c *Client) CaptureARIASnapshot(outPath string) error {
	raw, err := c.Call("Accessibility.getFullAXTree", map[string]any{})
	if err != nil {
		return err
	}
	var resp struct {
		Nodes []axNode `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}
	byID := make(map[string]axNode, len(resp.Nodes))
	for _, n := range resp.Nodes {
		byID[n.NodeID] = n
	}
	var buf strings.Builder
	visited := make(map[string]bool)
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		if visited[id] {
			return
		}
		visited[id] = true
		n, ok := byID[id]
		if !ok {
			return
		}
		role := fmt.Sprint(n.Role.Value)
		if n.Role.Value == nil {
			role = ""
		}
		name := ""
		if n.Name.Value != nil {
			name = strings.TrimSpace(fmt.Sprint(n.Name.Value))
		}
		nextDepth := depth
		if !n.Ignored && role != "" && role != "none" && role != "generic" {
			buf.WriteString(strings.Repeat("  ", depth))
			buf.WriteString("- ")
			buf.WriteString(role)
			if name != "" {
				buf.WriteString(" ")
				buf.WriteString(strconv.Quote(name))
			}
			buf.WriteByte('\n')
			nextDepth++
		}
		for _, cid := range n.ChildIDs {
			walk(cid, nextDepth)
		}
	}
	if len(resp.Nodes) > 0 {
		walk(resp.Nodes[0].NodeID, 0)
	}
	return os.WriteFile(outPath, []byte(buf.String()), 0o644)
}

func (c *Client) TelemetrySnapshot() (consoleErrs, logErrs, exceptions, failedReqs []string, httpErrs []map[string]any, reqCount int) {
	c.telMu.Lock()
	defer c.telMu.Unlock()
	consoleErrs = append([]string(nil), c.consoleErrors...)
	logErrs = append([]string(nil), c.logErrors...)
	exceptions = append([]string(nil), c.exceptions...)
	failedReqs = append([]string(nil), c.failedRequests...)
	httpErrs = append([]map[string]any(nil), c.httpErrors...)
	reqCount = len(c.requests)
	return
}
