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
# The AppData folders are stored as %USERPROFILE%\..., expanded with this
# process's variables: set it before asking for them.
$env:HOMEDRIVE = Split-Path -Qualifier $ownProfile
$env:HOMEPATH = Split-Path -NoQualifier $ownProfile
# A new profile may not have these folders yet, and GetFolderPath answers ""
# for a folder that is missing.
$env:APPDATA = [Environment]::GetFolderPath('ApplicationData', 'DoNotVerify')
$env:LOCALAPPDATA = [Environment]::GetFolderPath('LocalApplicationData', 'DoNotVerify')
$env:TEMP = $env:TMP = "$env:LOCALAPPDATA\Temp"
New-Item -ItemType Directory -Force $env:APPDATA, $env:TEMP | Out-Null
$env:USERNAME = [Environment]::UserName
