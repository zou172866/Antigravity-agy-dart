package installer

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"agy-dart/internal/buildinfo"
	"agy-dart/internal/coexist"
	"agy-dart/internal/config"
	"agy-dart/internal/filters"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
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
	Action           Action
	Targets          []TargetName
	Profile          string
	MCPOnly          bool
	NoSyncHosts      bool
	Mode             ReadMode
	ToolLoading      ToolLoading
	MCPTopology      string
	Project          pathutil.Abs
	JSON             bool
	Purge            bool
	BinShim          bool
	BinShimDir       string
	SourceBinary     string
	SourceShimBinary string
	ProbePID         func(int) bool
}

type Layout struct {
	Home       pathutil.Abs
	PluginRoot pathutil.Abs
	Runtime    pathutil.Abs
	Bin        pathutil.Abs
	ShimBin    pathutil.Abs
	PluginBin  pathutil.Abs
}

type Target interface {
	Name() TargetName
	Detect(l Layout) bool
	Precondition(l Layout, o Options, readFile func(pathutil.Abs) ([]byte, error)) error
	Desired(l Layout, o Options) []Artifact
}

func targetDesired(t Target, l Layout, o Options) ([]Artifact, error) {
	if dc, ok := t.(interface {
		desiredChecked(Layout, Options) ([]Artifact, error)
	}); ok {
		return dc.desiredChecked(l, o)
	}
	return t.Desired(l, o), nil
}

type Result struct {
	SkippedHosts []string     `json:"skippedHosts,omitempty"`
	OK           bool         `json:"ok"`
	Action       Action       `json:"action"`
	Targets      []TargetName `json:"targets"`
	Changed      int          `json:"changed"`
	Mode         ReadMode     `json:"mode,omitempty"`
	ToolLoading  ToolLoading  `json:"toolLoading,omitempty"`
	PluginRoot   string       `json:"pluginRoot,omitempty"`
	Runtime      string       `json:"runtime,omitempty"`
}

type TargetReport struct {
	Target   TargetName `json:"target"`
	Detected bool       `json:"detected"`
	State    string     `json:"state"`
	Drifted  []string   `json:"drifted,omitempty"`
	Error    string     `json:"error,omitempty"`
}

type CoexistenceWarning = coexist.Warning

type DoctorReport struct {
	OK                  bool                           `json:"ok"`
	Version             string                         `json:"version"`
	Mode                ReadMode                       `json:"mode,omitempty"`
	ToolLoading         ToolLoading                    `json:"toolLoading,omitempty"`
	CutoffBytes         int                            `json:"cutoffBytes,omitempty"`
	DBIntegrity         string                         `json:"dbIntegrity,omitempty"`
	ProjectFilters      *filters.FilterFileDiagnostics `json:"projectFilters,omitempty"`
	GlobalFilters       *filters.FilterFileDiagnostics `json:"globalFilters,omitempty"`
	CoexistenceWarnings []CoexistenceWarning           `json:"coexistenceWarnings,omitempty"`
	Targets             []TargetReport                 `json:"targets"`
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

func shimBinaryFileName() string {
	if runtime.GOOS == "windows" {
		return "agy-dart-shim.exe"
	}
	return "agy-dart-shim"
}

// Release builds overlay the empty placeholder with the target's launcher.
//
//go:embed shim.embed
var bundledShim string

// The launcher belongs beside this host's executable. Only these two
// commands are interchangeable when upgrading a managed MCP entry.
func mcpBinaries(bin pathutil.Abs, opts Options) (files []Artifact, command, alternate string) {
	files = []Artifact{Binary{Dst: bin, SrcPath: opts.SourceBinary}}
	command = string(bin)
	alternate = filepath.Join(filepath.Dir(command), shimBinaryFileName())
	if bundledShim != "" {
		files = append(files, File{Path: pathutil.Abs(alternate), Content: []byte(bundledShim), Mode: 0o755})
	} else if src := resolveSourceShimBinary(opts); src != "" {
		files = append(files, Binary{Dst: pathutil.Abs(alternate), SrcPath: src})
	} else {
		return files, command, alternate
	}
	return files, alternate, command
}

func resolveSourceShimBinary(o Options) string {
	if s := strings.TrimSpace(o.SourceShimBinary); s != "" {
		if st, err := os.Stat(s); err == nil && !st.IsDir() {
			return s
		}
		return ""
	}
	srcBin := strings.TrimSpace(o.SourceBinary)
	if srcBin == "" {
		if exe, err := os.Executable(); err == nil {
			srcBin = exe
		}
	}
	if srcBin == "" {
		return ""
	}
	cand := filepath.Join(filepath.Dir(srcBin), shimBinaryFileName())
	if st, err := os.Stat(cand); err == nil && !st.IsDir() {
		return cand
	}
	return ""
}

func allTargets() []Target {
	return []Target{
		agyTarget{},
		claudeTarget{},
		codexTarget{},
		dshTarget{},
		openCodeTarget{},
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
	shimBin := pathutil.Abs(filepath.Join(string(rt), "bin", shimBinaryFileName()))
	pluginBin := pathutil.Abs(filepath.Join(string(pluginRoot), "bin", binaryFileName()))

	return Layout{
		Home:       home,
		PluginRoot: pluginRoot,
		Runtime:    rt,
		Bin:        bin,
		ShimBin:    shimBin,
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
		if isProjectLayout(l) && name != TargetAgy {
			return nil, errors.New("--project is only supported for target agy")
		}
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
			return nil, fmt.Errorf("unknown target %q (expected agy, claude, codex, dsh, opencode, or all)", name)
		}
		if !seen[t.Name()] {
			seen[t.Name()] = true
			out = append(out, t)
		}
	}
	return out, nil
}

func globalPluginRoot(home pathutil.Abs) pathutil.Abs {
	return pathutil.Abs(filepath.Join(string(home), ".gemini", "config", "plugins", "agy-dart"))
}

func isProjectLayout(l Layout) bool {
	if l.PluginRoot == "" || l.Home == "" {
		return false
	}
	return normFileKey(l.PluginRoot) != normFileKey(globalPluginRoot(l.Home))
}

func projectJournalsDir(home pathutil.Abs) string {
	return filepath.Join(string(home), ".agy-dart", "projects")
}

func journalPathFor(l Layout, name TargetName) pathutil.Abs {
	if name == TargetAgy && isProjectLayout(l) {
		sum := sha256.Sum256([]byte(normFileKey(l.PluginRoot)))
		hash := hex.EncodeToString(sum[:16])
		return pathutil.Abs(filepath.Join(projectJournalsDir(l.Home), hash+"-"+string(name)+"-install.json"))
	}
	return pathutil.Abs(filepath.Join(string(l.Home), ".agy-dart", string(name)+"-install.json"))
}

func pathInTargetScope(l Layout, name TargetName, p pathutil.Abs) bool {
	switch name {
	case TargetAgy:
		return isWithinRoot(p, l.PluginRoot)
	case TargetClaude:
		if l.Home != "" {
			claudeJSON := pathutil.Abs(filepath.Join(string(l.Home), ".claude.json"))
			if normFileKey(p) == normFileKey(claudeJSON) || isWithinRoot(p, pathutil.Abs(filepath.Join(string(l.Home), ".claude"))) {
				return true
			}
		}
		return isWithinRoot(p, l.Runtime)
	case TargetCodex:
		if l.Home != "" && isWithinRoot(p, pathutil.Abs(filepath.Join(string(l.Home), ".codex"))) {
			return true
		}
		return isWithinRoot(p, l.Runtime)
	case TargetDSH:
		if l.Home != "" && isWithinRoot(p, pathutil.Abs(filepath.Join(string(l.Home), ".dsh"))) {
			return true
		}
		return isWithinRoot(p, l.Runtime)
	case TargetOpenCode:
		return isWithinRoot(p, l.Runtime) || (l.Home != "" && isWithinRoot(p, openCodeDir(l)))
	default:
		return false
	}
}

func lockPathFor(l Layout) pathutil.Abs {
	return pathutil.Abs(filepath.Join(string(l.Home), ".agy-dart", "targets.lock"))
}

func lockDestinations(env config.Env, l Layout, targets []Target, opts Options) ([]destination, []string, func(), error) {
	names := make([]string, len(opts.Targets))
	for i, t := range opts.Targets {
		names[i] = string(t)
	}
	lo := LockOptions{
		Action:   string(opts.Action),
		Targets:  names,
		ProbePID: opts.ProbePID,
	}
	global, err := AcquireTargetsLock(lockPathFor(l), lo)
	if err != nil {
		return nil, nil, nil, err
	}
	// v1 also locks each plugin directory. Reserve every destination before
	// applying a plan, including project installs and synchronized copies.
	locks := []*LockHandle{global}
	release := func() {
		for i := len(locks) - 1; i >= 0; i-- {
			locks[i].Release()
		}
	}
	locations, skipped := destinations(env, l, targets, opts)
	for _, loc := range locations {
		if loc.Name() != TargetAgy {
			continue
		}
		lock, err := AcquireTargetsLock(loc.PluginRoot+".install.lock", lo)
		if err != nil {
			release()
			return nil, nil, nil, err
		}
		locks = append(locks, lock)
	}
	return locations, skipped, release, nil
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
	if opts.MCPTopology != "" {
		topo := strings.ToLower(strings.TrimSpace(opts.MCPTopology))
		if topo != "split" && topo != "unified" {
			return fmt.Errorf("invalid mcp-topology %q (expected split or unified)", opts.MCPTopology)
		}
		opts.MCPTopology = topo
	}
	return nil
}

func Install(ctx context.Context, env config.Env, opts Options) (Result, error) {
	return install(ctx, env, opts, true)
}

func install(ctx context.Context, env config.Env, opts Options, persistMode bool) (Result, error) {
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

	locations, skipped, release, err := lockDestinations(env, l, targets, opts)
	if err != nil {
		return Result{}, err
	}
	defer release()

	var shimDir pathutil.Abs
	if opts.BinShim {
		var serr error
		shimDir, serr = resolveBinShimDir(l, env, opts)
		if serr != nil {
			return Result{}, serr
		}
		if err := checkBinShimPreconditions(shimDir); err != nil {
			return Result{}, err
		}
	}

	totalChanged := 0
	var appliedNames []TargetName
	var plans []installPlan
	for _, loc := range locations {
		plan, err := planInstall(loc.Layout, loc.Target, opts)
		if err != nil {
			return Result{}, err
		}
		plans = append(plans, plan)
		totalChanged += len(plan.changes)
		if loc.Layout == l {
			appliedNames = append(appliedNames, loc.Name())
		}
	}
	if err := applyPlans(ctx, plans); err != nil {
		return Result{}, err
	}

	if persistMode && opts.Mode != "" && opts.Project == "" {
		if err := persistGlobalModeCutoff(env, opts.Mode); err != nil {
			return Result{}, err
		}
	}

	if opts.BinShim {
		shimChanged, serr := installBinShims(shimDir, shimTargetBinary(l, targets))
		if serr != nil {
			return Result{}, serr
		}
		totalChanged += shimChanged
	}

	return Result{
		OK:           true,
		Action:       ActionInstall,
		SkippedHosts: skipped,
		Targets:      appliedNames,
		Changed:      totalChanged,
		Mode:         opts.Mode,
		ToolLoading:  opts.ToolLoading,
		PluginRoot:   string(l.PluginRoot),
		Runtime:      string(l.Runtime),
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

	locations, skipped, release, err := lockDestinations(env, l, targets, opts)
	if err != nil {
		return Result{}, err
	}
	defer release()

	totalChanged := 0
	var removedNames []TargetName
	for _, loc := range locations {
		n, err := uninstallTarget(ctx, loc.Layout, loc.Target, opts)
		if err != nil {
			return Result{}, err
		}
		totalChanged += n
		if loc.Layout == l {
			removedNames = append(removedNames, loc.Name())
		}
	}

	touchesSharedRuntime := !isProjectLayout(l)
	for _, name := range removedNames {
		if name != TargetAgy {
			touchesSharedRuntime = true
			break
		}
	}
	if touchesSharedRuntime {
		cleanupSharedRuntimeIfUnused(l)
	}

	if opts.BinShim {
		shimDir, serr := resolveBinShimDir(l, env, opts)
		if serr != nil {
			return Result{}, serr
		}
		shimChanged, uerr := uninstallBinShims(shimDir)
		if uerr != nil {
			return Result{}, uerr
		}
		totalChanged += shimChanged
	}

	return Result{
		OK:           true,
		Action:       ActionUninstall,
		SkippedHosts: skipped,
		Targets:      removedNames,
		Changed:      totalChanged,
		PluginRoot:   string(l.PluginRoot),
		Runtime:      string(l.Runtime),
	}, nil
}

func uninstallTarget(ctx context.Context, l Layout, t Target, opts Options) (int, error) {
	jPath := journalPathFor(l, t.Name())
	j, err := LoadJournal(jPath)
	if err != nil {
		return 0, err
	}

	desired, err := targetDesired(t, l, opts)
	if err != nil {
		return 0, err
	}
	files, bins, jsonByPath, blocks, jsonOrder, err := flattenArtifacts(desired)
	if err != nil {
		return 0, err
	}

	inScope := func(p pathutil.Abs) bool {
		return pathInTargetScope(l, t.Name(), p)
	}
	_, jStatErr := os.Stat(string(jPath))
	hasManagedInstall := jStatErr == nil || len(j.Files) > 0
	if t.Name() != TargetAgy {
		// A rejected v1 migration must leave the original receipt usable.
		adopted := false
		for _, rec := range j.Files {
			if rec.Path != "" {
				adopted = true
				break
			}
		}
		if !adopted {
			return 0, nil
		}
	}

	var changes []Change
	handledKeys := make(map[string]bool)

	for _, k := range jsonOrder {
		handledKeys[k] = true
		entries := jsonByPath[k]
		p := entries[0].Path
		if !inScope(p) || j.Files[k].Path == "" {
			continue
		}
		before, rerr := readFileSafe(p)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				continue
			}
			return 0, rerr
		}
		var after []byte
		if edit := entries[0].edit; edit != nil {
			after, _, err = edit(before, j.Files[k], true)
		} else {
			after, err = removeJSONEntries(before, entries)
		}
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
		if !inScope(blk.Path) || j.Files[k].Path == "" {
			return 0, nil
		}
		before, rerr := readFileSafe(blk.Path)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				continue
			}
			return 0, rerr
		}
		if blk.Remove != nil {
			if body, found, e := extractBlockBody(before, blk.Open, blk.Close); e != nil {
				return 0, e
			} else if found && blk.Verify != nil && j.Files[k].AfterHash != sha256Hex(before) {
				if ok, err := blk.Verify(body); err != nil || !ok {
					return 0, fmt.Errorf("refusing to remove modified block in %s", blk.Path)
				}
			}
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

	if t.Name() == TargetDSH {
		for k, rec := range j.Files {
			if !handledKeys[k] && filepath.Base(k) == "cordis.patch.yml" && (rec.BlockUndo != nil || rec.NodeUndo != nil) {
				if err := Apply(ctx, changes, j, ""); err != nil {
					return 0, err
				}
				for key := range handledKeys {
					delete(j.Files, key)
				}
				return len(changes), SaveJournal(jPath, j)
			}
		}
	}
	if t.Name() == TargetAgy {
		// Remove plugin-owned files under PluginRoot even when Go overwrote a pre-existing v1.22.17 file or skipped a byte-identical one.
		for _, b := range bins {
			k := normFileKey(b.Dst)
			if handledKeys[k] {
				continue
			}
			handledKeys[k] = true
			if !hasManagedInstall || !inScope(b.Dst) || normFileKey(b.Dst) == normFileKey(l.Bin) || normFileKey(b.Dst) == normFileKey(l.ShimBin) {
				continue
			}
			if _, rerr := os.Lstat(string(b.Dst)); rerr == nil {
				changes = append(changes, Change{Path: b.Dst, Kind: ChangeDelete})
			}
		}
		for _, f := range files {
			k := normFileKey(f.Path)
			if handledKeys[k] {
				continue
			}
			handledKeys[k] = true
			if !inScope(f.Path) {
				continue
			}
			isLocalRule := strings.HasSuffix(strings.ToLower(string(f.Path)), ".local.md")
			if (isLocalRule || f.PreserveIfExists) && !opts.Purge {
				continue
			}
			if !hasManagedInstall && !(opts.Purge && isLocalRule) {
				continue
			}
			if _, rerr := os.Lstat(string(f.Path)); rerr == nil {
				changes = append(changes, Change{Path: f.Path, Kind: ChangeDelete})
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
		if t.Name() != TargetAgy && !entry.OwnedNew {
			continue
		}
		p := pathutil.Abs(entry.Path)
		if !inScope(p) {
			continue
		}
		if !opts.Purge && strings.HasSuffix(strings.ToLower(string(p)), ".local.md") {
			continue
		}
		if normFileKey(p) == normFileKey(l.Bin) || normFileKey(p) == normFileKey(l.ShimBin) {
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

	stopAt := string(l.Home)
	if t.Name() == TargetAgy {
		stopAt = filepath.Dir(string(l.PluginRoot))
	}
	for _, ch := range changes {
		if ch.Kind == ChangeDelete {
			pruneEmptyParents(filepath.Dir(string(ch.Path)), stopAt)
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

func journalReferencesRuntime(jPath, runtimeRoot pathutil.Abs) bool {
	if _, err := os.Stat(string(jPath)); err != nil {
		return false
	}
	j, err := LoadJournal(jPath)
	if err != nil {
		return true
	}
	for _, entry := range j.Files {
		if isWithinRoot(pathutil.Abs(entry.Path), runtimeRoot) {
			return true
		}
	}
	return false
}

func cleanupSharedRuntimeIfUnused(l Layout) {
	for _, host := range []TargetName{TargetClaude, TargetCodex, TargetDSH, TargetOpenCode} {
		if _, err := os.Stat(string(journalPathFor(l, host))); err == nil {
			return
		}
	}
	globalAgyJournal := pathutil.Abs(filepath.Join(string(l.Home), ".agy-dart", string(TargetAgy)+"-install.json"))
	if journalReferencesRuntime(globalAgyJournal, l.Runtime) {
		return
	}
	if entries, err := os.ReadDir(projectJournalsDir(l.Home)); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".json") {
				continue
			}
			jp := pathutil.Abs(filepath.Join(projectJournalsDir(l.Home), ent.Name()))
			if journalReferencesRuntime(jp, l.Runtime) {
				return
			}
		}
	}
	_ = os.Remove(string(l.Bin))
	_ = os.Remove(string(l.ShimBin))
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
	rawDB := cfg.EffectiveDBPath(env)
	if rawDB == "" {
		return nil
	}
	dbPath, err := pathutil.Resolve("", rawDB)
	if err != nil {
		return err
	}
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(context.Background(), func(tx *store.Tx) error {
		return tx.SavePreference("all", "cutoff", spec.cutoffBytes)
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
	modeExplicit := opts.Mode != ""
	if !modeExplicit {
		if l, err := ResolveLayout(env, opts); err == nil {
			if opts.Project != "" {
				if detected, ok := detectModeFromHooks(l); ok {
					opts.Mode = detected
				}
			} else if detected, ok := detectEffectiveMode(env, l); ok {
				opts.Mode = detected
			}
		}
	}
	res, err := install(ctx, env, opts, modeExplicit)
	if err != nil {
		return Result{}, err
	}
	res.Action = ActionToolLoading
	return res, nil
}

func readGlobalCutoff(env config.Env) (int, bool) {
	if env == nil {
		env = config.OSEnv()
	}
	cfg := config.Load(env)
	rawDB := cfg.EffectiveDBPath(env)
	if rawDB == "" {
		return 0, false
	}
	dbPath, err := pathutil.Resolve("", rawDB)
	if err != nil {
		return 0, false
	}
	db, err := store.Open(dbPath, store.MustExist, store.ServerProfile)
	if err != nil {
		return 0, false
	}
	defer db.Close()
	cutoff, ok, err := store.GetMeta(db.Q, store.KeyCutoffGlobal())
	if err != nil || !ok || cutoff <= 0 {
		return 0, false
	}
	return cutoff, true
}

func detectEffectiveMode(env config.Env, l Layout) (ReadMode, bool) {
	mode, ok := detectModeFromHooks(l)
	if mode == ModeNoReadHook {
		return ModeNoReadHook, true
	}
	if !ok {
		return "", false
	}
	if cutoff, cok := readGlobalCutoff(env); cok {
		return modeFromCutoff(cutoff), true
	}
	return mode, true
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

func detectMCPTopologyFromMCPConfig(l Layout) string {
	raw, err := readFileSafe(pathutil.Abs(filepath.Join(string(l.PluginRoot), "mcp_config.json")))
	if err != nil {
		return ""
	}
	var doc struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ""
	}
	_, hasFast := doc.MCPServers["fast"]
	_, hasCtx := doc.MCPServers["context"]
	if !hasFast && !hasCtx {
		if _, hasUni := doc.MCPServers["agy-dart"]; hasUni {
			return "unified"
		}
	}
	return ""
}

func detectToolLoadingFromMCPConfig(l Layout) (ToolLoading, bool) {
	raw, err := readFileSafe(pathutil.Abs(filepath.Join(string(l.PluginRoot), "mcp_config.json")))
	if err != nil {
		return "", false
	}
	var doc struct {
		MCPServers map[string]struct {
			Tools map[string]struct {
				Eager bool `json:"eager"`
			} `json:"tools"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", false
	}
	fastSrv, hasFast := doc.MCPServers["fast"]
	ctxSrv, hasCtx := doc.MCPServers["context"]
	if !hasFast && !hasCtx {
		uniSrv, hasUni := doc.MCPServers["agy-dart"]
		if !hasUni {
			uniSrv, hasUni = doc.MCPServers["unified"]
		}
		if !hasUni {
			return ToolLoadingLazy, true
		}
		fastEager := false
		ctxEager := false
		for name, t := range uniSrv.Tools {
			if !t.Eager {
				continue
			}
			if strings.HasPrefix(name, "ctx_") {
				ctxEager = true
			} else {
				fastEager = true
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
	fastEager := false
	for _, t := range fastSrv.Tools {
		if t.Eager {
			fastEager = true
			break
		}
	}
	ctxEager := false
	for _, t := range ctxSrv.Tools {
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
	plan, err := planInstall(l, t, opts)
	if err != nil {
		rep.State = "conflict"
		rep.Error = err.Error()
		return rep
	}
	if len(plan.changes) == 0 {
		rep.State = "installed"
		return rep
	}
	allCreate := true
	for _, c := range plan.changes {
		if c.Kind != ChangeCreate {
			allCreate = false
		}
		rep.Drifted = append(rep.Drifted, string(c.Path))
	}
	if allCreate && len(plan.journal.Files) == 0 {
		rep.State = "missing"
	} else {
		rep.State = "drifted"
	}
	return rep
}

func Doctor(_ context.Context, env config.Env, opts Options) (DoctorReport, error) {
	if env == nil {
		env = config.OSEnv()
	}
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
	if rawDB := cfg.EffectiveDBPath(env); rawDB != "" {
		if dbPath, perr := pathutil.Resolve("", rawDB); perr == nil {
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

	projDir := string(opts.Project)
	if projDir == "" {
		projDir = env.Cwd()
	}
	if projDir != "" {
		if absProj, perr := pathutil.Resolve(env.Cwd(), projDir); perr == nil {
			pDiag := filters.InspectProject(absProj)
			if pDiag.Exists {
				rep.ProjectFilters = &pDiag
			}
		}
	}
	gDiag := filters.InspectGlobal(env, "")
	if gDiag.Exists {
		rep.GlobalFilters = &gDiag
	}
	pluginsParent := filepath.Dir(string(l.PluginRoot))
	cfgDir := ""
	if strings.EqualFold(filepath.Base(pluginsParent), "plugins") {
		cfgDir = filepath.Dir(pluginsParent)
	}
	execPath, _ := os.Executable()
	discovered := coexist.DiscoverPluginDirs(coexist.DiscoverOptions{
		HomeDir:      string(l.Home),
		ConfigDir:    cfgDir,
		WorkspaceDir: projDir,
		ExecPath:     execPath,
	})
	pluginDirs := append([]string{pluginsParent}, discovered...)
	if warnings := coexist.ScanDirs(pluginDirs...); len(warnings) > 0 {
		rep.CoexistenceWarnings = warnings
	}

	return rep, nil
}

func Status(_ context.Context, env config.Env, opts Options) (StatusReport, error) {
	if env == nil {
		env = config.OSEnv()
	}
	l, err := ResolveLayout(env, opts)
	if err != nil {
		return StatusReport{}, err
	}
	if opts.Mode == "" {
		if m, ok := detectEffectiveMode(env, l); ok {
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
			for _, p := range r.SkippedHosts {
				_, _ = fmt.Fprintf(io.Out, "  Kept unverified secondary host: %s\n", sanitizeDoctorTerminalText(p, 260))
			}
		case DoctorReport:
			_, _ = fmt.Fprintf(io.Out, "agy-dart doctor: ok=%v version=%s mode=%s tool-loading=%s\n", r.OK, r.Version, r.Mode, r.ToolLoading)
			for _, t := range r.Targets {
				_, _ = fmt.Fprintf(io.Out, "  %s: %s\n", t.Target, t.State)
			}
			if r.ProjectFilters != nil && r.ProjectFilters.Exists {
				printDoctorFilterDiagSection(io.Out, "Project filters", r.ProjectFilters)
			}
			if r.GlobalFilters != nil && r.GlobalFilters.Exists &&
				(r.ProjectFilters == nil || !r.ProjectFilters.Exists ||
					filters.NormalizeFilterPathKey(r.GlobalFilters.Path) != filters.NormalizeFilterPathKey(r.ProjectFilters.Path)) {
				printDoctorFilterDiagSection(io.Out, "Global filters ", r.GlobalFilters)
			}
			if len(r.CoexistenceWarnings) > 0 {
				_, _ = fmt.Fprintf(io.Out, "  Coexistence warnings (%d):\n", len(r.CoexistenceWarnings))
				for _, w := range r.CoexistenceWarnings {
					_, _ = fmt.Fprintf(io.Out, "    ! [%s] %s (%s): %s\n",
						sanitizeDoctorTerminalText(w.Severity, 16),
						sanitizeDoctorTerminalText(w.Plugin, 64),
						sanitizeDoctorTerminalText(w.Kind, 48),
						sanitizeDoctorTerminalText(w.Reason, 200),
					)
					_, _ = fmt.Fprintf(io.Out, "      -> %s\n", sanitizeDoctorTerminalText(w.Recommendation, 160))
				}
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

const maxDoctorPrintRejected = 5

func sanitizeDoctorTerminalText(raw string, maxBytes int) string {
	clean := filters.StripANSIAndProgress(raw)
	var b strings.Builder
	b.Grow(len(clean))
	prevSpace := false
	for _, r := range clean {
		if r < 0x20 || r == 0x7f {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if r == ' ' || r == '\t' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	out := strings.TrimSpace(b.String())
	if maxBytes > 0 && len(out) > maxBytes {
		out = utf8cap.Truncate(out, maxBytes)
	}
	return out
}

func printDoctorFilterDiagSection(out io.Writer, label string, diag *filters.FilterFileDiagnostics) {
	safePath := sanitizeDoctorTerminalText(diag.Path, 240)
	if diag.Error != "" {
		_, _ = fmt.Fprintf(out, "  - %s : ERROR (%s) at %s\n", label, sanitizeDoctorTerminalText(diag.Error, 80), safePath)
		return
	}
	_, _ = fmt.Fprintf(out, "  - %s : %d loaded, %d rejected (%s)\n", label, diag.LoadedCount, diag.RejectedCount, safePath)
	shown := diag.Rejected
	if len(shown) > maxDoctorPrintRejected {
		shown = shown[:maxDoctorPrintRejected]
	}
	for _, rej := range shown {
		_, _ = fmt.Fprintf(out, "      ! rejected [%s] (%s: %s)\n",
			sanitizeDoctorTerminalText(rej.ID, 48),
			sanitizeDoctorTerminalText(rej.Field, 24),
			sanitizeDoctorTerminalText(rej.Reason, 48),
		)
	}
	if extra := len(diag.Rejected) - len(shown); extra > 0 {
		_, _ = fmt.Fprintf(out, "      ... (+%d more rejected; pass --json for full list)\n", extra)
	}
}
