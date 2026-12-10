//go:build windows && arm64

#include "textflag.h"

// Called through syscall.SyscallN(trampolineAddr, fn, framePtr), so it runs
// on the OS thread stack with R0 = fn and R1 = *arm64CallFrame:
//   ints[8]   at   0 -> R0..R7
//   floats[8] at  64 -> F0..F7
//   nstack    at 128
//   stack[]   at 136 -> outgoing stack argument slots
// AAPCS64 numbers integer and floating-point arguments independently, so
// the Go side (com_arm64_windows.go) classifies every argument before the
// call and this trampoline only loads both register files and the stack.
TEXT ·winArm64CallTrampoline(SB), NOSPLIT|NOFRAME, $0-0
	STP.W	(R29, R30), -32(RSP)
	MOVD	RSP, R29
	STP	(R19, R20), 16(RSP)
	MOVD	R0, R19
	MOVD	R1, R20

	// Reserve ((nstack+1)/2)*16 bytes so SP stays 16-byte aligned.
	MOVD	128(R20), R2
	ADD	$1, R2, R3
	LSR	$1, R3, R3
	LSL	$4, R3, R3
	MOVD	RSP, R4
	SUB	R3, R4, R4
	MOVD	R4, RSP

	CBZ	R2, load_regs
	ADD	$136, R20, R5
	MOVD	RSP, R6
copy_loop:
	MOVD.P	8(R5), R7
	MOVD.P	R7, 8(R6)
	SUB	$1, R2, R2
	CBNZ	R2, copy_loop

load_regs:
	FMOVD	64(R20), F0
	FMOVD	72(R20), F1
	FMOVD	80(R20), F2
	FMOVD	88(R20), F3
	FMOVD	96(R20), F4
	FMOVD	104(R20), F5
	FMOVD	112(R20), F6
	FMOVD	120(R20), F7
	MOVD	0(R20), R0
	MOVD	8(R20), R1
	MOVD	16(R20), R2
	MOVD	24(R20), R3
	MOVD	32(R20), R4
	MOVD	40(R20), R5
	MOVD	48(R20), R6
	MOVD	56(R20), R7

	CALL	(R19)

	MOVD	R29, RSP
	LDP	16(RSP), (R19, R20)
	LDP.P	32(RSP), (R29, R30)
	RET

// IDWriteTextRenderer::DrawGlyphRun(this, ctx, FLOAT x, FLOAT y, mode, run,
// desc, effect) arrives as R0=this R1=ctx R2=mode R3=run R4=desc R5=effect
// with x/y in S0/S1. syscall.NewCallback only reads R0..R7, so shift the
// integer arguments up two slots, move S0/S1 into R2/R3 and tail-jump to the
// Go callback stored at offset +8 of `this`. The callback then sees the same
// (this, ctx, x, y, mode, run, desc, effect) order as on amd64.
TEXT ·winArm64DrawGlyphRunThunk(SB), NOSPLIT|NOFRAME, $0-0
	MOVD	R5, R7
	MOVD	R4, R6
	MOVD	R3, R5
	MOVD	R2, R4
	FMOVS	F0, R2
	FMOVS	F1, R3
	MOVD	8(R0), R16
	JMP	(R16)

TEXT ·getWinArm64CallTrampolineAddr(SB), NOSPLIT, $0-8
	MOVD	$·winArm64CallTrampoline(SB), R0
	MOVD	R0, ret+0(FP)
	RET

TEXT ·getWinArm64DrawGlyphRunThunkAddr(SB), NOSPLIT, $0-8
	MOVD	$·winArm64DrawGlyphRunThunk(SB), R0
	MOVD	R0, ret+0(FP)
	RET
