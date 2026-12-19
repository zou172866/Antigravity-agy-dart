package proc

import (
	"os"
	"sync"
	"syscall"
)

const stdErrorHandle = ^uintptr(12 - 1)

var (
	silenceOnce sync.Once
	silencedErr *os.File
	procSetStd  = kernel32.NewProc("SetStdHandle")
)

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
