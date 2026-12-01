#ifndef JanusVersion
  #error JanusVersion must be passed with /D.
#endif
#ifndef JanusPayload
  #error JanusPayload must be passed with /D.
#endif
#ifndef JanusOutput
  #error JanusOutput must be passed with /D.
#endif

[Setup]
AppId=Janus.SuperCoolPencil
AppName=Janus
AppVersion={#JanusVersion}
AppPublisher=SuperCoolPencil
AppPublisherURL=https://github.com/SuperCoolPencil/Janus
AppUpdatesURL=https://github.com/SuperCoolPencil/Janus/releases
DefaultDirName={autopf}\Janus
DisableProgramGroupPage=yes
UninstallDisplayIcon={app}\Janus.exe
OutputDir={#JanusOutput}
OutputBaseFilename=Janus-Setup-v{#JanusVersion}
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
PrivilegesRequired=admin
CloseApplications=yes
RestartApplications=no
WizardStyle=modern
Compression=lzma2
SolidCompression=yes

[Files]
Source: "{#JanusPayload}\Janus.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#JanusPayload}\janus-cli.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\Janus"; Filename: "{app}\Janus.exe"; WorkingDir: "{app}"

[Run]
Filename: "{app}\Janus.exe"; Description: "Open Janus"; Flags: nowait postinstall skipifsilent
