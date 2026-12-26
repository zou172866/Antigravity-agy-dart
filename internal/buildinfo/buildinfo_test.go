package buildinfo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestVersionMatchesPluginManifest(t *testing.T) {
	manifestPath := filepath.Join("..", "..", "plugin.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read %s: %v", manifestPath, err)
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("parse %s: %v", manifestPath, err)
	}
	if manifest.Version == "" {
		t.Fatalf("%s has empty version", manifestPath)
	}
	if Version != manifest.Version {
		t.Fatalf("buildinfo.Version = %q, want %q from plugin.json", Version, manifest.Version)
	}
}
