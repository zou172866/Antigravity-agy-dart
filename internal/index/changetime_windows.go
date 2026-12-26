//go:build windows

package index

import (
	"io/fs"
	"syscall"
	"unsafe"
)

const (
	winFileReadAttributes = 0x0080
	winFileBasicInfoClass = 0
)

var (
	winKernel32                      = syscall.NewLazyDLL("kernel32.dll")
	procGetFileInformationByHandleEx = winKernel32.NewProc("GetFileInformationByHandleEx")
)

type winFileBasicInfo struct {
	CreationTime   int64
	LastAccessTime int64
	LastWriteTime  int64
	ChangeTime     int64
	FileAttributes uint32
	_              uint32
}

func fileChangeTime(absPath string, _ fs.FileInfo) int64 {
	if absPath == "" {
		return 0
	}
	p, err := syscall.UTF16PtrFromString(absPath)
	if err != nil {
		return 0
	}
	share := uint32(syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE)
	h, err := syscall.CreateFile(p, winFileReadAttributes, share, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return 0
	}
	defer func() { _ = syscall.CloseHandle(h) }()

	var info winFileBasicInfo
	r1, _, _ := procGetFileInformationByHandleEx.Call(
		uintptr(h),
		winFileBasicInfoClass,
		uintptr(unsafe.Pointer(&info)),
		uintptr(unsafe.Sizeof(info)),
	)
	if r1 == 0 {
		return 0
	}
	return info.ChangeTime
}
