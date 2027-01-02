package security

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRedact(t *testing.T) {
	in := strings.Join([]string{
		"anthropic=sk-ant-api03-abcdefghijklmnopqrstuvwxyz1234",
		"openai=sk-proj-abcdefghijklmnopqrstuvwxyz1234",
		"github=ghp_1234567890abcdefghijklmnopqrstuvwxyz",
		"aws=AKIAIOSFODNN7EXAMPLE",
		"Authorization: Bearer abcdefghijklmnopqrstuvwxyz123456",
		"url=https://alice:supersecretpass@example.com/path",
		"placeholder=Authorization: Bearer your_token_here_1234567890",
		"safe_env=API_KEY=process.env.MY_API_KEY_VALUE",
	}, "\n")

	out, hits := Redact(in)
	if hits != 6 {
		t.Fatalf("expected 6 redactions, got %d\nout:\n%s", hits, out)
	}
	for _, want := range []string{
		"[REDACTED:ANTHROPIC_KEY]",
		"[REDACTED:OPENAI_KEY]",
		"[REDACTED:GITHUB_TOKEN]",
		"[REDACTED:AWS_ACCESS_KEY]",
		"[REDACTED:BEARER_TOKEN]",
		"https://alice:[REDACTED:URL_PASS]@example.com/path",
		"your_token_here_1234567890",
		"process.env.MY_API_KEY_VALUE",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in output:\n%s", want, out)
		}
	}
}

func TestRedactANSIEscapes(t *testing.T) {
	ghSecret := "ghp_1234567890abcdef1234567890abcdef1234"
	awsSecret := "AKIAIOSFODNN7EXAMPLE"
	openaiSecret := "sk-proj-abcdefghijklmnopqrstuvwxyz1234"

	cases := []struct {
		name         string
		in           string
		wantHits     int
		wantSubstr   []string
		forbidSubstr []string
		wantExact    string
	}{
		{
			name:         "ansi_wrapped_ghp",
			in:           "\x1b[31m" + ghSecret + "\x1b[0m",
			wantHits:     1,
			wantSubstr:   []string{"\x1b[31m[REDACTED:GITHUB_TOKEN]\x1b[0m"},
			forbidSubstr: []string{"ghp_", "1234567890"},
		},
		{
			name:         "ansi_wrapped_akia",
			in:           "key=\x1b[33m" + awsSecret + "\x1b[0m",
			wantHits:     1,
			wantSubstr:   []string{"key=\x1b[33m[REDACTED:AWS_ACCESS_KEY]\x1b[0m"},
			forbidSubstr: []string{"AKIA", "EXAMPLE"},
		},
		{
			name:         "ansi_wrapped_openai",
			in:           "\x1b[32m" + openaiSecret + "\x1b[0m",
			wantHits:     1,
			wantSubstr:   []string{"\x1b[32m[REDACTED:OPENAI_KEY]\x1b[0m"},
			forbidSubstr: []string{"sk-proj-", "abcdefghijklmnopqrstuvwxyz"},
		},
		{
			name:         "ansi_split_mid_token",
			in:           "ghp_1234\x1b[0m567890abcdef1234567890abcdef1234",
			wantHits:     1,
			wantSubstr:   []string{"[REDACTED:GITHUB_TOKEN]"},
			forbidSubstr: []string{"ghp_", "567890abcdef"},
		},
		{
			name:         "256_color_split_openai",
			in:           "\x1b[38;5;196msk-proj-\x1b[38;5;208mabcdefghijklmnopqrstuvwxyz1234\x1b[0m",
			wantHits:     1,
			wantSubstr:   []string{"\x1b[38;5;196m[REDACTED:OPENAI_KEY]\x1b[0m"},
			forbidSubstr: []string{"sk-proj-", "abcdefghijklmnopqrstuvwxyz1234"},
		},
		{
			name:         "osc_hyperlink_bel_and_st",
			in:           "\x1b]8;;https://example.com\x07\x1b[31m" + ghSecret + "\x1b[0m\x1b]8;;\x07 and \x1b]8;;https://example.com\x1b\\" + awsSecret + "\x1b]8;;\x1b\\",
			wantHits:     2,
			wantSubstr:   []string{"\x1b]8;;https://example.com\x07\x1b[31m[REDACTED:GITHUB_TOKEN]\x1b[0m\x1b]8;;\x07", "[REDACTED:AWS_ACCESS_KEY]\x1b]8;;\x1b\\"},
			forbidSubstr: []string{"ghp_", "AKIA"},
		},
		{
			name:         "two_byte_escape_and_multi_rule",
			in:           "\x1b[36mAPI_KEY=\x1b[31mghp_1234\x1bM567890abcdef1234567890abcdef1234\x1b[0m \x1b[35mAuthorization: Bearer abcdefghij1234567890\x1b[0m",
			wantHits:     2,
			wantSubstr:   []string{"\x1b[36mAPI_KEY=\x1b[31m[REDACTED:GITHUB_TOKEN]\x1b[0m", "\x1b[35mAuthorization: Bearer [REDACTED:BEARER_TOKEN]\x1b[0m"},
			forbidSubstr: []string{"ghp_", "567890abcdef", "abcdefghij1234567890"},
		},
		{
			name:         "ansi_inside_bearer_span",
			in:           "Authorization: Bearer \x1b[35mabcdefghij1234567890\x1b[0m",
			wantHits:     1,
			wantSubstr:   []string{"Authorization: Bearer [REDACTED:BEARER_TOKEN]\x1b[0m"},
			forbidSubstr: []string{"abcdefghij1234567890"},
		},
		{
			name:      "non_secret_colored_text_untouched",
			in:        "\x1b[32mPASS\x1b[0m \x1b[38;5;39mbuild ok\x1b[0m \x1b]8;;https://example.com\x07docs\x1b]8;;\x07",
			wantHits:  0,
			wantExact: "\x1b[32mPASS\x1b[0m \x1b[38;5;39mbuild ok\x1b[0m \x1b]8;;https://example.com\x07docs\x1b]8;;\x07",
		},
		{
			name:      "placeholder_with_ansi_untouched",
			in:        "\x1b[31mAuthorization: Bearer your_token_here_1234567890\x1b[0m",
			wantHits:  0,
			wantExact: "\x1b[31mAuthorization: Bearer your_token_here_1234567890\x1b[0m",
		},
		{
			name:         "csi_colon_256color_and_truecolor",
			in:           "\x1b[38:5:196mghp_1234567890abcdef1234567890abcdef1234\x1b[0m \x1b[38:2::255:0:0mAKIAIOSFODNN7EXAMPLE\x1b[0m",
			wantHits:     2,
			wantSubstr:   []string{"[REDACTED:GITHUB_TOKEN]", "[REDACTED:AWS_ACCESS_KEY]"},
			forbidSubstr: []string{"ghp_", "AKIA"},
		},
		{
			name:         "csi_colon_underline_wrapped_and_split",
			in:           "\x1b[4:3mghp_123456\x1b[4:0m7890abcdef1234567890abcdef1234\x1b[0m",
			wantHits:     1,
			wantSubstr:   []string{"[REDACTED:GITHUB_TOKEN]"},
			forbidSubstr: []string{"ghp_", "7890abcdef"},
		},
		{
			name:         "tput_sgr0_nf_charset_sequence",
			in:           "\x1b(B\x1b[mghp_1234567890abcdef1234567890abcdef1234",
			wantHits:     1,
			wantSubstr:   []string{"[REDACTED:GITHUB_TOKEN]"},
			forbidSubstr: []string{"ghp_"},
		},
		{
			name:         "osc8_hyperlink_url_password_redacted",
			in:           "\x1b]8;;https://bob:hunter2secret@x.example/p\x07link\x1b]8;;\x07",
			wantHits:     1,
			wantSubstr:   []string{"https://bob:[REDACTED:URL_PASS]@x.example/p"},
			forbidSubstr: []string{"hunter2secret"},
		},
		{
			name:         "osc0_window_title_token_redacted",
			in:           "\x1b]0;ghp_1234567890abcdef1234567890abcdef1234\x07",
			wantHits:     1,
			wantSubstr:   []string{"[REDACTED:GITHUB_TOKEN]"},
			forbidSubstr: []string{"ghp_"},
		},
		{
			name:         "bare_esc_before_token_redacted",
			in:           "\x1bghp_1234567890abcdef1234567890abcdef1234",
			wantHits:     1,
			wantSubstr:   []string{"[REDACTED:GITHUB_TOKEN]"},
			forbidSubstr: []string{"ghp_"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, hits := Redact(tc.in)
			if hits != tc.wantHits {
				t.Fatalf("hits = %d, want %d; out=%q", hits, tc.wantHits, out)
			}
			if tc.wantExact != "" && out != tc.wantExact {
				t.Fatalf("out = %q, want exact %q", out, tc.wantExact)
			}
			for _, sub := range tc.wantSubstr {
				if !strings.Contains(out, sub) {
					t.Errorf("expected %q in out %q", sub, out)
				}
			}
			for _, bad := range tc.forbidSubstr {
				if strings.Contains(out, bad) {
					t.Errorf("secret substring %q leaked in out %q", bad, out)
				}
			}
		})
	}
}

func TestPEMStreamFilterChunkSplits(t *testing.T) {
	payload := "before\n-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAsecret\n-----END RSA PRIVATE KEY-----\nafter"

	f := NewPEMStreamFilter()
	var got strings.Builder
	for i := 0; i < len(payload); i++ {
		got.Write(f.Write([]byte{payload[i]}))
	}
	got.Write(f.Flush())

	if f.RedactedCount() != 1 {
		t.Fatalf("expected RedactedCount=1, got %d", f.RedactedCount())
	}
	want := "before\n[REDACTED:PRIVATE_KEY]\nafter"
	if got.String() != want {
		t.Fatalf("got %q, want %q", got.String(), want)
	}

	f2 := NewPEMStreamFilter()
	var got2 strings.Builder
	got2.Write(f2.Write([]byte("head\n-----BEGIN EC PRIVATE KEY-----\nSECRET_BODY")))
	got2.Write(f2.Flush())
	if f2.RedactedCount() != 1 || strings.Contains(got2.String(), "SECRET_BODY") {
		t.Fatalf("unclosed PEM leaked or missed: count=%d out=%q", f2.RedactedCount(), got2.String())
	}
}

func TestDetectSensitiveFileAndNTFS(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{".env", true},
		{".env.production", true},
		{".env.example", false},
		{".env.sample", false},
		{".env.template", false},
		{"prod:api.env", true},
		{`C:\proj\.env:Zone.Identifier`, true},
		{`\\?\C:\proj\.env .`, true},
		{`\\?\C:\proj\id_rsa::$DATA`, true},
		{"/home/user/.ssh/id_ed25519", true},
		{"/home/user/.ssh/id_ed25519.pub", false},
		{"/home/user/.aws/credentials", true},
		{"/home/user/.kube/config", true},
		{"src/main.go", false},
	}
	for _, tc := range cases {
		got := IsSensitivePath(tc.path)
		if got != tc.want {
			t.Errorf("IsSensitivePath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestCompileUserRegexSafetyAndCompatibility(t *testing.T) {
	// Normal search patterns must compile and match cleanly (zero false positives).
	validCases := []struct {
		name      string
		pattern   string
		caseSens  bool
		multiline bool
		match     []string
		noMatch   []string
	}{
		{
			name:    "multi_wildcard_search",
			pattern: `foo.*bar.*baz`,
			match:   []string{"foo 123 bar 456 baz", "FOObarBAZ"},
			noMatch: []string{"foo bar qux"},
		},
		{
			name:    "colon_digits_wildcards",
			pattern: `.*:\d+.*`,
			match:   []string{"file.go:42: syntax error", "http://127.0.0.1:8080/health"},
			noMatch: []string{"no port here"},
		},
		{
			name:     "adjacent_charclass_repeats",
			pattern:  `[^a]+A+`,
			caseSens: true,
			match:    []string{"xyzAAA", "BBBAA"},
			noMatch:  []string{"aaaa", "bbb"},
		},
		{
			name:     "control_escape_upper_A",
			pattern:  `\cA`,
			caseSens: true,
			match:    []string{"\x01"},
			noMatch:  []string{"cA", "CA", "A"},
		},
		{
			name:     "control_escape_case_insensitive",
			pattern:  `\cA`,
			caseSens: false,
			match:    []string{"\x01"},
			noMatch:  []string{"cA", "CA"},
		},
		{
			name:     "escaped_backslash_before_cA_and_digit",
			pattern:  `\\cA|\\1`,
			caseSens: true,
			match:    []string{`\cA`, `\1`},
			noMatch:  []string{"\x01", "1"},
		},
		{
			name:     "control_escape_lower_and_range",
			pattern:  `\ca\cZ[\cA-\cZ]`,
			caseSens: true,
			match:    []string{"\x01\x1a\x09"},
			noMatch:  []string{"caZZ", "aZA"},
		},
		{
			name:      "escaped_dash",
			pattern:   `foo\-bar`,
			multiline: true,
			match:     []string{"foo-bar"},
			noMatch:   []string{"foobar"},
		},
		{
			name:     "unicode_escapes_and_surrogate_pair",
			pattern:  `\u{6a}\u006b\uD83D\uDE00`,
			caseSens: true,
			match:    []string{"jk\U0001f600"},
			noMatch:  []string{"jk"},
		},
		{
			name:    "posix_class_with_lookaround_chars_inside_class",
			pattern: `[[:alpha:](?=)]+`,
			match:   []string{"a(?="},
			noMatch: []string{"123"},
		},
		{
			name:    "literal_quote_block_with_lookaround_tokens",
			pattern: `\Q(?=\E\d+`,
			match:   []string{"(?=123"},
			noMatch: []string{"123"},
		},
		{
			name:    "disjoint_repeated_alternation_and_filter_pattern",
			pattern: `(?i)^docker(?:\.exe|\.cmd|\.bat)?\s+(?:logs|ps)+`,
			match:   []string{"docker.exe logs", "DOCKER ps"},
			noMatch: []string{"podman logs"},
		},
		{
			name:    "max_length_boundary",
			pattern: strings.Repeat("a", MaxCustomRegexLength),
			match:   []string{strings.Repeat("a", MaxCustomRegexLength)},
			noMatch: []string{strings.Repeat("a", MaxCustomRegexLength-1)},
		},
	}

	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			re, err := CompileUserRegex(tc.pattern, tc.caseSens, tc.multiline)
			if err != nil {
				t.Fatalf("CompileUserRegex(%q) unexpectedly failed: %v", tc.pattern, err)
			}
			for _, s := range tc.match {
				if !re.MatchString(s) {
					t.Errorf("CompileUserRegex(%q) failed to match %q", tc.pattern, s)
				}
			}
			for _, s := range tc.noMatch {
				if re.MatchString(s) {
					t.Errorf("CompileUserRegex(%q) unexpectedly matched %q", tc.pattern, s)
				}
			}
		})
	}

	// Pathological quantifiers, length overflow, and huge compiled prog budgets must fail with "Unsafe regex".
	unsafeCases := []struct {
		name      string
		pattern   string
		caseSens  bool
		multiline bool
	}{
		{"empty", "", false, false},
		{"too_long", strings.Repeat("a", MaxCustomRegexLength+1), false, false},
		{"nested_plus", `(a+)+`, false, false},
		{"nested_plus_anchored", `^(a+)+$`, false, false},
		{"nested_class_star", `([a-zA-Z]+)*`, false, false},
		{"ambiguous_alt_repeat", `(a|aa)+`, false, false},
		{"ambiguous_alt_foldcase", `(a|AA)+`, false, false},
		{"ambiguous_alt_3way", `(a|b|aa)+`, false, false},
		{"ambiguous_optional_repeat", `(a?a)+`, false, false},
		{"bounded_over_unbounded", `(.*a){20}`, false, false},
		{"nullable_repeat_quest", `(a?)+`, false, false},
		{"nullable_repeat_empty_branch", `(?:a|)+`, false, false},
		{"excessive_max_bound", `a{1,500}`, false, false},
		{"excessive_min_bound", `a{101}`, false, false},
		{"prog_inst_budget", `(?:foo|bar|baz){100}`, false, false},
		{"excessive_nesting_depth", strings.Repeat("(", 35) + "a" + strings.Repeat(")", 35), false, false},
	}
	for _, tc := range unsafeCases {
		t.Run("unsafe/"+tc.name, func(t *testing.T) {
			re, err := CompileUserRegex(tc.pattern, tc.caseSens, tc.multiline)
			if err == nil || re != nil {
				t.Fatalf("CompileUserRegex(%q) unexpectedly succeeded", tc.pattern)
			}
			if !strings.Contains(err.Error(), "Unsafe regex") {
				t.Errorf("CompileUserRegex(%q) err = %v, want substring 'Unsafe regex'", tc.pattern, err)
			}
		})
	}

	// Unsupported JS lookarounds must return explicit lookaround diagnostics.
	for _, pat := range []string{`foo(?=\s|$)`, `foo(?!bar)`, `(?<=^error:\s)\w+`, `(?<!foo)bar`, `.*(?<=^x.*)`} {
		_, err := CompileUserRegex(pat, false, false)
		if err == nil || !strings.Contains(err.Error(), "lookaround") {
			t.Errorf("CompileUserRegex(%q) err = %v, want explicit lookaround diagnostic", pat, err)
		}
	}

	// Unsupported backreferences must return explicit backreference diagnostics.
	for _, pat := range []string{`(a)\1`, `(a)(b)\2`, `(?P<x>a)\k<x>`} {
		_, err := CompileUserRegex(pat, false, false)
		if err == nil || !strings.Contains(err.Error(), "backreference") {
			t.Errorf("CompileUserRegex(%q) err = %v, want explicit backreference diagnostic", pat, err)
		}
	}

	// Malformed control and unicode escapes must fail cleanly (never silently degrade to literals).
	for _, pat := range []string{`\c`, `\c1`, `\c!`, `\u`, `\u{}`, `\u{110000}`, `\u{+6a}`, `\u{6_a}`, `\uZZZZ`} {
		if _, err := CompileUserRegex(pat, true, false); err == nil {
			t.Errorf("CompileUserRegex(%q) unexpectedly succeeded", pat)
		}
	}
}

func TestShellSafeAndUnwrap(t *testing.T) {
	if !ShellSafe("git diff HEAD^1..HEAD", ShellAuto) {
		t.Errorf("expected git diff HEAD^1..HEAD to be safe")
	}
	for _, bad := range []string{
		"ls | grep foo",
		"echo hi > out.txt",
		"echo $(whoami)",
		"echo `id`",
		"echo %PATH%",
		"echo !VAR!",
		"ls; rm -rf /",
		"echo hello # comment",
		"cat foo^bar",
	} {
		if ShellSafe(bad, ShellAuto) {
			t.Errorf("ShellSafe(%q) = true, want false", bad)
		}
	}

	cdDir, inner, stderrRedir, ok := UnwrapSafeCompoundCommand(`cd /d "C:\My Repo" && git status 2>&1`)
	if !ok || cdDir != `C:\My Repo` || inner != "git status" || !stderrRedir {
		t.Fatalf("unexpected unwrap: ok=%v cd=%q inner=%q redir=%v", ok, cdDir, inner, stderrRedir)
	}

	for _, badCompound := range []string{
		"cd - && git status",
		"cd ~other && git status",
		`cd /dC:\foo && git status`,
		"cd /tmp && git status | cat",
	} {
		if _, _, _, ok := UnwrapSafeCompoundCommand(badCompound); ok {
			t.Errorf("UnwrapSafeCompoundCommand(%q) unexpectedly succeeded", badCompound)
		}
	}
}

func TestValidateReadOnlyGitArgs(t *testing.T) {
	got, err := ValidateReadOnlyGitArgs([]string{"git", "status", "--short"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	joined := strings.Join(got, " ")
	if !strings.Contains(joined, "core.fsmonitor=false") || !strings.Contains(joined, "--no-pager status --no-verbose --short") {
		t.Fatalf("unexpected sanitized git args: %v", got)
	}

	remoteArgs, err := ValidateReadOnlyGitArgs([]string{"remote", "show", "origin"})
	if err != nil {
		t.Fatalf("remote show failed: %v", err)
	}
	if !strings.Contains(strings.Join(remoteArgs, " "), "remote show -n origin") {
		t.Fatalf("expected -n injected into remote show: %v", remoteArgs)
	}

	for _, bad := range [][]string{
		{"push", "origin", "main"},
		{"-c", "core.pager=sh", "status"},
		{"status", "--git-dir=/tmp"},
		{"branch", "-D", "feat"},
		{"tag", "-f", "v1"},
		{"remote", "add", "x", "https://example.com"},
		{"status", "-v"},
		{"blame", "-S", "rev", "file"},
		{"grep", "-O", "cat", "foo"},
		{"grep", "--open-files-in-pager=sh", "foo"},
		{"grep", "--ext-diff", "foo"},
		{"grep", "--textconv", "foo"},
		{"grep", "--no-index", "foo", "/etc/passwd"},
		{"grep", "-m0xf", "foo"},
		{"grep", "-m", "-0xf", "foo"},
		{"grep", "--unknown-flag", "foo"},
		{"cat-file", "--textconv", "HEAD:a"},
		{"cat-file", "-textconv", "HEAD:a"},
		{"cat-file", "--batch"},
		{"rev-list", "--stdin"},
		{"rev-list", "--filter=blob:none", "HEAD"},
		{"rev-list", "--unknown-flag", "HEAD"},
		{"log", "-p", "--decorate-refs", "--", "--output=../victim.txt", "HEAD"},
		{"show", "--decorate-refs", "--", "--output=PWN2"},
		{"blame", "--since", "--", "--ignore-revs-file=/etc/passwd", "file"},
		{"blame", "--encoding", "--", "-S", "rev", "file"},
		{"status", "--column", "--", "-v"},
		{"grep", "--config=core.pager=sh", "foo"},
		{"grep", "-c=core.pager=sh", "foo"},
		{"grep", "-f", "/etc/passwd", "--", "go.mod"},
		{"grep", "-f/etc/passwd", "--", "go.mod"},
		{"grep", "-if", "/etc/passwd", "--", "go.mod"},
		{"grep", "-if/etc/passwd", "--", "go.mod"},
		{"grep", "--file", "/etc/passwd", "--", "go.mod"},
		{"grep", "--file=/etc/passwd", "--", "go.mod"},
		{"diff", "-O", "/etc/hostname", "--stat", "HEAD~1..HEAD"},
		{"diff", "-O/etc/hostname", "--stat", "HEAD~1..HEAD"},
		{"diff", "-pO/etc/hostname", "--stat", "HEAD~1..HEAD"},
		{"diff", "--orderfile", "/etc/hostname", "--stat", "HEAD~1..HEAD"},
		{"diff", "--orderfile=/etc/hostname", "--stat", "HEAD~1..HEAD"},
		{"diff", "--sort", "--orderfile=.env", "HEAD~1"},
		{"diff", "--format", "--orderfile=.env", "HEAD~1"},
		{"diff", "--sort", "-O.env"},
		{"log", "--format", "--orderfile=.env"},
		{"log", "-p", "-O/etc/hostname", "-n", "1"},
		{"show", "--orderfile=/etc/hostname", "HEAD"},
		{"shortlog", "-O/etc/hostname", "-sn"},
		{"log", "-p", "--decorate-refs", "--", "--orderfile=/etc/hostname", "HEAD"},
		{"log", "-c", "MakeWidget"},
		{"ls-files", "--others", "--ignored", "-X", "/tmp/secret_pat.txt"},
		{"ls-files", "-X/tmp/secret_pat.txt"},
		{"ls-files", "-oX", "/tmp/secret_pat.txt"},
		{"ls-files", "--others", "--exclude-from=/tmp/secret_pat.txt"},
		{"ls-files", "--others", "--exclude-from", "/tmp/secret_pat.txt"},
		{"ls-files", "--exclude-f=/tmp/secret_pat.txt"},
		{"ls-files", "--others", "--ignored", "--exclude-per-directory", "/tmp/secret_pat.txt"},
		{"ls-files", "--others", "--ignored", "--exclude-per-directory=/tmp/secret_pat.txt"},
		{"ls-files", "--others", "--ignored", "--exclude-p=/tmp/secret_pat.txt"},
		{"ls-files", "--others", "--ignored", "--exclude-p", "/tmp/secret_pat.txt"},
	} {
		if _, err := ValidateReadOnlyGitArgs(bad); err == nil {
			t.Errorf("ValidateReadOnlyGitArgs(%v) unexpectedly succeeded", bad)
		}
	}

	for _, good := range [][]string{
		{"grep", "-c", "MakeWidget"},
		{"grep", "-c", "foo"},
		{"grep", "-cn", "foo"},
		{"grep", "-ci", "foo"},
		{"grep", "-cl", "foo"},
		{"grep", "-A3", "foo"},
		{"grep", "-m", "5", "foo"},
		{"grep", "--count", "foo"},
		{"grep", "--context=2", "foo"},
		{"diff", "--stat", "--no-color"},
		{"diff", "-SOPEN", "--stat"},
		{"log", "--relative", "--full-diff", "-n", "50", "--name-only", "--format=%x1e", "--", "go.mod"},
		{"log", "--format=%H", "-n", "1"},
		{"log", "--format=oneline", "-n", "1"},
		{"show", "--stat", "HEAD"},
		{"shortlog", "-sn"},
		{"cat-file", "-p", "HEAD"},
		{"cat-file", "--allow-unknown-type", "-t", "HEAD"},
		{"rev-list", "-n", "5", "HEAD"},
		{"rev-list", "--count", "--first-parent", "HEAD"},
		{"ls-files", "--others", "--exclude-standard"},
		{"ls-files", "--others", "--no-exclude-per-directory"},
		{"ls-files", "-o", "-x", "*.X"},
		{"ls-files", "--", "-X"},
	} {
		if _, err := ValidateReadOnlyGitArgs(good); err != nil {
			t.Errorf("ValidateReadOnlyGitArgs(%v) failed: %v", good, err)
		}
	}

	toks, err := TokenizeGitArgs(`log -n 5 --format="%h %s"`)
	if err != nil || len(toks) != 4 || toks[3] != "--format=%h %s" {
		t.Fatalf("TokenizeGitArgs unexpected: %+v err=%v", toks, err)
	}
	winToks, err := TokenizeGitArgs(`log --oneline -- lib\widget.go`)
	if err != nil || len(winToks) != 4 || winToks[3] != `lib\widget.go` {
		t.Fatalf("TokenizeGitArgs Windows path unexpected: %+v err=%v", winToks, err)
	}
	quotedToks, err := TokenizeGitArgs(`grep "hello world" C:\repo\lib\widget.go`)
	if err != nil || len(quotedToks) != 3 || quotedToks[1] != "hello world" || quotedToks[2] != `C:\repo\lib\widget.go` {
		t.Fatalf("TokenizeGitArgs quoted pattern + Windows path unexpected: %+v err=%v", quotedToks, err)
	}
	escapedToks, err := TokenizeGitArgs(`grep "say \"hi\" \\x" 'a\b'`)
	if err != nil || len(escapedToks) != 3 || escapedToks[1] != `say "hi" \x` || escapedToks[2] != `a\b` {
		t.Fatalf("TokenizeGitArgs quote escaping unexpected: %+v err=%v", escapedToks, err)
	}
	if _, err := TokenizeGitArgs(`grep "unterminated`); err == nil {
		t.Fatal("expected unterminated quote error")
	}
}

func TestSSRFIPsAndFetch(t *testing.T) {
	privateIPs := []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.1",
		"100.64.0.1",
		"169.254.169.254",
		"::1",
		"fc00::1",
		"fe80::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"::ffff:10.0.0.1",
		"64:ff9b::127.0.0.1",
		"2002:7f00:0001::",
		"2001::1",
	}
	for _, s := range privateIPs {
		ip := net.ParseIP(s)
		if !IsPrivateOrReservedIP(ip) {
			t.Errorf("IsPrivateOrReservedIP(%q) = false, want true", s)
		}
	}

	publicIPs := []string{"93.184.216.34", "::ffff:93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"}
	for _, s := range publicIPs {
		ip := net.ParseIP(s)
		if IsPrivateOrReservedIP(ip) {
			t.Errorf("IsPrivateOrReservedIP(%q) = true, want false", s)
		}
	}

	if _, _, err := validateFetchTargetWithLookup(context.Background(), "file:///etc/passwd", false, nil); err == nil {
		t.Errorf("expected file:// to be blocked")
	}
	if _, _, err := validateFetchTargetWithLookup(context.Background(), "http://[::ffff:127.0.0.1]/", false, nil); err == nil {
		t.Errorf("expected ::ffff:127.0.0.1 to be blocked")
	}

	_, _, err := validateFetchTargetWithLookup(context.Background(), "https://evil.example/", false, func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("10.0.0.5")}, nil
	})
	if err == nil {
		t.Errorf("expected private DNS resolution to be blocked")
	}

	fakeLookup := func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("198.18.0.14")}, nil
	}
	if _, _, err := validateFetchTargetWithLookup(t.Context(), "https://example.org/", false, fakeLookup); err == nil {
		t.Error("web fetch accepted a reserved Fake-IP address")
	}
	ctxCanceled, cancel := context.WithCancel(t.Context())
	cancel()
	policy := NetPolicy{LookupFunc: fakeLookup}
	if _, err := Dial(policy)(ctxCanceled, "tcp", "example.org:443"); err == nil || !strings.Contains(err.Error(), "blocked SSRF DNS") {
		t.Errorf("default dialer should block Fake-IP, got %v", err)
	}
	policy.AllowFakeIP = true
	dial := Dial(policy)
	if _, err := dial(ctxCanceled, "tcp", "raw.githubusercontent.com:443"); !errors.Is(err, context.Canceled) {
		t.Errorf("update dial should reach canceled connection, got %v", err)
	}
	if _, err := dial(ctxCanceled, "tcp", "198.18.0.14:443"); err == nil || !strings.Contains(err.Error(), "blocked SSRF target IP") {
		t.Errorf("Fake-IP exception must be DNS-only, got %v", err)
	}

	fakeIPv6Lookup := func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("2001:2::44")}, nil
	}
	if _, _, err := validateFetchTargetWithLookup(t.Context(), "https://example.org/", false, fakeIPv6Lookup); err == nil {
		t.Error("web fetch accepted a reserved IPv6 Fake-IP address")
	}
	v6Policy := NetPolicy{LookupFunc: fakeIPv6Lookup}
	if _, err := Dial(v6Policy)(ctxCanceled, "tcp", "example.org:443"); err == nil || !strings.Contains(err.Error(), "blocked SSRF DNS") {
		t.Errorf("default dialer should block IPv6 Fake-IP, got %v", err)
	}
	v6Policy.AllowFakeIP = true
	v6Dial := Dial(v6Policy)
	if _, err := v6Dial(ctxCanceled, "tcp", "raw.githubusercontent.com:443"); !errors.Is(err, context.Canceled) {
		t.Errorf("AllowFakeIP should allow DNS-resolved IPv6 Fake-IP 2001:2::44, got %v", err)
	}
	if _, err := v6Dial(ctxCanceled, "tcp", "[2001:2::44]:443"); err == nil || !strings.Contains(err.Error(), "blocked SSRF target IP") {
		t.Errorf("IPv6 Fake-IP exception must be DNS-only, got %v", err)
	}
	ulaPolicy := NetPolicy{
		AllowFakeIP: true,
		LookupFunc: func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("fc00::1")}, nil
		},
	}
	if _, err := Dial(ulaPolicy)(ctxCanceled, "tcp", "example.org:443"); err == nil || !strings.Contains(err.Error(), "blocked SSRF DNS") {
		t.Errorf("AllowFakeIP must still block IPv6 ULA fc00::1, got %v", err)
	}

	hops := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redir":
			hops++
			http.Redirect(w, r, fmt.Sprintf("/hop%d", hops), http.StatusFound)
		case "/hop1":
			w.Write([]byte("hello world"))
		case "/big":
			w.Write([]byte(strings.Repeat("a", 1024)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	txt, err := FetchText(context.Background(), srv.URL+"/redir", FetchLimits{AllowPrivate: true})
	if err != nil || txt != "hello world" {
		t.Fatalf("FetchText(/redir) = %q, %v", txt, err)
	}

	if _, err := FetchText(context.Background(), srv.URL+"/big", FetchLimits{AllowPrivate: true, MaxBodyBytes: 100}); err == nil {
		t.Errorf("expected MaxBodyBytes error")
	}
}

func TestRedactPrefilterLosslessCoverage(t *testing.T) {
	samples := []string{
		"API_KEY=AbCdEfGhIjKlMnOpQrSt",
		"apikey: AbCdEfGhIjKlMnOpQrSt",
		"MY-PRIVATE-KEY = AbCdEfGhIjKlMnOpQrSt",
		"refreshToken=AbCdEfGhIjKlMnOpQrSt",
		"jwt-secret: AbCdEfGhIjKlMnOpQrSt",
		"postgresql_passwd=AbCdEfGhIjKlMnOpQrSt",
		"mongodb_pass=AbCdEfGhIjKlMnOpQrSt",
		"ghp_" + strings.Repeat("a", 36),
		"gho_" + strings.Repeat("b", 36),
		"ghu_" + strings.Repeat("c", 36),
		"ghs_" + strings.Repeat("d", 36),
		"ghr_" + strings.Repeat("e", 36),
		"github_pat_" + strings.Repeat("f", 36),
	}
	for _, s := range samples {
		out, hits := Redact(s)
		if hits == 0 || !strings.Contains(out, "[REDACTED:") {
			t.Errorf("Redact(%q) missed secret: out=%q hits=%d", s, out, hits)
		}
	}

	if hasEnvSecretHint("cacheKey := mapKey + tokenLen") {
		t.Errorf("normal Go identifiers without secret stems should not trigger ENV_SECRET regex")
	}
}

func TestRedactPEMBoundedFooterAndOverlappingDelimiters(t *testing.T) {
	begin := "-----BEGIN PRIVATE KEY-----"
	block := begin + "\nSYNTHETICBODY\n-----END PRIVATE KEY-----"
	mask := "[REDACTED:PRIVATE_KEY]"

	// Bare header before ordinary log text must keep intervening text intact and only redact the real block.
	prefix := begin + "\nordinary log.\n"
	out, hits := Redact(prefix + block + "\ntail")
	if hits != 1 || out != prefix+mask+"\ntail" {
		t.Fatalf("intervening text mismatch: hits=%d out=%q", hits, out)
	}

	// Adjacent blocks sharing delimiter hyphens (0..5 char overlap).
	for overlap := 0; overlap <= 5; overlap++ {
		in := block + block[overlap:] + "\ntail"
		got, gHits := Redact(in)
		want := mask + mask + "\ntail"
		if gHits != 2 || got != want {
			t.Fatalf("overlap=%d: got=(%q, %d), want=(%q, 2)", overlap, got, gHits, want)
		}
	}

	// Truncated multi-line, trailing log, ellipsis, JSON-escaped, and >16KB PEM blocks.
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "truncated_multiline",
			in:   "before-line\n-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA1234567890abcdef\nMIIEowIBAAKCAQEA9876543210fedcba",
			want: "before-line\n[REDACTED:PRIVATE_KEY]",
		},
		{
			name: "truncated_with_log_after",
			in:   "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAE\n2026-12-09 [INFO] normal trailing log",
			want: "[REDACTED:PRIVATE_KEY]\n2026-12-09 [INFO] normal trailing log",
		},
		{
			name: "truncated_ellipsis",
			in:   "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBK... [truncated]",
			want: "[REDACTED:PRIVATE_KEY]... [truncated]",
		},
		{
			name: "truncated_json_escaped",
			in:   `{"key":"-----BEGIN EC PRIVATE KEY-----\nMHcCAQEEIPsecretBase64BodyHere"}`,
			want: `{"key":"[REDACTED:PRIVATE_KEY]"}`,
		},
		{
			name: "large_complete_pem",
			in:   "prefix\n-----BEGIN RSA PRIVATE KEY-----\n" + strings.Repeat(strings.Repeat("A", 64)+"\n", 380) + "-----END RSA PRIVATE KEY-----\nsuffix",
			want: "prefix\n[REDACTED:PRIVATE_KEY]\nsuffix",
		},
		{
			name: "large_truncated_pem",
			in:   "prefix\n-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("B", 22000),
			want: "prefix\n[REDACTED:PRIVATE_KEY]",
		},
		{
			name: "code_literal_untouched",
			in:   `if (line.includes("-----BEGIN PRIVATE KEY-----")) return true;`,
			want: `if (line.includes("-----BEGIN PRIVATE KEY-----")) return true;`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := Redact(tc.in)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	// Adversarial repeated bare BEGIN markers stay linear-time.
	adv := strings.Repeat("-----BEGIN PRIVATE KEY-----\n", 3000)
	start := time.Now()
	gotAdv, advHits := Redact(adv)
	elapsed := time.Since(start)
	if advHits != 0 || gotAdv != adv {
		t.Fatalf("adversarial bare headers should stay untouched, hits=%d", advHits)
	}
	maxPEMElapsed := 500 * time.Millisecond
	if raceDetectorEnabled {
		maxPEMElapsed = 5 * time.Second
	}
	if elapsed > maxPEMElapsed {
		t.Fatalf("adversarial PEM scan took %v (expected linear time <= %v)", elapsed, maxPEMElapsed)
	}
}

func TestRedactRedteamBypassesAndLinearTime(t *testing.T) {
	cases := []struct {
		name         string
		in           string
		wantHits     int
		wantSubstr   []string
		forbidSubstr []string
	}{
		{
			name:         "colon_env",
			in:           ".env:SECRET_API_KEY=real_secret_token_abcdefghijk\nfoo:API_KEY=real_secret_token_1234567890",
			wantHits:     2,
			wantSubstr:   []string{".env:SECRET_API_KEY=[REDACTED:SECRET]", "foo:API_KEY=[REDACTED:SECRET]"},
			forbidSubstr: []string{"real_secret_token_abcdefghijk", "real_secret_token_1234567890"},
		},
		{
			name:         "paren_pw",
			in:           "DB_PASSWORD=MyStrong(Pass)2026!",
			wantHits:     1,
			wantSubstr:   []string{"DB_PASSWORD=[REDACTED:SECRET]"},
			forbidSubstr: []string{"MyStrong(Pass)2026!"},
		},
		{
			name:         "paren_code_calls_untouched",
			in:           "API_KEY=os.Getenv(MY_SECRET_KEY_NAME)\nAPI_TOKEN=getSecret()\nDB_PASSWORD=vault.readSecret(db_pass_key)",
			wantHits:     0,
			wantSubstr:   []string{"os.Getenv(MY_SECRET_KEY_NAME)", "getSecret()", "vault.readSecret(db_pass_key)"},
			forbidSubstr: []string{"[REDACTED:"},
		},
		{
			name:         "under_ant",
			in:           "key_sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456\nprefix_ghp_1234567890abcdefghijklmnopqrstuvwxyz",
			wantHits:     2,
			wantSubstr:   []string{"key_[REDACTED:ANTHROPIC_KEY]", "prefix_[REDACTED:GITHUB_TOKEN]"},
			forbidSubstr: []string{"sk-ant-", "ghp_"},
		},
		{
			name:         "short_jwt",
			in:           "token=eyJhbGciOiJIUzI1NiJ9.eyJhIjoxfQ.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c",
			wantHits:     1,
			wantSubstr:   []string{"token=[REDACTED:JWT]"},
			forbidSubstr: []string{"eyJhbGciOiJIUzI1NiJ9"},
		},
		{
			name:         "hyphen_pem",
			in:           "-----BEGIN PKCS8-ENCRYPTED PRIVATE KEY-----\nMIIEowIBAAKCAQEAsecretBody123456\n-----END PKCS8-ENCRYPTED PRIVATE KEY-----",
			wantHits:     1,
			wantSubstr:   []string{"[REDACTED:PRIVATE_KEY]"},
			forbidSubstr: []string{"MIIEowIBAAKCAQEAsecretBody123456"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, hits := Redact(tc.in)
			if hits != tc.wantHits {
				t.Fatalf("hits = %d, want %d; out=%q", hits, tc.wantHits, out)
			}
			for _, want := range tc.wantSubstr {
				if !strings.Contains(out, want) {
					t.Errorf("expected %q in out %q", want, out)
				}
			}
			for _, bad := range tc.forbidSubstr {
				if strings.Contains(out, bad) {
					t.Errorf("secret substring %q leaked in out %q", bad, out)
				}
			}
		})
	}

	// Verify PEMStreamFilter also handles hyphenated PEM headers across chunk splits.
	pemPayload := "before\n-----BEGIN PKCS8-ENCRYPTED PRIVATE KEY-----\nMIIEowIBAAKCAQEAsecret\n-----END PKCS8-ENCRYPTED PRIVATE KEY-----\nafter"
	pf := NewPEMStreamFilter()
	var gotPEM strings.Builder
	for i := 0; i < len(pemPayload); i++ {
		gotPEM.Write(pf.Write([]byte{pemPayload[i]}))
	}
	gotPEM.Write(pf.Flush())
	if pf.RedactedCount() != 1 || gotPEM.String() != "before\n[REDACTED:PRIVATE_KEY]\nafter" {
		t.Fatalf("PEMStreamFilter hyphenated PEM mismatch: count=%d out=%q", pf.RedactedCount(), gotPEM.String())
	}

	// Linear-time ReDoS guard on large adversarial inputs (scaling ratio + generous sanity cap).
	buildAdvInput := func(n int) string {
		return strings.Repeat("DB_PASSWORD=os.Getenv(SOME_KEY_NAME) ", n) +
			strings.Repeat("key_sk-ant-short ", n) +
			strings.Repeat("eyJhbGciOiJIUzI1NiJ9.eyJhIjoxfQ.short ", n) +
			strings.Repeat("-----BEGIN PKCS8-ENCRYPTED PRIVATE KEY-----\n", n)
	}
	smallAdv := buildAdvInput(250)
	largeAdv := buildAdvInput(1000)
	_, _ = Redact(buildAdvInput(50))
	var minSmall, minLarge time.Duration
	for i := 0; i < 5; i++ {
		t0 := time.Now()
		_, _ = Redact(smallAdv)
		ds := time.Since(t0)
		if i == 0 || ds < minSmall {
			minSmall = ds
		}
		t1 := time.Now()
		_, _ = Redact(largeAdv)
		dl := time.Since(t1)
		if i == 0 || dl < minLarge {
			minLarge = dl
		}
	}
	baseline := minSmall
	if baseline < 5*time.Millisecond {
		baseline = 5 * time.Millisecond
	}
	const maxScaleRatio = 10.0 // 4x input scales ~4x if linear vs ~16x if quadratic.
	if ratio := float64(minLarge) / float64(baseline); ratio > maxScaleRatio {
		t.Fatalf("adversarial redaction scaled superlinearly: 4N=%v vs N=%v (ratio=%.2f > %.1f)", minLarge, minSmall, ratio, maxScaleRatio)
	}
	maxRedteamElapsed := 5 * time.Second
	if raceDetectorEnabled {
		maxRedteamElapsed = 20 * time.Second
	}
	if minLarge > maxRedteamElapsed {
		t.Fatalf("adversarial redaction took %v (sanity cap <= %v)", minLarge, maxRedteamElapsed)
	}
}
