package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

type InstallFlowResult struct {
	PluginRoot     string            `json:"plugin_root"`
	GeneratedFiles []string          `json:"generated_files"`
	HookFastStatus string            `json:"hook_fast_status"`
	HookFastNote   string            `json:"hook_fast_note,omitempty"`
	CommandsTested map[string]string `json:"commands_tested"`
	DoctorOK       bool              `json:"doctor_ok"`
	UninstallClean bool              `json:"uninstall_clean"`
	Leftovers      []string          `json:"leftovers,omitempty"`
}

func runInstallFlow(ctx context.Context, binPath, hookFastBin, workspace, tmpDir string) (*InstallFlowResult, []StepResult) {
	var steps []StepResult
	res := &InstallFlowResult{
		CommandsTested: map[string]string{},
	}
	fakeHome := filepath.Join(tmpDir, "install-home")
	fakeDB := filepath.Join(tmpDir, "install-context.db")
	fakeCfg := filepath.Join(tmpDir, "install-config.json")
	if err := os.MkdirAll(fakeHome, 0o755); err != nil {
		steps = append(steps, StepResult{Name: "install_setup", Status: "fail", Error: err.Error()})
		return res, steps
	}
	_ = os.WriteFile(fakeCfg, []byte(fmt.Sprintf("{\"dbPath\":%q}\n", fakeDB)), 0o644)
	env := isolatedEnv(fakeHome, fakeDB, fakeCfg)
	pluginRoot := filepath.Join(fakeHome, ".gemini", "config", "plugins", "agy-dart")
	res.PluginRoot = pluginRoot

	out, stderr, code, err := runCmd(ctx, binPath, []string{"install", "--target", "agy", "--json"}, fakeHome, env)
	if err != nil || code != 0 {
		steps = append(steps, StepResult{Name: "install_agy", Status: "fail", Error: fmt.Sprintf("exit=%d err=%v stderr=%s out=%s", code, err, stderr, truncateStr(out, 300))})
		return res, steps
	}
	steps = append(steps, StepResult{Name: "install_agy", Status: "pass", Detail: fmt.Sprintf("exit=0 stderrBytes=%d", len(stderr))})

	mcpCfgPath := filepath.Join(pluginRoot, "mcp_config.json")
	hooksPath := filepath.Join(pluginRoot, "hooks.json")
	sidecarPath := filepath.Join(pluginRoot, "sidecars", "dashboard", "sidecar.json")
	for _, p := range []string{mcpCfgPath, hooksPath, sidecarPath} {
		if _, err := os.Stat(p); err != nil {
			steps = append(steps, StepResult{Name: "install_manifests", Status: "fail", Error: fmt.Sprintf("missing %s: %v", p, err)})
			return res, steps
		}
		res.GeneratedFiles = append(res.GeneratedFiles, filepath.ToSlash(strings.TrimPrefix(p, pluginRoot+string(filepath.Separator))))
	}
	steps = append(steps, StepResult{Name: "install_manifests", Status: "pass", Detail: strings.Join(res.GeneratedFiles, ", ")})

	mcpRaw, err := os.ReadFile(mcpCfgPath)
	if err != nil {
		steps = append(steps, StepResult{Name: "installed_mcp_commands", Status: "fail", Error: err.Error()})
		return res, steps
	}
	var mcpDoc struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(mcpRaw, &mcpDoc); err != nil {
		steps = append(steps, StepResult{Name: "installed_mcp_commands", Status: "fail", Error: err.Error()})
		return res, steps
	}
	for _, key := range []string{"fast", "context"} {
		spec, ok := mcpDoc.MCPServers[key]
		if !ok {
			steps = append(steps, StepResult{Name: "installed_mcp_" + key, Status: "fail", Error: "missing mcpServers." + key})
			return res, steps
		}
		if err := probeMCPInitialize(ctx, spec.Command, spec.Args, fakeHome, env); err != nil {
			steps = append(steps, StepResult{Name: "installed_mcp_" + key, Status: "fail", Error: err.Error()})
			return res, steps
		}
		res.CommandsTested["mcp."+key] = "pass (0B stderr)"
		steps = append(steps, StepResult{Name: "installed_mcp_" + key, Status: "pass", Detail: "initialize + tools/list ok, stderr=0B"})
	}

	hooksRaw, err := os.ReadFile(hooksPath)
	if err != nil {
		steps = append(steps, StepResult{Name: "installed_hooks_commands", Status: "fail", Error: err.Error()})
		return res, steps
	}
	hookCmds := extractHookCommands(hooksRaw)
	for _, event := range []string{"SessionStart", "PreToolUse", "PreInvocation", "Stop"} {
		cmdStr, ok := hookCmds[event]
		if !ok {
			steps = append(steps, StepResult{Name: "installed_hook_" + strings.ToLower(event), Status: "fail", Error: "missing hook command for " + event})
			return res, steps
		}
		exe, args := splitDeclaredCommand(cmdStr)
		payload := hookTestPayload(event, fakeHome)
		_, hErr, hCode, err := runCmdWithStdin(ctx, exe, args, fakeHome, env, payload)
		if err != nil || hCode != 0 || len(hErr) != 0 {
			steps = append(steps, StepResult{Name: "installed_hook_" + strings.ToLower(event), Status: "fail", Error: fmt.Sprintf("exit=%d stderrBytes=%d err=%v", hCode, len(hErr), err)})
			return res, steps
		}
		res.CommandsTested["hook."+event] = "pass (0B stderr)"
		steps = append(steps, StepResult{Name: "installed_hook_" + strings.ToLower(event), Status: "pass", Detail: "exit=0 stderr=0B"})
	}

	scRaw, err := os.ReadFile(sidecarPath)
	if err != nil {
		steps = append(steps, StepResult{Name: "installed_sidecar_command", Status: "fail", Error: err.Error()})
		return res, steps
	}
	var scDoc struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if err := json.Unmarshal(scRaw, &scDoc); err != nil {
		steps = append(steps, StepResult{Name: "installed_sidecar_command", Status: "fail", Error: err.Error()})
		return res, steps
	}
	scEnv := append(append([]string(nil), env...), "PORT=0", "AGY_DART_DISABLE_LIVENESS_GUARD=1", "AGY_DART_DISABLE_POPOUT_SPAWN=1")
	scProc, err := startSidecarProc(scDoc.Command, scDoc.Args, scEnv, fakeHome)
	if err != nil {
		steps = append(steps, StepResult{Name: "installed_sidecar_command", Status: "fail", Error: err.Error()})
		return res, steps
	}
	scStderr := scProc.stop()
	if scStderr != 0 {
		steps = append(steps, StepResult{Name: "installed_sidecar_command", Status: "fail", Error: fmt.Sprintf("sidecar stderr=%dB", scStderr)})
		return res, steps
	}
	res.CommandsTested["sidecar"] = "pass (" + scProc.baseURL + ", 0B stderr)"
	steps = append(steps, StepResult{Name: "installed_sidecar_command", Status: "pass", Detail: "booted " + scProc.baseURL + ", stderr=0B"})

	hookBin := resolveHookFastBinary(hookFastBin, workspace)
	if hookBin == "" {
		res.HookFastStatus = "verified-unreachable"
		res.HookFastNote = "no prebuilt agy-dart-hook.exe found in native/hook-fast-win and --hook-fast-bin not provided"
		steps = append(steps, StepResult{Name: "hook_fast_win_binary", Status: "verified-unreachable", Detail: res.HookFastNote})
	} else {
		_, hfErr, hfCode, err := runCmdWithStdin(ctx, hookBin, []string{"hook", "pre-tool-use"}, fakeHome, env, `{"tool_name":"read_file","tool_input":{"Path":"AGENTS.md"}}`)
		if err != nil || hfCode != 0 || len(hfErr) != 0 {
			res.HookFastStatus = "fail"
			res.HookFastNote = fmt.Sprintf("exit=%d stderr=%dB err=%v", hfCode, len(hfErr), err)
			steps = append(steps, StepResult{Name: "hook_fast_win_binary", Status: "fail", Error: res.HookFastNote})
		} else {
			res.HookFastStatus = "pass"
			res.HookFastNote = hookBin
			steps = append(steps, StepResult{Name: "hook_fast_win_binary", Status: "pass", Detail: "exit=0 stderr=0B"})
		}
	}

	docOut, docErr, docCode, err := runCmd(ctx, binPath, []string{"doctor", "--target", "agy", "--json"}, fakeHome, env)
	var docParsed struct {
		OK bool `json:"ok"`
	}
	if err != nil || docCode != 0 || json.Unmarshal([]byte(docOut), &docParsed) != nil || !docParsed.OK {
		steps = append(steps, StepResult{Name: "doctor_agy", Status: "fail", Error: fmt.Sprintf("exit=%d err=%v stderr=%s out=%s", docCode, err, docErr, truncateStr(docOut, 300))})
		return res, steps
	}
	res.DoctorOK = true
	steps = append(steps, StepResult{Name: "doctor_agy", Status: "pass", Detail: "ok=true"})

	unOut, unErr, unCode, err := runCmd(ctx, binPath, []string{"uninstall", "--target", "agy", "--json"}, fakeHome, env)
	if err != nil || unCode != 0 {
		steps = append(steps, StepResult{Name: "uninstall_agy", Status: "fail", Error: fmt.Sprintf("exit=%d err=%v stderr=%s out=%s", unCode, err, unErr, truncateStr(unOut, 300))})
		return res, steps
	}
	leftovers := listRemainingFiles(pluginRoot)
	res.Leftovers = leftovers
	res.UninstallClean = len(leftovers) == 0
	if !res.UninstallClean {
		steps = append(steps, StepResult{Name: "uninstall_agy", Status: "fail", Error: "leftover files: " + strings.Join(leftovers, ", ")})
		return res, steps
	}
	steps = append(steps, StepResult{Name: "uninstall_agy", Status: "pass", Detail: "zero leftover plugin files in fake HOME"})
	return res, steps
}

func probeMCPInitialize(ctx context.Context, exe string, args []string, dir string, env []string) error {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, exe, args...)
	cmd.Dir = dir
	cmd.Env = env
	configureHiddenCmd(cmd)
	inW, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		_ = inW.Close()
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()
	reqs := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"desktope2e-install","version":"1.0.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
	}
	for _, r := range reqs {
		if _, err := inW.Write([]byte(r + "\n")); err != nil {
			return err
		}
	}
	_ = inW.Close()
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	gotInit, gotList := false, false
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var resp struct {
			ID json.RawMessage `json:"id"`
		}
		if json.Unmarshal(line, &resp) == nil {
			if string(resp.ID) == "1" {
				gotInit = true
			}
			if string(resp.ID) == "2" {
				gotList = true
				break
			}
		}
	}
	_ = cmd.Wait()
	if !gotInit || !gotList {
		return fmt.Errorf("incomplete MCP handshake init=%v list=%v stderr=%q", gotInit, gotList, errBuf.String())
	}
	if errBuf.Len() != 0 {
		return fmt.Errorf("non-zero stderr (%dB): %q", errBuf.Len(), errBuf.String())
	}
	return nil
}

func extractHookCommands(raw []byte) map[string]string {
	out := map[string]string{}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return out
	}
	lc, _ := doc["agy-dart-lifecycle"].(map[string]any)
	for event, v := range lc {
		arr, ok := v.([]any)
		if !ok {
			continue
		}
		for _, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if c, ok := m["command"].(string); ok && c != "" {
				out[event] = c
				break
			}
			if nested, ok := m["hooks"].([]any); ok {
				for _, nh := range nested {
					nm, ok := nh.(map[string]any)
					if !ok {
						continue
					}
					if c, ok := nm["command"].(string); ok && c != "" {
						out[event] = c
						break
					}
				}
			}
		}
	}
	return out
}

func splitDeclaredCommand(cmdStr string) (string, []string) {
	s := strings.TrimSpace(cmdStr)
	if len(s) == 0 {
		return "", nil
	}
	var parts []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			cur.WriteByte(c)
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == ' ' || c == '\t' {
			if cur.Len() > 0 {
				parts = append(parts, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	if len(parts) == 0 {
		return "", nil
	}
	exe := parts[0]
	if runtime.GOOS == "windows" {
		exe = filepath.FromSlash(exe)
	}
	return exe, parts[1:]
}

func hookTestPayload(event, home string) string {
	switch event {
	case "PreToolUse":
		return `{"tool_name":"read_file","tool_input":{"Path":"AGENTS.md"}}`
	case "PreInvocation":
		return fmt.Sprintf(`{"conversationId":"install-flow-conv","contextTokens":42000,"workspaceDir":%q}`, home)
	case "Stop":
		return `{"conversationId":"install-flow-conv"}`
	default:
		return fmt.Sprintf(`{"workspaceDir":%q}`, home)
	}
}

func resolveHookFastBinary(explicit, workspace string) string {
	if strings.TrimSpace(explicit) != "" {
		if st, err := os.Stat(explicit); err == nil && !st.IsDir() {
			return explicit
		}
		return ""
	}
	if runtime.GOOS != "windows" {
		return ""
	}
	candidate := filepath.Join(workspace, "native", "hook-fast-win", "agy-dart-hook.exe")
	if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
		return candidate
	}
	return ""
}

func listRemainingFiles(root string) []string {
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return nil
	}
	var out []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	return out
}

func runCmd(ctx context.Context, exe string, args []string, dir string, env []string) (string, string, int, error) {
	return runCmdWithStdin(ctx, exe, args, dir, env, "")
}

func runCmdWithStdin(ctx context.Context, exe string, args []string, dir string, env []string, stdin string) (string, string, int, error) {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, exe, args...)
	cmd.Dir = dir
	cmd.Env = env
	configureHiddenCmd(cmd)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return outBuf.String(), errBuf.String(), code, err
}

func matchListenURL(line string) string {
	urlRe := regexp.MustCompile(`http://127\.0\.0\.1:\d+`)
	listenRe := regexp.MustCompile(`\[sidecar\] listening on (127\.0\.0\.1:\d+)`)
	if m := urlRe.FindString(line); m != "" {
		return m
	}
	if m := listenRe.FindStringSubmatch(line); len(m) >= 2 {
		return "http://" + m[1]
	}
	return ""
}
