package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"agy-dart/internal/buildinfo"
	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
)

type Action string

const (
	ActionInstall     Action = "install"
	ActionUninstall   Action = "uninstall"
	ActionDoctor      Action = "doctor"
	ActionStatus      Action = "status"
	ActionMode        Action = "mode"
	ActionToolLoading Action = "tool-loading"
)

type Options struct {
	Action       Action
	Targets      []TargetName
	Profile      string
	MCPOnly      bool
	Mode         ReadMode
	ToolLoading  ToolLoading
	Project      pathutil.Abs
	JSON         bool
	Purge        bool
	SourceBinary string
	ProbePID     func(int) bool
}

type Layout struct {
	Home       pathutil.Abs
	PluginRoot pathutil.Abs
	Runtime    pathutil.Abs
	Bin        pathutil.Abs
	PluginBin  pathutil.Abs
}

type Target interface {
	Name() TargetName
	Detect(l Layout) bool
	Precondition(l Layout, o Options, readFile func(pathutil.Abs) ([]byte, error)) error
	Desired(l Layout, o Options) []Artifact
}

type Result struct {
	OK          bool         `json:"ok"`
	Action      Action       `json:"action"`
	Targets     []TargetName `json:"targets"`
	Changed     int          `json:"changed"`
	Mode        ReadMode     `json:"mode,omitempty"`
	ToolLoading ToolLoading  `json:"toolLoading,omitempty"`
	PluginRoot  string       `json:"pluginRoot,omitempty"`
	Runtime     string       `json:"runtime,omitempty"`
}

type TargetReport struct {
	Target   TargetName `json:"target"`
	Detected bool       `json:"detected"`
	State    string     `json:"state"`
	Drifted  []string   `json:"drifted,omitempty"`
	Error    string     `json:"error,omitempty"`
}

type DoctorReport struct {
	OK          bool           `json:"ok"`
	Version     string         `json:"version"`
	Mode        ReadMode       `json:"mode,omitempty"`
	ToolLoading ToolLoading    `json:"toolLoading,omitempty"`
	CutoffBytes int            `json:"cutoffBytes,omitempty"`
	DBIntegrity string         `json:"dbIntegrity,omitempty"`
	Targets     []TargetReport `json:"targets"`
}

type StatusReport struct {
	OK          bool           `json:"ok"`
	Version     string         `json:"version"`
	Mode        ReadMode       `json:"mode,omitempty"`
	ToolLoading ToolLoading    `json:"toolLoading,omitempty"`
	PluginRoot  string         `json:"pluginRoot"`
	Runtime     string         `json:"runtime"`
	Targets     []TargetReport `json:"targets"`
}

type modeSpec struct {
	cutoffBytes int
	readHook    bool
}

var modeSpecs = map[ReadMode]modeSpec{
	ModeStrict8k:   {cutoffBytes: 8192, readHook: true},
	ModeBalanced16: {cutoffBytes: 16384, readHook: true},
	ModeFast32k:    {cutoffBytes: 32768, readHook: true},
	ModeHost45k:    {cutoffBytes: 46080, readHook: true},
	ModeNoReadHook: {cutoffBytes: 46080, readHook: false},
}

func binaryFileName() string {
	if runtime.GOOS == "windows" {
		return "agy-dart.exe"
	}
	return "agy-dart"
}

func allTargets() []Target {
	return []Target{
		agyTarget{},
		claudeTarget{},
		codexTarget{},
		dshTarget{},
	}
}

func targetByName(name TargetName) (Target, bool) {
	for _, t := range allTargets() {
		if t.Name() == name {
			return t, true
		}
	}
	return nil, false
}

func NormalizeToolLoading(raw string) ToolLoading {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fast-eager", "fast_eager", "fasteager", "hybrid", "default":
		return ToolLoadingFastEager
	case "lazy", "on-demand", "ondemand":
		return ToolLoadingLazy
	case "eager", "all-eager", "alleager", "all":
		return ToolLoadingEager
	default:
		return ""
	}
}

func ResolveLayout(env config.Env, opts Options) (Layout, error) {
	if env == nil {
		env = config.OSEnv()
	}
	homeStr := env.Home()
	if homeStr == "" {
		return Layout{}, errors.New("installer: cannot determine home directory")
	}
	home, err := pathutil.Resolve("", homeStr)
	if err != nil {
		return Layout{}, err
	}

	var pluginRoot pathutil.Abs
	if opts.Project != "" {
		proj, err := pathutil.Resolve(env.Cwd(), string(opts.Project))
		if err != nil {
			return Layout{}, err
		}
		pluginRoot = pathutil.Abs(filepath.Join(string(proj), ".agents", "plugins", "agy-dart"))
	} else {
		pluginRoot = pathutil.Abs(filepath.Join(string(home), ".gemini", "config", "plugins", "agy-dart"))
	}

	rt := pathutil.Abs(filepath.Join(string(home), ".agy-dart", "runtime"))
	bin := pathutil.Abs(filepath.Join(string(rt), "bin", binaryFileName()))
	pluginBin := pathutil.Abs(filepath.Join(string(pluginRoot), "bin", binaryFileName()))

	return Layout{
		Home:       home,
		PluginRoot: pluginRoot,
		Runtime:    rt,
		Bin:        bin,
		PluginBin:  pluginBin,
	}, nil
}

func resolveSelectedTargets(l Layout, raw []TargetName, detectOnlyForAll bool) ([]Target, error) {
	if len(raw) == 0 {
		return []Target{agyTarget{}}, nil
	}
	seen := make(map[TargetName]bool)
	var out []Target
	for _, name := range raw {
		if name == TargetAll {
			for _, t := range allTargets() {
				if detectOnlyForAll && t.Name() != TargetAgy && !t.Detect(l) {
					continue
				}
				if !seen[t.Name()] {
					seen[t.Name()] = true
					out = append(out, t)
				}
			}
			continue
		}
		t, ok := targetByName(name)
		if !ok {
			return nil, fmt.Errorf("unknown target %q (expected agy, claude, codex, dsh, or all)", name)
		}
		if !seen[t.Name()] {
			seen[t.Name()] = true
			out = append(out, t)
		}
	}
	return out, nil
}

func journalPathFor(l Layout, name TargetName) pathutil.Abs {
	return pathutil.Abs(filepath.Join(string(l.Home), ".agy-dart", string(name)+"-install.json"))
}

func lockPathFor(l Layout) pathutil.Abs {
	return pathutil.Abs(filepath.Join(string(l.Home), ".agy-dart", "targets.lock"))
}

func acquireLockForLayout(l Layout, opts Options) (*LockHandle, error) {
	names := make([]string, len(opts.Targets))
	for i, t := range opts.Targets {
		names[i] = string(t)
	}
	return AcquireTargetsLock(lockPathFor(l), LockOptions{
		Action:   string(opts.Action),
		Targets:  names,
		ProbePID: opts.ProbePID,
	})
}

func validateOptions(opts *Options) error {
	if opts.Mode != "" {
		if _, ok := modeSpecs[opts.Mode]; !ok {
			return fmt.Errorf("invalid mode %q (expected host-45k, fast-32k, balanced-16k, strict-8k, or no-read-hook)", opts.Mode)
		}
		if opts.Project != "" && (opts.Mode == ModeStrict8k || opts.Mode == ModeBalanced16 || opts.Mode == ModeFast32k) {
			return fmt.Errorf("cannot apply cutoff-changing mode %q with --project: project installs share the global SQLite read cutoff", opts.Mode)
		}
	}
	if opts.ToolLoading != "" {
		norm := NormalizeToolLoading(string(opts.ToolLoading))
		if norm == "" {
			return fmt.Errorf("invalid tool-loading %q (expected fast-eager, lazy, or eager)", opts.ToolLoading)
		}
		opts.ToolLoading = norm
	}
	return nil
}

func Install(ctx context.Context, env config.Env, opts Options) (Result, error) {
	opts.Action = ActionInstall
	if err := validateOptions(&opts); err != nil {
		return Result{}, err
	}
	l, err := ResolveLayout(env, opts)
	if err != nil {
		return Result{}, err
	}
	targets, err := resolveSelectedTargets(l, opts.Targets, true)
	if err != nil {
		return Result{}, err
	}

	lock, err := acquireLockForLayout(l, opts)
	if err != nil {
		return Result{}, err
	}
	defer lock.Release()

	for _, t := range targets {
		if err := t.Precondition(l, opts, readFileSafe); err != nil {
			return Result{}, err
		}
	}

	totalChanged := 0
	var appliedNames []TargetName
	for _, t := range targets {
		jPath := journalPathFor(l, t.Name())
		j, err := LoadJournal(jPath)
		if err != nil {
			return Result{}, err
		}
		desired := t.Desired(l, opts)
		changes, err := Diff(desired, j, readFileSafe)
		if err != nil {
			return Result{}, err
		}
		if err := Apply(ctx, changes, j, jPath); err != nil {
			return Result{}, err
		}
		totalChanged += len(changes)
		appliedNames = append(appliedNames, t.Name())
	}

	if opts.Mode != "" && opts.Project == "" {
		if err := persistGlobalModeCutoff(env, opts.Mode); err != nil {
			return Result{}, err
		}
	}

	return Result{
		OK:          true,
		Action:      ActionInstall,
		Targets:     appliedNames,
		Changed:     totalChanged,
		Mode:        opts.Mode,
		ToolLoading: opts.ToolLoading,
		PluginRoot:  string(l.PluginRoot),
		Runtime:     string(l.Runtime),
	}, nil
}

func Uninstall(ctx context.Context, env config.Env, opts Options) (Result, error) {
	opts.Action = ActionUninstall
	l, err := ResolveLayout(env, opts)
	if err != nil {
		return Result{}, err
	}
	targets, err := resolveSelectedTargets(l, opts.Targets, false)
	if err != nil {
		return Result{}, err
	}

	lock, err := acquireLockForLayout(l, opts)
	if err != nil {
		return Result{}, err
	}
	defer lock.Release()

	totalChanged := 0
	var removedNames []TargetName
	for _, t := range targets {
		n, err := uninstallTarget(ctx, l, t, opts)
		if err != nil {
			return Result{}, err
		}
		totalChanged += n
		removedNames = append(removedNames, t.Name())
	}

	cleanupSharedRuntimeIfUnused(l)

	return Result{
		OK:         true,
		Action:     ActionUninstall,
		Targets:    removedNames,
		Changed:    totalChanged,
		PluginRoot: string(l.PluginRoot),
		Runtime:    string(l.Runtime),
	}, nil
}

func uninstallTarget(ctx context.Context, l Layout, t Target, opts Options) (int, error) {
	jPath := journalPathFor(l, t.Name())
	j, err := LoadJournal(jPath)
	if err != nil {
		return 0, err
	}

	desired := t.Desired(l, opts)
	_, _, jsonByPath, blocks, jsonOrder, err := flattenArtifacts(desired)
	if err != nil {
		return 0, err
	}

	var changes []Change
	handledKeys := make(map[string]bool)

	for _, k := range jsonOrder {
		handledKeys[k] = true
		entries := jsonByPath[k]
		p := entries[0].Path
		before, rerr := readFileSafe(p)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				continue
			}
			return 0, rerr
		}
		after, err := removeJSONEntries(before, entries)
		if err != nil {
			return 0, err
		}
		entry, hasRec := j.Files[k]
		if hasRec && entry.OwnedNew && isEmptyJSONObject(after) {
			changes = append(changes, Change{Path: p, Kind: ChangeDelete, Before: before})
		} else if string(after) != string(before) {
			changes = append(changes, Change{Path: p, Kind: ChangeUpdate, Before: before, After: after, Mode: 0o600})
		}
	}

	for _, blk := range blocks {
		k := normFileKey(blk.Path)
		handledKeys[k] = true
		before, rerr := readFileSafe(blk.Path)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				continue
			}
			return 0, rerr
		}
		if blk.Remove != nil {
			var undo *BlockUndo
			if rec, ok := j.Files[k]; ok {
				undo = rec.BlockUndo
			}
			after, err := blk.Remove(before, undo)
			if err != nil {
				return 0, err
			}
			entry, hasRec := j.Files[k]
			if hasRec && entry.OwnedNew && strings.TrimSpace(string(after)) == "" {
				changes = append(changes, Change{Path: blk.Path, Kind: ChangeDelete, Before: before})
			} else if string(after) != string(before) {
				changes = append(changes, Change{Path: blk.Path, Kind: ChangeUpdate, Before: before, After: after, Mode: 0o600})
			}
		}
	}

	var keys []string
	for k := range j.Files {
		if !handledKeys[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		entry := j.Files[k]
		if !entry.OwnedNew {
			continue
		}
		p := pathutil.Abs(entry.Path)
		if !opts.Purge && strings.HasSuffix(strings.ToLower(string(p)), ".local.md") {
			continue
		}
		if normFileKey(p) == normFileKey(l.Bin) {
			continue
		}
		if _, rerr := os.Lstat(string(p)); rerr == nil {
			changes = append(changes, Change{Path: p, Kind: ChangeDelete})
		}
	}

	if err := Apply(ctx, changes, j, ""); err != nil {
		return 0, err
	}
	_ = os.Remove(string(jPath))

	for _, ch := range changes {
		if ch.Kind == ChangeDelete {
			pruneEmptyParents(filepath.Dir(string(ch.Path)), string(l.Home))
		}
	}
	return len(changes), nil
}

func isEmptyJSONObject(raw []byte) bool {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return false
	}
	return len(m) == 0
}

func pruneEmptyParents(dir, stopAt string) {
	stopClean := filepath.Clean(stopAt)
	for cur := filepath.Clean(dir); cur != stopClean && cur != filepath.Dir(cur); cur = filepath.Dir(cur) {
		ents, err := os.ReadDir(cur)
		if err != nil || len(ents) > 0 {
			break
		}
		if err := os.Remove(cur); err != nil {
			break
		}
	}
}

func cleanupSharedRuntimeIfUnused(l Layout) {
	for _, host := range []TargetName{TargetClaude, TargetCodex, TargetDSH} {
		if _, err := os.Stat(string(journalPathFor(l, host))); err == nil {
			return
		}
	}
	_ = os.Remove(string(l.Bin))
	_ = os.Remove(filepath.Join(string(l.Runtime), "dsh", "plugin.mjs"))
	pruneEmptyParents(filepath.Dir(string(l.Bin)), string(l.Home))
	pruneEmptyParents(filepath.Join(string(l.Runtime), "dsh"), string(l.Home))
}

func persistGlobalModeCutoff(env config.Env, mode ReadMode) error {
	spec, ok := modeSpecs[mode]
	if !ok {
		return fmt.Errorf("unknown mode %q", mode)
	}
	cfg := config.Load(env)
	if cfg.DBPath == "" {
		return nil
	}
	dbPath, err := pathutil.Resolve("", cfg.DBPath)
	if err != nil {
		return err
	}
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyCutoffGlobal(), spec.cutoffBytes)
	})
}

func SetMode(ctx context.Context, env config.Env, opts Options) (Result, error) {
	if opts.Mode == "" {
		return Result{}, errors.New("mode is required")
	}
	opts.Action = ActionMode
	opts.Targets = []TargetName{TargetAgy}
	if opts.ToolLoading == "" {
		if l, err := ResolveLayout(env, opts); err == nil {
			if detected, ok := detectToolLoadingFromMCPConfig(l); ok {
				opts.ToolLoading = detected
			}
		}
	}
	res, err := Install(ctx, env, opts)
	if err != nil {
		return Result{}, err
	}
	res.Action = ActionMode
	return res, nil
}

func SetToolLoading(ctx context.Context, env config.Env, opts Options) (Result, error) {
	if opts.ToolLoading == "" {
		return Result{}, errors.New("tool-loading mode is required")
	}
	opts.Action = ActionToolLoading
	opts.Targets = []TargetName{TargetAgy}
	if opts.Mode == "" {
		if l, err := ResolveLayout(env, opts); err == nil {
			if detected, ok := detectModeFromHooks(l); ok {
				opts.Mode = detected
			}
		}
	}
	res, err := Install(ctx, env, opts)
	if err != nil {
		return Result{}, err
	}
	res.Action = ActionToolLoading
	return res, nil
}

func detectModeFromHooks(l Layout) (ReadMode, bool) {
	raw, err := readFileSafe(pathutil.Abs(filepath.Join(string(l.PluginRoot), "hooks.json")))
	if err != nil {
		return "", false
	}
	var doc struct {
		Lifecycle struct {
			PreToolUse []struct {
				Matcher string `json:"matcher"`
			} `json:"PreToolUse"`
		} `json:"agy-dart-lifecycle"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", false
	}
	if len(doc.Lifecycle.PreToolUse) == 0 {
		return "", false
	}
	if doc.Lifecycle.PreToolUse[0].Matcher == "run_command" {
		return ModeNoReadHook, true
	}
	return ModeHost45k, true
}

func detectToolLoadingFromMCPConfig(l Layout) (ToolLoading, bool) {
	raw, err := readFileSafe(pathutil.Abs(filepath.Join(string(l.PluginRoot), "mcp_config.json")))
	if err != nil {
		return "", false
	}
	var doc struct {
		MCPServers struct {
			Fast struct {
				Tools map[string]struct {
					Eager bool `json:"eager"`
				} `json:"tools"`
			} `json:"fast"`
			Context struct {
				Tools map[string]struct {
					Eager bool `json:"eager"`
				} `json:"tools"`
			} `json:"context"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", false
	}
	fastEager := false
	for _, t := range doc.MCPServers.Fast.Tools {
		if t.Eager {
			fastEager = true
			break
		}
	}
	ctxEager := false
	for _, t := range doc.MCPServers.Context.Tools {
		if t.Eager {
			ctxEager = true
			break
		}
	}
	switch {
	case fastEager && ctxEager:
		return ToolLoadingEager, true
	case fastEager:
		return ToolLoadingFastEager, true
	default:
		return ToolLoadingLazy, true
	}
}

func modeFromCutoff(cutoff int) ReadMode {
	switch cutoff {
	case 8192:
		return ModeStrict8k
	case 16384:
		return ModeBalanced16
	case 32768:
		return ModeFast32k
	default:
		return ModeHost45k
	}
}

func inspectTarget(l Layout, t Target, opts Options) TargetReport {
	rep := TargetReport{
		Target:   t.Name(),
		Detected: t.Detect(l),
	}
	if err := t.Precondition(l, opts, readFileSafe); err != nil {
		rep.State = "conflict"
		rep.Error = err.Error()
		return rep
	}
	j, err := LoadJournal(journalPathFor(l, t.Name()))
	if err != nil {
		rep.State = "conflict"
		rep.Error = err.Error()
		return rep
	}
	desired := t.Desired(l, opts)
	changes, err := Diff(desired, j, readFileSafe)
	if err != nil {
		rep.State = "conflict"
		rep.Error = err.Error()
		return rep
	}
	if len(changes) == 0 {
		rep.State = "installed"
		return rep
	}
	allCreate := true
	for _, c := range changes {
		if c.Kind != ChangeCreate {
			allCreate = false
		}
		rep.Drifted = append(rep.Drifted, string(c.Path))
	}
	if allCreate && len(j.Files) == 0 {
		rep.State = "missing"
	} else {
		rep.State = "drifted"
	}
	return rep
}

func Doctor(_ context.Context, env config.Env, opts Options) (DoctorReport, error) {
	if err := validateOptions(&opts); err != nil {
		return DoctorReport{}, err
	}
	l, err := ResolveLayout(env, opts)
	if err != nil {
		return DoctorReport{}, err
	}
	if opts.Mode == "" {
		if m, ok := detectModeFromHooks(l); ok {
			opts.Mode = m
		}
	}
	if opts.ToolLoading == "" {
		if tl, ok := detectToolLoadingFromMCPConfig(l); ok {
			opts.ToolLoading = tl
		}
	}

	targets, err := resolveSelectedTargets(l, opts.Targets, true)
	if err != nil {
		return DoctorReport{}, err
	}

	rep := DoctorReport{
		OK:          true,
		Version:     buildinfo.Version,
		Mode:        opts.Mode,
		ToolLoading: opts.ToolLoading,
	}

	cfg := config.Load(env)
	if cfg.DBPath != "" {
		if dbPath, perr := pathutil.Resolve("", cfg.DBPath); perr == nil {
			if db, derr := store.Open(dbPath, store.MustExist, store.ServerProfile); derr == nil {
				defer db.Close()
				if integ, ierr := db.IntegrityCheck(); ierr == nil {
					rep.DBIntegrity = integ
					if integ != "ok" {
						rep.OK = false
					}
				}
				if cutoff, ok, gerr := store.GetMeta(db.Q, store.KeyCutoffGlobal()); gerr == nil && ok && cutoff > 0 {
					rep.CutoffBytes = cutoff
					if rep.Mode != ModeNoReadHook {
						rep.Mode = modeFromCutoff(cutoff)
					}
				}
			}
		}
	}

	for _, t := range targets {
		tr := inspectTarget(l, t, opts)
		if tr.State != "installed" {
			rep.OK = false
		}
		rep.Targets = append(rep.Targets, tr)
	}
	return rep, nil
}

func Status(_ context.Context, env config.Env, opts Options) (StatusReport, error) {
	l, err := ResolveLayout(env, opts)
	if err != nil {
		return StatusReport{}, err
	}
	if opts.Mode == "" {
		if m, ok := detectModeFromHooks(l); ok {
			opts.Mode = m
		}
	}
	if opts.ToolLoading == "" {
		if tl, ok := detectToolLoadingFromMCPConfig(l); ok {
			opts.ToolLoading = tl
		}
	}
	targets, err := resolveSelectedTargets(l, opts.Targets, true)
	if err != nil {
		return StatusReport{}, err
	}

	rep := StatusReport{
		OK:          true,
		Version:     buildinfo.Version,
		Mode:        opts.Mode,
		ToolLoading: opts.ToolLoading,
		PluginRoot:  string(l.PluginRoot),
		Runtime:     string(l.Runtime),
	}
	for _, t := range targets {
		tr := inspectTarget(l, t, opts)
		if tr.State == "conflict" {
			rep.OK = false
		}
		rep.Targets = append(rep.Targets, tr)
	}
	return rep, nil
}

func Main(io proc.Stdio, env config.Env, opts Options) int {
	ctx := context.Background()
	writeOut := func(v any) int {
		if opts.JSON {
			b, err := json.MarshalIndent(v, "", "  ")
			if err != nil {
				_, _ = fmt.Fprintf(io.Err, "agy-dart %s: %v\n", opts.Action, err)
				return 1
			}
			_, _ = fmt.Fprintln(io.Out, string(b))
			return 0
		}
		switch r := v.(type) {
		case Result:
			_, _ = fmt.Fprintf(io.Out, "agy-dart %s: ok (%d file(s) updated)\n", r.Action, r.Changed)
		case DoctorReport:
			_, _ = fmt.Fprintf(io.Out, "agy-dart doctor: ok=%v version=%s mode=%s tool-loading=%s\n", r.OK, r.Version, r.Mode, r.ToolLoading)
			for _, t := range r.Targets {
				_, _ = fmt.Fprintf(io.Out, "  %s: %s\n", t.Target, t.State)
			}
			if !r.OK {
				return 1
			}
		case StatusReport:
			_, _ = fmt.Fprintf(io.Out, "agy-dart status: version=%s mode=%s tool-loading=%s\n", r.Version, r.Mode, r.ToolLoading)
			for _, t := range r.Targets {
				_, _ = fmt.Fprintf(io.Out, "  %s: %s\n", t.Target, t.State)
			}
		}
		return 0
	}

	var (
		out any
		err error
	)
	switch opts.Action {
	case ActionInstall:
		out, err = Install(ctx, env, opts)
	case ActionUninstall:
		out, err = Uninstall(ctx, env, opts)
	case ActionDoctor:
		out, err = Doctor(ctx, env, opts)
	case ActionStatus:
		out, err = Status(ctx, env, opts)
	case ActionMode:
		out, err = SetMode(ctx, env, opts)
	case ActionToolLoading:
		out, err = SetToolLoading(ctx, env, opts)
	default:
		err = fmt.Errorf("unknown installer action %q", opts.Action)
	}
	if err != nil {
		_, _ = fmt.Fprintf(io.Err, "agy-dart %s: %v\n", opts.Action, err)
		return 1
	}
	return writeOut(out)
}
