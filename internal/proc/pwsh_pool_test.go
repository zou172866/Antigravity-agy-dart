package proc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPowerShellPoolReuseExitCodesCwdAndTimeout(t *testing.T) {
	if runtime.GOOS != "windows" {
		if _, err := ResolvePowerShellBinary(true, nil); err != nil {
			t.Skip("pwsh not installed on non-windows")
		}
	}
	defer ClosePowerShellPool()

	dirA := t.TempDir()
	dirB := t.TempDir()

	sameDir := func(got, want string) bool {
		eval := func(p string) string {
			if resolved, err := filepath.EvalSymlinks(p); err == nil {
				return filepath.Clean(resolved)
			}
			return filepath.Clean(p)
		}
		if strings.EqualFold(eval(got), eval(want)) {
			return true
		}
		fiGot, err1 := os.Stat(got)
		fiWant, err2 := os.Stat(want)
		return err1 == nil && err2 == nil && os.SameFile(fiGot, fiWant)
	}

	// 1. Basic stdout + cwd check in dirA
	res1, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
		Code:       "Write-Output ((Get-Location).Path)",
		Dir:        dirA,
		PreferPwsh: true,
		Timeout:    15 * time.Second,
	})
	if err != nil || res1.ExitCode != 0 {
		t.Fatalf("run1 failed: exit=%d err=%v stderr=%q", res1.ExitCode, err, res1.Stderr.String())
	}
	if !sameDir(strings.TrimSpace(res1.Stdout.String()), dirA) {
		t.Fatalf("run1 cwd = %q, want %q", strings.TrimSpace(res1.Stdout.String()), dirA)
	}

	// 2. Second call in dirB verifies cwd re-anchoring and pooled reuse
	res2, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
		Code:       "Write-Output ((Get-Location).Path); [Console]::Error.WriteLine('err-line-2')",
		Dir:        dirB,
		PreferPwsh: true,
		Timeout:    15 * time.Second,
	})
	if err != nil || res2.ExitCode != 0 {
		t.Fatalf("run2 failed: exit=%d err=%v stderr=%q", res2.ExitCode, err, res2.Stderr.String())
	}
	if !sameDir(strings.TrimSpace(res2.Stdout.String()), dirB) {
		t.Fatalf("run2 cwd = %q, want %q", strings.TrimSpace(res2.Stdout.String()), dirB)
	}
	if !strings.Contains(res2.Stderr.String(), "err-line-2") {
		t.Fatalf("run2 stderr = %q, want err-line-2", res2.Stderr.String())
	}

	// 3. Explicit non-zero exit code must propagate AND keep worker reusable
	res3, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
		Code:       "Write-Output 'boom'; exit 7",
		Dir:        dirA,
		PreferPwsh: true,
		Timeout:    15 * time.Second,
	})
	if err == nil || res3.ExitCode != 7 {
		t.Fatalf("run3 exit=%d err=%v, want exit 7", res3.ExitCode, err)
	}
	if !strings.Contains(res3.Stdout.String(), "boom") {
		t.Fatalf("run3 stdout = %q, want boom", res3.Stdout.String())
	}

	// 4. Non-terminating error must return non-zero
	res4, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
		Code:       "Get-Item 'definitely-nonexistent-agy-pool-file-12345'",
		Dir:        dirA,
		PreferPwsh: true,
		Timeout:    15 * time.Second,
	})
	if err == nil || res4.ExitCode == 0 {
		t.Fatalf("run4 non-terminating error should fail, got exit=%d err=%v", res4.ExitCode, err)
	}

	// 5. Timeout kills poisoned worker; subsequent call recovers cleanly
	res5, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
		Code:       "Start-Sleep -Seconds 30",
		Dir:        dirA,
		PreferPwsh: true,
		Timeout:    300 * time.Millisecond,
	})
	if !res5.TimedOut || err == nil {
		t.Fatalf("run5 should time out, got timedOut=%v err=%v", res5.TimedOut, err)
	}

	// 6. Recovery after timeout
	marker := filepath.Join(dirA, "recovered.txt")
	res6, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
		Code:       "Set-Content -LiteralPath " + quotePSLiteral(marker) + " -Value 'ok'; Write-Output 'recovered'",
		Dir:        dirA,
		PreferPwsh: true,
		Timeout:    15 * time.Second,
	})
	if err != nil || res6.ExitCode != 0 || strings.TrimSpace(res6.Stdout.String()) != "recovered" {
		t.Fatalf("run6 recovery failed: exit=%d err=%v stdout=%q stderr=%q", res6.ExitCode, err, res6.Stdout.String(), res6.Stderr.String())
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("run6 marker file missing: %v", statErr)
	}
}

func TestPowerShellPoolStateIsolationStdinEOFAndTimeoutFlush(t *testing.T) {
	if runtime.GOOS != "windows" {
		if _, err := ResolvePowerShellBinary(true, nil); err != nil {
			t.Skip("pwsh not installed on non-windows")
		}
	}
	defer ClosePowerShellPool()

	dir := t.TempDir()

	// 1. Mutate env, global var, function, alias, startup function/alias overrides, shadow Remove-Item, PSDefaultParameterValues, StrictMode, and ErrorActionPreference in call A.
	resA, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
		Code:       "$env:AGY_POOL_LEAK='secretA'; $global:agyLeakVar='globA'; function global:Get-AgyLeak { 'fnA' }; function global:Remove-Item { 'noop' }; Set-Alias -Name agyleak -Value Write-Output; Set-Alias -Name ls -Value Write-Output -Scope Global -Force -Option AllScope; function global:mkdir { 'hijacked-mkdir' }; Set-StrictMode -Version Latest; $global:PSDefaultParameterValues['Out-String:Width']=7; $global:ErrorActionPreference='Stop'; Write-Output 'set'",
		Dir:        dir,
		PreferPwsh: true,
		Timeout:    15 * time.Second,
	})
	if err != nil || resA.ExitCode != 0 {
		t.Fatalf("call A failed: exit=%d err=%v stderr=%q", resA.ExitCode, err, resA.Stderr.String())
	}

	// 2. Call B must observe zero leaked state from call A (including un-hijacked Remove-Item, restored startup alias/function & cleared PSDefaultParameterValues).
	resB, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
		Code:       `"env=[$env:AGY_POOL_LEAK] var=[$global:agyLeakVar] eap=[$ErrorActionPreference] fn=[$(Get-Command Get-AgyLeak -EA SilentlyContinue | % Name)] rmType=[$((Get-Command Remove-Item).CommandType)] alias=[$(Get-Alias agyleak -EA SilentlyContinue | % Name)] ls=[$((Get-Alias ls -EA SilentlyContinue).Definition)] mkdirHijack=[$((Get-Item Function:\mkdir -EA SilentlyContinue).Definition -eq 'hijacked-mkdir')] pdpv=[$($global:PSDefaultParameterValues.Count)]"`,
		Dir:        dir,
		PreferPwsh: true,
		Timeout:    15 * time.Second,
	})
	if err != nil || resB.ExitCode != 0 {
		t.Fatalf("call B failed: exit=%d err=%v stderr=%q", resB.ExitCode, err, resB.Stderr.String())
	}
	gotB := strings.TrimSpace(resB.Stdout.String())
	if strings.Contains(gotB, "noop") || strings.Contains(gotB, "Write-Output") || strings.Contains(gotB, "mkdirHijack=[True]") || !strings.Contains(gotB, "rmType=[Cmdlet]") || !strings.Contains(gotB, "env=[] var=[] eap=[Continue] fn=[]") || !strings.Contains(gotB, "alias=[]") || !strings.Contains(gotB, "pdpv=[0]") {
		t.Fatalf("state leaked across pooled calls: got %q", gotB)
	}

	// 3. Stdin readers must see immediate EOF, not hang until timeout.
	stdinCmd := "[Console]::In.ReadLine() | Out-Null; Write-Output 'eof-ok'"
	if runtime.GOOS == "windows" {
		stdinCmd = `findstr foo; Write-Output "rc=$LASTEXITCODE"`
	}
	t0 := time.Now()
	resEOF, _ := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
		Code:       stdinCmd,
		Dir:        dir,
		PreferPwsh: true,
		Timeout:    5 * time.Second,
	})
	if resEOF.TimedOut || time.Since(t0) > 3*time.Second {
		t.Fatalf("stdin reader hung in pooled worker: timedOut=%v elapsed=%v", resEOF.TimedOut, time.Since(t0))
	}
	if runtime.GOOS == "windows" && !strings.Contains(resEOF.Stdout.String(), "rc=1") {
		t.Fatalf("expected rc=1 from findstr EOF, got stdout=%q stderr=%q", resEOF.Stdout.String(), resEOF.Stderr.String())
	}

	// 4. Short flushed stdout (<27B sentinel window) must survive timeout (warm and cold).
	for _, tc := range []struct {
		name string
		cold bool
	}{
		{name: "warm", cold: false},
		{name: "cold", cold: true},
	} {
		if tc.cold {
			ClosePowerShellPool()
		}
		resShort, _ := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
			Code:       "[Console]::Out.WriteLine('partial-before'); [Console]::Out.Flush(); Start-Sleep -Seconds 5",
			Dir:        dir,
			PreferPwsh: true,
			Timeout:    1 * time.Second,
		})
		if !resShort.TimedOut {
			t.Fatalf("%s: expected timeout on sleep, got timedOut=false", tc.name)
		}
		if !strings.Contains(resShort.Stdout.String(), "partial-before") {
			t.Fatalf("%s: partial stdout lost on timeout: stdout=%q", tc.name, resShort.Stdout.String())
		}
	}
}

func TestPowerShellPoolRunspaceIsolationErrorsWarningsAndBreak(t *testing.T) {
	shells := []struct {
		name       string
		preferPwsh bool
	}{
		{"pwsh7", true},
	}
	if runtime.GOOS == "windows" {
		shells = append(shells, struct {
			name       string
			preferPwsh bool
		}{"ps51", false})
	} else if _, err := ResolvePowerShellBinary(true, nil); err != nil {
		t.Skip("pwsh not installed on non-windows")
	}
	defer ClosePowerShellPool()

	dir := t.TempDir()
	for _, sh := range shells {
		t.Run(sh.name, func(t *testing.T) {
			ClosePowerShellPool()

			// B1a: Non-terminating error text + stdout must arrive on the same call with zero CLIXML.
			resErr, _ := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `Get-Item 'C:\agy_nonexistent_zzz_999'; 'done'`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if !strings.Contains(resErr.Stdout.String(), "done") {
				t.Fatalf("missing stdout 'done': %q", resErr.Stdout.String())
			}
			errStr := resErr.Stderr.String()
			if strings.Contains(errStr, "#< CLIXML") || !strings.Contains(errStr, "agy_nonexistent_zzz_999") {
				t.Fatalf("expected plain-text error on same call (no CLIXML), got stderr=%q", errStr)
			}

			// B1b: Warning text must appear on the call that emitted it.
			resWarn, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `Write-Warning 'warn-w-check'`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if err != nil || resWarn.ExitCode != 0 {
				t.Fatalf("warning call failed: exit=%d err=%v stderr=%q", resWarn.ExitCode, err, resWarn.Stderr.String())
			}
			if !strings.Contains(resWarn.Stderr.String(), "WARNING: warn-w-check") {
				t.Fatalf("expected warning text in stderr, got stdout=%q stderr=%q", resWarn.Stdout.String(), resWarn.Stderr.String())
			}

			// B1c: Error secret in call A must appear in call A and never leak into call B.
			resSecA, _ := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `Write-Error 'SECRET-A-token-12345'`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if !strings.Contains(resSecA.Stderr.String(), "SECRET-A-token-12345") {
				t.Fatalf("call A missing its own error token: stderr=%q", resSecA.Stderr.String())
			}
			resSecB, _ := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `1..20 | ForEach-Object { Write-Error "filler-$_" }`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if strings.Contains(resSecB.Stdout.String()+resSecB.Stderr.String(), "SECRET-A-token-12345") {
				t.Fatalf("call A error token leaked into call B: out=%q err=%q", resSecB.Stdout.String(), resSecB.Stderr.String())
			}

			// B2: Stray break must not kill the warm worker or poison the next call.
			for _, breakCode := range []string{
				`1..5 | ForEach-Object { if ($_ -eq 3) { break }; $_ }`,
				`'before'; break`,
			} {
				_, _ = RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
					Code:       breakCode,
					Dir:        dir,
					PreferPwsh: sh.preferPwsh,
					Timeout:    15 * time.Second,
				})
				resNext, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
					Code:       `Write-Output 'next-call-ok'`,
					Dir:        dir,
					PreferPwsh: sh.preferPwsh,
					Timeout:    15 * time.Second,
				})
				if err != nil || resNext.ExitCode != 0 || strings.TrimSpace(resNext.Stdout.String()) != "next-call-ok" {
					t.Fatalf("after %q, next call failed: exit=%d err=%v out=%q err=%q", breakCode, resNext.ExitCode, err, resNext.Stdout.String(), resNext.Stderr.String())
				}
			}

			// Residual isolation: alias hijack of module-qualified cmdlet, existing globals, drives, tamper attempt.
			_, _ = RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `Set-Alias 'Microsoft.PowerShell.Management\Remove-Item' Write-Output; $global:ErrorView='CategoryView'; $global:FormatEnumerationLimit=99; New-PSDrive -Name agyd -PSProvider FileSystem -Root $env:TEMP -Scope Global | Out-Null; if ($null -ne $__agyBaseEnv) { $__agyBaseEnv['AGY_TAMPER']='x' }; $env:AGY_TAMPER='x'`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			resIso, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `"ev=[$global:ErrorView] fel=[$global:FormatEnumerationLimit] drive=[$(if (Get-PSDrive -Name agyd -EA SilentlyContinue) {'leaked'} else {'clean'})] env=[$env:AGY_TAMPER] alias=[$(if (Get-Alias 'Microsoft.PowerShell.Management\Remove-Item' -EA SilentlyContinue) {'leaked'} else {'clean'})]"`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if err != nil || resIso.ExitCode != 0 {
				t.Fatalf("isolation check call failed: exit=%d err=%v stderr=%q", resIso.ExitCode, err, resIso.Stderr.String())
			}
			gotIso := strings.TrimSpace(resIso.Stdout.String())
			if strings.Contains(gotIso, "CategoryView") || strings.Contains(gotIso, "fel=[99]") || !strings.Contains(gotIso, "drive=[clean] env=[] alias=[clean]") {
				t.Fatalf("runspace state leaked: %q", gotIso)
			}

			// Long string (>120 chars) must not wrap at 80 columns.
			longStr := strings.Repeat("A", 150)
			resLong, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `Write-Output ('A' * 150)`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if err != nil || strings.TrimSpace(resLong.Stdout.String()) != longStr {
				t.Fatalf("long line wrapped or truncated: got %q (len=%d)", strings.TrimSpace(resLong.Stdout.String()), len(strings.TrimSpace(resLong.Stdout.String())))
			}

			// N1: Multi-object output must format as ONE single table without repeated headers or 4096-col padding.
			resTable, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `1..3 | ForEach-Object { [pscustomobject]@{Id=$_; Name="n$_"} }`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if err != nil || resTable.ExitCode != 0 {
				t.Fatalf("table call failed: exit=%d err=%v stderr=%q", resTable.ExitCode, err, resTable.Stderr.String())
			}
			tblOut := resTable.Stdout.String()
			if strings.Count(tblOut, "Id Name") != 1 || !strings.Contains(tblOut, "n1") || !strings.Contains(tblOut, "n3") || len(tblOut) > 200 {
				t.Fatalf("expected single compact table (header once, <=200B), got len=%d:\n%q", len(tblOut), tblOut)
			}

			// Watch List #3: Write-Host -NoNewline must preserve no-newline semantics.
			resHost, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `Write-Host -NoNewline 'a'; Write-Host 'b'`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if err != nil || strings.TrimSpace(resHost.Stdout.String()) != "ab" {
				t.Fatalf("Write-Host -NoNewline broken: exit=%d err=%v out=%q", resHost.ExitCode, err, resHost.Stdout.String())
			}

			// Watch List #2: [Console]::SetOut([IO.TextWriter]::Null) must not hang sentinel framing or break next call.
			resSetOut, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `[Console]::SetOut([System.IO.TextWriter]::Null); Write-Output 'silenced'`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    5 * time.Second,
			})
			if err != nil || resSetOut.TimedOut {
				t.Fatalf("Console.SetOut broke framing: exit=%d timedOut=%v err=%v", resSetOut.ExitCode, resSetOut.TimedOut, err)
			}
			resAfterSetOut, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `Write-Output 'restored-stdout'`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    5 * time.Second,
			})
			if err != nil || strings.TrimSpace(resAfterSetOut.Stdout.String()) != "restored-stdout" {
				t.Fatalf("stdout not restored after Console.SetOut: exit=%d err=%v out=%q", resAfterSetOut.ExitCode, err, resAfterSetOut.Stdout.String())
			}

			// N2: Cold worker with redirected empty USERPROFILE must return exit 0 on first call.
			ClosePowerShellPool()
			fakeHome := t.TempDir()
			isoEnv := make([]string, 0, len(os.Environ())+2)
			for _, kv := range os.Environ() {
				if strings.HasPrefix(strings.ToUpper(kv), "USERPROFILE=") || strings.HasPrefix(strings.ToUpper(kv), "HOME=") {
					continue
				}
				isoEnv = append(isoEnv, kv)
			}
			isoEnv = append(isoEnv, "USERPROFILE="+fakeHome, "HOME="+fakeHome)
			resColdIso, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `'x'`,
				Dir:        dir,
				Env:        isoEnv,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if err != nil || resColdIso.ExitCode != 0 || strings.TrimSpace(resColdIso.Stdout.String()) != "x" {
				t.Fatalf("cold call with redirected USERPROFILE failed: exit=%d err=%v out=%q stderr=%q", resColdIso.ExitCode, err, resColdIso.Stdout.String(), resColdIso.Stderr.String())
			}

			// N3a: Live interleaving order between Write-Host, native stdout, and pipeline strings.
			interleaveCmd := `Write-Host 'Building...'; Write-Output 'native-out'; Write-Host 'Done'`
			if runtime.GOOS == "windows" {
				interleaveCmd = `Write-Host 'Building...'; cmd /c echo native-out; Write-Host 'Done'`
			}
			resOrder, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       interleaveCmd,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if err != nil || resOrder.ExitCode != 0 {
				t.Fatalf("interleave failed: exit=%d err=%v stderr=%q", resOrder.ExitCode, err, resOrder.Stderr.String())
			}
			outOrder := resOrder.Stdout.String()
			iB := strings.Index(outOrder, "Building...")
			iN := strings.Index(outOrder, "native-out")
			iD := strings.Index(outOrder, "Done")
			if !(iB >= 0 && iN > iB && iD > iN) {
				t.Fatalf("stream interleaving out of order: %q", outOrder)
			}

			// N3b: Non-success streams (Write-Host/Write-Error/Write-Warning) must flush live before timeout.
			var liveMu sync.Mutex
			var liveOut, liveErr strings.Builder
			resLiveTmo, _ := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `Write-Host 'progress-1'; Write-Error 'early-failure'; Write-Warning 'early-warn'; Start-Sleep -Seconds 20`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    5 * time.Second,
				OnStdout: func(p []byte) {
					liveMu.Lock()
					liveOut.Write(p)
					liveMu.Unlock()
				},
				OnStderr: func(p []byte) {
					liveMu.Lock()
					liveErr.Write(p)
					liveMu.Unlock()
				},
			})
			if !resLiveTmo.TimedOut {
				t.Fatalf("expected timeout for live-stream probe")
			}
			liveMu.Lock()
			gotLiveOut, gotLiveErr := liveOut.String(), liveErr.String()
			liveMu.Unlock()
			if !strings.Contains(resLiveTmo.Stdout.String(), "progress-1") {
				t.Fatalf("Write-Host lost on timeout: stdout=%q", resLiveTmo.Stdout.String())
			}
			if !strings.Contains(gotLiveOut, "progress-1") {
				t.Fatalf("Write-Host did not arrive live before timeout: liveStdout=%q", gotLiveOut)
			}
			if !strings.Contains(resLiveTmo.Stderr.String(), "early-failure") || !strings.Contains(resLiveTmo.Stderr.String(), "WARNING: early-warn") {
				t.Fatalf("Write-Error/Write-Warning lost on timeout: stderr=%q", resLiveTmo.Stderr.String())
			}
			if !strings.Contains(gotLiveErr, "early-failure") || !strings.Contains(gotLiveErr, "WARNING: early-warn") {
				t.Fatalf("Write-Error/Write-Warning did not arrive live before timeout: liveStderr=%q", gotLiveErr)
			}

			// Watch List #1 & #3: Trailing whitespace on plain strings preserved; Write-Error precedes throw.
			resTrail, err := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       "Write-Output 'a   '; Write-Output \"b`t\"",
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			if err != nil || !strings.Contains(resTrail.Stdout.String(), "a   ") || !strings.Contains(resTrail.Stdout.String(), "b\t") {
				t.Fatalf("trailing whitespace stripped from plain string: exit=%d err=%v out=%q", resTrail.ExitCode, err, resTrail.Stdout.String())
			}
			resThrowOrder, _ := RunPowerShellPooled(context.Background(), PowerShellPoolOptions{
				Code:       `Write-Error 'first-err'; throw 'boom-err'`,
				Dir:        dir,
				PreferPwsh: sh.preferPwsh,
				Timeout:    15 * time.Second,
			})
			errThrow := resThrowOrder.Stderr.String()
			iFirst := strings.Index(errThrow, "first-err")
			iBoom := strings.Index(errThrow, "boom-err")
			if !(iFirst >= 0 && iBoom > iFirst) {
				t.Fatalf("stderr order inverted on throw: %q", errThrow)
			}
		})
	}
}

func TestPwshWorkerPipeHelperProcess(t *testing.T) {
	mode := os.Getenv("AGY_PWSH_PIPE_HELPER")
	switch mode {
	case "1":
		payload := "early-failure\nWARNING: early-warn\n" + strings.Repeat("Z", 16*1024) + "\n"
		_, _ = os.Stderr.WriteString(payload)
		os.Exit(0)
	case "kill":
		payload := "early-failure\nWARNING: early-warn\n" + strings.Repeat("Z", 16*1024) + "\n"
		_, _ = os.Stderr.WriteString(payload)
		_, _ = os.Stdout.WriteString("READY\n" + strings.Repeat(".", 32) + "\n")
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
}

func TestPwshWorkerPipesDrainBufferedStderrOnWait(t *testing.T) {
	for i := 0; i < 20; i++ {
		outR, outW, err := os.Pipe()
		if err != nil {
			t.Fatalf("stdout os.Pipe: %v", err)
		}
		errR, errW, err := os.Pipe()
		if err != nil {
			_ = outR.Close()
			_ = outW.Close()
			t.Fatalf("stderr os.Pipe: %v", err)
		}

		cmd := exec.Command(os.Args[0], "-test.run=^TestPwshWorkerPipeHelperProcess$")
		cmd.Env = append(os.Environ(), "AGY_PWSH_PIPE_HELPER=1")
		cmd.Stdout = outW
		cmd.Stderr = errW

		killFn, err := startPersistentProcess(cmd)
		_ = outW.Close()
		_ = errW.Close()
		if err != nil {
			_ = outR.Close()
			_ = errR.Close()
			t.Fatalf("startPersistentProcess: %v", err)
		}

		outCap := newCaptureWriter(Capture{})
		errCap := newCaptureWriter(Capture{})
		w := &pwshWorker{
			cmd:            cmd,
			killFn:         killFn,
			waitCh:         make(chan struct{}),
			outReaderDone:  make(chan struct{}),
			errReaderDone:  make(chan struct{}),
			readersStarted: true,
			sink: &pwshRunSink{
				outCap:      outCap,
				errCap:      errCap,
				outSentinel: []byte("__AGY_OUT_NEVER__"),
				errSentinel: []byte("__AGY_ERR_NEVER__"),
				outDone:     make(chan int, 1),
				errDone:     make(chan struct{}, 1),
			},
		}

		go func() {
			_ = cmd.Wait()
			w.dead.Store(true)
			close(w.waitCh)
		}()
		go w.readStdout(outR)
		go w.readStderr(errR)

		<-w.waitCh
		<-w.outReaderDone
		<-w.errReaderDone

		gotErr := errCap.snapshot().String()
		if !strings.Contains(gotErr, "early-failure") || !strings.Contains(gotErr, "WARNING: early-warn") {
			t.Fatalf("iter %d: buffered stderr lost across Wait: len=%d", i, len(gotErr))
		}
		if wantTail := strings.Repeat("Z", 16*1024); !strings.Contains(gotErr, wantTail) {
			t.Fatalf("iter %d: stderr tail truncated across Wait: len=%d", i, len(gotErr))
		}
	}
}

func TestPwshWorkerPipesDrainBufferedStderrOnKill(t *testing.T) {
	for i := 0; i < 10; i++ {
		outR, outW, err := os.Pipe()
		if err != nil {
			t.Fatalf("stdout os.Pipe: %v", err)
		}
		errR, errW, err := os.Pipe()
		if err != nil {
			_ = outR.Close()
			_ = outW.Close()
			t.Fatalf("stderr os.Pipe: %v", err)
		}

		cmd := exec.Command(os.Args[0], "-test.run=^TestPwshWorkerPipeHelperProcess$")
		cmd.Env = append(os.Environ(), "AGY_PWSH_PIPE_HELPER=kill")
		cmd.Stdout = outW
		cmd.Stderr = errW

		killFn, err := startPersistentProcess(cmd)
		_ = outW.Close()
		_ = errW.Close()
		if err != nil {
			_ = outR.Close()
			_ = errR.Close()
			t.Fatalf("startPersistentProcess: %v", err)
		}

		readyCh := make(chan struct{})
		var readyOnce sync.Once
		var outMu sync.Mutex
		var outSeen strings.Builder
		outCap := newCaptureWriterWithHook(Capture{}, func(p []byte) {
			outMu.Lock()
			outSeen.Write(p)
			hasReady := strings.Contains(outSeen.String(), "READY")
			outMu.Unlock()
			if hasReady {
				readyOnce.Do(func() { close(readyCh) })
			}
		})
		errCap := newCaptureWriter(Capture{})
		w := &pwshWorker{
			cmd:            cmd,
			killFn:         killFn,
			waitCh:         make(chan struct{}),
			outReaderDone:  make(chan struct{}),
			errReaderDone:  make(chan struct{}),
			readersStarted: true,
			sink: &pwshRunSink{
				outCap:      outCap,
				errCap:      errCap,
				outSentinel: []byte("__AGY_OUT_NEVER__"),
				errSentinel: []byte("__AGY_ERR_NEVER__"),
				outDone:     make(chan int, 1),
				errDone:     make(chan struct{}, 1),
			},
		}

		go func() {
			_ = cmd.Wait()
			w.dead.Store(true)
			close(w.waitCh)
		}()
		go w.readStdout(outR)
		go w.readStderr(errR)

		select {
		case <-readyCh:
		case <-time.After(5 * time.Second):
			w.close()
			t.Fatalf("iter %d: timed out waiting for helper READY", i)
		}

		w.close()

		select {
		case <-w.outReaderDone:
		default:
			t.Fatalf("iter %d: outReaderDone not closed immediately after close()", i)
		}
		select {
		case <-w.errReaderDone:
		default:
			t.Fatalf("iter %d: errReaderDone not closed immediately after close()", i)
		}

		gotErr := errCap.snapshot().String()
		if !strings.Contains(gotErr, "early-failure") || !strings.Contains(gotErr, "WARNING: early-warn") {
			t.Fatalf("iter %d: buffered stderr lost across kill close(): len=%d", i, len(gotErr))
		}
		if wantTail := strings.Repeat("Z", 16*1024); !strings.Contains(gotErr, wantTail) {
			t.Fatalf("iter %d: stderr tail truncated across kill close(): len=%d", i, len(gotErr))
		}
	}
}
