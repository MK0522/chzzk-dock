param([string]$ReleaseTag = '')
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$metadata = (Get-Content -LiteralPath (Join-Path $root 'packaging/versioninfo.json') -Raw | ConvertFrom-Json).StringFileInfo
$version = $metadata.ProductVersion
if ($version -cnotmatch '^[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}(?:-(?:alpha|beta|rc)[1-9][0-9]{0,8})?$') {
    throw "Invalid application ProductVersion: '$version'."
}
$source = Get-Content -LiteralPath (Join-Path $root 'packaging/installer.iss') -Raw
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
# The native DLL has its own release cadence; never compare it with the app tag.
$pluginSource = Get-Content -LiteralPath (Join-Path $root 'obs-plugin/CMakeLists.txt') -Raw
$pluginVersion = [regex]::Matches($pluginSource, '(?m)^set\(OBS_PLUGIN_VERSION "([1-9][0-9]{0,4})"\)[ \t]*\r?$')
if ($pluginVersion.Count -ne 1) { throw 'Expected one OBS_PLUGIN_VERSION in obs-plugin/CMakeLists.txt.' }
$expectedPluginVersion = $pluginVersion[0].Groups[1].Value
if ([int]$expectedPluginVersion -gt [uint16]::MaxValue) { throw 'OBS_PLUGIN_VERSION exceeds 65535.' }
$dll = Join-Path $root 'obs-plugin/build/plugin/Release/chzzk-dock.dll'
$pluginPE = [Diagnostics.FileVersionInfo]::GetVersionInfo($dll)
$expectedFileVersion = "$expectedPluginVersion.0.0.0"
$fixedFileVersion = $pluginPE.FileMajorPart, $pluginPE.FileMinorPart, $pluginPE.FileBuildPart, $pluginPE.FilePrivatePart -join '.'
$fixedProductVersion = $pluginPE.ProductMajorPart, $pluginPE.ProductMinorPart, $pluginPE.ProductBuildPart, $pluginPE.ProductPrivatePart -join '.'
if ($pluginPE.ProductVersion -cne $expectedPluginVersion -or $pluginPE.FileVersion -cne $expectedFileVersion -or
    $fixedFileVersion -cne $expectedFileVersion -or $fixedProductVersion -cne $expectedFileVersion) {
    throw "Expected OBS plugin ProductVersion '$expectedPluginVersion' and fixed file/product version '$expectedFileVersion'."
}
if ($ReleaseTag -and $ReleaseTag -cne "v$version") {
    throw "Release tag '$ReleaseTag' does not match artifact version 'v$version'."
}
Write-Output "Version verified: app/installer $version, OBS plugin $expectedPluginVersion (release tag checked when supplied)."
