package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var guards = map[string]string{
	"RequireCT01":            "SnapshotCoherence",
	"CompareChangeTime":      "SnapshotCoherence",
	"RejectTrailing":         "SnapshotCoherence",
	"RefreshMatcher":         "SnapshotCoherence",
	"FullDominates":          "FullRebuildDominatesPaths",
	"KeepBuilding":           "TimedOutWaiterDoesNotCancelBuild",
	"KeepMetadata":           "DecodedSnapshotEquivalent",
	"CheckParent":            "InvalidParentNeverServed",
	"InvalidateMigration":    "MaintenanceMirrorFresh",
	"PreserveNull":           "NoLegacySavingsFabrication",
	"ParseOffset":            "NoFreshEventPurged",
	"StatSweep":              "NoStaleReadAfterBarrier",
	"SyncInvalidate":         "NoStaleReadAfterBarrier",
	"GenGuard":               "NoStaleReadAfterBarrier",
	"OverflowRebuild":        "OverflowForcesRebuild",
	"CheckDataVersion":       "CrossProcessDataVersionCoherence",
	"DvBeforeContent":        "CrossProcessDataVersionCoherence",
	"OwnWriteInvalidate":     "CrossProcessDataVersionCoherence",
	"SyncBeforeCacheGet":     "SearchCacheCoherence",
	"ClearCacheOnApplyEdits": "SearchCacheCoherence",
	"MonotonicWsID":          "SearchCacheCoherence",
	"PreReadStat":            "SearchCacheCoherence",
	"CacheEpochGuard":        "SearchCacheCoherence",
	"RejectClosed":           "NoPublishAfterClose",
	"DrainInvalidates":       "PublishedFlightIsDrained",
	"SweepSnapshot":          "SnapshotCoherence",
	"ValidateSnapshot":       "SnapshotCoherence",
}

var guardOrder = []string{
	"RequireCT01",
	"CompareChangeTime",
	"RejectTrailing",
	"RefreshMatcher",
	"FullDominates",
	"KeepBuilding",
	"KeepMetadata",
	"CheckParent",
	"InvalidateMigration",
	"PreserveNull",
	"ParseOffset",
	"StatSweep",
	"SyncInvalidate",
	"GenGuard",
	"OverflowRebuild",
	"CheckDataVersion",
	"DvBeforeContent",
	"OwnWriteInvalidate",
	"SyncBeforeCacheGet",
	"ClearCacheOnApplyEdits",
	"MonotonicWsID",
	"PreReadStat",
	"CacheEpochGuard",
	"RejectClosed",
	"DrainInvalidates",
	"SweepSnapshot",
	"ValidateSnapshot",
}

var guardCfg = map[string]string{
	"RequireCT01":            "SnapshotPool.cfg",
	"CompareChangeTime":      "SnapshotPool.cfg",
	"RejectTrailing":         "SnapshotPool.cfg",
	"RefreshMatcher":         "SnapshotPool.cfg",
	"FullDominates":          "SnapshotPool.cfg",
	"KeepBuilding":           "SnapshotPool.cfg",
	"KeepMetadata":           "SnapshotPool.cfg",
	"CheckParent":            "SnapshotPool.cfg",
	"InvalidateMigration":    "SnapshotPool.cfg",
	"PreserveNull":           "SnapshotPool.cfg",
	"ParseOffset":            "SnapshotPool.cfg",
	"StatSweep":              "IndexCoherence.cfg",
	"SyncInvalidate":         "IndexCoherence.cfg",
	"GenGuard":               "IndexCoherence.cfg",
	"OverflowRebuild":        "IndexCoherence.cfg",
	"CheckDataVersion":       "IndexCoherence.cfg",
	"DvBeforeContent":        "IndexCoherence.cfg",
	"OwnWriteInvalidate":     "IndexCoherence.cfg",
	"SyncBeforeCacheGet":     "IndexCoherenceCache.cfg",
	"ClearCacheOnApplyEdits": "IndexCoherenceCache.cfg",
	"MonotonicWsID":          "IndexCoherenceCache.cfg",
	"PreReadStat":            "IndexCoherenceCache.cfg",
	"CacheEpochGuard":        "IndexCoherenceCache.cfg",
	"RejectClosed":           "SnapshotPool.cfg",
	"DrainInvalidates":       "SnapshotPool.cfg",
	"SweepSnapshot":          "SnapshotPool.cfg",
	"ValidateSnapshot":       "SnapshotPool.cfg",
}

func die(msg string) {
	fmt.Printf("run-tlc could not run: %s\n", msg)
	os.Exit(2)
}

type tlcResult struct {
	out      string
	passed   bool
	violated string
}

var violatedRe = regexp.MustCompile(`Error: Invariant (\w+) is violated`)

var coverage = flag.Int("coverage", 0, "TLC action coverage interval in minutes (1 enables final coverage check)")

// TLC prints distinct successors first and total successors last. A callback
// that only reaches previously visited states is still exercised.
var actionLine = regexp.MustCompile(`(?m)^<([^>]+)>:\s*([0-9,]+)(?::([0-9,]+))?\s*$`)

func checkCoverage(out string) bool {
	matches := actionLine.FindAllStringSubmatch(out, -1)
	if len(matches) == 0 {
		fmt.Println("FAIL: missing TLC action coverage")
		return false
	}
	zero := 0
	for _, m := range matches {
		hits := m[3]
		if hits == "" {
			hits = m[2]
		}
		if hits == "0" {
			zero++
			fmt.Println("uncovered:", m[1])
		}
	}
	fmt.Printf("coverage: %d entries, %d zero-hit\n", len(matches), zero)
	return zero == 0
}

func runTLC(workDir, jarPath, cfgName, workers string) tlcResult {
	metaDir := filepath.Join(workDir, "states-"+cfgName)
	args := []string{
		"-XX:+UseParallelGC",
		"-Djava.io.tmpdir=" + workDir,
		"-cp", jarPath,
		"tlc2.TLC",
		"-workers", workers,
		"-metadir", metaDir,
		"-config", cfgName,
	}
	if *coverage > 0 {
		args = append(args, "-coverage", fmt.Sprint(*coverage))
	}
	module := "IndexCoherence.tla"
	if cfgName == "SnapshotPool.cfg" || guardCfg[strings.TrimSuffix(strings.TrimPrefix(cfgName, "Broken-"), ".cfg")] == "SnapshotPool.cfg" {
		module = "SnapshotPool.tla"
	}
	cmd := exec.Command("java", append(args, module)...)
	cmd.Dir = workDir
	outBytes, err := cmd.CombinedOutput()
	if err != nil && cmd.ProcessState == nil {
		die(fmt.Sprintf("java did not start (%v); TLC needs Java 11 or newer on PATH", err))
	}
	out := string(outBytes)
	if strings.Contains(out, "Warning:") || strings.Contains(out, "Warnings:") {
		return tlcResult{out: out}
	}
	violated := ""
	if m := violatedRe.FindStringSubmatch(out); len(m) >= 2 {
		violated = m[1]
	}
	return tlcResult{
		out:      out,
		passed:   err == nil && strings.Contains(out, "Model checking completed. No error has been found."),
		violated: violated,
	}
}

func brokenCfg(workDir, name string) string {
	baseCfg := guardCfg[name]
	if baseCfg == "" {
		baseCfg = "IndexCoherence.cfg"
	}
	cfgPath := filepath.Join(workDir, baseCfg)
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		die(err.Error())
	}
	re := regexp.MustCompile(`(?m)^(\s*` + regexp.QuoteMeta(name) + `\s*=\s*)TRUE\s*$`)
	if !re.Match(raw) {
		die(fmt.Sprintf("%s has no line %q", baseCfg, name+" = TRUE"))
	}
	replaced := re.ReplaceAllString(string(raw), "${1}FALSE")
	outName := "Broken-" + name + ".cfg"
	if err := os.WriteFile(filepath.Join(workDir, outName), []byte(replaced), 0o644); err != nil {
		die(err.Error())
	}
	return outName
}

func defaultJarPath() string {
	if v := strings.TrimSpace(os.Getenv("TLA2TOOLS_JAR")); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("TLA2TOOLS"))
}

func main() { os.Exit(run()) }
func run() int {
	var (
		jarPath    string
		mutants    bool
		breakGuard string
		specDir    string
	)
	flag.StringVar(&jarPath, "jar", defaultJarPath(), "path to tla2tools.jar (or set TLA2TOOLS_JAR / TLA2TOOLS)")
	flag.BoolVar(&mutants, "mutants", false, "check every broken variant; each must violate its property")
	flag.StringVar(&breakGuard, "break", "", "check one broken variant (Guard = FALSE) and print its trace")
	flag.StringVar(&specDir, "spec-dir", filepath.Join(".agents", "skills", "formal-index-coherence", "spec"), "directory containing IndexCoherence.tla and .cfg files")
	current := flag.Bool("current", false, "check the current product with all reference guards enabled")
	flag.Parse()
	if (*current && (mutants || breakGuard != "")) || (mutants && breakGuard != "") {
		die("choose only one of --current, --mutants, --break")
	}

	if strings.TrimSpace(jarPath) == "" {
		die("give the TLC jar with --jar <path to tla2tools.jar>, TLA2TOOLS_JAR, or TLA2TOOLS")
	}
	absJar, err := filepath.Abs(jarPath)
	if err != nil {
		die(err.Error())
	}
	if _, err := os.Stat(absJar); err != nil {
		die("TLC jar not found: " + absJar)
	}
	if breakGuard != "" && guards[breakGuard] == "" {
		die("--break takes one of: " + strings.Join(guardOrder, ", "))
	}

	entries, err := os.ReadDir(specDir)
	if err != nil {
		die(fmt.Sprintf("read spec-dir %s: %v", specDir, err))
	}
	workDir, err := os.MkdirTemp("", "agy-dart-tlc-*")
	if err != nil {
		die(err.Error())
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(specDir, e.Name()))
		if err != nil {
			die(err.Error())
		}
		if err := os.WriteFile(filepath.Join(workDir, e.Name()), data, 0o644); err != nil {
			die(err.Error())
		}
	}

	code := 0
	if *current {
		fmt.Println("Current product uses the reference configurations")
	}
	switch {
	case breakGuard != "":
		fmt.Printf("=== broken variant: %s = FALSE (must violate %s)\n", breakGuard, guards[breakGuard])
		res := runTLC(workDir, absJar, brokenCfg(workDir, breakGuard), "1")
		fmt.Println(strings.TrimRight(res.out, "\r\n"))
		if res.violated != guards[breakGuard] {
			code = 1
		}
		if code == 0 {
			fmt.Printf("\nCAUGHT: %s is violated, as it must be\n", res.violated)
		} else {
			fmt.Printf("\nNOT CAUGHT: expected %s to be violated\n", guards[breakGuard])
		}
	case mutants:
		for _, name := range guardOrder {
			prop := guards[name]
			res := runTLC(workDir, absJar, brokenCfg(workDir, name), "1")
			ok := res.violated == prop
			if !ok {
				code = 1
			}
			status := "NOT CAUGHT"
			if ok {
				status = "CAUGHT    "
			}
			viol := "no violation"
			if res.violated != "" {
				viol = res.violated + " violated"
			}
			fmt.Printf("%s  %s = FALSE  ->  %s (expected %s)\n", status, name, viol, prop)
		}
		if code == 0 {
			fmt.Println("\nPASS: every broken variant violates the property that guards it")
		} else {
			fmt.Println("\nFAIL: a broken variant slipped through; the spec no longer tests that guard")
		}
	default:
		for _, cfg := range []string{"IndexCoherence.cfg", "IndexCoherenceDeep.cfg", "IndexCoherenceCache.cfg", "SnapshotPool.cfg"} {
			fmt.Println("=== " + cfg)
			res := runTLC(workDir, absJar, cfg, "auto")
			fmt.Println(strings.TrimRight(res.out, "\r\n"))
			if !res.passed || (*coverage > 0 && !checkCoverage(res.out)) {
				code = 1
			}
		}
		if code == 0 {
			fmt.Println("\nPASS: TLC found no violation in any configuration")
		} else {
			fmt.Println("\nFAIL: read the trace above")
		}
	}

	return code
}
