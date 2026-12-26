; The Windows setup, taking the place of the one Tauri's bundler made: the same
; folder, registry keys, shortcuts and command line, so that it updates that
; installation and that one can be put back over this. What it answers to:
;
;   /P           only a progress bar        /S   nothing at all
;   /UPDATE      over the installed copy: shortcuts are left as they are
;   /R           start the app at the end, with what follows /ARGS
;   /NS          no shortcuts               /D=  another folder (last)
;
; ci/release passes the -D values.
Unicode true
ManifestDPIAware true
ManifestDPIAwareness PerMonitorV2
SetCompressor /SOLID lzma

!include MUI2.nsh
!include FileFunc.nsh
!include LogicLib.nsh
!include x64.nsh
!include "Win\COM.nsh"
!include "Win\Propkey.nsh"
!include "Win\RestartManager.nsh"

!define PRODUCT "aghub"
!define UNINSTKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT}"
!define PLACEKEY "Software\${PUBLISHER}\${PRODUCT}"

Name "${PRODUCT}"
BrandingText " "
OutFile "${OUT}"
InstallDir ""
RequestExecutionLevel user

VIProductVersion "${FILEVERSION}"
VIAddVersionKey "ProductName" "${PRODUCT}"
VIAddVersionKey "FileDescription" "${PRODUCT}"
VIAddVersionKey "LegalCopyright" ""
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"

Var Passive
Var Updating
Var NoShortcuts
Var FromMSI
Var DeleteData
Var DeleteDataBox

!define MUI_ICON "${ICON}"
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassive
!insertmacro MUI_PAGE_WELCOME
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassive
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_NOAUTOCLOSE
!define MUI_FINISHPAGE_SHOWREADME
!define MUI_FINISHPAGE_SHOWREADME_TEXT "Create desktop shortcut"
!define MUI_FINISHPAGE_SHOWREADME_FUNCTION DesktopShortcut
!define MUI_FINISHPAGE_RUN "$INSTDIR\${PRODUCT}.exe"
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassive
!insertmacro MUI_PAGE_FINISH

!define MUI_PAGE_CUSTOMFUNCTION_PRE un.SkipIfPassive
!define MUI_PAGE_CUSTOMFUNCTION_SHOW un.ConfirmShow
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE un.ConfirmLeave
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

; ReadFlag sets the variable to 1 when the command line has the switch.
!macro ReadFlag flag variable
  ClearErrors
  ${GetOptions} $CMDLINE "${flag}" $0
  ${IfNot} ${Errors}
    StrCpy ${variable} 1
  ${EndIf}
!macroend

; CloseApp ends a running app that uses the file. An app that is updating itself
; is on its way out and finishes the write it is in; ten seconds are for that.
!macro CloseApp file
  !define ID ${__LINE__}
  ${If} ${FileExists} "${file}"
    ${If} $Updating = 1
      StrCpy $R9 0
      wait_${ID}:
        ClearErrors
        FileOpen $0 "${file}" a
        ${If} ${Errors}
          Sleep 250
          IntOp $R9 $R9 + 1
          IntCmp $R9 40 0 wait_${ID} 0
        ${Else}
          FileClose $0
        ${EndIf}
    ${EndIf}
    !insertmacro RestartManager_StartSession $R0
    ${If} $R0 != ""
      !insertmacro RestartManager_RegisterFile $R0 "${file}"
      System::Call 'RSTRTMGR::RmGetList(p R0, *i .r1, *i .r2, p 0, *i .r3) i .r0'
      ${If} $0 = 234 ; ERROR_MORE_DATA: somebody uses it
        ${If} $Passive <> 1
          MessageBox MB_OKCANCEL "${PRODUCT} is running! Click OK to kill it" /SD IDOK IDOK close_${ID}
          !insertmacro RestartManager_EndSession $R0
          Abort "${PRODUCT} is running! Please close it first then try again."
        ${EndIf}
        close_${ID}:
        System::Call 'RSTRTMGR::RmShutdown(p R0, i ${RmForceShutdown}, p 0) i .r0'
        ${If} $0 <> 0
          !insertmacro RestartManager_EndSession $R0
          Abort "Failed to kill ${PRODUCT}. Please close it first then try again"
        ${EndIf}
      ${EndIf}
      !insertmacro RestartManager_EndSession $R0
    ${EndIf}
  ${EndIf}
  !undef ID
!macroend

; The Tauri setup gives its shortcuts this ID, which pins and notifications keep.
!macro Shortcut file
  CreateShortcut "${file}" "$INSTDIR\${PRODUCT}.exe"
  !insertmacro ComHlpr_CreateInProcInstance ${CLSID_ShellLink} ${IID_IShellLink} r0 ""
  ${If} $0 P<> 0
    ${IUnknown::QueryInterface} $0 '("${IID_IPersistFile}",.r1)'
    ${If} $1 P<> 0
      ${IPersistFile::Load} $1 '("${file}", ${STGM_READWRITE})'
      ${IUnknown::QueryInterface} $0 '("${IID_IPropertyStore}",.r2)'
      ${If} $2 P<> 0
        System::Call 'Oleaut32::SysAllocString(w "${IDENTIFIER}") i.r3'
        System::Call '*${SYSSTRUCT_PROPERTYKEY}(${PKEY_AppUserModel_ID})p.r4'
        System::Call '*${SYSSTRUCT_PROPVARIANT}(${VT_BSTR},,&i4 $3)p.r5'
        ${IPropertyStore::SetValue} $2 '($4,$5)'
        System::Call 'Oleaut32::SysFreeString($3)'
        System::Free $4
        System::Free $5
        ${IPropertyStore::Commit} $2 ""
        ${IUnknown::Release} $2 ""
        ${IPersistFile::Save} $1 '("${file}",1)'
      ${EndIf}
      ${IUnknown::Release} $1 ""
    ${EndIf}
    ${IUnknown::Release} $0 ""
  ${EndIf}
!macroend

; DeleteShortcut removes the shortcut, and its pin, unless it leads elsewhere.
!macro DeleteShortcut file
  StrCpy $3 0
  !insertmacro ComHlpr_CreateInProcInstance ${CLSID_ShellLink} ${IID_IShellLink} r0 ""
  ${If} $0 P<> 0
    ${IUnknown::QueryInterface} $0 '("${IID_IPersistFile}", .r1)'
    ${If} $1 P<> 0
      ${IPersistFile::Load} $1 '("${file}", ${STGM_READ})'
      System::Alloc 520
      Pop $2
      ${IShellLink::GetPath} $0 '(.r2, 260, 0, 4)'
      ${If} $2 == "$INSTDIR\${PRODUCT}.exe"
        StrCpy $3 1
      ${EndIf}
      System::Free $2
      ${IUnknown::Release} $1 ""
    ${EndIf}
    ${IUnknown::Release} $0 ""
  ${EndIf}
  ${If} $3 = 1
    !insertmacro ComHlpr_CreateInProcInstance ${CLSID_StartMenuPin} ${IID_IStartMenuPinnedList} r0 ""
    ${If} $0 P<> 0
      System::Call 'SHELL32::SHCreateItemFromParsingName(ws, p0, g "${IID_IShellItem}", *p0r1)' "${file}"
      ${If} $1 P<> 0
        ${IStartMenuPinnedList::RemoveFromList} $0 '(r1)'
        ${IUnknown::Release} $1 ""
      ${EndIf}
      ${IUnknown::Release} $0 ""
    ${EndIf}
    Delete "${file}"
  ${EndIf}
!macroend

Function SkipIfPassive
  ${If} $Passive = 1
    Abort
  ${EndIf}
FunctionEnd

Function un.SkipIfPassive
  ${If} $Passive = 1
    Abort
  ${EndIf}
FunctionEnd

Function .onInit
  !insertmacro ReadFlag "/P" $Passive
  !insertmacro ReadFlag "/NS" $NoShortcuts
  !insertmacro ReadFlag "/UPDATE" $Updating
  SetShellVarContext current
  SetRegView 64
  ${If} $INSTDIR == ""
    ReadRegStr $INSTDIR HKCU "${PLACEKEY}" ""
  ${EndIf}
  ${If} $INSTDIR == ""
    StrCpy $INSTDIR "$LOCALAPPDATA\${PRODUCT}"
  ${EndIf}
FunctionEnd

; The MSI of the Tauri releases installs for all users, into Program Files. It
; has to go, or there would be two of the app.
Function RemoveMSI
  StrCpy $1 0
  next:
    EnumRegKey $2 HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall" $1
    StrCmp $2 "" done
    IntOp $1 $1 + 1
    ReadRegStr $3 HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\$2" "DisplayName"
    ReadRegStr $4 HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\$2" "Publisher"
    ReadRegDWORD $5 HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\$2" "WindowsInstaller"
    StrCmp "$3|$4|$5" "${PRODUCT}|${PUBLISHER}|1" 0 next
    DetailPrint "Removing the previous version"
    ; It asks for the administrator's consent, as every update of the MSI did.
    ExecWait '"$SYSDIR\msiexec.exe" /x $2 /passive /norestart' $0
    ${If} $0 <> 0
    ${AndIf} $0 <> 3010 ; done, a restart removes the rest
      Abort "Unable to uninstall the previous version (error $0)."
    ${EndIf}
    StrCpy $FromMSI 1
  done:
FunctionEnd

Function StartMenuShortcut
  !insertmacro Shortcut "$SMPROGRAMS\${PRODUCT}.lnk"
FunctionEnd

Function DesktopShortcut
  !insertmacro Shortcut "$DESKTOP\${PRODUCT}.lnk"
FunctionEnd

Section Install
  SetOutPath $INSTDIR
  !insertmacro CloseApp "$INSTDIR\${PRODUCT}.exe"
  Call RemoveMSI

  ; A process that just ended, or a virus scanner, can hold the exe a little
  ; longer. The second File asks the user what to do.
  SetOverwrite try
  StrCpy $R9 0
  copy:
    ClearErrors
    File "/oname=${PRODUCT}.exe" "${EXE}"
    IfErrors 0 copied
    Sleep 250
    IntOp $R9 $R9 + 1
    IntCmp $R9 60 0 copy
  SetOverwrite on
  File "/oname=${PRODUCT}.exe" "${EXE}"
  copied:
  SetOverwrite on
  ; The server of the Tauri build, which is inside the app now.
  Delete "$INSTDIR\binaries\aghub-api.exe"
  RMDir "$INSTDIR\binaries"

  WriteRegStr HKCU "Software\Classes\${PRODUCT}" "URL Protocol" ""
  WriteRegStr HKCU "Software\Classes\${PRODUCT}" "" "URL:${IDENTIFIER} protocol"
  WriteRegStr HKCU "Software\Classes\${PRODUCT}\DefaultIcon" "" '"$INSTDIR\${PRODUCT}.exe",0'
  WriteRegStr HKCU "Software\Classes\${PRODUCT}\shell\open\command" "" '"$INSTDIR\${PRODUCT}.exe" "%1"'

  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteRegStr HKCU "${PLACEKEY}" "" $INSTDIR
  WriteRegStr HKCU "${UNINSTKEY}" "MainBinaryName" "${PRODUCT}.exe"
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayName" "${PRODUCT}"
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayIcon" '"$INSTDIR\${PRODUCT}.exe"'
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTKEY}" "Publisher" "${PUBLISHER}"
  WriteRegStr HKCU "${UNINSTKEY}" "InstallLocation" '"$INSTDIR"'
  WriteRegStr HKCU "${UNINSTKEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K /G=0" $0 $1 $2
  WriteRegDWORD HKCU "${UNINSTKEY}" "EstimatedSize" $0

  ; An update keeps the user's choice, but the MSI took its shortcuts with it.
  ${If} $FromMSI = 1
    StrCpy $Updating 0
  ${EndIf}
  ${If} $Updating <> 1
  ${AndIf} $NoShortcuts <> 1
    Call StartMenuShortcut
    ${If} $Passive = 1
    ${OrIf} ${Silent}
      Call DesktopShortcut
    ${EndIf}
  ${EndIf}
  ${If} $Passive = 1
    SetAutoClose true
  ${EndIf}
SectionEnd

Function .onInstSuccess
  ${If} $Passive = 1
  ${OrIf} ${Silent}
    ClearErrors
    ${GetOptions} $CMDLINE "/R" $0
    ${IfNot} ${Errors}
      ${GetOptions} $CMDLINE "/ARGS" $0
      Exec '"$INSTDIR\${PRODUCT}.exe" $0'
    ${EndIf}
  ${EndIf}
FunctionEnd

Function un.onInit
  !insertmacro ReadFlag "/P" $Passive
  !insertmacro ReadFlag "/UPDATE" $Updating
  SetShellVarContext current
  SetRegView 64
FunctionEnd

Function un.ConfirmShow
  FindWindow $1 "#32770" "" $HWNDPARENT
  System::Call "user32::GetDpiForWindow(p r1) i .r2"
  IntOp $3 100 * $2
  IntOp $3 $3 / 96
  IntOp $4 400 * $2
  IntOp $4 $4 / 96
  IntOp $5 25 * $2
  IntOp $5 $5 / 96
  System::Call 'user32::CreateWindowEx(i 0, w "BUTTON", w "Delete the application data", i ${WS_CHILD}|${WS_VISIBLE}|${WS_TABSTOP}|${BS_AUTOCHECKBOX}, i 0, i r3, i r4, i r5, p r1, p 0, p 0, p 0) p .s'
  Pop $DeleteDataBox
  SendMessage $HWNDPARENT ${WM_GETFONT} 0 0 $1
  SendMessage $DeleteDataBox ${WM_SETFONT} $1 1
FunctionEnd

Function un.ConfirmLeave
  SendMessage $DeleteDataBox ${BM_GETCHECK} 0 0 $DeleteData
FunctionEnd

Section Uninstall
  !insertmacro CloseApp "$INSTDIR\${PRODUCT}.exe"
  Delete "$INSTDIR\${PRODUCT}.exe"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"

  ReadRegStr $0 HKCU "Software\Classes\${PRODUCT}\shell\open\command" ""
  ${If} $0 == '"$INSTDIR\${PRODUCT}.exe" "%1"'
    DeleteRegKey HKCU "Software\Classes\${PRODUCT}"
  ${EndIf}
  DeleteRegKey HKCU "${UNINSTKEY}"

  ; The Tauri setup runs this with /UPDATE when it is told to replace the app.
  ${If} $Updating <> 1
    !insertmacro DeleteShortcut "$SMPROGRAMS\${PRODUCT}.lnk"
    !insertmacro DeleteShortcut "$DESKTOP\${PRODUCT}.lnk"
    DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "${PRODUCT}"
    ${If} $DeleteData = 1
      DeleteRegKey HKCU "${PLACEKEY}"
      DeleteRegKey /ifempty HKCU "Software\${PUBLISHER}"
      RMDir /r "$APPDATA\${IDENTIFIER}"
      RMDir /r "$LOCALAPPDATA\${IDENTIFIER}"
    ${EndIf}
  ${EndIf}
  ${If} $Passive = 1
  ${OrIf} $Updating = 1
    SetAutoClose true
  ${EndIf}
SectionEnd
