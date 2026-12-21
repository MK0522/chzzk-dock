param([string]$ReleaseTag = '')
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$metadata = (Get-Content -LiteralPath (Join-Path $root 'versioninfo.json') -Raw | ConvertFrom-Json).StringFileInfo
$version = $metadata.ProductVersion
if ($version -cnotmatch '^[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}(?:-(?:alpha|beta|rc)[1-9][0-9]{0,8})?$') {
    throw "Invalid application ProductVersion: '$version'."
}
$source = Get-Content -LiteralPath (Join-Path $root 'installer.iss') -Raw
$setupVersion = [regex]::Matches($source, '(?m)^#define MyAppVersion "([^"\r\n]+)"[ \t]*\r?$')
if ($setupVersion.Count -ne 1 -or $setupVersion[0].Groups[1].Value -cne $version) {
    throw 'Inno Setup and application source versions do not match.'
}
foreach ($name in @('chzzk-dock.exe', 'chzzk-dock-setup.exe')) {
    $artifact = Join-Path $root $name
    if (-not (Test-Path -LiteralPath $artifact -PathType Leaf)) { throw "Missing artifact: $name" }
    $pe = [Diagnostics.FileVersionInfo]::GetVersionInfo($artifact)
    if ($name -eq 'chzzk-dock.exe' -and $pe.FileDescription -cne $metadata.FileDescription) {
        throw 'Expected the installed edition of chzzk-dock.exe.'
    }
    $actual = [string]$pe.ProductVersion
    if ($actual.TrimEnd() -cne $version) { throw "$name ProductVersion '$actual' does not match '$version'." }
}
if ($ReleaseTag -and $ReleaseTag -cne "v$version") {
    throw "Release tag '$ReleaseTag' does not match artifact version 'v$version'."
}
Write-Output "Version verified: $version (app, installer and release tag when supplied)."
