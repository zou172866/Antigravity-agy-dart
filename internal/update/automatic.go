package update

import (
	"context"
	"runtime"
)

func PlatformAsset() string {
	name := "agy-dart-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// TryAutomatic accepts only a newer stable binary for this platform and major.
// Check verifies the signed asset name. Apply repeats verification and checks
// the downloaded content before replacing the existing executable.
func (c *Coordinator) TryAutomatic(ctx context.Context, enabled func() bool) bool {
	cur, err := ParseSemVer(c.currentVersion)
	if err != nil || len(cur.Pre) > 0 || c.executablePath == "" || c.State().RestartRequired || !enabled() {
		return false
	}
	rel, err := c.Check(ctx, SourceAuto)
	if err != nil || !rel.SignatureVerified || !rel.HasUpdate || ctx.Err() != nil || !enabled() {
		return false
	}
	return c.Apply(ctx, rel) == nil
}
