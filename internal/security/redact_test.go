package security

import (
	"strings"
	"testing"
)

func TestScanSecretHintsCoversEveryRuleAndPEM(t *testing.T) {
	hintByKind := map[string]uint32{
		"ANTHROPIC_KEY":   hintAnthropicKey,
		"OPENAI_KEY":      hintOpenAIKey,
		"STRIPE_KEY":      hintStripeKey,
		"GITHUB_TOKEN":    hintGitHubToken,
		"GOOGLE_API_KEY":  hintGoogleAPIKey,
		"AWS_ACCESS_KEY":  hintAWSAccessKey,
		"SLACK_TOKEN":     hintSlackToken,
		"HF_TOKEN":        hintHFToken,
		"NPM_TOKEN":       hintNPMToken,
		"PYPI_TOKEN":      hintPyPIToken,
		"BEARER_TOKEN":    hintBearerToken,
		"JWT":             hintJWT,
		"DB_URL_PASSWORD": hintDBURLPassword,
		"URL_PASSWORD":    hintURLPassword,
		"ENV_SECRET":      hintEnvSecret,
	}

	if len(hintByKind) != len(secretRules) {
		t.Fatalf("hint map count %d != secretRules count %d", len(hintByKind), len(secretRules))
	}

	seenBits := map[uint32]string{hintPEM: "PEM"}
	for _, rule := range secretRules {
		want, ok := hintByKind[rule.kind]
		if !ok {
			t.Fatalf("unmapped secretRule kind %q", rule.kind)
		}
		if rule.hint != want {
			t.Fatalf("rule %q hint=%#x want %#x", rule.kind, rule.hint, want)
		}
		if prev, dup := seenBits[rule.hint]; dup {
			t.Fatalf("duplicate hint bit %#x for %q and %q", rule.hint, prev, rule.kind)
		}
		seenBits[rule.hint] = rule.kind
	}

	cases := []struct {
		name      string
		input     string
		wantBit   uint32
		wantHit   bool
		wantToken string
	}{
		{
			name:      "PEM",
			input:     "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA1234567890\n-----END RSA PRIVATE KEY-----",
			wantBit:   hintPEM,
			wantHit:   true,
			wantToken: "[REDACTED:PRIVATE_KEY]",
		},
		{
			name:      "ANTHROPIC_KEY",
			input:     "sk-ant-api03-abcdefghijklmnopqrstuvwx",
			wantBit:   hintAnthropicKey | hintOpenAIKey,
			wantHit:   true,
			wantToken: "[REDACTED:ANTHROPIC_KEY]",
		},
		{
			name:      "OPENAI_KEY",
			input:     "sk-proj-abcdefghijklmnopqrstuvwxyz1234",
			wantBit:   hintOpenAIKey,
			wantHit:   true,
			wantToken: "[REDACTED:OPENAI_KEY]",
		},
		{
			name:      "STRIPE_KEY",
			input:     "sk_live_0123456789abcdef1234",
			wantBit:   hintStripeKey,
			wantHit:   true,
			wantToken: "[REDACTED:STRIPE_KEY]",
		},
		{
			name:      "GITHUB_TOKEN_ghp",
			input:     "ghp_0123456789abcdefghijklmnopqrstuvwxyz",
			wantBit:   hintGitHubToken,
			wantHit:   true,
			wantToken: "[REDACTED:GITHUB_TOKEN]",
		},
		{
			name:      "GITHUB_TOKEN_gho",
			input:     "gho_0123456789abcdefghijklmnopqrstuvwxyz",
			wantBit:   hintGitHubToken,
			wantHit:   true,
			wantToken: "[REDACTED:GITHUB_TOKEN]",
		},
		{
			name:      "GITHUB_TOKEN_ghu",
			input:     "ghu_0123456789abcdefghijklmnopqrstuvwxyz",
			wantBit:   hintGitHubToken,
			wantHit:   true,
			wantToken: "[REDACTED:GITHUB_TOKEN]",
		},
		{
			name:      "GITHUB_TOKEN_ghs",
			input:     "ghs_0123456789abcdefghijklmnopqrstuvwxyz",
			wantBit:   hintGitHubToken,
			wantHit:   true,
			wantToken: "[REDACTED:GITHUB_TOKEN]",
		},
		{
			name:      "GITHUB_TOKEN_ghr",
			input:     "ghr_0123456789abcdefghijklmnopqrstuvwxyz",
			wantBit:   hintGitHubToken,
			wantHit:   true,
			wantToken: "[REDACTED:GITHUB_TOKEN]",
		},
		{
			name:      "GITHUB_TOKEN_pat",
			input:     "github_pat_0123456789abcdefghijklmnopqrstuvwxyz",
			wantBit:   hintGitHubToken,
			wantHit:   true,
			wantToken: "[REDACTED:GITHUB_TOKEN]",
		},
		{
			name:      "GOOGLE_API_KEY",
			input:     "AIzaSy0123456789abcdefghijklmnopqrstuvwxyz",
			wantBit:   hintGoogleAPIKey,
			wantHit:   true,
			wantToken: "[REDACTED:GOOGLE_API_KEY]",
		},
		{
			name:      "AWS_ACCESS_KEY_AKIA",
			input:     "AKIA0123456789ABCDEF",
			wantBit:   hintAWSAccessKey,
			wantHit:   true,
			wantToken: "[REDACTED:AWS_ACCESS_KEY]",
		},
		{
			name:      "AWS_ACCESS_KEY_ASIA",
			input:     "ASIA0123456789ABCDEF",
			wantBit:   hintAWSAccessKey,
			wantHit:   true,
			wantToken: "[REDACTED:AWS_ACCESS_KEY]",
		},
		{
			name:      "SLACK_TOKEN",
			input:     "xoxb-1234567890-abcdefghij",
			wantBit:   hintSlackToken,
			wantHit:   true,
			wantToken: "[REDACTED:SLACK_TOKEN]",
		},
		{
			name:      "HF_TOKEN",
			input:     "hf_0123456789abcdefghijklmnop",
			wantBit:   hintHFToken,
			wantHit:   true,
			wantToken: "[REDACTED:HF_TOKEN]",
		},
		{
			name:      "NPM_TOKEN",
			input:     "npm_0123456789abcdefghijklmnopqrstuvwxyz",
			wantBit:   hintNPMToken,
			wantHit:   true,
			wantToken: "[REDACTED:NPM_TOKEN]",
		},
		{
			name:      "PYPI_TOKEN",
			input:     "pypi-0123456789abcdefghijklmnopqrstuvwxyz",
			wantBit:   hintPyPIToken,
			wantHit:   true,
			wantToken: "[REDACTED:PYPI_TOKEN]",
		},
		{
			name:      "BEARER_TOKEN_mixed_case",
			input:     "Authorization: BeArEr abcdefghijklmnopqrstuvwxyz1234",
			wantBit:   hintBearerToken,
			wantHit:   true,
			wantToken: "[REDACTED:BEARER_TOKEN]",
		},
		{
			name:      "JWT",
			input:     "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcdefghijklmnopqrstuvwxyz",
			wantBit:   hintJWT,
			wantHit:   true,
			wantToken: "[REDACTED:JWT]",
		},
		{
			name:      "DB_URL_PASSWORD",
			input:     "postgres://user:supersecretpass@db.example.com:5432/app",
			wantBit:   hintDBURLPassword,
			wantHit:   true,
			wantToken: "[REDACTED:DB_PASS]",
		},
		{
			name:      "URL_PASSWORD",
			input:     "https://user:supersecretpass@example.com/resource",
			wantBit:   hintURLPassword,
			wantHit:   true,
			wantToken: "[REDACTED:URL_PASS]",
		},
		{
			name:      "ENV_SECRET_key",
			input:     "API_KEY=supersecretvalue12345",
			wantBit:   hintEnvSecret,
			wantHit:   true,
			wantToken: "[REDACTED:SECRET]",
		},
		{
			name:      "ENV_SECRET_token",
			input:     "Access-Token: supersecretvalue12345",
			wantBit:   hintEnvSecret,
			wantHit:   true,
			wantToken: "[REDACTED:SECRET]",
		},
		{
			name:      "ENV_SECRET_secret",
			input:     "webhook_SECRET=supersecretvalue12345",
			wantBit:   hintEnvSecret,
			wantHit:   true,
			wantToken: "[REDACTED:SECRET]",
		},
		{
			name:      "ENV_SECRET_pass",
			input:     "RedisPass=supersecretvalue12345",
			wantBit:   hintEnvSecret,
			wantHit:   true,
			wantToken: "[REDACTED:SECRET]",
		},
		{
			name:      "ANSI_wrapped_and_OSC_embedded",
			input:     "\x1b[31mghp_0123456789abcdefghijklmnopqrstuvwxyz\x1b[0m \x1b]8;;https://u:pw12345@example.com\x07link\x1b]8;;\x07",
			wantBit:   hintGitHubToken | hintURLPassword,
			wantHit:   true,
			wantToken: "[REDACTED:GITHUB_TOKEN]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mask := scanSecretHints(tc.input)
			if mask&tc.wantBit != tc.wantBit {
				t.Fatalf("scanSecretHints(%q) = %#x, missing expected bits %#x", tc.input, mask, tc.wantBit)
			}
			plain := StripANSI(tc.input)
			plainMask := scanSecretHints(plain)
			if strings.Contains(plain, "-----BEGIN ") && plainMask&hintPEM == 0 {
				t.Fatalf("PEM header missed by scanSecretHints on %q", plain)
			}
			for _, rule := range secretRules {
				if rule.mayMatch != nil && rule.mayMatch(plain) && plainMask&rule.hint == 0 {
					t.Fatalf("superset violation for rule %q on %q (mask=%#x)", rule.kind, plain, plainMask)
				}
			}
			out, hits := Redact(tc.input)
			if tc.wantHit && (hits == 0 || !strings.Contains(out, tc.wantToken)) {
				t.Fatalf("Redact(%q) = (hits=%d, out=%q), want token %q", tc.input, hits, out, tc.wantToken)
			}
			if tc.name == "ANSI_wrapped_and_OSC_embedded" && !strings.Contains(out, "[REDACTED:URL_PASS]") {
				t.Fatalf("OSC URL password not redacted: %q", out)
			}
		})
	}
}

func TestScanSecretHintsCleanFastPathAndNearMisses(t *testing.T) {
	cleanInputs := []string{
		"ok  agy-dart/internal/security 0.012s",
		"=== RUN   TestSomething\n--- PASS: TestSomething (0.00s)\nPASS\n",
		"status: healthy, count=42, duration=12ms, path=/home/user/project/file.go",
		"http://localhost:8080/api/v1/healthz",
		"email user@example.com without scheme",
		"key=123456789012345 without stem prefix",
		"api_key without separator or equals sign",
		"-----BEGI partial pem header without end",
		"bear token without the full word",
		strings.Repeat("log line with timestamps 12:34:56 and foo=bar\n", 1000),
	}

	for _, in := range cleanInputs {
		mask := scanSecretHints(in)
		if mask != 0 {
			t.Fatalf("expected mask=0 for clean input %q, got %#x", in[:min(len(in), 60)], mask)
		}
		out, hits := Redact(in)
		if hits != 0 || out != in {
			t.Fatalf("expected unchanged fast path for clean input, got hits=%d", hits)
		}
	}
}
