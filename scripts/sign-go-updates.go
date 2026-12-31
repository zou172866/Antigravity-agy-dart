//go:build ignore

// After checking the published binaries and SHA256SUMS.txt against CI, set
// AGY_RELEASE_SIGNING_KEY_PATH in the signing environment. From the matching
// Go source tree run: go run scripts/sign-go-updates.go RELEASE_DIR STAGING_DIR
// Publish only STAGING_DIR/go-updates to main/go-updates after all six pass.
// Keep main/latest.json and main/go-v2/latest.json for the Node updaters.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"agy-dart/internal/buildinfo"
	"agy-dart/internal/update"
)

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: go run scripts/sign-go-updates.go RELEASE_DIR STAGING_DIR")
	}
	v := must(update.ParseSemVer(buildinfo.Version))
	if v.Major != 2 || len(v.Pre) != 0 {
		log.Fatal("expected a stable 2.x release")
	}
	block, _ := pem.Decode(must(os.ReadFile(os.Getenv("AGY_RELEASE_SIGNING_KEY_PATH"))))
	if block == nil {
		log.Fatal("expected a PKCS#8 PEM signing key")
	}
	key, ok := must(x509.ParsePKCS8PrivateKey(block.Bytes)).(ed25519.PrivateKey)
	if !ok {
		log.Fatal("expected Ed25519")
	}
	sums := string(must(os.ReadFile(filepath.Join(os.Args[1], "SHA256SUMS.txt"))))
	for _, platform := range []string{"windows-amd64", "windows-arm64", "darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64"} {
		name := "agy-dart-" + platform
		if strings.HasPrefix(platform, "windows-") {
			name += ".exe"
		}
		data := must(os.ReadFile(filepath.Join(os.Args[1], name)))
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		if len(data) == 0 || len(data) > update.DefaultMaxDownloadBytes || !strings.Contains("\n"+sums+"\n", "\n"+hash+"  "+name+"\n") {
			log.Fatalf("check size and SHA256SUMS.txt for %s", name)
		}
		tag := "v" + buildinfo.Version
		rel := update.Release{
			Version: buildinfo.Version, Tag: tag, SingleBinary: true,
			AssetName: name, AssetSHA256: hash,
			AssetURL:     "https://github.com/" + update.Repo + "/releases/download/" + tag + "/" + name,
			ReleaseURL:   "https://github.com/" + update.Repo + "/releases/tag/" + tag,
			SignatureAlg: update.ManifestSignatureAlg, SignatureKeyID: update.ManifestKeyID,
		}
		msg := must(update.BuildManifestSigningPayload(rel))
		rel.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(msg)))
		if err := update.VerifyManifestSignature(rel, update.DefaultPublicKeyPEM, update.ManifestKeyID); err != nil {
			log.Fatal(err)
		}
		dir := filepath.Join(os.Args[2], "go-updates", platform)
		if err := os.MkdirAll(dir, 0755); err != nil {
			log.Fatal(err)
		}
		doc := must(json.MarshalIndent(rel, "", "  "))
		if err := os.WriteFile(filepath.Join(dir, "latest.json"), append(doc, '\n'), 0644); err != nil {
			log.Fatal(err)
		}
	}
}
