[CmdletBinding()]
param(
  [string]$Iscc = (Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Programs\Inno Setup 6\ISCC.exe'),
  [string]$Payload = (Join-Path (Split-Path $PSScriptRoot -Parent) 'chzzk-dock.exe')
)
# Non-installing guard tests; this compiles a unique dummy AppId with no
# installable files, no uninstall record, no icons and no Run section.
$ErrorActionPreference = 'Stop'
if (-not (Test-Path -LiteralPath $Iscc)) {
  $cmd = Get-Command iscc -ErrorAction SilentlyContinue
  if ($cmd) {
    $Iscc = $cmd.Source
  } elseif (Test-Path -LiteralPath 'C:\Program Files (x86)\Inno Setup 6\ISCC.exe') {
    $Iscc = 'C:\Program Files (x86)\Inno Setup 6\ISCC.exe'
  }
}
$Payload = (Resolve-Path -LiteralPath $Payload).ProviderPath
$include = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot 'installer-replace.iss')).ProviderPath
$id = [guid]::NewGuid().ToString('N')
$root = Join-Path ([IO.Path]::GetTempPath()) "Chzzk-Guard-$id"
$null = New-Item -ItemType Directory -Path $root -ErrorAction Stop
$fixture = Join-Path $root 'guards.iss'
$fixtureInclude = Join-Path $root 'fixture-replace.iss'
$binary = Join-Path $root 'guards.exe'
$sentinel = Join-Path $root 'unrelated.exe'
[IO.File]::WriteAllText($sentinel, 'Preserve this other file')
$original = (Get-FileHash -LiteralPath $sentinel).Hash
$quoted = $Payload.Replace("'","''")
$version = (Get-Item -LiteralPath $Payload).VersionInfo.ProductVersion
if ($version -cnotmatch '^[0-9]+\.[0-9]+\.[0-9]+(?:-(?:alpha|beta|rc)[0-9]+)?$') { throw "Unexpected test payload version: $version" }
$wrongVersion = if ($version -eq '0.0.0') { '0.0.1' } else { '0.0.0' }
# Allow remaining guard tests to run on elevated CI runners without changing production installer-replace.iss.
$adminGuard = "RxRequire((not IsAdmin) and (not IsAdminInstallMode), 'Update copies as a standard user.');"
$includeText = [IO.File]::ReadAllText($include)
if (-not $includeText.Contains($adminGuard)) { throw 'Expected admin guard line not found in installer-replace.iss' }
[IO.File]::WriteAllText($fixtureInclude, $includeText.Replace($adminGuard, 'RxRequire(not IsAdminInstallMode, ''Update copies as a standard user.'');'), [Text.UTF8Encoding]::new($false))
@"
#define MyAppExeName "chzzk-dock.exe"
[Setup]
AppId=ChzzkGuard$id
AppName=ChzzkGuard
AppVersion=0
CreateAppDir=no
Uninstallable=no
CreateUninstallRegKey=no
PrivilegesRequired=lowest
DisableStartupPrompt=yes
OutputDir=$root
OutputBaseFilename=guards
Compression=none
[Files]
Source: "$Payload"; DestName: "chzzk-dock.exe"; Flags: dontcopy
#include "$fixtureInclude"
[Code]
// Integration of actual Win32 primitives on test-owned text files only.
procedure TestSwapPrimitives;
var Tmp, A, B, Bak, HashA, HashB: String; IA, IB: TUpdateFile;
    P: TUpdateProcess; H, E1, E2: LongWord;
begin
  Tmp := ExpandConstant('{tmp}\');
  A := Tmp + 'original.txt'; B := Tmp + 'ready.txt'; Bak := Tmp + 'previous.txt';
  RxRequire(SaveStringToFile(A, 'first', False) and SaveStringToFile(B, 'second', False), 'fixture write');
  H := RxLockFile(A, IA); RxClose(H);
  H := RxLockFile(B, IB); RxClose(H);
  HashA := GetSHA256OfFile(A); HashB := GetSHA256OfFile(B);
  RxRequire(RxReplace(A, B, Bak, 0, 0, 0), 'fixture replace');
  RxRequire(RxMatches(A, HashB, IB) and RxMatches(Bak, HashA, IA), 'fixture replaced identity/hash');
  RxRequire(RxRestore(A, Bak, 0, 0, 0, 0), 'fixture restore');
  RxRequire(RxMatches(A, HashA, IA) and (not FileExists(Bak)), 'fixture restored identity/hash');
  E1 := RxCreateEvent(0, True, False, 'Local\ChzzkFixture-$id');
  RxRequire(E1 <> 0, 'fixture create event');
  E2 := RxOpenEvent(2, False, 'Local\ChzzkFixture-$id');
  RxRequire((E2 <> 0) and RxSetEvent(E2) and (RxWait(E1, 1000) = 0), 'fixture event');
  RxClose(E2); RxClose(E1);
  RxRequire(RxStart(ExpandConstant('{sys}\whoami.exe'), '', P), 'fixture CreateProcess');
  RxRequire(RxWait(P.ProcessHandle, 5000) = 0, 'fixture exit');
  RxClose(P.ProcessHandle);
  Log('FIXTURE: SWAP RESTORE EVENTS PROCESS PASS');
end;

procedure TestExitWithoutConsent;
var E: LongWord; P: TUpdateProcess;
begin
  E := RxCreateEvent(0, True, False, 'Local\ChzzkFixtureNoConsent-$id');
  RxRequire(E <> 0, 'fixture empty authorization signal');
  try
    RxRequire(RxStart(ExpandConstant('{sys}\whoami.exe'), '', P), 'fixture parent exit');
    try
      RxRequire(not RxAwaitProceed(E, P.ProcessHandle, 2500), 'exiting did not authorize');
      RxRequire(RxWait(P.ProcessHandle, 2000) = 0, 'fixture parent actually exited');
      RxRequire(not RxAwaitProceed(E, P.ProcessHandle, 0), 'exited parent still cannot authorize');
    RxRequire(not RxAwaitHealthy(P.ProcessHandle, E, 0), 'exited child is not healthy');
      RxRequire(RxSetEvent(E) and RxAwaitProceed(E, P.ProcessHandle, 0), 'explicit consent wins if both signaled');
    RxRequire(not RxAwaitHealthy(P.ProcessHandle, E, 0), 'simultaneous exit takes precedence over health');
    finally
      RxClose(P.ProcessHandle);
    end;
  finally
    RxClose(E);
  end;
  Log('FIXTURE: EARLY EXIT WITHOUT PROCEED REJECTED');
end;

procedure TestAuthorizationTiming;
var Ready, Proceed, Parent: LongWord;
begin
  Parent := RxOpenProcess(`$100000, False, $PID);
  RxRequire(Parent <> 0, 'fixture live parent');
  Ready := RxOpenEvent(2, False, 'Local\ChzzkFixtureReady-$id');
  Proceed := RxOpenEvent(`$100000, False, 'Local\ChzzkFixtureProceed-$id');
  RxRequire((Ready <> 0) and (Proceed <> 0), 'fixture open negotiation');
  try
    RxRequire(not RxAwaitProceed(Proceed, Parent, 100), 'missing consent must time out');
    Log('FIXTURE: MISSING PROCEED TIMED OUT');
    RxRequire(RxSetEvent(Ready), 'fixture ready signal');
    RxRequire(RxAwaitProceed(Proceed, Parent, 8000), 'delayed explicit consent must succeed');
    Log('FIXTURE: DELAYED PROCEED RECEIVED');
    RxRequire(RxStartupHealthMillis = 30000, 'expected 30-second replacement startup budget');
    RxRequire(RxAwaitHealthy(Parent, Proceed, 0), 'healthy live child accepted immediately');
  finally
    RxClose(Proceed); RxClose(Ready); RxClose(Parent);
  end;
end;

<event('InitializeSetup')>
function FixtureGuard: Boolean;
var P: String; Rejected: Boolean;
begin
  Result := RxRequested;
  if not Result then Exit;
  if SameText(ParamStr(ParamCount), '/CHZZKFIXTURETEST=timing') then begin
    TestAuthorizationTiming;
    Result := False;
    Exit;
  end;
  if SameText(ParamStr(ParamCount), '/CHZZKFIXTURETEST=wrong-version') then begin
    Rejected := False;
    try
      P := RxValidatedPayload('$wrongVersion');
    except
      Rejected := GetExceptionMessage = 'Installer payload does not match the requested Dock version.';
    end;
    RxRequire(Rejected, 'fixture expected exact version rejection');
    Log('FIXTURE: WRONG PAYLOAD VERSION REJECTED');
    Result := False;
    Exit;
  end;
  P := RxValidatedPayload('$version');
  RxRequire(SameText(GetSHA256OfFile(P), GetSHA256OfFile('$quoted')), 'fixture extracted payload identity');
  Log('FIXTURE: EARLY EXTRACTION VERIFIED');
  TestSwapPrimitives;
  TestExitWithoutConsent;
  if RxDockVersion('$quoted') = '$version' then Log('FIXTURE: REAL PAYLOAD IDENTIFIED')
    else Log('FIXTURE: UNEXPECTED PAYLOAD BRAND');
end;
"@ | Set-Content -LiteralPath $fixture -Encoding UTF8
try {
  & $Iscc /Qp $fixture
  if ($LASTEXITCODE -ne 0) { throw "Fixture compile failed ($LASTEXITCODE)." }
  $flags = @('/VERYSILENT','/SUPPRESSMSGBOXES','/SP-','/NORESTART','/CURRENTUSER')
  function Test-Case([string]$label, [string[]]$params, [string]$expected) {
    $log = Join-Path $root "$label.log"
    $proc = Start-Process -FilePath $binary -WorkingDirectory $root -WindowStyle Hidden -PassThru -ArgumentList ($flags + "/LOG=`"$log`"" + $params)
    if (-not $proc.WaitForExit(25000)) { throw "$label guard timed out; see $log" }
    $result = Get-Content -LiteralPath $log -Raw
    if ($result -notmatch 'FIXTURE: REAL PAYLOAD IDENTIFIED' -or
        $result -notmatch 'FIXTURE: EARLY EXTRACTION VERIFIED' -or
        $result -notmatch 'FIXTURE: SWAP RESTORE EVENTS PROCESS PASS' -or
        $result -notmatch 'FIXTURE: EARLY EXIT WITHOUT PROCEED REJECTED' -or
        $result -notmatch [regex]::Escape('CHZZK-REPLACE: ' + $expected) -or
        $result -match 'Installation process succeeded|Starting the installation process|CHZZK-REPLACE: HEALTHY') {
      $reason = if ($result -match 'CHZZK-REPLACE: ([^\r\n]+)') { " Reason: $($Matches[1])" } else { '' }
      throw "$label unexpected result ($($proc.ExitCode)).$reason Log: $log"
    }
    if ((Get-FileHash -LiteralPath $sentinel).Hash -ne $original) { throw 'Sentinel changed' }
    Write-Output "PASS $label / exit=$($proc.ExitCode) / target unchanged"
  }
  $common = @("/CHZZKOLDSHA256=$original", "/CHZZKSESSION=$id", "/CHZZKNEWVERSION=$version")
  Test-Case 'malformed-version' @('/CHZZKREPLACE=1',"/CHZZKTARGET=`"$sentinel`"","/CHZZKOLDSHA256=$original","/CHZZKSESSION=$id","/CHZZKNEWVERSION=v$version") 'Invalid requested Dock version.'
  Test-Case 'missing-version' @('/CHZZKREPLACE=1',"/CHZZKTARGET=`"$sentinel`"","/CHZZKOLDSHA256=$original","/CHZZKSESSION=$id") 'Missing or repeated option: CHZZKNEWVERSION'

  $log = Join-Path $root 'wrong-version.log'
  $proc = Start-Process -FilePath $binary -WorkingDirectory $root -WindowStyle Hidden -PassThru -ArgumentList ($flags + "/LOG=`"$log`"" + '/CHZZKFIXTURETEST=wrong-version')
  if (-not $proc.WaitForExit(10000)) { throw 'Version guard timed out' }
  if ((Get-Content -LiteralPath $log -Raw) -notmatch 'FIXTURE: WRONG PAYLOAD VERSION REJECTED') { throw "Wrong-version guard did not reject. Log: $log" }
  Write-Output 'PASS wrong-payload-version / mismatch before signal'

  $ready = [Threading.EventWaitHandle]::new($false,[Threading.EventResetMode]::ManualReset,"Local\ChzzkFixtureReady-$id")
  $proceed = [Threading.EventWaitHandle]::new($false,[Threading.EventResetMode]::ManualReset,"Local\ChzzkFixtureProceed-$id")
  try {
    $log = Join-Path $root 'authorization-timing.log'
    $proc = Start-Process -FilePath $binary -WorkingDirectory $root -WindowStyle Hidden -PassThru -ArgumentList ($flags + "/LOG=`"$log`"" + '/CHZZKFIXTURETEST=timing')
    if (-not $ready.WaitOne(12000)) { throw "Authorization fixture never reached Ready. Log: $log" }
    if ($proc.WaitForExit(350)) { throw 'Authorization fixture exited without consent' }
    [void]$proceed.Set()
    if (-not $proc.WaitForExit(10000)) { throw 'Authorization fixture did not finish' }
    $protocol = Get-Content -LiteralPath $log -Raw
    if ($protocol -notmatch 'FIXTURE: MISSING PROCEED TIMED OUT' -or $protocol -notmatch 'FIXTURE: DELAYED PROCEED RECEIVED') { throw "Authorization logs incomplete: $log" }
    Write-Output 'PASS no-proceed times out / delayed explicit proceed resumes'
  } finally {
    $proceed.Dispose()
    $ready.Dispose()
  }
  Test-Case 'unknown-mode' @('/CHZZKREPLACE=2') 'Unknown update mode.'
  Test-Case 'partial-special' @("/CHZZKTARGET=`"$sentinel`"") 'Missing or repeated option: CHZZKREPLACE'
  Test-Case 'directory-override' (@('/CHZZKREPLACE=1',"/CHZZKTARGET=`"$sentinel`"","/CHZZKOLDPID=$PID", "/DIR=`"$root`"") + $common) 'No installation directory override is allowed.'
  Test-Case 'caller-image-mismatch' (@('/CHZZKREPLACE=1',"/CHZZKTARGET=`"$sentinel`"","/CHZZKOLDPID=$PID") + $common) 'The running Dock and update target differ.'
  Test-Case 'no-original-process' (@('/CHZZKREPLACE=1',"/CHZZKTARGET=`"$sentinel`"","/CHZZKOLDPID=2147483647") + $common) 'The original Dock process is no longer available.'
  $passed = $true
} finally {
  if ($passed) {
    # Delete known direct children only; never traverse arbitrary paths.
    (@('guards.iss','fixture-replace.iss','guards.exe','unrelated.exe') + @('unknown-mode','partial-special','directory-override','caller-image-mismatch','no-original-process','malformed-version','missing-version','wrong-version','authorization-timing').ForEach({ "$_.log" })) |
      ForEach-Object { $f=Join-Path $root $_; if(Test-Path -LiteralPath $f -PathType Leaf){ Remove-Item -LiteralPath $f -Force } }
    [IO.Directory]::Delete($root, $false)
  } else { Write-Warning "Fixture evidence retained in $root" }
}
