param(
    [string]$OutPath = (Join-Path $PSScriptRoot 'agy-dart-hook.exe')
)

$ErrorActionPreference = 'Stop'

function Find-MSVC {
    $clInPath = Get-Command cl.exe -ErrorAction SilentlyContinue
    if ($clInPath) {
        $binDir = Split-Path -Parent $clInPath.Source
        return (Split-Path -Parent (Split-Path -Parent (Split-Path -Parent $binDir)))
    }
    if ($env:VCToolsInstallDir) {
        $vcTools = $env:VCToolsInstallDir.TrimEnd('\', '/')
        if (Test-Path (Join-Path $vcTools 'bin\Hostx64\x64\cl.exe')) {
            return $vcTools
        }
    }
    $roots = @()
    if ($env:VCINSTALLDIR) {
        $roots += (Join-Path $env:VCINSTALLDIR.TrimEnd('\', '/') 'Tools\MSVC')
    }
    $vswhereCandidates = @()
    foreach ($pf in @(${env:ProgramFiles(x86)}, $env:ProgramFiles) | Where-Object { $_ }) {
        $vswhereCandidates += (Join-Path $pf 'Microsoft Visual Studio\Installer\vswhere.exe')
    }
    foreach ($vswhere in ($vswhereCandidates | Where-Object { Test-Path $_ })) {
        $instPath = & $vswhere -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath 2>$null
        if ($LASTEXITCODE -eq 0 -and $instPath) {
            foreach ($p in @($instPath)) {
                $tr = $p.Trim()
                if ($tr) {
                    $roots += (Join-Path $tr 'VC\Tools\MSVC')
                }
            }
        }
    }
    foreach ($pf in @($env:ProgramFiles, ${env:ProgramFiles(x86)}) | Where-Object { $_ }) {
        foreach ($ver in @('2022', '2019')) {
            foreach ($ed in @('BuildTools', 'Community', 'Professional', 'Enterprise')) {
                $roots += (Join-Path $pf "Microsoft Visual Studio\$ver\$ed\VC\Tools\MSVC")
            }
        }
    }
    foreach ($r in ($roots | Select-Object -Unique)) {
        if (Test-Path $r) {
            $vers = Get-ChildItem $r -Directory | Sort-Object Name -Descending
            foreach ($v in $vers) {
                $cl = Join-Path $v.FullName 'bin\Hostx64\x64\cl.exe'
                if (Test-Path $cl) { return $v.FullName }
            }
        }
    }
    throw "MSVC cl.exe not found; install Visual Studio Build Tools, set VCToolsInstallDir/VCINSTALLDIR, or add cl.exe to PATH."
}

function Find-WinSDK {
    $roots = @()
    if ($env:WindowsSdkDir) {
        $envRoot = $env:WindowsSdkDir.TrimEnd('\', '/')
        if ($env:WindowsSDKVersion) {
            $envVer = $env:WindowsSDKVersion.Trim().TrimEnd('\', '/')
            if ($envVer -and
                (Test-Path (Join-Path $envRoot "Include\$envVer\ucrt\stdio.h")) -and
                (Test-Path (Join-Path $envRoot "Lib\$envVer\um\x64\kernel32.lib"))) {
                return @{ Root = $envRoot; Version = $envVer }
            }
        }
        $roots += $envRoot
    }
    foreach ($regPath in @(
        'HKLM:\SOFTWARE\Microsoft\Windows Kits\Installed Roots',
        'HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows Kits\Installed Roots'
    )) {
        $props = Get-ItemProperty -Path $regPath -Name KitsRoot10 -ErrorAction SilentlyContinue
        if ($props -and $props.KitsRoot10) {
            $roots += $props.KitsRoot10.TrimEnd('\', '/')
        }
    }
    foreach ($pf in @(${env:ProgramFiles(x86)}, $env:ProgramFiles) | Where-Object { $_ }) {
        $roots += (Join-Path $pf 'Windows Kits\10')
    }
    foreach ($r in ($roots | Select-Object -Unique)) {
        $inc = Join-Path $r 'Include'
        if (Test-Path $inc) {
            $vers = Get-ChildItem $inc -Directory | Where-Object { $_.Name -match '^10\.0\.' } | Sort-Object Name -Descending
            foreach ($v in $vers) {
                if ((Test-Path (Join-Path $v.FullName 'ucrt\stdio.h')) -and
                    (Test-Path (Join-Path $r "Lib\$($v.Name)\um\x64\kernel32.lib"))) {
                    return @{ Root = $r; Version = $v.Name }
                }
            }
        }
    }
    throw "Windows 10/11 SDK not found; install the Windows SDK or set WindowsSdkDir (and optionally WindowsSDKVersion)."
}

$msvcRoot = Find-MSVC
$sdk = Find-WinSDK
$sdkRoot = $sdk.Root
$sdkVer = $sdk.Version

$env:PATH    = "$msvcRoot\bin\Hostx64\x64;$env:PATH"
$env:INCLUDE = "$msvcRoot\include;$sdkRoot\Include\$sdkVer\ucrt;$sdkRoot\Include\$sdkVer\um;$sdkRoot\Include\$sdkVer\shared"
$env:LIB     = "$msvcRoot\lib\x64;$sdkRoot\Lib\$sdkVer\ucrt\x64;$sdkRoot\Lib\$sdkVer\um\x64"

$outDir = Split-Path -Parent $OutPath
if ($outDir -and -not (Test-Path $outDir)) {
    New-Item -ItemType Directory -Force $outDir | Out-Null
}

$src = @(
    (Join-Path $PSScriptRoot 'main.c'),
    (Join-Path $PSScriptRoot 'hook_json.c')
)
$objDir = Join-Path ([System.IO.Path]::GetTempPath()) "agy-dart-hook-$PID"
New-Item -ItemType Directory -Force -Path $objDir | Out-Null
try {
    & cl.exe /nologo /O2 /MT /W4 /WX /utf-8 "/Fo:$objDir\" "/Fe:$OutPath" @src kernel32.lib
    if ($LASTEXITCODE -ne 0) {
        throw "cl.exe failed with exit code $LASTEXITCODE"
    }
} finally {
    Remove-Item $objDir -Recurse -Force -ErrorAction SilentlyContinue
}

$info = Get-Item $OutPath
Write-Host "Built $($info.FullName) ($($info.Length) bytes)"
