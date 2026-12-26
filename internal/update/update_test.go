package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSemVerParseAndCompare(t *testing.T) {
	v1, err := ParseSemVer("v1.21.12")
	if err != nil {
		t.Fatalf("ParseSemVer: %v", err)
	}
	v2, err := ParseSemVer("1.21.13")
	if err != nil {
		t.Fatal(err)
	}
	if v1.Compare(v2) >= 0 {
		t.Fatalf("expected %s < %s", v1, v2)
	}

	pre1, _ := ParseSemVer("2.0.0-alpha.1")
	pre2, _ := ParseSemVer("2.0.0-alpha.2")
	preBeta, _ := ParseSemVer("2.0.0-beta")
	rel, _ := ParseSemVer("2.0.0+build.9")
	if pre1.Compare(pre2) >= 0 || pre2.Compare(preBeta) >= 0 || preBeta.Compare(rel) >= 0 {
		t.Fatalf("prerelease ordering failed")
	}

	for _, bad := range []string{"", "1.2", "01.2.3", "1.2.3-", "1.2.3-bad!"} {
		if _, err := ParseSemVer(bad); err == nil {
			t.Fatalf("expected error for invalid SemVer %q", bad)
		}
	}
}

type tarEntrySpec struct {
	name     string
	typeflag byte
	body     []byte
	linkname string
}

func buildTestTarGz(t *testing.T, entries []tarEntrySpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o644,
			Size:     int64(len(e.body)),
			Typeflag: tf,
			Linkname: e.linkname,
		}
		if tf == tar.TypeDir {
			hdr.Mode = 0o755
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractTarGzSecurityGuards(t *testing.T) {
	t.Run("reject_traversal", func(t *testing.T) {
		tgz := buildTestTarGz(t, []tarEntrySpec{
			{name: "pkg/../evil.txt", body: []byte("x")},
		})
		if _, err := ExtractTarGz(tgz, 1024*1024); !errors.Is(err, ErrUnsafeArchive) {
			t.Fatalf("expected ErrUnsafeArchive, got %v", err)
		}
	})

	t.Run("reject_absolute_path", func(t *testing.T) {
		tgz := buildTestTarGz(t, []tarEntrySpec{
			{name: "/etc/passwd", body: []byte("x")},
		})
		if _, err := ExtractTarGz(tgz, 1024*1024); !errors.Is(err, ErrUnsafeArchive) {
			t.Fatalf("expected ErrUnsafeArchive, got %v", err)
		}
	})

	t.Run("reject_symlink", func(t *testing.T) {
		tgz := buildTestTarGz(t, []tarEntrySpec{
			{name: "pkg/link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
		})
		if _, err := ExtractTarGz(tgz, 1024*1024); !errors.Is(err, ErrUnsafeArchive) {
			t.Fatalf("expected ErrUnsafeArchive, got %v", err)
		}
	})

	t.Run("reject_duplicate", func(t *testing.T) {
		tgz := buildTestTarGz(t, []tarEntrySpec{
			{name: "pkg/a.txt", body: []byte("1")},
			{name: "pkg/A.txt", body: []byte("2")},
		})
		if _, err := ExtractTarGz(tgz, 1024*1024); !errors.Is(err, ErrUnsafeArchive) {
			t.Fatalf("expected ErrUnsafeArchive on case-insensitive duplicate, got %v", err)
		}
	})

	t.Run("reject_zip_bomb", func(t *testing.T) {
		big := bytes.Repeat([]byte("A"), 2048)
		tgz := buildTestTarGz(t, []tarEntrySpec{
			{name: "pkg/big.bin", body: big},
		})
		if _, err := ExtractTarGz(tgz, 1024); !errors.Is(err, ErrArchiveTooLarge) {
			t.Fatalf("expected ErrArchiveTooLarge, got %v", err)
		}
	})

	t.Run("valid_strip_root", func(t *testing.T) {
		tgz := buildTestTarGz(t, []tarEntrySpec{
			{name: "agy-dart-1.22.0/", typeflag: tar.TypeDir},
			{name: "agy-dart-1.22.0/plugin.json", body: []byte(`{"name":"agy-dart"}`)},
		})
		files, err := ExtractTarGz(tgz, 1024*1024)
		if err != nil {
			t.Fatalf("ExtractTarGz: %v", err)
		}
		if string(files["plugin.json"]) != `{"name":"agy-dart"}` {
			t.Fatalf("unexpected extracted files: %+v", files)
		}
	})
}

func generateTestEd25519Keypair(t *testing.T) (string, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	return string(pemBytes), priv
}

func TestSHA256AndEd25519Verification(t *testing.T) {
	data := []byte("release-payload-bytes")
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])

	if err := VerifySHA256(data, hexSum); err != nil {
		t.Fatalf("VerifySHA256 valid: %v", err)
	}
	if err := VerifySHA256([]byte("tampered"), hexSum); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("expected ErrIntegrity, got %v", err)
	}

	pubPEM, priv := generateTestEd25519Keypair(t)
	rel := Release{
		Version:        "1.22.0",
		Tag:            "v1.22.0",
		AssetName:      "agy-dart-1.22.0.tar.gz",
		AssetURL:       "https://github.com/zou172866/Antigravity-agy-dart/releases/download/v1.22.0/agy-dart-1.22.0.tar.gz",
		AssetSHA256:    hexSum,
		SignatureAlg:   ManifestSignatureAlg,
		SignatureKeyID: ManifestKeyID,
	}
	payload, err := BuildManifestSigningPayload(rel)
	if err != nil {
		t.Fatal(err)
	}
	rel.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(payload)))

	if err := VerifyManifestSignature(rel, pubPEM, ManifestKeyID); err != nil {
		t.Fatalf("VerifyManifestSignature valid: %v", err)
	}

	tampered := rel
	tampered.AssetSHA256 = hex.EncodeToString(bytes.Repeat([]byte{0xab}, 32))
	if err := VerifyManifestSignature(tampered, pubPEM, ManifestKeyID); !errors.Is(err, ErrSignature) {
		t.Fatalf("expected ErrSignature on tampered manifest, got %v", err)
	}
}

func TestCoordinatorSingleFlightCheckAndBusyApply(t *testing.T) {
	pubPEM, priv := generateTestEd25519Keypair(t)
	tgz := buildTestTarGz(t, []tarEntrySpec{
		{name: "pkg/plugin.json", body: []byte(`{"version":"1.22.0"}`)},
	})
	sum := sha256.Sum256(tgz)
	hexSum := hex.EncodeToString(sum[:])

	rel := Release{
		Version:        "1.22.0",
		Tag:            "v1.22.0",
		AssetName:      "agy-dart-1.22.0.tar.gz",
		AssetURL:       "https://github.com/zou172866/Antigravity-agy-dart/releases/download/v1.22.0/agy-dart-1.22.0.tar.gz",
		AssetSHA256:    hexSum,
		SignatureAlg:   ManifestSignatureAlg,
		SignatureKeyID: ManifestKeyID,
	}
	payload, _ := BuildManifestSigningPayload(rel)
	rel.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(payload)))
	manifestBytes, _ := json.Marshal(rel)

	var manifestCalls atomic.Int32
	gate := make(chan struct{})
	installDir := filepath.Join(t.TempDir(), "install")

	coord := NewCoordinator(
		WithCurrentVersion("1.21.12"),
		WithPublicKeyPEM(pubPEM),
		WithRequireSignature(true),
		WithInstallDir(installDir),
		WithFetcher(func(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
			if rawURL == LatestManifestRawURL || rawURL == LatestManifestJsdelivr || bytes.Contains([]byte(rawURL), []byte("latest.json")) {
				manifestCalls.Add(1)
				<-gate
				return manifestBytes, nil
			}
			return tgz, nil
		}),
	)

	var wg sync.WaitGroup
	results := make([]Release, 4)
	errs := make([]error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = coord.Check(context.Background(), SourceOfficial)
		}(i)
	}
	time.Sleep(25 * time.Millisecond)
	close(gate)
	wg.Wait()

	if manifestCalls.Load() != 1 {
		t.Fatalf("expected single-flight Check to issue 1 fetch, got %d", manifestCalls.Load())
	}
	for i := 0; i < 4; i++ {
		if errs[i] != nil || !results[i].HasUpdate || !results[i].SignatureVerified {
			t.Fatalf("worker %d unexpected result: rel=%+v err=%v", i, results[i], errs[i])
		}
	}

	if err := coord.Apply(context.Background(), results[0]); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(installDir, "plugin.json"))
	if err != nil || string(got) != `{"version":"1.22.0"}` {
		t.Fatalf("unexpected installed file: %q err=%v", string(got), err)
	}
	if !coord.State().RestartRequired || coord.Busy() {
		t.Fatalf("unexpected coordinator state after apply: %+v", coord.State())
	}
}

func TestWindowsRenameAsideSwapBinary(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "agy-dart.exe")
	if err := os.WriteFile(exePath, []byte("old-binary-v1"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := SwapBinary(exePath, []byte("new-binary-v2"), true); err != nil {
		t.Fatalf("SwapBinary: %v", err)
	}

	cur, err := os.ReadFile(exePath)
	if err != nil || string(cur) != "new-binary-v2" {
		t.Fatalf("expected new binary at %s, got %q err=%v", exePath, string(cur), err)
	}
	old, err := os.ReadFile(exePath + ".old")
	if err != nil || string(old) != "old-binary-v1" {
		t.Fatalf("expected old binary renamed aside to %s.old, got %q err=%v", exePath, string(old), err)
	}
}

func TestApplyRefusesNonSingleBinaryForGoExecutable(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "agy-dart.exe")
	if err := os.WriteFile(exePath, []byte("go-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	pubPEM, priv := generateTestEd25519Keypair(t)
	payload := []byte("legacy-node-tarball")
	sum := sha256.Sum256(payload)
	rel := Release{
		Version:        "2.0.0",
		Tag:            "v2.0.0",
		AssetName:      "node.tar.gz",
		AssetURL:       "https://github.com/" + Repo + "/releases/download/v2.0.0/node.tar.gz",
		AssetSHA256:    hex.EncodeToString(sum[:]),
		SignatureAlg:   ManifestSignatureAlg,
		SignatureKeyID: ManifestKeyID,
		SingleBinary:   false,
	}
	sigPayload, err := BuildManifestSigningPayload(rel)
	if err != nil {
		t.Fatal(err)
	}
	rel.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(sigPayload)))
	coord := NewCoordinator(
		WithExecutablePath(exePath),
		WithInstallDir(dir),
		WithPublicKeyPEM(pubPEM),
		WithFetcher(func(context.Context, string, int64) ([]byte, error) {
			return payload, nil
		}),
	)
	err = coord.Apply(context.Background(), rel)
	if !errors.Is(err, ErrNonSingleBinaryRelease) {
		t.Fatalf("expected ErrNonSingleBinaryRelease, got %v", err)
	}
}

func TestDefaultSignatureAndURLValidation(t *testing.T) {
	pubPEM, priv := generateTestEd25519Keypair(t)
	dir := t.TempDir()
	exePath := filepath.Join(dir, "agy-dart")
	if err := os.WriteFile(exePath, []byte("orig"), 0o755); err != nil {
		t.Fatal(err)
	}
	evil := []byte("evil-binary")
	sum := sha256.Sum256(evil)
	unsignedRel := Release{
		Version:      "9.9.9",
		Tag:          "v9.9.9",
		AssetName:    "agy-dart",
		AssetURL:     "https://github.com/" + Repo + "/releases/download/v9.9.9/agy-dart",
		AssetSHA256:  hex.EncodeToString(sum[:]),
		SingleBinary: true,
	}
	unsignedJSON, _ := json.Marshal(unsignedRel)
	coord := NewCoordinator(
		WithCurrentVersion("1.0.0"),
		WithExecutablePath(exePath),
		WithFetcher(func(_ context.Context, rawURL string, _ int64) ([]byte, error) {
			if bytes.Contains([]byte(rawURL), []byte("latest.json")) {
				return unsignedJSON, nil
			}
			return evil, nil
		}),
	)
	if _, err := coord.Check(context.Background(), SourceCN); !errors.Is(err, ErrSignature) {
		t.Fatalf("expected default coordinator to reject unsigned manifest with ErrSignature, got %v", err)
	}
	if err := coord.Apply(context.Background(), unsignedRel); !errors.Is(err, ErrSignature) {
		t.Fatalf("expected default coordinator Apply to reject unsigned release with ErrSignature, got %v", err)
	}
	if got, _ := os.ReadFile(exePath); string(got) != "orig" {
		t.Fatalf("executable was modified despite unsigned manifest: %q", string(got))
	}

	for _, badAsset := range []string{
		"https://github.com/evil/other-repo/releases/download/v1.0.0/agy-dart",
		"https://ghfast.top/https://github.com/evil/other-repo/releases/download/v1.0.0/agy-dart",
		"https://github.com/" + Repo + "/releases/download/../../evil/repo/releases/download/v1/x",
		"https://github.com/" + Repo + "/releases/download/%2e%2e/evil",
		"https://github.com/" + Repo + "/releases/download/%252e%252e/evil",
		"https://github.com/" + Repo + "/releases/download/%252f/evil",
		"https://github.com/" + Repo + "/releases/download/%255c/evil",
		"https://github.com/" + Repo + `\releases\download\v1.0.0\agy-dart`,
		"https://github.com/" + Repo + "/releases/download/v1.0.0/agy-dart?next=https://evil.com",
		"https://ghfast.top/https://github.com/" + Repo + "/releases/download/v1.0.0/agy-dart?next=https://evil.com",
		"http://github.com/" + Repo + "/releases/download/v1.0.0/agy-dart",
	} {
		if _, err := ValidateAssetURL(badAsset); !errors.Is(err, ErrDisallowedURL) {
			t.Errorf("ValidateAssetURL(%q) = %v, want ErrDisallowedURL", badAsset, err)
		}
		if cands := BuildDownloadCandidates(badAsset, SourceCN, "zh"); len(cands) != 0 {
			t.Errorf("BuildDownloadCandidates(%q) = %v, want nil", badAsset, cands)
		}
	}
	goodAsset := "https://github.com/" + Repo + "/releases/download/v1.22.0/agy-dart"
	if _, err := ValidateAssetURL(goodAsset); err != nil {
		t.Fatalf("ValidateAssetURL(canonical) failed: %v", err)
	}
	if _, err := ValidateAssetURL("https://ghfast.top/" + goodAsset); err != nil {
		t.Fatalf("ValidateAssetURL(mirrored canonical) failed: %v", err)
	}
	upperAsset := "HTTPS://github.com/" + Repo + "/releases/download/v1.22.0/agy-dart"
	cands := BuildDownloadCandidates(upperAsset, SourceCN, "zh")
	if len(cands) < 2 || !strings.HasPrefix(cands[0], CNMirrorPrefixes[0]+"https://github.com/") || cands[len(cands)-1] != goodAsset {
		t.Fatalf("BuildDownloadCandidates(uppercase scheme) = %v, want mirrors + canonical", cands)
	}
	mirroredAsset := CNMirrorPrefixes[0] + goodAsset
	mirroredCands := BuildDownloadCandidates(mirroredAsset, SourceCN, "zh")
	wantMirrored := make([]string, 0, len(CNMirrorPrefixes)+1)
	for _, pfx := range CNMirrorPrefixes {
		wantMirrored = append(wantMirrored, pfx+goodAsset)
	}
	wantMirrored = append(wantMirrored, goodAsset)
	if len(mirroredCands) != len(wantMirrored) {
		t.Fatalf("BuildDownloadCandidates(mirrored canonical) = %v, want %v", mirroredCands, wantMirrored)
	}
	for i := range wantMirrored {
		if mirroredCands[i] != wantMirrored[i] {
			t.Fatalf("BuildDownloadCandidates(mirrored canonical)[%d] = %q, want %q (all=%v)", i, mirroredCands[i], wantMirrored[i], mirroredCands)
		}
	}

	for _, badRel := range []string{
		"javascript:alert(1)",
		"http://github.com/" + Repo + "/releases/tag/v1.0.0",
		"https://github.com/evil/repo/releases/tag/v1.0.0",
		"https://github.com/" + Repo + "/releases/tag/../../evil/repo",
		"https://github.com/" + Repo + "/releases/tag/%252e%252e/evil",
		"https://github.com/" + Repo + `\releases\tag\v1.0.0`,
		"https://github.com/" + Repo + "/releases/tag/v1.0.0?next=https://evil.com",
	} {
		if err := ValidateReleaseURL(badRel); !errors.Is(err, ErrDisallowedURL) {
			t.Errorf("ValidateReleaseURL(%q) = %v, want ErrDisallowedURL", badRel, err)
		}
	}
	if err := ValidateReleaseURL("https://github.com/" + Repo + "/releases/tag/v1.22.0"); err != nil {
		t.Fatalf("ValidateReleaseURL(canonical) failed: %v", err)
	}

	signedBadRel := unsignedRel
	signedBadRel.ReleaseURL = "javascript:alert(1)"
	p, _ := BuildManifestSigningPayload(signedBadRel)
	signedBadRel.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(p)))
	signedBadJSON, _ := json.Marshal(signedBadRel)
	coord2 := NewCoordinator(
		WithCurrentVersion("1.0.0"),
		WithPublicKeyPEM(pubPEM),
		WithExecutablePath(exePath),
		WithFetcher(func(_ context.Context, _ string, _ int64) ([]byte, error) { return signedBadJSON, nil }),
	)
	if _, err := coord2.Check(context.Background(), SourceOfficial); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("expected Check to reject javascript: releaseUrl, got %v", err)
	}
}

func TestRepoLatestJSONMatchesSchema(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "latest.json"))
	if err != nil {
		t.Fatalf("read repo latest.json: %v", err)
	}
	var manifest struct {
		Release
		PublishedAt  string          `json:"publishedAt"`
		AssetFormat  string          `json:"assetFormat"`
		IslandWinX64 json.RawMessage `json:"islandWinX64,omitempty"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&manifest); err != nil {
		t.Fatalf("latest.json does not match the update schema: %v", err)
	}
	var release Release
	if err := json.Unmarshal(raw, &release); err != nil {
		t.Fatalf("Release must ignore legacy islandWinX64 field: %v", err)
	}
	if err := VerifyManifestSignature(release, DefaultPublicKeyPEM, ManifestKeyID); err != nil {
		t.Fatalf("latest.json signature: %v", err)
	}
}
