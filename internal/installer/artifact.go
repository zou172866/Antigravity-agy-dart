package installer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"

	"agy-dart/internal/pathutil"
)

type TargetName string

const (
	TargetAgy      TargetName = "agy"
	TargetClaude   TargetName = "claude"
	TargetCodex    TargetName = "codex"
	TargetDSH      TargetName = "dsh"
	TargetOpenCode TargetName = "opencode"
	TargetAll      TargetName = "all"
)

type ReadMode string

const (
	ModeHost45k    ReadMode = "host-45k"
	ModeFast32k    ReadMode = "fast-32k"
	ModeBalanced16 ReadMode = "balanced-16k"
	ModeStrict8k   ReadMode = "strict-8k"
	ModeNoReadHook ReadMode = "no-read-hook"
)

type ToolLoading string

const (
	ToolLoadingFastEager ToolLoading = "fast-eager"
	ToolLoadingLazy      ToolLoading = "lazy"
	ToolLoadingEager     ToolLoading = "eager"
)

type BlockAnchor uint8

const (
	BlockAnchorAppend BlockAnchor = iota
	BlockAnchorReplaceEmptyArray
)

type Artifact interface {
	isArtifact()
	artifactPath() pathutil.Abs
}

type File struct {
	Path             pathutil.Abs
	Content          []byte
	Mode             fs.FileMode
	PreserveIfExists bool
}

func (File) isArtifact()                  {}
func (f File) artifactPath() pathutil.Abs { return f.Path }

type Tree struct {
	Dst           pathutil.Abs
	Src           fs.FS
	SrcPrefix     string
	PreserveGlobs []string
}

func (Tree) isArtifact()                  {}
func (t Tree) artifactPath() pathutil.Abs { return t.Dst }

type Binary struct {
	Dst     pathutil.Abs
	SrcPath string
}

func (Binary) isArtifact()                  {}
func (b Binary) artifactPath() pathutil.Abs { return b.Dst }

type JSONEntry struct {
	// JSONC editors round-trip comments and whitespace instead of re-marshalling the document.
	edit         func(raw []byte, rec JournalEntry, remove bool) ([]byte, *BlockUndo, error)
	previous     *JSONEntry // exact previous managed entry, never arbitrary user settings
	Path         pathutil.Abs
	Pointer      []string
	Value        map[string]any
	ArrayItems   []any
	IsArray      bool
	Precondition func(fileBytes []byte) error
}

func (JSONEntry) isArtifact()                  {}
func (j JSONEntry) artifactPath() pathutil.Abs { return j.Path }

type Block struct {
	Path         pathutil.Abs
	Open         string
	Close        string
	Body         string
	Anchor       BlockAnchor
	Verify       func(body []byte) (bool, error)
	Precondition func(fileBytes []byte) error
	Remove       func(fileBytes []byte, undo *BlockUndo) ([]byte, error)
}

func (Block) isArtifact()                  {}
func (b Block) artifactPath() pathutil.Abs { return b.Path }

type BlockUndo struct {
	Edits              []BlockUndo `json:"edits,omitempty"`
	Dedicated          bool        `json:"dedicated,omitempty"`
	AddedNewline       bool        `json:"addedNewline,omitempty"`
	ReplacedEmptyArray bool        `json:"replacedEmptyArray,omitempty"`
	Replaced           string      `json:"replaced,omitempty"`
	HadTrailingNewline bool        `json:"hadTrailingNewline,omitempty"`
	Executable         string      `json:"executable,omitempty"`
	MCPOnly            *bool       `json:"mcpOnly,omitempty"`
}

type ChangeKind uint8

const (
	ChangeCreate ChangeKind = iota
	ChangeUpdate
	ChangeDelete
)

func (k ChangeKind) String() string {
	switch k {
	case ChangeCreate:
		return "create"
	case ChangeUpdate:
		return "update"
	case ChangeDelete:
		return "delete"
	default:
		return "unknown"
	}
}

type Change struct {
	Path      pathutil.Abs
	Kind      ChangeKind
	Before    []byte
	After     []byte
	Mode      fs.FileMode
	SrcBinary string
	OwnedNew  bool
	BlockUndo *BlockUndo
	Preserve  bool
}

type JournalEntry struct {
	Path       string     `json:"path"`
	Kind       string     `json:"kind"`
	BeforeHash string     `json:"beforeHash,omitempty"`
	AfterHash  string     `json:"afterHash,omitempty"`
	OwnedNew   bool       `json:"ownedNew,omitempty"`
	BlockUndo  *BlockUndo `json:"blockUndo,omitempty"`
	// Node v1 used the same journal path and version, keyed by the absolute filename.
	NodeUndo   *BlockUndo `json:"undo,omitempty"`
	NodeBefore string     `json:"before,omitempty"`
	NodeAfter  string     `json:"after,omitempty"`
}

type Journal struct {
	Version int                     `json:"version"`
	Files   map[string]JournalEntry `json:"files"`
}

func NewJournal() *Journal {
	return &Journal{
		Version: 2,
		Files:   make(map[string]JournalEntry),
	}
}

func LoadJournal(p pathutil.Abs) (*Journal, error) {
	raw, err := readFileSafe(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NewJournal(), nil
		}
		return nil, err
	}
	var j Journal
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, fmt.Errorf("corrupt install journal %s: %w", p, err)
	}
	for name, entry := range j.Files {
		if entry.NodeUndo != nil && entry.Path == "" && name != normFileKey(pathutil.Abs(name)) {
			delete(j.Files, name)
			j.Files[normFileKey(pathutil.Abs(name))] = entry
		}
	}
	if j.Files == nil {
		j.Files = make(map[string]JournalEntry)
	}
	if j.Version == 0 {
		j.Version = 2
	}
	return &j, nil
}

func SaveJournal(p pathutil.Abs, j *Journal) error {
	if j == nil {
		return nil
	}
	if j.Version == 0 {
		j.Version = 2
	}
	if j.Files == nil {
		j.Files = make(map[string]JournalEntry)
	}
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(string(p), data, 0o600)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func normFileKey(p pathutil.Abs) string {
	k := filepath.Clean(string(p))
	if runtime.GOOS == "windows" {
		return strings.ToLower(k)
	}
	return k
}

func isWithinRoot(p, root pathutil.Abs) bool {
	if p == "" || root == "" {
		return false
	}
	rel, err := filepath.Rel(normFileKey(root), normFileKey(p))
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func readFileSafe(p pathutil.Abs) ([]byte, error) {
	if err := guardNoSymlinkChain(string(p)); err != nil {
		return nil, err
	}
	return os.ReadFile(string(p))
}

func writeFileAtomic(dst string, data []byte, mode fs.FileMode) error {
	if err := guardNoSymlinkChain(dst); err != nil {
		return err
	}
	if mode == 0 {
		mode = 0o600
	}
	if st, err := os.Stat(dst); err == nil {
		mode = st.Mode().Perm()
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := dst + "." + newUUIDv4() + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil {
		_ = os.Remove(tmp)
		return werr
	}
	if cerr != nil {
		_ = os.Remove(tmp)
		return cerr
	}
	return replaceTempFile(tmp, dst)
}

func replaceTempFile(tmp, dst string) error {
	if err := os.Rename(tmp, dst); err != nil {
		if runtime.GOOS == "windows" {
			// On Windows a running binary cannot be overwritten directly, but it can be renamed aside.
			backup := dst + "." + newUUIDv4() + ".old"
			if bErr := os.Rename(dst, backup); bErr == nil {
				if rErr := os.Rename(tmp, dst); rErr == nil {
					_ = os.Remove(backup)
					return nil
				} else {
					_ = os.Rename(backup, dst)
					err = rErr
				}
			}
		}
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func copyBinaryAtomic(srcPath, dst string) error {
	if err := guardNoSymlinkChain(dst); err != nil {
		return err
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := dst + "." + newUUIDv4() + ".tmp"
	mode := fs.FileMode(0o755)
	if runtime.GOOS == "windows" {
		mode = 0o644
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, cerr := io.Copy(f, src)
	closeErr := f.Close()
	if cerr != nil {
		_ = os.Remove(tmp)
		return cerr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return replaceTempFile(tmp, dst)
}

func expandTree(t Tree) ([]File, error) {
	if t.Src == nil {
		return nil, nil
	}
	root := "."
	if t.SrcPrefix != "" {
		root = strings.Trim(filepath.ToSlash(t.SrcPrefix), "/")
	}
	var out []File
	err := fs.WalkDir(t.Src, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel := p
		if root != "." {
			rel = strings.TrimPrefix(p, root+"/")
		}
		if strings.HasPrefix(filepath.Base(rel), ".") {
			return nil
		}
		data, rerr := fs.ReadFile(t.Src, p)
		if rerr != nil {
			return rerr
		}
		dst := pathutil.Abs(filepath.Join(string(t.Dst), filepath.FromSlash(rel)))
		out = append(out, File{
			Path:    dst,
			Content: data,
			Mode:    0o644,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		return string(out[i].Path) < string(out[j].Path)
	})
	return out, nil
}

func flattenArtifacts(desired []Artifact) ([]File, []Binary, map[string][]JSONEntry, []Block, []string, error) {
	var files []File
	var bins []Binary
	jsonByPath := make(map[string][]JSONEntry)
	var jsonOrder []string
	var blocks []Block

	for _, a := range desired {
		switch v := a.(type) {
		case File:
			files = append(files, v)
		case Tree:
			expanded, err := expandTree(v)
			if err != nil {
				return nil, nil, nil, nil, nil, err
			}
			files = append(files, expanded...)
		case Binary:
			bins = append(bins, v)
		case JSONEntry:
			k := normFileKey(v.Path)
			if _, ok := jsonByPath[k]; !ok {
				jsonOrder = append(jsonOrder, k)
			}
			jsonByPath[k] = append(jsonByPath[k], v)
		case Block:
			blocks = append(blocks, v)
		default:
			return nil, nil, nil, nil, nil, fmt.Errorf("unknown artifact type %T", a)
		}
	}
	return files, bins, jsonByPath, blocks, jsonOrder, nil
}

func Diff(desired []Artifact, owned *Journal, readFile func(pathutil.Abs) ([]byte, error)) ([]Change, error) {
	return diffWithScope(desired, owned, readFile, nil)
}

func diffWithScope(desired []Artifact, owned *Journal, readFile func(pathutil.Abs) ([]byte, error), inScope func(pathutil.Abs) bool) ([]Change, error) {
	if readFile == nil {
		readFile = readFileSafe
	}
	if owned == nil {
		owned = NewJournal()
	}

	files, bins, jsonByPath, blocks, jsonOrder, err := flattenArtifacts(desired)
	if err != nil {
		return nil, err
	}

	var changes []Change
	desiredKeys := make(map[string]bool)

	for _, f := range files {
		k := normFileKey(f.Path)
		desiredKeys[k] = true
		before, rerr := readFile(f.Path)
		exists := rerr == nil
		if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return nil, rerr
		}
		if exists && f.PreserveIfExists {
			continue
		}
		if exists && bytes.Equal(before, f.Content) {
			continue
		}
		kind := ChangeCreate
		ownedNew := true
		if exists {
			kind = ChangeUpdate
			if entry, ok := owned.Files[k]; ok {
				ownedNew = entry.OwnedNew
			} else {
				ownedNew = false
			}
		}
		changes = append(changes, Change{
			Path:     f.Path,
			Kind:     kind,
			Before:   before,
			After:    f.Content,
			Mode:     f.Mode,
			OwnedNew: ownedNew,
		})
	}

	for _, b := range bins {
		k := normFileKey(b.Dst)
		desiredKeys[k] = true
		srcPath := b.SrcPath
		if srcPath == "" {
			exe, eerr := os.Executable()
			if eerr != nil {
				return nil, fmt.Errorf("resolve executable: %w", eerr)
			}
			srcPath = exe
		}
		srcBytes, serr := os.ReadFile(srcPath)
		if serr != nil {
			return nil, fmt.Errorf("read source binary %s: %w", srcPath, serr)
		}
		before, rerr := readFile(b.Dst)
		exists := rerr == nil
		if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return nil, rerr
		}
		if exists && bytes.Equal(before, srcBytes) {
			continue
		}
		kind := ChangeCreate
		if exists {
			kind = ChangeUpdate
		}
		changes = append(changes, Change{
			Path:      b.Dst,
			Kind:      kind,
			Before:    before,
			After:     srcBytes,
			SrcBinary: srcPath,
			OwnedNew:  !exists || (owned.Files[k].OwnedNew),
		})
	}

	for _, k := range jsonOrder {
		entries := jsonByPath[k]
		p := entries[0].Path
		desiredKeys[k] = true
		before, rerr := readFile(p)
		exists := rerr == nil
		if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return nil, rerr
		}
		for _, e := range entries {
			if e.Precondition != nil {
				if perr := e.Precondition(before); perr != nil {
					return nil, perr
				}
			}
		}
		allVerified := exists && entries[0].edit == nil
		if allVerified {
			for _, e := range entries {
				ok, verr := verifyJSONEntry(before, e)
				if verr != nil || !ok || (e.IsArray && e.previous != nil) {
					allVerified = false
					break
				}
			}
		}
		if allVerified {
			continue
		}
		var after []byte
		var undo *BlockUndo
		var aerr error
		if edit := entries[0].edit; edit != nil {
			after, undo, aerr = edit(before, owned.Files[k], false)
		} else {
			after, aerr = applyJSONEntries(before, entries)
		}
		if aerr != nil {
			return nil, fmt.Errorf("patch %s: %w", p, aerr)
		}
		if exists && bytes.Equal(before, after) {
			continue
		}
		kind := ChangeCreate
		ownedNew := !exists
		if exists {
			kind = ChangeUpdate
			if entry, ok := owned.Files[k]; ok {
				ownedNew = entry.OwnedNew
			}
		}
		changes = append(changes, Change{
			Path:      p,
			Kind:      kind,
			Before:    before,
			After:     after,
			Mode:      0o600,
			OwnedNew:  ownedNew,
			BlockUndo: undo,
		})
	}

	for _, blk := range blocks {
		k := normFileKey(blk.Path)
		desiredKeys[k] = true
		before, rerr := readFile(blk.Path)
		exists := rerr == nil
		if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return nil, rerr
		}
		if blk.Precondition != nil && exists {
			if perr := blk.Precondition(before); perr != nil {
				return nil, perr
			}
		}

		base := before
		if exists {
			body, found, err := extractBlockBody(before, blk.Open, blk.Close)
			if err != nil {
				return nil, err
			}
			if found {
				if blk.Verify != nil {
					ok, verr := blk.Verify(body)
					if verr == nil && ok {
						continue
					}
					if verr != nil {
						return nil, verr
					}
				} else if string(body) == blk.Body {
					continue
				}
				if blk.Remove != nil {
					var undo *BlockUndo
					if prev, ok := owned.Files[k]; ok {
						undo = prev.BlockUndo
					}
					cleaned, rerr := blk.Remove(before, undo)
					if rerr != nil {
						return nil, rerr
					}
					base = cleaned
				}
			}
		}

		after, undo, serr := spliceBlock(base, blk)
		if serr != nil {
			return nil, serr
		}
		kind := ChangeCreate
		ownedNew := !exists
		if exists {
			kind = ChangeUpdate
			if prev, ok := owned.Files[k]; ok {
				ownedNew = prev.OwnedNew
			}
		}
		changes = append(changes, Change{
			Path:      blk.Path,
			Kind:      kind,
			Before:    before,
			After:     after,
			Mode:      0o600,
			OwnedNew:  ownedNew,
			BlockUndo: undo,
		})
	}

	var staleKeys []string
	for k := range owned.Files {
		if !desiredKeys[k] {
			staleKeys = append(staleKeys, k)
		}
	}
	sort.Strings(staleKeys)
	for _, k := range staleKeys {
		entry := owned.Files[k]
		p := pathutil.Abs(entry.Path)
		if inScope != nil && !inScope(p) {
			continue
		}
		before, rerr := readFile(p)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				continue
			}
			return nil, rerr
		}
		if entry.OwnedNew {
			changes = append(changes, Change{
				Path:   p,
				Kind:   ChangeDelete,
				Before: before,
			})
		}
	}

	return changes, nil
}

func Apply(ctx context.Context, changes []Change, j *Journal, journalPath pathutil.Abs) error {
	if j == nil {
		j = NewJournal()
	}
	dirty := false
	saveProgress := func(applyErr error) error {
		if !dirty || journalPath == "" {
			return applyErr
		}
		saveErr := SaveJournal(journalPath, j)
		if applyErr != nil {
			if saveErr != nil {
				return errors.Join(applyErr, saveErr)
			}
			return applyErr
		}
		return saveErr
	}

	for _, ch := range changes {
		if err := ctx.Err(); err != nil {
			return saveProgress(err)
		}
		switch ch.Kind {
		case ChangeCreate, ChangeUpdate:
			if ch.SrcBinary != "" {
				if err := copyBinaryAtomic(ch.SrcBinary, string(ch.Path)); err != nil {
					return saveProgress(err)
				}
			} else {
				if err := writeFileAtomic(string(ch.Path), ch.After, ch.Mode); err != nil {
					return saveProgress(err)
				}
			}
		case ChangeDelete:
			if err := guardNoSymlinkChain(string(ch.Path)); err != nil {
				return saveProgress(err)
			}
			if err := os.Remove(string(ch.Path)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return saveProgress(err)
			}
		}

		k := normFileKey(ch.Path)
		switch ch.Kind {
		case ChangeCreate, ChangeUpdate:
			j.Files[k] = JournalEntry{
				Path:       string(ch.Path),
				Kind:       ch.Kind.String(),
				BeforeHash: sha256HexIfNonEmpty(ch.Before, ch.OwnedNew),
				AfterHash:  sha256Hex(ch.After),
				OwnedNew:   ch.OwnedNew,
				BlockUndo:  ch.BlockUndo,
			}
		case ChangeDelete:
			delete(j.Files, k)
		}
		dirty = true
	}
	return saveProgress(nil)
}

func sha256HexIfNonEmpty(b []byte, ownedNew bool) string {
	if ownedNew && len(b) == 0 {
		return ""
	}
	return sha256Hex(b)
}

func extractBlockBody(raw []byte, openMarker, closeMarker string) ([]byte, bool, error) {
	s := string(raw)
	startIdx := strings.Index(s, openMarker)
	if startIdx < 0 {
		return nil, false, nil
	}
	lineStart := strings.LastIndex(s[:startIdx], "\n") + 1
	if strings.Trim(s[lineStart:startIdx], " ") != "" {
		return nil, true, fmt.Errorf("conflicting managed block: non-whitespace before %s", openMarker)
	}
	openEnd := strings.IndexByte(s[startIdx+len(openMarker):], '\n')
	if openEnd < 0 {
		return nil, true, fmt.Errorf("conflicting managed block: unterminated %s line", openMarker)
	}
	openTrailing := strings.TrimRight(s[startIdx+len(openMarker):startIdx+len(openMarker)+openEnd], "\r")
	if strings.Trim(openTrailing, " ") != "" {
		return nil, true, fmt.Errorf("conflicting managed block: trailing text after %s", openMarker)
	}
	bodyStart := startIdx + len(openMarker) + openEnd + 1

	endIdx := strings.Index(s[bodyStart:], closeMarker)
	if endIdx < 0 {
		return nil, true, fmt.Errorf("conflicting managed block: missing %s", closeMarker)
	}
	endAbs := bodyStart + endIdx
	closeLineStart := strings.LastIndex(s[:endAbs], "\n") + 1
	if closeLineStart < bodyStart {
		return nil, true, fmt.Errorf("conflicting managed block: %s on same line", closeMarker)
	}
	if strings.Trim(s[closeLineStart:endAbs], " ") != "" {
		return nil, true, fmt.Errorf("conflicting managed block: non-whitespace before %s", closeMarker)
	}
	afterClose := endAbs + len(closeMarker)
	closeLineEnd := strings.IndexByte(s[afterClose:], '\n')
	var closeTrailing string
	if closeLineEnd < 0 {
		closeTrailing = strings.TrimRight(s[afterClose:], "\r")
	} else {
		closeTrailing = strings.TrimRight(s[afterClose:afterClose+closeLineEnd], "\r")
	}
	if strings.Trim(closeTrailing, " ") != "" {
		return nil, true, fmt.Errorf("conflicting managed block: trailing text after %s", closeMarker)
	}
	return []byte(s[bodyStart:closeLineStart]), true, nil
}

func spliceBlock(before []byte, blk Block) ([]byte, *BlockUndo, error) {
	raw := string(before)
	newline := "\n"
	if strings.Contains(raw, "\r\n") {
		newline = "\r\n"
	}
	rendered := blk.Open + "\n" + strings.TrimRight(blk.Body, "\r\n") + "\n" + blk.Close + "\n"
	if newline == "\r\n" {
		rendered = strings.ReplaceAll(rendered, "\n", "\r\n")
	}

	if blk.Anchor == BlockAnchorReplaceEmptyArray {
		if m := emptyYAMLArrayIndex(raw); m.found {
			out := raw[:m.start] + rendered + raw[m.end:]
			return []byte(out), &BlockUndo{
				ReplacedEmptyArray: true,
				Replaced:           raw[m.start:m.end],
				HadTrailingNewline: m.hadTrailingNL,
			}, nil
		}
	}

	addedNL := len(raw) > 0 && !strings.HasSuffix(raw, "\n")
	prefix := raw
	if addedNL {
		prefix += newline
	}
	return []byte(prefix + rendered), &BlockUndo{AddedNewline: addedNL}, nil
}

type emptyArrayMatch struct {
	found         bool
	start         int
	end           int
	hadTrailingNL bool
}

func emptyYAMLArrayIndex(raw string) emptyArrayMatch {
	lines := strings.SplitAfter(raw, "\n")
	offset := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\r\n"))
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			offset += len(line)
			continue
		}
		if strings.ReplaceAll(trimmed, " ", "") == "[]" {
			rest := strings.Join(lines[i+1:], "")
			if strings.TrimSpace(rest) == "" {
				return emptyArrayMatch{
					found:         true,
					start:         offset,
					end:           offset + len(line),
					hadTrailingNL: strings.HasSuffix(line, "\n"),
				}
			}
		}
		return emptyArrayMatch{}
	}
	return emptyArrayMatch{}
}

func verifyJSONEntry(raw []byte, e JSONEntry) (bool, error) {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return false, err
	}
	var cur any = root
	for i, key := range e.Pointer {
		m, ok := cur.(map[string]any)
		if !ok || m == nil {
			return false, nil
		}
		next, exists := m[key]
		if !exists || next == nil {
			return false, nil
		}
		if i == len(e.Pointer)-1 {
			if e.IsArray {
				arr, ok := next.([]any)
				if !ok {
					return false, nil
				}
				for _, want := range e.ArrayItems {
					count := 0
					for _, got := range arr {
						if jsonDeepEqual(got, want) {
							count++
						}
					}
					if count != 1 {
						return false, nil
					}
				}
				return true, nil
			}
			obj, ok := next.(map[string]any)
			if !ok {
				return false, nil
			}
			for k, want := range e.Value {
				got, ok := obj[k]
				if !ok || !jsonDeepEqual(got, want) {
					return false, nil
				}
			}
			return true, nil
		}
		cur = next
	}
	return false, nil
}

func applyJSONEntries(before []byte, entries []JSONEntry) ([]byte, error) {
	root := make(map[string]any)
	if len(bytes.TrimSpace(before)) > 0 {
		if err := decodeUserSettings(before, &root); err != nil {
			return nil, err
		}
		if root == nil {
			return nil, errors.New("expected JSON object")
		}
	}

	for _, e := range entries {
		if len(e.Pointer) == 0 {
			continue
		}
		cur := root
		for i := 0; i < len(e.Pointer)-1; i++ {
			k := e.Pointer[i]
			next, exists := cur[k]
			if !exists || next == nil {
				child := make(map[string]any)
				cur[k] = child
				cur = child
				continue
			}
			m, ok := next.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid JSON configuration at %s", strings.Join(e.Pointer[:i+1], "."))
			}
			cur = m
		}
		lastKey := e.Pointer[len(e.Pointer)-1]
		if e.IsArray {
			var arr []any
			if existing, exists := cur[lastKey]; exists && existing != nil {
				a, ok := existing.([]any)
				if !ok {
					return nil, fmt.Errorf("invalid JSON array at %s", strings.Join(e.Pointer, "."))
				}
				arr = a
			}
			for i, item := range e.ArrayItems {
				found := false
				out := arr[:0]
				for _, v := range arr {
					if jsonDeepEqual(v, item) || (e.previous != nil && jsonDeepEqual(v, e.previous.ArrayItems[i])) {
						if found {
							continue
						}
						found, v = true, item
					}
					out = append(out, v)
				}
				arr = out
				if !found {
					arr = append(arr, item)
				}
			}
			cur[lastKey] = arr
		} else {
			var obj map[string]any
			if existing, exists := cur[lastKey]; exists && existing != nil {
				m, ok := existing.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("invalid JSON object at %s", strings.Join(e.Pointer, "."))
				}
				obj = m
			} else {
				obj = make(map[string]any)
			}
			for k, v := range e.Value {
				if old, exists := obj[k]; exists && !jsonDeepEqual(old, v) && (e.previous == nil || !jsonDeepEqual(old, e.previous.Value[k])) {
					return nil, fmt.Errorf("unmanaged configuration key %q", k)
				}
				obj[k] = v
			}
			cur[lastKey] = obj
		}
	}

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// JSON host settings may contain integer IDs outside float64's precision.
func decodeUserSettings(raw []byte, dst *map[string]any) error {
	if !json.Valid(raw) {
		return errors.New("invalid JSON configuration")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(dst)
}

func removeJSONEntries(raw []byte, entries []JSONEntry) ([]byte, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw, nil
	}
	var root map[string]any
	if err := decodeUserSettings(raw, &root); err != nil {
		return nil, err
	}
	if root == nil {
		return raw, nil
	}

	for _, e := range entries {
		if len(e.Pointer) == 0 {
			continue
		}
		parents := make([]map[string]any, 0, len(e.Pointer))
		cur := root
		missing := false
		for i := 0; i < len(e.Pointer)-1; i++ {
			parents = append(parents, cur)
			next, exists := cur[e.Pointer[i]]
			if !exists || next == nil {
				missing = true
				break
			}
			m, ok := next.(map[string]any)
			if !ok {
				missing = true
				break
			}
			cur = m
		}
		if missing {
			continue
		}
		parents = append(parents, cur)
		lastKey := e.Pointer[len(e.Pointer)-1]
		leaf, exists := cur[lastKey]
		if !exists || leaf == nil {
			continue
		}
		if e.IsArray {
			arr, ok := leaf.([]any)
			if !ok {
				continue
			}
			var filtered []any
			for _, v := range arr {
				matched := false
				for _, want := range e.ArrayItems {
					if jsonDeepEqual(v, want) {
						matched = true
						break
					}
				}
				if !matched {
					filtered = append(filtered, v)
				}
			}
			if len(filtered) == 0 {
				delete(cur, lastKey)
			} else {
				cur[lastKey] = filtered
			}
		} else {
			obj, ok := leaf.(map[string]any)
			if !ok {
				continue
			}
			for k, expected := range e.Value {
				if jsonDeepEqual(obj[k], expected) {
					delete(obj, k)
				}
			}
			if len(obj) == 0 {
				delete(cur, lastKey)
			}
		}
		for i := len(parents) - 2; i >= 0; i-- {
			if m, ok := parents[i][e.Pointer[i]].(map[string]any); ok && len(m) == 0 {
				delete(parents[i], e.Pointer[i])
			} else {
				break
			}
		}
	}

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func jsonDeepEqual(a, b any) bool {
	ab, aerr := json.Marshal(a)
	bb, berr := json.Marshal(b)
	if aerr != nil || berr != nil {
		return reflect.DeepEqual(a, b)
	}
	var av, bv any
	if json.Unmarshal(ab, &av) != nil || json.Unmarshal(bb, &bv) != nil {
		return bytes.Equal(ab, bb)
	}
	return reflect.DeepEqual(av, bv)
}
