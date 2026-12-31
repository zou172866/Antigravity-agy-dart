package hostapi

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/proc"
	"agy-dart/internal/utf8cap"
)

const (
	conversationAPIMethodGet      = "/product.v1.ConversationService/GetConversation"
	defaultConversationAPITimeout = 1500 * time.Millisecond
	maxConversationAPIResponse    = 256 * 1024
	defaultUnsupportedBackoff     = 60 * time.Second
)

var (
	ErrInvalidConvID  = errors.New("hostapi: invalid conversation id")
	ErrNonLoopback    = errors.New("hostapi: non-loopback address rejected")
	ErrNotConfigured  = errors.New("hostapi: conversation service not configured")
	ErrNotFound       = errors.New("hostapi: conversation not found")
	ErrUnsupportedAPI = errors.New("hostapi: conversation service unsupported")
)

const metaCacheMaxEntries = 64

type metaLRU struct {
	mu    sync.Mutex
	items map[identity.ConvID]*list.Element
	order *list.List
}

type lruEntry struct {
	key identity.ConvID
	val ConversationMeta
}

func newMetaLRU() *metaLRU {
	return &metaLRU{
		items: make(map[identity.ConvID]*list.Element, metaCacheMaxEntries),
		order: list.New(),
	}
}

func (l *metaLRU) get(k identity.ConvID) (ConversationMeta, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, ok := l.items[k]; ok {
		l.order.MoveToFront(el)
		return el.Value.(lruEntry).val, true
	}
	return ConversationMeta{}, false
}

func (l *metaLRU) put(k identity.ConvID, v ConversationMeta) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, ok := l.items[k]; ok {
		el.Value = lruEntry{key: k, val: v}
		l.order.MoveToFront(el)
		return
	}
	if l.order.Len() >= metaCacheMaxEntries {
		ent := l.order.Remove(l.order.Back()).(lruEntry)
		delete(l.items, ent.key)
	}
	el := l.order.PushFront(lruEntry{key: k, val: v})
	l.items[k] = el
}

type endpointBackoff struct {
	mu    sync.Mutex
	until map[string]time.Time
}

func newEndpointBackoff() *endpointBackoff {
	return &endpointBackoff{until: make(map[string]time.Time)}
}

func (b *endpointBackoff) isBackedOff(key string, now time.Time) bool {
	if key == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	exp, ok := b.until[key]
	if !ok {
		return false
	}
	if exp.After(now) {
		return true
	}
	delete(b.until, key)
	return false
}

func (b *endpointBackoff) mark(key string, now time.Time, d time.Duration) {
	if key == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.until) >= 64 {
		for k := range b.until {
			delete(b.until, k)
			break
		}
	}
	b.until[key] = now.Add(d)
}

func ParseLoopbackLSAddress(raw string) (hostHeader string, hostname string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 128 || strings.ContainsAny(trimmed, "/?#@\\ \t\r\n") {
		return "", "", false
	}
	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", "", false
	}
	lowerHost := strings.ToLower(host)
	if lowerHost != "127.0.0.1" && lowerHost != "localhost" && lowerHost != "::1" {
		return "", "", false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", "", false
	}
	if lowerHost == "::1" {
		return fmt.Sprintf("[::1]:%d", port), lowerHost, true
	}
	return fmt.Sprintf("%s:%d", lowerHost, port), lowerHost, true
}

func orderLoopbackIPs(host string, ips []net.IPAddr) []net.IP {
	seen := make(map[string]struct{}, len(ips))
	dedup := make([]net.IP, 0, len(ips))
	for _, entry := range ips {
		key := entry.IP.String()
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		dedup = append(dedup, entry.IP)
	}
	if !strings.EqualFold(host, "localhost") || len(dedup) < 2 {
		return dedup
	}
	ordered := make([]net.IP, 0, len(dedup))
	for _, ip := range dedup {
		if ip.To4() != nil {
			ordered = append(ordered, ip)
		}
	}
	for _, ip := range dedup {
		if ip.To4() == nil {
			ordered = append(ordered, ip)
		}
	}
	return ordered
}

func newLoopbackHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialCtx := ctx
			var cancel context.CancelFunc
			if timeout > 0 {
				dialCtx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, ErrNonLoopback
			}
			ips, err := net.DefaultResolver.LookupIPAddr(dialCtx, host)
			if err != nil {
				if dialCtx.Err() != nil {
					return nil, dialCtx.Err()
				}
				return nil, ErrNonLoopback
			}
			if len(ips) == 0 {
				return nil, ErrNonLoopback
			}
			for _, ip := range ips {
				if !ip.IP.IsLoopback() {
					return nil, ErrNonLoopback
				}
			}
			// Prefer IPv4 loopback on localhost while keeping all validated fallback targets
			// under one shared dial deadline (Transport.getConn strips request ctx deadline).
			for _, ip := range orderLoopbackIPs(host, ips) {
				conn, dialErr := dialer.DialContext(dialCtx, network, net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				err = dialErr
			}
			return nil, err
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

func (c *client) Metadata(ctx context.Context, convID identity.ConvID) (ConversationMeta, error) {
	return c.metadata(ctx, convID, true)
}

// FreshMetadata bypasses the panel's cache before an action that depends on live status.
func FreshMetadata(ctx context.Context, host Conversations, convID identity.ConvID) (ConversationMeta, error) {
	if c, ok := host.(*client); ok {
		return c.metadata(ctx, convID, false)
	}
	return host.Metadata(ctx, convID)
}

func (c *client) metadata(ctx context.Context, convID identity.ConvID, allowCached bool) (ConversationMeta, error) {
	safeID := identity.SanitizeConvID(string(convID))
	if safeID == "" {
		return ConversationMeta{}, ErrInvalidConvID
	}
	if allowCached {
		if cached, ok := c.lru.get(safeID); ok {
			return cached, nil
		}
	}

	var httpErr error
	if c.opts.LSAddress != "" && c.opts.CSRFToken != "" {
		hostHeader, _, ok := ParseLoopbackLSAddress(c.opts.LSAddress)
		if !ok {
			httpErr = ErrNonLoopback
		} else if !c.backoff.isBackedOff(strings.ToLower(hostHeader), time.Now()) {
			meta, err := c.getViaHTTP(ctx, hostHeader, safeID)
			if err == nil {
				c.lru.put(safeID, meta)
				return meta, nil
			}
			if errors.Is(err, ErrNotFound) {
				return ConversationMeta{}, err
			}
			if errors.Is(err, ErrUnsupportedAPI) {
				c.backoff.mark(strings.ToLower(hostHeader), time.Now(), defaultUnsupportedBackoff)
			}
			httpErr = err
		} else {
			httpErr = ErrUnsupportedAPI
		}
	} else {
		httpErr = ErrNotConfigured
	}

	if errors.Is(httpErr, ErrNonLoopback) {
		return ConversationMeta{}, httpErr
	}
	if c.opts.AgentAPIExe != "" || httpErr != nil {
		meta, err := c.getViaAgentAPI(ctx, safeID)
		if err == nil {
			c.lru.put(safeID, meta)
			return meta, nil
		}
		if httpErr != nil && !errors.Is(httpErr, ErrNotConfigured) {
			return ConversationMeta{}, fmt.Errorf("%w (agentapi fallback: %v)", httpErr, err)
		}
		return ConversationMeta{}, err
	}
	return ConversationMeta{}, httpErr
}

func (c *client) getViaHTTP(ctx context.Context, hostHeader string, safeID identity.ConvID) (ConversationMeta, error) {
	reqBody, _ := json.Marshal(map[string]string{"conversationId": string(safeID)})
	url := "http://" + hostHeader + conversationAPIMethodGet
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return ConversationMeta{}, err
	}
	req.Host = hostHeader
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("x-antigravity-csrf-token", c.opts.CSRFToken)

	hc := c.loopbackHTTPClient()
	resp, err := hc.Do(req)
	if err != nil {
		return ConversationMeta{}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxConversationAPIResponse+1))
	if err != nil {
		return ConversationMeta{}, err
	}
	if len(body) > maxConversationAPIResponse {
		return ConversationMeta{}, errors.New("hostapi: response too large")
	}

	if resp.StatusCode == http.StatusOK {
		return parseConversationMetaJSON(body, safeID)
	}

	var errPayload struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(body, &errPayload)
	code := strings.ToLower(strings.TrimSpace(errPayload.Code))
	if resp.StatusCode == http.StatusNotFound && code == "not_found" {
		return ConversationMeta{}, ErrNotFound
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed ||
		resp.StatusCode == http.StatusNotImplemented || code == "unimplemented" {
		return ConversationMeta{}, ErrUnsupportedAPI
	}
	return ConversationMeta{}, fmt.Errorf("hostapi: http %d (%s)", resp.StatusCode, code)
}

func parseConversationMetaJSON(data []byte, requestedID identity.ConvID) (ConversationMeta, error) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return ConversationMeta{}, errors.New("hostapi: invalid json response")
	}
	if raw["error"] != nil {
		return ConversationMeta{}, errors.New("hostapi: conversation lookup failed")
	}
	// Connect returns conversation. Agent API wraps the event in response.
	conv := raw
	if response, ok := raw["response"].(map[string]any); ok {
		conv, _ = response["conversationMetadata"].(map[string]any)
		if conv == nil {
			conv, _ = response["conversation_metadata"].(map[string]any)
		}
	} else if inner, ok := raw["conversation"].(map[string]any); ok {
		conv = inner
	}
	for _, key := range []string{"id", "conversationId", "conversation_id"} {
		if id := strFromMap(conv, key); id != "" && id != string(requestedID) {
			return ConversationMeta{}, errors.New("hostapi: conversation id mismatch")
		}
	}
	meta, _ := conv["metadata"].(map[string]any)
	ann, _ := conv["annotations"].(map[string]any)
	state, _ := conv["state"].(map[string]any)
	runState := firstNonEmpty(strFromMap(state, "runState"), strFromMap(state, "run_state"),
		strFromMap(conv, "runState"), strFromMap(conv, "run_state"))
	bags := []map[string]any{conv, meta, ann, state}
	killed := anyBoolFlag(bags, "killed")
	archived := anyBoolFlag(bags, "archived")
	hasDetails := len(meta) > 0 || len(ann) > 0 || len(state) > 0 || runState != "" || killed || archived
	if strFromMap(conv, "id") == "" && !hasDetails {
		return ConversationMeta{}, errors.New("hostapi: incomplete conversation response")
	}

	bag := identity.ExtractBag(conv)
	bag.ConversationID = string(requestedID)
	bag.IsBattleMode = bag.IsBattleMode || anyBoolFlag(bags, "isBattleMode", "is_battle_mode", "isBattleModeFork", "is_battle_mode_fork")
	bag.Subagent = bag.Subagent || anyBoolFlag(bags, "isSubagent", "is_subagent", "subagent") || anyPositiveNum(ann, state)

	return ConversationMeta{
		ID:                   requestedID,
		Title:                truncateStr(firstNonEmpty(strFromMap(ann, "title"), strFromMap(state, "summary")), 120),
		ProjectID:            firstNonEmpty(strFromMap(meta, "projectId"), strFromMap(meta, "project_id")),
		ParentConversationID: identity.ConvID(bag.ParentConversationID),
		RootConversationID:   identity.ConvID(bag.RootConversationID),
		IsBattleMode:         bag.IsBattleMode,
		IsSubagent:           identity.Classify(bag).Role == identity.Subagent,
		Killed:               killed,
		Archived:             archived,
		RunState:             runState,
		IsRunning:            runState == "RUN_STATE_RUNNING",
		IsCancelling:         runState == "RUN_STATE_CANCELLING",
		UpdateTime:           firstNonEmpty(strFromMap(state, "updateTime"), strFromMap(state, "update_time")),
	}, nil
}

func (c *client) agentAPICommand(subArgs []string, projectID string) (string, []string, []string) {
	env := os.Environ()
	if projectID != "" {
		env = append(env, "ANTIGRAVITY_PROJECT_ID="+projectID)
	}
	if c.opts.AgentAPIExe != "" {
		args := append([]string{"agentapi"}, subArgs...)
		return c.opts.AgentAPIExe, args, env
	}
	return "agentapi", subArgs, env
}

func (c *client) getViaAgentAPI(ctx context.Context, safeID identity.ConvID) (ConversationMeta, error) {
	bin, args, env := c.agentAPICommand([]string{"get-conversation-metadata", string(safeID)}, "")
	res, err := proc.Run(ctx, proc.Spec{
		Path:    bin,
		Args:    args,
		Env:     env,
		Timeout: c.opts.CommandTimeout,
	})
	if err != nil {
		return ConversationMeta{}, err
	}
	if res.ExitCode != 0 {
		return ConversationMeta{}, fmt.Errorf("hostapi: agentapi exit %d", res.ExitCode)
	}
	return parseConversationMetaJSON(res.Stdout.Bytes(), safeID)
}

func (c *client) Send(ctx context.Context, convID identity.ConvID, msg string, o SendOptions) error {
	safeID := identity.SanitizeConvID(string(convID))
	if safeID == "" {
		return ErrInvalidConvID
	}
	args := []string{"send-message"}
	if o.Title != "" {
		args = append(args, "--title", o.Title)
	}
	args = append(args, string(safeID), msg)
	bin, fullArgs, env := c.agentAPICommand(args, o.ProjectID)
	res, err := proc.Run(ctx, proc.Spec{
		Path:    bin,
		Args:    fullArgs,
		Env:     env,
		Timeout: c.opts.CommandTimeout,
	})
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("hostapi: send-message exit %d", res.ExitCode)
	}
	return nil
}

func (c *client) Start(ctx context.Context, msg string, o StartOptions) (identity.ConvID, error) {
	model := o.Model
	if model == "" {
		model = "flash"
	}
	args := []string{"new-conversation", "--model", model, msg}
	bin, fullArgs, env := c.agentAPICommand(args, o.ProjectID)
	res, err := proc.Run(ctx, proc.Spec{
		Path:    bin,
		Args:    fullArgs,
		Env:     env,
		Timeout: c.opts.CommandTimeout,
	})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("hostapi: new-conversation exit %d", res.ExitCode)
	}
	var out struct {
		ConversationID   string `json:"conversationId"`
		ConversationIDSn string `json:"conversation_id"`
		ID               string `json:"id"`
	}
	if len(bytes.TrimSpace(res.Stdout.Bytes())) > 0 {
		if err := json.Unmarshal(res.Stdout.Bytes(), &out); err != nil {
			return "", fmt.Errorf("hostapi: decode new-conversation output: %w", err)
		}
	}
	cid := identity.SanitizeConvID(firstNonEmpty(out.ConversationID, out.ConversationIDSn, out.ID))
	return cid, nil
}

func strFromMap(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func truncateStr(s string, maxLen int) string {
	return utf8cap.Truncate(s, maxLen)
}

func anyBoolFlag(bags []map[string]any, keys ...string) bool {
	for _, b := range bags {
		if b == nil {
			continue
		}
		for _, k := range keys {
			v, ok := b[k]
			if !ok {
				continue
			}
			if vb, ok := v.(bool); ok && vb {
				return true
			}
			if vn, ok := v.(float64); ok && vn == 1 {
				return true
			}
			if vs, ok := v.(string); ok && vs == "true" {
				return true
			}
		}
	}
	return false
}

func anyPositiveNum(bags ...map[string]any) bool {
	for _, b := range bags {
		if b == nil {
			continue
		}
		for _, k := range []string{"nestingDepth", "nesting_depth"} {
			if v, ok := b[k].(float64); ok && v > 0 {
				return true
			}
		}
	}
	return false
}
