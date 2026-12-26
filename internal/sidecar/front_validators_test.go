package sidecar

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"agy-dart/internal/store"
)

func TestZeroAllocValidators(t *testing.T) {
	hostCases := []struct {
		in   string
		want bool
	}{
		{"127.0.0.1", true},
		{"127.0.0.1:8765", true},
		{"127.0.0.1:0", true},
		{"127.0.0.1:65535", true},
		{"127.0.0.1:99999", true},
		{"localhost", true},
		{"LOCALHOST:8080", true},
		{"LocalHost", true},
		{"[::1]", true},
		{"[::1]:80", true},
		{"  127.0.0.1:8765  ", true},
		{"", false},
		{"127.0.0.1:", false},
		{"127.0.0.1:123456", false},
		{"127.0.0.1:80a", false},
		{"127.0.0.1:80/foo", false},
		{"127.0.0.1@evil.com", false},
		{"localhost.evil.com", false},
		{"localho\u017ft", false},
		{"[::1]evil", false},
		{"127.0.0.2", false},
		{"0.0.0.0:80", false},
		{"127.0.0.1:-80", false},
		{"127.0.0.1:+80", false},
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
		{"HTTP://LOCALHOST:8765", "localhost:8765", true},
		{"http://127.0.0.1", "127.0.0.1:80", true},
		{"http://[::1]:8765", "[::1]:8765", true},
		{"https://127.0.0.1:8765", "127.0.0.1:8765", false},
		{"http://127.0.0.1:9999", "127.0.0.1:8765", false},
		{"http://localhost:8765", "127.0.0.1:8765", false},
		{"http://127.0.0.1:8765@evil.com", "127.0.0.1:8765", false},
		{"http://127.0.0.1:8765/path", "127.0.0.1:8765", false},
		{"http://localho\u017ft:8765", "localhost:8765", false},
		{"http://127.0.0.1:123456", "127.0.0.1:123456", false},
		{"http://127.0.0.1:", "127.0.0.1", false},
		{"null", "127.0.0.1:8765", false},
	}
	for _, tc := range originCases {
		if got := IsAllowedOriginHeader(tc.origin, tc.host); got != tc.want {
			t.Errorf("IsAllowedOriginHeader(%q, %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
		}
	}

	ctCases := []struct {
		in   string
		want bool
	}{
		{"application/json", true},
		{"APPLICATION/JSON", true},
		{"Application/Json; charset=utf-8", true},
		{"application/json ; charset=utf-8", true},
		{"application/json\t;charset=utf-8", true},
		{"application/json;", true},
		{"  application/json  ", true},
		{"", false},
		{"application/json2", false},
		{"application/json+ld", false},
		{"application/json foo", false},
		{"application/json\v; charset=utf-8", false},
		{"application/j\u017fon", false},
		{"text/plain; application/json", false},
		{"text/html", false},
	}
	for _, tc := range ctCases {
		if got := IsJSONContentType(tc.in); got != tc.want {
			t.Errorf("IsJSONContentType(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestPageRendererSplitAndZeroValue(t *testing.T) {
	assets := fstest.MapFS{
		"index.html": {Data: []byte(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta name="agy-dart-version" content="__AGY_DART_VERSION__">
  <title>agy-dart Context Inspector</title>
</head>
<body>ok</body>
</html>`)},
		"ui/app.js": {Data: []byte("console.log('ok');")},
	}
	page, err := NewPageRenderer(assets, "1.2.3")
	if err != nil {
		t.Fatalf("NewPageRenderer: %v", err)
	}
	out := string(page.Render(store.UIAppearance{Theme: `a"b`, Palette: `c<d`}, true, Token(`t"k`), true))
	for _, want := range []string{
		`<html lang="en" data-popout="1" data-saved-theme-mode="a&#34;b" data-saved-palette="c&lt;d">`,
		`<meta name="agy-dart-version" content="v1.2.3">`,
		`<title>` + PopoutWindowTitle + `</title>`,
		"  <meta name=\"agy-dart-token\" content=\"t&#34;k\">\n</head>",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("rendered page missing %q:\n%s", want, out)
		}
	}

	plain := string(page.Render(store.UIAppearance{}, false, Token("tok"), false))
	if !strings.Contains(plain, `<html lang="en">`) || !strings.Contains(plain, titleMarker) {
		t.Fatalf("plain render mutated markers unexpectedly:\n%s", plain)
	}

	var zero PageRenderer
	if got := zero.Render(store.UIAppearance{}, false, Token("tok"), false); len(got) != 0 {
		t.Fatalf("zero PageRenderer returned %q, want empty", string(got))
	}

	h := NewHandler(nil, StandaloneFront("tok"), assets, page, nil)
	assets["ui/app.js"] = &fstest.MapFile{Data: []byte("mutated")}
	req := httptest.NewRequest(http.MethodGet, "/ui/app.js", nil)
	req.Host = "127.0.0.1:8765"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "console.log('ok');" {
		t.Fatalf("expected pre-cached /ui/app.js, got status=%d body=%q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/javascript; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if xcto := rec.Header().Get("X-Content-Type-Options"); xcto != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", xcto)
	}

	bad := httptest.NewRequest(http.MethodGet, "/ui/../index.html", nil)
	bad.Host = "127.0.0.1:8765"
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusNotFound {
		t.Fatalf("traversal status = %d, want 404", badRec.Code)
	}
}
