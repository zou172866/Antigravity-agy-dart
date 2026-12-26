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

	rootCh := make(chan []string, 1)
	epochCh := make(chan uint64, 1)

	srv := NewServer(Options{
		Name:    "roots-mcp",
		Version: "1.0.0",
		Tools: []Tool{
			{
				Name: "probe_roots",
				Call: func(ctx context.Context, c Call) Reply {
					roots, err := c.Session.ListRoots(ctx)
					if err != nil {
						return Errorf("roots err: %v", err)
					}
					rootCh <- roots
					epochCh <- c.Session.RootsEpoch()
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
	_ = readCL(br)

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
	select {
	case roots := <-rootCh:
		if len(roots) != 1 || roots[0] != "file:///workspace/repo" {
			t.Fatalf("unexpected roots: %+v", roots)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for roots")
	}
	if ep := <-epochCh; ep < 1 {
		t.Fatalf("expected rootsEpoch >= 1 after list_changed, got %d", ep)
	}

	_ = clientOutW.Close()
	<-done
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

	// Oversized request ID itself exceeds capBytes: only then may fallback use id: null.
	hugeID := json.RawMessage(fmt.Sprintf("%q", strings.Repeat("x", DefaultWireCap)))
	hugeFr := encodeBounded(hugeID, Text("hello"), DefaultWireCap)
	if !strings.Contains(string(hugeFr), `"id":null`) {
		t.Fatalf("expected null id when id itself exceeds capBytes, got %s", string(hugeFr))
	}

	// Small cap where empty envelope with valid id fits: preserves id even when text budget is 0.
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

func TestSchemaCompatMinimalStripsConstraintsAndPreservesProps(t *testing.T) {
	rawSchema := json.RawMessage(`{
		"type":"object",
		"additionalProperties":false,
		"properties":{
			"minimum":{"type":"string","minLength":1,"maxLength":20,"description":"prop named minimum"},
			"items":{"type":"array","minItems":1,"maxItems":10,"items":{"type":"integer","minimum":0,"maximum":99,"enum":[0,1]}}
		},
		"required":["items"]
	}`)
	tools := []Tool{
		{
			Name:        "sample",
			Description: "Sample tool",
			Schema:      Schema{Compact: rawSchema},
			Call:        func(_ context.Context, _ Call) Reply { return Text("ok") },
		},
	}

	callToolsList := func(compat SchemaCompat) map[string]any {
		srv := NewServer(Options{
			Name:         "test-compat",
			Version:      "1.0.0",
			SchemaCompat: compat,
			Tools:        tools,
		})
		var inBuf, outBuf bytes.Buffer
		inBuf.WriteString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n")
		if code := srv.ServeStream(context.Background(), &inBuf, &outBuf); code != 0 {
			t.Fatalf("ServeStream exit=%d", code)
		}
		var doc map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(outBuf.Bytes()), &doc); err != nil {
			t.Fatalf("unmarshal tools/list: %v (%s)", err, outBuf.String())
		}
		return doc
	}

	stdDoc := callToolsList(SchemaCompatStandard)
	stdBytes, _ := json.Marshal(stdDoc)
	if !strings.Contains(string(stdBytes), `"additionalProperties"`) || !strings.Contains(string(stdBytes), `"minItems"`) {
		t.Fatalf("standard mode must preserve constraints: %s", stdBytes)
	}

	minDoc := callToolsList(SchemaCompatMinimal)
	minBytes, _ := json.Marshal(minDoc)
	minStr := string(minBytes)
	for _, forbidden := range []string{`"maximum"`, `"minItems"`, `"maxItems"`, `"minLength"`, `"maxLength"`, `"additionalProperties"`} {
		if strings.Contains(minStr, forbidden) {
			t.Fatalf("minimal mode must strip %s, got: %s", forbidden, minStr)
		}
	}
	res := minDoc["result"].(map[string]any)
	toolList := res["tools"].([]any)
	schema := toolList[0].(map[string]any)["inputSchema"].(map[string]any)
	props := schema["properties"].(map[string]any)
	if _, ok := props["minimum"]; !ok {
		t.Fatalf("minimal mode must preserve property literally named 'minimum': %v", props)
	}
	itemsProp := props["items"].(map[string]any)
	itemInner := itemsProp["items"].(map[string]any)
	if _, hasMin := itemInner["minimum"]; hasMin {
		t.Fatalf("minimal mode must strip nested 'minimum' constraint: %v", itemInner)
	}
	if _, hasEnum := itemInner["enum"]; !hasEnum {
		t.Fatalf("minimal mode must preserve 'enum': %v", itemInner)
	}
	if _, hasReq := schema["required"]; !hasReq {
		t.Fatalf("minimal mode must preserve 'required': %v", schema)
	}
}

func TestFilteredServerRejectsUnregisteredToolCalls(t *testing.T) {
	srv := NewServer(Options{
		Name:    "filtered",
		Version: "1.0.0",
		Tools: []Tool{
			{Name: "allowed_tool", Call: func(_ context.Context, _ Call) Reply { return Text("ok") }},
		},
	})
	var inBuf, outBuf bytes.Buffer
	inBuf.WriteString(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"filtered_out_tool","arguments":{}}}` + "\n")
	if code := srv.ServeStream(context.Background(), &inBuf, &outBuf); code != 0 {
		t.Fatalf("ServeStream exit=%d", code)
	}
	if !strings.Contains(outBuf.String(), "Unknown tool: filtered_out_tool") || !strings.Contains(outBuf.String(), `-32602`) {
		t.Fatalf("expected Unknown tool error, got: %s", outBuf.String())
	}
}

func TestSessionInitRootsNilAndClearedOnListChanged(t *testing.T) {
	var nilSess *Session
	if got := nilSess.InitRoots(); got != nil {
		t.Fatalf("expected nil InitRoots on nil Session, got %+v", got)
	}

	srv := NewServer(Options{Name: "test", Version: "1.0.0"})
	sess := newSession(func(outboundMsg) bool { return true })
	_ = srv.handleInitialize(sess, json.RawMessage("1"), json.RawMessage(`{
		"protocolVersion":"2025-03-26",
		"rootUri":"file:///workspace/alpha",
		"workspaceFolders":[{"uri":"file:///workspace/beta"}]
	}`))

	roots := sess.InitRoots()
	if len(roots) != 2 || roots[0] != "file:///workspace/beta" || roots[1] != "file:///workspace/alpha" {
		t.Fatalf("unexpected InitRoots: %+v", roots)
	}
	// Mutating returned slice must not mutate session state.
	roots[0] = "mutated"
	if got := sess.InitRoots(); got[0] != "file:///workspace/beta" {
		t.Fatalf("InitRoots did not return a defensive copy: %+v", got)
	}

	// Batch containing notifications/roots/list_changed clears initRoots and bumps rootsEpoch in-order.
	srv.handleMessage(context.Background(), sess, []byte(`{"jsonrpc":"2.0","method":"notifications/roots/list_changed"}`))
	if got := sess.InitRoots(); len(got) != 0 {
		t.Fatalf("expected InitRoots cleared after notifications/roots/list_changed, got %+v", got)
	}
	if sess.RootsEpoch() != 1 || !sess.SupportsRoots() {
		t.Fatalf("expected rootsEpoch=1 and supportsRoots=true, got epoch=%d supports=%v", sess.RootsEpoch(), sess.SupportsRoots())
	}
}

func TestDispatchBatchControlItemsRunSynchronouslyAndPreserveOrder(t *testing.T) {
	var seenInitRoots []string
	srv := NewServer(Options{
		Name:    "test",
		Version: "1.0.0",
		Tools: []Tool{{
			Name:        "inspect_roots",
			Description: "inspect",
			Call: func(_ context.Context, c Call) Reply {
				seenInitRoots = c.Session.InitRoots()
				return Text("ok")
			},
		}},
	})

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- srv.ServeStream(context.Background(), inR, outW)
		_ = outW.Close()
	}()

	batchReq := `[{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","rootUri":"file:///ws/batch-alpha"}},{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"inspect_roots","arguments":{}}}]` + "\n"
	if _, err := inW.Write([]byte(batchReq)); err != nil {
		t.Fatal(err)
	}

	br := bufio.NewReader(outR)
	line, err := br.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read batch response: %v", err)
	}
	var resps []struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(line), &resps); err != nil {
		t.Fatalf("unmarshal batch response %q: %v", string(line), err)
	}
	if len(resps) != 2 || resps[0].ID != 1 || resps[1].ID != 2 {
		t.Fatalf("expected ordered [id=1, id=2], got %+v", resps)
	}
	if len(seenInitRoots) != 1 || seenInitRoots[0] != "file:///ws/batch-alpha" {
		t.Fatalf("expected tools/call in batch to observe initialize rootUri, got %+v", seenInitRoots)
	}

	_ = inW.Close()
	if code := <-codeCh; code != 0 {
		t.Fatalf("ServeStream exit code = %d, want 0", code)
	}
}

func TestWireCapOnErrorAndResultFrames(t *testing.T) {
	srv := NewServer(Options{Name: "wirecap-test", Version: "1.0.0"})

	longTool := strings.Repeat("a", 12000)
	longID := strings.Repeat("b", 10000)

	var inBuf, outBuf bytes.Buffer
	inBuf.WriteString(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":{}}}`+"\n", longTool))
	inBuf.WriteString(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"ping"}`+"\n", longID))

	if code := srv.ServeStream(context.Background(), &inBuf, &outBuf); code != 0 {
		t.Fatalf("ServeStream exit=%d", code)
	}

	lines := strings.Split(strings.TrimSuffix(outBuf.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 response lines, got %d", len(lines))
	}

	for i, line := range lines {
		if len(line)+1 > DefaultWireCap {
			t.Fatalf("line %d exceeded DefaultWireCap (%d): got %d bytes", i, DefaultWireCap, len(line)+1)
		}
		if !json.Valid([]byte(line)) {
			t.Fatalf("line %d is not valid JSON: %s", i, line)
		}
	}

	var errLine, pingLine string
	for _, line := range lines {
		var probe map[string]any
		if err := json.Unmarshal([]byte(line), &probe); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if _, hasErr := probe["error"]; hasErr {
			errLine = line
		} else if _, hasRes := probe["result"]; hasRes {
			pingLine = line
		}
	}
	if errLine == "" || pingLine == "" {
		t.Fatalf("expected both error and result lines, got: %v", lines)
	}

	var errResp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(errLine), &errResp); err != nil || errResp.Error == nil {
		t.Fatalf("expected error response, got %s (err=%v)", errLine, err)
	}
	if !strings.HasSuffix(errResp.Error.Message, "...") {
		t.Fatalf("expected truncated error message with '...' suffix, got %q", errResp.Error.Message)
	}

	var pingResp map[string]any
	if err := json.Unmarshal([]byte(pingLine), &pingResp); err != nil {
		t.Fatalf("unmarshal ping response: %v", err)
	}
	if pingResp["id"] != nil {
		t.Fatalf("expected null id fallback for oversized ping id, got %v", pingResp["id"])
	}
	if _, ok := pingResp["result"]; !ok {
		t.Fatalf("expected result field in ping response, got %s", pingLine)
	}
}
