package notify

import (
	"agy-dart/internal/lazyre"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const (
	DefaultBarkURL        = "https://api.day.app"
	DefaultNtfyURL        = "https://ntfy.sh"
	DefaultTelegramOrigin = "https://api.telegram.org"
	maxURLLength          = 512
	maxResponseBodyBytes  = 4096
)

type Channel string

const (
	ChannelWebhook  Channel = "webhook"
	ChannelTelegram Channel = "telegram"
	ChannelFeishu   Channel = "feishu"
	ChannelDingTalk Channel = "dingtalk"
	ChannelBark     Channel = "bark"
	ChannelNtfy     Channel = "ntfy"
)

type RemoteConfig struct {
	Enabled     bool
	Channel     Channel
	URL         string
	Token       string
	Target      string
	Events      []EventKind
	CooldownSec int
	TimeoutMs   int
}

type Remote interface {
	Send(ctx context.Context, m Message) error
	TestSend(ctx context.Context) error
	State() BreakerState
}

type remoteNotifier struct {
	cfg     RemoteConfig
	limiter *Limiter
	client  *http.Client
	allow   bool
}

func NewRemote(cfg RemoteConfig, allowPrivateForTest bool) Remote {
	return NewRemoteWithOptions(cfg, allowPrivateForTest, nil, nil)
}

func NewRemoteWithOptions(cfg RemoteConfig, allowPrivateForTest bool, tlsCfg *tls.Config, lim *Limiter) Remote {
	if cfg.Channel == "" {
		cfg.Channel = ChannelWebhook
	}
	if len(cfg.Events) == 0 {
		cfg.Events = []EventKind{EventStall, EventSafetyMonitor, EventWatermarkCritical, EventKeepaliveExhausted}
	}
	if lim == nil {
		lim = NewLimiter()
	}
	timeout := clampDurationMs(cfg.TimeoutMs, MinTimeoutMs, MaxTimeoutMs, DefaultTimeoutMs)
	transport := &http.Transport{
		DialContext: security.Dial(security.NetPolicy{
			AllowPrivate: allowPrivateForTest,
			Timeout:      timeout,
		}),
		TLSClientConfig: tlsCfg,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirects are blocked")
		},
	}
	return &remoteNotifier{
		cfg:     cfg,
		limiter: lim,
		client:  client,
		allow:   allowPrivateForTest,
	}
}

func (r *remoteNotifier) State() BreakerState {
	return r.limiter.State()
}

func (r *remoteNotifier) Send(ctx context.Context, m Message) error {
	return r.dispatch(ctx, m, false)
}

func (r *remoteNotifier) TestSend(ctx context.Context) error {
	return r.dispatch(ctx, Message{
		Event:    EventTest,
		Severity: "info",
		Title:    "Test Alert",
	}, true)
}

func (r *remoteNotifier) dispatch(ctx context.Context, m Message, isTest bool) error {
	if !isTest {
		if !r.cfg.Enabled {
			return ErrDisabled
		}
		ev := m.Event
		if ev == "" {
			ev = EventStall
		}
		if !containsEvent(r.cfg.Events, ev) {
			return ErrUnsubscribed
		}
	}
	if !isChannelConfigComplete(r.cfg) {
		return ErrNotConfigured
	}

	now := r.limiter.now()
	payload := BuildSanitizedPayload(m, now, isTest)
	req, err := BuildChannelRequest(ctx, r.cfg.Channel, r.cfg, payload, now)
	if err != nil {
		return fmt.Errorf("notify: invalid request: %w", err)
	}
	if err := validateHTTPSURL(req.URL, r.allow); err != nil {
		return err
	}

	cooldown := clampDurationSec(r.cfg.CooldownSec, MinCooldownSec, MaxCooldownSec, DefaultCooldownSec)
	release, err := r.limiter.acquire(payload.Event, string(m.Conv), cooldown, isTest)
	if err != nil {
		return err
	}

	resp, doErr := r.client.Do(req)
	if doErr != nil {
		msg := sanitizeRemoteError(doErr)
		release(false, msg)
		return errors.New(msg)
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	bodyText := string(bodyBytes)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
		release(false, msg)
		return errors.New(msg)
	}
	if err := validateChannelResponseBody(r.cfg.Channel, resp.StatusCode, bodyText); err != nil {
		msg := sanitizeRemoteError(err)
		release(false, msg)
		return errors.New(msg)
	}

	release(true, "")
	return nil
}

func containsEvent(list []EventKind, ev EventKind) bool {
	for _, item := range list {
		if item == ev {
			return true
		}
	}
	return false
}

func isChannelConfigComplete(cfg RemoteConfig) bool {
	switch cfg.Channel {
	case ChannelWebhook, ChannelFeishu, ChannelDingTalk:
		return strings.TrimSpace(cfg.URL) != ""
	case ChannelTelegram:
		return strings.TrimSpace(cfg.Token) != "" && strings.TrimSpace(cfg.Target) != ""
	case ChannelBark:
		return strings.TrimSpace(cfg.Token) != ""
	case ChannelNtfy:
		return strings.TrimSpace(cfg.Target) != ""
	default:
		return false
	}
}

var (
	telegramTokenRE  = lazyre.New(`^\d{5,16}:[A-Za-z0-9_-]{20,128}$`)
	telegramChatIDRE = lazyre.New(`^(?:-?\d{4,20}|@[A-Za-z0-9_]{5,64})$`)
	barkKeyRE        = lazyre.New(`^[A-Za-z0-9_-]{6,128}$`)
	ntfyTopicRE      = lazyre.New(`^[A-Za-z0-9._-]{1,64}$`)
	nonAlnumDashRE   = lazyre.New(`[^A-Za-z0-9_-]`)
	nonAlnumUnderRE  = lazyre.New(`[^A-Za-z0-9_]`)
	botTokenPathRE   = lazyre.New(`(?i)/bot\d+:[A-Za-z0-9_-]+`)
	urlInErrRE       = lazyre.New(`(?i)https?://[^\s'"]+`)
)

func validateHTTPSURL(u *url.URL, allowPrivate bool) error {
	if u == nil {
		return errors.New("notify: remote URL is required")
	}
	raw := u.String()
	if len(raw) > maxURLLength || strings.ContainsAny(raw, "\r\n\x00\t ") {
		return errors.New("notify: remote URL exceeds length limit or contains invalid characters")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("notify: blocked non-HTTPS protocol %q: only https is allowed", u.Scheme)
	}
	if u.User != nil {
		return errors.New("notify: blocked URL with embedded userinfo credentials")
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("notify: invalid remote URL hostname")
	}
	if !allowPrivate {
		if ip := net.ParseIP(host); ip != nil {
			if security.IsPrivateOrReservedIP(ip) {
				return fmt.Errorf("notify: blocked SSRF target IP %q", host)
			}
		} else if security.IsBlockedHostname(host) {
			return fmt.Errorf("notify: blocked SSRF target hostname %q", host)
		}
	}
	return nil
}

type SanitizedPayload struct {
	Source       string    `json:"source"`
	Event        EventKind `json:"event"`
	Severity     string    `json:"severity"`
	Project      string    `json:"project"`
	SessionTitle string    `json:"sessionTitle"`
	Title        string    `json:"title"`
	Summary      string    `json:"summary"`
	Text         string    `json:"-"`
	Lang         string    `json:"lang"`
	Timestamp    string    `json:"timestamp"`
}

func cleanSingleLine(raw string, maxBytes int) string {
	s := strings.ReplaceAll(raw, "```", "")
	s = controlCharsRE.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	redacted, _ := security.Redact(s)
	return strings.TrimSpace(utf8cap.Truncate(redacted, maxBytes))
}

func BuildSanitizedPayload(m Message, now time.Time, isTest bool) SanitizedPayload {
	isZh := strings.EqualFold(strings.TrimSpace(m.Lang), "zh")
	ev := m.Event
	if isTest || ev == EventTest {
		ev = EventTest
	} else if ev != EventStall && ev != EventSafetyMonitor && ev != EventWatermarkCritical && ev != EventKeepaliveExhausted {
		ev = EventStall
	}

	sev := m.Severity
	if sev != "critical" && sev != "info" {
		sev = "warn"
	}

	project := cleanSingleLine(m.WorkspaceLabel, 48)
	if project == "" {
		project = cleanSingleLine(formatWorkspaceLabel(m.Cwd), 48)
	}
	if project == "" {
		project = "workspace"
	}

	sessionTitle := cleanSingleLine(m.ConvTitle, 48)
	if sessionTitle == "" {
		cid := nonAlnumDashRE.ReplaceAllString(string(m.Conv), "")
		if len(cid) >= 4 {
			sessionTitle = "#" + cid[:4]
		} else if cid != "" {
			sessionTitle = "#" + cid
		} else {
			sessionTitle = "session"
		}
	}

	var title, statusText string
	switch ev {
	case EventTest:
		if isZh {
			title = fmt.Sprintf("agy-dart [%s] 测试通知", project)
			statusText = "单向远程推送通道连通正常（仅元数据摘要模式）。"
		} else {
			title = fmt.Sprintf("agy-dart [%s] Test Alert", project)
			statusText = "One-way remote alert channel verified (metadata-only mode)."
		}
	case EventStall:
		silentSec := metricInt(m.Metrics, "silentSec", 0)
		phase := cleanSingleLine(nonAlnumUnderRE.ReplaceAllString(metricString(m.Metrics, "phase", "ACTIVE"), ""), 24)
		if phase == "" {
			phase = "ACTIVE"
		}
		cause := cleanSingleLine(nonAlnumDashRE.ReplaceAllString(metricString(m.Metrics, "causeId", "silent_timeout"), ""), 32)
		if isZh {
			title = fmt.Sprintf("agy-dart [%s] 会话疑似卡死", project)
			statusText = fmt.Sprintf("状态: 卡死超时（无响应 %ds · %s）", silentSec, phase)
		} else {
			title = fmt.Sprintf("agy-dart [%s] Session Stalled", project)
			if cause != "" {
				statusText = fmt.Sprintf("Status: Stalled (silent %ds · %s / %s)", silentSec, phase, cause)
			} else {
				statusText = fmt.Sprintf("Status: Stalled (silent %ds · %s)", silentSec, phase)
			}
		}
	case EventSafetyMonitor:
		st := cleanSingleLine(nonAlnumDashRE.ReplaceAllString(metricString(m.Metrics, "status", "alert"), ""), 32)
		heavy := metricInt(m.Metrics, "heavyReviewCount", 0)
		burst5m := metricInt(m.Metrics, "recentHeavyBurst5m", 0)
		winH := metricInt(m.Metrics, "windowHours", 5)
		if winH < 1 {
			winH = 1
		}
		title = fmt.Sprintf("agy-dart [%s] Safety/429 Alert", project)
		if st == "429_avalanche" {
			statusText = fmt.Sprintf("Status: Safety monitor HTTP 429 avalanche (%d heavy reviews in %dh)", heavy, winH)
		} else {
			statusText = fmt.Sprintf("Status: Heavy safety burst (%d in 5m, %d in %dh)", burst5m, heavy, winH)
		}
	case EventWatermarkCritical:
		ctxTokens := metricInt(m.Metrics, "contextTokens", 0)
		winTokens := metricInt(m.Metrics, "windowTokens", 0)
		ctxK := int(math.Round(float64(ctxTokens) / 1000.0))
		winLabel := ""
		if winTokens > 0 {
			pct := int(math.Min(100, math.Round(float64(ctxTokens)*100.0/float64(winTokens))))
			winLabel = fmt.Sprintf("/%dk (%d%%)", int(math.Round(float64(winTokens)/1000.0)), pct)
		}
		title = fmt.Sprintf("agy-dart [%s] Context Near Limit", project)
		statusText = fmt.Sprintf("Status: Context critical (%dk%s); recommend /compact at milestone", ctxK, winLabel)
	case EventKeepaliveExhausted:
		used := metricInt(m.Metrics, "usedCount", 0)
		maxCnt := metricInt(m.Metrics, "maxCount", 1)
		if maxCnt < 1 {
			maxCnt = 1
		}
		remSec := metricInt(m.Metrics, "remSec", 0)
		ctxTokens := metricInt(m.Metrics, "contextTokens", 0)
		ctxK := 0
		if ctxTokens >= 1000 {
			ctxK = int(math.Round(float64(ctxTokens) / 1000.0))
		}
		compactTail := ""
		if ctxTokens >= 100_000 {
			if isZh {
				compactTail = fmt.Sprintf("（%dk），建议过期前 /compact", ctxK)
			} else {
				compactTail = fmt.Sprintf(" (%dk); /compact before expiry", ctxK)
			}
		}
		if isZh {
			title = fmt.Sprintf("agy-dart [%s] 自动续温已耗尽", project)
			statusText = fmt.Sprintf("状态: 自动续温已达上限（%d/%d），热缓存约 %ds 后过期%s", used, maxCnt, remSec, compactTail)
		} else {
			title = fmt.Sprintf("agy-dart [%s] Auto-Keepalive Exhausted", project)
			statusText = fmt.Sprintf("Status: Auto-keepalive exhausted (%d/%d), warm cache expires in ~%ds%s", used, maxCnt, remSec, compactTail)
		}
	}

	finalTitle := cleanSingleLine(title, 80)
	summaryPrefix := "Session: "
	if isZh {
		summaryPrefix = "会话: "
	}
	summary := cleanSingleLine(summaryPrefix+sessionTitle+" · "+statusText, 220)
	text := cleanSingleLine(finalTitle+" | "+summary, 300)

	return SanitizedPayload{
		Source:       "agy-dart",
		Event:        ev,
		Severity:     sev,
		Project:      project,
		SessionTitle: sessionTitle,
		Title:        finalTitle,
		Summary:      summary,
		Text:         text,
		Lang:         map[bool]string{true: "zh", false: "en"}[isZh],
		Timestamp:    now.UTC().Format(time.RFC3339Nano),
	}
}

func BuildChannelRequest(ctx context.Context, ch Channel, cfg RemoteConfig, payload SanitizedPayload, now time.Time) (*http.Request, error) {
	if ch == "" {
		ch = cfg.Channel
	}
	if ch == "" {
		ch = ChannelWebhook
	}
	urlRaw := strings.TrimSpace(cfg.URL)
	token := strings.TrimSpace(cfg.Token)
	target := strings.TrimSpace(cfg.Target)

	var (
		endpoint string
		body     []byte
		headers  = map[string]string{
			"Content-Type": "application/json; charset=utf-8",
			"User-Agent":   "agy-dart-notify/1.0",
		}
	)

	switch ch {
	case ChannelWebhook:
		if urlRaw == "" {
			return nil, errors.New("webhook URL is required")
		}
		endpoint = urlRaw
		var err error
		body, err = json.Marshal(struct {
			Source       string    `json:"source"`
			Event        EventKind `json:"event"`
			Severity     string    `json:"severity"`
			Project      string    `json:"project"`
			SessionTitle string    `json:"sessionTitle"`
			Title        string    `json:"title"`
			Summary      string    `json:"summary"`
			Timestamp    string    `json:"timestamp"`
		}{
			Source:       payload.Source,
			Event:        payload.Event,
			Severity:     payload.Severity,
			Project:      payload.Project,
			SessionTitle: payload.SessionTitle,
			Title:        payload.Title,
			Summary:      payload.Summary,
			Timestamp:    payload.Timestamp,
		})
		if err != nil {
			return nil, err
		}
		if token != "" {
			tsSec := strconv.FormatInt(now.Unix(), 10)
			mac := hmac.New(sha256.New, []byte(token))
			mac.Write([]byte(tsSec + "." + string(body)))
			headers["X-Agy-Dart-Timestamp"] = tsSec
			headers["X-Agy-Dart-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
		}

	case ChannelTelegram:
		if !telegramTokenRE.MatchString(token) {
			return nil, errors.New("valid Telegram bot token is required")
		}
		if !telegramChatIDRE.MatchString(target) {
			return nil, errors.New("valid Telegram chat_id is required")
		}
		origin := DefaultTelegramOrigin
		if urlRaw != "" {
			origin = strings.TrimRight(urlRaw, "/")
		}
		endpoint = fmt.Sprintf("%s/bot%s/sendMessage", origin, token)
		var err error
		body, err = json.Marshal(map[string]any{
			"chat_id":                  target,
			"text":                     payload.Text,
			"disable_web_page_preview": true,
		})
		if err != nil {
			return nil, err
		}

	case ChannelFeishu:
		if urlRaw == "" {
			return nil, errors.New("Feishu webhook URL is required")
		}
		endpoint = urlRaw
		bodyObj := map[string]any{
			"msg_type": "text",
			"content":  map[string]string{"text": payload.Text},
		}
		if token != "" {
			tsSec := strconv.FormatInt(now.Unix(), 10)
			mac := hmac.New(sha256.New, []byte(tsSec+"\n"+token))
			bodyObj["timestamp"] = tsSec
			bodyObj["sign"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
		}
		var err error
		body, err = json.Marshal(bodyObj)
		if err != nil {
			return nil, err
		}

	case ChannelDingTalk:
		if urlRaw == "" {
			return nil, errors.New("DingTalk webhook URL is required")
		}
		u, err := url.Parse(urlRaw)
		if err != nil {
			return nil, fmt.Errorf("invalid DingTalk URL: %w", err)
		}
		if token != "" {
			tsMs := strconv.FormatInt(now.UnixMilli(), 10)
			mac := hmac.New(sha256.New, []byte(token))
			mac.Write([]byte(tsMs + "\n" + token))
			q := u.Query()
			q.Set("timestamp", tsMs)
			q.Set("sign", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
			u.RawQuery = q.Encode()
		}
		endpoint = u.String()
		body, err = json.Marshal(map[string]any{
			"msgtype": "text",
			"text":    map[string]string{"content": payload.Text},
		})
		if err != nil {
			return nil, err
		}

	case ChannelBark:
		if !barkKeyRE.MatchString(token) {
			return nil, errors.New("valid Bark device_key is required")
		}
		serverURL := urlRaw
		if serverURL == "" {
			serverURL = DefaultBarkURL
		}
		u, err := url.Parse(serverURL)
		if err != nil {
			return nil, fmt.Errorf("invalid Bark URL: %w", err)
		}
		cleanPath := strings.TrimRight(u.Path, "/")
		if !strings.HasSuffix(strings.ToLower(cleanPath), "/push") {
			u.Path = path.Join(cleanPath, "push")
			if !strings.HasPrefix(u.Path, "/") {
				u.Path = "/" + u.Path
			}
		}
		endpoint = u.String()
		level := "active"
		if payload.Severity == "critical" {
			level = "timeSensitive"
		}
		body, err = json.Marshal(map[string]any{
			"device_key": token,
			"title":      payload.Title,
			"body":       payload.Summary,
			"group":      "agy-dart",
			"level":      level,
		})
		if err != nil {
			return nil, err
		}

	case ChannelNtfy:
		if !ntfyTopicRE.MatchString(target) {
			return nil, errors.New("valid ntfy topic is required")
		}
		serverURL := urlRaw
		if serverURL == "" {
			serverURL = DefaultNtfyURL
		}
		u, err := url.Parse(serverURL)
		if err != nil {
			return nil, fmt.Errorf("invalid ntfy URL: %w", err)
		}
		u.Path = strings.TrimRight(u.Path, "/")
		endpoint = u.String()
		if token != "" {
			headers["Authorization"] = "Bearer " + token
		}
		priority := 3
		if payload.Severity == "critical" {
			priority = 4
		}
		body, err = json.Marshal(map[string]any{
			"topic":    target,
			"title":    payload.Title,
			"message":  payload.Summary,
			"priority": priority,
			"tags":     []string{"warning"},
		})
		if err != nil {
			return nil, err
		}

	default:
		return nil, fmt.Errorf("unsupported remote notification channel %q", ch)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req, nil
}

func validateChannelResponseBody(ch Channel, statusCode int, bodyText string) error {
	trimmed := strings.TrimSpace(bodyText)
	if !strings.HasPrefix(trimmed, "{") {
		return nil
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil || parsed == nil {
		return nil
	}

	switch ch {
	case ChannelFeishu:
		if code, ok := asInt(parsed["code"]); ok && code != 0 {
			return fmt.Errorf("Feishu error (%d): %v", code, parsed["msg"])
		}
		if st, ok := asInt(parsed["StatusCode"]); ok && st != 0 {
			return fmt.Errorf("Feishu error (%d): %v", st, parsed["StatusMessage"])
		}
	case ChannelDingTalk:
		if code, ok := asInt(parsed["errcode"]); ok && code != 0 {
			return fmt.Errorf("DingTalk error (%d): %v", code, parsed["errmsg"])
		}
	case ChannelTelegram:
		if okVal, exists := parsed["ok"].(bool); exists && !okVal {
			errCode := statusCode
			if ec, ok := asInt(parsed["error_code"]); ok {
				errCode = ec
			}
			return fmt.Errorf("Telegram error (%d): %v", errCode, parsed["description"])
		}
	case ChannelBark:
		if code, ok := asInt(parsed["code"]); ok && code != 200 {
			return fmt.Errorf("Bark error (%d): %v", code, parsed["message"])
		}
	}
	return nil
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

func sanitizeRemoteError(err error) string {
	if err == nil {
		return "request_failed"
	}
	raw := err.Error()
	cleaned := urlInErrRE.ReplaceAllStringFunc(raw, func(u string) string {
		parsed, pErr := url.Parse(u)
		if pErr != nil {
			return "[REDACTED_URL]"
		}
		return parsed.Scheme + "://" + parsed.Host + "/***"
	})
	cleaned = botTokenPathRE.ReplaceAllString(cleaned, "/bot[REDACTED]")
	out := cleanSingleLine(cleaned, 140)
	if out == "" {
		return "request_failed"
	}
	return out
}

func metricInt(m map[string]any, key string, fallback int) int {
	if m == nil {
		return fallback
	}
	v, ok := m[key]
	if !ok {
		return fallback
	}
	switch n := v.(type) {
	case int:
		if n < 0 {
			return 0
		}
		return n
	case int64:
		if n < 0 {
			return 0
		}
		return int(n)
	case float64:
		if n < 0 {
			return 0
		}
		return int(n)
	default:
		return fallback
	}
}

func metricString(m map[string]any, key, fallback string) string {
	if m == nil {
		return fallback
	}
	if s, ok := m[key].(string); ok && strings.TrimSpace(s) != "" {
		return s
	}
	return fallback
}

func clampDurationMs(val, minMs, maxMs, defMs int) time.Duration {
	if val <= 0 {
		val = defMs
	}
	if val < minMs {
		val = minMs
	}
	if val > maxMs {
		val = maxMs
	}
	return time.Duration(val) * time.Millisecond
}

func clampDurationSec(val, minSec, maxSec, defSec int) time.Duration {
	if val <= 0 {
		val = defSec
	}
	if val < minSec {
		val = minSec
	}
	if val > maxSec {
		val = maxSec
	}
	return time.Duration(val) * time.Second
}
