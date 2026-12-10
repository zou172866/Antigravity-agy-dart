package security

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

func TestRegexSafetyAndInterrogateF4Vectors(t *testing.T) {
	unsafeVectors := []struct {
		pattern   string
		caseSens  bool
		multiline bool
	}{
		{`[^a]+A+[^a]+A+!`, true, false},
		{`.+$.+$.+$.+!`, false, true},
		{`\u{6a}+\u{6a}+\u{6a}+\u{6a}+!`, false, true},
		{`\p{L}+\p{L}+!`, false, true},
		{`.*(?<=^x.*)`, true, false},
		{`(\u03c2|\u03c3)+!`, false, false},
		{`(a+)+$`, false, false},
		{`(a|aa)+`, false, false},
		{`(a)\1`, false, false},
		{`a{1,500}`, false, false},
	}
	for _, v := range unsafeVectors {
		re, err := CompileUserRegex(v.pattern, v.caseSens, v.multiline)
		if err == nil || re != nil {
			t.Errorf("CompileUserRegex(%q, cs=%v, ml=%v) unexpectedly succeeded", v.pattern, v.caseSens, v.multiline)
		} else if !strings.Contains(strings.ToLower(err.Error()), "unsafe regex") {
			t.Errorf("CompileUserRegex(%q) error = %v, want 'Unsafe regex'", v.pattern, err)
		}
	}

	reDash, err := CompileUserRegex(`foo\-bar`, false, true)
	if err != nil {
		t.Fatalf("foo\\-bar should compile: %v", err)
	}
	if !reDash.MatchString("foo-bar") {
		t.Fatalf("foo\\-bar failed to match 'foo-bar'")
	}

	reUni, err := CompileUserRegex(`\u{6a}\u006b`, true, false)
	if err != nil {
		t.Fatalf("\\u{6a}\\u006b should compile: %v", err)
	}
	if !reUni.MatchString("jk") {
		t.Fatalf("\\u{6a}\\u006b failed to match 'jk'")
	}

	for _, pat := range []string{`foo(?=\s|$)`, `(?<=^error:\s)\w+`} {
		safe, reason := IsSafeRegex(pat)
		if !safe {
			t.Errorf("IsSafeRegex(%q) = false (%s), want true", pat, reason)
		}
		_, err := CompileUserRegex(pat, false, false)
		if err == nil || !strings.Contains(err.Error(), "lookaround") {
			t.Errorf("CompileUserRegex(%q) err = %v, want explicit lookaround diagnostic", pat, err)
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
		{"log", "-c", "MakeWidget"},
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
		{"cat-file", "-p", "HEAD"},
		{"cat-file", "--allow-unknown-type", "-t", "HEAD"},
		{"rev-list", "-n", "5", "HEAD"},
		{"rev-list", "--count", "--first-parent", "HEAD"},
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

	if _, _, err := ValidateFetchTarget(context.Background(), "file:///etc/passwd", false); err == nil {
		t.Errorf("expected file:// to be blocked")
	}
	if _, _, err := ValidateFetchTarget(context.Background(), "http://[::ffff:127.0.0.1]/", false); err == nil {
		t.Errorf("expected ::ffff:127.0.0.1 to be blocked")
	}

	_, _, err := validateFetchTargetWithLookup(context.Background(), "https://evil.example/", false, func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("10.0.0.5")}, nil
	})
	if err == nil {
		t.Errorf("expected private DNS resolution to be blocked")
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
