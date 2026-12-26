package security

import "testing"

func TestCompileUserRegexInlineFlagDirectives(t *testing.T) {
	re, err := CompileUserRegex(`(?i)ALPHA|beta`, true, false)
	if err != nil {
		t.Fatalf("expected (?i)ALPHA|beta to compile, got %v", err)
	}
	if !re.MatchString("alpha") || !re.MatchString("BETA") {
		t.Fatalf("(?i)ALPHA|beta failed to match case-insensitively")
	}

	if _, err := CompileUserRegex(`(?m)^foo$`, true, false); err != nil {
		t.Fatalf("expected (?m)^foo$ to compile, got %v", err)
	}

	// Empty inline directive (?) must still be rejected.
	if _, err := CompileUserRegex(`(?)abc`, true, false); err == nil {
		t.Fatalf("expected (?)abc to be rejected")
	}
}
