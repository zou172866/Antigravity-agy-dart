package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	IslandWinX64AssetName     = "agy-dart-island-win-x64.exe"
	IslandBinarySigningDomain = "agy-dart-island-binary-v1"
	IslandWinX64Platform      = "win32-x64"
	MaxIslandBinaryBytes      = 8 << 20
)

var (
	ErrIslandUnavailable = errors.New("update: verified island binary entry unavailable in release manifest")
	ErrInvalidPEBinary   = errors.New("update: downloaded island binary is not a valid Windows PE executable")
	ErrRollbackRejected  = errors.New("update: refusing signed downgrade older than current version")
)

type verifiedIslandCache struct {
	Version string      `json:"version"`
	Tag     string      `json:"tag"`
	Asset   IslandAsset `json:"asset"`
}

type IslandAsset struct {
	Version        string `json:"version,omitempty"`
	Tag            string `json:"tag,omitempty"`
	Platform       string `json:"platform,omitempty"`
	AssetName      string `json:"assetName"`
	AssetURL       string `json:"assetUrl"`
	AssetSHA256    string `json:"assetSha256"`
	SignatureAlg   string `json:"signatureAlg"`
	SignatureKeyID string `json:"signatureKeyId"`
	Signature      string `json:"signature"`
}

func BuildIslandSigningPayload(version, tag string, asset IslandAsset) (string, error) {
	ver := strings.TrimSpace(version)
	if ver == "" {
		ver = strings.TrimSpace(asset.Version)
	}
	relTag := strings.TrimSpace(tag)
	if relTag == "" {
		relTag = strings.TrimSpace(asset.Tag)
	}
	platform := strings.TrimSpace(asset.Platform)
	if platform == "" {
		platform = IslandWinX64Platform
	}
	name := strings.TrimSpace(asset.AssetName)
	assetURL := strings.TrimSpace(asset.AssetURL)
	sha := strings.ToLower(strings.TrimSpace(asset.AssetSHA256))
	if ver == "" || relTag == "" || platform == "" || name == "" || assetURL == "" || !sha256HexRE.MatchString(sha) {
		return "", ErrSignature
	}
	for _, s := range []string{ver, relTag, platform, name, assetURL} {
		if strings.ContainsAny(s, "\r\n\x00") {
			return "", ErrSignature
		}
	}
	return strings.Join([]string{
		IslandBinarySigningDomain,
		"version=" + ver,
		"tag=" + relTag,
		"platform=" + platform,
		"assetName=" + name,
		"assetUrl=" + assetURL,
		"assetSha256=" + sha,
	}, "\n") + "\n", nil
}

// VerifyIslandSignature unconditionally validates the domain-separated Ed25519 signature,
// canonical GitHub Release URL, asset name, and SHA-256 format of an island binary entry.
func VerifyIslandSignature(version, tag string, asset IslandAsset, pubKeyPEM string, expectedKeyID string) error {
	if asset.Platform != "" && strings.TrimSpace(asset.Platform) != IslandWinX64Platform {
		return ErrSignature
	}
	ver := strings.TrimSpace(version)
	if ver == "" {
		ver = strings.TrimSpace(asset.Version)
	}
	relTag := strings.TrimSpace(tag)
	if relTag == "" {
		relTag = strings.TrimSpace(asset.Tag)
	}
	if asset.Version != "" && ver != "" && strings.TrimSpace(asset.Version) != ver {
		return ErrSignature
	}
	if asset.Tag != "" && relTag != "" && strings.TrimSpace(asset.Tag) != relTag {
		return ErrSignature
	}
	parsedVer, err := ParseSemVer(ver)
	if err != nil || len(parsedVer.Pre) > 0 {
		return ErrSignature
	}
	if relTag == "" {
		relTag = "v" + parsedVer.String()
	}
	parsedTag, err := ParseSemVer(relTag)
	if err != nil || len(parsedTag.Pre) > 0 || parsedTag.Compare(parsedVer) != 0 {
		return ErrSignature
	}

	name := strings.TrimSpace(asset.AssetName)
	if name != IslandWinX64AssetName {
		return ErrSignature
	}
	u, err := ValidateDownloadURL(asset.AssetURL)
	if err != nil {
		return ErrDisallowedURL
	}
	expectedURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", Repo, relTag, IslandWinX64AssetName)
	if u.String() != expectedURL {
		return ErrDisallowedURL
	}
	if !strings.EqualFold(strings.TrimSpace(asset.SignatureAlg), ManifestSignatureAlg) {
		return ErrSignature
	}
	if expectedKeyID != "" && strings.TrimSpace(asset.SignatureKeyID) != expectedKeyID {
		return ErrSignature
	}
	sigB64 := strings.TrimSpace(asset.Signature)
	if sigB64 == "" || len(sigB64) > 256 {
		return ErrSignature
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize || base64.StdEncoding.EncodeToString(sig) != sigB64 {
		return ErrSignature
	}
	payload, err := BuildIslandSigningPayload(parsedVer.String(), relTag, asset)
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

func isPEExecutable(b []byte) bool {
	if len(b) < 68 || b[0] != 'M' || b[1] != 'Z' {
		return false
	}
	peOff := binary.LittleEndian.Uint32(b[0x3c:0x40])
	if peOff < 64 || uint64(peOff)+6 > uint64(len(b)) {
		return false
	}
	if b[peOff] != 'P' || b[peOff+1] != 'E' || b[peOff+2] != 0 || b[peOff+3] != 0 {
		return false
	}
	return binary.LittleEndian.Uint16(b[peOff+4:peOff+6]) == 0x8664
}

func islandMetaPath(dstPath string) string {
	return dstPath + ".verified.json"
}

func (c *Coordinator) verifyCachedIsland(dstPath string) bool {
	existing, err := os.ReadFile(dstPath)
	if err != nil || !isPEExecutable(existing) {
		return false
	}
	rawMeta, err := os.ReadFile(islandMetaPath(dstPath))
	if err != nil {
		return false
	}
	var meta verifiedIslandCache
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return false
	}
	metaVer, err := ParseSemVer(meta.Version)
	if err != nil {
		return false
	}
	if curVer, cErr := ParseSemVer(c.currentVersion); cErr == nil && metaVer.Compare(curVer) < 0 {
		return false
	}
	if err := VerifyIslandSignature(meta.Version, meta.Tag, meta.Asset, c.publicKeyPEM, ManifestKeyID); err != nil {
		return false
	}
	return VerifySHA256(existing, meta.Asset.AssetSHA256) == nil
}

func writeVerifiedIslandCache(dstPath string, rel Release, asset IslandAsset) error {
	meta := verifiedIslandCache{
		Version: rel.Version,
		Tag:     rel.Tag,
		Asset:   asset,
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	metaPath := islandMetaPath(dstPath)
	dir := filepath.Dir(metaPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpPath := fmt.Sprintf("%s.tmp.%d", metaPath, os.Getpid())
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, metaPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// EnsureIslandWinX64 verifies a cached native Windows x64 island executable or downloads
// it on demand from the signed release manifest with unconditional Ed25519 + SHA-256 verification.
func (c *Coordinator) EnsureIslandWinX64(ctx context.Context, dstPath string, source Source) (string, error) {
	if strings.TrimSpace(dstPath) == "" {
		return "", errors.New("update: empty island destination path")
	}
	if c.verifyCachedIsland(dstPath) {
		return dstPath, nil
	}
	if source == "" {
		source = SourceAuto
	}
	if source != SourceAuto && source != SourceOfficial && source != SourceCN {
		return "", ErrInvalidSource
	}

	candidates := c.manifestCandidates(source)
	var rel Release
	var verifiedAsset *IslandAsset
	var lastErr error
	for _, u := range candidates {
		body, err := c.fetchFn(ctx, u, MaxManifestBytes)
		if err != nil {
			lastErr = err
			continue
		}
		var parsed Release
		if err := json.Unmarshal(body, &parsed); err != nil {
			lastErr = err
			continue
		}
		if parsed.IslandWinX64 == nil {
			lastErr = ErrIslandUnavailable
			continue
		}
		if err := VerifyIslandSignature(parsed.Version, parsed.Tag, *parsed.IslandWinX64, c.publicKeyPEM, ManifestKeyID); err != nil {
			lastErr = err
			continue
		}
		parsedVer, vErr := ParseSemVer(parsed.Version)
		if vErr != nil {
			lastErr = vErr
			continue
		}
		if curVer, cErr := ParseSemVer(c.currentVersion); cErr == nil && parsedVer.Compare(curVer) < 0 {
			lastErr = fmt.Errorf("%w: island %s < current %s", ErrRollbackRejected, parsed.Version, c.currentVersion)
			continue
		}
		rel = parsed
		verifiedAsset = parsed.IslandWinX64
		lastErr = nil
		break
	}
	if verifiedAsset == nil {
		if lastErr != nil {
			return "", lastErr
		}
		return "", ErrIslandUnavailable
	}

	dlCandidates := BuildDownloadCandidates(verifiedAsset.AssetURL, source, c.lang)
	if len(dlCandidates) == 0 {
		return "", ErrDisallowedURL
	}
	var payload []byte
	var dlErr error
	for _, u := range dlCandidates {
		if _, err := ValidateDownloadURL(u); err != nil {
			dlErr = err
			continue
		}
		buf, err := c.fetchFn(ctx, u, MaxIslandBinaryBytes)
		if err != nil {
			dlErr = err
			continue
		}
		if err := VerifySHA256(buf, verifiedAsset.AssetSHA256); err != nil {
			dlErr = err
			continue
		}
		if !isPEExecutable(buf) {
			dlErr = ErrInvalidPEBinary
			continue
		}
		payload = buf
		dlErr = nil
		break
	}
	if dlErr != nil {
		return "", dlErr
	}
	if err := SwapBinary(dstPath, payload, true); err != nil {
		return "", err
	}
	if err := writeVerifiedIslandCache(dstPath, rel, *verifiedAsset); err != nil {
		return "", err
	}
	return dstPath, nil
}
