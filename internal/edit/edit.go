package edit

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"agy-dart/internal/pathutil"
)

type CommitMode uint8

const (
	ModeAtomic CommitMode = iota
	ModeBestEffort
	ModeDryRun
)

type Hunk struct {
	Target      string
	Replacement string
	StartLine   int
	EndLine     int
	ReplaceAll  bool
}

type Edit struct {
	Path      string
	Hunks     []Hunk
	Create    *string
	Overwrite bool
}

type FileError struct {
	Path    string
	Message string
}

func (e FileError) Error() string {
	if e.Path == "" {
		return e.Message
	}
	return e.Path + ": " + e.Message
}

type PlannedFile struct {
	SafePath              pathutil.SafePath
	RelPath               string
	Created               bool
	Existed               bool
	Overwrite             bool
	HunkCount             int
	LineDelta             int
	ShiftedHunks          []string
	OriginalContent       []byte
	OriginalMode          os.FileMode
	OriginalIsSymlink     bool
	OriginalSymlinkTarget string
	NewContent            []byte
}

type Plan struct {
	Root          pathutil.ConfirmedRoot
	Files         []PlannedFile
	PrepareErrors []FileError
}

type AppliedFile struct {
	Path         string
	Created      bool
	HunkCount    int
	LineDelta    int
	ShiftedHunks []string
}

type Receipt struct {
	Applied    []AppliedFile
	RolledBack []string
	Errors     []FileError
	DryRun     bool
	Aborted    bool
}

type mergedItem struct {
	safePath  pathutil.SafePath
	relPath   string
	create    *string
	overwrite bool
	hunks     []Hunk
}

func Prepare(root pathutil.ConfirmedRoot, edits []Edit) (Plan, []FileError) {
	if root.Logical() == "" || root.Real() == "" {
		err := FileError{Message: "unconfirmed workspace root"}
		return Plan{Root: root, PrepareErrors: []FileError{err}}, []FileError{err}
	}
	if len(edits) == 0 {
		err := FileError{Message: "edits list must not be empty"}
		return Plan{Root: root, PrepareErrors: []FileError{err}}, []FileError{err}
	}

	var errs []FileError
	var order []string
	merged := make(map[string]*mergedItem, len(edits))

	for _, ed := range edits {
		if strings.TrimSpace(ed.Path) == "" {
			errs = append(errs, FileError{Message: "edit path must not be empty"})
			continue
		}
		sp, err := root.ResolveSafe(ed.Path)
		if err != nil {
			errs = append(errs, FileError{Path: ed.Path, Message: err.Error()})
			continue
		}
		hasCreate := ed.Create != nil
		hasHunks := len(ed.Hunks) > 0
		if !hasCreate && !hasHunks {
			errs = append(errs, FileError{Path: sp.Rel(), Message: "must specify either 'create' or non-empty 'hunks'"})
			continue
		}
		if hasCreate && hasHunks {
			errs = append(errs, FileError{Path: sp.Rel(), Message: "cannot specify both 'create' and 'hunks' on the same entry"})
			continue
		}

		key := pathutil.Key(sp.Real())
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			key = strings.ToLower(key)
		}
		if existing, ok := merged[key]; ok {
			if hasCreate || existing.create != nil {
				errs = append(errs, FileError{Path: sp.Rel(), Message: "duplicate entries cannot mix 'create' with other edits"})
				continue
			}
			existing.hunks = append(existing.hunks, ed.Hunks...)
		} else {
			hCopy := make([]Hunk, len(ed.Hunks))
			copy(hCopy, ed.Hunks)
			merged[key] = &mergedItem{
				safePath:  sp,
				relPath:   sp.Rel(),
				create:    ed.Create,
				overwrite: ed.Overwrite,
				hunks:     hCopy,
			}
			order = append(order, key)
		}
	}

	plans := make([]PlannedFile, 0, len(order))
	for _, key := range order {
		item := merged[key]
		if item.create != nil {
			pf, err := prepareCreate(item)
			if err != nil {
				errs = append(errs, *err)
				continue
			}
			plans = append(plans, pf)
			continue
		}
		pf, fileErrs := prepareHunks(item)
		if len(fileErrs) > 0 {
			errs = append(errs, fileErrs...)
			continue
		}
		plans = append(plans, pf)
	}

	return Plan{
		Root:          root,
		Files:         plans,
		PrepareErrors: errs,
	}, errs
}

func prepareCreate(item *mergedItem) (PlannedFile, *FileError) {
	target := string(item.safePath.Real())
	lst, lerr := os.Lstat(target)
	if lerr != nil && !errors.Is(lerr, os.ErrNotExist) {
		return PlannedFile{}, &FileError{Path: item.relPath, Message: lerr.Error()}
	}

	var existed bool
	var origContent []byte
	var origMode os.FileMode = 0o644
	var origIsSymlink bool
	var origSymlinkTarget string
	if lerr == nil {
		existed = true
		if lst.IsDir() {
			return PlannedFile{}, &FileError{Path: item.relPath, Message: "target path is a directory"}
		}
		if !item.overwrite {
			return PlannedFile{}, &FileError{Path: item.relPath, Message: "file already exists (set overwrite: true to replace it)"}
		}
		origMode = lst.Mode().Perm()
		if lst.Mode()&os.ModeSymlink == 0 {
			data, err := os.ReadFile(target)
			if err != nil {
				return PlannedFile{}, &FileError{Path: item.relPath, Message: err.Error()}
			}
			origContent = data
		} else {
			linkTarget, err := os.Readlink(target)
			if err != nil {
				return PlannedFile{}, &FileError{Path: item.relPath, Message: err.Error()}
			}
			origIsSymlink = true
			origSymlinkTarget = linkTarget
		}
	}

	oldLines := 0
	if existed && !origIsSymlink {
		oldLines = countLines(string(origContent))
	}
	newLines := countLines(*item.create)

	return PlannedFile{
		SafePath:              item.safePath,
		RelPath:               item.relPath,
		Created:               !existed,
		Existed:               existed,
		Overwrite:             item.overwrite,
		HunkCount:             1,
		LineDelta:             newLines - oldLines,
		OriginalContent:       origContent,
		OriginalMode:          origMode,
		OriginalIsSymlink:     origIsSymlink,
		OriginalSymlinkTarget: origSymlinkTarget,
		NewContent:            []byte(*item.create),
	}, nil
}

func prepareHunks(item *mergedItem) (PlannedFile, []FileError) {
	target := string(item.safePath.Real())
	st, err := os.Stat(target)
	if err != nil {
		return PlannedFile{}, []FileError{{Path: item.relPath, Message: err.Error()}}
	}
	if st.IsDir() {
		return PlannedFile{}, []FileError{{Path: item.relPath, Message: "target path is a directory"}}
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return PlannedFile{}, []FileError{{Path: item.relPath, Message: err.Error()}}
	}
	if !utf8.Valid(raw) {
		return PlannedFile{}, []FileError{{
			Path:    item.relPath,
			Message: "unsupported non-UTF-8 file encoding (invalid UTF-8 bytes detected)",
		}}
	}

	rawStr := string(raw)
	eol := detectDominantEOL(rawStr)
	norm := strings.ReplaceAll(rawStr, "\r\n", "\n")

	newNorm, appliedMatches, shiftedHunks, errs := applyHunksInMemory(norm, item.hunks, item.relPath)
	if len(errs) > 0 {
		return PlannedFile{}, errs
	}

	finalStr := newNorm
	if eol == "\r\n" {
		finalStr = strings.ReplaceAll(newNorm, "\n", "\r\n")
	}

	return PlannedFile{
		SafePath:        item.safePath,
		RelPath:         item.relPath,
		Created:         false,
		Existed:         true,
		HunkCount:       appliedMatches,
		LineDelta:       countLines(newNorm) - countLines(norm),
		ShiftedHunks:    shiftedHunks,
		OriginalContent: raw,
		OriginalMode:    st.Mode().Perm(),
		NewContent:      []byte(finalStr),
	}, nil
}

type textSpan struct {
	start       int
	end         int
	replacement string
	hunkIndex   int
}

func applyHunksInMemory(norm string, hunks []Hunk, displayPath string) (string, int, []string, []FileError) {
	lineStarts := computeLineStarts(norm)
	var spans []textSpan
	var errs []FileError
	var shiftedHunks []string

	for idx, h := range hunks {
		if h.Target == "" {
			errs = append(errs, FileError{
				Path:    displayPath,
				Message: fmt.Sprintf("hunk #%d: 'target' must be a non-empty string", idx+1),
			})
			continue
		}
		normTarget := strings.ReplaceAll(h.Target, "\r\n", "\n")
		normRepl := strings.ReplaceAll(h.Replacement, "\r\n", "\n")

		winStart, winEnd, err := lineWindowOffsets(norm, lineStarts, h.StartLine, h.EndLine)
		if err != nil {
			errs = append(errs, FileError{
				Path:    displayPath,
				Message: fmt.Sprintf("hunk #%d: %s", idx+1, err.Error()),
			})
			continue
		}

		var foundOffsets []int
		pos := winStart
		for pos <= winEnd-len(normTarget) {
			relIdx := strings.Index(norm[pos:winEnd], normTarget)
			if relIdx < 0 {
				break
			}
			absIdx := pos + relIdx
			foundOffsets = append(foundOffsets, absIdx)
			pos = absIdx + max(1, len(normTarget))
		}

		if len(foundOffsets) == 0 {
			if !h.ReplaceAll && (h.StartLine > 0 || h.EndLine > 0) {
				if shiftOff, shiftLabel, _, shiftOK := findUniqueGlobalAutoShift(norm, normTarget, lineStarts, h.StartLine, h.EndLine); shiftOK {
					foundOffsets = []int{shiftOff}
					shiftedHunks = append(shiftedHunks, shiftLabel)
				}
			}
		}

		if len(foundOffsets) == 0 {
			rangeNote := ""
			if h.StartLine > 0 || h.EndLine > 0 {
				s := h.StartLine
				if s == 0 {
					s = 1
				}
				e := h.EndLine
				if e == 0 {
					e = len(lineStarts)
				}
				rangeNote = fmt.Sprintf(" within lines %d-%d", s, e)
			}
			hint := buildTargetNotFoundDiagnostic(norm, normTarget, lineStarts, h.StartLine, h.EndLine, h.ReplaceAll)
			errs = append(errs, FileError{
				Path:    displayPath,
				Message: fmt.Sprintf("hunk #%d: target text not found%s.%s", idx+1, rangeNote, hint),
			})
			continue
		}

		if len(foundOffsets) > 1 && !h.ReplaceAll {
			var hitLines []string
			for i, off := range foundOffsets {
				if i >= 10 {
					break
				}
				hitLines = append(hitLines, strconv.Itoa(offsetToLine(lineStarts, off)))
			}
			errs = append(errs, FileError{
				Path: displayPath,
				Message: fmt.Sprintf(
					"hunk #%d: target matched %d times (lines: %s). Provide startLine/endLine, more surrounding context, or set replaceAll: true.",
					idx+1, len(foundOffsets), strings.Join(hitLines, ", "),
				),
			})
			continue
		}

		for _, off := range foundOffsets {
			spans = append(spans, textSpan{
				start:       off,
				end:         off + len(normTarget),
				replacement: normRepl,
				hunkIndex:   idx,
			})
		}
	}

	if len(errs) > 0 {
		return norm, 0, nil, errs
	}

	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end < spans[j].end
	})

	for i := 1; i < len(spans); i++ {
		prev, curr := spans[i-1], spans[i]
		if curr.start < prev.end {
			line := offsetToLine(lineStarts, curr.start)
			errs = append(errs, FileError{
				Path:    displayPath,
				Message: fmt.Sprintf("hunk #%d and hunk #%d overlap near line %d.", prev.hunkIndex+1, curr.hunkIndex+1, line),
			})
		}
	}
	if len(errs) > 0 {
		return norm, 0, nil, errs
	}

	var b strings.Builder
	cursor := 0
	for _, sp := range spans {
		b.WriteString(norm[cursor:sp.start])
		b.WriteString(sp.replacement)
		cursor = sp.end
	}
	b.WriteString(norm[cursor:])
	return b.String(), len(spans), shiftedHunks, nil
}

func computeLineStarts(s string) []int {
	starts := []int{0}
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	if len(s) > 0 && starts[len(starts)-1] == len(s) {
		starts = starts[:len(starts)-1]
	}
	return starts
}

func offsetToLine(lineStarts []int, offset int) int {
	idx := sort.Search(len(lineStarts), func(i int) bool { return lineStarts[i] > offset })
	if idx == 0 {
		return 1
	}
	return idx
}

func lineWindowOffsets(norm string, lineStarts []int, startLine, endLine int) (int, int, error) {
	if startLine < 0 || endLine < 0 {
		return 0, 0, errors.New("startLine and endLine must be >= 1")
	}
	if startLine > 0 && endLine > 0 && startLine > endLine {
		return 0, 0, fmt.Errorf("startLine (%d) must be <= endLine (%d)", startLine, endLine)
	}
	lineCount := len(lineStarts)
	if startLine > lineCount {
		return 0, 0, fmt.Errorf("startLine (%d) exceeds file line count (%d)", startLine, lineCount)
	}
	if endLine > lineCount {
		return 0, 0, fmt.Errorf("endLine (%d) exceeds file line count (%d)", endLine, lineCount)
	}
	winStart := 0
	if startLine > 1 {
		winStart = lineStarts[startLine-1]
	}
	winEnd := len(norm)
	if endLine > 0 && endLine < lineCount {
		winEnd = lineStarts[endLine]
	}
	return winStart, winEnd, nil
}

func detectDominantEOL(s string) string {
	crlf := strings.Count(s, "\r\n")
	if crlf == 0 {
		return "\n"
	}
	lf := strings.Count(s, "\n") - crlf
	if crlf >= lf {
		return "\r\n"
	}
	return "\n"
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

func Commit(p Plan, mode CommitMode) Receipt {
	return commitWithWriter(p, mode, writePlannedFile)
}

func commitWithWriter(p Plan, mode CommitMode, writer func(PlannedFile) error) Receipt {
	if mode == ModeDryRun {
		r := Receipt{
			DryRun: true,
			Errors: append([]FileError(nil), p.PrepareErrors...),
		}
		for _, f := range p.Files {
			r.Applied = append(r.Applied, AppliedFile{
				Path:         f.RelPath,
				Created:      f.Created,
				HunkCount:    f.HunkCount,
				LineDelta:    f.LineDelta,
				ShiftedHunks: append([]string(nil), f.ShiftedHunks...),
			})
		}
		if len(r.Errors) > 0 && len(r.Applied) == 0 {
			r.Aborted = true
		}
		return r
	}

	if mode == ModeAtomic && len(p.PrepareErrors) > 0 {
		return Receipt{
			Errors:  append([]FileError(nil), p.PrepareErrors...),
			Aborted: true,
		}
	}

	if mode == ModeBestEffort {
		r := Receipt{
			Errors: append([]FileError(nil), p.PrepareErrors...),
		}
		for _, f := range p.Files {
			if err := writer(f); err != nil {
				r.Errors = append(r.Errors, FileError{Path: f.RelPath, Message: err.Error()})
				continue
			}
			r.Applied = append(r.Applied, AppliedFile{
				Path:         f.RelPath,
				Created:      f.Created,
				HunkCount:    f.HunkCount,
				LineDelta:    f.LineDelta,
				ShiftedHunks: append([]string(nil), f.ShiftedHunks...),
			})
		}
		if len(r.Applied) == 0 && len(r.Errors) > 0 {
			r.Aborted = true
		}
		return r
	}

	written := make([]PlannedFile, 0, len(p.Files))
	for _, f := range p.Files {
		if err := writer(f); err != nil {
			rolledBack, rbErrs := rollbackFiles(written)
			errs := []FileError{{Path: f.RelPath, Message: err.Error()}}
			errs = append(errs, rbErrs...)
			return Receipt{
				RolledBack: rolledBack,
				Errors:     errs,
			}
		}
		written = append(written, f)
	}

	r := Receipt{
		Applied: make([]AppliedFile, 0, len(written)),
	}
	for _, f := range written {
		r.Applied = append(r.Applied, AppliedFile{
			Path:         f.RelPath,
			Created:      f.Created,
			HunkCount:    f.HunkCount,
			LineDelta:    f.LineDelta,
			ShiftedHunks: append([]string(nil), f.ShiftedHunks...),
		})
	}
	return r
}

func writePlannedFile(f PlannedFile) error {
	target := string(f.SafePath.Real())
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".agy-edit-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(f.NewContent); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	mode := f.OriginalMode
	if mode == 0 {
		mode = 0o644
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmpName, mode); err != nil {
			return err
		}
	}

	if err := os.Rename(tmpName, target); err != nil {
		if f.Existed && isSafeInPlaceFallbackErr(err) {
			if verr := verifyInPlaceTargetSafe(target, f.OriginalContent); verr != nil {
				return verr
			}
			if writeErr := os.WriteFile(target, f.NewContent, mode); writeErr != nil {
				return writeErr
			}
			return nil
		}
		return err
	}
	cleanup = false
	return nil
}

func verifyInPlaceTargetSafe(target string, expectedOriginal []byte) error {
	st, err := os.Lstat(target)
	if err != nil {
		return fmt.Errorf("in-place fallback refused: %w", err)
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return errors.New("in-place fallback refused: target is a symlink")
	}
	if !st.Mode().IsRegular() {
		return errors.New("in-place fallback refused: target is not a regular file")
	}
	cur, err := os.ReadFile(target)
	if err != nil {
		return fmt.Errorf("in-place fallback refused: %w", err)
	}
	if !bytes.Equal(cur, expectedOriginal) {
		return errors.New("in-place fallback refused: file modified externally since plan")
	}
	return nil
}

func isSafeInPlaceFallbackErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.EXDEV) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EBUSY) ||
		errors.Is(err, os.ErrPermission) {
		return true
	}
	if runtime.GOOS == "windows" {
		const (
			errorAccessDenied     = syscall.Errno(5)
			errorNotSameDevice    = syscall.Errno(17)
			errorSharingViolation = syscall.Errno(32)
		)
		if errors.Is(err, errorAccessDenied) ||
			errors.Is(err, errorNotSameDevice) ||
			errors.Is(err, errorSharingViolation) {
			return true
		}
	}
	return false
}

func rollbackFiles(written []PlannedFile) ([]string, []FileError) {
	var rolledBack []string
	var errs []FileError
	for i := len(written) - 1; i >= 0; i-- {
		f := written[i]
		target := string(f.SafePath.Real())
		if !f.Existed {
			if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, FileError{Path: f.RelPath, Message: "rollback remove failed: " + err.Error()})
				continue
			}
			rolledBack = append(rolledBack, f.RelPath)
			continue
		}
		if f.OriginalIsSymlink {
			if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, FileError{Path: f.RelPath, Message: "rollback remove failed: " + err.Error()})
				continue
			}
			if err := os.Symlink(f.OriginalSymlinkTarget, target); err != nil {
				errs = append(errs, FileError{Path: f.RelPath, Message: "rollback symlink restore failed: " + err.Error()})
				continue
			}
			if got, rerr := os.Readlink(target); rerr != nil || got != f.OriginalSymlinkTarget {
				errs = append(errs, FileError{Path: f.RelPath, Message: "rollback symlink verification mismatch"})
				continue
			}
			rolledBack = append(rolledBack, f.RelPath)
			continue
		}
		mode := f.OriginalMode
		if mode == 0 {
			mode = 0o644
		}
		if err := writeAtomicBytes(target, f.OriginalContent, mode); err != nil {
			errs = append(errs, FileError{Path: f.RelPath, Message: "rollback restore failed: " + err.Error()})
			continue
		}
		if got, rerr := os.ReadFile(target); rerr != nil || !bytes.Equal(got, f.OriginalContent) {
			errs = append(errs, FileError{Path: f.RelPath, Message: "rollback verification mismatch"})
			continue
		}
		rolledBack = append(rolledBack, f.RelPath)
	}
	return rolledBack, errs
}

func writeAtomicBytes(target string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".agy-rollback-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmpName, mode); err != nil {
			return err
		}
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}
