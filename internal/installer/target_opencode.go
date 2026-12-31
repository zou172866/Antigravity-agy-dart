package installer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	agydart "agy-dart"
	"agy-dart/internal/pathutil"
)

type openCodeTarget struct{}

func (openCodeTarget) Name() TargetName { return TargetOpenCode }

func openCodeDir(l Layout) pathutil.Abs {
	return pathutil.Abs(filepath.Join(string(l.Home), ".config", "opencode"))
}

func (openCodeTarget) Detect(l Layout) bool {
	st, err := os.Stat(string(openCodeDir(l)))
	return err == nil && st.IsDir()
}

func (openCodeTarget) Precondition(l Layout, _ Options, _ func(pathutil.Abs) ([]byte, error)) error {
	return guardNoSymlinkChain(string(openCodeDir(l)))
}

func (t openCodeTarget) Desired(l Layout, o Options) []Artifact {
	out, _ := t.desiredChecked(l, o)
	return out
}

func (t openCodeTarget) desiredChecked(l Layout, o Options) ([]Artifact, error) {
	j, err := LoadJournal(journalPathFor(l, t.Name()))
	if err != nil {
		return nil, err
	}
	path := func(names ...string) pathutil.Abs {
		return pathutil.Abs(filepath.Join(string(openCodeDir(l)), filepath.Join(names...)))
	}
	cfg, jsonc := path("opencode.json"), path("opencode.jsonc")
	// Remember which file we installed into, even if the user creates its sibling.
	if j.Files[normFileKey(jsonc)].Path != "" {
		cfg = jsonc
	} else if j.Files[normFileKey(cfg)].Path == "" {
		if _, err := os.Lstat(string(jsonc)); err == nil {
			cfg = jsonc
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	out, exe, alternate := mcpBinaries(l.Bin, o)
	out = append(out, JSONEntry{Path: cfg, edit: openCodeServers(exe, alternate)},
		Tree{Dst: path("skills", "agy-dart"), Src: agydart.Bundle(), SrcPrefix: "skills/agy-dart"})
	// OpenCode discovers global .js plugins automatically. This leaves the
	// user's ordered plugins array and plugin disable rules alone.
	plugin := path("plugins", "agy-dart.js")
	mcpOnly := o.MCPOnly
	if o.Action != ActionInstall && j.Files[normFileKey(cfg)].Path != "" {
		mcpOnly = j.Files[normFileKey(plugin)].Path == ""
	}
	if !mcpOnly {
		body, err := fs.ReadFile(agydart.Bundle(), "opencode/agy-dart.js")
		if err != nil {
			return nil, err
		}
		out = append(out, File{Path: plugin, Content: body, Mode: 0o644})
	}
	// A skill or bridge may have been edited by its owner, including before
	// switching to --mcp-only. Do not replace or retire those files silently.
	files, _, _, _, _, err := flattenArtifacts(out)
	if err != nil {
		return nil, err
	}
	if mcpOnly && j.Files[normFileKey(plugin)].Path != "" {
		files = append(files, File{Path: plugin})
	}
	for _, f := range files {
		if !isWithinRoot(f.Path, openCodeDir(l)) {
			continue
		}
		existing, err := readFileSafe(f.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if j.Files[normFileKey(f.Path)].AfterHash != sha256Hex(existing) {
			return nil, fmt.Errorf("unmanaged or edited OpenCode file %s", f.Path)
		}
	}
	return out, nil
}

func openCodeServers(exe, alternate string) func([]byte, JournalEntry, bool) ([]byte, *BlockUndo, error) {
	return func(raw []byte, rec JournalEntry, remove bool) ([]byte, *BlockUndo, error) {
		if len(bytes.TrimSpace(raw)) == 0 {
			if remove {
				return raw, nil, nil
			}
			raw = []byte("{}\n")
		}
		undo := rec.BlockUndo
		if undo == nil {
			undo = &BlockUndo{}
		}
		var err error
		for _, name := range []string{"fast", "context"} {
			entry := func(bin string) map[string]any {
				return map[string]any{"type": "local", "command": []string{bin, "mcp", name}, "protocol": "legacy", "codemode": false}
			}
			key := "agy_dart_" + name
			raw, err = editServer(raw, []string{"mcp", "servers", key}, undo, remove, func(current []byte) ([]byte, error) {
				var old any
				if len(current) > 0 {
					if err := json.Unmarshal(current, &old); err != nil {
						return nil, err
					}
					if rec.Path == "" || (!jsonDeepEqual(old, entry(exe)) && !jsonDeepEqual(old, entry(alternate))) {
						return nil, fmt.Errorf("unmanaged or edited OpenCode server %q", key)
					}
					if remove {
						return nil, nil
					}
					if jsonDeepEqual(old, entry(exe)) {
						return current, nil
					}
				}
				if remove {
					return nil, nil
				}
				return json.Marshal(entry(exe))
			})
			if err != nil {
				return nil, nil, err
			}
		}
		return raw, undo, nil
	}
}
