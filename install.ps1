<#
.SYNOPSIS
  One-command pure-Go Windows installer for agy-dart (supports both clone-free `irm ... | iex` and local repo runs).
.EXAMPLE
  irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.12/install.ps1 | iex
  .\install.ps1 -ToolLoading fast-eager
  .\install.ps1 -Command doctor
#>
param(
  [ValidateSet("install", "doctor", "status", "uninstall", "mode", "tool-loading")]
  [string]$Command = "install",
  [ValidateSet("host-45k", "balanced-16k", "fast-32k", "strict-8k", "no-read-hook")]
  [string]$Mode = "host-45k",
  [ValidateSet("fast-eager", "lazy", "eager")]
  [string]$ToolLoading = "fast-eager",
  [switch]$Json,
  [string]$Project = ""
)

# Run a local source build only when the installer file is part of a checkout.
$ScriptPath = $MyInvocation.MyCommand.Path
$Options = $PSBoundParameters
& {
  $ErrorActionPreference = "Stop"
  $projectDir = ""
  if (-not [string]::IsNullOrWhiteSpace($Project)) {
    if (-not (Test-Path -LiteralPath $Project -PathType Container)) {
      throw "Project directory not found: $Project"
    }
    $projectDir = (Resolve-Path -LiteralPath $Project).Path
  }

  $TempWorkDir = Join-Path ([System.IO.Path]::GetTempPath()) ("agy-dart-bootstrap-" + [guid]::NewGuid().ToString("N"))
  New-Item -ItemType Directory -Path $TempWorkDir | Out-Null
  try {
    $BinPath = Join-Path $TempWorkDir "agy-dart.exe"
    $ShimBinPath = Join-Path $TempWorkDir "agy-dart-shim.exe"
    $ScriptDir = if ($ScriptPath) { Split-Path -Parent $ScriptPath }
    if ($ScriptDir -and (Test-Path -LiteralPath "$ScriptDir\go.mod") -and (Test-Path -LiteralPath "$ScriptDir\cmd\agy-dart\main.go")) {
      if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw "Install Go to build from a local checkout." }
      Write-Host "[agy-dart] Building pure Go binaries (agy-dart + zero-crypto agy-dart-shim)..."
      Push-Location -LiteralPath $ScriptDir
      try {
        $prevCgo = $env:CGO_ENABLED
        $env:CGO_ENABLED = "0"
        & go build -ldflags="-s -w" -o $BinPath ./cmd/agy-dart
        if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }
        & go build -ldflags="-s -w" -o $ShimBinPath ./cmd/agy-dart-shim
        if ($LASTEXITCODE -ne 0) { throw "go build agy-dart-shim failed with exit code $LASTEXITCODE" }
      } finally {
        $env:CGO_ENABLED = $prevCgo
        Pop-Location
      }
    } else {
      $Release = "https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.12"
      $Machine = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
      if ($Machine -notin @("AMD64", "ARM64")) { throw "This installer requires Windows amd64 or arm64." }
      $Asset = "agy-dart-windows-$($Machine.ToLowerInvariant()).exe"
      $Checksums = Join-Path $TempWorkDir "SHA256SUMS.txt"
      Invoke-WebRequest -UseBasicParsing -Uri "$Release/SHA256SUMS.txt" -OutFile $Checksums
      $Pattern = '^[0-9a-fA-F]{64}  ' + [regex]::Escape($Asset) + '$'
      $Entry = @(Get-Content -LiteralPath $Checksums | Where-Object { $_ -cmatch $Pattern })
      if ($Entry.Count -ne 1) { throw "Missing or invalid SHA-256 for $Asset." }
      Invoke-WebRequest -UseBasicParsing -Uri "$Release/$Asset" -OutFile $BinPath
      if ((Get-FileHash -Algorithm SHA256 -LiteralPath $BinPath).Hash -ne $Entry[0].Substring(0, 64)) {
        throw "SHA-256 mismatch for $Asset."
      }
    }

    $cliArgs = @($Command)
    if ($Command -eq "install") {
      if ($Options.ContainsKey("Mode")) { $cliArgs += @("--mode", $Mode) }
      if ($Options.ContainsKey("ToolLoading")) { $cliArgs += @("--tool-loading", $ToolLoading) }
    } elseif ($Command -eq "mode") {
      $cliArgs += $Mode
    } elseif ($Command -eq "tool-loading") {
      $cliArgs += $ToolLoading
    } elseif ($Json -and $Command -in @("doctor", "status")) {
      $cliArgs += "--json"
    }

    if ($projectDir) {
      $cliArgs += "--project"
      Push-Location -LiteralPath $projectDir
    }
    try {
      & $BinPath @cliArgs
      $runCode = $LASTEXITCODE
    } finally {
      if ($projectDir) { Pop-Location }
    }
    if ($runCode -ne 0) {
      if ($ScriptPath) { exit $runCode }
      throw "agy-dart installer failed with exit code $runCode"
    }
  } finally {
    Remove-Item -LiteralPath $TempWorkDir -Recurse -Force -ErrorAction SilentlyContinue
  }
}
