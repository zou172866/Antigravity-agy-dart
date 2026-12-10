//go:build linux

package proc

import (
	"os"
	"sync"
	"syscall"
)

var (
	silenceOnce sync.Once
	silencedErr *os.File
)

// SilenceStderr redirects both os.Stderr and OS fd 2 to /dev/null.
func SilenceStderr() {
	silenceOnce.Do(func() {
		f, err := os.OpenFile("/dev/null", os.O_WRONLY, 0)
		if err != nil {
			return
		}
		silencedErr = f
		_ = syscall.Dup3(int(f.Fd()), 2, 0)
		os.Stderr = f
	})
}
