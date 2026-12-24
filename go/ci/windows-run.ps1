# Runs a PowerShell command in go/, either as the runner's administrator or as a
# new STANDARD user whose name and profile hold Chinese characters and a space.
# Inside the command AGHUB_CI_OUT is a folder whose files end up in
# $RUNNER_TEMP/out. Disposable runners only.
param(
    [Parameter(Mandatory)][string]$Command,
    [ValidateSet('admin', 'standard')][string]$User = 'admin',
    [ValidateSet(0, 1)][int]$DevMode = 0
)
$ErrorActionPreference = 'Stop'
$out = Join-Path $env:RUNNER_TEMP 'out'
New-Item -ItemType Directory -Force $out | Out-Null

if ($User -eq 'admin') {
    $env:AGHUB_CI_OUT = $out
    Set-Location (Split-Path $PSScriptRoot)
    $global:LASTEXITCODE = 0
    Invoke-Expression $Command
    exit $LASTEXITCODE
}

$name = '測試 使用者'
$root = 'C:\aghub-ci'
$secret = Join-Path $env:RUNNER_TEMP 'standard-user.txt'
if (-not (Test-Path $secret)) {
    # The password guards nothing: the machine is thrown away after the job.
    $password = 'Aa1!' + [guid]::NewGuid().ToString('N')
    New-LocalUser -Name $name -Password (ConvertTo-SecureString $password -AsPlainText -Force) -PasswordNeverExpires | Out-Null
    Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $name # Users
    Set-Content $secret $password
    New-Item -ItemType Directory -Force "$root\tmp", "$root\out", "$root\gocache", "$root\gomod" | Out-Null
    robocopy $env:GITHUB_WORKSPACE "$root\repo" /E /XD .git node_modules target /NFL /NDL /NJH /NJS /NP | Out-Null
    if ($LASTEXITCODE -ge 8) { throw "robocopy failed: $LASTEXITCODE" }
    if ($env:AGHUB_ORACLE) { Copy-Item (Split-Path $env:AGHUB_ORACLE) "$root\oracle" -Recurse }
    $env:GOMODCACHE = "$root\gomod"
    go -C "$root\repo\go" mod download
    if ($LASTEXITCODE -ne 0) { throw 'go mod download failed' }
    icacls $root /grant "${name}:(OI)(CI)F" /T /Q | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'icacls failed' }
}
reg add 'HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock' /v AllowDevelopmentWithoutDevLicense /t REG_DWORD /d $DevMode /f | Out-Null

function Quote([string]$text) { "'" + $text.Replace("'", "''") + "'" }
$vars = [ordered]@{
    PATH                = "$(go env GOROOT)\bin;$([Environment]::GetEnvironmentVariable('PATH', 'Machine'))"
    RUNNER_TEMP         = "$root\tmp"
    AGHUB_CI_OUT        = "$root\out"
    GITHUB_STEP_SUMMARY = "$root\out\summary.md"
    GOCACHE             = "$root\gocache"
    GOMODCACHE          = "$root\gomod"
    GOTOOLCHAIN         = 'local'
    GOFLAGS             = '-buildvcs=false' # the checkout belongs to another user
    CGO_ENABLED         = '0'
    CI                  = 'true'
}
if ($env:AGHUB_ORACLE) { $vars.AGHUB_ORACLE = "$root\oracle\$(Split-Path -Leaf $env:AGHUB_ORACLE)" }
foreach ($item in Get-ChildItem env:) {
    if ($item.Name -match '^(AGHUB_(PARITY|CI)_|TZ$)' -and -not $vars.Contains($item.Name)) { $vars[$item.Name] = $item.Value }
}
if (-not $DevMode) { $vars.AGHUB_CI_NOSYMLINK = '1'; $vars.AGHUB_CI_SKIPS = (@($env:AGHUB_CI_SKIPS, 'windows-nosymlink') | Where-Object { $_ }) -join ',' }

$script = @('[Console]::OutputEncoding = [Text.UTF8Encoding]::new()', ". $(Quote "$root\repo\go\ci\windows-userenv.ps1")")
$script += $vars.GetEnumerator() | ForEach-Object { "`$env:$($_.Key) = $(Quote $_.Value)" }
$script += "Set-Location $(Quote "$root\repo\go")"
$script += "& $(Quote "$root\repo\go\ci\windows-proof.ps1") -DevMode $DevMode"
$script += '$global:LASTEXITCODE = 0'
$script += $Command
$script += 'exit $LASTEXITCODE'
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
function Show-New {
    if (-not (Test-Path $log)) { return }
    $stream = [IO.File]::Open($log, 'Open', 'Read', 'ReadWrite')
    try {
        $stream.Position = $script:seen
        $bytes = [byte[]]::new($stream.Length - $script:seen)
        $count = $stream.Read($bytes, 0, $bytes.Length)
        $script:seen += $count
        [Console]::Out.Write([Text.Encoding]::UTF8.GetString($bytes, 0, $count))
    } finally { $stream.Close() }
}
while (-not $process.WaitForExit(5000)) { Show-New }
Show-New
Get-Content -Encoding utf8 $errorLog
if (Test-Path "$root\out") {
    if (Test-Path "$root\out\summary.md") {
        Get-Content -Encoding utf8 "$root\out\summary.md" | Add-Content -Encoding utf8 $env:GITHUB_STEP_SUMMARY
        Remove-Item "$root\out\summary.md"
    }
    Copy-Item "$root\out\*" $out -Recurse -Force
}
"standard user exit code: $($process.ExitCode)"
exit $process.ExitCode
