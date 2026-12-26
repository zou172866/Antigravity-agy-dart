//go:build windows && amd64

package islandwin

import (
	"syscall"
	"unsafe"
)

// Implemented in com_amd64.s. The two entry points are never called from Go;
// they are declared so vet's asmdecl check can match them.
func win64CallTrampoline()
func win64DrawGlyphRunThunk()
func getWin64CallTrampolineAddr() uintptr
func getWin64DrawGlyphRunThunkAddr() uintptr

var callTrampolineAddr = getWin64CallTrampolineAddr()

func drawGlyphRunThunkAddr() uintptr { return getWin64DrawGlyphRunThunkAddr() }

// comInvoke calls fn(obj, args...) through the Win64 trampoline. Win64 maps
// argument slot i to GP or XMM register i, so float (f32) and packed
// D2D1_POINT_2F (packPoint2F) values need no classification: sig is unused.
func comInvoke(fn, obj uintptr, _ uint64, args []uintptr) uintptr {
	var buf [comMaxArgs]uintptr
	buf[0] = obj
	n := copy(buf[1:], args)
	r, _, _ := syscall.SyscallN(callTrampolineAddr, fn, uintptr(n+1), uintptr(unsafe.Pointer(&buf[0])))
	return r
}
