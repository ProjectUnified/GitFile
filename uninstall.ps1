[CmdletBinding()]
param(
    [string]$InstallDir = $env:GITFILE_INSTALL_DIR
)

$ErrorActionPreference = "Stop"

if (-not $InstallDir) {
    $InstallDir = Join-Path $env:LOCALAPPDATA "Programs\gitfile"
}

$target = Join-Path $InstallDir "gitfile.exe"
if (-not (Test-Path -LiteralPath $target)) {
    throw "gitfile: not installed at $target"
}

Remove-Item -Force -LiteralPath $target
if ((Test-Path -LiteralPath $InstallDir) -and -not (Get-ChildItem -LiteralPath $InstallDir -Force | Select-Object -First 1)) {
    Remove-Item -Force -LiteralPath $InstallDir
}

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($userPath) {
    $entries = $userPath -split ';' | Where-Object { $_ -and $_ -ne $InstallDir }
    $newPath = $entries -join ';'
    if ($newPath -ne $userPath) {
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
    }
}
$env:Path = (($env:Path -split ';') | Where-Object { $_ -ne $InstallDir }) -join ';'

Write-Host "removed $target"
