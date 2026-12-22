// Installer-owned update of an EXE launched outside its installation folder.
// This include runs before normal Setup; every special-mode exit skips Setup.
[Code]
const
  // Keep in step with core.UpdateStartupHealthTimeout.
  RxStartupHealthMillis = 30000;
type
  // Setup is the 32-bit Inno 6 host, including on 64-bit Windows.
  TUpdateStartup = record
    Size, Reserved, Desktop, Title, X, Y, W, H, XChars, YChars,
    Fill, Flags: LongWord;
    ShowWindow, ReservedSize: Word;
    Reserved2, StdIn, StdOut, StdErr: LongWord;
  end;
  TUpdateProcess = record ProcessHandle, ThreadHandle, Pid, Tid: LongWord; end;
  TUpdateFile = record
    Attr, CreatedLo, CreatedHi, AccessLo, AccessHi, WrittenLo, WrittenHi,
    Volume, SizeHi, SizeLo, Links, IndexHi, IndexLo: LongWord;
  end;
  TUpdateHandles = array of LongWord;
  TWaitPair = record First, Second: LongWord; end;

function RxOpenProcess(Access: LongWord; Inherit: Boolean; Pid: LongWord): LongWord;
external 'OpenProcess@kernel32.dll stdcall';
function RxImage(P: LongWord; Flags: LongWord; Buffer: String; var N: LongWord): Boolean;
external 'QueryFullProcessImageNameW@kernel32.dll stdcall';
function RxWait(H, Millis: LongWord): LongWord;
external 'WaitForSingleObject@kernel32.dll stdcall';
function RxWaitForEither(Count: LongWord; var Handles: TWaitPair; WaitAll: Boolean;
  Millis: LongWord): LongWord;
external 'WaitForMultipleObjects@kernel32.dll stdcall';
function RxClose(H: LongWord): Boolean;
external 'CloseHandle@kernel32.dll stdcall';
function RxOpenEvent(Access: LongWord; Inherit: Boolean; Name: String): LongWord;
external 'OpenEventW@kernel32.dll stdcall';
function RxCreateEvent(SD: LongWord; Manual, Initial: Boolean; Name: String): LongWord;
external 'CreateEventW@kernel32.dll stdcall';
function RxSetEvent(H: LongWord): Boolean;
external 'SetEvent@kernel32.dll stdcall';
function RxOpenFile(Name: String; Access, Share, SD, Disposition, Flags, Template: LongWord): LongWord;
external 'CreateFileW@kernel32.dll stdcall';
function RxFileInfo(H: LongWord; var Info: TUpdateFile): Boolean;
external 'GetFileInformationByHandle@kernel32.dll stdcall';
function RxDriveType(Root: String): LongWord;
external 'GetDriveTypeW@kernel32.dll stdcall';
function RxReplace(Target, Stage, Backup: String; Flags, Exclude, Reserved: LongWord): Boolean;
external 'ReplaceFileW@kernel32.dll stdcall';
function RxRestore(Target, Backup: String; BackupName, Flags, Exclude, Reserved: LongWord): Boolean;
external 'ReplaceFileW@kernel32.dll stdcall';
function RxVersionSize(Name: String; var Ignored: LongWord): LongWord;
external 'GetFileVersionInfoSizeW@version.dll stdcall';
function RxVersionData(Name: String; Ignored, Size: LongWord; Buf: String): Boolean;
external 'GetFileVersionInfoW@version.dll stdcall';
function RxVersionValue(Buf, Key: String; var Value, Count: LongWord): Boolean;
external 'VerQueryValueW@version.dll stdcall';
function RxCopyText(Dest: String; Src: LongWord; Count: Integer): LongWord;
external 'lstrcpynW@kernel32.dll stdcall';
function RxCreateProcess(App, Cmd: String; ProcSA, ThreadSA: LongWord;
  Inherit: Boolean; Flags, Env: LongWord; Dir: String;
  var SI: TUpdateStartup; var PI: TUpdateProcess): Boolean;
external 'CreateProcessW@kernel32.dll stdcall';

procedure RxRequire(Ok: Boolean; const Reason: String);
begin
  if not Ok then RaiseException(Reason);
end;

function RxHex(const S: String; N: Integer): Boolean;
var I: Integer;
begin
  Result := False;
  if Length(S) <> N then Exit;
  for I := 1 to N do
    if Pos(S[I], '0123456789abcdef') = 0 then Exit;
  Result := True;
end;

procedure RxReadDigits(const S: String; var I: Integer);
begin
  while I <= Length(S) do begin
    if Pos(S[I], '0123456789') = 0 then Break;
    I := I + 1;
  end;
end;

// Match the updater's normalized X.Y.Z[-alphaN|-betaN|-rcN] protocol.
function RxValidVersion(const S: String): Boolean;
var I, Part, Start: Integer; Stage: String;
begin
  Result := False;
  if (Length(S) < 5) or (Length(S) > 64) then Exit;
  I := 1;
  for Part := 1 to 3 do begin
    Start := I;
    RxReadDigits(S, I);
    if Start = I then Exit;
    if Part < 3 then begin
      if Copy(S, I, 1) <> '.' then Exit;
      I := I + 1;
    end;
  end;
  if I <= Length(S) then begin
    if Copy(S, I, 1) <> '-' then Exit;
    I := I + 1;
    Stage := Copy(S, I, 5);
    if Stage = 'alpha' then I := I + 5
    else if Copy(S, I, 4) = 'beta' then I := I + 4
    else if Copy(S, I, 2) = 'rc' then I := I + 2
    else Exit;
    Start := I;
    RxReadDigits(S, I);
    if Start = I then Exit;
  end;
  Result := I = Length(S) + 1;
end;

function RxAwaitProceed(Proceed, Parent, Millis: LongWord): Boolean;
var Handles: TWaitPair;
begin
  // Go authorizes first and exits second. If both are ready when polled,
  // WaitForMultipleObjects returns the index of Proceed (the first object).
  Handles.First := Proceed;
  Handles.Second := Parent;
  Result := RxWaitForEither(2, Handles, False, Millis) = 0;
end;

function RxAwaitHealthy(Child, Healthy, Millis: LongWord): Boolean;
var Handles: TWaitPair;
begin
  // Child exit takes precedence if both are signaled. Never restart the wait.
  Handles.First := Child;
  Handles.Second := Healthy;
  Result := (RxWaitForEither(2, Handles, False, Millis) = 1) and (RxWait(Child, 0) = $102);
end;

function RxParam(const Key: String): String;
var I, N: Integer; Switch, A: String;
begin
  Switch := '/' + Key + '=';
  Result := '';
  N := 0;
  for I := 1 to ParamCount do begin
    A := ParamStr(I);
    if SameText(Copy(A, 1, Length(Switch)), Switch) then begin
      N := N + 1;
      Result := Copy(A, Length(Switch) + 1, Length(A));
    end;
  end;
  RxRequire((N = 1) and (Result <> ''), 'Missing or repeated option: ' + Key);
end;

function RxRequested: Boolean;
var I: Integer; A: String;
begin
  Result := True;
  for I := 1 to ParamCount do begin
    A := UpperCase(ParamStr(I));
    if (Pos('/CHZZK', A) = 1) or (Pos('-CHZZK', A) = 1) then Exit;
  end;
  Result := False;
end;

function RxPEString(const Buf, Field: String): String;
var Value, Count: LongWord;
begin
  Result := '';
  // Dock version metadata is in the project's Korean UTF-16 table.
  if not RxVersionValue(Buf, '\StringFileInfo\041204B0\' + Field, Value, Count) then Exit;
  if (Count < 2) or (Count > 128) then Exit;
  SetLength(Result, Count);
  RxCopyText(Result, Value, Count);
  SetLength(Result, Count - 1);
end;

function RxDockVersion(const Name: String): String;
var Size, Ignored: LongWord; Buf: String;
begin
  Result := '';
  Size := RxVersionSize(Name, Ignored);
  if (Size = 0) or (Size > 1048576) then Exit;
  SetLength(Buf, (Size div 2) + 1);
  if not RxVersionData(Name, 0, Size, Buf) then Exit;
  if RxPEString(Buf, 'ProductName') <> 'CHZZK OBS Dock' then Exit;
  if not SameText(RxPEString(Buf, 'OriginalFilename'), '{#MyAppExeName}') then Exit;
  Result := RxPEString(Buf, 'ProductVersion');
end;

function RxValidatedPayload(const SelectedVersion: String): String;
begin
  RxRequire(RxValidVersion(SelectedVersion), 'Invalid requested Dock version.');
  ExtractTemporaryFile('{#MyAppExeName}');
  Result := ExpandConstant('{tmp}\{#MyAppExeName}');
  RxRequire(RxDockVersion(Result) = SelectedVersion, 'Installer payload does not match the requested Dock version.');
end;

function RxSameFile(const A, B: TUpdateFile): Boolean;
begin
  Result := (A.Volume = B.Volume) and (A.IndexLo = B.IndexLo) and
    (A.IndexHi = B.IndexHi) and (A.Links = 1) and (B.Links = 1);
end;

function RxLockFile(const Name: String; var Info: TUpdateFile): LongWord;
begin
  // Open the link itself. Do not follow the final path if it is a reparse point.
  Result := RxOpenFile(Name, $80, 1, 0, 3, $00200000, 0);
  if Result = $FFFFFFFF then RaiseException('Cannot lock update target: ' + Name);
  if not RxFileInfo(Result, Info) or ((Info.Attr and $410) <> 0) or
    (Info.Links <> 1) or ((Info.IndexLo = 0) and (Info.IndexHi = 0)) then begin
    RxClose(Result);
    RaiseException('A regular, single-link file is required.');
  end;
end;

procedure RxPinDir(const Dir: String; var Handles: TUpdateHandles);
var N: Integer; H: LongWord; Info: TUpdateFile;
begin
  H := RxOpenFile(Dir, $80, 3, 0, 3, $02200000, 0);
  if H = $FFFFFFFF then RaiseException('Cannot pin update directory: ' + Dir);
  if not RxFileInfo(H, Info) or ((Info.Attr and $410) <> $10) then begin
    RxClose(H);
    RaiseException('Update directories must be local, ordinary folders.');
  end;
  N := GetArrayLength(Handles);
  SetArrayLength(Handles, N + 1);
  Handles[N] := H;
end;

procedure RxPinParents(const Target: String; var Handles: TUpdateHandles);
var I, Last: Integer; Part: String; Drive: LongWord;
begin
  RxRequire((Length(Target) > 3) and (Length(Target) < 245) and
    (Pos(UpperCase(Copy(Target, 1, 1)), 'ABCDEFGHIJKLMNOPQRSTUVWXYZ') > 0) and
    (Copy(Target, 2, 2) = ':\') and (Pos(':', Copy(Target, 3, Length(Target))) = 0)
    and (Pos('/', Target) = 0) and SameText(ExtractFileExt(Target), '.exe') and
    SameText(ExpandFileName(Target), Target), 'Expected a full local EXE path.');
  Drive := RxDriveType(Copy(Target, 1, 3));
  RxRequire((Drive = 2) or (Drive = 3), 'Unsupported target volume.');
  Last := 4;
  for I := 4 to Length(Target) + 1 do
    if (I > Length(Target)) or (Copy(Target, I, 1) = '\') then begin
      Part := Copy(Target, Last, I - Last);
      RxRequire((Part <> '') and (Copy(Part, Length(Part), 1) <> '.') and
        (Copy(Part, Length(Part), 1) <> ' '), 'Ambiguous path component.');
      if I <= Length(Target) then RxPinDir(Copy(Target, 1, I - 1), Handles);
      Last := I + 1;
    end;
end;

function RxStart(const Target, Args: String; var P: TUpdateProcess): Boolean;
var SI: TUpdateStartup; Cmd: String;
begin
  SI.Size := 68;
  Cmd := '"' + Target + '" ' + Args;
  Result := RxCreateProcess(Target, Cmd, 0, 0, False, 0, 0,
    ExtractFileDir(Target), SI, P);
  if Result then RxClose(P.ThreadHandle);
end;

function RxMatches(const Path, Digest: String; const Identity: TUpdateFile): Boolean;
var H: LongWord; Info: TUpdateFile;
begin
  Result := False;
  try
    H := RxLockFile(Path, Info);
    try
      Result := RxSameFile(Identity, Info) and SameText(GetSHA256OfFile(Path), Digest);
    finally
      RxClose(H);
    end;
  except
    Log(GetExceptionMessage);
  end;
end;

procedure RxPerform;
var
  OldPid, I: Integer;
  Target, OldSha, Session, PidText, Dir, Stage, Backup, Payload, NewSha, ImageName, A, SelectedVersion: String;
  Parent, Ready, Proceed, Healthy, TargetLock, N: LongWord;
  Dirs: TUpdateHandles;
  OldID, NewID: TUpdateFile;
  Child: TUpdateProcess;
  CreatedDir, Restarted, Released, Touched: Boolean;
begin
  RxRequire((not IsAdmin) and (not IsAdminInstallMode), 'Update copies as a standard user.');
  RxRequire(RxParam('CHZZKREPLACE') = '1', 'Unknown update mode.');
  Target := RxParam('CHZZKTARGET');
  OldSha := LowerCase(RxParam('CHZZKOLDSHA256'));
  Session := RxParam('CHZZKSESSION');
  SelectedVersion := RxParam('CHZZKNEWVERSION');
  RxRequire(RxValidVersion(SelectedVersion), 'Invalid requested Dock version.');
  PidText := RxParam('CHZZKOLDPID');
  OldPid := StrToIntDef(PidText, 0);
  RxRequire((OldPid > 0) and (IntToStr(OldPid) = PidText) and
    RxHex(OldSha, 64) and RxHex(Session, 32), 'Invalid update identity.');
  for I := 1 to ParamCount do begin
    A := UpperCase(ParamStr(I));
    RxRequire((Pos('/DIR=', A) <> 1) and (A <> '/ALLUSERS'), 'No installation directory override is allowed.');
  end;
  Parent := 0; Ready := 0; Proceed := 0; Healthy := 0; TargetLock := 0;
  Child.ProcessHandle := 0; CreatedDir := False; Restarted := False;
  Released := False; Touched := False;
  try
    RxPinParents(Target, Dirs);
    Parent := RxOpenProcess($101000, False, OldPid);
    RxRequire(Parent <> 0, 'The original Dock process is no longer available.');
    SetLength(ImageName, 32768); N := Length(ImageName);
    RxRequire(RxImage(Parent, 0, ImageName, N), 'Cannot identify the running Dock.');
    SetLength(ImageName, N);
    RxRequire(SameText(ImageName, Target), 'The running Dock and update target differ.');
    TargetLock := RxLockFile(Target, OldID);
    RxRequire((RxDockVersion(Target) <> '') and SameText(GetSHA256OfFile(Target), OldSha), 'Original Dock identity changed.');
    Ready := RxOpenEvent(2, False, 'Local\ChzzkReplaceReady-' + Session);
    RxRequire(Ready <> 0, 'The original Dock did not request this update.');
    Proceed := RxOpenEvent($100000, False, 'Local\ChzzkReplaceProceed-' + Session);
    RxRequire(Proceed <> 0, 'The original Dock did not open an authorization channel.');
    Healthy := RxCreateEvent(0, True, False, 'Local\ChzzkReplaceHealthy-' + Session);
    RxRequire((Healthy <> 0) and (DLLGetLastError <> 183), 'Invalid startup confirmation session.');

    Payload := RxValidatedPayload(SelectedVersion);
    Dir := AddBackslash(ExtractFileDir(Target)) + '.chzzk-update-' + Session;
    // Exclusive directory: never reuse files left by an earlier update.
    CreatedDir := CreateDir(Dir);
    RxRequire(CreatedDir, 'Cannot create private staging folder next to the running EXE.');
    RxPinDir(Dir, Dirs);
    Stage := AddBackslash(Dir) + 'new.bin';
    Backup := AddBackslash(Dir) + 'previous.bin';
    RxRequire(CopyFile(Payload, Stage, True), 'Cannot stage the new Dock.');
    NewSha := GetSHA256OfFile(Payload);
    N := RxLockFile(Stage, NewID);
    try
      RxRequire(SameText(GetSHA256OfFile(Stage), NewSha), 'Staging verification failed.');
    finally
      RxClose(N);
    end;
    RxRequire(RxSetEvent(Ready), 'Could not acknowledge the original process.');
    RxRequire(RxAwaitProceed(Proceed, Parent, 15000), 'Dock did not authorize replacement. Its EXE has not been replaced.');
    RxRequire(RxWait(Parent, 30000) = 0, 'Dock did not close. Its EXE has not been replaced.');
    Released := True;
    RxClose(TargetLock); TargetLock := 0;
    RxRequire(RxMatches(Target, OldSha, OldID) and RxMatches(Stage, NewSha, NewID), 'A file changed before replacement.');
    Touched := True;
    RxRequire(RxReplace(Target, Stage, Backup, 0, 0, 0), 'Windows could not perform the replacement.');
    RxRequire(RxMatches(Backup, OldSha, OldID) and RxMatches(Target, NewSha, NewID), 'Replacement identity mismatch.');
    RxRequire(RxStart(Target, '--chzzk-update-confirm=' + Session + ' --chzzk-update-version=' + SelectedVersion,
      Child), 'New Dock could not start.');
    // A new process is not a health signal: only a usable Dock confirms startup.
    RxRequire(RxAwaitHealthy(Child.ProcessHandle, Healthy, RxStartupHealthMillis),
      'New Dock did not confirm startup.');
    Restarted := True;
    RxRequire(DeleteFile(Backup), 'Update succeeded; could not remove the old backup in ' + Dir);
    Log('CHZZK-REPLACE: HEALTHY');
  finally
    if TargetLock <> 0 then RxClose(TargetLock);
    if Released and (not Restarted) then begin
      if Touched and FileExists(Backup) and RxMatches(Backup, OldSha, OldID) then begin
        // Never kill a live process or overwrite an independently changed file.
        if (Child.ProcessHandle = 0) or (RxWait(Child.ProcessHandle, 0) = 0) then begin
          if not FileExists(Target) then RenameFile(Backup, Target)
          else if RxMatches(Target, NewSha, NewID) then RxRestore(Target, Backup, 0, 0, 0, 0);
        end;
      end;
      if RxMatches(Target, OldSha, OldID) then begin
        Log('CHZZK-REPLACE: ORIGINAL PRESERVED / RESTORED');
        if Exec(Target, '', ExtractFileDir(Target), SW_SHOWNORMAL, ewNoWait, I) then Log('Original Dock relaunched.');
      end else if FileExists(Backup) then begin
        Log('CHZZK-REPLACE: RECOVERY REQUIRED, previous Dock retained: ' + Backup);
        // The old UI has closed. Show a recovery path even for a silent update;
        // never replace a still-running child or a subsequently changed target.
        MsgBox('새 버전의 시작을 확인하지 못해 이전 실행 파일을 보관했어요.' + #13#10 +
          Backup + #13#10#13#10 + '복구할 때는 치지직 독을 종료한 뒤, 이 백업을 아래 파일 이름으로 복사하세요.' + #13#10 + Target,
          mbError, MB_OK);
      end;
    end;
    if CreatedDir and (Stage <> '') and FileExists(Stage) and
       (NewSha <> '') and RxMatches(Stage, NewSha, NewID) then DeleteFile(Stage);
    if Child.ProcessHandle <> 0 then RxClose(Child.ProcessHandle);
    if Healthy <> 0 then RxClose(Healthy);
    if Proceed <> 0 then RxClose(Proceed);
    if Ready <> 0 then RxClose(Ready);
    if Parent <> 0 then RxClose(Parent);
    for I := GetArrayLength(Dirs) - 1 downto 0 do RxClose(Dirs[I]);
    if CreatedDir then RemoveDir(Dir); // never recursive; an unconfirmed backup survives
  end;
end;

function InitializeSetup: Boolean;
begin
  Result := not RxRequested;
  if Result then Exit;
  // False is intentional even after success: no ordinary installation, registry,
  // shortcut, uninstall or [Run] operations may execute. Outcome comes from IPC.
  try
    RxPerform;
  except
    Log('CHZZK-REPLACE: ' + GetExceptionMessage);
    SuppressibleMsgBox(GetExceptionMessage, mbError, MB_OK, IDOK);
  end;
end;
