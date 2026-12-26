//go:build windows && arm64

package islandwin

import (
	"syscall"
	"unsafe"
)

// Implemented in com_arm64.s. The two entry points are never called from Go;
// they are declared so vet's asmdecl check can match them.
func winArm64CallTrampoline()
func winArm64DrawGlyphRunThunk()
func getWinArm64CallTrampolineAddr() uintptr
func getWinArm64DrawGlyphRunThunkAddr() uintptr

var callTrampolineAddr = getWinArm64CallTrampolineAddr()

func drawGlyphRunThunkAddr() uintptr { return getWinArm64DrawGlyphRunThunkAddr() }

// comInvoke calls fn(obj, args...) following AAPCS64 using packArm64CallFrame.
func comInvoke(fn, obj uintptr, sig uint64, args []uintptr) uintptr {
	f := packArm64CallFrame(obj, sig, args)
	r, _, _ := syscall.SyscallN(callTrampolineAddr, fn, uintptr(unsafe.Pointer(&f)))
	return r
}
