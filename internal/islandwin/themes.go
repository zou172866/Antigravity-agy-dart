package islandwin

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"agy-dart/internal/handoff"
)

// ThemeDef is one palette/mode combination of the island. Colors are ARGB
// (0xAARRGGBB). Ported 1:1 from native/island-win/src/themes.h.
type ThemeDef struct {
	Key     string
	Palette string
	Theme   string
	IsMocha bool
	IsComic bool

	ShellBg       uint32
	ShellBorder   uint32
	ShadowColor   uint32
	ShadowOpacity float64

	HeroBg         uint32
	HeroBorderOk   uint32
	HeroBorderWarn uint32
	HeroBorderCrit uint32

	TextPrimary uint32
	TextMuted   uint32
	Divider     uint32

	TrackBg     uint32
	TrackBorder uint32

	TickNormal uint32
	TickWarn   uint32
	TickCrit   uint32

	FillOk1   uint32
	FillOk2   uint32
	FillWarn1 uint32
	FillWarn2 uint32
	FillCrit1 uint32
	FillCrit2 uint32

	OkColor  uint32
	OkBg     uint32
	OkBorder uint32

	WarnColor  uint32
	WarnBg     uint32
	WarnBorder uint32

	CritColor  uint32
	CritBg     uint32
	CritBorder uint32

	AccentBg     uint32
	AccentFg     uint32
	AccentBorder uint32

	ChipOnBg     uint32
	ChipOnFg     uint32
	ChipOnBorder uint32

	ChipLockBg     uint32
	ChipLockFg     uint32
	ChipLockBorder uint32

	KeepOnBg     uint32
	KeepOnFg     uint32
	KeepOnBorder uint32

	KeepOffBg     uint32
	KeepOffFg     uint32
	KeepOffBorder uint32

	IconBg     uint32
	IconFg     uint32
	IconBorder uint32

	SecBtnBg     uint32
	SecBtnFg     uint32
	SecBtnBorder uint32

	TTLOk   uint32
	TTLWarn uint32
	TTLCrit uint32

	TTLBarOk   uint32
	TTLBarWarn uint32
	TTLBarCrit uint32

	BorderThick float64
}

// ComicInkColor is the outline ink used by comic (Borderlands-style) themes.
func (t ThemeDef) ComicInkColor() uint32 {
	if t.IsMocha {
		return 0xFF050608
	}
	switch t.Palette {
	case "pandora":
		return 0xFF141414
	case "echo3":
		return 0xFF101929
	}
	return 0xFF12161E
}

// ComicShellInkBorder is the ink border drawn around the comic shell.
func (t ThemeDef) ComicShellInkBorder() uint32 {
	if t.IsMocha {
		switch t.Palette {
		case "pandora":
			return 0xFF0A0B0E
		case "echo3":
			return 0xFF060712
		}
		return 0xFF07090D
	}
	switch t.Palette {
	case "pandora":
		return 0xFF141414
	case "echo3":
		return 0xFF101929
	}
	return 0xFF12161E
}

// ComicStripeColorA is the first hazard-stripe color.
func (t ThemeDef) ComicStripeColorA() uint32 {
	return t.AccentBg
}

// ComicStripeColorB is the second hazard-stripe color.
func (t ThemeDef) ComicStripeColorB() uint32 {
	switch t.Palette {
	case "pandora":
		return 0xFF141414
	case "echo3":
		if t.IsMocha {
			return 0xFF0E0B26
		}
		return 0xFF101929
	}
	if t.IsMocha {
		return 0xFF131720
	}
	return 0xFF12161E
}

// ComicHeroFillColor is the hero panel fill in comic themes.
func (t ThemeDef) ComicHeroFillColor() uint32 {
	if t.IsMocha {
		return 0xFFF6FAFF
	}
	return t.AccentBg
}

// HasComicSecondaryShadow reports whether the offset accent shadow is drawn.
func (t ThemeDef) HasComicSecondaryShadow() bool {
	return t.IsComic && t.IsMocha
}

// ComicSecondaryShadowColor is the color of the offset accent shadow.
func (t ThemeDef) ComicSecondaryShadowColor() uint32 {
	return t.AccentBg
}

// PaletteMenuDef is one entry of the palette sub-menu.
type PaletteMenuDef struct {
	ID         string
	Zh         string
	En         string
	FillARGB   uint32
	StrokeARGB uint32
}

// ModeMenuDef is one entry of the light/dark mode sub-menu.
type ModeMenuDef struct {
	ID string
	Zh string
	En string
}

const (
	ThemeCount   = 16
	PaletteCount = 8
	ModeCount    = 2
)

var allThemes = [ThemeCount]ThemeDef{
	// 0: macaron:light
	{
		Key: "macaron:light", Palette: "macaron", Theme: "light", IsMocha: false, IsComic: false,
		ShellBg:        0xFAF4F4F0,
		ShellBorder:    0xFF141414,
		ShadowColor:    0xFF141414,
		ShadowOpacity:  0.20,
		HeroBg:         0xFFFFFFFF,
		HeroBorderOk:   0xFF141414,
		HeroBorderWarn: 0xFFC46A00,
		HeroBorderCrit: 0xFFB42318,
		TextPrimary:    0xFF141414,
		TextMuted:      0xFF57595E,
		Divider:        0xFFC8C8C0,
		TrackBg:        0xFF24262D,
		TrackBorder:    0xFF141414,
		TickNormal:     0x66FFFFFF,
		TickWarn:       0xCCFFC900,
		TickCrit:       0xCCFF6B4A,
		FillOk1:        0xFFB1FF6B,
		FillOk2:        0xFF98F5FF,
		FillWarn1:      0xFFFFC900,
		FillWarn2:      0xFFFF8C1A,
		FillCrit1:      0xFFFF6B4A,
		FillCrit2:      0xFFFF4D8D,
		OkColor:        0xFF1E5600,
		OkBg:           0xFFEEFFDE,
		OkBorder:       0xFF246300,
		WarnColor:      0xFF8A4600,
		WarnBg:         0xFFFFF1DC,
		WarnBorder:     0xFFC46A00,
		CritColor:      0xFFB42318,
		CritBg:         0xFFFFEDE8,
		CritBorder:     0xFFB42318,
		AccentBg:       0xFFFFC900,
		AccentFg:       0xFF141414,
		AccentBorder:   0xFF141414,
		ChipOnBg:       0xFFB1FF6B,
		ChipOnFg:       0xFF141414,
		ChipOnBorder:   0xFF141414,
		ChipLockBg:     0xFFFFC900,
		ChipLockFg:     0xFF141414,
		ChipLockBorder: 0xFF141414,
		KeepOnBg:       0xFFD8FAFF,
		KeepOnFg:       0xFF055E73,
		KeepOnBorder:   0xFF141414,
		KeepOffBg:      0xFFFFFFFF,
		KeepOffFg:      0xFF57595E,
		KeepOffBorder:  0xFF141414,
		IconBg:         0xFFFFFFFF,
		IconFg:         0xFF141414,
		IconBorder:     0xFF141414,
		SecBtnBg:       0xFFFFFFFF,
		SecBtnFg:       0xFF141414,
		SecBtnBorder:   0xFF141414,
		TTLOk:          0xFF055E73,
		TTLWarn:        0xFF8A4600,
		TTLCrit:        0xFFB42318,
		TTLBarOk:       0xFF98F5FF,
		TTLBarWarn:     0xFFFFC900,
		TTLBarCrit:     0xFFFF6B4A,
		BorderThick:    1.6,
	},
	// 1: macaron:mocha
	{
		Key: "macaron:mocha", Palette: "macaron", Theme: "mocha", IsMocha: true, IsComic: false,
		ShellBg:        0xF211141B,
		ShellBorder:    0xFF3A4258,
		ShadowColor:    0xFF000000,
		ShadowOpacity:  0.44,
		HeroBg:         0xFF181C26,
		HeroBorderOk:   0xFF343B4E,
		HeroBorderWarn: 0xFFFFD25A,
		HeroBorderCrit: 0xFFFF6B4A,
		TextPrimary:    0xFFF4F5F7,
		TextMuted:      0xFF9AA2B4,
		Divider:        0xFF2C3242,
		TrackBg:        0xFF0A0C10,
		TrackBorder:    0xFF343B4E,
		TickNormal:     0x55FFFFFF,
		TickWarn:       0xCCFFC900,
		TickCrit:       0xCCFF6B4A,
		FillOk1:        0xFFB1FF6B,
		FillOk2:        0xFF98F5FF,
		FillWarn1:      0xFFFFC900,
		FillWarn2:      0xFFFF9E2C,
		FillCrit1:      0xFFFF6B4A,
		FillCrit2:      0xFFFF90E8,
		OkColor:        0xFFB1FF6B,
		OkBg:           0x24B1FF6B,
		OkBorder:       0x66B1FF6B,
		WarnColor:      0xFFFFD25A,
		WarnBg:         0x24FFD25A,
		WarnBorder:     0x66FFD25A,
		CritColor:      0xFFFF6B4A,
		CritBg:         0x24FF6B4A,
		CritBorder:     0x66FF6B4A,
		AccentBg:       0xFFFFC900,
		AccentFg:       0xFF141414,
		AccentBorder:   0xFF141414,
		ChipOnBg:       0x26B1FF6B,
		ChipOnFg:       0xFFB1FF6B,
		ChipOnBorder:   0xFFB1FF6B,
		ChipLockBg:     0x28FFC900,
		ChipLockFg:     0xFFFFC900,
		ChipLockBorder: 0xFFFFC900,
		KeepOnBg:       0x2298F5FF,
		KeepOnFg:       0xFF98F5FF,
		KeepOnBorder:   0x6698F5FF,
		KeepOffBg:      0xFF1C202B,
		KeepOffFg:      0xFF9AA2B4,
		KeepOffBorder:  0xFF343B4E,
		IconBg:         0xFF1C202B,
		IconFg:         0xFFC6CDDC,
		IconBorder:     0xFF343B4E,
		SecBtnBg:       0xFF1E222D,
		SecBtnFg:       0xFFF4F5F7,
		SecBtnBorder:   0xFF3B4256,
		TTLOk:          0xFF98F5FF,
		TTLWarn:        0xFFFFD25A,
		TTLCrit:        0xFFFF6B4A,
		TTLBarOk:       0xFF98F5FF,
		TTLBarWarn:     0xFFFFD25A,
		TTLBarCrit:     0xFFFF6B4A,
		BorderThick:    1.5,
	},
	// 2: sakura:light
	{
		Key: "sakura:light", Palette: "sakura", Theme: "light", IsMocha: false, IsComic: false,
		ShellBg:        0xFAFFF5F8,
		ShellBorder:    0xFFF4A5BA,
		ShadowColor:    0xFF8F2447,
		ShadowOpacity:  0.16,
		HeroBg:         0xFFFFF9FB,
		HeroBorderOk:   0xFFFFC2D1,
		HeroBorderWarn: 0xFFD4846A,
		HeroBorderCrit: 0xFFB83254,
		TextPrimary:    0xFF733146,
		TextMuted:      0xFF85455A,
		Divider:        0xFFFFC2D1,
		TrackBg:        0xFFFFE5EC,
		TrackBorder:    0xFFF4A5BA,
		TickNormal:     0x888F2447,
		TickWarn:       0xCCD4846A,
		TickCrit:       0xCCB83254,
		FillOk1:        0xFFFFB8CA,
		FillOk2:        0xFFFF8FAB,
		FillWarn1:      0xFFF5B89E,
		FillWarn2:      0xFFD4846A,
		FillCrit1:      0xFFE0527B,
		FillCrit2:      0xFFB83254,
		OkColor:        0xFF8C2B4B,
		OkBg:           0xFFFFEAF0,
		OkBorder:       0xFFF4A5BA,
		WarnColor:      0xFF8A3E2D,
		WarnBg:         0xFFFFF0EB,
		WarnBorder:     0xFFE5A58E,
		CritColor:      0xFF8E1B3A,
		CritBg:         0xFFFFE0E9,
		CritBorder:     0xFFB83254,
		AccentBg:       0xFFFF8FAB,
		AccentFg:       0xFF4E182A,
		AccentBorder:   0xFFE87498,
		ChipOnBg:       0xFFFFD6E2,
		ChipOnFg:       0xFF733146,
		ChipOnBorder:   0xFFF4A5BA,
		ChipLockBg:     0xFFFFF0EB,
		ChipLockFg:     0xFF8A3E2D,
		ChipLockBorder: 0xFFD4846A,
		KeepOnBg:       0xFFFFE5EC,
		KeepOnFg:       0xFF8F2447,
		KeepOnBorder:   0xFFF4A5BA,
		KeepOffBg:      0xFFFFF9FB,
		KeepOffFg:      0xFF85455A,
		KeepOffBorder:  0xFFFFC2D1,
		IconBg:         0xFFFFF9FB,
		IconFg:         0xFF733146,
		IconBorder:     0xFFFFC2D1,
		SecBtnBg:       0xFFFFF9FB,
		SecBtnFg:       0xFF733146,
		SecBtnBorder:   0xFFF4A5BA,
		TTLOk:          0xFF8C2B4B,
		TTLWarn:        0xFF8A3E2D,
		TTLCrit:        0xFF8E1B3A,
		TTLBarOk:       0xFFFF8FAB,
		TTLBarWarn:     0xFFD4846A,
		TTLBarCrit:     0xFFB83254,
		BorderThick:    1.4,
	},
	// 3: sakura:mocha
	{
		Key: "sakura:mocha", Palette: "sakura", Theme: "mocha", IsMocha: true, IsComic: false,
		ShellBg:        0xF21A0E14,
		ShellBorder:    0xFF7C3F59,
		ShadowColor:    0xFF000000,
		ShadowOpacity:  0.48,
		HeroBg:         0xFF25141C,
		HeroBorderOk:   0xFF5C2E42,
		HeroBorderWarn: 0xFFE89D84,
		HeroBorderCrit: 0xFFE0527B,
		TextPrimary:    0xFFFCEAF0,
		TextMuted:      0xFFC48EA2,
		Divider:        0xFF5C2E42,
		TrackBg:        0xFF140A0F,
		TrackBorder:    0xFF5C2E42,
		TickNormal:     0x66FCEAF0,
		TickWarn:       0xCCF7BCA4,
		TickCrit:       0xCCE0527B,
		FillOk1:        0xFFFFC2D1,
		FillOk2:        0xFFFF8FAB,
		FillWarn1:      0xFFF7BCA4,
		FillWarn2:      0xFFE89D84,
		FillCrit1:      0xFFFF7F9F,
		FillCrit2:      0xFFE0527B,
		OkColor:        0xFFFF9BB4,
		OkBg:           0x29FF8FAB,
		OkBorder:       0x66FF8FAB,
		WarnColor:      0xFFF7BCA4,
		WarnBg:         0x26F7BCA4,
		WarnBorder:     0x66F7BCA4,
		CritColor:      0xFFFF7F9F,
		CritBg:         0x2EE0527B,
		CritBorder:     0x88E0527B,
		AccentBg:       0xFFFF8FAB,
		AccentFg:       0xFF2B0D18,
		AccentBorder:   0xFFFFA6BE,
		ChipOnBg:       0x29FF8FAB,
		ChipOnFg:       0xFFFF9BB4,
		ChipOnBorder:   0xFF7C3F59,
		ChipLockBg:     0x26F7BCA4,
		ChipLockFg:     0xFFF7BCA4,
		ChipLockBorder: 0xFFE89D84,
		KeepOnBg:       0x29FF8FAB,
		KeepOnFg:       0xFFFFA6BE,
		KeepOnBorder:   0xFF7C3F59,
		KeepOffBg:      0xFF301A24,
		KeepOffFg:      0xFFC48EA2,
		KeepOffBorder:  0xFF5C2E42,
		IconBg:         0xFF301A24,
		IconFg:         0xFFFCEAF0,
		IconBorder:     0xFF5C2E42,
		SecBtnBg:       0xFF301A24,
		SecBtnFg:       0xFFFCEAF0,
		SecBtnBorder:   0xFF7C3F59,
		TTLOk:          0xFFFFA6BE,
		TTLWarn:        0xFFF7BCA4,
		TTLCrit:        0xFFFF7F9F,
		TTLBarOk:       0xFFFF8FAB,
		TTLBarWarn:     0xFFF7BCA4,
		TTLBarCrit:     0xFFE0527B,
		BorderThick:    1.4,
	},
	// 4: unit00:light
	{
		Key: "unit00:light", Palette: "unit00", Theme: "light", IsMocha: false, IsComic: false,
		ShellBg:        0xFAF8FCFF,
		ShellBorder:    0xFF68A5D4,
		ShadowColor:    0xFF1B5A8C,
		ShadowOpacity:  0.16,
		HeroBg:         0xFFFFFFFF,
		HeroBorderOk:   0xFF87B9DF,
		HeroBorderWarn: 0xFFC96A1B,
		HeroBorderCrit: 0xFFC43B59,
		TextPrimary:    0xFF173A54,
		TextMuted:      0xFF3C6888,
		Divider:        0xFFBAD9EE,
		TrackBg:        0xFFDFEFFB,
		TrackBorder:    0xFF87B9DF,
		TickNormal:     0x88246EA8,
		TickWarn:       0xCCC96A1B,
		TickCrit:       0xCCC43B59,
		FillOk1:        0xFF5CA4DF,
		FillOk2:        0xFF246EA8,
		FillWarn1:      0xFFF0A45C,
		FillWarn2:      0xFFC96A1B,
		FillCrit1:      0xFFE05574,
		FillCrit2:      0xFFC43B59,
		OkColor:        0xFF135D4F,
		OkBg:           0xFFE6F7F3,
		OkBorder:       0xFF8CD4C5,
		WarnColor:      0xFF8C4508,
		WarnBg:         0xFFFFF4E8,
		WarnBorder:     0xFFF0B982,
		CritColor:      0xFF99213E,
		CritBg:         0xFFFDECEF,
		CritBorder:     0xFFECA3B4,
		AccentBg:       0xFF246EA8,
		AccentFg:       0xFFFFFFFF,
		AccentBorder:   0xFF1B5A8C,
		ChipOnBg:       0xFFD6EBFC,
		ChipOnFg:       0xFF173A54,
		ChipOnBorder:   0xFF68A5D4,
		ChipLockBg:     0xFFFFF4E8,
		ChipLockFg:     0xFF8C4508,
		ChipLockBorder: 0xFFC96A1B,
		KeepOnBg:       0xFFE3F2FD,
		KeepOnFg:       0xFF1B5A8C,
		KeepOnBorder:   0xFF68A5D4,
		KeepOffBg:      0xFFF1F8FE,
		KeepOffFg:      0xFF3C6888,
		KeepOffBorder:  0xFFBAD9EE,
		IconBg:         0xFFF1F8FE,
		IconFg:         0xFF173A54,
		IconBorder:     0xFFBAD9EE,
		SecBtnBg:       0xFFFFFFFF,
		SecBtnFg:       0xFF173A54,
		SecBtnBorder:   0xFF87B9DF,
		TTLOk:          0xFF1B5A8C,
		TTLWarn:        0xFF8C4508,
		TTLCrit:        0xFF99213E,
		TTLBarOk:       0xFF246EA8,
		TTLBarWarn:     0xFFC96A1B,
		TTLBarCrit:     0xFFC43B59,
		BorderThick:    1.4,
	},
	// 5: unit00:mocha
	{
		Key: "unit00:mocha", Palette: "unit00", Theme: "mocha", IsMocha: true, IsComic: false,
		ShellBg:        0xF20A141E,
		ShellBorder:    0xFF3F76A3,
		ShadowColor:    0xFF000000,
		ShadowOpacity:  0.50,
		HeroBg:         0xFF112030,
		HeroBorderOk:   0xFF264866,
		HeroBorderWarn: 0xFFF0A45C,
		HeroBorderCrit: 0xFFF06482,
		TextPrimary:    0xFFE4F2FC,
		TextMuted:      0xFF82B0D2,
		Divider:        0xFF264866,
		TrackBg:        0xFF071018,
		TrackBorder:    0xFF264866,
		TickNormal:     0x66E4F2FC,
		TickWarn:       0xCCF7BE84,
		TickCrit:       0xCCF06482,
		FillOk1:        0xFF87CEF7,
		FillOk2:        0xFF4BA3DF,
		FillWarn1:      0xFFF7BE84,
		FillWarn2:      0xFFF0A45C,
		FillCrit1:      0xFFFF8BA4,
		FillCrit2:      0xFFF06482,
		OkColor:        0xFF6EE3CB,
		OkBg:           0x264CD4B8,
		OkBorder:       0x664CD4B8,
		WarnColor:      0xFFF7BE84,
		WarnBg:         0x26F0A45C,
		WarnBorder:     0x66F0A45C,
		CritColor:      0xFFFF8BA4,
		CritBg:         0x2CF06482,
		CritBorder:     0x88F06482,
		AccentBg:       0xFF66BDF2,
		AccentFg:       0xFF07131D,
		AccentBorder:   0xFF87CEF7,
		ChipOnBg:       0x2666BDF2,
		ChipOnFg:       0xFF8CD0F8,
		ChipOnBorder:   0xFF3F76A3,
		ChipLockBg:     0x26F0A45C,
		ChipLockFg:     0xFFF7BE84,
		ChipLockBorder: 0xFFF0A45C,
		KeepOnBg:       0x2666BDF2,
		KeepOnFg:       0xFF8CD0F8,
		KeepOnBorder:   0xFF3F76A3,
		KeepOffBg:      0xFF162A3E,
		KeepOffFg:      0xFF82B0D2,
		KeepOffBorder:  0xFF264866,
		IconBg:         0xFF162A3E,
		IconFg:         0xFFE4F2FC,
		IconBorder:     0xFF264866,
		SecBtnBg:       0xFF162A3E,
		SecBtnFg:       0xFFE4F2FC,
		SecBtnBorder:   0xFF3F76A3,
		TTLOk:          0xFF8CD0F8,
		TTLWarn:        0xFFF7BE84,
		TTLCrit:        0xFFFF8BA4,
		TTLBarOk:       0xFF66BDF2,
		TTLBarWarn:     0xFFF0A45C,
		TTLBarCrit:     0xFFF06482,
		BorderThick:    1.4,
	},
	// 6: kairos:light
	{
		Key: "kairos:light", Palette: "kairos", Theme: "light", IsMocha: false, IsComic: true,
		ShellBg:        0xFFF2F5F9,
		ShellBorder:    0xFF12161E,
		ShadowColor:    0xFF12161E,
		ShadowOpacity:  0.28,
		HeroBg:         0xFFFFFFFF,
		HeroBorderOk:   0xFF007DA8,
		HeroBorderWarn: 0xFFC97A00,
		HeroBorderCrit: 0xFFD42626,
		TextPrimary:    0xFF12161E,
		TextMuted:      0xFF475569,
		Divider:        0xFF5E708C,
		TrackBg:        0xFF23262E,
		TrackBorder:    0xFF12161E,
		TickNormal:     0x88007DA8,
		TickWarn:       0xCCC97A00,
		TickCrit:       0xCCD42626,
		FillOk1:        0xFF0099CC,
		FillOk2:        0xFF007DA8,
		FillWarn1:      0xFFF4D03F,
		FillWarn2:      0xFFC97A00,
		FillCrit1:      0xFFFF4D4D,
		FillCrit2:      0xFFD42626,
		OkColor:        0xFF13661E,
		OkBg:           0xFFE7F8E8,
		OkBorder:       0xFF239618,
		WarnColor:      0xFF7C4A00,
		WarnBg:         0xFFFFF6DB,
		WarnBorder:     0xFFC97A00,
		CritColor:      0xFF9E1414,
		CritBg:         0xFFFDEAEA,
		CritBorder:     0xFFD42626,
		AccentBg:       0xFFFFB900,
		AccentFg:       0xFF12161E,
		AccentBorder:   0xFF12161E,
		ChipOnBg:       0xFFE0F4FA,
		ChipOnFg:       0xFF005C7D,
		ChipOnBorder:   0xFF12161E,
		ChipLockBg:     0xFFFFF6DB,
		ChipLockFg:     0xFF7C4A00,
		ChipLockBorder: 0xFF12161E,
		KeepOnBg:       0xFFE0F4FA,
		KeepOnFg:       0xFF005C7D,
		KeepOnBorder:   0xFF12161E,
		KeepOffBg:      0xFFE4EAF2,
		KeepOffFg:      0xFF475569,
		KeepOffBorder:  0xFF12161E,
		IconBg:         0xFFE4EAF2,
		IconFg:         0xFF12161E,
		IconBorder:     0xFF12161E,
		SecBtnBg:       0xFFE4EAF2,
		SecBtnFg:       0xFF12161E,
		SecBtnBorder:   0xFF12161E,
		TTLOk:          0xFF005C7D,
		TTLWarn:        0xFF7C4A00,
		TTLCrit:        0xFF9E1414,
		TTLBarOk:       0xFF007DA8,
		TTLBarWarn:     0xFFC97A00,
		TTLBarCrit:     0xFFD42626,
		BorderThick:    2.5,
	},
	// 7: kairos:mocha
	{
		Key: "kairos:mocha", Palette: "kairos", Theme: "mocha", IsMocha: true, IsComic: true,
		ShellBg:        0xFF131720,
		ShellBorder:    0xFFFFB900,
		ShadowColor:    0xFF050609,
		ShadowOpacity:  0.56,
		HeroBg:         0xFF191F2B,
		HeroBorderOk:   0xFF00D2FF,
		HeroBorderWarn: 0xFFF4D03F,
		HeroBorderCrit: 0xFFFF4D4D,
		TextPrimary:    0xFFE8EEF5,
		TextMuted:      0xFF8D9DB5,
		Divider:        0xFF3B4C69,
		TrackBg:        0xFF07090D,
		TrackBorder:    0xFF3B4C69,
		TickNormal:     0x8800D2FF,
		TickWarn:       0xCCF4D03F,
		TickCrit:       0xCCFF4D4D,
		FillOk1:        0xFF4CE8FF,
		FillOk2:        0xFF00D2FF,
		FillWarn1:      0xFFF7DC6F,
		FillWarn2:      0xFFF4D03F,
		FillCrit1:      0xFFFF8585,
		FillCrit2:      0xFFFF4D4D,
		OkColor:        0xFF6BE858,
		OkBg:           0x263EC427,
		OkBorder:       0x883EC427,
		WarnColor:      0xFFF7DC6F,
		WarnBg:         0x26F4D03F,
		WarnBorder:     0x88F4D03F,
		CritColor:      0xFFFF8585,
		CritBg:         0x2CFF4D4D,
		CritBorder:     0x88FF4D4D,
		AccentBg:       0xFFFFB900,
		AccentFg:       0xFF121214,
		AccentBorder:   0xFF07090D,
		ChipOnBg:       0x2600D2FF,
		ChipOnFg:       0xFF7BE8FF,
		ChipOnBorder:   0xFF00D2FF,
		ChipLockBg:     0x26F4D03F,
		ChipLockFg:     0xFFF7DC6F,
		ChipLockBorder: 0xFFF4D03F,
		KeepOnBg:       0x2600D2FF,
		KeepOnFg:       0xFF7BE8FF,
		KeepOnBorder:   0xFF00D2FF,
		KeepOffBg:      0xFF232C3D,
		KeepOffFg:      0xFF8D9DB5,
		KeepOffBorder:  0xFF3B4C69,
		IconBg:         0xFF232C3D,
		IconFg:         0xFFE8EEF5,
		IconBorder:     0xFF3B4C69,
		SecBtnBg:       0xFF232C3D,
		SecBtnFg:       0xFFE8EEF5,
		SecBtnBorder:   0xFF3B4C69,
		TTLOk:          0xFF7BE8FF,
		TTLWarn:        0xFFF7DC6F,
		TTLCrit:        0xFFFF8585,
		TTLBarOk:       0xFF00D2FF,
		TTLBarWarn:     0xFFF4D03F,
		TTLBarCrit:     0xFFFF4D4D,
		BorderThick:    2.5,
	},
	// 8: pandora:light
	{
		Key: "pandora:light", Palette: "pandora", Theme: "light", IsMocha: false, IsComic: true,
		ShellBg:        0xFFF5ECDA,
		ShellBorder:    0xFF141414,
		ShadowColor:    0xFF141414,
		ShadowOpacity:  0.28,
		HeroBg:         0xFFFCF7EC,
		HeroBorderOk:   0xFFE7820B,
		HeroBorderWarn: 0xFFC97A00,
		HeroBorderCrit: 0xFFD42626,
		TextPrimary:    0xFF161412,
		TextMuted:      0xFF594B3B,
		Divider:        0xFF87674A,
		TrackBg:        0xFF23262E,
		TrackBorder:    0xFF141414,
		TickNormal:     0x880E7E8A,
		TickWarn:       0xCCC97A00,
		TickCrit:       0xCCD42626,
		FillOk1:        0xFF14A3B2,
		FillOk2:        0xFF0E7E8A,
		FillWarn1:      0xFFF4D03F,
		FillWarn2:      0xFFC97A00,
		FillCrit1:      0xFFFF4D4D,
		FillCrit2:      0xFFD42626,
		OkColor:        0xFF166B10,
		OkBg:           0xFFE7F6E3,
		OkBorder:       0xFF239618,
		WarnColor:      0xFF7E4700,
		WarnBg:         0xFFFFF1CC,
		WarnBorder:     0xFFC97A00,
		CritColor:      0xFF9B1515,
		CritBg:         0xFFFCE6E2,
		CritBorder:     0xFFD42626,
		AccentBg:       0xFFFFCC00,
		AccentFg:       0xFF141414,
		AccentBorder:   0xFF141414,
		ChipOnBg:       0xFFDDF4F5,
		ChipOnFg:       0xFF0A5B64,
		ChipOnBorder:   0xFF141414,
		ChipLockBg:     0xFFFFF1CC,
		ChipLockFg:     0xFF7E4700,
		ChipLockBorder: 0xFF141414,
		KeepOnBg:       0xFFDDF4F5,
		KeepOnFg:       0xFF0A5B64,
		KeepOnBorder:   0xFF141414,
		KeepOffBg:      0xFFE7D6B1,
		KeepOffFg:      0xFF594B3B,
		KeepOffBorder:  0xFF141414,
		IconBg:         0xFFE7D6B1,
		IconFg:         0xFF161412,
		IconBorder:     0xFF141414,
		SecBtnBg:       0xFFE7D6B1,
		SecBtnFg:       0xFF161412,
		SecBtnBorder:   0xFF141414,
		TTLOk:          0xFF0A5B64,
		TTLWarn:        0xFF7E4700,
		TTLCrit:        0xFF9B1515,
		TTLBarOk:       0xFF0E7E8A,
		TTLBarWarn:     0xFFC97A00,
		TTLBarCrit:     0xFFD42626,
		BorderThick:    2.5,
	},
	// 9: pandora:mocha
	{
		Key: "pandora:mocha", Palette: "pandora", Theme: "mocha", IsMocha: true, IsComic: true,
		ShellBg:        0xFF1A1F27,
		ShellBorder:    0xFFFFCC00,
		ShadowColor:    0xFF08090C,
		ShadowOpacity:  0.56,
		HeroBg:         0xFF222933,
		HeroBorderOk:   0xFFFCB100,
		HeroBorderWarn: 0xFFF4D03F,
		HeroBorderCrit: 0xFFFF4D4D,
		TextPrimary:    0xFFE1E8ED,
		TextMuted:      0xFF94A6B5,
		Divider:        0xFF3B4C66,
		TrackBg:        0xFF0A0B0E,
		TrackBorder:    0xFF3B4C66,
		TickNormal:     0x8811CCCF,
		TickWarn:       0xCCF4D03F,
		TickCrit:       0xCCFF4D4D,
		FillOk1:        0xFF42E8EB,
		FillOk2:        0xFF11CCCF,
		FillWarn1:      0xFFF7DC6F,
		FillWarn2:      0xFFF4D03F,
		FillCrit1:      0xFFFF8F8F,
		FillCrit2:      0xFFFF4D4D,
		OkColor:        0xFF6BE858,
		OkBg:           0x263EC427,
		OkBorder:       0x883EC427,
		WarnColor:      0xFFF7DC6F,
		WarnBg:         0x26F4D03F,
		WarnBorder:     0x88F4D03F,
		CritColor:      0xFFFF8F8F,
		CritBg:         0x2CFF4D4D,
		CritBorder:     0x88FF4D4D,
		AccentBg:       0xFFFFCC00,
		AccentFg:       0xFF141414,
		AccentBorder:   0xFF0A0B0E,
		ChipOnBg:       0x2611CCCF,
		ChipOnFg:       0xFF74ECF0,
		ChipOnBorder:   0xFF11CCCF,
		ChipLockBg:     0x26F4D03F,
		ChipLockFg:     0xFFF7DC6F,
		ChipLockBorder: 0xFFF4D03F,
		KeepOnBg:       0x2611CCCF,
		KeepOnFg:       0xFF74ECF0,
		KeepOnBorder:   0xFF11CCCF,
		KeepOffBg:      0xFF2B3442,
		KeepOffFg:      0xFF94A6B5,
		KeepOffBorder:  0xFF3B4C66,
		IconBg:         0xFF2B3442,
		IconFg:         0xFFE1E8ED,
		IconBorder:     0xFF3B4C66,
		SecBtnBg:       0xFF2B3442,
		SecBtnFg:       0xFFE1E8ED,
		SecBtnBorder:   0xFF3B4C66,
		TTLOk:          0xFF74ECF0,
		TTLWarn:        0xFFF7DC6F,
		TTLCrit:        0xFFFF8F8F,
		TTLBarOk:       0xFF11CCCF,
		TTLBarWarn:     0xFFF4D03F,
		TTLBarCrit:     0xFFFF4D4D,
		BorderThick:    2.5,
	},
	// 10: echo3:light
	{
		Key: "echo3:light", Palette: "echo3", Theme: "light", IsMocha: false, IsComic: true,
		ShellBg:        0xFFEDF4FA,
		ShellBorder:    0xFF101929,
		ShadowColor:    0xFF101929,
		ShadowOpacity:  0.28,
		HeroBg:         0xFFFFFFFF,
		HeroBorderOk:   0xFF0FB6BD,
		HeroBorderWarn: 0xFFC97A00,
		HeroBorderCrit: 0xFFD42626,
		TextPrimary:    0xFF101929,
		TextMuted:      0xFF47607E,
		Divider:        0xFF235789,
		TrackBg:        0xFF1B2433,
		TrackBorder:    0xFF101929,
		TickNormal:     0x880FB6BD,
		TickWarn:       0xCCC97A00,
		TickCrit:       0xCCD42626,
		FillOk1:        0xFF1AD0D8,
		FillOk2:        0xFF0FB6BD,
		FillWarn1:      0xFFF4D03F,
		FillWarn2:      0xFFC97A00,
		FillCrit1:      0xFFFF4D4D,
		FillCrit2:      0xFFD42626,
		OkColor:        0xFF13661E,
		OkBg:           0xFFE6F7E8,
		OkBorder:       0xFF239618,
		WarnColor:      0xFF824900,
		WarnBg:         0xFFFFF4D6,
		WarnBorder:     0xFFC97A00,
		CritColor:      0xFF9E1414,
		CritBg:         0xFFFDEAEA,
		CritBorder:     0xFFD42626,
		AccentBg:       0xFF0FB6BD,
		AccentFg:       0xFF07191C,
		AccentBorder:   0xFF101929,
		ChipOnBg:       0xFFDCF7F8,
		ChipOnFg:       0xFF00737A,
		ChipOnBorder:   0xFF101929,
		ChipLockBg:     0xFFFFF4D6,
		ChipLockFg:     0xFF824900,
		ChipLockBorder: 0xFF101929,
		KeepOnBg:       0xFFDCF7F8,
		KeepOnFg:       0xFF00737A,
		KeepOnBorder:   0xFF101929,
		KeepOffBg:      0xFFDCEAF5,
		KeepOffFg:      0xFF47607E,
		KeepOffBorder:  0xFF101929,
		IconBg:         0xFFDCEAF5,
		IconFg:         0xFF101929,
		IconBorder:     0xFF101929,
		SecBtnBg:       0xFFDCEAF5,
		SecBtnFg:       0xFF101929,
		SecBtnBorder:   0xFF101929,
		TTLOk:          0xFF00737A,
		TTLWarn:        0xFF824900,
		TTLCrit:        0xFF9E1414,
		TTLBarOk:       0xFF0FB6BD,
		TTLBarWarn:     0xFFC97A00,
		TTLBarCrit:     0xFFD42626,
		BorderThick:    2.5,
	},
	// 11: echo3:mocha
	{
		Key: "echo3:mocha", Palette: "echo3", Theme: "mocha", IsMocha: true, IsComic: true,
		ShellBg:        0xFF0E1028,
		ShellBorder:    0xFF11CCCF,
		ShadowColor:    0xFF04050F,
		ShadowOpacity:  0.58,
		HeroBg:         0xFF151C36,
		HeroBorderOk:   0xFF11CCCF,
		HeroBorderWarn: 0xFFFCB100,
		HeroBorderCrit: 0xFFFF4D4D,
		TextPrimary:    0xFFE6F2FA,
		TextMuted:      0xFF8CA9C4,
		Divider:        0xFF36716B,
		TrackBg:        0xFF060712,
		TrackBorder:    0xFF36716B,
		TickNormal:     0x8811CCCF,
		TickWarn:       0xCCFCB100,
		TickCrit:       0xCCFF4D4D,
		FillOk1:        0xFF42E8EB,
		FillOk2:        0xFF11CCCF,
		FillWarn1:      0xFFFFD04D,
		FillWarn2:      0xFFFCB100,
		FillCrit1:      0xFFFF8585,
		FillCrit2:      0xFFFF4D4D,
		OkColor:        0xFF6BE858,
		OkBg:           0x263EC427,
		OkBorder:       0x883EC427,
		WarnColor:      0xFFFFD04D,
		WarnBg:         0x26FCB100,
		WarnBorder:     0x88FCB100,
		CritColor:      0xFFFF8585,
		CritBg:         0x2CFF4D4D,
		CritBorder:     0x88FF4D4D,
		AccentBg:       0xFF11CCCF,
		AccentFg:       0xFF07161B,
		AccentBorder:   0xFF060712,
		ChipOnBg:       0x2611CCCF,
		ChipOnFg:       0xFF7CF4F6,
		ChipOnBorder:   0xFF11CCCF,
		ChipLockBg:     0x26FCB100,
		ChipLockFg:     0xFFFFD04D,
		ChipLockBorder: 0xFFFCB100,
		KeepOnBg:       0x2611CCCF,
		KeepOnFg:       0xFF7CF4F6,
		KeepOnBorder:   0xFF11CCCF,
		KeepOffBg:      0xFF1E2A4D,
		KeepOffFg:      0xFF8CA9C4,
		KeepOffBorder:  0xFF36716B,
		IconBg:         0xFF1E2A4D,
		IconFg:         0xFFE6F2FA,
		IconBorder:     0xFF36716B,
		SecBtnBg:       0xFF1E2A4D,
		SecBtnFg:       0xFFE6F2FA,
		SecBtnBorder:   0xFF36716B,
		TTLOk:          0xFF7CF4F6,
		TTLWarn:        0xFFFFD04D,
		TTLCrit:        0xFFFF8585,
		TTLBarOk:       0xFF11CCCF,
		TTLBarWarn:     0xFFFCB100,
		TTLBarCrit:     0xFFFF4D4D,
		BorderThick:    2.5,
	},
	// 12: candy:light
	{
		Key: "candy:light", Palette: "candy", Theme: "light", IsMocha: false, IsComic: false,
		ShellBg:        0xFAF4F4F0,
		ShellBorder:    0xFF141414,
		ShadowColor:    0xFF141414,
		ShadowOpacity:  0.24,
		HeroBg:         0xFFFFFFFF,
		HeroBorderOk:   0xFF141414,
		HeroBorderWarn: 0xFFB56E00,
		HeroBorderCrit: 0xFFB82318,
		TextPrimary:    0xFF141414,
		TextMuted:      0xFF545760,
		Divider:        0xFFC8C8C0,
		TrackBg:        0xFF1E2028,
		TrackBorder:    0xFF141414,
		TickNormal:     0x66FFFFFF,
		TickWarn:       0xCCFFC900,
		TickCrit:       0xCCFF6B4A,
		FillOk1:        0xFFB1FF6B,
		FillOk2:        0xFF98F5FF,
		FillWarn1:      0xFFFFC900,
		FillWarn2:      0xFFFFAE33,
		FillCrit1:      0xFFFF6B4A,
		FillCrit2:      0xFFFF90E8,
		OkColor:        0xFF1C5700,
		OkBg:           0xFFB1FF6B,
		OkBorder:       0xFF141414,
		WarnColor:      0xFF7A4700,
		WarnBg:         0xFFFFC900,
		WarnBorder:     0xFF141414,
		CritColor:      0xFFA61E14,
		CritBg:         0xFFFFEDE8,
		CritBorder:     0xFFB82318,
		AccentBg:       0xFF98F5FF,
		AccentFg:       0xFF141414,
		AccentBorder:   0xFF141414,
		ChipOnBg:       0xFFB1FF6B,
		ChipOnFg:       0xFF141414,
		ChipOnBorder:   0xFF141414,
		ChipLockBg:     0xFFFFC900,
		ChipLockFg:     0xFF141414,
		ChipLockBorder: 0xFF141414,
		KeepOnBg:       0xFFE3FDFF,
		KeepOnFg:       0xFF03576B,
		KeepOnBorder:   0xFF141414,
		KeepOffBg:      0xFFFFFFFF,
		KeepOffFg:      0xFF545760,
		KeepOffBorder:  0xFF141414,
		IconBg:         0xFFFFFFFF,
		IconFg:         0xFF141414,
		IconBorder:     0xFF141414,
		SecBtnBg:       0xFFFFFFFF,
		SecBtnFg:       0xFF141414,
		SecBtnBorder:   0xFF141414,
		TTLOk:          0xFF03576B,
		TTLWarn:        0xFF7A4700,
		TTLCrit:        0xFFA61E14,
		TTLBarOk:       0xFF98F5FF,
		TTLBarWarn:     0xFFFFC900,
		TTLBarCrit:     0xFFFF6B4A,
		BorderThick:    1.8,
	},
	// 13: candy:mocha
	{
		Key: "candy:mocha", Palette: "candy", Theme: "mocha", IsMocha: true, IsComic: false,
		ShellBg:        0xF2111520,
		ShellBorder:    0xFF98F5FF,
		ShadowColor:    0xFF040409,
		ShadowOpacity:  0.50,
		HeroBg:         0xFF191F2E,
		HeroBorderOk:   0xFF98F5FF,
		HeroBorderWarn: 0xFFFFC900,
		HeroBorderCrit: 0xFFFF6B4A,
		TextPrimary:    0xFFF5F9FF,
		TextMuted:      0xFF9BA8C7,
		Divider:        0xFF384361,
		TrackBg:        0xFF242D45,
		TrackBorder:    0xFF56658F,
		TickNormal:     0x6698F5FF,
		TickWarn:       0xCCFFC900,
		TickCrit:       0xCCFF6B4A,
		FillOk1:        0xFFB1FF6B,
		FillOk2:        0xFF98F5FF,
		FillWarn1:      0xFFFFC900,
		FillWarn2:      0xFFFFAE33,
		FillCrit1:      0xFFFF6B4A,
		FillCrit2:      0xFFFF90E8,
		OkColor:        0xFFB1FF6B,
		OkBg:           0x28B1FF6B,
		OkBorder:       0xFFB1FF6B,
		WarnColor:      0xFFFFD54F,
		WarnBg:         0x28FFC900,
		WarnBorder:     0xFFFFC900,
		CritColor:      0xFFFF9780,
		CritBg:         0x2EFF6B4A,
		CritBorder:     0xFFFF6B4A,
		AccentBg:       0xFF98F5FF,
		AccentFg:       0xFF141414,
		AccentBorder:   0xFF98F5FF,
		ChipOnBg:       0x28B1FF6B,
		ChipOnFg:       0xFFB1FF6B,
		ChipOnBorder:   0xFFB1FF6B,
		ChipLockBg:     0x28FFC900,
		ChipLockFg:     0xFFFFD54F,
		ChipLockBorder: 0xFFFFC900,
		KeepOnBg:       0x2898F5FF,
		KeepOnFg:       0xFF98F5FF,
		KeepOnBorder:   0xFF98F5FF,
		KeepOffBg:      0xFF232B40,
		KeepOffFg:      0xFF9BA8C7,
		KeepOffBorder:  0xFF384361,
		IconBg:         0xFF232B40,
		IconFg:         0xFFF5F9FF,
		IconBorder:     0xFF56658F,
		SecBtnBg:       0xFF232B40,
		SecBtnFg:       0xFFF5F9FF,
		SecBtnBorder:   0xFF56658F,
		TTLOk:          0xFF98F5FF,
		TTLWarn:        0xFFFFD54F,
		TTLCrit:        0xFFFF9780,
		TTLBarOk:       0xFF98F5FF,
		TTLBarWarn:     0xFFFFC900,
		TTLBarCrit:     0xFFFF6B4A,
		BorderThick:    1.6,
	},
	// 14: classic:light
	{
		Key: "classic:light", Palette: "classic", Theme: "light", IsMocha: false, IsComic: false,
		ShellBg:        0xFAFFFFFF,
		ShellBorder:    0xFFCBD2DC,
		ShadowColor:    0xFF0F172A,
		ShadowOpacity:  0.16,
		HeroBg:         0xFFF2F7FF,
		HeroBorderOk:   0xFFBFDBFE,
		HeroBorderWarn: 0xFFF59E0B,
		HeroBorderCrit: 0xFFF87171,
		TextPrimary:    0xFF0F172A,
		TextMuted:      0xFF5B6472,
		Divider:        0xFFDDE3EC,
		TrackBg:        0xFFE2E8F0,
		TrackBorder:    0xFF94A3B8,
		TickNormal:     0x66475569,
		TickWarn:       0xCCCA8A04,
		TickCrit:       0xCCDC2626,
		FillOk1:        0xFF2563EB,
		FillOk2:        0xFF0EA5E9,
		FillWarn1:      0xFFF59E0B,
		FillWarn2:      0xFFEA580C,
		FillCrit1:      0xFFEF4444,
		FillCrit2:      0xFFDC2626,
		OkColor:        0xFF166534,
		OkBg:           0xFFECFDF5,
		OkBorder:       0xFFBBF7D0,
		WarnColor:      0xFF92400E,
		WarnBg:         0xFFFFFBEB,
		WarnBorder:     0xFFFDE68A,
		CritColor:      0xFF991B1B,
		CritBg:         0xFFFEF2F2,
		CritBorder:     0xFFFECACA,
		AccentBg:       0xFF2563EB,
		AccentFg:       0xFFFFFFFF,
		AccentBorder:   0xFF1D4ED8,
		ChipOnBg:       0xFFECFDF5,
		ChipOnFg:       0xFF166534,
		ChipOnBorder:   0xFF86EFAC,
		ChipLockBg:     0xFFFFFBEB,
		ChipLockFg:     0xFF92400E,
		ChipLockBorder: 0xFFFCD34D,
		KeepOnBg:       0xFFEFF6FF,
		KeepOnFg:       0xFF1E40AF,
		KeepOnBorder:   0xFF93C5FD,
		KeepOffBg:      0xFFF8FAFC,
		KeepOffFg:      0xFF64748B,
		KeepOffBorder:  0xFFCBD5E1,
		IconBg:         0xFFF8FAFC,
		IconFg:         0xFF334155,
		IconBorder:     0xFFCBD5E1,
		SecBtnBg:       0xFFFFFFFF,
		SecBtnFg:       0xFF111827,
		SecBtnBorder:   0xFFCBD5E1,
		TTLOk:          0xFF1D4ED8,
		TTLWarn:        0xFFB45309,
		TTLCrit:        0xFFB91C1C,
		TTLBarOk:       0xFF2563EB,
		TTLBarWarn:     0xFFF59E0B,
		TTLBarCrit:     0xFFEF4444,
		BorderThick:    1.2,
	},
	// 15: classic:mocha
	{
		Key: "classic:mocha", Palette: "classic", Theme: "mocha", IsMocha: true, IsComic: false,
		ShellBg:        0xF20E0E17,
		ShellBorder:    0xFF313244,
		ShadowColor:    0xFF000000,
		ShadowOpacity:  0.46,
		HeroBg:         0xFF161623,
		HeroBorderOk:   0xFF313244,
		HeroBorderWarn: 0xFFF9E2AF,
		HeroBorderCrit: 0xFFF38BA8,
		TextPrimary:    0xFFCDD6F4,
		TextMuted:      0xFF9399B2,
		Divider:        0xFF313244,
		TrackBg:        0xFF1E1E2E,
		TrackBorder:    0xFF45475A,
		TickNormal:     0x55CDD6F4,
		TickWarn:       0xCCF9E2AF,
		TickCrit:       0xCCF38BA8,
		FillOk1:        0xFF89B4FA,
		FillOk2:        0xFF94E2D5,
		FillWarn1:      0xFFFAB387,
		FillWarn2:      0xFFF9E2AF,
		FillCrit1:      0xFFF38BA8,
		FillCrit2:      0xFFEBA0AC,
		OkColor:        0xFFA6E3A1,
		OkBg:           0x1FA6E3A1,
		OkBorder:       0x55A6E3A1,
		WarnColor:      0xFFF9E2AF,
		WarnBg:         0x1FF9E2AF,
		WarnBorder:     0x55F9E2AF,
		CritColor:      0xFFF38BA8,
		CritBg:         0x1FF38BA8,
		CritBorder:     0x55F38BA8,
		AccentBg:       0xFFCBA6F7,
		AccentFg:       0xFF11111B,
		AccentBorder:   0xFFCBA6F7,
		ChipOnBg:       0x22A6E3A1,
		ChipOnFg:       0xFFA6E3A1,
		ChipOnBorder:   0x55A6E3A1,
		ChipLockBg:     0x22F9E2AF,
		ChipLockFg:     0xFFF9E2AF,
		ChipLockBorder: 0x55F9E2AF,
		KeepOnBg:       0x2289B4FA,
		KeepOnFg:       0xFF89B4FA,
		KeepOnBorder:   0x5589B4FA,
		KeepOffBg:      0xFF181825,
		KeepOffFg:      0xFF9399B2,
		KeepOffBorder:  0xFF313244,
		IconBg:         0xFF181825,
		IconFg:         0xFFBAC2DE,
		IconBorder:     0xFF313244,
		SecBtnBg:       0xFF181825,
		SecBtnFg:       0xFFCDD6F4,
		SecBtnBorder:   0xFF313244,
		TTLOk:          0xFF89B4FA,
		TTLWarn:        0xFFF9E2AF,
		TTLCrit:        0xFFF38BA8,
		TTLBarOk:       0xFF89B4FA,
		TTLBarWarn:     0xFFF9E2AF,
		TTLBarCrit:     0xFFF38BA8,
		BorderThick:    1.2,
	},
}

// AllThemes returns a copy of every theme in menu order.
func AllThemes() [ThemeCount]ThemeDef {
	return allThemes
}

// FindThemeByKey returns the theme with the given "palette:mode" key, or
// macaron:light when the key is unknown.
func FindThemeByKey(key string) ThemeDef {
	for _, t := range allThemes {
		if t.Key == key {
			return t
		}
	}
	return allThemes[0]
}

// HasThemeKey reports whether key names one of the themes.
func HasThemeKey(key string) bool {
	for _, t := range allThemes {
		if t.Key == key {
			return true
		}
	}
	return false
}

var paletteMenuDefs = [PaletteCount]PaletteMenuDef{
	{ID: "macaron", Zh: "马卡龙", En: "Macaron", FillARGB: 0xFFFFC900, StrokeARGB: 0xFF141414},
	{ID: "sakura", Zh: "樱花粉雪", En: "Sakura Snow", FillARGB: 0xFFFF8FAB, StrokeARGB: 0xFF733146},
	{ID: "unit00", Zh: "零号机", En: "Unit-00", FillARGB: 0xFF66BDF2, StrokeARGB: 0xFF246EA8},
	{ID: "kairos", Zh: "凯罗斯 BL4", En: "Kairos (BL4)", FillARGB: 0xFFFFB900, StrokeARGB: 0xFF07090D},
	{ID: "pandora", Zh: "潘多拉 BL2", En: "Pandora (BL2)", FillARGB: 0xFFFFCC00, StrokeARGB: 0xFF141414},
	{ID: "echo3", Zh: "ECHO-3 全息", En: "ECHO-3 (BL3)", FillARGB: 0xFF11CCCF, StrokeARGB: 0xFF0E0B26},
	{ID: "candy", Zh: "糖果弹窗", En: "Candy Window", FillARGB: 0xFF98F5FF, StrokeARGB: 0xFF141414},
	{ID: "classic", Zh: "经典", En: "Classic", FillARGB: 0xFF2563EB, StrokeARGB: 0xFF64748B},
}

var modeMenuDefs = [ModeCount]ModeMenuDef{
	{ID: "light", Zh: "浅色 (Light)", En: "Light"},
	{ID: "mocha", Zh: "深色 (Mocha)", En: "Dark (Mocha)"},
}

// PaletteMenuDefs returns the palette sub-menu entries.
func PaletteMenuDefs() [PaletteCount]PaletteMenuDef {
	return paletteMenuDefs
}

// ModeMenuDefs returns the light/dark sub-menu entries.
func ModeMenuDefs() [ModeCount]ModeMenuDef {
	return modeMenuDefs
}

type uiText struct {
	zh string
	en string
}

var uiTexts = map[string]uiText{
	"autoFollow":        {zh: "自动跟随", en: "Auto"},
	"locked":            {zh: "已锁定", en: "Locked"},
	"keepOn":            {zh: "保活: 开", en: "Warm: ON"},
	"keepOff":           {zh: "保活: 关", en: "Warm: OFF"},
	"ttlTitle":          {zh: "提示词缓存 TTL", en: "Prompt Cache TTL"},
	"ttlExpired":        {zh: "已过期", en: "Expired"},
	"ttlCold":           {zh: "等待会话", en: "Waiting"},
	"copyPrompt":        {zh: "交接提示", en: "Prompt"},
	"copyBrief":         {zh: "实时简报", en: "Live Brief"},
	"copyCompact":       {zh: "/compact", en: "/compact"},
	"tipCopyPrompt":     {zh: "复制四节交接指令（含事实锚点、Git 现场与恢复命令，贴给当前窗口生成交接单）", en: "Copy 4-section handoff prompt (anchors, Git snapshot & resume commands)"},
	"tipCopyBrief":      {zh: "复制当前会话实时事实简报 Markdown（含检查点、已改文件与缓存诊断）", en: "Copy live session brief Markdown (checkpoint, modified files & cache diagnostics)"},
	"tipCopyCompact":    {zh: "复制单行 /compact 焦点压缩指令（保留约束、已改文件、失败报错与待办）", en: "Copy single-line /compact command with key session anchors"},
	"tipKeepMinus":      {zh: "减少当前会话最大自动保活次数（最少 1 次）", en: "Decrease max auto-keepalive rounds for this session (min 1)"},
	"tipKeepPlus":       {zh: "增加当前会话最大自动保活次数（最多 20 次）", en: "Increase max auto-keepalive rounds for this session (max 20)"},
	"copyBusy":          {zh: "生成中…", en: "Working…"},
	"copied":            {zh: "\u2713 已复制", en: "\u2713 Copied"},
	"copiedCompat":      {zh: "\u2713 已复制简版", en: "\u2713 Copied Brief"},
	"copiedGeneric":     {zh: "\u2713 已复制通用", en: "\u2713 Generic"},
	"copyFail":          {zh: "暂无会话", en: "No Session"},
	"copyErr":           {zh: "请求失败", en: "Req Failed"},
	"copyTimeout":       {zh: "请求超时", en: "Timed Out"},
	"copyClipErr":       {zh: "剪贴板忙", en: "Clip Busy"},
	"wmOk":              {zh: "OK", en: "OK"},
	"wmWarn":            {zh: "偏高", en: "HIGH"},
	"wmCrit":            {zh: "危急", en: "HOT"},
	"tipAuto":           {zh: "点击切换：自动跟随最新会话 / 锁定当前会话", en: "Toggle Auto-Follow / Lock current conversation"},
	"tipKeep":           {zh: "开关当前会话提示词缓存自动保活", en: "Toggle automatic cache keepalive for current session"},
	"tipLock":           {zh: "切换：悬停自动收起 / 锁定展开卡片", en: "Toggle hover auto-collapse / pin expanded card"},
	"tipTheme":          {zh: "选择配色与明暗模式（点击展开菜单）", en: "Choose palette & light/dark mode"},
	"tipRefresh":        {zh: "立即刷新上下文与缓存数据", en: "Refresh telemetry now"},
	"tipClose":          {zh: "关闭灵动岛小窗", en: "Close companion island"},
	"quota5h":           {zh: "5h", en: "5h"},
	"quotaWk":           {zh: "周", en: "Wk"},
	"quotaFull":         {zh: "满额", en: "Full"},
	"quotaSoon":         {zh: "即将重置", en: "Soon"},
	"tipQuota":          {zh: "Gemini 剩余额度 — 点击立即刷新", en: "Gemini quota — click to refresh"},
	"tipQuotaBusy":      {zh: "正在刷新 Gemini 额度...", en: "Refreshing Gemini quota..."},
	"tipQuotaToggleOn":  {zh: "灵动岛额度条：已开启（点击隐藏）", en: "Island quota bar: ON (click to hide)"},
	"tipQuotaToggleOff": {zh: "灵动岛额度条：已隐藏（点击显示）", en: "Island quota bar: OFF (click to show)"},
	"menuShowQuota":     {zh: "显示额度条 (Gemini 5h / 周)", en: "Show Quota Bar (Gemini 5h / Wk)"},
	"tipHostOnlyOn":     {zh: "仅在 Antigravity 内显示：已开启（切去其他程序自动隐藏，点击改为全局悬浮）", en: "Antigravity-only: ON (hides in other apps; click for global float)"},
	"tipHostOnlyOff":    {zh: "全局悬浮显示（切去其他程序仍置顶，点击改为仅在 Antigravity 内显示）", en: "Global float: ON (stays over other apps; click for Antigravity-only)"},
	"menuHostOnly":      {zh: "仅在 Antigravity 内显示（切程序自动隐藏）", en: "Only Show in Antigravity (Auto-Hide)"},
	"menuAutoLaunch":    {zh: "随 Antigravity 启动自动打开悬浮小窗", en: "Auto-Open on Antigravity Startup"},
	"menuThemeSub":      {zh: "切换配色与明暗", en: "Palette & Theme"},
	"followPrefix":      {zh: "跟随：", en: "Following: "},
	"lockedPrefix":      {zh: "锁定：", en: "Locked: "},
}

// GetUIText returns the localized UI string for key, or key itself when the
// key is unknown.
func GetUIText(key string, isZh bool) string {
	t, ok := uiTexts[key]
	if !ok {
		return key
	}
	if isZh {
		return t.zh
	}
	return t.en
}

// FormatCompactTokens renders a token count as "850", "86.4k" or "125k".
func FormatCompactTokens(tok int) string {
	if tok <= 0 {
		return "0"
	}
	if tok >= 100000 {
		return fmt.Sprintf("%dk", int(math.Round(float64(tok)/1000.0)))
	}
	if tok >= 1000 {
		return fmt.Sprintf("%.1fk", float64(tok)/1000.0)
	}
	return fmt.Sprintf("%d", tok)
}

// FormatTTL renders seconds as "MM:SS".
func FormatTTL(sec int) string {
	if sec <= 0 {
		return "00:00"
	}
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}

// FormatQuotaCountdown renders the time until a quota reset.
func FormatQuotaCountdown(resetAtMs int64, pct int, nowMs int64, isZh bool) string {
	if resetAtMs <= 0 {
		if pct >= 100 {
			return GetUIText("quotaFull", isZh)
		}
		return ""
	}
	diffSec := int64(math.Floor(float64(resetAtMs-nowMs) / 1000.0))
	if diffSec <= 0 {
		return GetUIText("quotaSoon", isZh)
	}
	if diffSec >= 86400 {
		return fmt.Sprintf("%dd%02dh", diffSec/86400, (diffSec%86400)/3600)
	}
	if diffSec >= 3600 {
		return fmt.Sprintf("%dh%02dm", diffSec/3600, (diffSec%3600)/60)
	}
	if diffSec >= 60 {
		return fmt.Sprintf("%dm", int64(math.Ceil(float64(diffSec)/60.0)))
	}
	return "<1m"
}

// collapseLineBreaks replaces each run of CR/LF characters with one space.
func collapseLineBreaks(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	prevCrLf := false
	for _, r := range text {
		if r == '\r' || r == '\n' {
			if !prevCrLf {
				b.WriteByte(' ')
				prevCrLf = true
			}
			continue
		}
		b.WriteRune(r)
		prevCrLf = false
	}
	return b.String()
}

// WrapInlineCode wraps text in a Markdown code span whose delimiter is one
// backtick longer than the longest backtick run inside it.
func WrapInlineCode(text string) string {
	s := trimASCII(collapseLineBreaks(text))
	maxRun, curRun := 0, 0
	for _, r := range s {
		if r == '`' {
			curRun++
			if curRun > maxRun {
				maxRun = curRun
			}
		} else {
			curRun = 0
		}
	}
	delim := strings.Repeat("`", maxRun+1)
	if s != "" && (strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`")) {
		return delim + " " + s + " " + delim
	}
	return delim + s + delim
}

// SanitizePromptPlainText flattens line breaks and code-wraps text that
// contains a code fence so it cannot break out of a single prompt line.
func SanitizePromptPlainText(text string) string {
	s := trimASCII(collapseLineBreaks(text))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "```") {
		return WrapInlineCode(s)
	}
	return s
}

// PromptResolveStatus says where a resolved handoff prompt came from.
type PromptResolveStatus int

const (
	PromptStatusServer PromptResolveStatus = iota
	PromptStatusLegacyCompat
	PromptStatusUnconfirmed
	PromptStatusInvalidOrMissing
)

// PromptResolveResult is the outcome of ResolvePromptFromHandoff.
type PromptResolveResult struct {
	Status PromptResolveStatus
	Text   string
}

func jsonBool(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

func jsonString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func jsonObject(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok && m != nil
}

func jsonNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func isConfirmed(m map[string]any, key string) bool {
	b, ok := jsonBool(m[key])
	return ok && b
}

func trimmedString(m map[string]any, key string) string {
	s, _ := jsonString(m[key])
	return trimASCII(s)
}

func stringList(v any) []string {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, _ := jsonString(item)
		out = append(out, s)
	}
	return out
}

// legacyPromptInput converts a pre-handoffPrompt anchors object into the
// shared handoff.PromptInput so the island reuses handoff.FormatSemanticPrompt.
func legacyPromptInput(anchors map[string]any, isZh bool) handoff.PromptInput {
	a := &handoff.PromptAnchors{
		Confirmed:      isConfirmed(anchors, "confirmed"),
		ConversationID: trimmedString(anchors, "conversationId"),
		SessionID:      trimmedString(anchors, "sessionId"),
		Workspace:      trimmedString(anchors, "workspace"),
		Branch:         trimmedString(anchors, "branch"),
		SampledAt:      trimmedString(anchors, "sampledAt"),
		GitHeadStatus:  trimmedString(anchors, "gitHeadStatus"),
		GitHead:        trimmedString(anchors, "gitHead"),
		NextTasks:      stringList(anchors["nextTasks"]),
		ModifiedFiles:  stringList(anchors["modifiedFiles"]),
	}
	if a.GitHeadStatus == "" && a.GitHead != "" {
		a.GitHeadStatus = "commit"
	}
	if f, ok := jsonNumber(anchors["gitDirtyEntries"]); ok && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
		n := int(math.Floor(f))
		a.GitDirtyEntries = &n
	}
	lang := "en"
	if isZh {
		lang = "zh"
	}
	return handoff.PromptInput{
		ConfirmedConversation: true,
		Lang:                  lang,
		Greeting:              handoff.GreetingPref{Mode: "none"},
		Anchors:               a,
	}
}

// serverPrompt returns the non-empty localized handoffPrompt string, if any.
func serverPrompt(snap map[string]any, isZh bool) (string, bool) {
	hp, ok := jsonObject(snap["handoffPrompt"])
	if !ok {
		return "", false
	}
	langKey := "en"
	if isZh {
		langKey = "zh"
	}
	s, ok := jsonString(hp[langKey])
	if !ok || trimASCII(s) == "" {
		return "", false
	}
	return s, true
}

// ResolvePromptFromHandoff picks the prompt to copy from a /handoff snapshot
// decoded by encoding/json. The snapshot must belong to expectedConvID and be
// confirmed. A present handoffPrompt is authoritative: when it is empty or
// malformed the result is PromptStatusInvalidOrMissing and the markdown field
// is never used. Without handoffPrompt the anchors are formatted through
// handoff.FormatSemanticPrompt.
func ResolvePromptFromHandoff(snap map[string]any, expectedConvID string, isZh bool) PromptResolveResult {
	res := PromptResolveResult{Status: PromptStatusInvalidOrMissing}
	if snap == nil {
		return res
	}
	if v, present := snap["ok"]; present {
		if b, ok := jsonBool(v); !ok || !b {
			return res
		}
	}
	if trimmedString(snap, "scope") != "conversation" {
		return res
	}
	if expectedConvID == "" || trimmedString(snap, "conversationId") != expectedConvID {
		return res
	}
	anchors, anchorsOK := jsonObject(snap["anchors"])
	if !isConfirmed(snap, "confirmedConversation") || !anchorsOK || !isConfirmed(anchors, "confirmed") {
		res.Status = PromptStatusUnconfirmed
		return res
	}
	if _, present := snap["handoffPrompt"]; present {
		text, ok := serverPrompt(snap, isZh)
		if !ok {
			return res
		}
		return PromptResolveResult{Status: PromptStatusServer, Text: text}
	}
	return PromptResolveResult{
		Status: PromptStatusLegacyCompat,
		Text:   handoff.FormatSemanticPrompt(legacyPromptInput(anchors, isZh)),
	}
}

// BuildPromptFromHandoff is the owner-agnostic variant used when no
// conversation id is known: server handoffPrompt first, then the legacy
// anchors through handoff.FormatSemanticPrompt. It returns "" when the
// snapshot is unconfirmed or carries an empty handoffPrompt.
func BuildPromptFromHandoff(snap map[string]any, isZh bool) string {
	if snap == nil {
		return ""
	}
	anchors, anchorsOK := jsonObject(snap["anchors"])
	if _, present := snap["handoffPrompt"]; present {
		if !isConfirmed(snap, "confirmedConversation") || !anchorsOK || !isConfirmed(anchors, "confirmed") {
			return ""
		}
		text, _ := serverPrompt(snap, isZh)
		return text
	}
	if !anchorsOK || !isConfirmed(anchors, "confirmed") {
		return ""
	}
	return handoff.FormatSemanticPrompt(legacyPromptInput(anchors, isZh))
}
