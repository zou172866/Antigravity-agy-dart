package security

import (
	"strings"
	"testing"
)

func TestRedactEnvSecretSeparateDiagnosticAndExpandedKeys(t *testing.T) {
	diagIn := "api_key:\nVALIDATION_FAILED in foo.go:12\n"
	out, hits := Redact(diagIn)
	if hits != 0 || out != diagIn {
		t.Fatalf("expected separate diagnostic to stay unredacted, got hits=%d out=%q", hits, out)
	}

	diagEnd := "api_key:\nBUILD_FAILED\nEND_REPORT\n"
	out, hits = Redact(diagEnd)
	if hits != 0 || out != diagEnd {
		t.Fatalf("expected separate check diagnostic before END_REPORT to stay unredacted, got hits=%d out=%q", hits, out)
	}

	// Real multiline secret still redacted
	multilineSecret := "api_key:\nSuperSecretTokenValue123456\n"
	out, hits = Redact(multilineSecret)
	if hits == 0 || !strings.Contains(out, "[REDACTED:SECRET]") {
		t.Fatalf("expected multiline secret to be redacted, got hits=%d out=%q", hits, out)
	}

	// Expanded DB_PASS and hyphenated keys redacted
	dbPass := "DB_PASS=super_secret_db_password_999\njwt-secret=abcdef1234567890\n"
	out, hits = Redact(dbPass)
	if hits < 2 || strings.Contains(out, "super_secret_db_password_999") || strings.Contains(out, "abcdef1234567890") {
		t.Fatalf("expected DB_PASS and jwt-secret to be redacted, got hits=%d out=%q", hits, out)
	}
}
