package main

import (
	"agy-dart/internal/index"
	"agy-dart/internal/pathutil"

	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

var pathPool = []string{
	"a.txt",
	"b.js",
	"src/c.txt",
	"src/d.js",
	"src/deep/e.txt",
	"src/deep/f.md",
	"lib/g.txt",
	"lib/h.js",
}

var tokens = []string{"zqalpha", "zqbravo", "zqcobra", "zqdelta", "zqecho1", "zqfoxtr"}

const maxLinesPerFile = 5
const binaryRelPath = "bin/sample.bin"

var binarySamplePayload = []byte{
	0x00, 0x01, 0x02, 0x03, 0x7f, 0x45, 0x4c, 0x46,
	0x00, 0xff, 0xfe, 0x00, 'z', 'q', 'a', 'l', 'p', 'h', 'a', '\n',
}

type searchQuery struct {
	Type    string `json:"type"`
	Pattern string `json:"pattern"`
}

func buildQueries() []searchQuery {
	qs := make([]searchQuery, 0, len(tokens)+3)
	for _, tok := range tokens {
		qs = append(qs, searchQuery{Type: "text", Pattern: tok})
	}
	qs = append(qs,
		searchQuery{Type: "regex", Pattern: "zq(alpha|delta)"},
		searchQuery{Type: "glob", Pattern: "**/*.txt"},
		searchQuery{Type: "glob", Pattern: "**/*.js"},
	)
	return qs
}

type checkerErr struct{ msg string }

func (e checkerErr) Error() string { return e.msg }

type mismatchErr struct{ msg string }

func (e mismatchErr) Error() string { return e.msg }

type mulberry32 struct {
	state uint32
}

func (m *mulberry32) nextFloat() float64 {
	m.state += 0x6d2b79f5
	t := m.state
	t = (t ^ (t >> 15)) * (t | 1)
	t ^= t + (t^(t>>7))*(t|61)
	return float64(t^(t>>14)) / 4294967296.0
}

func (m *mulberry32) pickString(list []string) string {
	idx := int(m.nextFloat() * float64(len(list)))
	if idx >= len(list) {
		idx = len(list) - 1
	}
	return list[idx]
}

func isolatedEnv(homeDir, dbPath, cfgPath string) []string {
	exactSkip := map[string]bool{
		"HOME": true, "USERPROFILE": true, "HOMEDRIVE": true, "HOMEPATH": true, "PORT": true,
	}
	prefixSkip := []string{"ANTIGRAVITY_", "AGY_DART_", "SIDECAR_"}
	var out []string
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(k)
		if exactSkip[upper] {
			continue
		}
		skip := false
		for _, p := range prefixSkip {
			if strings.HasPrefix(upper, p) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		out = append(out, kv)
	}
	out = append(out,
		"HOME="+homeDir,
		"USERPROFILE="+homeDir,
		"AGY_DART_DB_PATH="+dbPath,
		"AGY_DART_CONFIG_PATH="+cfgPath,
	)
	return out
}

type mcpClient struct {
	cmd    *exec.Cmd
	inW    io.WriteCloser
	outR   *bufio.Scanner
	errBuf bytes.Buffer
	nextID int
}

func startFastMCP(binPath string, env []string, dir string) (*mcpClient, error) {
	cmd := exec.Command(binPath, "mcp", "fast")
	cmd.Dir = dir
	cmd.Env = env
	inW, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c := &mcpClient{cmd: cmd, inW: inW}
	cmd.Stderr = &c.errBuf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	c.outR = sc

	if _, err := c.request("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "check-coherence", "version": "1.0.0"},
	}); err != nil {
		_ = c.close()
		return nil, err
	}
	if err := c.notify("notifications/initialized", map[string]any{}); err != nil {
		_ = c.close()
		return nil, err
	}
	return c, nil
}

func (c *mcpClient) notify(method string, params any) error {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	_, err := c.inW.Write(append(b, '\n'))
	return err
}

func (c *mcpClient) request(method string, params any) (json.RawMessage, error) {
	c.nextID++
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      c.nextID,
		"method":  method,
		"params":  params,
	})
	if _, err := c.inW.Write(append(b, '\n')); err != nil {
		return nil, err
	}
	for {
		if !c.outR.Scan() {
			err := c.outR.Err()
			if err == nil {
				err = io.EOF
			}
			return nil, fmt.Errorf("read %s: %w", method, err)
		}
		trimmed := bytes.TrimSpace(c.outR.Bytes())
		if len(trimmed) == 0 {
			continue
		}
		var peek struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(trimmed, &peek) == nil && peek.Method == "roots/list" {
			reply, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      peek.ID,
				"result":  map[string]any{"roots": []any{}},
			})
			if _, err := c.inW.Write(append(reply, '\n')); err != nil {
				return nil, err
			}
			continue
		}
		return append([]byte(nil), trimmed...), nil
	}
}

func (c *mcpClient) callTool(name string, args any) (string, bool, error) {
	raw, err := c.request("tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return "", false, checkerErr{err.Error()}
	}
	var resp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", false, checkerErr{fmt.Sprintf("%s unmarshal: %v", name, err)}
	}
	if resp.Error != nil {
		return "", true, checkerErr{fmt.Sprintf("%s JSON-RPC error %d: %s", name, resp.Error.Code, resp.Error.Message)}
	}
	var text string
	if len(resp.Result.Content) > 0 {
		text = resp.Result.Content[0].Text
	}
	return text, resp.Result.IsError, nil
}

func (c *mcpClient) close() error {
	_ = c.inW.Close()
	waitCh := make(chan error, 1)
	go func() { waitCh <- c.cmd.Wait() }()
	select {
	case err := <-waitCh:
		return err
	case <-time.After(3 * time.Second):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-waitCh
		return nil
	}
}

func splitFileLines(raw []byte) []string {
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func scanDisk(ws string) (map[string][]string, error) {
	files := make(map[string][]string)
	err := filepath.WalkDir(ws, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			rel, err := filepath.Rel(ws, p)
			if err != nil {
				return err
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if bytes.IndexByte(raw, 0) >= 0 {
				return nil
			}
			files[filepath.ToSlash(rel)] = splitFileLines(raw)
		}
		return nil
	})
	return files, err
}

func expectedSearch(files map[string][]string, q searchQuery) (map[string]bool, error) {
	out := make(map[string]bool)
	if q.Type == "glob" {
		ext := q.Pattern[strings.LastIndex(q.Pattern, "."):]
		for rel := range files {
			if strings.HasSuffix(rel, ext) {
				out[rel] = true
			}
		}
		return out, nil
	}
	var re *regexp.Regexp
	if q.Type == "regex" {
		var err error
		re, err = regexp.Compile(q.Pattern)
		if err != nil {
			return nil, err
		}
	}
	for rel, lines := range files {
		for i, line := range lines {
			matched := false
			if re != nil {
				matched = re.MatchString(line)
			} else {
				matched = strings.Contains(line, q.Pattern)
			}
			if matched {
				out[fmt.Sprintf("%s:%d:%s", rel, i+1, line)] = true
			}
		}
	}
	return out, nil
}

var (
	truncRe       = regexp.MustCompile(`(?i)truncat|omitted|\[\.\.\.|…`)
	queryHeaderRe = regexp.MustCompile(`^## Query (\d+) \[(\w+)\] `)
	hitLineRe     = regexp.MustCompile(`^ {2}(\d+): (.*)$`)
	sliceLineRe   = regexp.MustCompile(`^\s*(\d+): ?(.*)$`)
)

func assertNotTruncated(text, what string) error {
	if truncRe.MatchString(text) {
		return checkerErr{fmt.Sprintf("%s output was shortened by byte budget; comparison would be unsound:\n%s", what, text)}
	}
	return nil
}

func parseSearch(text string, queries []searchQuery) ([]map[string]bool, error) {
	if err := assertNotTruncated(text, "batch_search"); err != nil {
		return nil, err
	}
	parts := strings.Split("\n\n"+text, "\n\n## Query ")
	if len(parts) > 0 && parts[0] == "" {
		parts = parts[1:]
	}
	sections := make([]string, len(parts))
	for i, p := range parts {
		sections[i] = "## Query " + p
	}
	if len(sections) != len(queries) {
		return nil, checkerErr{fmt.Sprintf("expected %d query sections, got %d:\n%s", len(queries), len(sections), text)}
	}
	out := make([]map[string]bool, len(sections))
	for idx, sec := range sections {
		lines := strings.Split(sec, "\n")
		m := queryHeaderRe.FindStringSubmatch(lines[0])
		if len(m) < 3 {
			return nil, checkerErr{fmt.Sprintf("unexpected section header: %s", lines[0])}
		}
		qNum, _ := strconv.Atoi(m[1])
		if qNum != idx+1 || m[2] != queries[idx].Type {
			return nil, checkerErr{fmt.Sprintf("unexpected section header %q for query %d (%s)", lines[0], idx+1, queries[idx].Type)}
		}
		set := make(map[string]bool)
		current := ""
		for _, line := range lines[1:] {
			if line == "(no matches)" || line == "(no files matched)" || line == "" {
				continue
			}
			if queries[idx].Type == "glob" {
				set[line] = true
				continue
			}
			if hm := hitLineRe.FindStringSubmatch(line); len(hm) >= 3 {
				if current == "" {
					return nil, checkerErr{fmt.Sprintf("match line before any file line: %s", line)}
				}
				set[fmt.Sprintf("%s:%s:%s", current, hm[1], hm[2])] = true
			} else {
				current = line
			}
		}
		out[idx] = set
	}
	return out, nil
}

func parseSlices(text string, wanted []string) (map[string][]string, error) {
	if err := assertNotTruncated(text, "read_slices"); err != nil {
		return nil, err
	}
	parts := strings.Split("\n\n"+text, "\n\n## Slice: ")
	if len(parts) > 0 && parts[0] == "" {
		parts = parts[1:]
	}
	sections := make([]string, len(parts))
	for i, p := range parts {
		sections[i] = "## Slice: " + p
	}
	if len(sections) != len(wanted) {
		return nil, checkerErr{fmt.Sprintf("expected %d slice sections, got %d:\n%s", len(wanted), len(sections), text)}
	}
	out := make(map[string][]string, len(wanted))
	for idx, sec := range sections {
		lines := strings.Split(sec, "\n")
		rel := wanted[idx]
		if !strings.HasPrefix(lines[0], "## Slice: "+rel) {
			return nil, checkerErr{fmt.Sprintf("unexpected slice header: %s", lines[0])}
		}
		if len(lines) > 1 && strings.HasPrefix(lines[1], "ERROR:") {
			out[rel] = nil
			continue
		}
		var body []string
		for _, line := range lines[1:] {
			if strings.HasPrefix(line, "--- L") {
				continue
			}
			hm := sliceLineRe.FindStringSubmatch(line)
			if len(hm) < 3 {
				return nil, checkerErr{fmt.Sprintf("unexpected slice line: %s", line)}
			}
			ln, _ := strconv.Atoi(hm[1])
			if ln != len(body)+1 {
				return nil, checkerErr{fmt.Sprintf("unexpected slice line number %d (want %d): %s", ln, len(body)+1, line)}
			}
			body = append(body, hm[2])
		}
		if body == nil {
			body = []string{}
		}
		out[rel] = body
	}
	return out, nil
}

func diffSets(expected, actual map[string]bool) (missing, extra []string) {
	for k := range expected {
		if !actual[k] {
			missing = append(missing, k)
		}
	}
	for k := range actual {
		if !expected[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}

func slicesEqual(a, b []string) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var tokenRe = regexp.MustCompile(`zq\w{5}`)

func runWorkspace(client *mcpClient, root, label string, useGit bool, seed uint32, steps int, stealth bool) (int, int, map[string]int, error) {
	ws := filepath.Join(root, label)
	if err := os.MkdirAll(ws, 0o755); err != nil {
		return 0, 0, nil, checkerErr{err.Error()}
	}
	if useGit {
		cmd := exec.Command("git", "init", "-q")
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			return 0, 0, nil, checkerErr{fmt.Sprintf("git init failed: %v\n%s", err, string(out))}
		}
	}

	rng := &mulberry32{state: seed}
	queries := buildQueries()
	rowID := 0
	newLine := func() string {
		rowID++
		return fmt.Sprintf("row%d %s %s", rowID, rng.pickString(tokens), rng.pickString(tokens))
	}
	existing := func() []string {
		var out []string
		for _, rel := range pathPool {
			if _, err := os.Stat(filepath.Join(ws, rel)); err == nil {
				out = append(out, rel)
			}
		}
		return out
	}
	readLines := func(rel string) []string {
		raw, err := os.ReadFile(filepath.Join(ws, rel))
		if err != nil {
			return nil
		}
		return splitFileLines(raw)
	}
	swapToken := func(line string) string {
		loc := tokenRe.FindStringIndex(line)
		if loc == nil {
			return ""
		}
		cur := line[loc[0]:loc[1]]
		var cands []string
		for _, tok := range tokens {
			if tok != cur {
				cands = append(cands, tok)
			}
		}
		next := rng.pickString(cands)
		return line[:loc[0]] + next + line[loc[1]:]
	}
	tokenLineIndexes := func(lines []string) []int {
		var idx []int
		for i, l := range lines {
			if tokenRe.MatchString(l) {
				idx = append(idx, i)
			}
		}
		return idx
	}

	var history []string
	opCounts := make(map[string]int)
	comparisons := 0

	fail := func(what, detail string) error {
		start := len(history) - 6
		if start < 0 {
			start = 0
		}
		tail := strings.Join(history[start:], "\n    ")
		stealthFlag := ""
		if stealth {
			stealthFlag = " --stealth"
		}
		return mismatchErr{fmt.Sprintf(
			"STALE OR WRONG ANSWER in workspace %q (seed %d)\n  %s\n%s\n  last steps:\n    %s\n  reproduce: go run .agents/skills/formal-index-coherence/scripts/check-coherence.go --seed %d --steps %d%s",
			label, seed, what, detail, tail, seed, steps, stealthFlag,
		)}
	}

	compareAll := func(stepLabel string) error {
		truth, err := scanDisk(ws)
		if err != nil {
			return checkerErr{err.Error()}
		}
		searchTxt, isErr, err := client.callTool("batch_search", map[string]any{
			"cwd":     ws,
			"queries": queries,
		})
		if err != nil {
			return err
		}
		if isErr {
			return checkerErr{"batch_search failed: " + searchTxt}
		}
		gotSearch, err := parseSearch(searchTxt, queries)
		if err != nil {
			return err
		}
		for idx, q := range queries {
			exp, err := expectedSearch(truth, q)
			if err != nil {
				return checkerErr{err.Error()}
			}
			comparisons++
			missing, extra := diffSets(exp, gotSearch[idx])
			if len(missing) > 0 || len(extra) > 0 {
				return fail(
					fmt.Sprintf("%s: batch_search [%s] %s differs from disk", stepLabel, q.Type, q.Pattern),
					fmt.Sprintf("  on disk but not returned: %v\n  returned but not on disk: %v", missing, extra),
				)
			}
		}

		slicePool := append(append([]string(nil), pathPool...), binaryRelPath)
		sliceReq := make([]map[string]any, 0, len(slicePool))
		for _, rel := range slicePool {
			sliceReq = append(sliceReq, map[string]any{
				"path":   rel,
				"ranges": [][2]int{{1, 50}},
			})
		}
		sliceTxt, isErr, err := client.callTool("read_slices", map[string]any{
			"cwd":    ws,
			"slices": sliceReq,
		})
		if err != nil {
			return err
		}
		if isErr {
			return checkerErr{"read_slices failed: " + sliceTxt}
		}
		gotSlices, err := parseSlices(sliceTxt, slicePool)
		if err != nil {
			return err
		}
		for _, rel := range slicePool {
			want := truth[rel]
			got := gotSlices[rel]
			comparisons++
			if !slicesEqual(want, got) {
				return fail(
					fmt.Sprintf("%s: read_slices %s differs from disk", stepLabel, rel),
					fmt.Sprintf("  on disk:  %q\n  returned: %q", want, got),
				)
			}
		}
		return nil
	}

	opCreate := func() (string, error) {
		var free []string
		for _, rel := range pathPool {
			if _, err := os.Stat(filepath.Join(ws, rel)); os.IsNotExist(err) {
				free = append(free, rel)
			}
		}
		if len(free) == 0 {
			return "", nil
		}
		rel := rng.pickString(free)
		abs := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(abs, []byte(newLine()+"\n"+newLine()+"\n"), 0o644); err != nil {
			return "", err
		}
		return "create " + rel + " (direct write)", nil
	}

	opAppend := func() (string, error) {
		var have []string
		for _, rel := range existing() {
			if len(readLines(rel)) <= maxLinesPerFile {
				have = append(have, rel)
			}
		}
		if len(have) == 0 {
			return "", nil
		}
		rel := rng.pickString(have)
		abs := filepath.Join(ws, rel)
		f, err := os.OpenFile(abs, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return "", err
		}
		_, wErr := f.WriteString(newLine() + "\n")
		cErr := f.Close()
		if wErr != nil {
			return "", wErr
		}
		if cErr != nil {
			return "", cErr
		}
		return "append line to " + rel + " (direct write)", nil
	}

	opSameLength := func() (string, error) {
		var have []string
		for _, rel := range existing() {
			if len(tokenLineIndexes(readLines(rel))) > 0 {
				have = append(have, rel)
			}
		}
		if len(have) == 0 {
			return "", nil
		}
		rel := rng.pickString(have)
		abs := filepath.Join(ws, rel)
		before, err := os.Stat(abs)
		if err != nil {
			return "", err
		}
		lines := readLines(rel)
		idxs := tokenLineIndexes(lines)
		pickIdx := idxs[int(rng.nextFloat()*float64(len(idxs)))%len(idxs)]
		lines[pickIdx] = swapToken(lines[pickIdx])
		if err := os.WriteFile(abs, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			return "", err
		}
		after, err := os.Stat(abs)
		if err != nil {
			return "", err
		}
		if after.Size() != before.Size() {
			return "", checkerErr{"same-length edit changed file size"}
		}
		note := "direct write"
		if stealth {
			if err := os.Chtimes(abs, before.ModTime(), before.ModTime()); err != nil {
				return "", err
			}
			note = "direct write, mtime restored"
		}
		return fmt.Sprintf("same-length edit of %s line %d (%s)", rel, pickIdx+1, note), nil
	}

	opRemove := func() (string, error) {
		have := existing()
		if len(have) <= 1 {
			return "", nil
		}
		rel := rng.pickString(have)
		if err := os.Remove(filepath.Join(ws, rel)); err != nil {
			return "", err
		}
		return "delete " + rel, nil
	}

	opApplyHunk := func() (string, error) {
		var have []string
		for _, rel := range existing() {
			if len(tokenLineIndexes(readLines(rel))) > 0 {
				have = append(have, rel)
			}
		}
		if len(have) == 0 {
			return "", nil
		}
		rel := rng.pickString(have)
		lines := readLines(rel)
		idxs := tokenLineIndexes(lines)
		pickIdx := idxs[int(rng.nextFloat()*float64(len(idxs)))%len(idxs)]
		sameLen := rng.nextFloat() < 0.6
		repl := newLine()
		if sameLen {
			repl = swapToken(lines[pickIdx])
		}
		txt, isErr, err := client.callTool("apply_edits", map[string]any{
			"cwd": ws,
			"edits": []map[string]any{{
				"path": rel,
				"hunks": []map[string]any{{
					"target":      lines[pickIdx],
					"replacement": repl,
				}},
			}},
		})
		if err != nil {
			return "", err
		}
		if isErr {
			return "", checkerErr{"apply_edits refused valid edit: " + txt}
		}
		kind := "new line text"
		if sameLen {
			kind = "same length"
		}
		return fmt.Sprintf("apply_edits hunk on %s line %d (%s)", rel, pickIdx+1, kind), nil
	}

	opApplyCreate := func() (string, error) {
		rel := rng.pickString(pathPool)
		txt, isErr, err := client.callTool("apply_edits", map[string]any{
			"cwd": ws,
			"edits": []map[string]any{{
				"path":      rel,
				"create":    newLine() + "\n" + newLine() + "\n",
				"overwrite": true,
			}},
		})
		if err != nil {
			return "", err
		}
		if isErr {
			return "", checkerErr{"apply_edits create refused: " + txt}
		}
		return "apply_edits create/overwrite " + rel, nil
	}

	opBinaryToggle := func() (string, error) {
		abs := filepath.Join(ws, binaryRelPath)
		raw, err := os.ReadFile(abs)
		if os.IsNotExist(err) {
			if mkErr := os.MkdirAll(filepath.Dir(abs), 0o755); mkErr != nil {
				return "", mkErr
			}
			if wErr := os.WriteFile(abs, binarySamplePayload, 0o644); wErr != nil {
				return "", wErr
			}
			return "create binary " + binaryRelPath, nil
		}
		if err != nil {
			return "", err
		}
		if bytes.IndexByte(raw, 0) >= 0 {
			if wErr := os.WriteFile(abs, []byte(newLine()+"\n"+newLine()+"\n"), 0o644); wErr != nil {
				return "", wErr
			}
			return "convert binary->text " + binaryRelPath, nil
		}
		if rng.nextFloat() < 0.5 {
			if wErr := os.WriteFile(abs, binarySamplePayload, 0o644); wErr != nil {
				return "", wErr
			}
			return "convert text->binary " + binaryRelPath, nil
		}
		if rErr := os.Remove(abs); rErr != nil {
			return "", rErr
		}
		return "delete " + binaryRelPath, nil
	}

	opNames := []string{"create", "create", "append", "sameLength", "sameLength", "remove", "applyHunk", "applyHunk", "applyCreate", "binaryToggle"}
	runOp := func(name string) (string, error) {
		switch name {
		case "create":
			return opCreate()
		case "append":
			return opAppend()
		case "sameLength":
			return opSameLength()
		case "remove":
			return opRemove()
		case "applyHunk":
			return opApplyHunk()
		case "applyCreate":
			return opApplyCreate()
		case "binaryToggle":
			return opBinaryToggle()
		default:
			return "", nil
		}
	}

	if _, err := opCreate(); err != nil {
		return 0, 0, nil, err
	}
	if _, err := opCreate(); err != nil {
		return 0, 0, nil, err
	}
	if err := compareAll("initial state"); err != nil {
		return 0, 0, nil, err
	}

	doneSteps := 0
	for step := 1; step <= steps; step++ {
		var desc, name string
		for desc == "" {
			name = rng.pickString(opNames)
			var err error
			desc, err = runOp(name)
			if err != nil {
				return doneSteps, comparisons, opCounts, err
			}
		}
		opCounts[name]++
		doneSteps++
		history = append(history, fmt.Sprintf("step %d: %s", step, desc))
		if err := compareAll(fmt.Sprintf("after step %d (%s)", step, desc)); err != nil {
			return doneSteps, comparisons, opCounts, err
		}
		if step%10 == 0 {
			if err := compareAll(fmt.Sprintf("repeat query after step %d (%s)", step, desc)); err != nil {
				return doneSteps, comparisons, opCounts, err
			}
		}
	}
	return doneSteps, comparisons, opCounts, nil
}

func runPoolEvictionCheck(client *mcpClient, root string, seed uint32, steps int, stealth bool) (int, error) {
	targetWs := filepath.Join(root, "evict-target")
	if err := os.MkdirAll(targetWs, 0o755); err != nil {
		return 0, checkerErr{err.Error()}
	}
	targetFile := filepath.Join(targetWs, "a.txt")
	if err := os.WriteFile(targetFile, []byte("row1 zqalpha zqbravo\n"), 0o644); err != nil {
		return 0, checkerErr{err.Error()}
	}
	if err := os.WriteFile(filepath.Join(targetWs, "pool_ready.probe"), nil, 0o644); err != nil {
		return 0, checkerErr{err.Error()}
	}

	queries := buildQueries()
	probeQueries := []searchQuery{{Type: "glob", Pattern: "*.probe"}}
	queryWS := func(ws string) (string, error) {
		txt, isErr, err := client.callTool("batch_search", map[string]any{
			"cwd":     ws,
			"queries": queries,
		})
		if err != nil {
			return "", err
		}
		if isErr {
			return "", checkerErr{"batch_search failed: " + txt}
		}
		return txt, nil
	}
	waitUntilPooled := func(ws string) error {
		deadline := time.Now().Add(10 * time.Second)
		for {
			txt, isErr, err := client.callTool("batch_search", map[string]any{
				"cwd":     ws,
				"queries": probeQueries,
			})
			if err != nil {
				return err
			}
			if isErr {
				return checkerErr{"batch_search probe failed: " + txt}
			}
			got, err := parseSearch(txt, probeQueries)
			if err != nil {
				return err
			}
			if len(got[0]) == 0 {
				return nil
			}
			if time.Now().After(deadline) {
				return checkerErr{fmt.Sprintf("timed out waiting for Pool workspace build for %s", ws)}
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	if _, err := queryWS(targetWs); err != nil {
		return 0, err
	}
	if err := waitUntilPooled(targetWs); err != nil {
		return 0, err
	}
	if _, err := queryWS(targetWs); err != nil {
		return 0, err
	}

	for i := 1; i <= 4; i++ {
		sib := filepath.Join(root, fmt.Sprintf("evict-pad-%d", i))
		if err := os.MkdirAll(sib, 0o755); err != nil {
			return 0, checkerErr{err.Error()}
		}
		if err := os.WriteFile(filepath.Join(sib, "pad.txt"), []byte(fmt.Sprintf("pad%d zqecho1\n", i)), 0o644); err != nil {
			return 0, checkerErr{err.Error()}
		}
		if err := os.WriteFile(filepath.Join(sib, "pool_ready.probe"), nil, 0o644); err != nil {
			return 0, checkerErr{err.Error()}
		}
		if _, err := queryWS(sib); err != nil {
			return 0, err
		}
		if err := waitUntilPooled(sib); err != nil {
			return 0, err
		}
		if _, err := queryWS(sib); err != nil {
			return 0, err
		}
	}

	if err := os.WriteFile(targetFile, []byte("row1 zqdelta zqfoxtr updated\n"), 0o644); err != nil {
		return 0, checkerErr{err.Error()}
	}

	if _, err := queryWS(targetWs); err != nil {
		return 0, err
	}
	if err := waitUntilPooled(targetWs); err != nil {
		return 0, err
	}

	txt, err := queryWS(targetWs)
	if err != nil {
		return 0, err
	}
	gotSearch, err := parseSearch(txt, queries)
	if err != nil {
		return 0, err
	}
	truth, err := scanDisk(targetWs)
	if err != nil {
		return 0, checkerErr{err.Error()}
	}
	comparisons := 0
	for idx, q := range queries {
		exp, err := expectedSearch(truth, q)
		if err != nil {
			return comparisons, checkerErr{err.Error()}
		}
		comparisons++
		missing, extra := diffSets(exp, gotSearch[idx])
		if len(missing) > 0 || len(extra) > 0 {
			stealthFlag := ""
			if stealth {
				stealthFlag = " --stealth"
			}
			return comparisons, mismatchErr{fmt.Sprintf(
				"STALE OR WRONG ANSWER in workspace %q (seed %d)\n  after Pool eviction and rebuild: batch_search [%s] %s differs from disk\n  on disk but not returned: %v\n  returned but not on disk: %v\n  reproduce: go run .agents/skills/formal-index-coherence/scripts/check-coherence.go --seed %d --steps %d%s",
				"evict-target", seed, q.Type, q.Pattern, missing, extra, seed, steps, stealthFlag,
			)}
		}
	}
	return comparisons, nil
}

// Exercise the publication boundary directly. A later batch_search would
// call Sync again and mask a stale WaitBrief result.
func checkSnapshots(root string) error {
	dir := filepath.Join(root, "persist")
	snapDir := filepath.Join(root, "snapshot")
	for _, d := range []string{dir, snapDir} {
		if err := os.Mkdir(d, 0700); err != nil {
			return err
		}
	}
	confirmed, err := pathutil.ConfirmRoot(dir)
	if err != nil {
		return err
	}
	real := confirmed.Real()
	write := func(name, body string) error { return os.WriteFile(filepath.Join(dir, name), []byte(body), 0600) }
	for name, body := range map[string]string{"a.txt": "OriginalA", "drop.txt": "VanishingB", "binary.txt": "\x00\x00\x00\x00"} {
		if err := write(name, body); err != nil {
			return err
		}
	}
	pool := func() *index.Pool {
		p := index.NewPool(2, index.DefaultFullBudgetBytes)
		p.SetSnapshotDir(snapDir)
		return p
	}
	p := pool()
	if p.WaitBrief(real, 0) != nil {
		return fmt.Errorf("nonblocking cold WaitBrief returned a workspace")
	}
	first, err := p.GetOrBuild(real)
	p.Close()
	if err != nil {
		return err
	}
	if p.Get(real) != nil {
		return fmt.Errorf("Close retained a workspace")
	}
	// Close does not join asynchronous snapshot writers.
	var files []string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		files, err = filepath.Glob(filepath.Join(snapDir, "*.agyfst"))
		if err != nil || len(files) > 0 {
			break
		}
	}
	if err != nil || len(files) != 1 {
		return fmt.Errorf("expected one snapshot after Close, got %v (%v)", files, err)
	}
	file := files[0]
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(data, []byte("AGYFST04")) {
		return fmt.Errorf("expected AGYFST04")
	}
	loaded, err := index.LoadSnapshot(file, real, index.DefaultFullBudgetBytes)
	if err != nil {
		return fmt.Errorf("decode v4: %w", err)
	}
	if loaded.ID() == first.ID() {
		return fmt.Errorf("snapshot reused workspace ID")
	}
	if _, err := index.LoadSnapshot(file, pathutil.Abs(snapDir), index.DefaultFullBudgetBytes); err == nil {
		return fmt.Errorf("accepted foreign root")
	}

	check := func(ws *index.Workspace, rel, needle string) error {
		ids, ok := ws.LookupCandidates(needle, true)
		if ok {
			for _, id := range ids {
				rec, text, fresh := ws.ReadFreshContent(int(id))
				if fresh && rec.RelPosix == rel && string(text) == needle {
					return nil
				}
			}
		}
		return fmt.Errorf("SnapshotCoherence: missing %s = %q in fresh candidates %v", rel, needle, ids)
	}
	if err := check(loaded, "a.txt", "OriginalA"); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, "drop.txt")); err != nil {
		return err
	}
	changes := map[string]string{"a.txt": "OmegaReplacementZZ", "new.txt": "QQNewFile", "binary.txt": "FormerBinaryXX"}
	for rel, body := range changes {
		if err := write(rel, body); err != nil {
			return err
		}
	}
	p = pool()
	defer p.Close()
	ws := p.WaitBrief(real, 5*time.Second)
	if ws == nil || ws.Mode() != index.ModeTrigramOnly || ws.ID() == first.ID() || p.WaitBrief(real, 0) != ws {
		return fmt.Errorf("WaitBrief failed to publish a fresh v4 workspace")
	}
	for rel, body := range changes {
		if err := check(ws, rel, body); err != nil {
			return err
		}
	}
	if id, ok := ws.LookupByRel("drop.txt"); ok {
		if _, _, live := ws.ReadFreshContent(id); live {
			return fmt.Errorf("deleted file still readable")
		}
	}
	gen := ws.Generation()
	const edited = "EditedAfterPublish"
	if err := write("a.txt", edited); err != nil {
		return err
	}
	if err := p.Invalidate(real, []pathutil.Abs{pathutil.Abs(filepath.Join(string(real), "a.txt"))}); err != nil {
		return err
	}
	if ws.Generation() <= gen {
		return fmt.Errorf("invalidated without advancing generation")
	}
	if err := check(ws, "a.txt", edited); err != nil {
		return err
	}
	p.Close()
	if p.Get(real) != nil {
		return fmt.Errorf("publication survived Close")
	}
	if got, err := p.GetOrBuild(real); err == nil || got != nil || p.Get(real) != nil {
		return fmt.Errorf("NoPublishAfterClose: closed pool published a flight")
	}

	data[len(data)-1] ^= 1
	if err := os.WriteFile(file, data, 0600); err != nil {
		return err
	}
	if _, err := index.LoadSnapshot(file, real, index.DefaultFullBudgetBytes); err == nil {
		return fmt.Errorf("accepted corrupted v4 body")
	}
	rebuilt := pool()
	defer rebuilt.Close()
	fresh, err := rebuilt.GetOrBuild(real)
	if err != nil {
		return err
	}
	if err := check(fresh, "a.txt", edited); err != nil {
		return err
	}
	rebuilt.Close()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		_, err = index.LoadSnapshot(file, real, index.DefaultFullBudgetBytes)
		if err == nil {
			break
		}
		if time.Now().After(end) {
			return fmt.Errorf("failed to replace corrupt snapshot: %w", err)
		}
	}
	fmt.Println("  AGYFST04: round trip, WaitBrief, invalidate, Close and corruption fallback PASS")
	return nil
}

func main() { os.Exit(run()) }
func run() int {
	var (
		seedFlag  int64
		stepsFlag int
		binFlag   string
		wsFlag    string
		stealth   bool
		keep      bool
	)
	flag.Int64Var(&seedFlag, "seed", -1, "PRNG seed (default: derived from time and PID)")
	flag.IntVar(&stepsFlag, "steps", 60, "number of random mutation steps per workspace")
	flag.StringVar(&binFlag, "bin", "", "path to prebuilt agy-dart binary (optional)")
	flag.StringVar(&wsFlag, "workspace", ".", "agy-dart repository root used when building binary")
	flag.BoolVar(&stealth, "stealth", false, "restore mtime after same-length direct writes")
	flag.BoolVar(&keep, "keep", false, "keep temporary sandbox directory")
	flag.Parse()

	if stepsFlag < 1 {
		fmt.Println("check-coherence could not run: --steps must be >= 1")
		return 2
	}
	var seed uint32
	if seedFlag < 0 {
		seed = uint32(time.Now().UnixNano() ^ int64(os.Getpid()<<8))
	} else {
		seed = uint32(seedFlag)
	}

	root, err := os.MkdirTemp("", "agy-dart-coherence-*")
	if err != nil {
		fmt.Printf("check-coherence could not run: %v\n", err)
		return 2
	}
	defer func() {
		if keep {
			fmt.Printf("sandbox kept at %s\n", root)
		} else {
			_ = os.RemoveAll(root)
		}
	}()

	home := filepath.Join(root, "home")
	_ = os.MkdirAll(home, 0o755)
	cfgPath := filepath.Join(root, "config.json")
	dbPath := filepath.Join(root, "state.db")
	_ = os.WriteFile(cfgPath, []byte("{}\n"), 0o644)

	binPath := binFlag
	if binPath == "" {
		exe := "agy-dart"
		if runtime.GOOS == "windows" {
			exe = "agy-dart.exe"
		}
		binPath = filepath.Join(root, exe)
		buildCmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", binPath, "./cmd/agy-dart")
		buildCmd.Dir = wsFlag
		buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := buildCmd.CombinedOutput(); err != nil {
			fmt.Printf("check-coherence could not run: go build failed: %v\n%s\n", err, string(out))
			return 2
		}
	}

	// Exercise ALTER TABLE on a disposable pre-upgrade event row. A fresh
	// database with the column already present would bypass this path.
	const migration = `
package store

import "testing"

func TestFormalLegacyEventMigration(t *testing.T) {
	db := openTestDB(t)
	for _, sql := range []string{
		"ALTER TABLE events DROP COLUMN output_bytes",
		"INSERT INTO events(session_id, worktree, agent, kind, tool, bytes, sandbox_bytes, returned_bytes, created_at, accessed_at) VALUES ('old','ws','antigravity','execution','ctx_execute',100,100,0,'2020-01-01T00:00:00Z','2020-01-01T00:00:00Z')",
	} {
		if _, err := db.raw.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	if db.probeFastPath() {
		t.Fatal("legacy schema accepted without output_bytes")
	}
	if err := db.ensureSchema(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.raw.QueryRow("SELECT count(*) FROM events WHERE session_id='old' AND output_bytes IS NULL").Scan(&count); err != nil || count != 1 {
		t.Fatal("legacy event lost or output_bytes fabricated", count, err)
	}
}
`
	repo, err := filepath.Abs(wsFlag)
	if err != nil {
		fmt.Println(err)
		return 2
	}
	src := filepath.Join(root, "migration_test.go")
	overlay := filepath.Join(root, "store.json")
	mapping, err := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(repo, "internal", "store", "formal_migration_test.go"): src}})
	if err != nil {
		fmt.Println(err)
		return 2
	}
	if err = os.WriteFile(src, []byte(migration), 0600); err != nil {
		fmt.Println(err)
		return 2
	}
	if err = os.WriteFile(overlay, mapping, 0600); err != nil {
		fmt.Println(err)
		return 2
	}
	for _, test := range []struct{ pkg, pattern string }{
		{"ignore", "Test(GitInfoExcludeAndPrecedence)"},
		{"index", "Test(SnapshotV4DetectsIdenticalStatWriteAcrossRestart|PoolDiscardsPreCT01SnapshotWithIdenticalStatWrite|SnapshotV4RejectsTrailingPostingsBytesWithRecomputedCRC)"},
		{"index", "Test(WarmSyncRebuildsMatcherOnExternalGitignore|WarmSyncDetectsPreservedStatGitignoreEdit|PoolRebuildsWhenGitignoreCreatedOfflineBeforeSnapshotLoad|WorkspaceWatcherExternalIgnoreAndIdenticalStatWrite)"},
		{"index", "Test(SnapshotV4CodecRoundTripIntegrityAndCompressionRatio|PoolInvalidateQueuedDuringInflightBuild|InvalidateBlocksSymlinkParentEscapeAndTracksCorpusBytes|SnapshotCorruptAndTruncatedRejectedCleanly)"},
		{"store", "Test(FormalLegacyEventMigration|PurgeStaleParsesEventTimestamps|SavingsAccountingComparableOutputAndLegacyIsolation)"},
	} {
		cmd := exec.Command("go", "test", "-overlay", overlay, "-count=1", "-v", "-run", "^"+test.pattern+"$", "./internal/"+test.pkg)
		cmd.Dir = wsFlag
		data, err := cmd.CombinedOutput()
		fmt.Print(string(data))
		for _, name := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(test.pattern, "Test("), ")"), "|") {
			if err != nil || !bytes.Contains(data, []byte("--- PASS: Test"+name+" (")) {
				fmt.Println("FAIL: missing passing test", name)
				return 1
			}
		}
	}
	if err := checkSnapshots(root); err != nil {
		fmt.Println("FAIL:", err)
		return 1
	}
	env := isolatedEnv(home, dbPath, cfgPath)
	client, err := startFastMCP(binPath, env, root)
	if err != nil {
		fmt.Printf("check-coherence could not run: %v\n", err)
		return 2
	}
	defer func() { _ = client.close() }()

	fmt.Printf("check-coherence: binary %s\n", binPath)
	fmt.Printf("check-coherence: seed %d, %d steps per workspace\n", seed, stepsFlag)

	for _, wsSpec := range []struct {
		label  string
		useGit bool
	}{
		{"git-workspace", true},
		{"plain-workspace", false},
	} {
		doneSteps, comparisons, opCounts, err := runWorkspace(client, root, wsSpec.label, wsSpec.useGit, seed, stepsFlag, stealth)
		if err != nil {
			var mm mismatchErr
			if errors.As(err, &mm) {
				fmt.Println(mm.Error())
				fmt.Println("FAIL")
				return 1
			}
			fmt.Printf("check-coherence could not run: %v\n", err)
			return 2
		}
		keys := make([]string, 0, len(opCounts))
		for k := range opCounts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%d", k, opCounts[k]))
		}
		fmt.Printf("  %s: %d steps, %d comparisons, 0 mismatches (%s)\n", wsSpec.label, doneSteps, comparisons, strings.Join(parts, " "))
	}

	evictComparisons, err := runPoolEvictionCheck(client, root, seed, stepsFlag, stealth)
	if err != nil {
		var mm mismatchErr
		if errors.As(err, &mm) {
			fmt.Println(mm.Error())
			fmt.Println("FAIL")
			return 1
		}
		fmt.Printf("check-coherence could not run: %v\n", err)
		return 2
	}
	fmt.Printf("  pool-eviction: %d comparisons, 0 mismatches\n", evictComparisons)

	if client.errBuf.Len() > 0 {
		fmt.Printf("check-coherence could not run: fast MCP wrote to stderr: %s\n", client.errBuf.String())
		return 2
	}

	fmt.Println("PASS: every batch_search and read_slices answer matched a fresh scan of the disk")
	return 0
}
