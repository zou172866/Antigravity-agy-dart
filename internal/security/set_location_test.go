package security

import "testing"

func TestUnwrapSafeSetLocation(t *testing.T) {
	valid := []struct {
		cmd       string
		wantDir   string
		wantInner string
		wantRedir bool
	}{
		{
			cmd:       `Set-Location C:\repo; git status`,
			wantDir:   `C:\repo`,
			wantInner: `git status`,
		},
		{
			cmd:       `set-location -Path "C:\My Repo"; ./gradlew test 2>&1`,
			wantDir:   `C:\My Repo`,
			wantInner: `./gradlew test`,
			wantRedir: true,
		},
		{
			cmd:       `Set-Location -LiteralPath 'C:\repo\[v1]\app'; go test ./...`,
			wantDir:   `C:\repo\[v1]\app`,
			wantInner: `go test ./...`,
		},
		{
			cmd:       `Set-Location ~/project ; npm test`,
			wantDir:   `~/project`,
			wantInner: `npm test`,
		},
		{
			cmd:       `Set-Location ~\project; npm test`,
			wantDir:   `~\project`,
			wantInner: `npm test`,
		},
		{
			cmd:       `Set-Location ~; git status`,
			wantDir:   `~`,
			wantInner: `git status`,
		},
		{
			cmd:       `Set-Location -Path ./sub; cargo test 2>&1`,
			wantDir:   `./sub`,
			wantInner: `cargo test`,
			wantRedir: true,
		},
		{
			cmd:       `Set-Location "sub,dir#1"; git diff`,
			wantDir:   `sub,dir#1`,
			wantInner: `git diff`,
		},
	}

	for _, tc := range valid {
		cdDir, inner, redir, ok := UnwrapSafeCompoundCommand(tc.cmd)
		if !ok {
			t.Errorf("UnwrapSafeCompoundCommand(%q) = false, want true", tc.cmd)
			continue
		}
		if cdDir != tc.wantDir || inner != tc.wantInner || redir != tc.wantRedir {
			t.Errorf("UnwrapSafeCompoundCommand(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.cmd, cdDir, inner, redir, tc.wantDir, tc.wantInner, tc.wantRedir)
		}
	}

	rejected := []string{
		// Alias `sl` must not be unwrapped.
		`sl C:\repo; git status`,
		// Must use `;`, not `&&` or `||`.
		`Set-Location C:\repo && git status`,
		`Set-Location C:\repo || git status`,
		// Unquoted comma or hash.
		`Set-Location a,b; git status`,
		`Set-Location foo#bar; git status`,
		// Empty / whitespace target.
		`Set-Location ""; git status`,
		`Set-Location "   "; git status`,
		// Location history / flag targets.
		`Set-Location -; git status`,
		`Set-Location +; git status`,
		`Set-Location -PassThru; git status`,
		// Tilde other user.
		`Set-Location ~otheruser; git status`,
		`Set-Location ~other/sub; git status`,
		// PSDrives and drive-relative paths.
		`Set-Location Env:; git status`,
		`Set-Location HKLM:\Software; git status`,
		`Set-Location FileSystem::C:\repo; git status`,
		`Set-Location C:; git status`,
		`Set-Location C:sub; git status`,
		`Set-Location C:\a:b; git status`,
		// Wildcards: * and ? always rejected; [ ] rejected unless -LiteralPath.
		`Set-Location C:\repo\*; git status`,
		`Set-Location -LiteralPath "C:\repo\*"; git status`,
		`Set-Location "C:\repo\a?b"; git status`,
		`Set-Location -LiteralPath "C:\repo\a?b"; git status`,
		`Set-Location "C:\repo\[v1]"; git status`,
		`Set-Location -Path "C:\repo\[v1]"; git status`,
		// Extra chaining / unsafe inner.
		`Set-Location C:\repo; git status; rm -rf /`,
		`Set-Location C:\repo; git status | cat`,
		// Empty inner command.
		`Set-Location C:\repo;   `,
		// Trailing 2>&1 without inner command.
		`Set-Location C:\repo; 2>&1`,
	}

	for _, bad := range rejected {
		if cdDir, inner, redir, ok := UnwrapSafeCompoundCommand(bad); ok {
			t.Errorf("UnwrapSafeCompoundCommand(%q) unexpectedly succeeded: (%q, %q, %v)", bad, cdDir, inner, redir)
		}
	}
}

func TestUnwrapTrailingStderrNonBacktracking(t *testing.T) {
	// Glued 2>&1 must not be unwrapped as trailing redirect (and fails ShellSafe due to > &).
	if _, _, _, ok := UnwrapSafeCompoundCommand(`git status2>&1`); ok {
		t.Fatal("glued 2>&1 should be rejected")
	}
	// Bare 2>&1 must be rejected.
	if _, _, _, ok := UnwrapSafeCompoundCommand(`2>&1`); ok {
		t.Fatal("bare 2>&1 should be rejected")
	}
	// Valid whitespace-separated trailing 2>&1.
	cdDir, inner, redir, ok := UnwrapSafeCompoundCommand("go test ./...   \t 2>&1")
	if !ok || cdDir != "" || inner != "go test ./..." || !redir {
		t.Fatalf("unexpected unwrap: ok=%v cd=%q inner=%q redir=%v", ok, cdDir, inner, redir)
	}
}
