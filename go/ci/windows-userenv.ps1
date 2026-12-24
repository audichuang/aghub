# A process started with another user's credentials still inherits the
# administrator's environment. Point it at its own profile and drop what only
# the runner's account would have.
$ownProfile = [Environment]::GetFolderPath('UserProfile')
foreach ($item in Get-ChildItem env:) {
    if ($item.Name -match '^(GITHUB|RUNNER)_') { Remove-Item "env:$($item.Name)"; continue }
    if ($item.Value -notmatch 'runneradmin|RUNNER~1') { continue }
    $kept = ($item.Value -split ';' | Where-Object { $_ -notmatch 'runneradmin|RUNNER~1' }) -join ';'
    if ($kept) { Set-Item "env:$($item.Name)" $kept } else { Remove-Item "env:$($item.Name)" }
}
$env:USERPROFILE = $ownProfile
$env:HOMEDRIVE = Split-Path -Qualifier $ownProfile
$env:HOMEPATH = Split-Path -NoQualifier $ownProfile
# This process looked the known folders up while its variables were still the
# administrator's and keeps the answer, so spell them; windows-proof.ps1 asks a
# child process.
$env:APPDATA = "$ownProfile\AppData\Roaming"
$env:LOCALAPPDATA = "$ownProfile\AppData\Local"
$env:TEMP = $env:TMP = "$env:LOCALAPPDATA\Temp"
New-Item -ItemType Directory -Force $env:APPDATA, $env:TEMP | Out-Null
$env:USERNAME = [Environment]::UserName
