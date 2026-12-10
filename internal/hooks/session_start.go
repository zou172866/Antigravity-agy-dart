package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/ignore"
	"agy-dart/internal/outline"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

const (
	staticCoopNote    = "agy-dart active: workspace context"
	maintenanceTTLMs  = 14 * 24 * 60 * 60 * 1000
	startupMaxChars   = 800
	startupGitTimeout = 800 * time.Millisecond
)

type sessionStartHandler struct{}

func (sessionStartHandler) Gate(_ *Runtime) Step[SessionVerdict] {
	return Continue[SessionVerdict]()
}

func (sessionStartHandler) Fast(_ *Runtime, c Call) Step[SessionVerdict] {
	if c.Cwd == "" {
		return Done(SessionNoOp())
	}
	return Continue[SessionVerdict]()
}

func (sessionStartHandler) Slow(rt *Runtime, c Call, db *store.DB) Outcome[SessionVerdict] {
	isSubagent := c.ID.Role != identity.Primary
	omitGit := rt.Config.StablePrefixOnly || (isSubagent && !rt.Config.SubagentIncludeGit)
	nowMs := rt.Now()

	_ = db.Update(rt.Ctx, func(tx *store.Tx) error {
		if !isSubagent {
			if c.ID.Direct != "" && c.ID.Direct != "default" {
				_ = store.SetMeta(tx.Q, store.KeyLastPrimaryTurn(), store.LastPrimaryTurn{
					ConversationID: string(c.ID.Direct),
					Worktree:       string(c.Cwd),
					UpdatedTs:      nowMs,
				})
			}
			lastMaint, ok, _ := store.GetMeta(tx.Q, store.KeyLastMaintenanceTs())
			if !ok || nowMs-lastMaint > maintenanceTTLMs {
				_ = store.SetMeta(tx.Q, store.KeyLastMaintenanceTs(), nowMs)
			}
		}
		if c.Cwd != "" && c.ID.Direct != "" && c.ID.Direct != "default" && !pathutil.InsideInstalledPlugin(c.Cwd) {
			active := true
			rootID := c.ID.Root
			if rootID == "" && !isSubagent {
				rootID = c.ID.Direct
			}
			_ = store.SetMeta(tx.Q, store.KeySessionWorkspace(c.ID.Direct), store.SessionWorkspace{
				Workspace:     string(c.Cwd),
				Cwd:           string(c.Cwd),
				Active:        &active,
				UpdatedTs:     nowMs,
				IsSubagent:    isSubagent,
				RootSessionID: rootID,
			})
		}
		return nil
	})

	var hotspotsLine string
	if rt.Config.RepoHubs && c.Cwd != "" {
		hotspotsLine = buildHotspotsLine(c.Cwd, db)
	}

	snap := buildStartupSnapshot(rt.Ctx, c.Cwd, omitGit)
	merged := assemblePrefixStableStartup(snap, hotspotsLine, omitGit)
	if merged == "" {
		return Emit(SessionNoOp())
	}
	return Emit(SessionContext(merged))
}

func buildHotspotsLine(root pathutil.Abs, db *store.DB) string {
	const maxAgeMs = 10 * 60 * 1000
	if db != nil {
		if cached, ok, err := db.GetRepoCache(root, "head", "core_hubs", maxAgeMs); err == nil && ok && cached != "" {
			return cached
		}
	}
	m := ignore.Load(string(root), ignore.ProfileWalk)
	hubs, err := outline.BuildCoreHubs(string(root), m)
	if err != nil || len(hubs) == 0 {
		return ""
	}
	limit := 5
	if len(hubs) < limit {
		limit = len(hubs)
	}
	parts := make([]string, 0, limit)
	for _, h := range hubs[:limit] {
		parts = append(parts, fmt.Sprintf("%s (%d)", h.RelPosix, h.InDegree))
	}
	line := "Core hubs: " + strings.Join(parts, ", ")
	if db != nil {
		_ = db.PutRepoCache(root, "head", "core_hubs", line)
	}
	return line
}

func buildStartupSnapshot(ctx context.Context, root pathutil.Abs, omitGit bool) string {
	dir := string(root)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return ""
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[agy-dart startup snapshot] Workspace: %s\n", dir)

	if proj := detectProjectSummary(dir); len(proj) > 0 {
		b.WriteString("Project:\n")
		for _, p := range proj {
			fmt.Fprintf(&b, "  - %s\n", p)
		}
	}

	if layout := topLevelLayout(dir); layout != "" {
		fmt.Fprintf(&b, "Layout (top level): %s\n", layout)
	}

	if !omitGit {
		if gitBlock := readGitSnapshot(ctx, dir); gitBlock != "" {
			b.WriteString(gitBlock)
		}
	}

	return utf8cap.Truncate(strings.TrimRight(b.String(), "\n"), startupMaxChars)
}

func detectProjectSummary(dir string) []string {
	var out []string
	if data, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		var pkg struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(data, &pkg) == nil && pkg.Name != "" {
			out = append(out, fmt.Sprintf("package.json (%s)", pkg.Name))
		} else {
			out = append(out, "package.json")
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "module ") {
				out = append(out, fmt.Sprintf("go.mod (%s)", strings.TrimSpace(strings.TrimPrefix(t, "module "))))
				break
			}
		}
	}
	return out
}

func topLevelLayout(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	pruned := ignore.Pruned(ignore.ProfileSnapshot)
	var dirs, files []string
	for _, e := range entries {
		name := e.Name()
		_, isPruned := pruned[name]
		if isPruned || (strings.HasPrefix(name, ".") && name != ".gitignore" && name != ".gitattributes") {
			continue
		}
		if e.IsDir() {
			dirs = append(dirs, name+"/")
		} else {
			files = append(files, name)
		}
	}
	sort.Strings(dirs)
	sort.Strings(files)
	all := append(dirs, files...)
	if len(all) > 20 {
		all = append(all[:20], fmt.Sprintf("... (+%d more)", len(all)-20))
	}
	return strings.Join(all, ", ")
}

func readGitSnapshot(ctx context.Context, dir string) string {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return ""
	}
	args, err := security.ValidateReadOnlyGitArgs([]string{"status", "--porcelain=v1", "-b"})
	if err != nil {
		return ""
	}
	res, err := proc.Run(ctx, proc.Spec{
		Path:    gitBin,
		Args:    append([]string{"-C", dir}, args...),
		Timeout: startupGitTimeout,
		Capture: proc.Capture{HeadMax: 8192},
	})
	if err != nil || res.ExitCode != 0 {
		return ""
	}

	lines := strings.Split(strings.TrimSpace(res.Stdout.String()), "\n")
	if len(lines) == 0 {
		return ""
	}
	var out strings.Builder
	branch := strings.TrimPrefix(lines[0], "## ")
	if idx := strings.Index(branch, "..."); idx >= 0 {
		branch = branch[:idx]
	}
	if branch != "" {
		fmt.Fprintf(&out, "Git: branch `%s`\n", strings.TrimSpace(branch))
	}
	dirty := 0
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) != "" {
			dirty++
		}
	}
	if dirty == 0 {
		out.WriteString("Working tree: clean\n")
	} else {
		fmt.Fprintf(&out, "Working tree: %d modified\n", dirty)
	}
	return out.String()
}

func assemblePrefixStableStartup(snapshotText, hotspotsLine string, omitVolatileGit bool) string {
	if snapshotText == "" {
		if hotspotsLine == "" {
			return ""
		}
		return staticCoopNote + "\n" + hotspotsLine
	}

	lines := strings.Split(strings.ReplaceAll(snapshotText, "\r\n", "\n"), "\n")
	var headerLines, projectLines, layoutLines, gitLines, otherLines []string
	section := "header"
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "[agy-dart startup snapshot]") || strings.HasPrefix(line, "[agy-fast startup snapshot]"):
			section = "header"
			headerLines = append(headerLines, line)
		case strings.HasPrefix(line, "Git:") || strings.HasPrefix(line, "Working tree:") || strings.HasPrefix(line, "Modified (") || strings.HasPrefix(line, "Recent commits:"):
			section = "git"
			gitLines = append(gitLines, line)
		case strings.HasPrefix(line, "Project:"):
			section = "project"
			projectLines = append(projectLines, line)
		case strings.HasPrefix(line, "Layout ("):
			section = "layout"
			layoutLines = append(layoutLines, line)
		case section == "git":
			gitLines = append(gitLines, line)
		case section == "project":
			projectLines = append(projectLines, line)
		case section == "layout":
			layoutLines = append(layoutLines, line)
		case section == "header" && len(headerLines) == 0:
			headerLines = append(headerLines, line)
		default:
			otherLines = append(otherLines, line)
		}
	}

	ordered := make([]string, 0, len(lines)+2)
	ordered = append(ordered, staticCoopNote)
	ordered = append(ordered, headerLines...)
	ordered = append(ordered, projectLines...)
	ordered = append(ordered, layoutLines...)
	if hotspotsLine != "" {
		ordered = append(ordered, hotspotsLine)
	}
	ordered = append(ordered, otherLines...)
	if !omitVolatileGit {
		ordered = append(ordered, gitLines...)
	}

	var nonEmpty []string
	for _, l := range ordered {
		if l != "" {
			nonEmpty = append(nonEmpty, l)
		}
	}
	return strings.Join(nonEmpty, "\n")
}
