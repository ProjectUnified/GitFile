[CmdletBinding()]
param(
    [string]$Version = $(if ($env:GITFILE_VERSION) { $env:GITFILE_VERSION } else { "latest" }),
    [string]$InstallDir = $env:GITFILE_INSTALL_DIR,
    [string]$ReleaseBase = $env:GITFILE_RELEASE_BASE
)

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

if ($PSVersionTable.PSVersion.Major -lt 6) {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
}

if (-not $InstallDir) {
    $InstallDir = Join-Path $env:LOCALAPPDATA "Programs\gitfile"
}

$procArch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
$arch = switch ($procArch) {
    "AMD64" { "amd64" }
    "ARM64" { "arm64" }
    default { throw "gitfile: unsupported architecture: $procArch" }
}

$repo = if ($env:GITFILE_REPO) { $env:GITFILE_REPO } else { "ProjectUnified/GitFile" }
if ($ReleaseBase) {
    $base = $ReleaseBase
} elseif ($Version -eq "latest") {
    $base = "https://github.com/$repo/releases/latest/download"
} else {
    $base = "https://github.com/$repo/releases/download/$Version"
}
$asset = "gitfile-windows-$arch.exe"

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("gitfile-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    $download = {
        param([string]$Uri, [string]$OutFile)
        if ($PSVersionTable.PSVersion.Major -lt 6) {
            Invoke-WebRequest -Uri $Uri -OutFile $OutFile -UseBasicParsing
        } else {
            Invoke-WebRequest -Uri $Uri -OutFile $OutFile
        }
    }

    $assetPath = Join-Path $tmp $asset
    $sumsPath = Join-Path $tmp "SHA256SUMS"
    & $download "$base/$asset" $assetPath
    & $download "$base/SHA256SUMS" $sumsPath

    $expectedHash = $null
    foreach ($line in Get-Content -LiteralPath $sumsPath) {
        $parts = $line.Trim() -split '\s+'
        if ($parts.Count -ge 2 -and $parts[1] -eq $asset) {
            $expectedHash = $parts[0].ToLowerInvariant()
            break
        }
    }
    if (-not $expectedHash) {
        throw "gitfile: $asset missing from SHA256SUMS"
    }
    $actualHash = (Get-FileHash -LiteralPath $assetPath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualHash -ne $expectedHash) {
        throw "gitfile: checksum mismatch for $asset"
    }

    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    $target = Join-Path $InstallDir "gitfile.exe"
    Copy-Item -Force -LiteralPath $assetPath -Destination $target
    Write-Host "installed $target"

    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    $entries = @()
    if ($userPath) { $entries = $userPath -split ';' }
    if ($entries -notcontains $InstallDir) {
        $newPath = if ($userPath) { $userPath.TrimEnd(';') + ';' + $InstallDir } else { $InstallDir }
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        $env:Path = "$env:Path;$InstallDir"
        Write-Host "added $InstallDir to user PATH (open a new terminal to use it)"
    }
} finally {
    Remove-Item -Recurse -Force -LiteralPath $tmp -ErrorAction SilentlyContinue
}
