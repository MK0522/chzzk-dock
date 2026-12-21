; ==============================================================================
;  CHZZK OBS Dock - Inno Setup Installer Script
; ==============================================================================

#define MyAppName "CHZZK OBS Dock"
#define MyAppVersion "0.8.3-beta2"
#define MyAppPublisher "CHZZK OBS Dock"
#define MyAppURL "https://github.com/MK0522/chzzk-dock"
#define MyAppExeName "chzzk-dock.exe"
#if GetStringFileInfo(MyAppExeName, "FileDescription") != "CHZZK OBS Dock Server"
  #error Expected the installed edition of chzzk-dock.exe
#endif

[Setup]
; 고유 AppId
AppId={{C8B3E4D1-0A8F-4D3B-9A2E-4F8A3B1C5D7E}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppVerName={#MyAppName} v{#MyAppVersion}
AppPublisher={#MyAppPublisher}
AppPublisherURL={#MyAppURL}
AppSupportURL={#MyAppURL}
AppUpdatesURL={#MyAppURL}

; 관리자 권한 없이 사용자 로컬 폴더에 설치 (최신 윈도우 앱 표준, 모든 사용자용 선택 팝업 생략)
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=commandline
DefaultDirName={autopf}\{#MyAppName}
DefaultGroupName={#MyAppName}
DisableProgramGroupPage=yes

; 설치 결과 파일명
OutputDir=.
OutputBaseFilename=chzzk-dock-setup
SetupIconFile=icon.ico
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern

; 설치 대상 파일을 사용하는 앱만 Windows 다시 시작 관리자로 종료하고, 재실행은 [Run]에서 처리한다.
CloseApplications=yes
CloseApplicationsFilter={#MyAppExeName}
RestartApplications=no

[Languages]
Name: "korean"; MessagesFile: "compiler:Languages\Korean.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"
Name: "startmenuicon"; Description: "시작 메뉴에 바로 가기 만들기(&M)"; GroupDescription: "{cm:AdditionalIcons}"

[InstallDelete]
; 구버전 설치기가 배포한 파일과 바로가기만 지운다.
Type: files; Name: "{app}\chzzk-obs-dock.html"
Type: files; Name: "{autoprograms}\chzzk-dock.lnk"
Type: files; Name: "{commonprograms}\{#MyAppName}.lnk"
Type: files; Name: "{commonprograms}\chzzk-dock.lnk"
Type: files; Name: "{commonprograms}\{#MyAppName}\{#MyAppName}.lnk"
Type: files; Name: "{commonprograms}\{#MyAppName}\{cm:UninstallProgram,{#MyAppName}}.lnk"
Type: dirifempty; Name: "{commonprograms}\{#MyAppName}"

[Files]
Source: "chzzk-dock.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "icon.ico"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Tasks: startmenuicon
Name: "{group}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Tasks: startmenuicon
Name: "{group}\{cm:UninstallProgram,{#MyAppName}}"; Filename: "{uninstallexe}"; Tasks: startmenuicon
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Tasks: desktopicon

[Run]
Filename: "{app}\{#MyAppExeName}"; Description: "{cm:LaunchProgram,{#StringChange(MyAppName, '&', '&&')}}"; Flags: nowait postinstall; Check: not CheckForMutexes('Local\ChzzkDock')

#include "scripts\installer-replace.iss"
