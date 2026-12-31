package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAutomaticInstallConsentAndPlatform(t *testing.T) {
	pub, priv := generateTestEd25519Keypair(t)
	name := PlatformAsset()
	for _, tc := range []string{"off", "revoked", "other-platform", "other-major", "older", "prerelease", "unsigned", "wrong-hash", "ok"} {
		t.Run(tc, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "agy-dart")
			if e := os.WriteFile(p, []byte("old"), 0755); e != nil {
				t.Fatal(e)
			}
			data := []byte("new")
			rel := Release{SingleBinary: true, Version: "2.0.1", AssetName: name, AssetSHA256: fmt.Sprintf("%x", sha256.Sum256(data)), SignatureAlg: ManifestSignatureAlg, SignatureKeyID: ManifestKeyID}
			switch tc {
			case "other-platform":
				rel.AssetName = "agy-dart-other"
			case "other-major":
				rel.Version = "3.0.0"
			case "older":
				rel.Version = "2.0.0"
			case "prerelease":
				rel.Version = "2.0.1-alpha.1"
			case "wrong-hash":
				data = []byte("broken")
			}
			rel.Tag = "v" + rel.Version
			rel.AssetURL = "https://github.com/" + Repo + "/releases/download/" + rel.Tag + "/" + rel.AssetName
			payload, err := BuildManifestSigningPayload(rel)
			if err != nil {
				t.Fatal(err)
			}
			if tc != "unsigned" {
				rel.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(payload)))
			}
			enabled := tc != "off"
			calls := 0
			c := NewCoordinator(WithExecutablePath(p), WithCurrentVersion("2.0.0"), WithPublicKeyPEM(pub), WithFetcher(func(_ context.Context, url string, _ int64) ([]byte, error) {
				calls++
				if strings.HasSuffix(url, "latest.json") {
					if !strings.HasSuffix(url, "/go-updates/"+runtime.GOOS+"-"+runtime.GOARCH+"/latest.json") {
						t.Fatalf("unexpected update channel: %s", url)
					}
					if tc == "revoked" {
						enabled = false
					}
					return json.Marshal(rel)
				}
				return data, nil
			}))
			updated := c.TryAutomatic(t.Context(), func() bool { return enabled })
			if tc == "other-platform" || tc == "other-major" || tc == "older" || tc == "prerelease" {
				if err := c.Apply(t.Context(), rel); err == nil {
					t.Error("manual update accepted incompatible release")
				}
			}
			b, err := os.ReadFile(p)
			if err != nil || updated != (tc == "ok") || (updated && string(b) != "new") || (!updated && string(b) != "old") || (tc == "off" && calls != 0) {
				t.Fatalf("result %t calls %d file %s err %v", updated, calls, b, err)
			}
		})
	}
}
