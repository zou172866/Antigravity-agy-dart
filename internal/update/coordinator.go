package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/buildinfo"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
)

const (
	Repo                   = "zou172866/Antigravity-agy-dart"
	LatestManifestRawURL   = "https://raw.githubusercontent.com/" + Repo + "/main/latest.json"
	LatestManifestJsdelivr = "https://cdn.jsdelivr.net/gh/" + Repo + "@main/latest.json"
	DefaultPublicKeyPEM    = "-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEAvNHsUNkBkPc5D7eJcphxEOnR4PV/5n6kvmcZHIz8utc=\n-----END PUBLIC KEY-----"
	UpdateMarkerFilename   = ".update-in-progress"
	MaxManifestBytes       = 64 * 1024
)

var CNMirrorPrefixes = []string{
	"https://ghfast.top/",
	"https://gh-proxy.com/",
}

var (
	ErrUpdateBusy             = errors.New("update: operation already in progress")
	ErrNoUpdate               = errors.New("update: already at latest version")
	ErrInvalidSource          = errors.New("update: invalid update source")
	ErrNonSingleBinaryRelease = errors.New("update: refusing to overwrite single-binary installation with non-singleBinary release")
)

type Source string

const (
	SourceAuto     Source = "auto"
	SourceOfficial Source = "official"
	SourceCN       Source = "cn"
)

type Release struct {
	Version           string `json:"version"`
	Tag               string `json:"tag"`
	AssetName         string `json:"assetName"`
	AssetURL          string `json:"assetUrl"`
	AssetSHA256       string `json:"assetSha256"`
	SignatureAlg      string `json:"signatureAlg,omitempty"`
	SignatureKeyID    string `json:"signatureKeyId,omitempty"`
	Signature         string `json:"signature,omitempty"`
	ReleaseURL        string `json:"releaseUrl,omitempty"`
	SingleBinary      bool   `json:"singleBinary,omitempty"`
	SignatureVerified bool   `json:"-"`
	HasUpdate         bool   `json:"-"`
}

type State struct {
	Status          string    `json:"status"`
	Busy            bool      `json:"busy"`
	CurrentVersion  string    `json:"currentVersion"`
	LatestVersion   string    `json:"latestVersion"`
	LastCheckAt     time.Time `json:"lastCheckAt"`
	LastError       string    `json:"lastError"`
	RestartRequired bool      `json:"restartRequired"`
}

type FetchFunc func(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error)

type Option func(*Coordinator)

func WithCurrentVersion(v string) Option   { return func(c *Coordinator) { c.currentVersion = v } }
func WithExecutablePath(p string) Option   { return func(c *Coordinator) { c.executablePath = p } }
func WithInstallDir(d string) Option       { return func(c *Coordinator) { c.installDir = d } }
func WithPublicKeyPEM(pem string) Option   { return func(c *Coordinator) { c.publicKeyPEM = pem } }
func WithLang(lang string) Option          { return func(c *Coordinator) { c.lang = lang } }
func WithFetcher(fn FetchFunc) Option      { return func(c *Coordinator) { c.fetchFn = fn } }
func WithStore(db *store.DB) Option        { return func(c *Coordinator) { c.db = db } }
func WithClock(fn func() time.Time) Option { return func(c *Coordinator) { c.nowFn = fn } }
func WithRequireSignature(req bool) Option {
	return func(c *Coordinator) { c.requireSignature = req }
}

type Coordinator struct {
	currentVersion   string
	executablePath   string
	installDir       string
	publicKeyPEM     string
	lang             string
	fetchFn          FetchFunc
	db               *store.DB
	nowFn            func() time.Time
	requireSignature bool

	mu              sync.Mutex
	busy            bool
	status          string
	latestVersion   string
	lastCheckAt     time.Time
	lastError       string
	restartRequired bool

	checkMu       sync.Mutex
	checkInFlight *checkCall
}

type checkCall struct {
	done    chan struct{}
	release Release
	err     error
}

func NewCoordinator(opts ...Option) *Coordinator {
	c := &Coordinator{
		currentVersion:   buildinfo.Version,
		publicKeyPEM:     DefaultPublicKeyPEM,
		lang:             "zh",
		nowFn:            time.Now,
		status:           "idle",
		requireSignature: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if c.fetchFn == nil {
		c.fetchFn = defaultHTTPFetch
	}
	return c
}

func (c *Coordinator) Busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.busy
}

func (c *Coordinator) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return State{
		Status:          c.status,
		Busy:            c.busy,
		CurrentVersion:  c.currentVersion,
		LatestVersion:   c.latestVersion,
		LastCheckAt:     c.lastCheckAt,
		LastError:       c.lastError,
		RestartRequired: c.restartRequired,
	}
}

func (c *Coordinator) Check(ctx context.Context, source Source) (Release, error) {
	if source == "" {
		source = SourceAuto
	}
	if source != SourceAuto && source != SourceOfficial && source != SourceCN {
		return Release{}, ErrInvalidSource
	}

	c.checkMu.Lock()
	if call := c.checkInFlight; call != nil {
		c.checkMu.Unlock()
		select {
		case <-call.done:
			return call.release, call.err
		case <-ctx.Done():
			return Release{}, ctx.Err()
		}
	}
	call := &checkCall{done: make(chan struct{})}
	c.checkInFlight = call
	c.checkMu.Unlock()

	rel, err := c.doCheck(ctx, source)

	c.checkMu.Lock()
	call.release = rel
	call.err = err
	close(call.done)
	c.checkInFlight = nil
	c.checkMu.Unlock()

	return rel, err
}

func (c *Coordinator) doCheck(ctx context.Context, source Source) (Release, error) {
	candidates := c.manifestCandidates(source)
	var lastErr error
	for _, u := range candidates {
		body, err := c.fetchFn(ctx, u, MaxManifestBytes)
		if err != nil {
			lastErr = err
			continue
		}
		var rel Release
		if err := json.Unmarshal(body, &rel); err != nil {
			lastErr = err
			continue
		}
		if _, err := ParseSemVer(rel.Version); err != nil {
			lastErr = err
			continue
		}
		if _, err := ValidateAssetURL(rel.AssetURL); err != nil {
			lastErr = err
			continue
		}
		if strings.TrimSpace(rel.ReleaseURL) != "" {
			if _, err := ValidateReleaseURL(rel.ReleaseURL); err != nil {
				lastErr = err
				continue
			}
		}
		if rel.Signature != "" || c.requireSignature {
			if err := VerifyManifestSignature(rel, c.publicKeyPEM, ManifestKeyID); err != nil {
				lastErr = err
				continue
			}
			rel.SignatureVerified = true
		}

		curVer, err := ParseSemVer(c.currentVersion)
		if err == nil {
			relVer, _ := ParseSemVer(rel.Version)
			rel.HasUpdate = relVer.Compare(curVer) > 0
		}

		c.mu.Lock()
		c.status = "checked"
		c.latestVersion = rel.Version
		c.lastCheckAt = c.nowFn()
		c.lastError = ""
		c.mu.Unlock()
		c.persistState("checked")

		return rel, nil
	}

	if lastErr == nil {
		lastErr = errors.New("update: no manifest candidates")
	}
	c.mu.Lock()
	c.status = "error"
	c.lastError = lastErr.Error()
	c.lastCheckAt = c.nowFn()
	c.mu.Unlock()
	c.persistState("error")
	return Release{}, lastErr
}

func (c *Coordinator) Apply(ctx context.Context, release Release) error {
	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		return ErrUpdateBusy
	}
	c.busy = true
	c.status = "updating"
	c.lastError = ""
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		c.busy = false
		c.mu.Unlock()
	}()

	err := c.doApply(ctx, release)
	c.mu.Lock()
	if err != nil {
		c.status = "error"
		c.lastError = err.Error()
	} else {
		c.status = "updated"
		c.restartRequired = true
	}
	c.mu.Unlock()
	if err != nil {
		c.persistState("error")
	} else {
		c.persistState("updated")
	}
	return err
}

func (c *Coordinator) doApply(ctx context.Context, release Release) error {
	if _, err := ParseSemVer(release.Version); err != nil {
		return err
	}
	if _, err := ValidateAssetURL(release.AssetURL); err != nil {
		return err
	}
	if strings.TrimSpace(release.ReleaseURL) != "" {
		if _, err := ValidateReleaseURL(release.ReleaseURL); err != nil {
			return err
		}
	}
	if release.Signature != "" || c.requireSignature {
		if err := VerifyManifestSignature(release, c.publicKeyPEM, ManifestKeyID); err != nil {
			return err
		}
	}

	candidates := BuildDownloadCandidates(release.AssetURL, SourceAuto, c.lang)
	if len(candidates) == 0 {
		return ErrDisallowedURL
	}

	var payload []byte
	var dlErr error
	for _, u := range candidates {
		if _, err := ValidateDownloadURL(u); err != nil {
			dlErr = err
			continue
		}
		buf, err := c.fetchFn(ctx, u, DefaultMaxDownloadBytes)
		if err != nil {
			dlErr = err
			continue
		}
		if err := VerifySHA256(buf, release.AssetSHA256); err != nil {
			dlErr = err
			continue
		}
		payload = buf
		dlErr = nil
		break
	}
	if dlErr != nil {
		return dlErr
	}

	if c.executablePath != "" && !release.SingleBinary {
		return ErrNonSingleBinaryRelease
	}

	if release.SingleBinary && !isGzipStream(payload) {
		if c.executablePath == "" {
			return errors.New("update: executablePath is required for single-binary update")
		}
		return SwapBinary(c.executablePath, payload, runtime.GOOS == "windows")
	}

	files, err := ExtractTarGz(payload, DefaultMaxUncompressedBytes)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return ErrUnsafeArchive
	}

	if release.SingleBinary {
		binBytes, ok := findSingleBinaryInArchive(files, c.executablePath)
		if !ok {
			return ErrUnsafeArchive
		}
		return SwapBinary(c.executablePath, binBytes, runtime.GOOS == "windows")
	}

	if c.installDir == "" {
		return errors.New("update: installDir is required for archive layout update")
	}
	return applyArchiveFiles(c.installDir, files)
}

func SwapBinary(exePath string, newBytes []byte, windowsMode bool) error {
	if exePath == "" || len(newBytes) == 0 {
		return errors.New("update: invalid SwapBinary arguments")
	}
	dir := filepath.Dir(exePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmpPath := filepath.Join(dir, fmt.Sprintf(".%s.new.%d", filepath.Base(exePath), os.Getpid()))
	if err := os.WriteFile(tmpPath, newBytes, 0o755); err != nil {
		return err
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if windowsMode {
		oldPath := exePath + ".old"
		_ = os.Remove(oldPath)
		if _, err := os.Stat(exePath); err == nil {
			if err := os.Rename(exePath, oldPath); err != nil {
				return err
			}
		}
		if err := os.Rename(tmpPath, exePath); err != nil {
			_ = os.Rename(oldPath, exePath)
			return err
		}
		cleanupTmp = false
		return nil
	}

	if err := os.Rename(tmpPath, exePath); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

func applyArchiveFiles(installDir string, files map[string][]byte) error {
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return err
	}
	markerPath := filepath.Join(installDir, UpdateMarkerFilename)
	_ = os.WriteFile(markerPath, []byte(`{"phase":"applying"}`), 0o600)
	defer os.Remove(markerPath)

	for relPosix, content := range files {
		dst := filepath.Join(installDir, filepath.FromSlash(relPosix))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		tmp := dst + fmt.Sprintf(".tmp.%d", os.Getpid())
		if err := os.WriteFile(tmp, content, 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}

func findSingleBinaryInArchive(files map[string][]byte, exePath string) ([]byte, bool) {
	base := filepath.Base(exePath)
	if b, ok := files[base]; ok {
		return b, true
	}
	if b, ok := files["bin/"+base]; ok {
		return b, true
	}
	if len(files) == 1 {
		for _, b := range files {
			return b, true
		}
	}
	return nil, false
}

func isGzipStream(b []byte) bool {
	return len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b
}

func (c *Coordinator) manifestCandidates(source Source) []string {
	effective := source
	if effective == SourceAuto {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.lang)), "en") {
			effective = SourceOfficial
		} else {
			effective = SourceCN
		}
	}
	if effective == SourceCN {
		return []string{
			CNMirrorPrefixes[0] + LatestManifestRawURL,
			LatestManifestJsdelivr,
			LatestManifestRawURL,
		}
	}
	return []string{
		LatestManifestRawURL,
		LatestManifestJsdelivr,
	}
}

func BuildDownloadCandidates(assetURL string, source Source, lang string) []string {
	clean := strings.TrimSpace(assetURL)
	if clean == "" {
		return nil
	}
	if _, err := ValidateAssetURL(clean); err != nil {
		return nil
	}
	canonical := clean
	lowerClean := strings.ToLower(clean)
	for _, pfx := range CNMirrorPrefixes {
		if strings.HasPrefix(lowerClean, strings.ToLower(pfx)) {
			canonical = clean[len(pfx):]
			break
		}
	}
	effective := source
	if effective == SourceAuto || effective == "" {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "en") {
			effective = SourceOfficial
		} else {
			effective = SourceCN
		}
	}
	var mirrors []string
	if strings.HasPrefix(strings.ToLower(canonical), "https://github.com/") {
		canonical = "https://github.com/" + canonical[len("https://github.com/"):]
		for _, pfx := range CNMirrorPrefixes {
			mirrors = append(mirrors, pfx+canonical)
		}
	}
	if effective == SourceCN {
		return append(mirrors, canonical)
	}
	return append([]string{canonical}, mirrors...)
}

func (c *Coordinator) persistState(status string) {
	if c.db == nil {
		return
	}
	_ = store.SetMeta(c.db.Q, store.KeyAutoUpdateState(), store.AutoUpdateState{
		LastCheckTs: c.nowFn().UnixMilli(),
		Status:      status,
	})
}

func defaultHTTPFetch(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	u, err := ValidateDownloadURL(rawURL)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			DialContext: security.Dial(security.NetPolicy{Timeout: 10 * time.Second}),
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 4 {
				return ErrDisallowedURL
			}
			if _, err := ValidateDownloadURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "agy-dart")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("update: http status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, ErrArchiveTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrArchiveTooLarge
	}
	return data, nil
}
