package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"agy-dart/internal/proc"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/utf8cap"
)

const (
	MCPAppExtensionID = "io.modelcontextprotocol/ui"
	MCPAppMIMEType    = "text/html;profile=mcp-app"
	DefaultProtoVer   = "2025-03-26"
)

var supportedProtocolVersions = map[string]bool{
	"2025-11-25": true,
	"2025-06-18": true,
	"2025-03-26": true,
	"2024-11-05": true,
}

type Schema struct {
	Compact         json.RawMessage
	Full            json.RawMessage
	FullDescription string // Optional replacement for Tool.Description in the full profile.
	Annotations     json.RawMessage
}

type UIResource struct {
	ResourceURI string
}

type Tool struct {
	Name        string
	Description string
	Schema      Schema
	UI          *UIResource
	Timeout     time.Duration
	Call        func(ctx context.Context, c Call) Reply
}

type Meta struct {
	ConversationID       string
	RootConversationID   string
	ParentConversationID string
	SessionID            string
}

// SessionCandidates keeps the two MCP processes aligned with the hook owner.
// A root or parent is a fallback, not a substitute for a known child.
func (m Meta) SessionCandidates() []string {
	return []string{m.ConversationID, m.SessionID, m.RootConversationID, m.ParentConversationID}
}

func SessionEnvKeys() []string {
	return []string{"ANTIGRAVITY_CONVERSATION_ID", "CONVERSATION_ID", "ANTIGRAVITY_ROOT_CONVERSATION_ID", "ANTIGRAVITY_PARENT_CONVERSATION_ID"}
}

type Call struct {
	Args       json.RawMessage
	Meta       Meta
	Session    *Session
	TextBudget utf8cap.Budget // Escaped text bytes available to Fit, when known.
	wire       *replyWire
}

type Resource struct {
	URI         string
	Name        string
	Description string
	MIME        string
	Meta        json.RawMessage
	Read        func() ([]byte, error)
	UIOnly      bool
}

type SchemaCompat uint8

const (
	SchemaCompatStandard SchemaCompat = iota
	SchemaCompatMinimal
)

type Options struct {
	Name         string
	Version      string
	Instructions string
	Profile      Profile
	SchemaCompat SchemaCompat
	Tools        []Tool
	Resources    []Resource
	WireCap      int
}

type outboundMsg struct {
	payload          frame
	useContentLength bool
}

type pendingRootsReq struct {
	ch chan rootsResult
}

type rootsResult struct {
	roots []string
	err   error
}

type Session struct {
	mu             sync.Mutex
	supportsUI     bool
	supportsRoots  bool
	initRoots      []string
	rootsEpoch     uint64
	lastContentLen bool
	stdinEnded     bool
	nextReqSeq     uint64
	pendingRoots   map[string]*pendingRootsReq
	resumeBarrier  chan struct{}
	sendFn         func(outboundMsg) bool
}

func (s *Session) swapResumeBarrier(next chan struct{}) chan struct{} {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	prev := s.resumeBarrier
	s.resumeBarrier = next
	s.mu.Unlock()
	return prev
}

func (s *Session) currentResumeBarrier() chan struct{} {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	cur := s.resumeBarrier
	s.mu.Unlock()
	return cur
}

func newSession(sendFn func(outboundMsg) bool) *Session {
	return &Session{
		pendingRoots: make(map[string]*pendingRootsReq),
		sendFn:       sendFn,
	}
}

func (s *Session) SupportsUI() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.supportsUI
}

func (s *Session) SupportsRoots() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.supportsRoots
}

func (s *Session) InitRoots() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.initRoots...)
}

func (s *Session) handleRootsListChanged() {
	if s == nil {
		return
	}
	s.mu.Lock()
	ended := s.stdinEnded
	if !ended {
		s.supportsRoots = true
		s.initRoots = nil
	}
	s.mu.Unlock()
	if ended {
		return
	}
	atomic.AddUint64(&s.rootsEpoch, 1)
	s.cancelPendingRoots(errors.New("roots_changed"))
}

func (s *Session) RootsEpoch() uint64 {
	if s == nil {
		return 0
	}
	return atomic.LoadUint64(&s.rootsEpoch)
}

func (s *Session) ListRoots(ctx context.Context) ([]string, error) {
	if s == nil {
		return nil, errors.New("mcp session closed")
	}
	s.mu.Lock()
	if s.stdinEnded || s.sendFn == nil {
		s.mu.Unlock()
		return nil, errors.New("mcp session closed")
	}
	seq := atomic.AddUint64(&s.nextReqSeq, 1)
	reqID := fmt.Sprintf("agy-roots-%d", seq)
	useCL := s.lastContentLen
	ch := make(chan rootsResult, 1)
	s.pendingRoots[reqID] = &pendingRootsReq{ch: ch}
	s.mu.Unlock()

	reqPayload, err := encodeControl(map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"method":  "roots/list",
	})
	if err != nil {
		s.mu.Lock()
		delete(s.pendingRoots, reqID)
		s.mu.Unlock()
		return nil, err
	}
	if !s.sendFn(outboundMsg{payload: reqPayload, useContentLength: useCL}) {
		s.mu.Lock()
		delete(s.pendingRoots, reqID)
		s.mu.Unlock()
		return nil, errors.New("mcp writer closed")
	}

	select {
	case res := <-ch:
		return res.roots, res.err
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.pendingRoots, reqID)
		s.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (s *Session) resolvePending(idKey string, rawMsg map[string]json.RawMessage) bool {
	s.mu.Lock()
	pending, ok := s.pendingRoots[idKey]
	if ok {
		delete(s.pendingRoots, idKey)
	}
	s.mu.Unlock()
	if !ok {
		return false
	}

	if errRaw, hasErr := rawMsg["error"]; hasErr {
		var rpcErr struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(errRaw, &rpcErr)
		pending.ch <- rootsResult{err: fmt.Errorf("roots/list error %d: %s", rpcErr.Code, rpcErr.Message)}
		return true
	}

	var res struct {
		Roots []struct {
			URI  string `json:"uri"`
			Path string `json:"path"`
		} `json:"roots"`
	}
	if resRaw, hasRes := rawMsg["result"]; hasRes {
		_ = json.Unmarshal(resRaw, &res)
	}
	out := make([]string, 0, len(res.Roots))
	for _, r := range res.Roots {
		if r.URI != "" {
			out = append(out, r.URI)
		} else if r.Path != "" {
			out = append(out, r.Path)
		}
	}
	pending.ch <- rootsResult{roots: out}
	return true
}

func (s *Session) cancelPendingRoots(err error) {
	s.mu.Lock()
	for k, p := range s.pendingRoots {
		delete(s.pendingRoots, k)
		p.ch <- rootsResult{err: err}
	}
	s.mu.Unlock()
}

func (s *Session) cancelAllPending(err error) {
	s.mu.Lock()
	s.stdinEnded = true
	for k, p := range s.pendingRoots {
		delete(s.pendingRoots, k)
		p.ch <- rootsResult{err: err}
	}
	s.mu.Unlock()
}

type Server struct {
	opts      Options
	tools     map[string]Tool
	toolNames []string
	resources map[string]Resource
}

func NewServer(opts Options) *Server {
	if opts.WireCap <= 0 {
		opts.WireCap = DefaultWireCap
	}
	tools := make(map[string]Tool, len(opts.Tools))
	names := make([]string, 0, len(opts.Tools))
	for _, t := range opts.Tools {
		tools[t.Name] = t
		names = append(names, t.Name)
	}
	sort.Strings(names)
	resMap := make(map[string]Resource, len(opts.Resources))
	for _, r := range opts.Resources {
		resMap[r.URI] = r
	}
	return &Server{
		opts:      opts,
		tools:     tools,
		toolNames: names,
		resources: resMap,
	}
}

func Serve(ctx context.Context, stdio proc.Stdio, opts Options) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := NewServer(opts)
	return srv.ServeStream(ctx, stdio.In, stdio.Out)
}

func (s *Server) ServeStream(ctx context.Context, in io.Reader, out io.Writer) int {
	outCh := make(chan outboundMsg, 64)
	var writerDone sync.WaitGroup
	writerDone.Add(1)
	go func() {
		defer writerDone.Done()
		for msg := range outCh {
			_ = writeFramed(out, msg.payload, msg.useContentLength)
		}
	}()

	var sendMu sync.Mutex
	sendClosed := false
	send := func(msg outboundMsg) bool {
		sendMu.Lock()
		defer sendMu.Unlock()
		if sendClosed {
			return false
		}
		select {
		case outCh <- msg:
			return true
		case <-ctx.Done():
			return false
		}
	}

	sess := newSession(send)
	fr := newFramer(in)

	type readItem struct {
		msg   []byte
		useCL bool
		err   error
	}
	readCh := make(chan readItem, 16)
	readDone := make(chan struct{})
	defer close(readDone)
	// Caller owns in; closing readDone unblocks sends if Serve exits on ctx cancel while stdin remains open.
	go func() {
		defer close(readCh)
		for {
			m, useCL, err := fr.Next()
			select {
			case readCh <- readItem{msg: m, useCL: useCL, err: err}:
			case <-readDone:
				return
			}
			if err != nil && err != io.EOF {
				if fe, ok := err.(*framingErr); ok && !fe.fatal {
					continue
				}
				return
			}
			if err == io.EOF {
				return
			}
		}
	}()

	const maxInFlight = 64
	sem := make(chan struct{}, maxInFlight)
	var inFlight sync.WaitGroup
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case item, ok := <-readCh:
			if !ok {
				break loop
			}
			if item.err != nil {
				if fe, isFE := item.err.(*framingErr); isFE {
					errFrame := s.makeErrorFrame(json.RawMessage("null"), fe.code, fe.message)
					send(outboundMsg{payload: errFrame, useContentLength: fe.useContentLength})
					if fe.fatal {
						break loop
					}
					continue
				}
				if item.err == io.EOF {
					break loop
				}
				break loop
			}

			sess.mu.Lock()
			sess.lastContentLen = item.useCL
			sess.mu.Unlock()

			s.dispatchRaw(ctx, sess, item.msg, item.useCL, send, &inFlight, sem)
		}
	}

	sess.cancelAllPending(errors.New("stdin closed"))
	inFlight.Wait()

	sendMu.Lock()
	sendClosed = true
	close(outCh)
	sendMu.Unlock()
	writerDone.Wait()
	return 0
}

func tryDeliverPendingResponse(sess *Session, obj map[string]json.RawMessage) bool {
	idRaw, hasID := obj["id"]
	_, hasMethod := obj["method"]
	_, hasResult := obj["result"]
	_, hasErr := obj["error"]
	if !hasID || hasMethod || (!hasResult && !hasErr) {
		return false
	}
	var idStr string
	if json.Unmarshal(idRaw, &idStr) != nil {
		idStr = string(bytes.TrimSpace(idRaw))
	}
	sess.resolvePending(idStr, obj)
	return true
}

func extractMethod(obj map[string]json.RawMessage) (method string, hasID bool) {
	idRaw, ok := obj["id"]
	hasID = ok && len(bytes.TrimSpace(idRaw)) > 0
	methodRaw, hasMethod := obj["method"]
	if !hasMethod {
		return "", hasID
	}
	if err := json.Unmarshal(methodRaw, &method); err != nil {
		return "", hasID
	}
	return method, hasID
}

func extractToolCallName(obj map[string]json.RawMessage) string {
	paramsRaw, ok := obj["params"]
	if !ok {
		return ""
	}
	var params struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(paramsRaw, &params) != nil {
		return ""
	}
	return params.Name
}

func (s *Server) dispatchRaw(ctx context.Context, sess *Session, raw []byte, useCL bool, send func(outboundMsg) bool, inFlight *sync.WaitGroup, sem chan struct{}) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return
	}

	if trimmed[0] == '{' {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			send(outboundMsg{payload: s.makeErrorFrame(json.RawMessage("null"), -32700, "Parse error"), useContentLength: useCL})
			return
		}
		if tryDeliverPendingResponse(sess, obj) {
			return
		}
		method, hasID := extractMethod(obj)
		if !hasID && method == "notifications/roots/list_changed" {
			sess.handleRootsListChanged()
			return
		}
		if hasID && method == "initialize" {
			if resp := s.handleMessage(ctx, sess, trimmed); resp != nil {
				send(outboundMsg{payload: resp, useContentLength: useCL})
			}
			return
		}

		var waitBarrier, deferBarrier chan struct{}
		if hasID && method == "tools/call" {
			switch extractToolCallName(obj) {
			case "ctx_resume":
				deferBarrier = make(chan struct{})
				waitBarrier = sess.swapResumeBarrier(deferBarrier)
			case "ctx_search", "ctx_batch", "ctx_stats":
				waitBarrier = sess.currentResumeBarrier()
			}
		}

		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			if deferBarrier != nil {
				close(deferBarrier)
			}
			return
		}
		inFlight.Add(1)
		go func() {
			defer func() {
				if deferBarrier != nil {
					close(deferBarrier)
				}
				<-sem
				inFlight.Done()
			}()
			if waitBarrier != nil {
				select {
				case <-waitBarrier:
				case <-ctx.Done():
					return
				}
			}
			if resp := s.handleMessage(ctx, sess, trimmed); resp != nil {
				send(outboundMsg{payload: resp, useContentLength: useCL})
			}
		}()
		return
	}

	if trimmed[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			send(outboundMsg{payload: s.makeErrorFrame(json.RawMessage("null"), -32700, "Parse error"), useContentLength: useCL})
			return
		}
		if len(batch) == 0 {
			send(outboundMsg{payload: s.makeErrorFrame(json.RawMessage("null"), -32600, "Invalid Request: empty batch"), useContentLength: useCL})
			return
		}
		// Run control items (pending responses, notifications/roots/list_changed, initialize)
		// synchronously on the read loop before returning so subsequent frames cannot outrun them.
		type batchSlot struct {
			item json.RawMessage
			done bool
			resp frame
		}
		slots := make([]batchSlot, len(batch))
		hasAsync := false
		var batchHasResume, batchNeedsBarrier bool
		for i, item := range batch {
			slots[i].item = item
			itemTrim := bytes.TrimSpace(item)
			if len(itemTrim) > 0 && itemTrim[0] == '{' {
				var obj map[string]json.RawMessage
				if json.Unmarshal(itemTrim, &obj) == nil {
					if tryDeliverPendingResponse(sess, obj) {
						slots[i].done = true
						continue
					}
					method, hasID := extractMethod(obj)
					if !hasID && method == "notifications/roots/list_changed" {
						sess.handleRootsListChanged()
						slots[i].done = true
						continue
					}
					if hasID && method == "initialize" {
						slots[i].resp = s.handleMessage(ctx, sess, itemTrim)
						slots[i].done = true
						continue
					}
					if hasID && method == "tools/call" {
						switch extractToolCallName(obj) {
						case "ctx_resume":
							batchHasResume = true
						case "ctx_search", "ctx_batch", "ctx_stats":
							batchNeedsBarrier = true
						}
					}
				}
			}
			hasAsync = true
		}
		emitBatchResps := func() {
			resps := make([]json.RawMessage, 0, len(slots))
			for _, sl := range slots {
				if sl.resp != nil {
					resps = append(resps, json.RawMessage(sl.resp))
				}
			}
			if len(resps) > 0 {
				if b, err := encodeControl(resps); err == nil {
					send(outboundMsg{payload: b, useContentLength: useCL})
				}
			}
		}
		if !hasAsync {
			emitBatchResps()
			return
		}
		var waitBarrier, deferBarrier chan struct{}
		if batchHasResume {
			deferBarrier = make(chan struct{})
			waitBarrier = sess.swapResumeBarrier(deferBarrier)
		} else if batchNeedsBarrier {
			waitBarrier = sess.currentResumeBarrier()
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			if deferBarrier != nil {
				close(deferBarrier)
			}
			return
		}
		inFlight.Add(1)
		go func() {
			defer func() {
				if deferBarrier != nil {
					close(deferBarrier)
				}
				<-sem
				inFlight.Done()
			}()
			if waitBarrier != nil {
				select {
				case <-waitBarrier:
				case <-ctx.Done():
					return
				}
			}
			for i := range slots {
				if slots[i].done {
					continue
				}
				slots[i].resp = s.handleMessage(ctx, sess, slots[i].item)
			}
			emitBatchResps()
		}()
		return
	}

	if !json.Valid(trimmed) {
		send(outboundMsg{payload: s.makeErrorFrame(json.RawMessage("null"), -32700, "Parse error"), useContentLength: useCL})
		return
	}
	send(outboundMsg{payload: s.makeErrorFrame(json.RawMessage("null"), -32600, "Invalid Request"), useContentLength: useCL})
}

func (s *Server) handleMessage(ctx context.Context, sess *Session, raw []byte) frame {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return s.makeErrorFrame(json.RawMessage("null"), -32600, "Invalid Request")
	}
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(trimmed, &msg); err != nil {
		return s.makeErrorFrame(json.RawMessage("null"), -32600, "Invalid Request")
	}

	hasID := len(bytes.TrimSpace(msg.ID)) > 0
	if !hasID {
		if msg.Method == "notifications/roots/list_changed" {
			sess.handleRootsListChanged()
		}
		return nil
	}
	if msg.Method == "" {
		return s.makeErrorFrame(msg.ID, -32600, "Invalid Request: missing method")
	}

	switch msg.Method {
	case "initialize":
		return s.handleInitialize(sess, msg.ID, msg.Params)
	case "ping":
		return s.makeResultFrame(msg.ID, map[string]any{})
	case "tools/list":
		return s.handleToolsList(sess, msg.ID)
	case "resources/list":
		return s.handleResourcesList(sess, msg.ID)
	case "resources/read":
		return s.handleResourcesRead(msg.ID, msg.Params)
	case "resources/templates/list":
		return s.makeResultFrame(msg.ID, map[string]any{"resourceTemplates": []any{}})
	case "prompts/list":
		return s.makeResultFrame(msg.ID, map[string]any{"prompts": []any{}})
	case "tools/call":
		return s.handleToolsCall(ctx, sess, msg.ID, msg.Params)
	default:
		return s.makeErrorFrame(msg.ID, -32601, "Method not found: "+truncateReflected(msg.Method, 128))
	}
}

func (s *Server) handleInitialize(sess *Session, id json.RawMessage, paramsRaw json.RawMessage) frame {
	var params struct {
		ProtocolVersion  string `json:"protocolVersion"`
		RootURI          string `json:"rootUri"`
		RootPath         string `json:"rootPath"`
		WorkspaceFolders []struct {
			URI  string `json:"uri"`
			Path string `json:"path"`
		} `json:"workspaceFolders"`
		Capabilities struct {
			Roots      json.RawMessage `json:"roots"`
			Extensions map[string]struct {
				MimeTypes []string `json:"mimeTypes"`
			} `json:"extensions"`
		} `json:"capabilities"`
	}
	if len(paramsRaw) > 0 {
		_ = json.Unmarshal(paramsRaw, &params)
	}

	uiOK := false
	if ext, ok := params.Capabilities.Extensions[MCPAppExtensionID]; ok {
		for _, m := range ext.MimeTypes {
			if strings.EqualFold(strings.TrimSpace(m), MCPAppMIMEType) {
				uiOK = true
				break
			}
		}
	}
	rootsOK := len(bytes.TrimSpace(params.Capabilities.Roots)) > 0 && !bytes.Equal(bytes.TrimSpace(params.Capabilities.Roots), []byte("null"))

	var initRoots []string
	for _, wf := range params.WorkspaceFolders {
		if wf.URI != "" {
			initRoots = append(initRoots, wf.URI)
		} else if wf.Path != "" {
			initRoots = append(initRoots, wf.Path)
		}
	}
	if params.RootURI != "" {
		initRoots = append(initRoots, params.RootURI)
	}
	if params.RootPath != "" {
		initRoots = append(initRoots, params.RootPath)
	}

	sess.mu.Lock()
	sess.supportsUI = uiOK
	sess.supportsRoots = rootsOK
	sess.initRoots = initRoots
	sess.mu.Unlock()

	proto := DefaultProtoVer
	reqProto := strings.TrimSpace(params.ProtocolVersion)
	if supportedProtocolVersions[reqProto] {
		proto = reqProto
	}

	caps := map[string]any{"tools": map[string]any{}}
	if uiOK {
		caps["resources"] = map[string]any{}
		caps["extensions"] = map[string]any{MCPAppExtensionID: map[string]any{}}
	}

	res := map[string]any{
		"protocolVersion": proto,
		"capabilities":    caps,
		"serverInfo": map[string]any{
			"name":    s.opts.Name,
			"version": s.opts.Version,
		},
	}
	if s.opts.Instructions != "" {
		res["instructions"] = s.opts.Instructions
	}
	return s.makeResultFrame(id, res)
}

func (s *Server) handleToolsList(sess *Session, id json.RawMessage) frame {
	uiOK := sess.SupportsUI()
	defs := make([]any, 0, len(s.toolNames))
	for _, name := range s.toolNames {
		t := s.tools[name]
		var schemaObj any
		rawSchema := t.Schema.Compact
		if s.opts.Profile == Full && len(t.Schema.Full) > 0 {
			rawSchema = t.Schema.Full
		}
		if len(rawSchema) > 0 {
			_ = json.Unmarshal(rawSchema, &schemaObj)
		}
		if schemaObj == nil {
			schemaObj = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		if s.opts.SchemaCompat == SchemaCompatMinimal {
			schemaObj = stripMinimalSchemaConstraints(schemaObj)
		}
		def := map[string]any{
			"name":        t.Name,
			"inputSchema": schemaObj,
		}
		description := t.Description
		if s.opts.Profile == Full && t.Schema.FullDescription != "" {
			description = t.Schema.FullDescription
		}
		if description != "" {
			def["description"] = description
		}
		if s.opts.Profile == Full && len(t.Schema.Annotations) > 0 {
			var ann any
			if json.Unmarshal(t.Schema.Annotations, &ann) == nil && ann != nil {
				def["annotations"] = ann
			}
		}
		if uiOK && t.UI != nil && t.UI.ResourceURI != "" {
			def["_meta"] = map[string]any{
				"ui": map[string]any{"resourceUri": t.UI.ResourceURI},
			}
		}
		defs = append(defs, def)
	}

	if len(id) == 0 || len(id)+1 > s.wireCap() {
		id = json.RawMessage("null")
	}
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(id),
		"result":  map[string]any{"tools": defs},
	}
	b, err := stablejson.Marshal(payload)
	if err != nil {
		return s.makeErrorFrame(id, -32603, err.Error())
	}
	return frame(b)
}

var minimalStripKeywords = map[string]bool{
	"minimum":              true,
	"maximum":              true,
	"minItems":             true,
	"maxItems":             true,
	"minLength":            true,
	"maxLength":            true,
	"additionalProperties": true,
}

func stripMinimalSchemaConstraints(v any) any {
	switch node := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(node))
		for k, val := range node {
			if minimalStripKeywords[k] {
				continue
			}
			if k == "properties" {
				if props, ok := val.(map[string]any); ok {
					cleanProps := make(map[string]any, len(props))
					for pk, pv := range props {
						cleanProps[pk] = stripMinimalSchemaConstraints(pv)
					}
					out[k] = cleanProps
					continue
				}
			}
			out[k] = stripMinimalSchemaConstraints(val)
		}
		return out
	case []any:
		out := make([]any, len(node))
		for i, item := range node {
			out[i] = stripMinimalSchemaConstraints(item)
		}
		return out
	default:
		return v
	}
}

func (s *Server) handleResourcesList(sess *Session, id json.RawMessage) frame {
	uiOK := sess.SupportsUI()
	uris := make([]string, 0, len(s.resources))
	for uri := range s.resources {
		uris = append(uris, uri)
	}
	sort.Strings(uris)

	list := make([]map[string]any, 0, len(uris))
	for _, uri := range uris {
		r := s.resources[uri]
		if r.UIOnly && !uiOK {
			continue
		}
		item := map[string]any{
			"uri":      r.URI,
			"name":     r.Name,
			"mimeType": r.MIME,
		}
		if r.Description != "" {
			item["description"] = r.Description
		}
		if len(r.Meta) > 0 {
			item["_meta"] = r.Meta
		}
		list = append(list, item)
	}
	return s.makeResultFrame(id, map[string]any{"resources": list})
}

func (s *Server) handleResourcesRead(id json.RawMessage, paramsRaw json.RawMessage) frame {
	var params struct {
		URI string `json:"uri"`
	}
	if len(paramsRaw) > 0 {
		_ = json.Unmarshal(paramsRaw, &params)
	}
	uri := strings.TrimSpace(params.URI)
	if uri == "" {
		return s.makeErrorFrame(id, -32602, "Invalid params: 'uri' is required")
	}
	r, ok := s.resources[uri]
	if !ok || r.Read == nil {
		return s.makeErrorFrame(id, -32002, "Resource not found: "+truncateReflected(uri, 128))
	}
	data, err := r.Read()
	if err != nil {
		return s.makeErrorFrame(id, -32603, "Failed to read resource: "+err.Error())
	}
	item := map[string]any{
		"uri":      r.URI,
		"mimeType": r.MIME,
		"text":     string(data),
	}
	if len(r.Meta) > 0 {
		item["_meta"] = r.Meta
	}
	// UI resources are bounded by the caller (<=2 MiB) and must bypass the 8.8 KB tool wire cap.
	return s.makeUncappedResultFrame(id, map[string]any{"contents": []any{item}})
}

func (s *Server) handleToolsCall(ctx context.Context, sess *Session, id json.RawMessage, paramsRaw json.RawMessage) frame {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		SessionID string          `json:"sessionId"`
		Meta      struct {
			ConversationID       string `json:"conversationId"`
			RootConversationID   string `json:"rootConversationId"`
			ParentConversationID string `json:"parentConversationId"`
			SessionID            string `json:"sessionId"`
		} `json:"_meta"`
	}
	if len(paramsRaw) > 0 {
		if err := json.Unmarshal(paramsRaw, &params); err != nil {
			return s.makeErrorFrame(id, -32602, "Invalid params")
		}
	}
	tool, ok := s.tools[params.Name]
	if !ok {
		return s.makeErrorFrame(id, -32602, "Unknown tool: "+truncateReflected(params.Name, 128))
	}

	args, err := normalizeToolArgs(params.Arguments)
	if err != nil {
		return s.makeErrorFrame(id, -32602, err.Error())
	}

	callCtx := ctx
	if tool.Timeout > 0 {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(ctx, tool.Timeout)
		defer cancel()
	}

	sid := params.Meta.SessionID
	if sid == "" {
		sid = params.SessionID
	}
	call := newWireCall(id, s.opts.WireCap)
	call.Args = args
	call.Session = sess
	call.Meta = Meta{
		ConversationID:       params.Meta.ConversationID,
		RootConversationID:   params.Meta.RootConversationID,
		ParentConversationID: params.Meta.ParentConversationID,
		SessionID:            sid,
	}

	reply := tool.Call(callCtx, call)
	if reply == nil {
		reply = Text("")
	}
	if ready, ok := reply.(*preparedReply); ok && ready.wire == call.wire {
		return ready.frame
	}
	result, _ := call.encodeBounded(reply)
	return result
}

func normalizeToolArgs(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage(`{}`), nil
	}
	if trimmed[0] == '{' {
		return trimmed, nil
	}
	if trimmed[0] == '"' {
		var str string
		if err := json.Unmarshal(trimmed, &str); err != nil {
			return nil, errors.New("Invalid params: 'arguments' string is not valid JSON")
		}
		inner := bytes.TrimSpace([]byte(str))
		if len(inner) == 0 || inner[0] != '{' || !json.Valid(inner) {
			return nil, errors.New("Invalid params: 'arguments' must decode to a JSON object")
		}
		return json.RawMessage(inner), nil
	}
	return nil, errors.New("Invalid params: 'arguments' must be a JSON object")
}

func (s *Server) wireCap() int {
	if s != nil && s.opts.WireCap > 0 {
		return s.opts.WireCap
	}
	return DefaultWireCap
}

func truncateReflected(s string, maxBytes int) string {
	s = utf8cap.WellFormed(s)
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 3 {
		return utf8cap.Truncate(s, maxBytes)
	}
	return utf8cap.Truncate(s, maxBytes-3) + "..."
}

func (s *Server) makeUncappedResultFrame(id json.RawMessage, result any) frame {
	if len(id) == 0 || len(id)+1 > s.wireCap() {
		id = json.RawMessage("null")
	}
	b, err := encodeControl(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(id),
		"result":  result,
	})
	if err != nil {
		return s.makeErrorFrame(id, -32603, err.Error())
	}
	return b
}

func (s *Server) makeResultFrame(id json.RawMessage, result any) frame {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	capBytes := s.wireCap()
	b, err := encodeControl(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(id),
		"result":  result,
	})
	if err != nil {
		return s.makeErrorFrame(id, -32603, err.Error())
	}
	if len(b)+1 <= capBytes {
		return b
	}
	b, err = encodeControl(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage("null"),
		"result":  result,
	})
	if err == nil && len(b)+1 <= capBytes {
		return b
	}
	return s.makeErrorFrame(json.RawMessage("null"), -32603, "response exceeds wire cap")
}

func (s *Server) makeErrorFrame(id json.RawMessage, code int, message string) frame {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	capBytes := s.wireCap()
	message = utf8cap.WellFormed(message)

	marshalErr := func(useID json.RawMessage, msg string) (frame, error) {
		return encodeControl(map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(useID),
			"error": map[string]any{
				"code":    code,
				"message": msg,
			},
		})
	}

	if b, err := marshalErr(id, message); err == nil && len(b)+1 <= capBytes {
		return b
	}

	useID := json.RawMessage("null")
	msgBudget := 0
	if emptyWithID, err := marshalErr(id, ""); err == nil && len(emptyWithID)+1 <= capBytes {
		useID = id
		msgBudget = capBytes - len(emptyWithID) - 1
	} else if emptyWithNull, err := marshalErr(useID, ""); err == nil && len(emptyWithNull)+1 <= capBytes {
		msgBudget = capBytes - len(emptyWithNull) - 1
	}
	if msgBudget < 0 {
		msgBudget = 0
	}

	truncated := utf8cap.TruncateEscaped(message, utf8cap.Budget(msgBudget))
	if b, err := marshalErr(useID, truncated); err == nil && len(b)+1 <= capBytes {
		return b
	}
	fallback, _ := marshalErr(json.RawMessage("null"), "")
	return fallback
}
