param(
    [Parameter(Mandatory=$true)]
    [string]$NewVersion
)

[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8

$ver = $NewVersion.TrimStart('v', 'V').Trim()
if ($ver -notmatch '^(\d+)\.(\d+)\.(\d+)(?:-(?:alpha|beta|rc)([1-9]\d*))?$') {
    Write-Error "Version must match Major.Minor.Patch or Major.Minor.Patch-(alpha|beta|rc)N (e.g. 0.5.6 or 0.6.4-beta1)"
    exit 1
}
$major = [int]$Matches[1]
$minor = [int]$Matches[2]
$patch = [int]$Matches[3]
$build = if ($Matches[4]) { [int]$Matches[4] } else { 0 }

$repoRoot = Split-Path -Parent $PSScriptRoot

Write-Host "======================================================"
Write-Host "  Bumping CHZZK OBS Dock version to v$ver"
Write-Host "======================================================"

$viPath = Join-Path $repoRoot "packaging/versioninfo.json"
if (Test-Path $viPath) {
    $vi = Get-Content $viPath -Raw -Encoding UTF8 | ConvertFrom-Json
    foreach ($version in $vi.FixedFileInfo.FileVersion, $vi.FixedFileInfo.ProductVersion) {
        $version.Major = $major
        $version.Minor = $minor
        $version.Patch = $patch
        $version.Build = $build
    }
    $vi.StringFileInfo.FileVersion = "$major.$minor.$patch.$build"
    $vi.StringFileInfo.ProductVersion = "$ver"
    $newJson = $vi | ConvertTo-Json -Depth 10
    $utf8NoBom = New-Object System.Text.UTF8Encoding $false
    [System.IO.File]::WriteAllText((Resolve-Path $viPath).Path, $newJson, $utf8NoBom)
    Write-Host "[OK] Updated $viPath"
}

$manifestPath = Join-Path $repoRoot "packaging/app.manifest"
if (Test-Path $manifestPath) {
    $m = Get-Content $manifestPath -Raw -Encoding UTF8
    $m = $m -replace '(<assemblyIdentity\s+version=")[^"]+(")', "`${1}$major.$minor.$patch.$build`$2"
    $utf8NoBom = New-Object System.Text.UTF8Encoding $false
    [System.IO.File]::WriteAllText((Resolve-Path $manifestPath).Path, $m, $utf8NoBom)
    Write-Host "[OK] Updated $manifestPath"
}

$issPath = Join-Path $repoRoot "packaging/installer.iss"
if (Test-Path $issPath) {
    $c = Get-Content $issPath -Raw -Encoding UTF8
    $c = $c -replace '#define MyAppVersion "[^"]+"', "#define MyAppVersion `"$ver`""
    Set-Content $issPath -Value $c -Encoding UTF8
    Write-Host "[OK] Updated $issPath"
}

Write-Host "[*] Regenerating PE Resource (resource_windows_amd64.syso)..."
$sysoOut = Join-Path $repoRoot "resource_windows_amd64.syso"
go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0 -64 -o $sysoOut $viPath
if ($LASTEXITCODE -eq 0) {
    Write-Host "[OK] PE Resource generated successfully."
} else {
    Write-Error "Failed to generate PE Resource."
    exit 1
}

Write-Host "======================================================"
Write-Host "  Successfully bumped version to v$ver!"
Write-Host "======================================================"
