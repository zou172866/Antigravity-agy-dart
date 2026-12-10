package islandwin

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func mustSnap(t *testing.T, raw string) map[string]any {
	t.Helper()
	var snap map[string]any
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		t.Fatalf("parse snapshot: %v", err)
	}
	return snap
}

// TestThemesAndFormatters is ported 1:1 from
// native/island-win/tests/unit_tests.cpp TestThemesAndFormatters.
func TestThemesAndFormatters(t *testing.T) {
	expect := func(cond bool, what string) {
		t.Helper()
		if !cond {
			t.Errorf("expectation failed: %s", what)
		}
	}

	all := AllThemes()
	expect(len(all) == 16, "16 themes")
	expect(len(PaletteMenuDefs()) == 8, "8 palettes")
	expect(len(ModeMenuDefs()) == 2, "2 modes")
	for _, k := range []string{"macaron:light", "candy:light", "candy:mocha", "kairos:mocha", "pandora:light", "echo3:mocha"} {
		expect(HasThemeKey(k), "HasThemeKey "+k)
	}
	expect(!HasThemeKey("unknown:light"), "unknown key rejected")
	expect(FindThemeByKey("unknown:light").Key == "macaron:light", "unknown key falls back to macaron:light")

	kairosMocha := FindThemeByKey("kairos:mocha")
	expect(kairosMocha.IsComic && kairosMocha.IsMocha, "kairos:mocha comic+mocha")
	expect(kairosMocha.ShellBg == 0xFF131720, "kairos:mocha shellBg")
	expect(kairosMocha.ComicInkColor() == 0xFF050608, "kairos:mocha ink")
	expect(kairosMocha.ComicShellInkBorder() == 0xFF07090D, "kairos:mocha shell ink border")
	expect(kairosMocha.ComicStripeColorA() == 0xFFFFB900, "kairos:mocha stripe A")
	expect(kairosMocha.ComicStripeColorB() == 0xFF131720, "kairos:mocha stripe B")
	expect(kairosMocha.HasComicSecondaryShadow(), "kairos:mocha secondary shadow")
	expect(kairosMocha.ComicSecondaryShadowColor() == 0xFFFFB900, "kairos:mocha secondary shadow color")
	expect(kairosMocha.ComicHeroFillColor() == 0xFFF6FAFF, "kairos:mocha hero fill")
	expect(math.Abs(kairosMocha.BorderThick-2.5) < 1e-6, "kairos:mocha borderThick")

	pandoraLight := FindThemeByKey("pandora:light")
	expect(pandoraLight.IsComic && !pandoraLight.IsMocha, "pandora:light comic+light")
	expect(pandoraLight.ShellBg == 0xFFF5ECDA, "pandora:light shellBg")
	expect(pandoraLight.ComicInkColor() == 0xFF141414, "pandora:light ink")
	expect(pandoraLight.ComicShellInkBorder() == 0xFF141414, "pandora:light shell ink border")
	expect(pandoraLight.ComicStripeColorA() == 0xFFFFCC00, "pandora:light stripe A")
	expect(pandoraLight.ComicStripeColorB() == 0xFF141414, "pandora:light stripe B")
	expect(pandoraLight.ComicHeroFillColor() == 0xFFFFCC00, "pandora:light hero fill")
	expect(!pandoraLight.HasComicSecondaryShadow(), "pandora:light no secondary shadow")

	echo3Mocha := FindThemeByKey("echo3:mocha")
	expect(echo3Mocha.IsComic && echo3Mocha.IsMocha, "echo3:mocha comic+mocha")
	expect(echo3Mocha.ShellBg == 0xFF0E1028, "echo3:mocha shellBg")
	expect(echo3Mocha.ComicShellInkBorder() == 0xFF060712, "echo3:mocha shell ink border")
	expect(echo3Mocha.ComicStripeColorA() == 0xFF11CCCF, "echo3:mocha stripe A")
	expect(echo3Mocha.ComicStripeColorB() == 0xFF0E0B26, "echo3:mocha stripe B")

	echo3Light := FindThemeByKey("echo3:light")
	expect(echo3Light.ComicInkColor() == 0xFF101929, "echo3:light ink")
	expect(echo3Light.ComicStripeColorB() == 0xFF101929, "echo3:light stripe B")
	kairosLight := FindThemeByKey("kairos:light")
	expect(kairosLight.ComicInkColor() == 0xFF12161E, "kairos:light ink")
	expect(kairosLight.ComicStripeColorB() == 0xFF12161E, "kairos:light stripe B")
	pandoraMocha := FindThemeByKey("pandora:mocha")
	expect(pandoraMocha.ComicShellInkBorder() == 0xFF0A0B0E, "pandora:mocha shell ink border")

	candyLight := FindThemeByKey("candy:light")
	expect(!candyLight.IsComic && candyLight.AccentBg == 0xFF98F5FF, "candy:light accent")
	expect(math.Abs(candyLight.BorderThick-1.8) < 1e-6, "candy:light borderThick")

	expect(FormatCompactTokens(0) == "0", "tokens 0")
	expect(FormatCompactTokens(850) == "850", "tokens 850")
	expect(FormatCompactTokens(86400) == "86.4k", "tokens 86.4k")
	expect(FormatCompactTokens(125400) == "125k", "tokens 125k")

	expect(FormatTTL(0) == "00:00", "ttl 0")
	expect(FormatTTL(222) == "03:42", "ttl 222")

	now := int64(1700000000000)
	expect(FormatQuotaCountdown(0, 100, now, true) == "满额", "quota full zh")
	expect(FormatQuotaCountdown(0, 100, now, false) == "Full", "quota full en")
	expect(FormatQuotaCountdown(0, 50, now, false) == "", "quota unknown reset")
	expect(FormatQuotaCountdown(now-5000, 50, now, false) == "Soon", "quota soon")
	expect(FormatQuotaCountdown(now+45000, 50, now, false) == "<1m", "quota <1m")
	expect(FormatQuotaCountdown(now+90000, 50, now, false) == "2m", "quota 2m")
	expect(FormatQuotaCountdown(now+(3*3600+6*60)*1000, 50, now, false) == "3h06m", "quota 3h06m")
	expect(FormatQuotaCountdown(now+(2*86400+19*3600)*1000, 50, now, false) == "2d19h", "quota 2d19h")

	expect(WrapInlineCode("a.cpp") == "`a.cpp`", "inline code plain")
	expect(WrapInlineCode("src/a`b.cpp") == "``src/a`b.cpp``", "inline code inner backtick")
	expect(WrapInlineCode("`x`") == "`` `x` ``", "inline code edge backtick padded")
	expect(WrapInlineCode(" a\r\n\nb ") == "`a b`", "inline code line breaks collapsed")
	expect(SanitizePromptPlainText("  T1\r\n ") == "T1", "plain text trimmed")
	expect(SanitizePromptPlainText("\r\n") == "", "plain text empty")
	expect(SanitizePromptPlainText("check ```js\nline2") == "````check ```js line2````", "plain text fence wrapped")

	// BuildPromptFromHandoff + ResolvePromptFromHandoff
	hSnap := mustSnap(t, `{"ok":true,"scope":"conversation","conversationId":"conv-123","confirmedConversation":true,`+
		`"anchors":{"confirmed":true,"conversationId":"conv-123","workspace":"e:/work","branch":"main","gitHead":"abc1234","gitDirtyEntries":2,"nextTasks":["T1","T2"],"modifiedFiles":["a.cpp"]}}`)
	promptEn := BuildPromptFromHandoff(hSnap, false)
	expect(strings.Contains(promptEn, "conv-123"), "legacy build has conv id")
	expect(strings.Contains(promptEn, "`a.cpp`"), "legacy build has modified file")
	expect(strings.Contains(promptEn, "T1; T2"), "legacy build has tasks")

	legacyRes := ResolvePromptFromHandoff(hSnap, "conv-123", false)
	expect(legacyRes.Status == PromptStatusLegacyCompat, "legacy status")
	expect(strings.Contains(legacyRes.Text, "`abc1234`"), "legacy gitHead wrapped as commit")
	expect(strings.Contains(legacyRes.Text, "`2`"), "legacy dirty count")
	expect(legacyRes.Text == promptEn, "resolve and build agree on legacy prompt")

	// Unknown git status & backtick escaping in legacy compat prompt. The
	// wording comes from handoff.FormatSemanticPrompt, not the native
	// compat builder.
	hUnknownGit := mustSnap(t, `{"ok":true,"scope":"conversation","conversationId":"conv-123","confirmedConversation":true,`+
		`"anchors":{"confirmed":true,"conversationId":"conv-123","gitHeadStatus":"unknown","gitHead":"","gitDirtyEntries":null,`+
		`"nextTasks":["check `+"```"+`js\nline2"],"modifiedFiles":["src/a`+"`"+`b.cpp"]}}`)
	unkZh := ResolvePromptFromHandoff(hUnknownGit, "conv-123", true)
	expect(unkZh.Status == PromptStatusLegacyCompat, "unknown git legacy status")
	expect(strings.Contains(unkZh.Text, "HEAD 未知；"), "unknown git head")
	expect(strings.Contains(unkZh.Text, "：未知\n"), "unknown dirty count")
	expect(strings.Contains(unkZh.Text, "``src/a`b.cpp``"), "modified file backtick escaped")
	expect(strings.Contains(unkZh.Text, "````check ```js line2````"), "task fence escaped")

	// Server handoffPrompt priority & strict rejection when present-but-empty or wrong owner
	hServer := mustSnap(t, `{"ok":true,"scope":"conversation","conversationId":"conv-123","confirmedConversation":true,`+
		`"markdown":"# Should Never Be Copied As Prompt",`+
		`"anchors":{"confirmed":true,"conversationId":"conv-redacted"},`+
		`"handoffPrompt":{"zh":"宝宝，四节交接单","en":"Sweetie, 4-section prompt"}}`)
	srvZh := ResolvePromptFromHandoff(hServer, "conv-123", true)
	expect(srvZh.Status == PromptStatusServer && srvZh.Text == "宝宝，四节交接单", "server prompt zh")
	srvEn := ResolvePromptFromHandoff(hServer, "conv-123", false)
	expect(srvEn.Status == PromptStatusServer && srvEn.Text == "Sweetie, 4-section prompt", "server prompt en")
	expect(BuildPromptFromHandoff(hServer, false) == "Sweetie, 4-section prompt", "build prefers server prompt")
	wrongOwner := ResolvePromptFromHandoff(hServer, "conv-other", true)
	expect(wrongOwner.Status == PromptStatusInvalidOrMissing && wrongOwner.Text == "", "wrong owner rejected")

	hEmptyPrompt := mustSnap(t, `{"ok":true,"scope":"conversation","conversationId":"conv-123","confirmedConversation":true,`+
		`"markdown":"# Markdown Must Not Fallback",`+
		`"anchors":{"confirmed":true,"conversationId":"conv-123"},`+
		`"handoffPrompt":{"zh":"","en":""}}`)
	emptyRes := ResolvePromptFromHandoff(hEmptyPrompt, "conv-123", true)
	expect(emptyRes.Status == PromptStatusInvalidOrMissing && emptyRes.Text == "", "empty server prompt rejected")
	expect(BuildPromptFromHandoff(hEmptyPrompt, true) == "", "build rejects empty server prompt")

	hUnconf := mustSnap(t, `{"ok":true,"scope":"conversation","conversationId":"conv-123","confirmedConversation":false,`+
		`"markdown":"# Overview","anchors":{"confirmed":false},"handoffPrompt":{"zh":"","en":""}}`)
	unconfRes := ResolvePromptFromHandoff(hUnconf, "conv-123", true)
	expect(unconfRes.Status == PromptStatusUnconfirmed && unconfRes.Text == "", "unconfirmed rejected")
	expect(BuildPromptFromHandoff(hUnconf, true) == "", "build rejects unconfirmed")
}

var uiTextKeys = []string{
	"autoFollow", "locked", "keepOn", "keepOff", "ttlTitle", "ttlExpired", "ttlCold",
	"copyPrompt", "copyBrief", "copyCompact", "tipCopyPrompt", "tipCopyBrief", "tipCopyCompact",
	"tipKeepMinus", "tipKeepPlus", "copyBusy", "copied", "copiedCompat", "copiedGeneric",
	"copyFail", "copyErr", "copyTimeout", "copyClipErr", "wmOk", "wmWarn", "wmCrit",
	"tipAuto", "tipKeep", "tipLock", "tipTheme", "tipRefresh", "tipClose",
	"quota5h", "quotaWk", "quotaFull", "quotaSoon", "tipQuota", "tipQuotaBusy",
	"tipQuotaToggleOn", "tipQuotaToggleOff", "menuShowQuota", "tipHostOnlyOn", "tipHostOnlyOff",
	"menuHostOnly", "menuAutoLaunch", "menuThemeSub", "followPrefix", "lockedPrefix",
}

func TestThemeKeysAndUIText(t *testing.T) {
	seen := map[string]bool{}
	for i, th := range AllThemes() {
		if th.Key != th.Palette+":"+th.Theme {
			t.Errorf("theme %d: key %q != palette %q + theme %q", i, th.Key, th.Palette, th.Theme)
		}
		if seen[th.Key] {
			t.Errorf("theme %d: duplicate key %q", i, th.Key)
		}
		seen[th.Key] = true
		if th.IsMocha != (th.Theme == "mocha") {
			t.Errorf("theme %q: IsMocha=%v", th.Key, th.IsMocha)
		}
	}
	for _, p := range PaletteMenuDefs() {
		for _, m := range ModeMenuDefs() {
			if !HasThemeKey(p.ID + ":" + m.ID) {
				t.Errorf("missing theme for palette %q mode %q", p.ID, m.ID)
			}
		}
	}

	// themes.cpp GetUiText lists 48 keys.
	if len(uiTextKeys) != 48 || len(uiTexts) != len(uiTextKeys) {
		t.Fatalf("ui text keys: list=%d table=%d, want 48", len(uiTextKeys), len(uiTexts))
	}
	for _, key := range uiTextKeys {
		for _, isZh := range []bool{true, false} {
			got := GetUIText(key, isZh)
			if got == "" || got == key {
				t.Errorf("GetUIText(%q, %v) = %q", key, isZh, got)
			}
		}
	}
	if got := GetUIText("noSuchKey", true); got != "noSuchKey" {
		t.Errorf("fallback = %q, want key", got)
	}
	if GetUIText("copied", true) != "\u2713 已复制" || GetUIText("copied", false) != "\u2713 Copied" {
		t.Errorf("copied text mismatch")
	}
}
