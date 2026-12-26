package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type cuaClient struct {
	bin         string
	available   bool
	wasRunning  bool
	startedByUs bool
	stoppedByUs bool
	session     string
	startErr    string
}

func resolveCUAClient(explicit string, mode string, session string) *cuaClient {
	c := &cuaClient{session: session}
	if mode == "builtin" {
		return c
	}
	if strings.TrimSpace(explicit) != "" {
		c.bin = explicit
		c.available = true
		return c
	}
	if p, err := exec.LookPath("cua-driver"); err == nil {
		c.bin = p
		c.available = true
	}
	return c
}

func (c *cuaClient) status(ctx context.Context) (bool, string, error) {
	if !c.available || c.bin == "" {
		return false, "", fmt.Errorf("cua-driver not available")
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, c.bin, "status")
	configureHiddenCmd(cmd)
	out, err := cmd.CombinedOutput()
	txt := strings.TrimSpace(string(out))
	lower := strings.ToLower(txt)
	if err == nil && !strings.Contains(lower, "not running") && strings.Contains(lower, "running") {
		return true, txt, nil
	}
	return false, txt, nil
}

func (c *cuaClient) ensureRunning(ctx context.Context) error {
	if !c.available {
		return fmt.Errorf("cua-driver executable not found")
	}
	running, statusOut, _ := c.status(ctx)
	if running {
		c.wasRunning = true
		return nil
	}
	_ = statusOut

	cmd := exec.Command(c.bin, "serve", "--no-overlay")
	configureDetachedHiddenCmd(cmd)
	if err := cmd.Start(); err != nil {
		c.startErr = err.Error()
		return fmt.Errorf("cua-driver serve start failed: %w", err)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	c.startedByUs = true

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		ok, _, _ := c.status(ctx)
		if ok {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	c.startErr = "daemon did not report running within 10s"
	return fmt.Errorf("cua-driver serve did not become ready within 10s")
}

func (c *cuaClient) stopIfStarted(ctx context.Context) error {
	if !c.available || !c.startedByUs || c.wasRunning {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, c.bin, "stop")
	configureHiddenCmd(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("cua-driver stop failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	c.stoppedByUs = true
	return nil
}

func (c *cuaClient) call(ctx context.Context, tool string, args any, screenshotOut string) (string, error) {
	if !c.available {
		return "", fmt.Errorf("cua-driver not available")
	}
	cliArgs := []string{"call"}
	if screenshotOut != "" {
		cliArgs = append(cliArgs, "--screenshot-out-file", screenshotOut)
	}
	cliArgs = append(cliArgs, tool)
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return "", err
		}
		cliArgs = append(cliArgs, string(b))
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, c.bin, cliArgs...)
	configureHiddenCmd(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		return stdout.String(), fmt.Errorf("cua-driver call %s failed: %w (stderr=%q stdout=%q)", tool, err, strings.TrimSpace(stderr.String()), truncateStr(strings.TrimSpace(stdout.String()), 400))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (c *cuaClient) listWindows(ctx context.Context) ([]map[string]any, error) {
	raw, err := c.call(ctx, "list_windows", map[string]any{}, "")
	if err != nil {
		return nil, err
	}
	return extractWindowsArray(raw), nil
}

func extractWindowsArray(raw string) []map[string]any {
	var top map[string]any
	if json.Unmarshal([]byte(raw), &top) == nil {
		for _, k := range []string{"windows", "items", "result"} {
			if arr, ok := top[k].([]any); ok {
				return anySliceToMaps(arr)
			}
		}
	}
	var arr []any
	if json.Unmarshal([]byte(raw), &arr) == nil {
		return anySliceToMaps(arr)
	}
	return nil
}

func anySliceToMaps(in []any) []map[string]any {
	out := make([]map[string]any, 0, len(in))
	for _, v := range in {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func (c *cuaClient) findWindowForPID(ctx context.Context, pid int, titleSubstr string) (int64, map[string]any, error) {
	wins, err := c.listWindows(ctx)
	if err != nil {
		return 0, nil, err
	}
	for _, w := range wins {
		wpid := intFromAny(w["pid"])
		if pid > 0 && wpid != pid {
			continue
		}
		if titleSubstr != "" {
			title := strings.ToLower(fmt.Sprint(w["title"]))
			if !strings.Contains(title, strings.ToLower(titleSubstr)) {
				continue
			}
		}
		wid := int64FromAny(w["window_id"])
		if wid == 0 {
			wid = int64FromAny(w["id"])
		}
		if wid != 0 {
			return wid, w, nil
		}
	}
	return 0, nil, fmt.Errorf("cua-driver list_windows found no window for pid=%d title~=%q (count=%d)", pid, titleSubstr, len(wins))
}

func (c *cuaClient) setWindowFrame(ctx context.Context, pid int, windowID int64, x, y, w, h int) error {
	_, err := c.call(ctx, "set_window_frame", map[string]any{
		"session":   c.session,
		"pid":       pid,
		"window_id": windowID,
		"x":         x,
		"y":         y,
		"width":     w,
		"height":    h,
	}, "")
	return err
}

func (c *cuaClient) clipboardRead(ctx context.Context) (string, error) {
	raw, err := c.call(ctx, "clipboard_read", map[string]any{"include_text": true}, "")
	if err != nil {
		raw, err = c.call(ctx, "clipboard_read", map[string]any{}, "")
		if err != nil {
			return "", err
		}
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) == nil {
		for _, k := range []string{"text", "plain_text", "value"} {
			if s, ok := m[k].(string); ok {
				return s, nil
			}
		}
	}
	return raw, nil
}

func intFromAny(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	}
	return 0
}

func int64FromAny(v any) int64 {
	switch t := v.(type) {
	case float64:
		return int64(t)
	case int:
		return int64(t)
	case int64:
		return t
	case json.Number:
		n, _ := t.Int64()
		return n
	}
	return 0
}
