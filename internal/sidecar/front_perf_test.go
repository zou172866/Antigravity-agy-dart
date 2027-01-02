package sidecar

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"agy-dart/internal/store"
)

func TestHostOriginAndContentTypeValidators(t *testing.T) {
	hostCases := []struct {
		in   string
		want bool
	}{
		{"127.0.0.1", true},
		{"127.0.0.1:8765", true},
		{" 127.0.0.1:1 ", true},
		{"127.0.0.1:65535", true},
		{"127.0.0.1:0", false},
		{"127.0.0.1:65536", false},
		{"127.0.0.1:123456", false},
		{"127.0.0.1:abc", false},
		{"127.0.0.1:", false},
		{"localhost", true},
		{"LOCALHOST:3000", true},
		{"LocalHost:65535", true},
		{"[::1]", true},
		{"[::1]:8080", true},
		{"[::1]:0", false},
		{"[::1]:99999", false},
		{"evil.com", false},
		{"127.0.0.1.evil.com", false},
		{"", false},
		{"0.0.0.0:8080", false},
	}
	for _, tc := range hostCases {
		if got := IsAllowedHostHeader(tc.in); got != tc.want {
			t.Errorf("IsAllowedHostHeader(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	originCases := []struct {
		origin string
		host   string
		want   bool
	}{
		{"", "127.0.0.1:8765", true},
		{"http://127.0.0.1:8765", "127.0.0.1:8765", true},
		{"HTTP://LOCALHOST:3000", "localhost:3000", true},
		{"http://127.0.0.1", "127.0.0.1:80", true},
		{"http://[::1]:8080", "[::1]:8080", true},
		{"https://127.0.0.1:8765", "127.0.0.1:8765", false},
		{"http://127.0.0.1:8765", "127.0.0.1:9999", false},
		{"http://localhost:8765", "127.0.0.1:8765", false},
		{"http://[::1]:8080", "127.0.0.1:8080", false},
		{"http://evil.com:8765", "evil.com:8765", false},
		{"http://127.0.0.1:0", "127.0.0.1:0", false},
		{"http://127.0.0.1:8765/path", "127.0.0.1:8765", false},
	}
	for _, tc := range originCases {
		if got := IsAllowedOriginHeader(tc.origin, tc.host); got != tc.want {
			t.Errorf("IsAllowedOriginHeader(%q, %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
		}
	}

	ctCases := []struct {
		ct   string
		want bool
	}{
		{"application/json", true},
		{"APPLICATION/JSON", true},
		{" application/json ; charset=utf-8", true},
		{"application/json;charset=utf-8", true},
		{"application/json\t\r\n; charset=utf-8", true},
		{"application/json   ", true},
		{"application/json-patch+json", false},
		{"application/json foo", false},
		{"application/json\v; charset=utf-8", false},
		{"text/plain", false},
		{"", false},
	}
	for _, tc := range ctCases {
		if got := IsJSONContentType(tc.ct); got != tc.want {
			t.Errorf("IsJSONContentType(%q) = %v, want %v", tc.ct, got, tc.want)
		}
	}
}

func TestReadBoundedJSONBodyAndWriteJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(` {"a":1,"b":"ok"} `))
	obj, status, err := ReadBoundedJSONBody(req, MaxRequestBodyBytes)
	if err != nil || status != 0 || obj["b"] != "ok" {
		t.Fatalf("ReadBoundedJSONBody failed: obj=%v status=%d err=%v", obj, status, err)
	}

	reqEmpty := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("   \n"))
	obj, status, err = ReadBoundedJSONBody(reqEmpty, MaxRequestBodyBytes)
	if err != nil || status != 0 || len(obj) != 0 {
		t.Fatalf("empty body failed: obj=%v status=%d err=%v", obj, status, err)
	}

	reqArr := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`[1,2]`))
	_, status, err = ReadBoundedJSONBody(reqArr, MaxRequestBodyBytes)
	if err == nil || status != http.StatusBadRequest {
		t.Fatalf("array body expected 400, got status=%d err=%v", status, err)
	}

	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusOK, map[string]any{"ok": true, "html": "<a>&b</a>"})
	if rec.Code != http.StatusOK {
		t.Fatalf("WriteJSON status=%d, want 200", rec.Code)
	}
	got := rec.Body.String()
	if !strings.HasSuffix(got, "\n") || !strings.Contains(got, `\u003ca\u003e\u0026b\u003c/a\u003e`) {
		t.Fatalf("WriteJSON output mismatch: %q", got)
	}
}

func TestPageRendererOutOfOrderMarkersAndCachedAssets(t *testing.T) {
	htmlDoc := `<!DOCTYPE html>
<title>agy-dart Context Inspector</title>
<html lang="en">
<meta name="agy-dart-version" content="__AGY_DART_VERSION__">
</head>
<body>ok</body>`
	mfs := fstest.MapFS{
		"index.html":   {Data: []byte(htmlDoc)},
		"ui/hello.css": {Data: []byte("body{color:red}")},
		"ui/app.js":    {Data: []byte("export const x=1;")},
	}
	pr, err := NewPageRenderer(mfs, "1.2.3")
	if err != nil {
		t.Fatalf("NewPageRenderer: %v", err)
	}
	rendered := string(pr.Render(store.UIAppearance{Theme: "dark", Palette: "macaron"}, true, Token("tok<1>"), true))
	for _, want := range []string{
		`<title>` + PopoutWindowTitle + `</title>`,
		`<html lang="en" data-popout="1" data-saved-theme-mode="dark" data-saved-palette="macaron">`,
		`<meta name="agy-dart-version" content="v1.2.3">`,
		`<meta name="agy-dart-token" content="tok&lt;1&gt;">`,
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered missing %q:\n%s", want, rendered)
		}
	}

	renderedZh := string(pr.Render(store.UIAppearance{Lang: "zh"}, true, Token("tok"), true))
	if want := `<html lang="zh" data-popout="1" data-saved-lang="zh">`; !strings.Contains(renderedZh, want) {
		t.Fatalf("renderedZh missing %q:\n%s", want, renderedZh)
	}

	h := NewHandler(nil, StandaloneFront("tok"), mfs, pr, nil)
	for _, tc := range []struct {
		path string
		ct   string
		body string
	}{
		{"/ui/hello.css", "text/css; charset=utf-8", "body{color:red}"},
		{"/ui/app.js", "application/javascript; charset=utf-8", "export const x=1;"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Host = "127.0.0.1:8765"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != tc.ct || !bytes.Equal(rec.Body.Bytes(), []byte(tc.body)) {
			t.Fatalf("GET %s: code=%d ct=%q body=%q", tc.path, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
		}
	}
}
