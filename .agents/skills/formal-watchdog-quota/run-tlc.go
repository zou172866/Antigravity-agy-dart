// Run from the repository root with TLA2TOOLS_JAR set.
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

type guard struct{ config, name, property, defect string }

var guards = []guard{
	{"Quota", "CheckGeneration", "LateResultCannotRepopulate", ""},
	{"Integration", "CheckIslandLatch", "LatchedIslandSkipsReset", "D1"},
	{"Cache", "BoundOrder", "OrderMatchesCache", ""},
	{"Quota", "JoinFlight", "AtMostOneQuotaFlight", ""},
	{"Quota", "HonorLatch", "LatchedAutoNeverExecutesUsage", ""},
	{"Quota", "PreserveLatch", "TransientFailurePreservesLatch", ""},
	{"Quota", "RestoreAuto", "CheckedSuccessRestoresAuto", ""},
	{"Quota", "RespectBackoff", "ResetBoundaryDoesNotBypassFailureBackoffRepeatedly", "D2"},
	{"Quota", "ClearRefreshing", "CompletedSnapshotIsNotRefreshing", "D3"},
	{"Integration", "RespectOrigin", "NoBackgroundOriginBypassesLatch", "D1"},
	{"Watchdog", "Serialize", "TicksAreSerialized", ""},
	{"Watchdog", "CompareLease", "RetirementChecksGeneration", ""},
	{"Watchdog", "CheckSnooze", "SnoozedLeaseDoesNotNotify", ""},
	{"Watchdog", "Revalidate", "NoAutomaticSendOnChangedLease", "D4"},
	{"Watchdog", "SkipCompact", "PostCompactSkipConsumesNoBudget", ""},
	{"Watchdog", "MatchClear", "ClearOnlyMatchingLease", ""},
	{"Watchdog", "RouteExhaustion", "ExhaustedEligibleSessionEventuallyAlerts", "D6"},
	{"Cache", "ReuseTick", "SameTickNegativeReused", ""},
	{"Cache", "ExpireNegative", "ExpiredNegativeNeverServed", ""},
	{"Cache", "RequireFull", "FullProbeRequiresFullResult", ""},
	{"Cache", "PersistPost", "PostCompactPersists", ""},
	{"Cache", "PreserveBlocked", "AlertOnlyCannotEraseFullBlocked", ""},
}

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

func check(jar, tmp, cfg string, g guard, current bool) bool {
	module := cfg
	if cfg == "Cache" {
		module = "Watchdog"
	}
	data, err := os.ReadFile(filepath.Join(tmp, cfg+".cfg"))
	if err != nil {
		panic(err)
	}
	config := string(data)
	label := cfg
	if g.name != "" {
		label += "-" + g.name
		config = strings.ReplaceAll(config, "    "+g.name+" = TRUE", "    "+g.name+" = FALSE")
	} else if current {
		label += "-current"
	}
	fmt.Println("===", label)
	if err = os.WriteFile(filepath.Join(tmp, label+".cfg"), []byte(config), 0600); err != nil {
		panic(err)
	}
	args := []string{"-XX:+UseParallelGC", "-Djava.io.tmpdir=" + tmp, "-cp", jar, "tlc2.TLC", "-workers", "1", "-metadir", "states-" + label, "-config", label + ".cfg"}
	if *coverage > 0 {
		args = append(args, "-coverage", fmt.Sprint(*coverage))
	}
	cmd := exec.Command("java", append(args, module+".tla")...)
	cmd.Dir = tmp
	data, err = cmd.CombinedOutput()
	out := string(data)
	clean := !strings.Contains(out, "Warning:") && !strings.Contains(out, "Warnings:")
	if g.name == "" {
		fmt.Print(out)
		return err == nil && clean && strings.Contains(out, "Model checking completed. No error has been found.") && (*coverage == 0 || checkCoverage(out))
	}
	hit := strings.Contains(out, "Error: Invariant "+g.property+" is violated.")
	if g.name == "RouteExhaustion" {
		hit = strings.Contains(out, "Temporal properties were violated") && strings.Contains(out, "counter-example")
	}
	if !hit || !clean {
		fmt.Print(out)
	}
	if err == nil || !hit || !clean {
		fmt.Println("NOT CAUGHT", g.property)
		return false
	}
	fmt.Println("CAUGHT", g.name, g.property, g.defect)
	return true
}

func run() int {
	jar := flag.String("jar", os.Getenv("TLA2TOOLS_JAR"), "path to tla2tools.jar")
	current := flag.Bool("current", false, "check all properties against the current product guards")
	mutants := flag.Bool("mutants", false, "require every broken guard to fail")
	flag.Parse()
	if *jar == "" {
		*jar = os.Getenv("TLA2TOOLS")
	}
	if *jar == "" || (*current && *mutants) || flag.NArg() != 0 {
		flag.Usage()
		return 2
	}
	abs, err := filepath.Abs(*jar)
	if err != nil {
		panic(err)
	}
	tmp, err := os.MkdirTemp("", "watchdog-tlc-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(tmp)
	for _, file := range []string{"Watchdog.tla", "Quota.tla", "Integration.tla", "Quota.cfg", "Watchdog.cfg", "Integration.cfg", "Cache.cfg"} {
		data, err := os.ReadFile(filepath.Join(".agents", "skills", "formal-watchdog-quota", file))
		if err != nil {
			panic(err)
		}
		if err = os.WriteFile(filepath.Join(tmp, file), data, 0600); err != nil {
			panic(err)
		}
	}
	ok := true
	if *mutants {
		for _, g := range guards {
			if !check(abs, tmp, g.config, g, false) {
				ok = false
			}
		}
	} else {
		for _, config := range []string{"Quota", "Integration", "Watchdog", "Cache"} {
			if !check(abs, tmp, config, guard{}, *current) {
				ok = false
			}
		}
	}
	if !ok {
		return 1
	}
	return 0
}
func main() { os.Exit(run()) }
