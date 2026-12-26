<#
.SYNOPSIS
  One-command pure-Go Windows installer for agy-dart (supports both clone-free `irm ... | iex` and local repo runs).
.EXAMPLE
  irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/install.ps1 | iex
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

$ErrorActionPreference = "Stop"
$ScriptPath = $MyInvocation.MyCommand.Path

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
  $msg = "Go toolchain not found. Install Go (https://go.dev/dl/) or download a prebuilt agy-dart.exe from https://github.com/zou172866/Antigravity-agy-dart/releases"
  if ($ScriptPath) { Write-Error $msg; exit 1 } else { throw $msg }
}

$projectDir = ""
if ($PSBoundParameters.ContainsKey("Project") -and -not [string]::IsNullOrWhiteSpace($Project)) {
  if (-not (Test-Path -LiteralPath $Project -PathType Container)) {
    $msg = "Project directory not found: $Project"
    if ($ScriptPath) { Write-Error $msg; exit 1 } else { throw $msg }
  }
  $projectDir = (Resolve-Path -LiteralPath $Project).Path
}

$ScriptDir = if ($ScriptPath) { Split-Path -Parent $ScriptPath } else { "" }
$TempWorkDir = Join-Path ([System.IO.Path]::GetTempPath()) ("agy-dart-bootstrap-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $TempWorkDir | Out-Null

try {
  $SrcDir = ""
  if ($ScriptDir -and (Test-Path -LiteralPath (Join-Path $ScriptDir "go.mod"))) {
    $SrcDir = $ScriptDir
  } elseif ((Test-Path -LiteralPath "go.mod") -and (Test-Path -LiteralPath "cmd\agy-dart")) {
    $SrcDir = (Get-Location).Path
  } else {
    $RepoDir = Join-Path $TempWorkDir "repo"
    if (Get-Command git -ErrorAction SilentlyContinue) {
      Write-Host "[agy-dart] Fetching source from GitHub (main)..."
      & git clone --depth 1 --quiet "https://github.com/zou172866/Antigravity-agy-dart.git" $RepoDir
      if ($LASTEXITCODE -ne 0) { throw "git clone failed with exit code $LASTEXITCODE" }
    } else {
      Write-Host "[agy-dart] Downloading source archive from GitHub (main)..."
      $ZipFile = Join-Path $TempWorkDir "agy-dart.zip"
      Invoke-WebRequest -Uri "https://github.com/zou172866/Antigravity-agy-dart/archive/refs/heads/main.zip" -OutFile $ZipFile -UseBasicParsing
      Expand-Archive -Path $ZipFile -DestinationPath $TempWorkDir -Force
      $Extracted = Get-ChildItem -Path $TempWorkDir -Directory -Filter "*agy-dart-*" | Select-Object -First 1
      if (-not $Extracted) { throw "Failed to unpack agy-dart archive." }
      $RepoDir = $Extracted.FullName
    }
    $SrcDir = $RepoDir
  }

  $BinPath = Join-Path $TempWorkDir "agy-dart.exe"
  Write-Host "[agy-dart] Building pure Go binary..."
  Push-Location $SrcDir
  try {
    $prevCgo = $env:CGO_ENABLED
    $env:CGO_ENABLED = "0"
    & go build -ldflags="-s -w" -o $BinPath ./cmd/agy-dart
    $buildCode = $LASTEXITCODE
  } finally {
    $env:CGO_ENABLED = $prevCgo
    Pop-Location
  }
  if ($buildCode -ne 0) { throw "go build failed with exit code $buildCode" }

  $cliArgs = @($Command)
  if ($Command -eq "install") {
    if ($PSBoundParameters.ContainsKey("Mode")) {
      $cliArgs += @("--mode", $Mode)
    }
    if ($PSBoundParameters.ContainsKey("ToolLoading")) {
      $cliArgs += @("--tool-loading", $ToolLoading)
    }
  } elseif ($Command -eq "mode") {
    $cliArgs += $Mode
  } elseif ($Command -eq "tool-loading") {
    $cliArgs += $ToolLoading
  } elseif ($Command -eq "doctor" -or $Command -eq "status") {
    if ($Json) { $cliArgs += "--json" }
  }
  if ($projectDir) {
    $cliArgs += "--project"
  }

  $runCode = 0
  if ($projectDir) {
    Push-Location -LiteralPath $projectDir
    try {
      & $BinPath @cliArgs
      $runCode = $LASTEXITCODE
    } finally {
      Pop-Location
    }
  } else {
    & $BinPath @cliArgs
    $runCode = $LASTEXITCODE
  }
  if ($runCode -ne 0) {
    if ($ScriptPath) { exit $runCode } else { throw "agy-dart installer failed with exit code $runCode" }
  }
} finally {
  if ($TempWorkDir -and (Test-Path -LiteralPath $TempWorkDir)) {
    Remove-Item -LiteralPath $TempWorkDir -Recurse -Force -ErrorAction SilentlyContinue
  }
}
