Unicode True

!ifndef APP_VERSION
  !define APP_VERSION "0.2.0"
!endif
!ifndef APP_VI_VERSION
  !define APP_VI_VERSION "0.2.0.0"
!endif
!ifndef APP_ARCH
  !define APP_ARCH "amd64"
!endif
!ifndef EXE_PATH
  !error "EXE_PATH must be defined"
!endif
!ifndef OUT_FILE
  !error "OUT_FILE must be defined"
!endif
!ifndef REPO_ROOT
  !error "REPO_ROOT must be defined"
!endif

!if "${APP_ARCH}" == "arm64"
  !define APP_ARCH_LABEL "ARM64"
!else
  !define APP_ARCH_LABEL "x64"
!endif

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"

Name "MAIClock ${APP_VERSION} (${APP_ARCH_LABEL})"
OutFile "${OUT_FILE}"
InstallDir "$LOCALAPPDATA\Programs\MAIClock"
InstallDirRegKey HKCU "Software\MAIClock" "InstallDir"
RequestExecutionLevel user
SetCompressor /SOLID lzma

VIProductVersion "${APP_VI_VERSION}"
VIAddVersionKey "ProductName" "MAIClock"
VIAddVersionKey "FileDescription" "MAIClock ${APP_VERSION} (${APP_ARCH_LABEL}) Installer"
VIAddVersionKey "FileVersion" "${APP_VERSION}"
VIAddVersionKey "ProductVersion" "${APP_VERSION}"
VIAddVersionKey "CompanyName" "Model AI"
VIAddVersionKey "LegalCopyright" "© Model AI. All Rights Reserved."

!define MUI_ABORTWARNING
!define MUI_ICON "${REPO_ROOT}\packaging\windows\maiclock.ico"
!define MUI_UNICON "${REPO_ROOT}\packaging\windows\maiclock.ico"
!define MUI_FINISHPAGE_RUN "$INSTDIR\maiclock.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Launch MAIClock"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

Function .onInit
  System::Call 'kernel32::IsWow64Process2(p -1, *i .r1, *i .r2) i .r0'
  ${If} $0 == 1
    IntOp $2 $2 & 0xFFFF
    !if "${APP_ARCH}" == "arm64"
      ${If} $2 != 43620
        IfSilent +2
          MessageBox MB_ICONSTOP|MB_OK "This MAIClock installer is built for Windows ARM64 (aarch64) only.$\r$\n$\r$\nPlease use the Windows x64 (amd64) installer instead."
        Abort
      ${EndIf}
    !else
      ${If} $2 == 43620
        IfSilent +3
          MessageBox MB_ICONINFORMATION|MB_YESNO "You are running the Windows x64 (amd64) installer on a Windows ARM64 system.$\r$\n$\r$\nA native Windows ARM64 installer is available. Continue installing the x64 version anyway?" IDYES +2
          Abort
      ${EndIf}
    !endif
  ${EndIf}
FunctionEnd

Section "MAIClock (required)" SecCore
  SectionIn RO
  SetOutPath "$INSTDIR"

  ; Stop any previously installed daemon cleanly before overwriting maiclock.exe.
  IfFileExists "$INSTDIR\maiclock.exe" 0 +3
    ExecWait '"$INSTDIR\maiclock.exe" --quit'
    Sleep 400

  File "/oname=maiclock.exe" "${EXE_PATH}"
  File "/oname=README.md" "${REPO_ROOT}\README.md"
  File "/oname=WINDOWS_README.md" "${REPO_ROOT}\packaging\windows\README.md"

  WriteUninstaller "$INSTDIR\Uninstall.exe"

  CreateDirectory "$SMPROGRAMS\MAIClock"
  CreateShortcut "$SMPROGRAMS\MAIClock\MAIClock.lnk" "$INSTDIR\maiclock.exe" "" "$INSTDIR\maiclock.exe" 0
  CreateShortcut "$SMPROGRAMS\MAIClock\Uninstall MAIClock.lnk" "$INSTDIR\Uninstall.exe" "" "$INSTDIR\Uninstall.exe" 0

  WriteRegStr HKCU "Software\MAIClock" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\MAIClock" "Arch" "${APP_ARCH}"
  WriteRegStr HKCU "Software\MAIClock" "Version" "${APP_VERSION}"

  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0

  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MAIClock" "DisplayName" "MAIClock (${APP_ARCH_LABEL})"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MAIClock" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MAIClock" "DisplayIcon" "$INSTDIR\maiclock.exe,0"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MAIClock" "Publisher" "MAIClock"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MAIClock" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MAIClock" "InstallLocation" "$INSTDIR"
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MAIClock" "NoModify" 1
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MAIClock" "NoRepair" 1
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MAIClock" "EstimatedSize" $0
SectionEnd

Section "Desktop Shortcut" SecDesktop
  CreateShortcut "$DESKTOP\MAIClock.lnk" "$INSTDIR\maiclock.exe" "" "$INSTDIR\maiclock.exe" 0
SectionEnd

Section /o "Start MAIClock on login" SecAutostart
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "MAIClock" '"$INSTDIR\maiclock.exe" --daemon'
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecCore} "Install MAIClock executable, Start Menu shortcuts, and uninstaller."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} "Create a MAIClock shortcut on your Desktop."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecAutostart} "Launch MAIClock silently in the system tray when signing in to Windows."
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Section "Uninstall"
  IfFileExists "$INSTDIR\maiclock.exe" 0 +3
    ExecWait '"$INSTDIR\maiclock.exe" --quit'
    Sleep 400

  Delete "$INSTDIR\maiclock.exe"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\WINDOWS_README.md"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"

  Delete "$DESKTOP\MAIClock.lnk"
  Delete "$SMPROGRAMS\MAIClock\MAIClock.lnk"
  Delete "$SMPROGRAMS\MAIClock\Uninstall MAIClock.lnk"
  RMDir "$SMPROGRAMS\MAIClock"

  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "MAIClock"
  DeleteRegKey HKCU "Software\Classes\AppUserModelId\MAIClock"
  DeleteRegKey HKCU "Software\MAIClock"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MAIClock"
SectionEnd
