# Runs first inside the standard user's process: shows who it is and fails unless
# it is not elevated and can make a symlink only with Developer Mode on.
param([int]$DevMode)
$ErrorActionPreference = 'Stop'
"--- standard user: $(whoami)"
"profile: $env:USERPROFILE, temp: $env:TEMP"
if ($env:USERPROFILE -ne [Environment]::GetFolderPath('UserProfile') -or $env:USERPROFILE -notlike '*測試 使用者*') {
    throw 'the process is not in its own profile'
}
foreach ($dir in $env:APPDATA, $env:LOCALAPPDATA, $env:TEMP) {
    if (-not $dir.StartsWith("$env:USERPROFILE\") -or -not (Test-Path $dir)) { throw "'$dir' is not a folder in this profile" }
}
if (Get-ChildItem env: | Where-Object Value -Match 'runneradmin') { throw "the administrator's environment leaked in" }
whoami /groups
whoami /priv
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$elevated = ([Security.Principal.WindowsPrincipal]$identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if ($elevated -or $identity.Groups.Value -contains 'S-1-5-32-544') { throw 'this user is an administrator' }
if (whoami /priv | Select-String SeCreateSymbolicLinkPrivilege) { throw 'this user holds the symlink privilege' }
$mode = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock').AllowDevelopmentWithoutDevLicense
if ($mode -ne $DevMode) { throw "Developer Mode is $mode, wanted $DevMode" }

$probe = Join-Path $env:RUNNER_TEMP "symlink-probe-$PID"
New-Item -ItemType Directory "$probe\target" | Out-Null
cmd /c mklink /D "$probe\link" "$probe\target"
$made = $LASTEXITCODE -eq 0
Remove-Item -Recurse -Force $probe
if ($made -ne [bool]$DevMode) { throw "symlink creation $made with Developer Mode $DevMode" }
# What a program started from here is told, which is what aghub-cli asks.
$folders = & (Get-Process -Id $PID).Path -NoProfile -Command "[Console]::OutputEncoding = [Text.UTF8Encoding]::new(); [Environment]::GetFolderPath('UserProfile'); [Environment]::GetFolderPath('ApplicationData')"
"known folders of a child process: $($folders -join ', ')"
if ($folders[0] -ne $env:USERPROFILE -or $folders[1] -ne $env:APPDATA) { throw 'a child process does not get its own known folders' }
"elevated: $elevated, Developer Mode: $mode, can create a symlink: $made"

# The user locale of a Traditional Chinese machine; processes started from here
# read it. The system code page would need a reboot.
Set-Culture zh-TW
"user locale: $((Get-ItemProperty 'HKCU:\Control Panel\International').LocaleName)"
if ($env:GITHUB_STEP_SUMMARY) {
    "Standard user $($env:USERPROFILE): not elevated, Developer Mode $mode, symlink creation possible: $made." |
        Add-Content -Encoding utf8 $env:GITHUB_STEP_SUMMARY
}
'---'
