param([switch]$ForRelease)

# Build and package the portable edition. Keep the runnable build at the repository root.
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$root = Split-Path -Parent $PSScriptRoot
$exe = Join-Path $root 'chzzk-dock.exe'
$resource = Join-Path $root 'resource_windows_amd64.syso'
$outputDir = $root
if ($ForRelease) {
    if ($env:GITHUB_ACTIONS -cne 'true') { throw '-ForRelease is only for GitHub Actions.' }
} else {
    $outputDir = [Environment]::GetFolderPath([Environment+SpecialFolder]::DesktopDirectory)
    if (!$outputDir -or !(Test-Path -LiteralPath $outputDir -PathType Container)) {
        throw 'Windows Desktop directory is unavailable.'
    }
}
Push-Location -LiteralPath $root
try {
    $version = (Get-Content -LiteralPath packaging/versioninfo.json -Raw -Encoding utf8 | ConvertFrom-Json).StringFileInfo.ProductVersion
    if ($version -notmatch '^\d+\.\d+\.\d+(-(alpha|beta|rc)\d+)?$' -or
        !(Select-String -LiteralPath packaging/installer.iss -SimpleMatch -Quiet ('#define MyAppVersion "' + $version + '"'))) {
        throw 'The installer and app versions must match.'
    }
    $zipName = if ($ForRelease) { 'chzzk-dock-portable-win-x64.zip' } else { "chzzk-dock-v$version-portable-win-x64.zip" }
    $zip = Join-Path $outputDir $zipName
    if (Test-Path -LiteralPath $zip) { throw "ZIP already exists: $zip" }
    if (!(Test-Path -LiteralPath packaging/icon-portable.ico -PathType Leaf)) { throw 'Portable icon is missing.' }
    if (Test-Path -LiteralPath $exe) {
        try {
            $probe = [IO.File]::Open($exe, 'Open', 'ReadWrite', 'None')
            $probe.Dispose()
        } catch {
            throw 'Cannot replace chzzk-dock.exe. Close the running copy first; no alternate EXE was built.'
        }
    }
    if (!(Test-Path -LiteralPath $resource -PathType Leaf)) { throw 'Normal Windows resource is missing.' }
    $normalResource = [IO.File]::ReadAllBytes($resource)
    $normalResourceDate = [IO.File]::GetLastWriteTimeUtc($resource)
    $description = 'CHZZK OBS Dock (포터블)'
    try {
        go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0 -64 -icon packaging/icon-portable.ico -description $description -o $resource packaging/versioninfo.json
        go build -tags obsplugin -trimpath '-ldflags=-H windowsgui -s -w -X chzzk-dock/internal/core.distribution=portable' -o $exe .
    } finally {
        [IO.File]::WriteAllBytes($resource, $normalResource)
        [IO.File]::SetLastWriteTimeUtc($resource, $normalResourceDate)
    }
    $pe = [Diagnostics.FileVersionInfo]::GetVersionInfo($exe)
    if ($pe.FileDescription -ne $description -or $pe.ProductVersion -ne $version) {
        throw "Unexpected portable EXE metadata: $($pe.FileDescription) / $($pe.ProductVersion)"
    }
    Add-Type -AssemblyName System.IO.Compression
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $output = [IO.File]::Open($zip, 'CreateNew', 'ReadWrite', 'None')
    try {
        $archive = [IO.Compression.ZipArchive]::new($output, 'Create', $true)
        try {
            [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive, $exe, 'chzzk-dock.exe')
            [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive, (Join-Path $root 'LICENSE'), 'LICENSE')
            [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive, (Join-Path $root 'docs/PORTABLE-README.txt'), 'README.txt')
        } finally { $archive.Dispose() }
    } finally { $output.Dispose() }

    $archive = [IO.Compression.ZipFile]::OpenRead($zip)
    try {
        $entry = $archive.GetEntry('chzzk-dock.exe')
        if ($archive.Entries.Count -ne 3 -or !$entry -or !$archive.GetEntry('README.txt') -or !$archive.GetEntry('LICENSE')) {
            throw 'Unexpected portable ZIP layout.'
        }
        $stream = $entry.Open()
        try {
            $packagedHash = (Get-FileHash -InputStream $stream -Algorithm SHA256).Hash
        } finally { $stream.Dispose() }
        if ($packagedHash -ne (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash) { throw 'ZIP EXE does not match the build.' }
        Write-Output "PORTABLE_ZIP=$zip"
        Write-Output "PRODUCT_VERSION=$version"
        Write-Output "PORTABLE_SHA256=$packagedHash"
    } finally { $archive.Dispose() }
} finally { Pop-Location }
