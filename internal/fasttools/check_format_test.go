package fasttools

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"agy-dart/internal/utf8cap"
)

func TestFormatGenericPassingOutputShortVerbatimAndDecisions(t *testing.T) {
	// Short output is preserved verbatim.
	short := "status: ok\napproved: true\n"
	if got := formatGenericPassingOutput(short, 400, 400); got != short {
		t.Fatalf("short receipt should be verbatim, got %q", got)
	}

	// Oversized output emits omission notice and preserves conflicting EN & ZH decision lines in original order.
	var lines []string
	lines = append(lines, "header: rollout-check start")
	lines = append(lines, "deploy: denied (early security freeze)")
	for i := 0; i < 40; i++ {
		lines = append(lines, fmt.Sprintf("progress=%d verbose filler line with lots of padding characters to force compaction", i))
	}
	lines = append(lines, "禁止上线: 存在未修复高危漏洞")
	for i := 40; i < 80; i++ {
		lines = append(lines, fmt.Sprintf("step=%d more filler text with padding characters to overflow budget", i))
	}
	lines = append(lines, "deploy: approved (override check)")
	lines = append(lines, "allowed: false")
	lines = append(lines, "allowed: true")
	lines = append(lines, "summary: completed")

	raw := strings.Join(lines, "\n")
	out := formatGenericPassingOutput(raw, 420, 420)
	if utf8cap.EscapedLen(out) > 420 || utf8.RuneCountInString(out) > 420 {
		t.Fatalf("exceeded budget: escaped=%d runes=%d\n%s", utf8cap.EscapedLen(out), utf8.RuneCountInString(out), out)
	}
	if !strings.Contains(out, "[output omitted, run_checks outputMode=full if safe]") {
		t.Fatalf("expected omission notice, got:\n%s", out)
	}
	if !strings.Contains(out, "deploy: denied") || !strings.Contains(out, "deploy: approved") {
		t.Fatalf("expected both sides of conflicting deploy decision preserved:\n%s", out)
	}
	if !strings.Contains(out, "禁止上线") {
		t.Fatalf("expected ZH rollout decision preserved:\n%s", out)
	}
	idxDenied := strings.Index(out, "deploy: denied")
	idxZH := strings.Index(out, "禁止上线")
	idxApproved := strings.Index(out, "deploy: approved")
	if !(idxDenied < idxZH && idxZH < idxApproved) {
		t.Fatalf("expected original order preserved (denied=%d, zh=%d, approved=%d):\n%s", idxDenied, idxZH, idxApproved, out)
	}
}

func TestFitCompactFailurePreservesRealFailureOverTapDirectiveFlood(t *testing.T) {
	var lines []string
	lines = append(lines, "TAP version 13")
	for i := 1; i <= 40; i++ {
		lines = append(lines, fmt.Sprintf("ok %d - skipped test %02d # SKIP environment missing credentials", i, i))
		lines = append(lines, "  ---", "  duration_ms: 0.2", "  ...")
	}
	lines = append(lines,
		"not ok 41 - real payment failure",
		"  ---",
		"  error: 'AssertionError: expected 200 got 500 in charge.go:88'",
		"  ...",
	)
	for i := 42; i <= 70; i++ {
		lines = append(lines, fmt.Sprintf("not ok %d - todo case %02d # TODO pending spec", i, i))
		lines = append(lines, "  ---", "  error: 'todo noise'", "  ...")
	}

	raw := strings.Join(lines, "\n")
	fitted := fitCompactFailure(raw, 600, 600)
	if utf8cap.EscapedLen(fitted) > 600 || utf8.RuneCountInString(fitted) > 600 {
		t.Fatalf("fitCompactFailure exceeded budget: escaped=%d runes=%d", utf8cap.EscapedLen(fitted), utf8.RuneCountInString(fitted))
	}
	if !strings.Contains(fitted, "expected 200 got 500 in charge.go:88") {
		t.Fatalf("real failure was evicted by TAP SKIP/TODO flood:\n%s", fitted)
	}
	if !strings.Contains(fitted, "... [TAP details omitted]") {
		t.Fatalf("expected TAP details omitted marker:\n%s", fitted)
	}
}

func TestFormatPassingCheckOutputGradleReportTask(t *testing.T) {
	var lines []string
	lines = append(lines, "> Task :app:compileKotlin UP-TO-DATE")
	lines = append(lines, "compileClasspath - Compile classpath")
	for i := 0; i < 40; i++ {
		lines = append(lines, fmt.Sprintf("+--- com.example:dep-%02d:1.0.0 padding text", i))
	}
	lines = append(lines, `\--- com.example:final-dep:2.0.0`)
	out, _ := formatPassingCheckOutput("./gradlew :app:dependencies", strings.Join(lines, "\n"), 0, 500, 500)
	if utf8cap.EscapedLen(out) > 500 {
		t.Fatalf("exceeded budget: %d", utf8cap.EscapedLen(out))
	}
	if !strings.Contains(out, "compileClasspath") || !strings.Contains(out, "final-dep:2.0.0") {
		t.Fatalf("expected gradle dependencies report ends preserved:\n%s", out)
	}
}

func fitToolTextRef(text string, maxChars, maxBytes int, keepTail, inline bool) string {
	if maxChars <= 0 || maxBytes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(text) <= maxChars && utf8cap.EscapedLen(text) <= maxBytes {
		return text
	}
	limit := maxChars
	if maxBytes < limit {
		limit = maxBytes
	}
	marker := ""
	if !inline && limit >= 64 {
		marker = "\n... [truncated] ...\n"
	} else if limit >= 6 {
		marker = "..."
	}
	markerRunes := utf8.RuneCountInString(marker)
	markerEsc := utf8cap.EscapedLen(marker)
	if markerRunes > maxChars || markerEsc > maxBytes {
		return utf8cap.TruncateEscaped(text, utf8cap.Budget(maxBytes))
	}

	runes := []rune(text)
	lo := 0
	hi := len(runes)
	if maxAvail := maxChars - markerRunes; maxAvail < hi {
		hi = maxAvail
	}
	fitted := marker
	for lo <= hi {
		size := (lo + hi) / 2
		var cand string
		if keepTail {
			headSize := size / 2
			tailSize := size - headSize
			if headSize+tailSize >= len(runes) {
				cand = text
			} else {
				cand = string(runes[:headSize]) + marker + string(runes[len(runes)-tailSize:])
			}
		} else {
			if size >= len(runes) {
				cand = text
			} else {
				cand = string(runes[:size]) + marker
			}
		}
		if utf8.RuneCountInString(cand) <= maxChars && utf8cap.EscapedLen(cand) <= maxBytes {
			fitted = cand
			lo = size + 1
		} else {
			hi = size - 1
		}
	}
	return fitted
}

func TestFitToolTextParity(t *testing.T) {
	largeASCII := strings.Repeat("abcdefghijklmnopqrstuvwxyz0123456789\"\\\n", 3200)  // >120 KB
	largeUTF8 := strings.Repeat("你好世界🚀 café résumé naïve \u2028\t\"quoted\"\n", 3500) // >120 KB
	cases := []struct {
		name     string
		text     string
		maxChars int
		maxBytes int
	}{
		{"empty", "", 10, 10},
		{"zero_budget", "hello", 0, 10},
		{"ascii_fits", "hello world", 20, 20},
		{"ascii_exact", "hello", 5, 5},
		{"ascii_tiny", "abcdefghij", 4, 4},
		{"ascii_small", "abcdefghijklmnopqrstuvwxyz", 12, 12},
		{"ascii_medium", strings.Repeat("0123456789", 20), 80, 80},
		{"ascii_escaped_tight", strings.Repeat("\x01", 30), 100, 50},
		{"ascii_quotes_tight", strings.Repeat(`"a"`, 40), 100, 70},
		{"utf8_cjk_small", "甲乙丙丁戊己庚辛壬癸子丑寅卯辰巳午未申酉戌亥", 10, 20},
		{"utf8_cjk_medium", strings.Repeat("中文測試資料片段🚀", 30), 80, 140},
		{"utf8_exact_avail", strings.Repeat("€", 10), 13, 15},
		{"utf8_single_oversized", "€", 1, 1},
		{"utf8_mixed_bounds", "a" + strings.Repeat("€", 20) + "z", 8, 12},
		{"large_ascii", largeASCII, 256, 256},
		{"large_ascii_8k", largeASCII, 8800, 8800},
		{"large_utf8", largeUTF8, 300, 400},
		{"large_utf8_8k", largeUTF8, 4000, 8800},
	}

	for _, tc := range cases {
		for _, keepTail := range []bool{false, true} {
			for _, inline := range []bool{false, true} {
				got := fitToolText(tc.text, tc.maxChars, tc.maxBytes, keepTail, inline)
				want := fitToolTextRef(tc.text, tc.maxChars, tc.maxBytes, keepTail, inline)
				if got != want {
					t.Fatalf("case=%s keepTail=%v inline=%v mismatch:\ngot  (len=%d, runes=%d, esc=%d): %q\nwant (len=%d, runes=%d, esc=%d): %q",
						tc.name, keepTail, inline,
						len(got), utf8.RuneCountInString(got), utf8cap.EscapedLen(got), got,
						len(want), utf8.RuneCountInString(want), utf8cap.EscapedLen(want), want,
					)
				}
				if tc.maxChars > 0 && tc.maxBytes > 0 {
					if utf8.RuneCountInString(got) > tc.maxChars || utf8cap.EscapedLen(got) > tc.maxBytes {
						t.Fatalf("case=%s keepTail=%v inline=%v exceeded budget: runes=%d/%d esc=%d/%d",
							tc.name, keepTail, inline,
							utf8.RuneCountInString(got), tc.maxChars, utf8cap.EscapedLen(got), tc.maxBytes,
						)
					}
				}
			}
		}
	}
}

func TestExtractGenericFieldKeyParity(t *testing.T) {
	refRE := regexp.MustCompile(`^([^\s:=]{1,128})\s*[:=]`)
	samples := []string{
		"",
		":value",
		"=value",
		"key: value",
		"key=value",
		"  key: value",
		"\"json_key\": true",
		strings.Repeat("a", 128) + ": ok",
		strings.Repeat("a", 129) + ": too_long",
		"中文鍵\t= 123",
		"no separator here",
		"key\v: vertical_tab_not_re2_space",
		"key\u00a0: nbsp_not_re2_space",
	}
	for _, s := range samples {
		gotKey, gotOK := extractGenericFieldKey(s)
		m := refRE.FindStringSubmatch(s)
		wantOK := m != nil
		wantKey := ""
		if wantOK {
			wantKey = m[1]
		}
		if gotOK != wantOK || gotKey != wantKey {
			t.Fatalf("line=%q: got (%q, %v), want (%q, %v)", s, gotKey, gotOK, wantKey, wantOK)
		}
	}
}

func TestFormatGenericPassingOutputDecisionsDiagnosticsAndSummaries(t *testing.T) {
	var lines []string
	lines = append(lines, "job: release-gate-check")
	lines = append(lines, "WARNING: deprecated API used in legacy/auth.go")
	lines = append(lines, "警告: 舊版簽章即將失效")
	lines = append(lines, "do not deploy before schema migration")
	lines = append(lines, "暂缓发布: 等待灰度验证")
	for i := 0; i < 60; i++ {
		lines = append(lines, fmt.Sprintf("progress=%d filler payload padding text to force omission and compaction", i))
	}
	lines = append(lines, "release_gate: false")
	lines = append(lines, "allowed: true")
	lines = append(lines, "12 passed, 2 warnings, done in 1.4s")
	lines = append(lines, "final_status: ok")

	raw := strings.Join(lines, "\n")
	out := formatGenericPassingOutput(raw, 700, 700)
	if utf8cap.EscapedLen(out) > 700 || utf8.RuneCountInString(out) > 700 {
		t.Fatalf("exceeded budget: esc=%d runes=%d\n%s", utf8cap.EscapedLen(out), utf8.RuneCountInString(out), out)
	}
	for _, want := range []string{
		"[output omitted, run_checks outputMode=full if safe]",
		"WARNING: deprecated API used in legacy/auth.go",
		"警告: 舊版簽章即將失效",
		"do not deploy before schema migration",
		"暂缓发布: 等待灰度验证",
		"release_gate: false",
		"allowed: true",
		"12 passed, 2 warnings, done in 1.4s",
		"final_status: ok",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing expected line %q in output:\n%s", want, out)
		}
	}
}

func TestScanLineHintsLosslessParity(t *testing.T) {
	refBool := regexp.MustCompile(`(?i)[:=]\s*(?:true|false)\b`)
	refDiag := regexp.MustCompile(`(?i)\bwarn(?:ing)?\b|\bdeprecated\b|警告|错误`)
	refSummary := regexp.MustCompile(`(?i)\b(?:passed|tests?|specs?|suites?|ok|warnings?|errors?|built in|compiled|done in|finished)\b`)
	refDecision := regexp.MustCompile(`(?i)(?:allowed|approved|authorized|permitted|denied|blocked|forbidden|rollout|release|deploy|publish|gate)["']?\s*[:=]\s*["']?(?:true|false|yes|no|0|1|allow(?:ed)?|deny|denied|blocked|approved|rejected)\b|(?:禁止|不得|不允许|不要|暂停|暂缓|允许|批准)(?:上线|发布|发版|部署)|\bdo not (?:deploy|release|publish|ship)\b`)

	samples := []string{
		`{"id": 123, "name": "worker", "count": 42}`,
		`allowed: true`,
		`"APPROVED" : "yes"`,
		`authorized='1'`,
		`permitted = false`,
		`denied: deny`,
		`blocked: blocked`,
		`blocKed: true`,
		`forbidden=0`,
		`rollout: allowed`,
		`release: rejected`,
		`releaſe: true`,
		`deploy: approved`,
		`publish: no`,
		`publiſh: false`,
		`gate: 1`,
		`禁止上线`,
		`不得发布`,
		`不允许发版`,
		`批准部署`,
		`DO NOT DEPLOY now`,
		`please do not ship this`,
		`WARNING: disk almost full`,
		`warn: low memory`,
		`use of DEPRECATED symbol`,
		`警告: 逾時`,
		`错误: 驗證失敗`,
		`flag: true`,
		`flag = FALSE`,
		`flag: falſe`,
		`flag: trueish`,
		`10 passed`,
		`paſſed 3`,
		`1 test`,
		`2 tests`,
		`teſt 1`,
		`3 specs`,
		`1 suite`,
		`status ok`,
		`status oK`,
		`0 warnings`,
		`0 errors`,
		`Built In 1.2s`,
		`Compiled successfully`,
		`Done In 400ms`,
		`Finished cleanly`,
		`finiſhed`,
		`ſpec ok`,
	}

	for _, s := range samples {
		hints := scanLineHints(s, true)
		if refDecision.MatchString(s) {
			if hints&lineHintDecision == 0 {
				t.Fatalf("decision prefilter false negative on %q", s)
			}
			if !decisionLineRE.MatchString(s) {
				t.Fatalf("decisionLineRE mismatch on %q", s)
			}
		}
		if refDiag.MatchString(s) {
			if hints&lineHintDiagWarn == 0 {
				t.Fatalf("diagWarn prefilter false negative on %q", s)
			}
			if !genericDiagWarnRE.MatchString(s) {
				t.Fatalf("genericDiagWarnRE mismatch on %q", s)
			}
		}
		gotBool := hints&lineExactBoolField != 0 || (hints&lineHintBoolField != 0 && genericBoolFieldRE.MatchString(s))
		wantBool := refBool.MatchString(s)
		if gotBool != wantBool {
			t.Fatalf("boolField parity mismatch on %q: got=%v want=%v (hints=%b)", s, gotBool, wantBool, hints)
		}
		if refSummary.MatchString(s) {
			if hints&lineHintSummary == 0 {
				t.Fatalf("summary prefilter false negative on %q", s)
			}
			if !summaryLineRE.MatchString(s) {
				t.Fatalf("summaryLineRE mismatch on %q", s)
			}
		}
	}
}
