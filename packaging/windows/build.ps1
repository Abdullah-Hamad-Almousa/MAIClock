param(
    [string]$Version = "dev",
    [string]$Commit = "",
    [string]$BuildDate = "",
    [string]$OutDir = "dist",
    [string]$Arch = "",
    [switch]$Console,
    [switch]$EmbedResources
)

$ErrorActionPreference = "Stop"

$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
Push-Location $RepoRoot
try {
    if (-not $Arch) {
        $Arch = (& go env GOARCH).Trim()
    }
    if (-not $Arch) {
        $Arch = "amd64"
    }

    $SysoPath = Join-Path $RepoRoot "cmd\app\rsrc_windows_$Arch.syso"
    $CreatedSyso = $false

    $CleanVersion = $Version.TrimStart('v')
    $NumericVersion = $null
    if ($CleanVersion -match '^(\d+\.\d+\.\d+)\.(\d+)') {
        $NumericVersion = "$($Matches[1]).$($Matches[2])"
    } elseif ($CleanVersion -match '^(\d+\.\d+\.\d+)') {
        $NumericVersion = "$($Matches[1]).0"
    }

    if ($EmbedResources) {
        $goWinres = Get-Command go-winres -ErrorAction SilentlyContinue
        $windres = Get-Command windres -ErrorAction SilentlyContinue
        $rsrc = Get-Command rsrc -ErrorAction SilentlyContinue
        if ($goWinres) {
            $WinresArgs = @("make", "--in", (Join-Path $PSScriptRoot "winres.json"), "--arch", $Arch, "--out", (Join-Path $RepoRoot "cmd\app\rsrc"))
            if ($NumericVersion) {
                $WinresArgs += @("--file-version", $NumericVersion, "--product-version", $NumericVersion)
            }
            & $goWinres.Source @WinresArgs
            if ($LASTEXITCODE -ne 0) {
                exit $LASTEXITCODE
            }
            $CreatedSyso = $true
        } elseif ($windres) {
            Push-Location $PSScriptRoot
            try {
                & $windres.Source -i maiclock.rc -o $SysoPath -O coff
            } finally {
                Pop-Location
            }
            $CreatedSyso = $true
        } elseif ($rsrc) {
            & $rsrc.Source -manifest (Join-Path $PSScriptRoot "maiclock.manifest") -ico (Join-Path $PSScriptRoot "maiclock.ico") -arch $Arch -o $SysoPath
            $CreatedSyso = $true
        } else {
            throw "Neither 'go-winres', 'windres', nor 'rsrc' was found on PATH; cannot embed Windows resources."
        }
    }

    New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
    $OutExe = Join-Path $OutDir "maiclock.exe"

    $LdFlags = "-s -w -X maiclock/internal/app.version=$CleanVersion"
    if ($Commit) {
        $LdFlags = "$LdFlags -X maiclock/internal/app.commit=$Commit"
    }
    if ($BuildDate) {
        $LdFlags = "$LdFlags -X maiclock/internal/app.buildDate=$BuildDate"
    }
    if (-not $Console) {
        $LdFlags = "-H windowsgui $LdFlags"
    }

    $env:GOOS = "windows"
    $env:GOARCH = $Arch
    $env:CGO_ENABLED = "0"
    & go build -trimpath -ldflags $LdFlags -o $OutExe ./cmd/app
    if ($LASTEXITCODE -ne 0) {
        exit $LASTEXITCODE
    }

    Write-Host "Built $OutExe (GOARCH=$Arch, WindowsGUI=$(-not $Console), EmbeddedResources=$CreatedSyso)"
} finally {
    if ($CreatedSyso -and (Test-Path $SysoPath)) {
        Remove-Item -Force $SysoPath
    }
    Pop-Location
}
