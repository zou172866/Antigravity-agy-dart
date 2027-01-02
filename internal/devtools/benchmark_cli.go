package devtools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"agy-dart/internal/clifilter"
	"agy-dart/internal/config"
	"agy-dart/internal/filters"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

const (
	DefaultCLIBenchmarkIterations = 5
	MaxCLIBenchmarkIterations     = 200
)

type CLIBenchmarkOptions struct {
	Iterations int
	JSON       bool
	BinaryPath string
	HookRunner func(ctx context.Context, stdin []byte, env config.Env, cwd string) ([]byte, int, error)
}

type CLIBenchmarkCase struct {
	Name        string  `json:"name"`
	Category    string  `json:"category"`
	Mode        string  `json:"mode"`
	Iterations  int     `json:"iterations"`
	P50Ms       float64 `json:"p50Ms"`
	P95Ms       float64 `json:"p95Ms"`
	InputBytes  int     `json:"inputBytes,omitempty"`
	OutputBytes int     `json:"outputBytes,omitempty"`
	Note        string  `json:"note,omitempty"`
}

type CLIBenchmarkReport struct {
	Target     string             `json:"target"`
	Isolated   bool               `json:"isolated"`
	Iterations int                `json:"iterations"`
	Platform   string             `json:"platform"`
	Cases      []CLIBenchmarkCase `json:"cases"`
}

func CLIBenchmarkHelp() string {
	return `Usage: agy-dart benchmark cli [options]

Run isolated end-to-end latency benchmarks (P50 / P95 in ms) for the CLI output
filter engine, PreToolUse hook pass-through/rewrite paths (with and without SQLite),
and cli-filter end-to-end execution + FTS5 indexing.

All runs use an isolated temporary directory and temporary database; real
~/.agy-dart and ~/.gemini state is never read or modified.

Options:
  --iterations <N>             Iterations per benchmark case (default: 5, max: 200)
  --json                       Emit JSON report
  -h, --help                   Show this help`
}

func BenchmarkCLI(ctx context.Context, _ config.Env, opts CLIBenchmarkOptions) (CLIBenchmarkReport, error) {
	iters := opts.Iterations
	if iters <= 0 {
		iters = DefaultCLIBenchmarkIterations
	}
	if iters > MaxCLIBenchmarkIterations {
		iters = MaxCLIBenchmarkIterations
	}

	tmpDir, err := os.MkdirTemp("", "agy-dart-bench-cli-*")
	if err != nil {
		return CLIBenchmarkReport{}, fmt.Errorf("create isolated temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	wsDir := filepath.Join(tmpDir, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		return CLIBenchmarkReport{}, fmt.Errorf("create bench workspace: %w", err)
	}

	rep := CLIBenchmarkReport{
		Target:     "cli",
		Isolated:   true,
		Iterations: iters,
		Platform:   runtime.GOOS + "/" + runtime.GOARCH,
		Cases:      make([]CLIBenchmarkCase, 0, 8),
	}

	// 1. Pure filter engine benchmarks (in-process).
	testRule, _ := filters.Match(filters.Builtin(), "go test ./...", security.ShellAuto)
	genericRule := filters.Rule{ID: "generic"}
	budget := utf8cap.Budget(utf8cap.MaxWireBytes - 1)

	shortSample := buildBenchShortOutput()
	oneMiBLog := buildBenchRepetitiveLog(1 << 20)
	largeJSON := buildBenchLargeJSON(256 << 10)

	filterCases := []struct {
		name  string
		rule  filters.Rule
		input string
		cmd   string
	}{
		{"filter_short_output", testRule, shortSample, "go test ./..."},
		{"filter_1mib_repetitive_log", testRule, oneMiBLog, "go test ./..."},
		{"filter_large_json", genericRule, largeJSON, "curl -s https://example.invalid/items"},
	}
	for _, fc := range filterCases {
		durs := make([]time.Duration, 0, iters)
		outLen := 0
		for i := 0; i < iters; i++ {
			t0 := time.Now()
			out := filters.ApplyStringWithOptions(fc.rule, fc.input, 0, budget, filters.FilterOptions{
				Command:  fc.cmd,
				SourceID: "src-bench-pure",
			})
			durs = append(durs, time.Since(t0))
			outLen = len(out)
		}
		rep.recordCase(durs, CLIBenchmarkCase{
			Name:        fc.name,
			Category:    "filter",
			Mode:        "in-process",
			InputBytes:  len(fc.input),
			OutputBytes: outLen,
		})
	}

	// 2. Hook pre-tool-use benchmarks (passthrough no-DB, rewrite no-DB, rewrite with existing DB).
	binPath := strings.TrimSpace(opts.BinaryPath)
	hookMode := "subprocess"
	runHook := opts.HookRunner
	if binPath != "" {
		runHook = func(rctx context.Context, stdin []byte, hEnv config.Env, cwd string) ([]byte, int, error) {
			return runBinarySubprocess(rctx, binPath, []string{"hook", "pre-tool-use"}, stdin, hEnv, cwd)
		}
	} else if runHook != nil {
		hookMode = "in-process"
	}

	if runHook != nil {
		noDBPath := filepath.Join(tmpDir, "no-db.sqlite")
		noDBCfgPath := filepath.Join(tmpDir, "no-db-cfg.json")
		envNoDB := benchIsolatedEnv(tmpDir, wsDir, noDBPath, noDBCfgPath, map[string]string{
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		})

		existingDBPath := filepath.Join(tmpDir, "with-db.sqlite")
		existingCfgPath := filepath.Join(tmpDir, "with-db-cfg.json")
		absExistingDB, err := pathutil.Resolve(tmpDir, existingDBPath)
		if err != nil {
			return CLIBenchmarkReport{}, err
		}
		seededDB, err := store.Open(absExistingDB, store.CreateIfMissing, store.ServerProfile)
		if err != nil {
			return CLIBenchmarkReport{}, fmt.Errorf("seed bench db: %w", err)
		}
		_ = seededDB.Close()
		envWithDB := benchIsolatedEnv(tmpDir, wsDir, existingDBPath, existingCfgPath, nil)

		passthroughPayload := mustMarshalHookPayload("bench-hook-pass", wsDir, "echo bench-ok")
		rewritePayload := mustMarshalHookPayload("bench-hook-rewrite", wsDir, "git status")

		hookStages := []struct {
			name         string
			payload      []byte
			env          config.MapEnv
			dbPath       string
			wantNoDB     bool
			wantRewrite  bool
			describeNote string
		}{
			{
				name:         "hook_passthrough_no_db",
				payload:      passthroughPayload,
				env:          envNoDB,
				dbPath:       noDBPath,
				wantNoDB:     true,
				wantRewrite:  false,
				describeNote: "0-SQLite pass-through",
			},
			{
				name:         "hook_rewrite_no_db",
				payload:      rewritePayload,
				env:          envNoDB,
				dbPath:       noDBPath,
				wantNoDB:     true,
				wantRewrite:  true,
				describeNote: "0-SQLite cli-filter rewrite",
			},
			{
				name:         "hook_rewrite_with_db",
				payload:      rewritePayload,
				env:          envWithDB,
				dbPath:       existingDBPath,
				wantNoDB:     false,
				wantRewrite:  true,
				describeNote: "existing SQLite DB + lease path",
			},
		}

		for _, hs := range hookStages {
			durs := make([]time.Duration, 0, iters)
			outLen := 0
			for i := 0; i < iters; i++ {
				t0 := time.Now()
				out, code, runErr := runHook(ctx, hs.payload, hs.env, wsDir)
				durs = append(durs, time.Since(t0))
				if runErr != nil || code != 0 {
					return CLIBenchmarkReport{}, fmt.Errorf("%s iteration %d failed (code=%d): %w", hs.name, i+1, code, runErr)
				}
				var verdict map[string]any
				if err := json.Unmarshal(bytes.TrimSpace(out), &verdict); err != nil {
					return CLIBenchmarkReport{}, fmt.Errorf("%s invalid hook JSON: %w (%q)", hs.name, err, string(out))
				}
				hasOverwrite := verdict["overwrite"] != nil
				if hs.wantRewrite && !hasOverwrite {
					return CLIBenchmarkReport{}, fmt.Errorf("%s expected overwrite verdict, got %s", hs.name, string(out))
				}
				if !hs.wantRewrite && hasOverwrite {
					return CLIBenchmarkReport{}, fmt.Errorf("%s expected passthrough without overwrite, got %s", hs.name, string(out))
				}
				if hs.wantNoDB {
					if _, statErr := os.Stat(hs.dbPath); !os.IsNotExist(statErr) {
						return CLIBenchmarkReport{}, fmt.Errorf("%s violated 0-SQLite invariant by creating %s", hs.name, hs.dbPath)
					}
				}
				outLen = len(out)
			}
			rep.recordCase(durs, CLIBenchmarkCase{
				Name:        hs.name,
				Category:    "hook",
				Mode:        hookMode,
				InputBytes:  len(hs.payload),
				OutputBytes: outLen,
				Note:        hs.describeNote,
			})
		}
	}

	// 3. cli-filter end-to-end vs raw command baseline (isolated temp log + FTS5 DB).
	e2eLogText := buildBenchRepetitiveLog(128 << 10)
	e2eLogFile := filepath.Join(wsDir, "bench-large.log")
	if err := os.WriteFile(e2eLogFile, []byte(e2eLogText), 0o644); err != nil {
		return CLIBenchmarkReport{}, fmt.Errorf("write e2e bench log: %w", err)
	}

	e2eDBPath := filepath.Join(tmpDir, "e2e-fts.sqlite")
	e2eCfgPath := filepath.Join(tmpDir, "e2e-cfg.json")
	e2eEnv := benchIsolatedEnv(tmpDir, wsDir, e2eDBPath, e2eCfgPath, nil)
	e2eEnvSlice := mapEnvToSlice(e2eEnv)

	scratchDir := filepath.Join(tmpDir, "ps-scratch")
	rawDurs := make([]time.Duration, 0, iters)
	rawOutBytes := 0
	for i := 0; i < iters; i++ {
		cmdStr := buildBenchEmitCommand(i+1, e2eLogFile)
		t0 := time.Now()
		n, err := runBenchShellBaseline(ctx, cmdStr, wsDir, scratchDir, e2eEnvSlice)
		rawDurs = append(rawDurs, time.Since(t0))
		if err != nil {
			return CLIBenchmarkReport{}, fmt.Errorf("e2e_raw_cmd_baseline iter %d: %w", i+1, err)
		}
		rawOutBytes = n
	}
	rep.recordCase(rawDurs, CLIBenchmarkCase{
		Name:        "e2e_raw_cmd_baseline",
		Category:    "e2e",
		Mode:        "shell",
		InputBytes:  len(e2eLogText),
		OutputBytes: rawOutBytes,
		Note:        "unfiltered shell baseline (~128 KiB log)",
	})

	// Seed the E2E DB once so steady-state FTS5 indexing is measured across iterations.
	absE2EDB, err := pathutil.Resolve(tmpDir, e2eDBPath)
	if err != nil {
		return CLIBenchmarkReport{}, err
	}
	e2eSeedDB, err := store.Open(absE2EDB, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		return CLIBenchmarkReport{}, fmt.Errorf("seed e2e db: %w", err)
	}
	_ = e2eSeedDB.Close()

	cliFilterMode := "in-process"
	runCLIFilter := func(_ context.Context, args []string, cEnv config.Env, _ string) ([]byte, int, error) {
		var outBuf, errBuf bytes.Buffer
		code := clifilter.Main(args, proc.Stdio{Out: &outBuf, Err: &errBuf}, cEnv)
		if code != 0 {
			return outBuf.Bytes(), code, fmt.Errorf("cli-filter exit %d: %s", code, errBuf.String())
		}
		return outBuf.Bytes(), code, nil
	}
	if binPath != "" {
		cliFilterMode = "subprocess"
		runCLIFilter = func(rctx context.Context, args []string, cEnv config.Env, cwd string) ([]byte, int, error) {
			return runBinarySubprocess(rctx, binPath, args, nil, cEnv, cwd)
		}
	}

	e2eDurs := make([]time.Duration, 0, iters)
	e2eOutBytes := 0
	for i := 0; i < iters; i++ {
		cmdStr := buildBenchEmitCommand(i+1, e2eLogFile)
		inv := clifilter.Invocation{
			Rule:     "test-runner",
			Command:  cmdStr,
			Original: cmdStr,
			Session:  identity.SessionID("bench-cli-e2e"),
		}
		argv := inv.Argv("agy-dart")[1:] // ["cli-filter", "--rule", ...]
		t0 := time.Now()
		out, code, err := runCLIFilter(ctx, argv, e2eEnv, wsDir)
		e2eDurs = append(e2eDurs, time.Since(t0))
		if err != nil || code != 0 {
			return CLIBenchmarkReport{}, fmt.Errorf("e2e_cli_filter_fts iter %d (code=%d): %w", i+1, code, err)
		}
		e2eOutBytes = len(out)
	}
	rep.recordCase(e2eDurs, CLIBenchmarkCase{
		Name:        "e2e_cli_filter_fts",
		Category:    "e2e",
		Mode:        cliFilterMode,
		InputBytes:  rawOutBytes,
		OutputBytes: e2eOutBytes,
		Note:        "cli-filter + FTS5 index + telemetry (~128 KiB log)",
	})

	return rep, nil
}

func RunCLIBenchmark(ctx context.Context, env config.Env, opts CLIBenchmarkOptions) (string, error) {
	rep, err := BenchmarkCLI(ctx, env, opts)
	if err != nil {
		return "", err
	}
	if opts.JSON {
		return formatJSON(rep)
	}
	return formatCLIBenchmarkMarkdown(rep), nil
}

func formatCLIBenchmarkMarkdown(rep CLIBenchmarkReport) string {
	var b strings.Builder
	b.WriteString("# agy-dart CLI Filter Benchmark\n\n")
	fmt.Fprintf(&b, "- **Platform**: `%s` | **Iterations**: %d | **Isolated Temp Env**: `%v`\n\n",
		rep.Platform, rep.Iterations, rep.Isolated)
	b.WriteString("| Case | Category | Mode | P50 (ms) | P95 (ms) | Input -> Output | Note |\n")
	b.WriteString("| :--- | :--- | :--- | ---: | ---: | :--- | :--- |\n")
	for _, c := range rep.Cases {
		ioCol := "-"
		if c.InputBytes > 0 || c.OutputBytes > 0 {
			ioCol = fmt.Sprintf("%s -> %s", formatUnsignedBytes(int64(c.InputBytes)), formatUnsignedBytes(int64(c.OutputBytes)))
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %.3f | %.3f | %s | %s |\n",
			c.Name, c.Category, c.Mode, c.P50Ms, c.P95Ms, ioCol, c.Note)
	}
	return b.String()
}

func buildBenchShortOutput() string {
	return "ok  \tagy-dart/internal/cli\t0.012s\nok  \tagy-dart/internal/store\t0.031s\nPASS\n"
}

func buildBenchRepetitiveLog(targetBytes int) string {
	var b strings.Builder
	b.Grow(targetBytes + 128)
	for i := 0; b.Len() < targetBytes; i++ {
		fmt.Fprintf(&b, "=== RUN   TestSyntheticWorkerBatch/case_%06d\n--- PASS: TestSyntheticWorkerBatch/case_%06d (0.00s)\n", i, i)
	}
	b.WriteString("PASS\nok  \tagy-dart/internal/bench\t0.420s\n")
	return b.String()
}

func buildBenchLargeJSON(targetBytes int) string {
	var b strings.Builder
	b.Grow(targetBytes + 256)
	b.WriteByte('[')
	for i := 0; b.Len() < targetBytes; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":%d,"status":"ok","service":"worker-%02d","latencyMs":12,"message":"processed synthetic batch record cleanly"}`, i, i%16)
	}
	b.WriteByte(']')
	return b.String()
}

func buildBenchEmitCommand(iter int, logFile string) string {
	if runtime.GOOS == "windows" {
		escaped := strings.ReplaceAll(logFile, "'", "''")
		return fmt.Sprintf("[Console]::Out.WriteLine('bench-iter-%d'); [Console]::Out.Write([IO.File]::ReadAllText('%s'))", iter, escaped)
	}
	escaped := strings.ReplaceAll(logFile, "'", `'\''`)
	return fmt.Sprintf("printf 'bench-iter-%d\\n'; cat '%s'", iter, escaped)
}

func runBenchShellBaseline(ctx context.Context, cmdStr, cwd, scratchDir string, childEnv []string) (int, error) {
	var spec proc.Spec
	if runtime.GOOS == "windows" {
		var cleanup func()
		var err error
		spec, cleanup, err = proc.StagePowerShellScriptWithOptions(cmdStr, nil, scratchDir, false, childEnv)
		if err != nil {
			return 0, err
		}
		defer cleanup()
		spec.Dir = cwd
		spec.Timeout = 30 * time.Second
		spec.DrainAfterExit = 500 * time.Millisecond
	} else {
		spec = proc.Spec{
			Path:    "/bin/sh",
			Args:    []string{"-c", cmdStr},
			Dir:     cwd,
			Env:     childEnv,
			Timeout: 30 * time.Second,
		}
	}
	spec.Capture = proc.Capture{HeadMax: 4 << 20, TailMax: 64 << 10}
	res, err := proc.Run(ctx, spec)
	if err != nil || res.ExitCode != 0 {
		return 0, fmt.Errorf("exit=%d err=%v stderr=%q", res.ExitCode, err, strings.TrimSpace(string(res.Stderr.Bytes())))
	}
	return int(res.Stdout.TotalBytes + res.Stderr.TotalBytes), nil
}

func runBinarySubprocess(ctx context.Context, binPath string, args []string, stdin []byte, env config.Env, cwd string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = cwd
	if me, ok := env.(config.MapEnv); ok {
		cmd.Env = mapEnvToSlice(me)
	}
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
			return out.Bytes(), code, fmt.Errorf("exit %d: %s", code, strings.TrimSpace(errBuf.String()))
		}
		return out.Bytes(), 1, err
	}
	return out.Bytes(), code, nil
}

func mustMarshalHookPayload(convID, cwd, commandLine string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"conversationId": convID,
		"cwd":            cwd,
		"toolCall": map[string]any{
			"name": "run_command",
			"args": map[string]any{
				"CommandLine": commandLine,
			},
		},
	})
	return raw
}

func benchIsolatedEnv(homeDir, cwdDir, dbPath, cfgPath string, extra map[string]string) config.MapEnv {
	vars := make(map[string]string, 20)
	for _, keep := range []string{"PATH", "SystemRoot", "COMSPEC", "WINDIR", "PATHEXT", "PSModulePath", "TMP", "TEMP"} {
		if v, ok := os.LookupEnv(keep); ok && v != "" {
			vars[keep] = v
		}
	}
	vars["HOME"] = homeDir
	vars["USERPROFILE"] = homeDir
	vars["APPDATA"] = filepath.Join(homeDir, "AppData", "Roaming")
	vars["LOCALAPPDATA"] = filepath.Join(homeDir, "AppData", "Local")
	vars["XDG_CONFIG_HOME"] = filepath.Join(homeDir, ".config")
	vars["XDG_DATA_HOME"] = filepath.Join(homeDir, ".local", "share")
	vars["AGY_DART_DB_PATH"] = dbPath
	vars["AGY_DART_CONFIG_PATH"] = cfgPath
	vars["AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY"] = "1"
	vars["AGY_DART_DISABLE_POPOUT_SPAWN"] = "1"
	for k, v := range extra {
		vars[k] = v
	}
	return config.MapEnv{
		HomeDir: homeDir,
		CwdDir:  cwdDir,
		Vars:    vars,
	}
}

func mapEnvToSlice(m config.MapEnv) []string {
	out := make([]string, 0, len(m.Vars))
	for k, v := range m.Vars {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func (r *CLIBenchmarkReport) recordCase(durs []time.Duration, c CLIBenchmarkCase) {
	c.Iterations = r.Iterations
	c.P50Ms, c.P95Ms = calcPercentilesMs(durs)
	r.Cases = append(r.Cases, c)
}

func calcPercentilesMs(durs []time.Duration) (p50, p95 float64) {
	if len(durs) == 0 {
		return 0, 0
	}
	sorted := append([]time.Duration(nil), durs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	pick := func(p float64) float64 {
		idx := int(math.Ceil(p*float64(len(sorted)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(sorted) {
			idx = len(sorted) - 1
		}
		ms := float64(sorted[idx]) / float64(time.Millisecond)
		return math.Round(ms*1000.0) / 1000.0
	}
	return pick(0.50), pick(0.95)
}
