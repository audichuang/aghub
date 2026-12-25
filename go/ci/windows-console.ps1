# Compares what the two builds show on a console's screen under three code pages,
# with Chinese arguments, names and messages. windows-shell.ps1 compares files
# and shells. It writes into the REAL user profile: disposable runners only.
$ErrorActionPreference = 'Stop'
if ($env:AGHUB_PARITY_REAL_HOME -ne '1') { throw 'needs AGHUB_PARITY_REAL_HOME=1, on a disposable runner only' }
foreach ($existing in '.claude', '.aghub', '.claude.json') {
    if (Test-Path "$env:USERPROFILE\$existing") { throw "$existing already exists in $env:USERPROFILE" }
}
$work = Join-Path $env:RUNNER_TEMP "console 主控台 $PID"
# One folder per build, so that both run under the same file name and program
# paths of the same length.
New-Item -ItemType Directory -Force "$work\o", "$work\g", "$work\project\.git" | Out-Null
Copy-Item (Resolve-Path $env:AGHUB_ORACLE).Path "$work\o\aghub-cli.exe"
go build -C (Split-Path $PSScriptRoot) -trimpath -o "$work\g\aghub-cli.exe" ./cmd/aghub-cli
if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
# Holds the one rewriting of what the oracle prints (internal/parity/people_test.go).
go test -C (Split-Path $PSScriptRoot) -c -o "$work\parity.exe" ./internal/parity
if ($LASTEXITCODE -ne 0) { throw 'go test -c failed' }
foreach ($skill in @($env:USERPROFILE, '中文技能'), @("$work\project", '專案技能')) {
    $root, $name = $skill
    New-Item -ItemType Directory -Force "$root\.aghub\$name", "$root\.claude\skills" | Out-Null
    [IO.File]::WriteAllText("$root\.aghub\$name\SKILL.md", "---`nname: $name`ndescription: 繁體中文說明 $name 😀 ｱｲ é`n---`n內容`n")
    New-Item -ItemType Junction -Path "$root\.claude\skills\$name" -Target "$root\.aghub\$name" | Out-Null
}

# ASCII scripts: everything non-ASCII arrives through the environment. This one
# runs in a console window of its own and saves what the screen shows.
Set-Content -Encoding ascii "$work\run.cmd" '@chcp %CLI_CP% >nul', '@"%CLI_BIN%" %CLI_ARGS%'
Set-Content -Encoding ascii "$work\shot.ps1" -Value @'
$ui = $Host.UI.RawUI
$ui.BufferSize = [Management.Automation.Host.Size]::new(200, 3000)
Clear-Host
& cmd.exe /d /c "$env:CLI_WORK\run.cmd"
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

$env:CLI_WORK = $work
function Show([string]$build) {
    $env:CLI_BIN = "$work\$build\aghub-cli.exe"
    $env:CLI_OUT = "$work\$build.out"
    Remove-Item $env:CLI_OUT -ErrorAction SilentlyContinue
    $process = Start-Process pwsh.exe -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File `"$work\shot.ps1`"" -PassThru
    $null = $process.Handle
    if (-not $process.WaitForExit(60000)) { $process.Kill($true); throw "hung: $env:CLI_ARGS" }
    if ($build -eq 'o') {
        $env:AGHUB_PARITY_FOR_PEOPLE = $env:CLI_OUT
        & "$work\parity.exe" $env:USERPROFILE "$work\project"
        if ($LASTEXITCODE -ne 0) { throw 'rewriting the oracle output failed' }
        Remove-Item env:AGHUB_PARITY_FOR_PEOPLE
    }
    "exit $($process.ExitCode)`n" + [IO.File]::ReadAllText($env:CLI_OUT).Replace("$PID\$build\", "$PID\x\")
}

# Arguments, and what the oracle must show, or the case proves nothing.
$commands = @('get skills --all -a all', '中文技能'), @('get skills --all -a all --json', '繁體中文說明'), @('doctor', '中文技能'),
    @('describe skills 中文技能', '繁體中文說明'), @('-v get skills -a claude', '中文技能'),
    @('describe skills 不存在的技能 --json', '不存在的技能'), @('不認得的指令', '不認得的指令')
$failed = 0
Set-Location "$work\project"
foreach ($cp in 65001, 950, 437) {
    $env:CLI_CP = "$cp"
    foreach ($command in $commands) {
        $env:CLI_ARGS, $must = $command
        $rust = Show o
        $go = Show g
        $same = $go -ceq $rust -and $rust.Contains($must)
        "code page $cp, $($env:CLI_ARGS): $(if ($same) { 'same' } else { 'DIFFERENT' })"
        if (-not $same) { $failed++; "--- rust $rust`n--- go $go" }
    }
}
if ($failed) { "$failed differ"; exit 1 }
