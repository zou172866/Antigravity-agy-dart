package installer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/update"
)

const mcpUpdateInterval = 30 * time.Minute

type mcpUpdater struct {
	env      config.Env
	layout   Layout
	exe      string
	original os.FileInfo
	shared   bool
}

// StartMCPUpdates is independent of the dashboard and of client session data.
// Cancel network work on EOF, but let the installer finish or roll back before exit.
func StartMCPUpdates(env config.Env, exe string) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		u := newMCPUpdater(env, exe)
		if u == nil {
			return
		}
		for !u.check(ctx) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(mcpUpdateInterval):
			}
		}
	}()
	return func() { cancel(); <-done }
}

func newMCPUpdater(env config.Env, exe string) *mcpUpdater {
	l, err := ResolveLayout(env, Options{})
	if err != nil || !filepath.IsAbs(exe) || !filepath.IsAbs(env.Home()) {
		return nil
	}
	shared := normFileKey(pathutil.Abs(exe)) == normFileKey(l.Bin)
	if shared {
		// Never adopt an unrelated installation merely because it uses MCP.
		if !ownsMCPBinary(l, TargetCodex) && !ownsMCPBinary(l, TargetDSH) {
			return nil
		}
	} else {
		// Standalone Codex installs keep a private profile beside bin[/version].
		root := filepath.Dir(string(l.Home))
		if filepath.Base(root) != "agy-dart-codex" || filepath.Base(string(l.Home)) != "profile" ||
			filepath.Base(exe) != binaryFileName() || !isWithinRoot(pathutil.Abs(exe), pathutil.Abs(filepath.Join(root, "bin"))) {
			return nil
		}
	}
	info, err := os.Stat(exe)
	if err != nil || !info.Mode().IsRegular() || guardNoSymlinkChain(exe) != nil {
		return nil
	}
	return &mcpUpdater{env: env, layout: l, exe: exe, original: info, shared: shared}
}

func ownsMCPBinary(l Layout, host TargetName) bool {
	j, err := LoadJournal(journalPathFor(l, host))
	return err == nil && j.Files[normFileKey(l.Bin)].AfterHash != ""
}

func (u *mcpUpdater) enabled() bool {
	// A relative override can resolve against an untrusted client workspace.
	if p, _ := u.env.Lookup("AGY_DART_CONFIG_PATH"); p != "" && !filepath.IsAbs(p) {
		return false
	}
	cfg := config.Load(u.env)
	// Only eligible MCP installations default to on. Keep explicit settings
	// and the dashboard's independent opt-in default.
	install := cfg.SourceOf("autoUpdateInstall") == config.SourceDefault || cfg.AutoUpdateInstall
	info, err := os.Stat(u.exe)
	return err == nil && os.SameFile(u.original, info) && cfg.ConfigError == "" && cfg.AutoUpdateCheck && install
}

func (u *mcpUpdater) check(ctx context.Context, opts ...update.Option) bool {
	if ctx.Err() != nil || !u.enabled() {
		return false
	}
	state := filepath.Join(string(u.layout.Home), ".agy-dart", "mcp-update.json")
	lock, err := AcquireTargetsLock(pathutil.Abs(state+".lock"), LockOptions{Action: "mcp-update"})
	if err != nil {
		return false
	}
	defer lock.Release()
	if st, err := os.Stat(state); err == nil && time.Since(st.ModTime()) < mcpUpdateInterval {
		return false
	}
	c := update.NewCoordinator(append(opts, update.WithExecutablePath(u.exe), update.WithLang(config.Load(u.env).UILang),
		update.WithInstaller(func(_ string, data []byte) error { return u.install(ctx, data) }))...)
	installed := c.TryAutomatic(ctx, u.enabled)
	if ctx.Err() == nil || installed {
		s := c.State()
		s.LastError = "" // Network errors can include private proxy details.
		if b, err := json.Marshal(s); err == nil {
			_ = writeFileAtomic(state, b, 0600)
		}
	}
	return installed
}

func (u *mcpUpdater) install(ctx context.Context, data []byte) error {
	if ctx.Err() != nil || !u.enabled() {
		return errors.New("MCP update cancelled")
	}
	if !u.shared {
		return writeFileAtomic(u.exe, data, 0755)
	}

	// Unpack the signed release's own launcher and DSH bridge in a private
	// home. Never run install against the user's Codex or DSH configuration.
	dir, err := os.MkdirTemp("", "agy-dart-mcp-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	stage := filepath.Join(dir, binaryFileName())
	if err := os.WriteFile(stage, data, 0700); err != nil {
		return err
	}
	res, err := proc.Run(ctx, proc.Spec{
		Path: stage, Args: []string{"install", "--target", "dsh", "--no-sync-hosts"},
		Dir: dir, Env: []string{"HOME=" + dir, "USERPROFILE=" + dir, "TEMP=" + dir, "TMP=" + dir}, Timeout: time.Minute,
	})
	if err != nil || res.ExitCode != 0 {
		return errors.New("MCP update staging failed")
	}
	staged, err := ResolveLayout(config.MapEnv{HomeDir: dir}, Options{})
	if err != nil {
		return err
	}

	lock, err := AcquireTargetsLock(lockPathFor(u.layout), LockOptions{Action: "mcp-update"})
	if err != nil {
		return err
	}
	defer lock.Release()
	if !u.enabled() {
		return errors.New("MCP installation changed or update disabled")
	}
	return refreshMCPRuntime(ctx, u.layout, staged)
}

// Only previously managed runtime files are eligible. Never infer a profile,
// add a missing adapter to MCP-only installs, or overwrite a local edit.
func refreshMCPRuntime(ctx context.Context, l, staged Layout) error {
	var plans []installPlan
	for _, host := range []TargetName{TargetCodex, TargetDSH} {
		p := journalPathFor(l, host)
		j, err := LoadJournal(p)
		if err != nil {
			return err
		}
		plans = append(plans, installPlan{journal: j, path: p})
	}
	for _, rel := range []string{
		filepath.Join("bin", binaryFileName()),
		filepath.Join("bin", shimBinaryFileName()),
		filepath.Join("dsh", "plugin.mjs"),
	} {
		dst := pathutil.Abs(filepath.Join(string(l.Runtime), rel))
		key := normFileKey(dst)
		var owners []*installPlan
		for i := range plans {
			if plans[i].journal.Files[key].AfterHash != "" {
				owners = append(owners, &plans[i])
			}
		}
		if len(owners) == 0 && dst != l.Bin {
			continue
		}
		before, err := readFileSafe(dst)
		if err != nil {
			return err
		}
		hash := sha256Hex(before)
		if !slices.ContainsFunc(owners, func(p *installPlan) bool { return p.journal.Files[key].AfterHash == hash }) {
			return errors.New("MCP runtime is unmanaged or modified")
		}
		after, err := readFileSafe(pathutil.Abs(filepath.Join(string(staged.Runtime), rel)))
		if err != nil {
			return err
		}
		next := sha256Hex(after)
		if hash == next {
			continue
		}
		// Write the shared file once. Save every owner's receipt in the same transaction.
		p := owners[0]
		p.changes = append(p.changes, Change{Kind: ChangeUpdate, Path: dst, Before: before, After: after, OwnedNew: p.journal.Files[key].OwnedNew})
		for _, other := range owners[1:] {
			rec := other.journal.Files[key]
			rec.BeforeHash, rec.AfterHash = hash, next
			other.journal.Files[key] = rec
			other.journalDirty = true
		}
	}
	return applyPlans(ctx, plans)
}
