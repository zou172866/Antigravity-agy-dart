//go:build windows && amd64

#include "textflag.h"

// Called through syscall.SyscallN(trampolineAddr, fn, n, argsPtr), so it
// already runs on the OS thread stack with RCX = fn, RDX = n, R8 = argsPtr.
// Win64 assigns argument slot i to either GP register i or XMM register i,
// so mirroring args[0..3] into both register files lets one entry point
// call COM methods that mix integer, pointer and float arguments.
TEXT ·win64CallTrampoline(SB), NOSPLIT|NOFRAME, $0-0
	PUSHQ	BP
	MOVQ	SP, BP
	PUSHQ	SI
	PUSHQ	DI
	PUSHQ	BX
	// 4 pushes = 32 bytes -> RSP%16 == 8. Reserve 136 bytes: 8 align +
	// 32 shadow space + 12 stack argument slots (16 arguments in total).
	SUBQ	$136, SP

	MOVQ	CX, BX
	MOVQ	DX, AX
	MOVQ	R8, SI

	CMPQ	AX, $4
	JLE	load_regs
	MOVQ	AX, CX
	SUBQ	$4, CX
	LEAQ	32(SI), R10
	LEAQ	32(SP), R11
copy_loop:
	MOVQ	(R10), DI
	MOVQ	DI, (R11)
	ADDQ	$8, R10
	ADDQ	$8, R11
	DECQ	CX
	JNZ	copy_loop

load_regs:
	MOVQ	0(SI), CX
	MOVQ	8(SI), DX
	MOVQ	16(SI), R8
	MOVQ	24(SI), R9
	MOVQ	CX, X0
	MOVQ	DX, X1
	MOVQ	R8, X2
	MOVQ	R9, X3

	CALL	BX

	ADDQ	$136, SP
	POPQ	BX
	POPQ	DI
	POPQ	SI
	POPQ	BP
	RET

// IDWriteTextRenderer::DrawGlyphRun receives baselineOriginX/Y in XMM2/XMM3,
// which syscall.NewCallback cannot read. Move them into R8/R9 and tail-jump
// to the Go callback stored at offset +8 of `this` (RCX).
TEXT ·win64DrawGlyphRunThunk(SB), NOSPLIT|NOFRAME, $0-0
	MOVQ	X2, R8
	MOVQ	X3, R9
	MOVQ	8(CX), R10
	JMP	R10

TEXT ·getWin64CallTrampolineAddr(SB), NOSPLIT, $0-8
	LEAQ	·win64CallTrampoline(SB), AX
	MOVQ	AX, ret+0(FP)
	RET

TEXT ·getWin64DrawGlyphRunThunkAddr(SB), NOSPLIT, $0-8
	LEAQ	·win64DrawGlyphRunThunk(SB), AX
	MOVQ	AX, ret+0(FP)
	RET
