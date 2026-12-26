package notify

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"agy-dart/internal/identity"
	"agy-dart/internal/proc"
)

func tlsConfigForServer(srv *httptest.Server) *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return &tls.Config{RootCAs: pool}
}

func TestDesktopCommandBuildersAndClick(t *testing.T) {
	untrustedTitle := `Alert $(whoami); rm -rf /`
	untrustedBody := "Line1\nLine2\t$(calc)"

	winSpec, err := buildDesktopCommand("windows", Message{
		Title:     untrustedTitle,
		Body:      untrustedBody,
		Conv:      identity.ConvID("conv-1234"),
		ConvTitle: "My Session",
		Cwd:       `D:\proj\demo`,
	}, []string{"PATH=C:\\Windows\\System32"})
	if err != nil {
		t.Fatalf("buildDesktopCommand(windows): %v", err)
	}
	cmdArg := winSpec.Args[len(winSpec.Args)-1]
	if strings.Contains(cmdArg, "whoami") || strings.Contains(cmdArg, "calc") {
		t.Fatalf("untrusted text interpolated into PowerShell script: %s", cmdArg)
	}
	envStr := strings.Join(winSpec.Env, "\n")
	if !strings.Contains(envStr, "AGY_DART_NOTIFY_TITLE="+untrustedTitle) {
		t.Fatalf("expected AGY_DART_NOTIFY_TITLE in env, got %v", winSpec.Env)
	}
	if !strings.Contains(envStr, "AGY_DART_NOTIFY_BODY=Line1 Line2 $(calc)") {
		t.Fatalf("expected sanitized AGY_DART_NOTIFY_BODY in env, got %v", winSpec.Env)
	}

	macSpec, err := buildDesktopCommand("darwin", Message{Title: untrustedTitle, Body: untrustedBody}, nil)
	if err != nil {
		t.Fatalf("buildDesktopCommand(darwin): %v", err)
	}
	if macSpec.Args[len(macSpec.Args)-2] != untrustedTitle || macSpec.Args[len(macSpec.Args)-1] != "Line1 Line2 $(calc)" {
		t.Fatalf("unexpected darwin argv: %v", macSpec.Args)
	}

	linSpec, err := buildDesktopCommand("linux", Message{Title: untrustedTitle, Body: untrustedBody}, nil)
	if err != nil {
		t.Fatalf("buildDesktopCommand(linux): %v", err)
	}
	if linSpec.Args[len(linSpec.Args)-2] != untrustedTitle || linSpec.Args[len(linSpec.Args)-1] != "Line1 Line2 $(calc)" {
		t.Fatalf("unexpected linux argv: %v", linSpec.Args)
	}

	d1 := &osDesktop{run: func(context.Context, proc.Spec) (proc.Result, error) {
		return proc.Result{ExitCode: NotifyClickExitCode}, nil
	}}
	if clicked, err := d1.Show(context.Background(), Message{Title: "Hi"}); err != nil || !clicked {
		t.Fatalf("expected clicked=true on exit 42, got clicked=%v err=%v", clicked, err)
	}
	d2 := &osDesktop{run: func(context.Context, proc.Spec) (proc.Result, error) {
		return proc.Result{Stdout: proc.Captured{Head: []byte(NotifyClickStdoutToken + "\n")}}, nil
	}}
	if clicked, err := d2.Show(context.Background(), Message{Title: "Hi"}); err != nil || !clicked {
		t.Fatalf("expected clicked=true on stdout token, got clicked=%v err=%v", clicked, err)
	}
}

func TestRemoteAllSixChannelsViaTLS(t *testing.T) {
	type capturedReq struct {
		path    string
		query   string
		headers http.Header
		body    map[string]any
	}
	var last atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		last.Store(capturedReq{
			path:    r.URL.Path,
			query:   r.URL.RawQuery,
			headers: r.Header.Clone(),
			body:    parsed,
		})
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true,"code":0,"errcode":0}`))
	}))
	defer srv.Close()
	tlsCfg := tlsConfigForServer(srv)

	msg := Message{
		Event:          EventStall,
		Severity:       "critical",
		Conv:           identity.ConvID("conv-abc123"),
		ConvTitle:      "Refactor",
		WorkspaceLabel: "agy-dart",
		Metrics:        map[string]any{"silentSec": 120, "phase": "LLM"},
	}

	t.Run("webhook", func(t *testing.T) {
		r := NewRemoteWithOptions(RemoteConfig{
			Enabled: true,
			Channel: ChannelWebhook,
			URL:     srv.URL + "/hook",
			Token:   "secret-hmac-key",
		}, true, tlsCfg, nil)
		if err := r.Send(context.Background(), msg); err != nil {
			t.Fatalf("webhook Send: %v", err)
		}
		got := last.Load().(capturedReq)
		if got.path != "/hook" || !strings.HasPrefix(got.headers.Get("X-Agy-Dart-Signature"), "sha256=") {
			t.Fatalf("unexpected webhook req: %+v", got)
		}
		if got.body["source"] != "agy-dart" || got.body["event"] != "stall" {
			t.Fatalf("unexpected webhook body: %v", got.body)
		}
	})

	t.Run("telegram", func(t *testing.T) {
		r := NewRemoteWithOptions(RemoteConfig{
			Enabled: true,
			Channel: ChannelTelegram,
			URL:     srv.URL,
			Token:   "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11",
			Target:  "-1001234567890",
		}, true, tlsCfg, nil)
		if err := r.Send(context.Background(), msg); err != nil {
			t.Fatalf("telegram Send: %v", err)
		}
		got := last.Load().(capturedReq)
		if !strings.HasSuffix(got.path, "/sendMessage") || got.body["chat_id"] != "-1001234567890" {
			t.Fatalf("unexpected telegram req: %+v", got)
		}
	})

	t.Run("feishu", func(t *testing.T) {
		r := NewRemoteWithOptions(RemoteConfig{
			Enabled: true,
			Channel: ChannelFeishu,
			URL:     srv.URL + "/feishu",
			Token:   "feishu-secret",
		}, true, tlsCfg, nil)
		if err := r.Send(context.Background(), msg); err != nil {
			t.Fatalf("feishu Send: %v", err)
		}
		got := last.Load().(capturedReq)
		if got.body["msg_type"] != "text" || got.body["sign"] == "" {
			t.Fatalf("unexpected feishu body: %v", got.body)
		}
	})

	t.Run("dingtalk", func(t *testing.T) {
		r := NewRemoteWithOptions(RemoteConfig{
			Enabled: true,
			Channel: ChannelDingTalk,
			URL:     srv.URL + "/ding",
			Token:   "SECdingtalk",
		}, true, tlsCfg, nil)
		if err := r.Send(context.Background(), msg); err != nil {
			t.Fatalf("dingtalk Send: %v", err)
		}
		got := last.Load().(capturedReq)
		if got.body["msgtype"] != "text" || !strings.Contains(got.query, "sign=") {
			t.Fatalf("unexpected dingtalk req: %+v", got)
		}
	})

	t.Run("bark", func(t *testing.T) {
		barkSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var parsed map[string]any
			_ = json.Unmarshal(raw, &parsed)
			last.Store(capturedReq{path: r.URL.Path, body: parsed})
			_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
		}))
		defer barkSrv.Close()
		r := NewRemoteWithOptions(RemoteConfig{
			Enabled: true,
			Channel: ChannelBark,
			URL:     barkSrv.URL,
			Token:   "bark_key_123456",
		}, true, tlsConfigForServer(barkSrv), nil)
		if err := r.Send(context.Background(), msg); err != nil {
			t.Fatalf("bark Send: %v", err)
		}
		got := last.Load().(capturedReq)
		if got.path != "/push" || got.body["device_key"] != "bark_key_123456" || got.body["level"] != "timeSensitive" {
			t.Fatalf("unexpected bark req: %+v", got)
		}
	})

	t.Run("ntfy", func(t *testing.T) {
		r := NewRemoteWithOptions(RemoteConfig{
			Enabled: true,
			Channel: ChannelNtfy,
			URL:     srv.URL,
			Token:   "tk_ntfy",
			Target:  "agy-alerts",
		}, true, tlsCfg, nil)
		if err := r.Send(context.Background(), msg); err != nil {
			t.Fatalf("ntfy Send: %v", err)
		}
		got := last.Load().(capturedReq)
		if got.headers.Get("Authorization") != "Bearer tk_ntfy" || got.body["topic"] != "agy-alerts" {
			t.Fatalf("unexpected ntfy req: %+v", got)
		}
	})
}

func TestRemoteSSRFAndHTTPSRejection(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{"http", "http://example.com/hook"},
		{"loopback_ip", "https://127.0.0.1/hook"},
		{"localhost", "https://localhost/hook"},
		{"metadata_ip", "https://169.254.169.254/latest/meta-data"},
		{"userinfo", "https://user:pass@example.com/hook"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRemote(RemoteConfig{
				Enabled: true,
				Channel: ChannelWebhook,
				URL:     tc.url,
			}, false)
			err := r.Send(context.Background(), Message{Event: EventStall})
			if err == nil {
				t.Fatalf("expected SSRF/HTTPS rejection for %s", tc.url)
			}
		})
	}
}

func TestRemoteCooldownBurstAndCircuitBreaker(t *testing.T) {
	var failMode atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	lim := NewLimiterWithClock(func() time.Time { return now })
	r := NewRemoteWithOptions(RemoteConfig{
		Enabled:     true,
		Channel:     ChannelWebhook,
		URL:         srv.URL + "/hook",
		CooldownSec: 300,
	}, true, tlsConfigForServer(srv), lim)

	if err := r.Send(context.Background(), Message{Event: EventStall, Conv: "c1"}); err != nil {
		t.Fatalf("first send failed: %v", err)
	}
	if err := r.Send(context.Background(), Message{Event: EventStall, Conv: "c1"}); !errors.Is(err, ErrCooldown) {
		t.Fatalf("expected ErrCooldown, got %v", err)
	}

	for i := 2; i <= 6; i++ {
		conv := identity.ConvID("c" + string(rune('0'+i)))
		if err := r.Send(context.Background(), Message{Event: EventStall, Conv: conv}); err != nil {
			t.Fatalf("burst send %d failed: %v", i, err)
		}
	}
	if err := r.Send(context.Background(), Message{Event: EventStall, Conv: "c7"}); !errors.Is(err, ErrBurstLimit) {
		t.Fatalf("expected ErrBurstLimit on 7th send in 10m, got %v", err)
	}

	if err := r.TestSend(context.Background()); err != nil {
		t.Fatalf("first TestSend failed: %v", err)
	}
	if err := r.TestSend(context.Background()); !errors.Is(err, ErrTestCooldown) {
		t.Fatalf("expected ErrTestCooldown, got %v", err)
	}

	now = now.Add(11 * time.Minute)
	failMode.Store(true)

	for i := 1; i <= 3; i++ {
		conv := identity.ConvID("fail-" + string(rune('0'+i)))
		err := r.Send(context.Background(), Message{Event: EventStall, Conv: conv})
		if err == nil {
			t.Fatalf("expected failure %d", i)
		}
	}
	if r.State() != BreakerOpen {
		t.Fatalf("expected BreakerOpen after 3 failures, got %s", r.State())
	}
	if err := r.Send(context.Background(), Message{Event: EventStall, Conv: "blocked"}); !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("expected ErrCircuitOpen, got %v", err)
	}

	now = now.Add(60 * time.Second)
	if r.State() != BreakerHalfOpen {
		t.Fatalf("expected BreakerHalfOpen at +60s, got %s", r.State())
	}
	_ = r.Send(context.Background(), Message{Event: EventStall, Conv: "probe-fail"})
	if r.State() != BreakerOpen {
		t.Fatalf("expected BreakerOpen after 4th failure, got %s", r.State())
	}
	if retryIn := lim.Status().RetryIn; retryIn != 300*time.Second {
		t.Fatalf("expected 300s backoff on 4th failure, got %v", retryIn)
	}

	now = now.Add(300 * time.Second)
	_ = r.Send(context.Background(), Message{Event: EventStall, Conv: "probe-fail-2"})
	if retryIn := lim.Status().RetryIn; retryIn != 900*time.Second {
		t.Fatalf("expected 900s backoff on 5th failure, got %v", retryIn)
	}

	now = now.Add(900 * time.Second)
	failMode.Store(false)
	if err := r.Send(context.Background(), Message{Event: EventStall, Conv: "probe-ok"}); err != nil {
		t.Fatalf("expected half-open recovery send to succeed, got %v", err)
	}
	if r.State() != BreakerClosed {
		t.Fatalf("expected BreakerClosed after recovery, got %s", r.State())
	}
}

func TestCooldownKeyUTF8BoundaryAndCollisionSafety(t *testing.T) {
	lim := NewLimiter()
	prefix := strings.Repeat("中", 21) // 63 bytes
	longA := prefix + "甲-suffix-1"
	longB := prefix + "甲-suffix-2"
	keyA := lim.cooldownKey(EventStall, longA)
	keyB := lim.cooldownKey(EventStall, longB)
	if !strings.Contains(keyA, "中") || !strings.HasPrefix(keyA, "stall:") {
		t.Fatalf("unexpected keyA: %q", keyA)
	}
	if convPart := strings.TrimPrefix(keyA, "stall:"); len(convPart) > 64 {
		t.Fatalf("cooldown conv key exceeded 64 bytes: %d (%q)", len(convPart), convPart)
	}
	if keyA == keyB {
		t.Fatalf("distinct long conv IDs collided on cooldown key: %q", keyA)
	}
	if !utf8.ValidString(keyA) || !utf8.ValidString(keyB) {
		t.Fatalf("cooldown key contains invalid UTF-8: %q / %q", keyA, keyB)
	}
}

func TestKeepaliveExhaustedCompactGuidance(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	highEn := BuildSanitizedPayload(Message{
		Event:          EventKeepaliveExhausted,
		WorkspaceLabel: "demo",
		ConvTitle:      "Long session",
		Metrics:        map[string]any{"usedCount": 4, "maxCount": 4, "remSec": 45, "contextTokens": 150_000},
		Lang:           "en",
	}, now, false)
	if !strings.Contains(highEn.Summary, "Auto-keepalive exhausted (4/4), warm cache expires in ~45s (150k); /compact before expiry") {
		t.Fatalf("unexpected high EN summary: %q", highEn.Summary)
	}

	highZh := BuildSanitizedPayload(Message{
		Event:          EventKeepaliveExhausted,
		WorkspaceLabel: "demo",
		ConvTitle:      "Long session",
		Metrics:        map[string]any{"usedCount": 4, "maxCount": 4, "remSec": 45, "contextTokens": 150_000},
		Lang:           "zh",
	}, now, false)
	if !strings.Contains(highZh.Summary, "自动续温已达上限（4/4），热缓存约 45s 后过期（150k），建议过期前 /compact") {
		t.Fatalf("unexpected high ZH summary: %q", highZh.Summary)
	}

	lowEn := BuildSanitizedPayload(Message{
		Event:          EventKeepaliveExhausted,
		WorkspaceLabel: "demo",
		ConvTitle:      "Short session",
		Metrics:        map[string]any{"usedCount": 4, "maxCount": 4, "remSec": 45, "contextTokens": 70_000},
		Lang:           "en",
	}, now, false)
	if strings.Contains(lowEn.Summary, "/compact") {
		t.Fatalf("did not expect /compact hint below 100k: %q", lowEn.Summary)
	}

	omittedEn := BuildSanitizedPayload(Message{
		Event:          EventKeepaliveExhausted,
		WorkspaceLabel: "demo",
		ConvTitle:      "Legacy metrics",
		Metrics:        map[string]any{"usedCount": 1, "maxCount": 1, "remSec": 30},
		Lang:           "en",
	}, now, false)
	if strings.Contains(omittedEn.Summary, "/compact") {
		t.Fatalf("did not expect /compact hint without contextTokens: %q", omittedEn.Summary)
	}
}
