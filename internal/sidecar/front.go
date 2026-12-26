package sidecar

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	json "github.com/goccy/go-json"

	"agy-dart/internal/config"
	"agy-dart/internal/store"
)

const MaxRequestBodyBytes int64 = 64 * 1024

type Mode uint8

const (
	ModeStandalone Mode = iota
	ModeSidecarApp
)

func (m Mode) String() string {
	if m == ModeSidecarApp {
		return "sidecar-app"
	}
	return "standalone"
}

func DetectMode(env config.Env) Mode {
	if env == nil {
		env = config.OSEnv()
	}
	get := func(k string) string {
		v, _ := env.Lookup(k)
		return strings.TrimSpace(v)
	}
	if get("SIDECAR_FORCE_HTTP") == "1" {
		return ModeStandalone
	}
	if get("ANTIGRAVITY_LS_ADDRESS") != "" &&
		get("ANTIGRAVITY_CSRF_TOKEN") != "" &&
		get("ANTIGRAVITY_SIDECAR_WEB_PORT") != "" &&
		get("ANTIGRAVITY_SIDECAR_UI_TOKEN") != "" {
		return ModeSidecarApp
	}
	return ModeStandalone
}

type Token string

func GenerateToken() (Token, error) {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return Token(hex.EncodeToString(b[:])), nil
}

type Kind uint8

const (
	KindPage Kind = iota
	KindAsset
	KindRead
	KindMutate
	KindStream
	KindHostRPC
)

type Refusal struct {
	Status  int
	Body    any
	Headers map[string]string
}

type Guard func(r *http.Request, route Route) *Refusal

type Route struct {
	Path   string
	Kind   Kind
	Handle func(ctx context.Context, w http.ResponseWriter, r *http.Request, f Front)
}

type Front struct {
	Name             string
	Mode             Mode
	Token            string
	PageToken        string
	Methods          func(Kind) []string
	Serves           func(Kind) bool
	Guards           []Guard
	PageCSP          string
	ExtraPageHeaders map[string]string
	AssetHeaders     func(routePath string) map[string]string
	Preload          func() []byte
	NotFoundBody     string
}

const (
	SidecarPageCSP    = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'"
	StandalonePageCSP = SidecarPageCSP + "; frame-ancestors 'none'"
)

func StandaloneFront(token string) Front {
	return Front{
		Name:      "standalone",
		Mode:      ModeStandalone,
		Token:     token,
		PageToken: token,
		Methods: func(k Kind) []string {
			switch k {
			case KindRead:
				return []string{http.MethodPost, http.MethodGet}
			case KindMutate:
				return []string{http.MethodPost}
			case KindPage, KindAsset, KindStream:
				return []string{http.MethodGet}
			default:
				return nil
			}
		},
		Serves: func(k Kind) bool {
			return k != KindHostRPC
		},
		PageCSP: StandalonePageCSP,
		ExtraPageHeaders: map[string]string{
			"X-Frame-Options": "DENY",
		},
		Preload: func() []byte {
			return []byte("/* standalone http mode */\n")
		},
		NotFoundBody: "Not Found",
		Guards: []Guard{
			guardHost,
			guardOrigin,
			guardReferer,
			guardSecFetchSite,
			guardStandaloneMethod,
			guardStandaloneToken(token),
			guardStandaloneContentType,
			guardBodyLength,
		},
	}
}

func SidecarAppFront(uiToken string, preloadFn func() []byte) (Front, error) {
	if preloadFn == nil {
		preloadFn = func() []byte {
			return []byte("/* sidecar preload fallback */\n")
		}
	}
	csrfTok, err := GenerateToken()
	if err != nil {
		return Front{}, fmt.Errorf("generate csrf token: %w", err)
	}
	return Front{
		Name:      "sidecar-app",
		Mode:      ModeSidecarApp,
		Token:     uiToken,
		PageToken: string(csrfTok),
		Methods: func(k Kind) []string {
			switch k {
			case KindRead, KindMutate, KindHostRPC:
				return []string{http.MethodPost}
			case KindPage, KindAsset:
				return []string{http.MethodGet}
			default:
				return nil
			}
		},
		Serves: func(k Kind) bool {
			return k != KindStream
		},
		PageCSP:      SidecarPageCSP,
		Preload:      preloadFn,
		NotFoundBody: "Not found",
		Guards: []Guard{
			guardHost,
			guardOrigin,
			guardReferer,
			guardSecFetchSite,
			guardSidecarToken(uiToken),
			guardSidecarMethod,
			guardBodyLength,
		},
	}, nil
}

func guardHost(r *http.Request, _ Route) *Refusal {
	if !IsAllowedHostHeader(r.Host) {
		return &Refusal{Status: http.StatusForbidden, Body: map[string]string{"error": "Forbidden host header"}}
	}
	return nil
}

func guardOrigin(r *http.Request, _ Route) *Refusal {
	if origin := r.Header.Get("Origin"); origin != "" && !IsAllowedOriginHeader(origin, r.Host) {
		return &Refusal{Status: http.StatusForbidden, Body: map[string]string{"error": "Forbidden origin header"}}
	}
	return nil
}

func guardReferer(r *http.Request, _ Route) *Refusal {
	if ref := r.Header.Get("Referer"); ref != "" && !IsAllowedRefererHeader(ref, r.Host) {
		return &Refusal{Status: http.StatusForbidden, Body: map[string]string{"error": "Forbidden referer header"}}
	}
	return nil
}

func guardSecFetchSite(r *http.Request, route Route) *Refusal {
	allowSameSite := route.Kind == KindPage || route.Kind == KindAsset
	if IsCrossSiteFetchHeader(r.Header.Get("Sec-Fetch-Site"), allowSameSite) {
		return &Refusal{Status: http.StatusForbidden, Body: map[string]string{"error": "Forbidden cross-site fetch"}}
	}
	return nil
}

func guardStandaloneMethod(r *http.Request, route Route) *Refusal {
	switch route.Kind {
	case KindMutate:
		if r.Method != http.MethodPost {
			return &Refusal{
				Status:  http.StatusMethodNotAllowed,
				Body:    map[string]string{"error": "Method Not Allowed: use POST with application/json"},
				Headers: map[string]string{"Allow": "POST"},
			}
		}
	case KindRead:
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			return &Refusal{
				Status:  http.StatusMethodNotAllowed,
				Body:    map[string]string{"error": "Method Not Allowed: use POST with application/json"},
				Headers: map[string]string{"Allow": "POST, GET"},
			}
		}
	case KindStream, KindPage, KindAsset:
		if r.Method != http.MethodGet {
			return &Refusal{
				Status:  http.StatusMethodNotAllowed,
				Body:    map[string]string{"error": "Method Not Allowed"},
				Headers: map[string]string{"Allow": "GET"},
			}
		}
	}
	return nil
}

func guardStandaloneToken(expected string) Guard {
	return func(r *http.Request, route Route) *Refusal {
		if route.Kind == KindPage || route.Kind == KindAsset {
			return nil
		}
		if !TimingSafeTokenMatch(r.Header.Get("X-Agy-Dart-Token"), expected) {
			return &Refusal{
				Status: http.StatusForbidden,
				Body:   map[string]string{"error": "Invalid or missing X-Agy-Dart-Token"},
			}
		}
		return nil
	}
}

func guardStandaloneContentType(r *http.Request, route Route) *Refusal {
	if r.Method == http.MethodPost && (route.Kind == KindRead || route.Kind == KindMutate) {
		if !IsJSONContentType(r.Header.Get("Content-Type")) {
			return &Refusal{
				Status: http.StatusUnsupportedMediaType,
				Body:   map[string]string{"error": "Content-Type must be application/json"},
			}
		}
	}
	return nil
}

func guardBodyLength(r *http.Request, _ Route) *Refusal {
	if r.ContentLength > MaxRequestBodyBytes {
		return &Refusal{
			Status:  http.StatusRequestEntityTooLarge,
			Body:    map[string]string{"error": fmt.Sprintf("Request body exceeds %d KB limit", MaxRequestBodyBytes/1024)},
			Headers: map[string]string{"Connection": "close"},
		}
	}
	return nil
}

func guardSidecarToken(expected string) Guard {
	return func(r *http.Request, route Route) *Refusal {
		if r.Method == http.MethodGet || r.URL.Path == "/preload.js" {
			return nil
		}
		if expected == "" {
			return &Refusal{Status: http.StatusUnauthorized, Body: map[string]string{"error": "unauthorized"}}
		}
		provided := r.Header.Get("X-Sidecar-Token")
		if provided == "" {
			provided = r.URL.Query().Get("token")
		}
		if !TimingSafeTokenMatch(provided, expected) {
			return &Refusal{Status: http.StatusUnauthorized, Body: map[string]string{"error": "unauthorized"}}
		}
		return nil
	}
}

func guardSidecarMethod(r *http.Request, route Route) *Refusal {
	switch route.Kind {
	case KindRead, KindMutate, KindHostRPC:
		if r.Method != http.MethodPost {
			return &Refusal{
				Status: http.StatusMethodNotAllowed,
				Body:   map[string]string{"error": "Method Not Allowed"},
			}
		}
	case KindPage, KindAsset:
		if r.Method != http.MethodGet {
			return &Refusal{
				Status: http.StatusMethodNotAllowed,
				Body:   map[string]string{"error": "Method Not Allowed"},
			}
		}
	}
	return nil
}

func isValidPort(portStr string) bool {
	if len(portStr) == 0 || len(portStr) > 5 {
		return false
	}
	p := 0
	for i := 0; i < len(portStr); i++ {
		c := portStr[i]
		if c < '0' || c > '9' {
			return false
		}
		p = p*10 + int(c-'0')
	}
	return p >= 1 && p <= 65535
}

func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func matchLocalHostPort(s string) (host, port string, ok bool) {
	switch {
	case len(s) >= 9 && s[:9] == "127.0.0.1":
		host = s[:9]
		s = s[9:]
	case len(s) >= 9 && asciiEqualFold(s[:9], "localhost"):
		host = s[:9]
		s = s[9:]
	case len(s) >= 5 && s[:5] == "[::1]":
		host = s[:5]
		s = s[5:]
	default:
		return "", "", false
	}
	if s == "" {
		return host, "", true
	}
	if s[0] != ':' || !isValidPort(s[1:]) {
		return "", "", false
	}
	return host, s[1:], true
}

func parseLocalHostPort(s string) (host, port string, ok bool) {
	host, port, ok = matchLocalHostPort(s)
	if !ok {
		return "", "", false
	}
	if host == "[::1]" {
		host = "::1"
	}
	return host, port, true
}

func isASCIIHTTPScheme(s string) (rest string, isHTTP bool, ok bool) {
	if len(s) >= 7 && asciiEqualFold(s[:7], "http://") {
		return s[7:], true, true
	}
	if len(s) >= 8 && asciiEqualFold(s[:8], "https://") {
		return s[8:], false, true
	}
	return "", false, false
}

func isJSONContentTypePrefix(s string) bool {
	const prefix = "application/json"
	if len(s) < len(prefix) || !asciiEqualFold(s[:len(prefix)], prefix) {
		return false
	}
	if len(s) == len(prefix) {
		return true
	}
	rest := s[len(prefix):]
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case ';':
			return true
		case ' ', '\t', '\n', '\f', '\r':
			continue
		default:
			return false
		}
	}
	return false
}

func IsAllowedHostHeader(hostHeader string) bool {
	trimmed := strings.TrimSpace(hostHeader)
	_, _, ok := matchLocalHostPort(trimmed)
	return ok
}

func IsAllowedOriginHeader(originHeader, hostHeader string) bool {
	trimmed := strings.TrimSpace(originHeader)
	if trimmed == "" {
		return true
	}
	rest, isHTTP, ok := isASCIIHTTPScheme(trimmed)
	if !ok {
		return false
	}
	originHost, originPort, ok := parseLocalHostPort(rest)
	if !ok || !isHTTP {
		return false
	}
	trimmedHost := strings.TrimSpace(hostHeader)
	if trimmedHost != "" {
		reqHost, reqPort, hostOK := parseLocalHostPort(trimmedHost)
		if !hostOK {
			reqHostURL, err := url.Parse("http://" + trimmedHost)
			if err != nil {
				return false
			}
			reqHost = reqHostURL.Hostname()
			reqPort = reqHostURL.Port()
		}
		if !asciiEqualFold(originHost, reqHost) && !strings.EqualFold(originHost, reqHost) {
			return false
		}
		if originPort == "" {
			originPort = "80"
		}
		if reqPort == "" {
			reqPort = "80"
		}
		if originPort != reqPort {
			return false
		}
	}
	return true
}

func IsAllowedRefererHeader(refererHeader, hostHeader string) bool {
	trimmed := strings.TrimSpace(refererHeader)
	if trimmed == "" {
		return true
	}
	refURL, err := url.Parse(trimmed)
	if err != nil || refURL.Scheme == "" || refURL.Host == "" || refURL.User != nil {
		return false
	}
	return IsAllowedOriginHeader(refURL.Scheme+"://"+refURL.Host, hostHeader)
}

func IsCrossSiteFetchHeader(secFetchSite string, allowSameSite bool) bool {
	normalized := strings.ToLower(strings.TrimSpace(secFetchSite))
	if normalized == "" || normalized == "same-origin" || normalized == "none" {
		return false
	}
	if allowSameSite && normalized == "same-site" {
		return false
	}
	return true
}

func IsJSONContentType(ct string) bool {
	return isJSONContentTypePrefix(strings.TrimSpace(ct))
}

func TimingSafeTokenMatch(provided, expected string) bool {
	if provided == "" || expected == "" {
		return false
	}
	if len(provided) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

var ErrBodyTooLarge = errors.New("request body exceeds 64 KB limit")

func ReadBoundedJSONBody(r *http.Request, maxBytes int64) (map[string]any, int, error) {
	if maxBytes <= 0 {
		maxBytes = MaxRequestBodyBytes
	}
	if r.ContentLength > maxBytes {
		return nil, http.StatusRequestEntityTooLarge, ErrBodyTooLarge
	}
	if rawCL := strings.TrimSpace(r.Header.Get("Content-Length")); rawCL != "" {
		if n, err := strconv.ParseInt(rawCL, 10, 64); err == nil && n > maxBytes {
			return nil, http.StatusRequestEntityTooLarge, ErrBodyTooLarge
		}
	}
	if r.Body == nil {
		return map[string]any{}, 0, nil
	}
	lr := io.LimitReader(r.Body, maxBytes+1)
	raw, err := io.ReadAll(lr)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, http.StatusRequestEntityTooLarge, ErrBodyTooLarge
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return map[string]any{}, 0, nil
	}
	var parsed any
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		return nil, http.StatusBadRequest, err
	}
	obj, ok := parsed.(map[string]any)
	if !ok || obj == nil {
		return nil, http.StatusBadRequest, errors.New("request body must be a JSON object")
	}
	return obj, 0, nil
}

func WriteJSON(w http.ResponseWriter, status int, payload any, extraHeaders ...map[string]string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	for _, hdrs := range extraHeaders {
		for k, v := range hdrs {
			w.Header().Set(k, v)
		}
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func NewHandler(
	routes []Route,
	f Front,
	assets fs.FS,
	page PageRenderer,
	appearanceFn func() (store.UIAppearance, bool),
) http.Handler {
	routeMap := make(map[string]Route, len(routes))
	for _, rt := range routes {
		routeMap[rt.Path] = rt
	}

	type cachedAsset struct {
		data        []byte
		contentType string
	}
	var assetCache map[string]cachedAsset
	if assets != nil {
		assetCache = make(map[string]cachedAsset)
		_ = fs.WalkDir(assets, "ui", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			data, rErr := fs.ReadFile(assets, p)
			if rErr != nil {
				return nil
			}
			assetCache[p] = cachedAsset{
				data:        data,
				contentType: assetContentType(p),
			}
			return nil
		})
	}

	runGuards := func(w http.ResponseWriter, r *http.Request, rt Route) bool {
		for _, g := range f.Guards {
			if ref := g(r, rt); ref != nil {
				WriteJSON(w, ref.Status, ref.Body, ref.Headers)
				return false
			}
		}
		return true
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqPath := r.URL.Path
		if reqPath == "/" || reqPath == "/index.html" {
			rt := Route{Path: reqPath, Kind: KindPage}
			if !runGuards(w, r, rt) {
				return
			}
			var app store.UIAppearance
			var hasApp bool
			if appearanceFn != nil {
				app, hasApp = appearanceFn()
			}
			popout := r.URL.Query().Get("popout") == "1"
			html := page.Render(app, hasApp, Token(f.PageToken), popout)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Referrer-Policy", "no-referrer")
			if f.PageCSP != "" {
				w.Header().Set("Content-Security-Policy", f.PageCSP)
			}
			for k, v := range f.ExtraPageHeaders {
				w.Header().Set(k, v)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(html)
			return
		}

		if reqPath == "/preload.js" {
			rt := Route{Path: reqPath, Kind: KindAsset}
			if !runGuards(w, r, rt) {
				return
			}
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.WriteHeader(http.StatusOK)
			if f.Preload != nil {
				_, _ = w.Write(f.Preload())
			}
			return
		}

		if strings.HasPrefix(reqPath, "/ui/") {
			rt := Route{Path: reqPath, Kind: KindAsset}
			if !runGuards(w, r, rt) {
				return
			}
			cleanRel := strings.TrimPrefix(path.Clean(reqPath), "/")
			if !strings.HasPrefix(cleanRel, "ui/") || strings.Contains(cleanRel, "..") || assets == nil {
				http.Error(w, f.NotFoundBody, http.StatusNotFound)
				return
			}
			var (
				data        []byte
				contentType string
			)
			if cached, ok := assetCache[cleanRel]; ok {
				data = cached.data
				contentType = cached.contentType
			} else {
				var err error
				data, err = fs.ReadFile(assets, cleanRel)
				if err != nil {
					http.Error(w, f.NotFoundBody, http.StatusNotFound)
					return
				}
				contentType = assetContentType(cleanRel)
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Referrer-Policy", "no-referrer")
			if f.AssetHeaders != nil {
				for k, v := range f.AssetHeaders(reqPath) {
					w.Header().Set(k, v)
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}

		if rt, ok := routeMap[reqPath]; ok {
			if f.Serves != nil && !f.Serves(rt.Kind) {
				http.Error(w, f.NotFoundBody, http.StatusNotFound)
				return
			}
			if !runGuards(w, r, rt) {
				return
			}
			rt.Handle(r.Context(), w, r, f)
			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(f.NotFoundBody))
	})
}

func assetContentType(p string) string {
	switch path.Ext(p) {
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "application/javascript; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".html":
		return "text/html; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}
