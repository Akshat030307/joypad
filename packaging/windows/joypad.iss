; The Windows installer, built with Inno Setup 6 by .github/workflows/release.yml:
;
;   iscc /DAppVersion=0.1.0 /DArch=amd64 /DExe=C:\path\to\joypad.exe packaging\windows\joypad.iss
;
; It installs for the current user only, so it needs no administrator rights.

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef Arch
  #define Arch "amd64"
#endif
#ifndef Exe
  #define Exe "..\..\dist\joypad.exe"
#endif

[Setup]
AppId={{8F6A2C1E-4B7D-4E9A-9C3B-2D5E7F1A6B90}
AppName=Joypad
AppVersion={#AppVersion}
AppVerName=Joypad {#AppVersion}
AppPublisher=Akshat Chowdhary
AppPublisherURL=https://github.com/Akshat030307/joypad
AppSupportURL=https://github.com/Akshat030307/joypad/issues
DefaultDirName={autopf}\Joypad
PrivilegesRequired=lowest
DisableProgramGroupPage=yes
LicenseFile=..\..\LICENSE
OutputDir=..\..\dist
OutputBaseFilename=joypad_{#AppVersion}_windows_{#Arch}_setup
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
ChangesEnvironment=yes
UninstallDisplayIcon={app}\joypad.exe
UninstallDisplayName=Joypad
#if Arch == "arm64"
ArchitecturesAllowed=arm64
ArchitecturesInstallIn64BitMode=arm64
#else
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
#endif

[Tasks]
Name: "addtopath"; Description: "Add joypad to PATH, to start it from any terminal"

[Files]
Source: "{#Exe}"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\LICENSE"; DestDir: "{app}"; DestName: "LICENSE.txt"; Flags: ignoreversion
Source: "..\..\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\Joypad"; Filename: "{app}\joypad.exe"; WorkingDir: "{%USERPROFILE}"; Comment: "Run local language models"

[Registry]
Root: HKCU; Subkey: "Environment"; ValueType: expandsz; ValueName: "Path"; ValueData: "{olddata};{app}"; Tasks: addtopath; Check: NeedsAddPath(ExpandConstant('{app}'))

[Run]
Filename: "{app}\joypad.exe"; WorkingDir: "{%USERPROFILE}"; Description: "Open Joypad now (it downloads the llama.cpp engine first)"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; What the app downloaded for itself. Your models, chats and settings are kept.
Type: filesandordirs; Name: "{localappdata}\joypad\engine"
Type: filesandordirs; Name: "{localappdata}\joypad\venv"
Type: filesandordirs; Name: "{localappdata}\joypad\train"
Type: filesandordirs; Name: "{localappdata}\joypad\bin"
Type: filesandordirs; Name: "{localappdata}\joypad\cache"

[Code]
function NeedsAddPath(Dir: string): Boolean;
var
  Path: string;
begin
  if not RegQueryStringValue(HKEY_CURRENT_USER, 'Environment', 'Path', Path) then
  begin
    Result := True;
    exit;
  end;
  Result := Pos(';' + Uppercase(Dir) + ';', ';' + Uppercase(Path) + ';') = 0;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Path, Dir: string;
  P: Integer;
begin
  if CurUninstallStep <> usPostUninstall then
    exit;
  if not RegQueryStringValue(HKEY_CURRENT_USER, 'Environment', 'Path', Path) then
    exit;
  Dir := ExpandConstant('{app}');
  P := Pos(';' + Uppercase(Dir), Uppercase(Path));
  if P > 0 then
  begin
    Delete(Path, P, Length(Dir) + 1);
    RegWriteExpandStringValue(HKEY_CURRENT_USER, 'Environment', 'Path', Path);
  end;
end;
