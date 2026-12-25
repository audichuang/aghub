# Compares the two builds byte for byte over console code pages, shells and
# output sinks (file, pipe, the console's screen), with Chinese arguments, names
# and messages. It writes into the REAL user profile: disposable runners only.
$ErrorActionPreference = 'Stop'
if ($env:AGHUB_PARITY_REAL_HOME -ne '1') { throw 'needs AGHUB_PARITY_REAL_HOME=1, on a disposable runner only' }
$userHome = $env:USERPROFILE
foreach ($existing in '.claude', '.aghub', '.claude.json') {
    if (Test-Path (Join-Path $userHome $existing)) { throw "$existing already exists in $userHome" }
}
$work = Join-Path $env:RUNNER_TEMP "console 主控台 $PID"
# One folder per build, so that both run under the same file name and program
# paths of the same length.
$bins = @{ rust = "$work\o"; go = "$work\g" }
New-Item -ItemType Directory -Force $bins.rust, $bins.go, "$work\project\.git" | Out-Null
Copy-Item (Resolve-Path $env:AGHUB_ORACLE).Path "$($bins.rust)\aghub-cli.exe"
go build -C (Split-Path $PSScriptRoot) -trimpath -o "$($bins.go)\aghub-cli.exe" ./cmd/aghub-cli
if ($LASTEXITCODE -ne 0) { throw 'go build failed' }

function New-Skill([string]$root, [string]$name) {
    $master = Join-Path $root ".aghub\$name"
    New-Item -ItemType Directory -Force $master, (Join-Path $root '.claude\skills') | Out-Null
    [IO.File]::WriteAllText((Join-Path $master 'SKILL.md'), "---`nname: $name`ndescription: 繁體中文說明 $name 😀 ｱｲ é`n---`n內容`n")
    New-Item -ItemType Junction -Path (Join-Path $root ".claude\skills\$name") -Target $master | Out-Null
}
New-Skill $userHome '中文技能'
New-Skill "$work\project" '專案技能'

# name, arguments, and what the oracle must say, or the case proves nothing
$commands = @(
    @('list', 'get skills --all -a all', '中文技能'),
    @('json', 'get skills --all -a all --json', '繁體中文說明'),
    @('doctor', 'doctor', '中文技能'),
    @('describe', 'describe skills 中文技能', '繁體中文說明'),
    @('verbose', '-v get skills -a claude', '中文技能'),
    @('not found', 'describe skills 不存在的技能 --json', '不存在的技能'),
    @('usage error', '不認得的指令', '不認得的指令'),
    @('help', 'get --help', 'Usage')
)

# ASCII scripts: everything non-ASCII arrives through the environment.
Set-Content -Encoding ascii "$work\run.cmd" -Value @'
@echo off
chcp %CLI_CP% >nul
chcp >"%CLI_CHCP%"
if "%CLI_SINK%"=="file" "%CLI_BIN%" %CLI_ARGS% > "%CLI_OUT%" 2> "%CLI_ERR%"
if "%CLI_SINK%"=="pipe" "%CLI_BIN%" %CLI_ARGS% 2> "%CLI_ERR%" | findstr "^" > "%CLI_OUT%"
if "%CLI_SINK%"=="console" "%CLI_BIN%" %CLI_ARGS%
exit /b %errorlevel%
'@
Set-Content -Encoding ascii "$work\run.ps1" -Value @'
chcp.com $env:CLI_CP > $null
chcp.com > $env:CLI_CHCP
[Console]::OutputEncoding = [Text.Encoding]::GetEncoding([int]$env:CLI_CP)
$argv = -split $env:CLI_ARGS
if ($env:CLI_SINK -eq 'file') { & $env:CLI_BIN @argv > $env:CLI_OUT 2> $env:CLI_ERR }
elseif ($env:CLI_SINK -eq 'pipe') { & $env:CLI_BIN @argv 2> $env:CLI_ERR | Out-File -Encoding utf8 $env:CLI_OUT }
else { & $env:CLI_BIN @argv }
exit $LASTEXITCODE
'@
[IO.File]::WriteAllText("$work\run.sh", (@'
chcp.com "$CLI_CP" >/dev/null
chcp.com >"$CLI_CHCP"
case "$CLI_SINK" in
file) "$CLI_BIN" $CLI_ARGS >"$CLI_OUT" 2>"$CLI_ERR" ;;
pipe) "$CLI_BIN" $CLI_ARGS 2>"$CLI_ERR" | cat >"$CLI_OUT"; exit "${PIPESTATUS[0]}" ;;
console) "$CLI_BIN" $CLI_ARGS ;;
esac
'@ -replace "`r", ''))
# Runs in a console window of its own and saves what the screen shows.
Set-Content -Encoding ascii "$work\shot.ps1" -Value @'
$ui = $Host.UI.RawUI
$ui.BufferSize = [Management.Automation.Host.Size]::new(200, 3000)
Clear-Host
. "$env:CLI_WORK\shell.ps1"
$code = $LASTEXITCODE
# Not GetBufferContents: under code page 65001 it loses the wide characters.
Add-Type -Namespace Native -Name Screen -MemberDefinition @"
[DllImport("kernel32.dll")] public static extern IntPtr GetStdHandle(int which);
[DllImport("kernel32.dll", CharSet = CharSet.Unicode)]
public static extern bool ReadConsoleOutputCharacterW(IntPtr console, [Out] char[] text, uint length, uint coord, out uint read);
"@
$handle = [Native.Screen]::GetStdHandle(-11)
$text = [char[]]::new(200)
$lines = foreach ($y in 0..$ui.CursorPosition.Y) {
    $read = [uint32]0
    $null = [Native.Screen]::ReadConsoleOutputCharacterW($handle, $text, 200, [uint32]($y -shl 16), [ref]$read)
    ([string]::new($text, 0, $read)).TrimEnd()
}
[IO.File]::WriteAllText($env:CLI_OUT, ($lines -join "`n"))
exit $code
'@
Set-Content -Encoding ascii "$work\shell.ps1" -Value @'
switch ($env:CLI_SHELL) {
    'cmd' { & cmd.exe /d /c "$env:CLI_WORK\run.cmd" }
    'pwsh' { & pwsh.exe -NoProfile -ExecutionPolicy Bypass -File "$env:CLI_WORK\run.ps1" }
    'powershell' { & powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$env:CLI_WORK\run.ps1" }
    'bash' { & "$env:ProgramFiles\Git\bin\bash.exe" "$env:CLI_WORK\run.sh" }
}
'@

function Invoke-Case([string]$build, [string]$shell, [string]$sink) {
    $env:CLI_BIN = "$($bins[$build])\aghub-cli.exe"
    $out = "$work\$build.out"
    $err = "$work\$build.err"
    $chcp = "$work\$build.chcp"
    Remove-Item $out, $err, $chcp -ErrorAction SilentlyContinue
    $env:CLI_CHCP = $chcp
    $env:CLI_OUT = $out
    $env:CLI_ERR = $err
    $env:CLI_SHELL = $shell
    $env:CLI_SINK = $sink
    if ($sink -eq 'console') {
        $process = Start-Process pwsh.exe -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File `"$work\shot.ps1`"" -PassThru
        $null = $process.Handle
        if (-not $process.WaitForExit(60000)) { $process.Kill($true); throw "console run hung: $shell $env:CLI_ARGS" }
        $code = $process.ExitCode
    } else {
        & "$work\shell.ps1" | Out-Host
        $code = $LASTEXITCODE
    }
    # What chcp reports inside the shell that ran the build, after the run's own
    # switch: the number ends the line in every language.
    $active = if (Test-Path $chcp) { [regex]::Match([string](Get-Content -Raw $chcp), '\d+(?=\D*$)').Value }
    $result = @{ Code = $code; Text = ''; Raw = ''; CodePage = [string]$active }
    foreach ($file in $out, $err) {
        if (-not (Test-Path $file)) { continue }
        $bytes = [IO.File]::ReadAllBytes($file)
        # PowerShell 5.1 redirects as UTF-16.
        $encoding = if ($bytes.Length -ge 2 -and $bytes[0] -eq 0xFF -and $bytes[1] -eq 0xFE) { [Text.Encoding]::Unicode } else { [Text.Encoding]::UTF8 }
        # The only difference allowed is which of the two folders ran.
        $text = $encoding.GetString($bytes).Replace("$PID\o\", "$PID\x\").Replace("$PID\g\", "$PID\x\").Replace("$PID/o/", "$PID/x/").Replace("$PID/g/", "$PID/x/")
        $result.Text += $text
        $result.Raw += [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($text)) + ' '
    }
    $result
}

$env:CLI_WORK = $work
$passed = 0
$failed = @()
$readable = [ordered]@{}
Push-Location "$work\project"
foreach ($cp in 65001, 950, 437) {
    foreach ($shell in 'powershell', 'pwsh', 'cmd', 'bash') {
        foreach ($sink in 'file', 'pipe', 'console') {
            $env:CLI_CP = "$cp"
            $chinese = 0
            $pages = @{}
            foreach ($command in $commands) {
                $name, $env:CLI_ARGS, $must = $command
                $case = "cp$cp | $shell | $sink | $name"
                $rust = Invoke-Case rust $shell $sink
                $go = Invoke-Case go $shell $sink
                foreach ($active in $rust.CodePage, $go.CodePage) { $pages[$active] = $true }
                if ($rust.Text.Contains($must)) { $chinese++ }
                if (-not $rust.Text) { $failed += "$case (the oracle printed nothing)"; continue }
                if ($go.Code -eq $rust.Code -and $go.Raw -ceq $rust.Raw) { $passed++; continue }
                $failed += "$case (exit rust=$($rust.Code) go=$($go.Code))"
                Write-Host "--- $case`n--- rust exit $($rust.Code)`n$($rust.Text)`n--- go exit $($go.Code)`n$($go.Text)"
            }
            $readable["cp$cp $shell $sink"] = "$chinese/$($commands.Count)"
            $seen = $pages.Keys -join ','
            if ($seen -ne "$cp") { $failed += "cp$cp $shell ${sink}: chcp reported '$seen' inside the shell" }
            Write-Host "cp$cp $shell $sink done: chcp reported $seen, oracle text intact in $chinese of $($commands.Count)"
        }
    }
}
Pop-Location

# Where nothing converts, the expected text must have arrived, or the comparison
# is of two broken captures.
foreach ($shell in 'powershell', 'pwsh', 'cmd', 'bash') {
    foreach ($sink in 'file', 'console') {
        if ($readable["cp65001 $shell $sink"] -ne "$($commands.Count)/$($commands.Count)") {
            $failed += "cp65001 $shell ${sink}: the oracle's text arrived in only $($readable["cp65001 $shell $sink"]) commands"
        }
    }
}

$summary = @('### Console code pages, shells and sinks', '',
    "identical to Rust: $passed, different: $($failed.Count) (3 code pages x 4 shells x 3 sinks x $($commands.Count) commands)", '',
    'How many of the commands showed the Chinese text intact, the same for both builds:', '',
    '| case | intact |', '|---|---|')
$summary += $readable.GetEnumerator() | ForEach-Object { "| $($_.Key) | $($_.Value) |" }
if ($failed) { $summary += '', '#### Failed', ''; $summary += $failed | ForEach-Object { "- $_" } }
$summary | Write-Host
if ($env:GITHUB_STEP_SUMMARY) { $summary | Add-Content -Encoding utf8 $env:GITHUB_STEP_SUMMARY }
if ($failed) { exit 1 }
exit 0
