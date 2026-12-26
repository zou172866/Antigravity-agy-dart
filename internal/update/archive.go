package update

import (
	"agy-dart/internal/lazyre"
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode/utf8"
)

const (
	DefaultMaxDownloadBytes     = 16 << 20
	DefaultMaxUncompressedBytes = 48 << 20
	MaxArchiveEntries           = 4096
	ManifestSignatureAlg        = "ed25519"
	ManifestKeyID               = "v1"
)

var (
	ErrIntegrity       = errors.New("update: integrity verification failed")
	ErrSignature       = errors.New("update: signature verification failed")
	ErrDisallowedURL   = errors.New("update: disallowed download URL")
	ErrArchiveTooLarge = errors.New("update: archive exceeds size limit")
	ErrUnsafeArchive   = errors.New("update: unsafe or malformed archive")
)

var AllowedDownloadHosts = map[string]bool{
	"api.github.com":                       true,
	"github.com":                           true,
	"codeload.github.com":                  true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
	"raw.githubusercontent.com":            true,
	"cdn.jsdelivr.net":                     true,
	"ghfast.top":                           true,
	"gh-proxy.com":                         true,
}

var (
	sha256HexRE     = lazyre.New(`^[0-9a-fA-F]{64}$`)
	winReservedRE   = lazyre.New(`(?i)^(?:con|prn|aux|nul|com[0-9]|lpt[0-9])(?:\.|$)`)
	invalidPathChar = lazyre.New(`[\\:*?"<>|\x00-\x1f\x7f]`)
)

func VerifySHA256(data []byte, expectedHex string) error {
	clean := strings.TrimSpace(expectedHex)
	if !sha256HexRE.MatchString(clean) {
		return ErrIntegrity
	}
	expected, err := hex.DecodeString(strings.ToLower(clean))
	if err != nil {
		return ErrIntegrity
	}
	actual := sha256.Sum256(data)
	if len(expected) != len(actual) || subtle.ConstantTimeCompare(actual[:], expected) != 1 {
		return ErrIntegrity
	}
	return nil
}

func BuildManifestSigningPayload(r Release) (string, error) {
	ver := strings.TrimSpace(r.Version)
	tag := strings.TrimSpace(r.Tag)
	name := strings.TrimSpace(r.AssetName)
	assetURL := strings.TrimSpace(r.AssetURL)
	sha := strings.ToLower(strings.TrimSpace(r.AssetSHA256))
	if ver == "" || tag == "" || name == "" || assetURL == "" || !sha256HexRE.MatchString(sha) {
		return "", ErrSignature
	}
	for _, s := range []string{ver, tag, name, assetURL} {
		if strings.ContainsAny(s, "\r\n\x00") {
			return "", ErrSignature
		}
	}
	return strings.Join([]string{
		"agy-dart-release-manifest-v1",
		"version=" + ver,
		"tag=" + tag,
		"assetName=" + name,
		"assetUrl=" + assetURL,
		"assetSha256=" + sha,
	}, "\n") + "\n", nil
}

func VerifyManifestSignature(r Release, pubKeyPEM string, expectedKeyID string) error {
	if !strings.EqualFold(strings.TrimSpace(r.SignatureAlg), ManifestSignatureAlg) {
		return ErrSignature
	}
	if expectedKeyID != "" && strings.TrimSpace(r.SignatureKeyID) != expectedKeyID {
		return ErrSignature
	}
	sigB64 := strings.TrimSpace(r.Signature)
	if sigB64 == "" || len(sigB64) > 256 {
		return ErrSignature
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return ErrSignature
	}
	payload, err := BuildManifestSigningPayload(r)
	if err != nil {
		return err
	}
	pub, err := parseEd25519PublicKeyPEM(pubKeyPEM)
	if err != nil {
		return ErrSignature
	}
	if !ed25519.Verify(pub, []byte(payload), sig) {
		return ErrSignature
	}
	return nil
}

func parseEd25519PublicKeyPEM(pemText string) (ed25519.PublicKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemText)))
	if block == nil {
		return nil, ErrSignature
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	edPub, ok := key.(ed25519.PublicKey)
	if !ok || len(edPub) != ed25519.PublicKeySize {
		return nil, ErrSignature
	}
	return edPub, nil
}

func ValidateDownloadURL(rawURL string) (*url.URL, error) {
	return validateDownloadURLInternal(rawURL, true, 0)
}

func ValidateAssetURL(rawURL string) (*url.URL, error) {
	return validateDownloadURLInternal(rawURL, false, 0)
}

func ValidateReleaseURL(rawURL string) (*url.URL, error) {
	clean := strings.TrimSpace(rawURL)
	if clean == "" || hasUnsafeCanonicalURL(clean) {
		return nil, ErrDisallowedURL
	}
	u, err := url.Parse(clean)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return nil, ErrDisallowedURL
	}
	if strings.ToLower(u.Hostname()) != "github.com" {
		return nil, fmt.Errorf("%w: release host %s", ErrDisallowedURL, u.Hostname())
	}
	if !hasSafeRepoPathPrefix(u, "/"+Repo+"/") {
		return nil, fmt.Errorf("%w: release path %s", ErrDisallowedURL, u.Path)
	}
	return u, nil
}

func hasUnsafeCanonicalURL(raw string) bool {
	if strings.ContainsAny(raw, "?#\\") {
		return true
	}
	lower := strings.ToLower(raw)
	return strings.Contains(lower, "%2e") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") ||
		strings.Contains(lower, "%252e") || strings.Contains(lower, "%252f") || strings.Contains(lower, "%255c")
}

func hasSafeRepoPathPrefix(u *url.URL, prefix string) bool {
	escaped := u.EscapedPath()
	lowerEsc := strings.ToLower(escaped)
	if strings.Contains(escaped, "..") || strings.Contains(escaped, `\`) ||
		strings.Contains(lowerEsc, "%2e") || strings.Contains(lowerEsc, "%2f") || strings.Contains(lowerEsc, "%5c") ||
		strings.Contains(lowerEsc, "%252e") || strings.Contains(lowerEsc, "%252f") || strings.Contains(lowerEsc, "%255c") {
		return false
	}
	return strings.HasPrefix(strings.ToLower(u.Path), strings.ToLower(prefix))
}

func validateDownloadURLInternal(rawURL string, allowRedirectTargets bool, depth int) (*url.URL, error) {
	if depth > 1 {
		return nil, ErrDisallowedURL
	}
	clean := strings.TrimSpace(rawURL)
	if clean == "" {
		return nil, ErrDisallowedURL
	}
	u, err := url.Parse(clean)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, ErrDisallowedURL
	}
	if u.Port() != "" {
		return nil, ErrDisallowedURL
	}
	if !allowRedirectTargets && (u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || hasUnsafeCanonicalURL(clean)) {
		return nil, ErrDisallowedURL
	}
	host := strings.ToLower(u.Hostname())
	if !AllowedDownloadHosts[host] {
		return nil, fmt.Errorf("%w: %s", ErrDisallowedURL, host)
	}
	switch host {
	case "github.com":
		if !hasSafeRepoPathPrefix(u, "/"+Repo+"/releases/download/") {
			return nil, fmt.Errorf("%w: %s", ErrDisallowedURL, u.Path)
		}
	case "raw.githubusercontent.com", "codeload.github.com":
		if !hasSafeRepoPathPrefix(u, "/"+Repo+"/") {
			return nil, fmt.Errorf("%w: %s", ErrDisallowedURL, u.Path)
		}
	case "api.github.com":
		if !hasSafeRepoPathPrefix(u, "/repos/"+Repo+"/") {
			return nil, fmt.Errorf("%w: %s", ErrDisallowedURL, u.Path)
		}
	case "cdn.jsdelivr.net":
		if !hasSafeRepoPathPrefix(u, "/gh/"+Repo+"@") {
			return nil, fmt.Errorf("%w: %s", ErrDisallowedURL, u.Path)
		}
	case "ghfast.top", "gh-proxy.com":
		inner := strings.TrimPrefix(u.Path, "/")
		if inner == "" || strings.Contains(u.RawPath, "%") {
			return nil, ErrDisallowedURL
		}
		if _, err := validateDownloadURLInternal(inner, false, depth+1); err != nil {
			return nil, ErrDisallowedURL
		}
	case "objects.githubusercontent.com", "release-assets.githubusercontent.com":
		if !allowRedirectTargets {
			return nil, fmt.Errorf("%w: %s", ErrDisallowedURL, host)
		}
	}
	return u, nil
}

func ExtractTarGz(compressed []byte, maxUncompressedBytes int64) (map[string][]byte, error) {
	if maxUncompressedBytes <= 0 {
		maxUncompressedBytes = DefaultMaxUncompressedBytes
	}
	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsafeArchive, err)
	}
	defer gz.Close()

	limited := io.LimitReader(gz, maxUncompressedBytes+1)
	tr := tar.NewReader(limited)

	var entries []tarRawEntry
	seen := make(map[string]bool)
	var totalBytes int64

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if totalBytes >= maxUncompressedBytes {
				return nil, ErrArchiveTooLarge
			}
			return nil, fmt.Errorf("%w: %v", ErrUnsafeArchive, err)
		}
		if len(seen) >= MaxArchiveEntries {
			return nil, ErrUnsafeArchive
		}

		switch hdr.Typeflag {
		case tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			continue
		case tar.TypeDir:
			if hdr.Size != 0 {
				return nil, ErrUnsafeArchive
			}
		case tar.TypeReg, tar.TypeRegA:
			if hdr.Size < 0 || hdr.Size > maxUncompressedBytes {
				return nil, ErrArchiveTooLarge
			}
		default:
			return nil, fmt.Errorf("%w: unsupported tar entry type %q", ErrUnsafeArchive, hdr.Typeflag)
		}

		if !utf8.ValidString(hdr.Name) {
			return nil, ErrUnsafeArchive
		}
		cleanName := hdr.Name
		if hdr.Typeflag == tar.TypeDir {
			cleanName = strings.TrimSuffix(cleanName, "/")
		}
		parts, err := validateArchivePath(cleanName)
		if err != nil {
			return nil, err
		}

		key := strings.ToLower(strings.Join(parts, "/"))
		if seen[key] {
			return nil, fmt.Errorf("%w: duplicate entry %s", ErrUnsafeArchive, hdr.Name)
		}
		seen[key] = true

		var data []byte
		if hdr.Typeflag != tar.TypeDir {
			totalBytes += hdr.Size
			if totalBytes > maxUncompressedBytes {
				return nil, ErrArchiveTooLarge
			}
			data = make([]byte, hdr.Size)
			if _, err := io.ReadFull(tr, data); err != nil {
				if totalBytes >= maxUncompressedBytes {
					return nil, ErrArchiveTooLarge
				}
				return nil, fmt.Errorf("%w: %v", ErrUnsafeArchive, err)
			}
		}
		entries = append(entries, tarRawEntry{
			parts: parts,
			isDir: hdr.Typeflag == tar.TypeDir,
			data:  data,
		})
	}

	var extra [1]byte
	if n, _ := limited.Read(extra[:]); n > 0 {
		return nil, ErrArchiveTooLarge
	}

	stripRoot := shouldStripSingleRoot(entries)
	files := make(map[string][]byte, len(entries))
	for _, ent := range entries {
		if ent.isDir {
			continue
		}
		parts := ent.parts
		if stripRoot {
			if len(parts) < 2 {
				continue
			}
			parts = parts[1:]
		}
		files[strings.Join(parts, "/")] = ent.data
	}
	return files, nil
}

type tarRawEntry struct {
	parts []string
	isDir bool
	data  []byte
}

func shouldStripSingleRoot(entries []tarRawEntry) bool {
	if len(entries) == 0 {
		return false
	}
	var root string
	hasNested := false
	for _, ent := range entries {
		if len(ent.parts) == 0 {
			return false
		}
		if root == "" {
			root = ent.parts[0]
		} else if ent.parts[0] != root {
			return false
		}
		if len(ent.parts) >= 2 {
			hasNested = true
		}
	}
	return hasNested
}

func validateArchivePath(raw string) ([]string, error) {
	if raw == "" || strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "\\") {
		return nil, fmt.Errorf("%w: absolute or empty path %q", ErrUnsafeArchive, raw)
	}
	parts := strings.Split(raw, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, fmt.Errorf("%w: invalid segment in %q", ErrUnsafeArchive, raw)
		}
		if invalidPathChar.MatchString(part) || strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".") {
			return nil, fmt.Errorf("%w: invalid characters in %q", ErrUnsafeArchive, raw)
		}
		if winReservedRE.MatchString(part) {
			return nil, fmt.Errorf("%w: reserved name in %q", ErrUnsafeArchive, raw)
		}
	}
	return parts, nil
}
