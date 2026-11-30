#ifndef MyAppVersion
  #define MyAppVersion "2.0.6"
#endif
#ifndef MyAppTag
  #define MyAppTag "v2.0.6"
#endif
#ifndef DistDir
  #define DistDir "..\dist\Qin书"
#endif

[Setup]
AppId={{8E9E4C5A-6B3F-4D2E-9F1A-2B7C8D4E5F6A}
AppName=Qin书输入法
AppVersion={#MyAppVersion}
AppPublisher=QinShu
AppPublisherURL=https://github.com/qwwei1018/qinshu
DefaultDirName={autopf}\QinShu
DefaultGroupName=Qin书输入法
DisableProgramGroupPage=yes
ArchitecturesAllowed=x64
ArchitecturesInstallIn64BitMode=x64
PrivilegesRequired=admin
OutputDir=..\dist
OutputBaseFilename=QinShu-Setup-{#MyAppTag}
SetupIconFile=..\assets\qinshu.ico
UninstallDisplayIcon={app}\Qin书.exe
UninstallDisplayName=Qin书输入法 {#MyAppVersion}
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
CloseApplications=no

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Files]
Source: "{#DistDir}\Qin书.exe"; DestDir: "{app}"; Flags: ignoreversion restartreplace
Source: "{#DistDir}\QinShuTSF_x64.dll"; DestDir: "{app}"; Flags: ignoreversion restartreplace
Source: "{#DistDir}\QinShuTSF_x86.dll"; DestDir: "{app}"; Flags: ignoreversion restartreplace skipifsourcedoesntexist
Source: "{#DistDir}\assets\*"; DestDir: "{app}\assets"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "{#DistDir}\data\wubi86.txt"; DestDir: "{app}\data"; Flags: ignoreversion
Source: "{#DistDir}\data\pinyin.txt"; DestDir: "{app}\data"; Flags: ignoreversion
Source: "{#DistDir}\data\english.txt"; DestDir: "{app}\data"; Flags: ignoreversion
Source: "{#DistDir}\data\emoji_pinyin.txt"; DestDir: "{app}\data"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#DistDir}\data\phrases.txt"; DestDir: "{app}\data"; Flags: ignoreversion
Source: "{#DistDir}\README.md"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist

[Icons]
Name: "{userstartup}\Qin书输入法"; Filename: "{app}\Qin书.exe"; Parameters: "--tsf"; WorkingDir: "{app}"; IconFilename: "{app}\assets\qinshu.ico"
Name: "{group}\Qin书输入法"; Filename: "{app}\Qin书.exe"; Parameters: "--tsf"; WorkingDir: "{app}"; IconFilename: "{app}\assets\qinshu.ico"
Name: "{group}\卸载 Qin书输入法"; Filename: "{uninstallexe}"

[Run]
Filename: "{sys}\regsvr32.exe"; Parameters: "/s ""{app}\QinShuTSF_x64.dll"""; Flags: runhidden waituntilterminated
Filename: "{syswow64}\regsvr32.exe"; Parameters: "/s ""{app}\QinShuTSF_x86.dll"""; Flags: runhidden waituntilterminated; Check: FileExists(ExpandConstant('{app}\QinShuTSF_x86.dll'))
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""QinShu-IME-LanSync-TCP"""; Flags: runhidden waituntilterminated
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""QinShu-IME-LanSync-UDP"""; Flags: runhidden waituntilterminated
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""QinShu-IME-LanSync-TCP"" dir=in action=allow protocol=TCP localport=47891 profile=private program=""{app}\Qin书.exe"""; Flags: runhidden waituntilterminated
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""QinShu-IME-LanSync-UDP"" dir=in action=allow protocol=UDP localport=47890 profile=private program=""{app}\Qin书.exe"""; Flags: runhidden waituntilterminated
Filename: "{app}\Qin书.exe"; Parameters: "--tsf"; WorkingDir: "{app}"; Flags: nowait runasoriginaluser

[UninstallRun]
Filename: "{sys}\taskkill.exe"; Parameters: "/f /im ""Qin书.exe"""; RunOnceId: "KillQinShu"; Flags: runhidden waituntilterminated
Filename: "{sys}\regsvr32.exe"; Parameters: "/u /s ""{app}\QinShuTSF_x64.dll"""; RunOnceId: "UnregTSF64"; Flags: runhidden waituntilterminated
Filename: "{syswow64}\regsvr32.exe"; Parameters: "/u /s ""{app}\QinShuTSF_x86.dll"""; RunOnceId: "UnregTSF86"; Flags: runhidden waituntilterminated; Check: FileExists(ExpandConstant('{app}\QinShuTSF_x86.dll'))
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""QinShu-IME-LanSync-TCP"""; RunOnceId: "DelFwTCP"; Flags: runhidden waituntilterminated
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""QinShu-IME-LanSync-UDP"""; RunOnceId: "DelFwUDP"; Flags: runhidden waituntilterminated

[Code]
procedure UnlockFileIfLocked(const FilePath: string);
var
  BackupPath: string;
begin
  if not FileExists(FilePath) then
    Exit;
  if DeleteFile(FilePath) then
    Exit;
  BackupPath := FilePath + '.old.' + GetDateTimeString('yyyymmddhhnnss', '', '');
  RenameFile(FilePath, BackupPath);
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  ResultCode: Integer;
begin
  if CurStep = ssInstall then
  begin
    Exec(ExpandConstant('{sys}\taskkill.exe'), '/f /im "Qin书.exe"', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
    Sleep(600);
    Exec(ExpandConstant('{sys}\taskkill.exe'), '/f /im "Qin书.exe"', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
    Sleep(300);

    UnlockFileIfLocked(ExpandConstant('{app}\Qin书.exe'));
    UnlockFileIfLocked(ExpandConstant('{app}\QinShuTSF_x64.dll'));
    UnlockFileIfLocked(ExpandConstant('{app}\QinShuTSF_x86.dll'));
    DeleteFile(ExpandConstant('{app}\Qin书.exe.old.*'));
  end;
end;

