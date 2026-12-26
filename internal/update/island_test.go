package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func genTestEd25519Keypair(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	return priv, string(pemBytes)
}

func TestVerifyIslandSignature_RealRepoLatestJSON(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "latest.json"))
	if err != nil {
		t.Fatalf("read repo latest.json: %v", err)
	}
	var rel Release
	if err := json.Unmarshal(raw, &rel); err != nil {
		t.Fatalf("unmarshal latest.json: %v", err)
	}
	if rel.IslandWinX64 == nil {
		t.Fatal("latest.json missing islandWinX64 entry")
	}
	if err := VerifyIslandSignature(rel.Version, rel.Tag, *rel.IslandWinX64, DefaultPublicKeyPEM, ManifestKeyID); err != nil {
		t.Fatalf("real latest.json islandWinX64 signature failed verification: %v", err)
	}
}

func TestVerifyIslandSignature_RejectsDomainConfusionAndTampering(t *testing.T) {
	priv, pubPEM := genTestEd25519Keypair(t)
	peBytes := append([]byte("MZ"), make([]byte, 128)...)
	sum := sha256.Sum256(peBytes)
	shaHex := hex.EncodeToString(sum[:])

	asset := IslandAsset{
		AssetName:      IslandWinX64AssetName,
		AssetURL:       "https://github.com/" + Repo + "/releases/download/v1.22.0/" + IslandWinX64AssetName,
		AssetSHA256:    shaHex,
		SignatureAlg:   ManifestSignatureAlg,
		SignatureKeyID: ManifestKeyID,
	}

	// Domain-separated signature must succeed.
	payload, err := BuildIslandSigningPayload("1.22.0", "v1.22.0", asset)
	if err != nil {
		t.Fatalf("BuildIslandSigningPayload: %v", err)
	}
	asset.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(payload)))
	if err := VerifyIslandSignature("1.22.0", "v1.22.0", asset, pubPEM, ManifestKeyID); err != nil {
		t.Fatalf("valid island signature rejected: %v", err)
	}

	// Root manifest domain signature must be rejected (domain separation).
	rootPayload, err := BuildManifestSigningPayload(Release{
		Version:     "1.22.0",
		Tag:         "v1.22.0",
		AssetName:   asset.AssetName,
		AssetURL:    asset.AssetURL,
		AssetSHA256: asset.AssetSHA256,
	})
	if err != nil {
		t.Fatalf("BuildManifestSigningPayload: %v", err)
	}
	badDomain := asset
	badDomain.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(rootPayload)))
	if err := VerifyIslandSignature("1.22.0", "v1.22.0", badDomain, pubPEM, ManifestKeyID); !errors.Is(err, ErrSignature) {
		t.Fatalf("expected ErrSignature for domain confusion, got %v", err)
	}

	// Tampered SHA-256 must be rejected.
	tampered := asset
	tampered.AssetSHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
	if err := VerifyIslandSignature("1.22.0", "v1.22.0", tampered, pubPEM, ManifestKeyID); !errors.Is(err, ErrSignature) {
		t.Fatalf("expected ErrSignature for tampered sha, got %v", err)
	}
}

func makeMinimalPE64(extra int) []byte {
	buf := make([]byte, 0x46+extra)
	buf[0] = 'M'
	buf[1] = 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], 0x40)
	copy(buf[0x40:0x44], []byte{'P', 'E', 0, 0})
	binary.LittleEndian.PutUint16(buf[0x44:0x46], 0x8664)
	return buf
}

func TestEnsureIslandWinX64_SignedDownloadRejectsTamperAndCaches(t *testing.T) {
	priv, pubPEM := genTestEd25519Keypair(t)
	peBytes := makeMinimalPE64(256)
	sum := sha256.Sum256(peBytes)
	shaHex := hex.EncodeToString(sum[:])

	asset := IslandAsset{
		AssetName:      IslandWinX64AssetName,
		AssetURL:       "https://github.com/" + Repo + "/releases/download/v1.22.0/" + IslandWinX64AssetName,
		AssetSHA256:    shaHex,
		SignatureAlg:   ManifestSignatureAlg,
		SignatureKeyID: ManifestKeyID,
	}
	payload, _ := BuildIslandSigningPayload("1.22.0", "v1.22.0", asset)
	asset.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(payload)))

	manifestBytes, _ := json.Marshal(Release{
		Version:      "1.22.0",
		Tag:          "v1.22.0",
		IslandWinX64: &asset,
	})

	// 1. Tampered 1-byte download must fail with ErrIntegrity and write nothing.
	tamperedPE := append([]byte(nil), peBytes...)
	tamperedPE[len(tamperedPE)-1] ^= 0xFF
	badDst := filepath.Join(t.TempDir(), "bin", IslandWinX64AssetName)
	badCoord := NewCoordinator(
		WithCurrentVersion("1.22.0"),
		WithPublicKeyPEM(pubPEM),
		WithFetcher(func(_ context.Context, rawURL string, _ int64) ([]byte, error) {
			if rawURL == LatestManifestRawURL || rawURL == LatestManifestJsdelivr {
				return manifestBytes, nil
			}
			return tamperedPE, nil
		}),
	)
	if _, err := badCoord.EnsureIslandWinX64(context.Background(), badDst, SourceOfficial); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("expected ErrIntegrity on 1-byte tamper, got %v", err)
	}
	if _, err := os.Stat(badDst); !os.IsNotExist(err) {
		t.Fatalf("tampered island binary must not be written to disk")
	}

	// 2. Valid signed download writes binary and verified sidecar; second call reuses cache without network.
	fetchCount := 0
	goodDst := filepath.Join(t.TempDir(), "bin", IslandWinX64AssetName)
	goodCoord := NewCoordinator(
		WithCurrentVersion("1.22.0"),
		WithPublicKeyPEM(pubPEM),
		WithFetcher(func(_ context.Context, rawURL string, _ int64) ([]byte, error) {
			fetchCount++
			if rawURL == LatestManifestRawURL || rawURL == LatestManifestJsdelivr {
				return manifestBytes, nil
			}
			return peBytes, nil
		}),
	)
	gotPath, err := goodCoord.EnsureIslandWinX64(context.Background(), goodDst, SourceOfficial)
	if err != nil {
		t.Fatalf("EnsureIslandWinX64 failed: %v", err)
	}
	if gotPath != goodDst {
		t.Fatalf("gotPath = %q, want %q", gotPath, goodDst)
	}
	if fetchCount != 2 {
		t.Fatalf("expected 2 fetches (manifest + exe), got %d", fetchCount)
	}
	if _, err := goodCoord.EnsureIslandWinX64(context.Background(), goodDst, SourceOfficial); err != nil {
		t.Fatalf("cached EnsureIslandWinX64 failed: %v", err)
	}
	if fetchCount != 2 {
		t.Fatalf("expected cached reuse with 0 extra fetches, got total %d", fetchCount)
	}

	// 3. Forged 64-byte MZ stub must not be trusted from cache.
	forgedDst := filepath.Join(t.TempDir(), IslandWinX64AssetName)
	if err := os.WriteFile(forgedDst, append([]byte("MZ"), make([]byte, 62)...), 0o600); err != nil {
		t.Fatal(err)
	}
	noNetCoord := NewCoordinator(
		WithCurrentVersion("1.22.0"),
		WithPublicKeyPEM(pubPEM),
		WithFetcher(func(_ context.Context, _ string, _ int64) ([]byte, error) {
			return nil, errors.New("network unavailable")
		}),
	)
	if _, err := noNetCoord.EnsureIslandWinX64(context.Background(), forgedDst, SourceOfficial); err == nil {
		t.Fatalf("expected forged 64-byte MZ cache to be rejected")
	}

	// 4. Signed binary older than currentVersion must be rejected (anti-rollback).
	rollbackDst := filepath.Join(t.TempDir(), "rollback", IslandWinX64AssetName)
	rollbackCoord := NewCoordinator(
		WithCurrentVersion("9.9.9"),
		WithPublicKeyPEM(pubPEM),
		WithFetcher(func(_ context.Context, rawURL string, _ int64) ([]byte, error) {
			if rawURL == LatestManifestRawURL || rawURL == LatestManifestJsdelivr {
				return manifestBytes, nil
			}
			return peBytes, nil
		}),
	)
	if _, err := rollbackCoord.EnsureIslandWinX64(context.Background(), rollbackDst, SourceOfficial); !errors.Is(err, ErrRollbackRejected) {
		t.Fatalf("expected ErrRollbackRejected for v1.22.0 with current 9.9.9, got %v", err)
	}
	if _, err := rollbackCoord.EnsureIslandWinX64(context.Background(), goodDst, SourceOfficial); !errors.Is(err, ErrRollbackRejected) {
		t.Fatalf("expected cached v1.22.0 to be rejected when current is 9.9.9, got %v", err)
	}

	// 5. Tampering 1 byte of cached executable invalidates cache reuse.
	tamperedCache := append([]byte(nil), peBytes...)
	tamperedCache[len(tamperedCache)-1] ^= 0x01
	if err := os.WriteFile(goodDst, tamperedCache, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := noNetCoord.EnsureIslandWinX64(context.Background(), goodDst, SourceOfficial); err == nil {
		t.Fatalf("expected tampered cached executable to be rejected")
	}
}
