package proc

import (
	"os"
	"sync"
	"syscall"
)

const stdErrorHandle = ^uintptr(12 - 1) // STD_ERROR_HANDLE = (DWORD)-12

var (
	silenceOnce sync.Once
	silencedErr *os.File
	procSetStd  = kernel32.NewProc("SetStdHandle")
)

// SilenceStderr redirects both os.Stderr and Windows STD_ERROR_HANDLE to NUL.
func SilenceStderr() {
	silenceOnce.Do(func() {
		f, err := os.OpenFile("NUL", os.O_WRONLY, 0)
		if err != nil {
			return
		}
		silencedErr = f
		_, _, _ = procSetStd.Call(stdErrorHandle, f.Fd())
		os.Stderr = f
		syscall.Stderr = syscall.Handle(f.Fd())
	})
}
