package edit

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"agy-dart/internal/pathutil"
)

func strPtr(s string) *string { return &s }

func TestPrepareRejectsEscapesAmbiguousAndOverlap(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("dup\ndup\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	root, err := pathutil.ConfirmRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	if _, errs := Prepare(pathutil.ConfirmedRoot{}, []Edit{{Path: "a.txt", Create: strPtr("x")}}); len(errs) == 0 {
		t.Fatal("expected unconfirmed root to fail")
	}

	if _, errs := Prepare(root, []Edit{{Path: "../outside.txt", Create: strPtr("x")}}); len(errs) == 0 {
		t.Fatal("expected .. escape to fail")
	}

	linkPath := filepath.Join(dir, "escape_link.txt")
	if err := os.Symlink(outsideFile, linkPath); err == nil {
		if _, errs := Prepare(root, []Edit{{Path: "escape_link.txt", Create: strPtr("pwn"), Overwrite: true}}); len(errs) == 0 {
			t.Fatal("expected symlink escape to fail")
		}
	}

	if _, errs := Prepare(root, []Edit{{
		Path:  "a.txt",
		Hunks: []Hunk{{Target: "dup", Replacement: "one"}},
	}}); len(errs) == 0 || !strings.Contains(errs[0].Message, "matched 2 times") {
		t.Fatalf("expected ambiguous match error, got %+v", errs)
	}

	if _, errs := Prepare(root, []Edit{{Path: "a.txt", Create: strPtr("new")}}); len(errs) == 0 {
		t.Fatal("expected existing file without overwrite to fail")
	}

	if _, errs := Prepare(root, []Edit{{
		Path:  "a.txt",
		Hunks: []Hunk{{Target: "end", Replacement: "done", StartLine: 99, EndLine: 100}},
	}}); len(errs) == 0 {
		t.Fatal("expected out-of-bounds line range to fail")
	}

	// Non-UTF-8 files (GB18030 / UTF-16LE) must remain strictly rejected for hunk edits.
	if err := os.WriteFile(filepath.Join(dir, "gb.txt"), []byte{0xC4, 0xE3, 0xBA, 0xC3, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "u16.txt"), []byte{0xFF, 0xFE, 'h', 0x00, 'i', 0x00}, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, nonUTF8 := range []string{"gb.txt", "u16.txt"} {
		if _, errs := Prepare(root, []Edit{{
			Path:  nonUTF8,
			Hunks: []Hunk{{Target: "hi", Replacement: "bye"}},
		}}); len(errs) == 0 || !strings.Contains(errs[0].Message, "unsupported non-UTF-8") {
			t.Fatalf("expected edit rejection for non-UTF-8 file %s, got %+v", nonUTF8, errs)
		}
	}
}

func TestCommitAtomicRollbackAndBestEffortAndDryRun(t *testing.T) {
	dir := t.TempDir()
	p1 := filepath.Join(dir, "one.txt")
	p2 := filepath.Join(dir, "two.txt")
	if err := os.WriteFile(p1, []byte("hello one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, []byte("hello two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := pathutil.ConfirmRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	plan, errs := Prepare(root, []Edit{
		{Path: "one.txt", Hunks: []Hunk{{Target: "one", Replacement: "ONE"}}},
		{Path: "two.txt", Hunks: []Hunk{{Target: "two", Replacement: "TWO"}}},
		{Path: "new.txt", Create: strPtr("created\n")},
	})
	if len(errs) != 0 {
		t.Fatalf("unexpected prepare errors: %+v", errs)
	}

	dryRec := Commit(plan, ModeDryRun)
	if !dryRec.DryRun || len(dryRec.Applied) != 3 {
		t.Fatalf("unexpected dryRun receipt: %+v", dryRec)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("DryRun created new.txt on disk")
	}

	calls := 0
	rbRec := commitWithWriter(plan, ModeAtomic, func(f PlannedFile) error {
		calls++
		if calls == 3 {
			return errors.New("simulated disk full")
		}
		return writePlannedFile(f)
	})
	if len(rbRec.Applied) != 0 || len(rbRec.RolledBack) != 2 || len(rbRec.Errors) != 1 {
		t.Fatalf("unexpected rollback receipt: %+v", rbRec)
	}
	got1, _ := os.ReadFile(p1)
	got2, _ := os.ReadFile(p2)
	if string(got1) != "hello one\n" || string(got2) != "hello two\n" {
		t.Fatalf("atomic rollback did not restore files: %q %q", got1, got2)
	}

	okRec := Commit(plan, ModeAtomic)
	if len(okRec.Applied) != 3 || len(okRec.Errors) != 0 {
		t.Fatalf("unexpected commit receipt: %+v", okRec)
	}
	got1, _ = os.ReadFile(p1)
	if string(got1) != "hello ONE\n" {
		t.Fatalf("expected updated one.txt, got %q", got1)
	}

	bePlan, beErrs := Prepare(root, []Edit{
		{Path: "one.txt", Hunks: []Hunk{{Target: "ONE", Replacement: "FINAL"}}},
		{Path: "two.txt", Hunks: []Hunk{{Target: "NONEXISTENT", Replacement: "X"}}},
	})
	if len(beErrs) != 1 {
		t.Fatalf("expected 1 prepare error, got %+v", beErrs)
	}
	beRec := Commit(bePlan, ModeBestEffort)
	if len(beRec.Applied) != 1 || len(beRec.Errors) != 1 {
		t.Fatalf("unexpected best-effort receipt: %+v", beRec)
	}
	got1, _ = os.ReadFile(p1)
	if string(got1) != "hello FINAL\n" {
		t.Fatalf("best-effort did not write valid file: %q", got1)
	}
}

func TestReceiptMarkdownRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		rec  Receipt
	}{
		{
			name: "applied",
			rec: Receipt{
				Applied: []AppliedFile{
					{Path: "a.go", Created: false, HunkCount: 2, LineDelta: 5},
					{Path: "b.go", Created: true, HunkCount: 1, LineDelta: 12},
				},
			},
		},
		{
			name: "dryrun",
			rec: Receipt{
				DryRun: true,
				Applied: []AppliedFile{
					{Path: "a.go", Created: false, HunkCount: 1, LineDelta: -3},
				},
			},
		},
		{
			name: "partial_best_effort",
			rec: Receipt{
				Applied: []AppliedFile{
					{Path: "a.go", Created: false, HunkCount: 1, LineDelta: 0},
				},
				Errors: []FileError{
					{Path: "b.go", Message: "target text not found."},
				},
			},
		},
		{
			name: "atomic_aborted",
			rec: Receipt{
				Aborted: true,
				Errors: []FileError{
					{Path: "a.go", Message: "hunk #1: target text not found."},
				},
			},
		},
		{
			name: "rolled_back",
			rec: Receipt{
				RolledBack: []string{"b.go", "a.go"},
				Errors: []FileError{
					{Path: "c.go", Message: "simulated disk full"},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			md := tc.rec.Markdown()
			parsed, ok := ParseReceipt(md)
			if !ok {
				t.Fatalf("ParseReceipt failed for:\n%s", md)
			}
			if !reflect.DeepEqual(parsed, tc.rec) {
				t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v\nmarkdown:\n%s", parsed, tc.rec, md)
			}
		})
	}
}

func TestWritePlannedFileModeAndRenameFailureRollback(t *testing.T) {
	dir := t.TempDir()
	root, err := pathutil.ConfirmRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	spNew, err := root.ResolveSafe("created.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := writePlannedFile(PlannedFile{
		SafePath:     spNew,
		RelPath:      "created.txt",
		Created:      true,
		OriginalMode: 0,
		NewContent:   []byte("hello\n"),
	}); err != nil {
		t.Fatalf("writePlannedFile: %v", err)
	}
	st, err := os.Stat(string(spNew.Real()))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() == 0 {
		t.Fatalf("expected non-zero file mode, got %v", st.Mode().Perm())
	}
	if _, err := os.ReadFile(string(spNew.Real())); err != nil {
		t.Fatalf("created file should be readable: %v", err)
	}

	p1 := filepath.Join(dir, "first.txt")
	if err := os.WriteFile(p1, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	conflictDir := filepath.Join(dir, "blocker")
	if err := os.MkdirAll(conflictDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sp1, err := root.ResolveSafe("first.txt")
	if err != nil {
		t.Fatal(err)
	}
	spBlocker, err := root.ResolveSafe("blocker")
	if err != nil {
		t.Fatal(err)
	}
	plan := Plan{
		Root: root,
		Files: []PlannedFile{
			{
				SafePath:        sp1,
				RelPath:         "first.txt",
				Existed:         true,
				OriginalContent: []byte("before\n"),
				OriginalMode:    0o644,
				NewContent:      []byte("after\n"),
			},
			{
				SafePath:   spBlocker,
				RelPath:    "blocker",
				Created:    true,
				NewContent: []byte("x"),
			},
		},
	}
	rec := Commit(plan, ModeAtomic)
	if len(rec.Errors) == 0 || len(rec.RolledBack) != 1 || rec.RolledBack[0] != "first.txt" {
		t.Fatalf("expected rename failure to trigger rollback, got %+v", rec)
	}
	got1, err := os.ReadFile(p1)
	if err != nil || string(got1) != "before\n" {
		t.Fatalf("expected first.txt rolled back to before, got %q err=%v", got1, err)
	}
}

func TestIsSafeInPlaceFallbackErr(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "exdev", err: syscall.EXDEV, want: true},
		{name: "eperm", err: syscall.EPERM, want: true},
		{name: "eacces", err: syscall.EACCES, want: true},
		{name: "ebusy", err: syscall.EBUSY, want: true},
		{name: "wrapped_link_error", err: &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.EACCES}, want: true},
		{name: "eisdir", err: syscall.EISDIR, want: false},
		{name: "enoent", err: os.ErrNotExist, want: false},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			struct {
				name string
				err  error
				want bool
			}{name: "win_access_denied", err: syscall.Errno(5), want: true},
			struct {
				name string
				err  error
				want bool
			}{name: "win_not_same_device", err: syscall.Errno(17), want: true},
			struct {
				name string
				err  error
				want bool
			}{name: "win_sharing_violation", err: syscall.Errno(32), want: true},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isSafeInPlaceFallbackErr(tc.err); got != tc.want {
				t.Fatalf("isSafeInPlaceFallbackErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestVerifyInPlaceTargetSafe(t *testing.T) {
	dir := t.TempDir()
	reg := filepath.Join(dir, "regular.txt")
	orig := []byte("original content\n")
	if err := os.WriteFile(reg, orig, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := verifyInPlaceTargetSafe(reg, orig); err != nil {
		t.Fatalf("expected unchanged regular file to pass, got %v", err)
	}

	if err := os.WriteFile(reg, []byte("modified externally\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyInPlaceTargetSafe(reg, orig); err == nil {
		t.Fatal("expected externally modified file to fail verifyInPlaceTargetSafe")
	}

	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(reg, link); err != nil {
		t.Skipf("symlink creation not permitted in this environment: %v", err)
	}
	if err := verifyInPlaceTargetSafe(link, []byte("modified externally\n")); err == nil {
		t.Fatal("expected symlink target to fail verifyInPlaceTargetSafe")
	}
}

func TestRollbackRestoresSymlinkOverwrite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test skipped on windows")
	}
	dir := t.TempDir()
	realFile := filepath.Join(dir, "real.txt")
	if err := os.WriteFile(realFile, []byte("real\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(dir, "blocker")
	if err := os.MkdirAll(blocker, 0o755); err != nil {
		t.Fatal(err)
	}

	root, err := pathutil.ConfirmRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	spLink, err := root.ResolveSafe("alias.txt")
	if err != nil {
		t.Fatal(err)
	}
	linkPath := string(spLink.Real())
	if err := os.Symlink("real.txt", linkPath); err != nil {
		t.Skipf("symlink creation not permitted: %v", err)
	}
	spBlocker, err := root.ResolveSafe("blocker")
	if err != nil {
		t.Fatal(err)
	}

	pf, ferr := prepareCreate(&mergedItem{
		safePath:  spLink,
		relPath:   "alias.txt",
		create:    strPtr("replacement\n"),
		overwrite: true,
	})
	if ferr != nil {
		t.Fatalf("prepareCreate on symlink target: %v", ferr)
	}
	if !pf.OriginalIsSymlink || pf.OriginalSymlinkTarget != "real.txt" {
		t.Fatalf("expected symlink metadata preserved, got isSymlink=%v target=%q", pf.OriginalIsSymlink, pf.OriginalSymlinkTarget)
	}

	rec := Commit(Plan{
		Root: root,
		Files: []PlannedFile{
			pf,
			{
				SafePath:   spBlocker,
				RelPath:    "blocker",
				Created:    true,
				NewContent: []byte("x"),
			},
		},
	}, ModeAtomic)
	if len(rec.Errors) == 0 || len(rec.RolledBack) != 1 || rec.RolledBack[0] != "alias.txt" {
		t.Fatalf("expected rollback of alias.txt, got %+v", rec)
	}
	lst, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatal(err)
	}
	if lst.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected symlink restored, got mode %v", lst.Mode())
	}
	got, err := os.Readlink(linkPath)
	if err != nil || got != "real.txt" {
		t.Fatalf("expected symlink target real.txt, got %q (err=%v)", got, err)
	}
}
