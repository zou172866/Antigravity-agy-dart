package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agy-dart/internal/stablejson"
	"agy-dart/internal/utf8cap"
)

func TestDualFramingAndBatch(t *testing.T) {
	srv := NewServer(Options{
		Name:    "test-mcp",
		Version: "1.0.0",
		Tools: []Tool{
			{
				Name: "echo",
				Call: func(_ context.Context, c Call) Reply {
					return Text(string(c.Args))
				},
			},
		},
	})

	var inBuf bytes.Buffer
	inBuf.WriteString(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n")
	inBuf.WriteString(`[]` + "\n")
	clReq := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":"{\"ok\":true}"}}`
	inBuf.WriteString(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(clReq), clReq))

	var outBuf bytes.Buffer
	code := srv.ServeStream(context.Background(), &inBuf, &outBuf)
	if code != 0 {
		t.Fatalf("ServeStream exit code = %d", code)
	}

	outStr := outBuf.String()
	if !strings.Contains(outStr, `"id":1`) || !strings.Contains(outStr, `-32600`) {
		t.Fatalf("missing NDJSON ping or empty batch -32600 in output: %s", outStr)
	}
	if !strings.Contains(outStr, "Content-Length:") || !strings.Contains(outStr, `{\"ok\":true}`) {
		t.Fatalf("expected Content-Length reply for stringified args, got: %s", outStr)
	}
}

func TestBidirectionalRootsListAndListChanged(t *testing.T) {
	clientInR, serverOutW := io.Pipe()
	serverInR, clientOutW := io.Pipe()

	type probeRes struct {
		roots []string
		epoch uint64
		err   error
	}
	probeCh := make(chan probeRes, 1)

	srv := NewServer(Options{
		Name:    "roots-mcp",
		Version: "1.0.0",
		Tools: []Tool{
			{
				Name: "probe_roots",
				Call: func(ctx context.Context, c Call) Reply {
					roots, err := c.Session.ListRoots(ctx)
					probeCh <- probeRes{roots: roots, epoch: c.Session.RootsEpoch(), err: err}
					if err != nil {
						return Errorf("roots err: %v", err)
					}
					return Text(strings.Join(roots, ","))
				},
			},
		},
	})

	done := make(chan int, 1)
	go func() {
		done <- srv.ServeStream(context.Background(), serverInR, serverOutW)
	}()

	sendCL := func(body string) {
		_, _ = fmt.Fprintf(clientOutW, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	readCL := func(br *bufio.Reader) map[string]any {
		var cl int
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				t.Fatalf("read header: %v", err)
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				cl, _ = strconv.Atoi(strings.TrimSpace(strings.SplitN(line, ":", 2)[1]))
			}
		}
		buf := make([]byte, cl)
		if _, err := io.ReadFull(br, buf); err != nil {
			t.Fatalf("read body: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(buf, &m); err != nil {
			t.Fatalf("unmarshal body: %v (%s)", err, string(buf))
		}
		return m
	}

	br := bufio.NewReader(clientInR)
	sendCL(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{"roots":{"listChanged":true}}}}`)
	initResp := readCL(br)
	if rpcErr, hasErr := initResp["error"]; hasErr {
		t.Fatalf("unexpected initialize error: %+v", rpcErr)
	}

	sendCL(`{"jsonrpc":"2.0","method":"notifications/roots/list_changed"}`)
	sendCL(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"probe_roots","arguments":{}}}`)

	probeReq := readCL(br)
	if probeReq["method"] != "roots/list" {
		t.Fatalf("expected server->client roots/list, got %+v", probeReq)
	}
	reqID := probeReq["id"]
	respJSON, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"result": map[string]any{
			"roots": []map[string]string{{"uri": "file:///workspace/repo"}},
		},
	})
	sendCL(string(respJSON))

	toolResp := readCL(br)
	if toolResp["id"] != float64(2) {
		t.Fatalf("expected tool response id 2, got %+v", toolResp)
	}
	if rpcErr, hasErr := toolResp["error"]; hasErr {
		t.Fatalf("unexpected JSON-RPC error in tool response: %+v", rpcErr)
	}
	resMap, ok := toolResp["result"].(map[string]any)
	if !ok {
		t.Fatalf("expected result object in tool response, got %+v", toolResp)
	}
	if isErr, _ := resMap["isError"].(bool); isErr {
		t.Fatalf("expected isError=false in tool response, got %+v", resMap)
	}

	select {
	case res := <-probeCh:
		if res.err != nil {
			t.Fatalf("probe_roots ListRoots failed: %v", res.err)
		}
		if len(res.roots) != 1 || res.roots[0] != "file:///workspace/repo" {
			t.Fatalf("unexpected roots: %+v", res.roots)
		}
		if res.epoch < 1 {
			t.Fatalf("expected rootsEpoch >= 1 after list_changed, got %d", res.epoch)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for probe_roots")
	}

	_ = clientOutW.Close()
	if code := <-done; code != 0 {
		t.Fatalf("ServeStream exit code = %d, want 0", code)
	}
}

func TestRootsListChangedFollowedByToolsCallNeverCancelsPendingRoots(t *testing.T) {
	clientInR, serverOutW := io.Pipe()
	serverInR, clientOutW := io.Pipe()

	type probeRes struct {
		roots []string
		epoch uint64
		err   error
	}
	probeCh := make(chan probeRes, 1)

	srv := NewServer(Options{
		Name:    "roots-order-mcp",
		Version: "1.0.0",
		Tools: []Tool{
			{
				Name: "probe_roots",
				Call: func(ctx context.Context, c Call) Reply {
					roots, err := c.Session.ListRoots(ctx)
					probeCh <- probeRes{roots: roots, epoch: c.Session.RootsEpoch(), err: err}
					if err != nil {
						return Errorf("roots err: %v", err)
					}
					return Text(strings.Join(roots, ","))
				},
			},
		},
	})

	done := make(chan int, 1)
	go func() {
		done <- srv.ServeStream(context.Background(), serverInR, serverOutW)
	}()

	writeFrames := func(bodies ...string) {
		var buf bytes.Buffer
		for _, body := range bodies {
			fmt.Fprintf(&buf, "Content-Length: %d\r\n\r\n%s", len(body), body)
		}
		if _, err := clientOutW.Write(buf.Bytes()); err != nil {
			t.Fatalf("write frames: %v", err)
		}
	}
	readCL := func(br *bufio.Reader) map[string]any {
		var cl int
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				t.Fatalf("read header: %v", err)
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				cl, _ = strconv.Atoi(strings.TrimSpace(strings.SplitN(line, ":", 2)[1]))
			}
		}
		buf := make([]byte, cl)
		if _, err := io.ReadFull(br, buf); err != nil {
			t.Fatalf("read body: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(buf, &m); err != nil {
			t.Fatalf("unmarshal body: %v (%s)", err, string(buf))
		}
		return m
	}

	br := bufio.NewReader(clientInR)
	writeFrames(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{"roots":{"listChanged":true}}}}`)
	initResp := readCL(br)
	if rpcErr, hasErr := initResp["error"]; hasErr {
		t.Fatalf("unexpected initialize error: %+v", rpcErr)
	}

	const iterations = 20
	for i := 0; i < iterations; i++ {
		reqID := i + 2
		expectedURI := fmt.Sprintf("file:///workspace/repo-%d", i)

		writeFrames(
			`{"jsonrpc":"2.0","method":"notifications/roots/list_changed"}`,
			fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"probe_roots","arguments":{}}}`, reqID),
		)

		probeReq := readCL(br)
		if probeReq["method"] != "roots/list" {
			t.Fatalf("iter %d: expected server->client roots/list, got %+v", i, probeReq)
		}
		respJSON, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      probeReq["id"],
			"result": map[string]any{
				"roots": []map[string]string{{"uri": expectedURI}},
			},
		})
		writeFrames(string(respJSON))

		toolResp := readCL(br)
		if toolResp["id"] != float64(reqID) {
			t.Fatalf("iter %d: expected tool response id %d, got %+v", i, reqID, toolResp)
		}
		if rpcErr, hasErr := toolResp["error"]; hasErr {
			t.Fatalf("iter %d: unexpected JSON-RPC error: %+v", i, rpcErr)
		}
		resMap, ok := toolResp["result"].(map[string]any)
		if !ok {
			t.Fatalf("iter %d: expected result object, got %+v", i, toolResp)
		}
		if isErr, _ := resMap["isError"].(bool); isErr {
			t.Fatalf("iter %d: expected isError=false, got %+v", i, resMap)
		}

		res := <-probeCh
		if res.err != nil {
			t.Fatalf("iter %d: probe_roots ListRoots failed: %v", i, res.err)
		}
		if len(res.roots) != 1 || res.roots[0] != expectedURI {
			t.Fatalf("iter %d: unexpected roots: %+v, want [%s]", i, res.roots, expectedURI)
		}
		if res.epoch != uint64(i+1) {
			t.Fatalf("iter %d: expected rootsEpoch=%d, got %d", i, i+1, res.epoch)
		}
	}

	_ = clientOutW.Close()
	if code := <-done; code != 0 {
		t.Fatalf("ServeStream exit code = %d, want 0", code)
	}
}

func TestCanonicalToolsListAndUINegotiation(t *testing.T) {
	toolA := Tool{
		Name: "alpha",
		Schema: Schema{
			Compact:     json.RawMessage(`{"properties":{"z":{"type":"string"},"a":{"type":"number"}},"type":"object"}`),
			Full:        json.RawMessage(`{"properties":{"z":{"type":"string","description":"z"},"a":{"type":"number"}},"type":"object"}`),
			Annotations: json.RawMessage(`{"readOnlyHint":true}`),
		},
		UI: &UIResource{ResourceURI: "ui://agy-dart/diagnostics.html"},
	}
	toolB := Tool{
		Name: "beta",
		Schema: Schema{
			Compact: json.RawMessage(`{"type":"object"}`),
		},
	}

	s1 := NewServer(Options{Name: "s", Version: "1", Profile: Compact, Tools: []Tool{toolB, toolA}})
	s2 := NewServer(Options{Name: "s", Version: "1", Profile: Compact, Tools: []Tool{toolA, toolB}})

	sessNoUI := newSession(nil)
	f1 := s1.handleToolsList(sessNoUI, json.RawMessage("1"))
	f2 := s2.handleToolsList(sessNoUI, json.RawMessage("1"))
	if stablejson.SHA256Hex(f1) != stablejson.SHA256Hex(f2) {
		t.Fatalf("tools/list SHA-256 mismatch across tool order:\n%s\nvs\n%s", string(f1), string(f2))
	}
	if strings.Contains(string(f1), "_meta") {
		t.Fatalf("non-UI client must not receive _meta.ui: %s", string(f1))
	}

	sUI := NewServer(Options{
		Name:    "s",
		Version: "1",
		Profile: Full,
		Tools:   []Tool{toolA, toolB},
		Resources: []Resource{
			{
				URI:    "ui://agy-dart/diagnostics.html",
				Name:   "Diagnostics",
				MIME:   MCPAppMIMEType,
				UIOnly: true,
				Read:   func() ([]byte, error) { return []byte("<html>ok</html>"), nil },
			},
		},
	})
	sessUI := newSession(nil)
	initResp := sUI.handleInitialize(sessUI, json.RawMessage("1"), json.RawMessage(`{
		"protocolVersion":"2025-11-25",
		"capabilities":{"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}}}
	}`))
	if !strings.Contains(string(initResp), MCPAppExtensionID) || !sessUI.SupportsUI() {
		t.Fatalf("expected UI negotiation to succeed: %s", string(initResp))
	}
	toolsUI := sUI.handleToolsList(sessUI, json.RawMessage("2"))
	if !strings.Contains(string(toolsUI), "ui://agy-dart/diagnostics.html") || !strings.Contains(string(toolsUI), "annotations") {
		t.Fatalf("expected _meta.ui and Full annotations for UI client: %s", string(toolsUI))
	}
	resList := sUI.handleResourcesList(sessUI, json.RawMessage("3"))
	if !strings.Contains(string(resList), "ui://agy-dart/diagnostics.html") {
		t.Fatalf("expected UI resource in resources/list: %s", string(resList))
	}
	resRead := sUI.handleResourcesRead(json.RawMessage("4"), json.RawMessage(`{"uri":"ui://agy-dart/diagnostics.html"}`))
	if !strings.Contains(string(resRead), "<html>ok</html>") {
		t.Fatalf("expected HTML content from resources/read: %s", string(resRead))
	}
}

func TestEncodeBoundedWireCapInvariant3(t *testing.T) {
	cjk := strings.Repeat("繁體中文測試🚀", 1200)
	secret := "sk-ant-12345678901234567890123456"
	bigStruct := json.RawMessage(fmt.Sprintf(`{"big":%q}`, strings.Repeat("x", 10000)))

	fr := encodeBounded(json.RawMessage("99"), Fitted(func(b utf8cap.Budget) Payload {
		return Payload{
			Text:       secret + "\n" + cjk,
			Structured: bigStruct,
		}
	}), DefaultWireCap)

	if len(fr)+1 > DefaultWireCap {
		t.Fatalf("wire frame + newline exceeded %d bytes: got %d", DefaultWireCap, len(fr)+1)
	}
	if strings.Contains(string(fr), secret) {
		t.Fatal("secret was not redacted by encodeBounded")
	}
	if strings.Contains(string(fr), "structuredContent") {
		t.Fatal("oversized structuredContent should have been dropped")
	}
	if !json.Valid(fr) {
		t.Fatal("truncated wire frame is not valid JSON")
	}
}

func TestHostArrayDecodingAndCorruption(t *testing.T) {
	type item struct {
		Path string `json:"path"`
	}

	var a HostArray[item]
	if err := json.Unmarshal([]byte(`[{"path":"a.go"}]`), &a); err != nil || len(a) != 1 || a[0].Path != "a.go" {
		t.Fatalf("direct array decode failed: %+v err=%v", a, err)
	}

	var b HostArray[item]
	if err := json.Unmarshal([]byte(`"[{\"path\":\"b.go\"}]"`), &b); err != nil || len(b) != 1 || b[0].Path != "b.go" {
		t.Fatalf("stringified array decode failed: %+v err=%v", b, err)
	}

	for _, bad := range []string{`[""]`, `[null]`, `[123]`, `"not-an-array"`, `{}`} {
		var c HostArray[item]
		err := json.Unmarshal([]byte(bad), &c)
		if !errors.Is(err, ErrHostCorruption) {
			t.Fatalf("expected ErrHostCorruption for %s, got %v", bad, err)
		}
	}
}

func TestRootsListChangedAfterStdinClosedDoesNotReopenSession(t *testing.T) {
	srv := NewServer(Options{Name: "test", Version: "1.0.0"})
	sess := newSession(func(outboundMsg) bool { return true })
	sess.cancelAllPending(errors.New("stdin closed"))

	srv.handleMessage(context.Background(), sess, []byte(`{"jsonrpc":"2.0","method":"notifications/roots/list_changed"}`))

	sess.mu.Lock()
	ended := sess.stdinEnded
	sess.mu.Unlock()
	if !ended {
		t.Fatal("stdinEnded must remain true after notifications/roots/list_changed on closed session")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := sess.ListRoots(ctx); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("expected closed session error from ListRoots, got %v", err)
	}
}

func TestEncodeBoundedPreservesHTMLAndRequestID(t *testing.T) {
	html := strings.Repeat(`<div class="row">&nbsp;</div>`+"\n", 600)
	fr := encodeBounded(json.RawMessage("42"), Text(html), DefaultWireCap)

	if len(fr)+1 > DefaultWireCap {
		t.Fatalf("wire frame + newline exceeded %d bytes: got %d", DefaultWireCap, len(fr)+1)
	}
	if strings.Contains(string(fr), `\u003c`) || strings.Contains(string(fr), `\u003e`) || strings.Contains(string(fr), `\u0026`) {
		t.Fatalf("expected unescaped HTML characters on wire, got: %s", string(fr[:200]))
	}

	var resp struct {
		ID     int `json:"id"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(fr, &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.ID != 42 {
		t.Fatalf("expected id=42, got %d", resp.ID)
	}
	if len(resp.Result.Content) != 1 || resp.Result.Content[0].Text == "" {
		t.Fatalf("expected non-empty truncated text, got %+v", resp.Result.Content)
	}
	if !strings.HasPrefix(html, resp.Result.Content[0].Text) {
		t.Fatalf("expected truncated text to be a prefix of original html")
	}
}

func TestEncodeBoundedSpecialCharsAndFallbackID(t *testing.T) {
	special := strings.Repeat("a\u2028b\u2029c\"d\\e\x01f\x1fg🚀中<>&", 400)
	fr := encodeBounded(json.RawMessage(`"req-special"`), Text(special), DefaultWireCap)

	if len(fr)+1 > DefaultWireCap {
		t.Fatalf("wire frame + newline exceeded %d bytes: got %d", DefaultWireCap, len(fr)+1)
	}
	var resp struct {
		ID     string `json:"id"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(fr, &resp); err != nil {
		t.Fatalf("unmarshal special response: %v", err)
	}
	if resp.ID != "req-special" {
		t.Fatalf("expected id=req-special, got %q", resp.ID)
	}
	if len(resp.Result.Content) != 1 || resp.Result.Content[0].Text == "" {
		t.Fatalf("expected non-empty truncated special text")
	}

	hugeID := json.RawMessage(fmt.Sprintf("%q", strings.Repeat("x", DefaultWireCap)))
	hugeFr := encodeBounded(hugeID, Text("hello"), DefaultWireCap)
	if !strings.Contains(string(hugeFr), `"id":null`) {
		t.Fatalf("expected null id when id itself exceeds capBytes, got %s", string(hugeFr))
	}

	emptyEnv, err := marshalToolEnvelope(json.RawMessage("77"), "", false, nil)
	if err != nil {
		t.Fatalf("marshalToolEnvelope: %v", err)
	}
	tightCap := len(emptyEnv) + 1
	tightFr := encodeBounded(json.RawMessage("77"), Text("cannot-fit"), tightCap)
	if !strings.Contains(string(tightFr), `"id":77`) {
		t.Fatalf("expected id=77 to be preserved at tight cap, got %s", string(tightFr))
	}
}

func TestDispatchInvalidMethodWithoutIDReturns32600AndPreservesNotificationSilence(t *testing.T) {
	srv := NewServer(Options{Name: "test", Version: "1.0.0"})

	runDispatch := func(raw string) []outboundMsg {
		var mu sync.Mutex
		var out []outboundMsg
		sess := newSession(func(msg outboundMsg) bool { return true })
		var inFlight sync.WaitGroup
		sem := make(chan struct{}, 4)
		srv.dispatchRaw(context.Background(), sess, []byte(raw), false, func(msg outboundMsg) bool {
			mu.Lock()
			out = append(out, msg)
			mu.Unlock()
			return true
		}, &inFlight, sem)
		inFlight.Wait()
		return out
	}

	out := runDispatch(`{"jsonrpc":"2.0","method":7}`)
	if len(out) != 1 {
		t.Fatalf("expected 1 error frame for non-string method without id, got %d", len(out))
	}
	var errResp struct {
		ID    any `json:"id"`
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(out[0].payload, &errResp); err != nil {
		t.Fatalf("unmarshal standalone error: %v (%s)", err, string(out[0].payload))
	}
	if errResp.ID != nil || errResp.Error.Code != -32600 {
		t.Fatalf("expected id:null and code:-32600, got id=%v code=%d (%s)", errResp.ID, errResp.Error.Code, string(out[0].payload))
	}

	batchOut := runDispatch(`[{"jsonrpc":"2.0","method":7},{"jsonrpc":"2.0","id":2,"method":"ping"}]`)
	if len(batchOut) != 1 {
		t.Fatalf("expected 1 batch response frame, got %d", len(batchOut))
	}
	var batchItems []map[string]any
	if err := json.Unmarshal(batchOut[0].payload, &batchItems); err != nil {
		t.Fatalf("unmarshal batch response: %v (%s)", err, string(batchOut[0].payload))
	}
	if len(batchItems) != 2 {
		t.Fatalf("expected 2 batch items, got %d (%s)", len(batchItems), string(batchOut[0].payload))
	}
	errObj, ok := batchItems[0]["error"].(map[string]any)
	if !ok || batchItems[0]["id"] != nil || errObj["code"] != float64(-32600) {
		t.Fatalf("expected batch[0] id:null and -32600 error, got %#v", batchItems[0])
	}
	if batchItems[1]["id"] != float64(2) || batchItems[1]["result"] == nil {
		t.Fatalf("expected batch[1] id:2 ping result, got %#v", batchItems[1])
	}

	if notifOut := runDispatch(`{"jsonrpc":"2.0","method":"notifications/initialized"}`); len(notifOut) != 0 {
		t.Fatalf("expected no response for notifications/initialized, got %d", len(notifOut))
	}
	if notifOut := runDispatch(`{"jsonrpc":"2.0","method":"notifications/roots/list_changed"}`); len(notifOut) != 0 {
		t.Fatalf("expected no response for notifications/roots/list_changed, got %d", len(notifOut))
	}
}
