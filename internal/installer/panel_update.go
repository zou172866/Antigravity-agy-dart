package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"agy-dart/internal/buildinfo"
	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/update"
)

// PanelVersion identifies a Go install, including the pre-shim layout. A
// sibling Node install or a user-edited tool configuration must not be reset.
func PanelVersion(l Layout) (string, error) {
	j, err := LoadJournal(journalPathFor(l, TargetAgy))
	if err != nil {
		return "", err
	}
	if j.Files[normFileKey(l.PluginBin)].Path == "" {
		return "", errors.New("update: missing Go installation record")
	}
	var plugin struct{ Name, Version string }
	for _, name := range []string{"plugin.json", "mcp_config.json", "hooks.json"} {
		path := pathutil.Abs(filepath.Join(string(l.PluginRoot), name))
		data, err := readFileSafe(path)
		if err != nil {
			return "", err
		}
		if j.Files[normFileKey(path)].AfterHash != sha256Hex(data) {
			return "", fmt.Errorf("update: preserving modified %s; use the installer", name)
		}
		if name == "plugin.json" {
			if err := json.Unmarshal(data, &plugin); err != nil {
				return "", err
			}
		}
	}
	v, err := update.ParseSemVer(plugin.Version)
	if err != nil || v.Major != 2 || plugin.Name != "agy-dart" {
		return "", errors.New("update: expected an agy-dart 2.x installation")
	}
	return plugin.Version, nil
}

// ApplyPanelUpdate runs the verified binary's installer so the launcher,
// manifest and tool configuration are part of the same rollback transaction.
func ApplyPanelUpdate(exe string, payload []byte) error {
	root := filepath.Dir(filepath.Dir(exe))
	if filepath.Base(root) != "agy-dart" || filepath.Base(filepath.Dir(exe)) != "bin" {
		return update.SwapBinary(exe, payload, runtime.GOOS == "windows")
	}
	env := config.OSEnv()
	opts := Options{}
	if dir := filepath.Dir(filepath.Dir(root)); filepath.Base(dir) == ".agents" {
		opts.Project = pathutil.Abs(filepath.Dir(dir))
	}
	l, err := ResolveLayout(env, opts)
	if err != nil || normFileKey(l.PluginBin) != normFileKey(pathutil.Abs(exe)) {
		return errors.New("update: unrecognized plugin location; use the installer")
	}
	version, err := PanelVersion(l)
	if err != nil {
		return err
	}
	if version != buildinfo.Version {
		return errors.New("update: installation changed; reopen the dashboard")
	}
	// As in the 1.x migration, SetToolLoading uses the install transaction
	// without rewriting the user's database cutoff or enabling other hosts.
	loading, ok := detectToolLoadingFromMCPConfig(l)
	if !ok {
		return errors.New("update: unable to determine existing tool loading")
	}
	args := []string{"tool-loading", string(loading), "--no-sync-hosts"}
	if opts.Project != "" {
		args = append(args, "--project")
	}
	dir, err := os.MkdirTemp("", "agy-dart-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	stage := filepath.Join(dir, binaryFileName())
	if err := os.WriteFile(stage, payload, 0700); err != nil {
		return err
	}
	cmd := exec.Command(stage, args...)
	cmd.Dir = string(opts.Project)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("update: install failed: %w: %s", err, output)
	}
	return nil
}
