//go:build windows && (amd64 || arm64)

package islandwin

import (
	"math"
	"syscall"
	"unsafe"
)

// GUID mirrors the Win32 GUID / IID layout.
type GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	iidIUnknown             = GUID{0x00000000, 0x0000, 0x0000, [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIDWritePixelSnapping = GUID{0xeaf3a2da, 0xecf4, 0x4d24, [8]byte{0xb6, 0x44, 0xb3, 0x4f, 0x68, 0x42, 0x02, 0x4b}}
	iidIDWriteTextRenderer  = GUID{0xef8a8135, 0x5cc6, 0x45fe, [8]byte{0x88, 0x25, 0xc5, 0xa0, 0x72, 0x4e, 0xb8, 0x19}}
	iidID2D1Factory         = GUID{0x06152247, 0x6f50, 0x465a, [8]byte{0x92, 0x45, 0x11, 0x8b, 0xfd, 0x3b, 0x60, 0x07}}
	iidIDWriteFactory       = GUID{0xb859ee5a, 0xd838, 0x4b5b, [8]byte{0xa2, 0xe8, 0x1a, 0xdc, 0x7d, 0x93, 0xdb, 0x48}}
)

const (
	hrSOK          = 0x00000000
	hrENoInterface = 0x80004002
	hrEPointer     = 0x80004003
	hrEFail        = 0x80004005

	coinitApartmentThreaded = 0x2
)

func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

// comMaxArgs is the trampoline capacity: `this` plus 15 arguments.
const comMaxArgs = 16

// argKind classifies one COM argument for comCallSig. Win64 ignores it;
// AAPCS64 (windows/arm64) needs it to pick X vs V registers.
type argKind uint64

const (
	argInt   argKind = 0
	argFloat argKind = 1
	argPoint argKind = 2
)

// sig packs the kinds of the arguments after `this`, two bits each.
func sig(kinds ...argKind) uint64 {
	var s uint64
	for i, k := range kinds {
		s |= uint64(k) << (2 * uint(i))
	}
	return s
}

// uptr turns an address received from Windows back into an unsafe.Pointer
// without the uintptr->unsafe.Pointer conversion pattern that vet flags.
// Callers only use it for memory owned by Windows or Go memory that is kept
// alive by a live Go reference for the duration of the use.
func uptr(u uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&u))
}

func vtblFn(obj, idx uintptr) uintptr {
	vtbl := *(*uintptr)(uptr(obj))
	return *(*uintptr)(uptr(vtbl + idx*unsafe.Sizeof(uintptr(0))))
}

// comCallABI calls vtable slot idx of obj with integer/pointer arguments.
// go:uintptrescapes moves every object whose address is passed here to the
// heap and keeps it alive across the call, so a Go stack copy triggered by a
// COM -> Go callback can never leave Windows holding a stale pointer.
//
//go:uintptrescapes
func comCallABI(obj, idx uintptr, args ...uintptr) uintptr {
	return comInvoke(vtblFn(obj, idx), obj, 0, args)
}

// comCallSig is comCallABI for methods taking FLOAT or D2D1_POINT_2F
// arguments by value; s describes the argument kinds (see sig).
//
//go:uintptrescapes
func comCallSig(obj, idx uintptr, s uint64, args ...uintptr) uintptr {
	return comInvoke(vtblFn(obj, idx), obj, s, args)
}

func comAddRef(obj uintptr) {
	if obj != 0 {
		comCallABI(obj, 1)
	}
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCallABI(obj, 2)
	}
}

func f32(v float32) uintptr { return uintptr(math.Float32bits(v)) }

// packPoint2F packs a D2D1_POINT_2F into one 8-byte argument slot (x in the
// low half), which is how Win64 passes an 8-byte struct by value.
func packPoint2F(x, y float32) uintptr {
	return uintptr(uint64(math.Float32bits(x)) | uint64(math.Float32bits(y))<<32)
}

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modOle32    = syscall.NewLazyDLL("ole32.dll")
	modPsapi    = syscall.NewLazyDLL("psapi.dll")
	modD2D1     = syscall.NewLazyDLL("d2d1.dll")
	modDWrite   = syscall.NewLazyDLL("dwrite.dll")

	procGetCurrentProcess    = modKernel32.NewProc("GetCurrentProcess")
	procGetProcessHeap       = modKernel32.NewProc("GetProcessHeap")
	procHeapCompact          = modKernel32.NewProc("HeapCompact")
	procSetProcessWSSizeEx   = modKernel32.NewProc("SetProcessWorkingSetSizeEx")
	procGetDC                = modUser32.NewProc("GetDC")
	procReleaseDC            = modUser32.NewProc("ReleaseDC")
	procUpdateLayeredWindow  = modUser32.NewProc("UpdateLayeredWindow")
	procCreateCompatibleDC   = modGdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection     = modGdi32.NewProc("CreateDIBSection")
	procSelectObject         = modGdi32.NewProc("SelectObject")
	procDeleteObject         = modGdi32.NewProc("DeleteObject")
	procDeleteDC             = modGdi32.NewProc("DeleteDC")
	procCoInitializeEx       = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize       = modOle32.NewProc("CoUninitialize")
	procGetProcessMemoryInfo = modPsapi.NewProc("GetProcessMemoryInfo")
	procD2D1CreateFactory    = modD2D1.NewProc("D2D1CreateFactory")
	procDWriteCreateFactory  = modDWrite.NewProc("DWriteCreateFactory")
)

// CoInitializeEx initializes COM on the calling OS thread; callers must
// hold runtime.LockOSThread for the lifetime of the apartment.
func CoInitializeEx(coinit uint32) uint32 {
	hr, _, _ := procCoInitializeEx.Call(0, uintptr(coinit))
	return uint32(hr)
}

// CoUninitialize balances a successful CoInitializeEx.
func CoUninitialize() {
	procCoUninitialize.Call()
}

type winRect struct{ Left, Top, Right, Bottom int32 }
type winPoint struct{ X, Y int32 }
type winSize struct{ CX, CY int32 }

type blendFunction struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

const (
	biRGB        = 0
	dibRGBColors = 0
	acSrcOver    = 0x00
	acSrcAlpha   = 0x01
	ulwAlpha     = 0x02
)

func GetDC(hwnd uintptr) uintptr {
	r, _, _ := procGetDC.Call(hwnd)
	return r
}

func ReleaseDC(hwnd, hdc uintptr) {
	procReleaseDC.Call(hwnd, hdc)
}

func CreateCompatibleDC(hdc uintptr) uintptr {
	r, _, _ := procCreateCompatibleDC.Call(hdc)
	return r
}

// CreateDIBSection creates a top-down 32-bit BI_RGB DIB of w x h pixels and
// returns the bitmap handle and a pointer to its pixel memory.
func CreateDIBSection(hdc uintptr, w, h int) (uintptr, unsafe.Pointer) {
	bmi := bitmapInfo{Header: bitmapInfoHeader{
		Width:       int32(w),
		Height:      -int32(h),
		Planes:      1,
		BitCount:    32,
		Compression: biRGB,
	}}
	bmi.Header.Size = uint32(unsafe.Sizeof(bmi.Header))
	var bits unsafe.Pointer
	r, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if r == 0 || bits == nil {
		if r != 0 {
			DeleteObject(r)
		}
		return 0, nil
	}
	return r, bits
}

func SelectObject(hdc, obj uintptr) uintptr {
	r, _, _ := procSelectObject.Call(hdc, obj)
	return r
}

func DeleteObject(obj uintptr) {
	procDeleteObject.Call(obj)
}

func DeleteDC(hdc uintptr) {
	procDeleteDC.Call(hdc)
}

// UpdateLayeredWindow presents a premultiplied 32-bit memory DC with
// per-pixel alpha at (x, y) on screen.
func UpdateLayeredWindow(hwnd, memDC uintptr, x, y, w, h int) bool {
	screen := GetDC(0)
	dst := winPoint{int32(x), int32(y)}
	src := winPoint{}
	sz := winSize{int32(w), int32(h)}
	blend := blendFunction{BlendOp: acSrcOver, SourceConstantAlpha: 255, AlphaFormat: acSrcAlpha}
	r, _, _ := procUpdateLayeredWindow.Call(hwnd, screen,
		uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&sz)),
		memDC, uintptr(unsafe.Pointer(&src)), 0,
		uintptr(unsafe.Pointer(&blend)), ulwAlpha)
	if screen != 0 {
		ReleaseDC(0, screen)
	}
	return r != 0
}

func heapCompact() {
	h, _, _ := procGetProcessHeap.Call()
	if h != 0 {
		procHeapCompact.Call(h, 0)
	}
}

// trimWorkingSet asks Windows to drop the process' resident pages
// (SetProcessWorkingSetSizeEx(-1, -1)): they move to the standby list and
// stay committed, so nothing is lost; touched pages fault back in cheaply.
func trimWorkingSet() {
	proc, _, _ := procGetCurrentProcess.Call()
	procSetProcessWSSizeEx.Call(proc, ^uintptr(0), ^uintptr(0), 0)
}

// arm64CallFrame is read by winArm64CallTrampoline; keep the field offsets
// (ints 0, floats 64, nstack 128, stack 136) in sync with com_arm64.s.
type arm64CallFrame struct {
	ints   [8]uintptr
	floats [8]uint64
	nstack uintptr
	stack  [comMaxArgs]uintptr
}

// packArm64CallFrame lays out fn(obj, args...) according to AAPCS64: integer
// arguments take X0..X7, float32 arguments take V0..V7, D2D1_POINT_2F (a
// two-float HFA) takes two consecutive V registers (or spills to stack if
// fewer than two V registers remain, marking V registers exhausted), and
// remaining arguments spill to 8-byte stack slots in order.
func packArm64CallFrame(obj uintptr, sig uint64, args []uintptr) arm64CallFrame {
	var f arm64CallFrame
	f.ints[0] = obj
	ni, nf, ns := 1, 0, 0
	for i, v := range args {
		switch argKind((sig >> (2 * uint(i))) & 3) {
		case argFloat:
			if nf < 8 {
				f.floats[nf] = uint64(uint32(v))
				nf++
			} else {
				f.stack[ns] = uintptr(uint32(v))
				ns++
			}
		case argPoint:
			if nf <= 6 {
				f.floats[nf] = uint64(uint32(v))
				f.floats[nf+1] = uint64(uint32(uint64(v) >> 32))
				nf += 2
			} else {
				nf = 8
				f.stack[ns] = v
				ns++
			}
		default:
			if ni < 8 {
				f.ints[ni] = v
				ni++
			} else {
				f.stack[ns] = v
				ns++
			}
		}
	}
	f.nstack = uintptr(ns)
	return f
}

// processMemoryCountersEx is PROCESS_MEMORY_COUNTERS_EX (available on all
// supported Windows versions).
type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

// processMemoryCountersEx2 is PROCESS_MEMORY_COUNTERS_EX2 (requires Windows
// 10/11 22H2 with the September 2023 cumulative update or newer).
type processMemoryCountersEx2 struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
	PrivateWorkingSetSize      uintptr
	SharedCommitUsage          uint64
}

// ProcessMemory reports the current process memory counters in bytes.
type ProcessMemory struct {
	WorkingSet        uint64
	WorkingSetPrivate uint64
	PrivateUsage      uint64
}

// GetProcessMemoryInfo reads WorkingSetSize, PrivateWorkingSetSize and
// PrivateUsage of the current process. It queries PROCESS_MEMORY_COUNTERS_EX2
// first and falls back to PROCESS_MEMORY_COUNTERS_EX on older Windows hosts.
func GetProcessMemoryInfo() (ProcessMemory, bool) {
	proc, _, _ := procGetCurrentProcess.Call()
	var c2 processMemoryCountersEx2
	c2.CB = uint32(unsafe.Sizeof(c2))
	if r, _, _ := procGetProcessMemoryInfo.Call(proc, uintptr(unsafe.Pointer(&c2)), uintptr(c2.CB)); r != 0 {
		return ProcessMemory{
			WorkingSet:        uint64(c2.WorkingSetSize),
			WorkingSetPrivate: uint64(c2.PrivateWorkingSetSize),
			PrivateUsage:      uint64(c2.PrivateUsage),
		}, true
	}
	var c1 processMemoryCountersEx
	c1.CB = uint32(unsafe.Sizeof(c1))
	if r, _, _ := procGetProcessMemoryInfo.Call(proc, uintptr(unsafe.Pointer(&c1)), uintptr(c1.CB)); r != 0 {
		return ProcessMemory{
			WorkingSet:        uint64(c1.WorkingSetSize),
			WorkingSetPrivate: uint64(c1.WorkingSetSize),
			PrivateUsage:      uint64(c1.PrivateUsage),
		}, true
	}
	return ProcessMemory{}, false
}
