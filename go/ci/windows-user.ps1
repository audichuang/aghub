# Runs a PowerShell command in go/ as a new STANDARD user, who has no right to
# make symlinks and whose name and profile hold Chinese characters and a space.
# Disposable runners only.
param([Parameter(Mandatory)][string]$Command)
$ErrorActionPreference = 'Stop'
$name = '測試 使用者'
$root = 'C:\aghub-ci'
$secret = Join-Path $env:RUNNER_TEMP 'standard-user.txt'
if (-not (Test-Path $secret)) {
    # The password guards nothing: the machine is thrown away after the job.
    $password = 'Aa1!' + [guid]::NewGuid().ToString('N')
    New-LocalUser -Name $name -Password (ConvertTo-SecureString $password -AsPlainText -Force) -PasswordNeverExpires | Out-Null
    Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $name # Users
    Set-Content $secret $password
    New-Item -ItemType Directory -Force "$root\tmp", "$root\gocache", "$root\gomod" | Out-Null
    robocopy $env:GITHUB_WORKSPACE "$root\repo" /E /XD .git node_modules target /NFL /NDL /NJH /NJS /NP | Out-Null
    if ($LASTEXITCODE -ge 8) { throw "robocopy failed: $LASTEXITCODE" }
    Copy-Item (Split-Path $env:AGHUB_ORACLE) "$root\oracle" -Recurse
    $env:GOMODCACHE = "$root\gomod"
    go -C "$root\repo\go" mod download
    if ($LASTEXITCODE -ne 0) { throw 'go mod download failed' }
    icacls $root /grant "${name}:(OI)(CI)F" /T /Q | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'icacls failed' }
}
# Developer Mode would let everyone make symlinks.
reg add 'HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock' /v AllowDevelopmentWithoutDevLicense /t REG_DWORD /d 0 /f | Out-Null

function Quote([string]$text) { "'" + $text.Replace("'", "''") + "'" }
$vars = [ordered]@{
    PATH           = "$(go env GOROOT)\bin;$([Environment]::GetEnvironmentVariable('PATH', 'Machine'))"
    RUNNER_TEMP    = "$root\tmp"
    AGHUB_ORACLE   = "$root\oracle\$(Split-Path -Leaf $env:AGHUB_ORACLE)"
    GOCACHE        = "$root\gocache"
    GOMODCACHE     = "$root\gomod"
    GOTOOLCHAIN    = 'local'
    GOFLAGS        = '-buildvcs=false' # the checkout belongs to another user
    CGO_ENABLED    = '0'
    CI             = 'true'
    AGHUB_CI_SKIPS = (@($env:AGHUB_CI_SKIPS, 'windows-nosymlink') | Where-Object { $_ }) -join ','
}
foreach ($item in Get-ChildItem env:AGHUB_PARITY_*, env:AGHUB_CI_PART*) { $vars[$item.Name] = $item.Value }

# A process started with another user's credentials inherits the administrator's
# environment: point it at its own profile and drop what only the runner has.
$script = @(@'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new()
$own = [Environment]::GetFolderPath('UserProfile')
foreach ($item in Get-ChildItem env:) {
    if ($item.Name -match '^(GITHUB|RUNNER)_') { Remove-Item "env:$($item.Name)"; continue }
    if ($item.Value -notmatch 'runneradmin|RUNNER~1') { continue }
    $kept = ($item.Value -split ';' | Where-Object { $_ -notmatch 'runneradmin|RUNNER~1' }) -join ';'
    if ($kept) { Set-Item "env:$($item.Name)" $kept } else { Remove-Item "env:$($item.Name)" }
}
$env:USERPROFILE = $own
$env:HOMEDRIVE = Split-Path -Qualifier $own
$env:HOMEPATH = Split-Path -NoQualifier $own
$env:APPDATA = "$own\AppData\Roaming"
$env:LOCALAPPDATA = "$own\AppData\Local"
$env:TEMP = $env:TMP = "$own\AppData\Local\Temp"
New-Item -ItemType Directory -Force $env:APPDATA, $env:TEMP | Out-Null
$env:USERNAME = [Environment]::UserName
$me = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if ($me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'still an administrator' }
cmd /c mklink "$env:TEMP\probe" "$env:TEMP\nothing" 2>&1 | Out-Null
if ($LASTEXITCODE -eq 0) { throw 'this user can make symlinks' }
"running as $env:USERNAME in $own"
'@)
$script += $vars.GetEnumerator() | ForEach-Object { "`$env:$($_.Key) = $(Quote $_.Value)" }
$script += "Set-Location $(Quote "$root\repo\go")", '$global:LASTEXITCODE = 0', $Command, 'exit $LASTEXITCODE'
$wrapper = "$root\run.ps1"
Set-Content -Path $wrapper -Value $script -Encoding utf8BOM

$password = ConvertTo-SecureString (Get-Content $secret) -AsPlainText -Force
$log = Join-Path $env:RUNNER_TEMP 'standard-user.log'
$errorLog = Join-Path $env:RUNNER_TEMP 'standard-user.err'
$process = Start-Process (Get-Process -Id $PID).Path -Credential ([pscredential]::new("$env:COMPUTERNAME\$name", $password)) `
    -LoadUserProfile -WorkingDirectory $root -PassThru -RedirectStandardOutput $log -RedirectStandardError $errorLog `
    -ArgumentList "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File $wrapper"
$null = $process.Handle # without it ExitCode stays empty

# Show the output while it runs, so that a hang says where it is.
[Console]::OutputEncoding = [Text.UTF8Encoding]::new()
$seen = 0
do {
    $done = $process.WaitForExit(5000)
    if (Test-Path $log) {
        $stream = [IO.File]::Open($log, 'Open', 'Read', 'ReadWrite')
        $stream.Position = $seen
        $bytes = [byte[]]::new($stream.Length - $seen)
        $count = $stream.Read($bytes, 0, $bytes.Length)
        $stream.Close()
        $seen += $count
        [Console]::Out.Write([Text.Encoding]::UTF8.GetString($bytes, 0, $count))
    }
} until ($done)
Get-Content -Encoding utf8 $errorLog
exit $process.ExitCode
