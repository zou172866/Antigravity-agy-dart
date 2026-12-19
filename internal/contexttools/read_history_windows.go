//go:build windows

package contexttools

import "syscall"

func rhIsReparsePoint(p string) bool {
	ptr, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return true
	}
	attrs, err := syscall.GetFileAttributes(ptr)
	if err != nil {
		return false
	}
	return attrs&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
