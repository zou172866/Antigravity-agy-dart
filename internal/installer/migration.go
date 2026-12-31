package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agy-dart/internal/pathutil"
)

// A Node journal is evidence about a particular file, never a list of paths
// to edit. Only the host adapter's requested paths are considered here.
func withoutNodeBlock(l Layout, host TargetName, raw []byte, undo *BlockUndo) ([]byte, error) {
	exe := undo.Executable
	if exe == "" || (host != TargetDSH && host != TargetCodex) {
		return raw, nil
	}
	body, found, err := extractBlockBody(raw, managedBlockStart, managedBlockEnd)
	if err != nil || !found {
		return raw, err
	}
	if host == TargetCodex {
		expected := codexServers(exe, []string{filepath.Join(string(l.Runtime), "fast", "mcp-server.mjs")}, []string{filepath.Join(string(l.Runtime), "context", "server.js")})
		if strings.TrimRight(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n") == expected {
			return removeCodexBlock(raw, undo, false)
		}
	} else {
		rt := string(l.Runtime)
		if undo.Dedicated {
			rt = filepath.Join(string(l.Home), ".agy-dart", "dsh-runtime")
		}
		want := dshExpectedEntries(exe, rt, undo.MCPOnly != nil && *undo.MCPOnly, true)
		if got, ok := ParseYAMLBlock(string(body)); ok && DeepEqualYAML(got, want) {
			return removeDSHBlock(raw, undo)
		}
	}
	// The ordinary adapter still checks a possible Go block and refuses unknown changes.
	return raw, nil
}

type installPlan struct {
	changes      []Change
	journal      *Journal
	path         pathutil.Abs
	journalDirty bool
}

func planInstall(l Layout, t Target, opts Options) (installPlan, error) {
	var plan installPlan
	plan.path = journalPathFor(l, t.Name())
	j, err := LoadJournal(plan.path)
	if err != nil {
		return plan, err
	}
	plan.journal = j
	originals := map[pathutil.Abs][]byte{}
	read := func(p pathutil.Abs) ([]byte, error) {
		raw, err := readFileSafe(p)
		key := normFileKey(p)
		rec := j.Files[key]
		// A second host may reuse identical binaries without a file change.
		// Keep its own receipt even if the first host is later uninstalled.
		if err == nil && opts.Action == ActionInstall && (t.Name() == TargetCodex || t.Name() == TargetDSH) &&
			(p == l.Bin || p == l.ShimBin) && rec.AfterHash == "" {
			j.Files[key] = JournalEntry{Path: string(p), AfterHash: sha256Hex(raw)}
			plan.journalDirty = true
		}
		if err != nil || rec.NodeUndo == nil {
			return raw, err
		}
		originals[p] = raw
		return withoutNodeBlock(l, t.Name(), raw, rec.NodeUndo)
	}
	if err := t.Precondition(l, opts, read); err != nil {
		return plan, err
	}
	if t.Name() == TargetAgy && opts.MCPTopology == "" {
		opts.MCPTopology = detectMCPTopologyFromMCPConfig(l)
	}
	desired, err := targetDesired(t, l, opts)
	if err != nil {
		return plan, err
	}
	if t.Name() == TargetClaude {
		for i, a := range desired {
			e, ok := a.(JSONEntry)
			if !ok {
				continue
			}
			u := j.Files[normFileKey(e.Path)].NodeUndo
			if u == nil {
				continue
			}
			exe := u.Executable
			if len(u.Edits) > 0 {
				exe = u.Edits[0].Executable
			}
			if exe == "" {
				continue
			}
			for _, prev := range claudeEntries(l, exe, exe, "", true) {
				if e.Path == prev.Path && slices.Equal(e.Pointer, prev.Pointer) {
					e.previous = &prev
					desired[i] = e
					break
				}
			}
		}
	}
	plan.changes, err = diffWithScope(desired, j, read, func(p pathutil.Abs) bool {
		// DSH profiles share the same runtime and journal. Installing a second
		// profile does not retire the first profile's patch or its native plugin.
		// A different host may still launch the shared shim. The last uninstall removes it.
		return t.Name() != TargetDSH && normFileKey(p) != normFileKey(l.ShimBin) && pathInTargetScope(l, t.Name(), p)
	})
	for i := range plan.changes {
		ch := &plan.changes[i]
		if raw, ok := originals[ch.Path]; ok {
			// Restore the actual pre-upgrade bytes for rollback, not the intermediate view.
			ch.Before = raw
			rec := j.Files[normFileKey(ch.Path)]
			ch.OwnedNew = rec.NodeBefore == "" && rec.NodeAfter == sha256Hex(raw)
		}
	}
	return plan, err
}

// Roll back only files successfully written by this operation. Keep the
// ordinary Apply partial-progress contract for non-install callers.
func applyPlans(ctx context.Context, plans []installPlan) (err error) {
	var undo []Change
	defer func() {
		if err == nil {
			return
		}
		for i := len(undo) - 1; i >= 0; i-- {
			ch := undo[i]
			restore := Change{Kind: ChangeUpdate, Path: ch.Path, After: ch.Before, Mode: ch.Mode}
			if ch.Kind == ChangeCreate {
				restore.Kind = ChangeDelete
			}
			err = errors.Join(err, Apply(context.WithoutCancel(ctx), []Change{restore}, nil, ""))
		}
	}()
	for _, p := range plans {
		if len(p.changes) == 0 && !p.journalDirty {
			continue
		}
		before, e := readFileSafe(p.path)
		kind := ChangeUpdate
		if errors.Is(e, os.ErrNotExist) {
			kind = ChangeCreate
		} else if e != nil {
			return e
		}
		for _, ch := range p.changes {
			if stat, e := os.Stat(string(ch.Path)); e == nil {
				ch.Mode = stat.Mode().Perm()
			} else if !errors.Is(e, os.ErrNotExist) {
				return e
			}
			if e := Apply(ctx, []Change{ch}, p.journal, ""); e != nil {
				return fmt.Errorf("install %s: %w", ch.Path, e)
			}
			undo = append(undo, ch)
		}
		if e := SaveJournal(p.path, p.journal); e != nil {
			return e
		}
		undo = append(undo, Change{Path: p.path, Kind: kind, Before: before, Mode: 0600})
	}
	return nil
}
