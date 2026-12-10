//go:build !windows || (!amd64 && !arm64)

package islandwin

import (
	"fmt"
	"runtime"

	"agy-dart/internal/config"
	"agy-dart/internal/proc"
)

// Main reports that the island needs 64-bit Windows and returns exit code 2.
func Main(_ []string, io proc.Stdio, _ config.Env) int {
	_, _ = fmt.Fprintf(io.Err, "agy-dart island: unsupported platform %s/%s (the Dynamic Island needs windows/amd64 or windows/arm64)\n",
		runtime.GOOS, runtime.GOARCH)
	return 2
}
