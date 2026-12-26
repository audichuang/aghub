# Runs the Go and the Rust aghub-cli from PowerShell and from cmd.exe over
# Windows path and encoding edge cases, and compares stdout and exit code.
# It writes into the REAL user profile (the Rust binary asks the Known Folder
# API, so no env var redirects it): disposable runners only.
$ErrorActionPreference = 'Stop'
if ($env:AGHUB_PARITY_REAL_HOME -ne '1') { throw 'needs AGHUB_PARITY_REAL_HOME=1, on a disposable runner only' }
$oracle = (Resolve-Path $env:AGHUB_ORACLE).Path

# GetFullPath also turns / into the platform separator, which junctions need.
function Get-Full([string]$base, [string]$child) { [IO.Path]::GetFullPath([IO.Path]::Combine($base, $child)) }

$userHome = $env:USERPROFILE
$work = Get-Full $userHome "aghub-shell-test-$PID"
New-Item -ItemType Directory $work | Out-Null
$goExe = Get-Full $work 'go/aghub-cli.exe'
go build -C (Split-Path $PSScriptRoot) -trimpath -o $goExe ./cmd/aghub-cli
if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
# Holds the one rewriting of what the oracle prints (internal/parity/people_test.go).
$parity = Get-Full $work 'go/parity.exe'
go test -C (Split-Path $PSScriptRoot) -c -o $parity ./internal/parity
if ($LASTEXITCODE -ne 0) { throw 'go test -c failed' }

function Write-Crlf([string]$path, [string]$text) {
    New-Item -ItemType Directory -Force (Split-Path $path) | Out-Null
    [IO.File]::WriteAllText($path, ($text -replace "`r?`n", "`r`n"))
}

# A Master under <root>/.aghub plus one Referrer link to it.
function New-Skill([string]$root, [string]$name, [string]$slot, [string]$linkType) {
    $master = Get-Full $root ".aghub/$name"
    Write-Crlf (Get-Full $master 'SKILL.md') "---`nname: $name`ndescription: 繁體中文說明 $name`n---`n`n內容`n"
    $link = Get-Full $root "$slot/$name"
    New-Item -ItemType Directory -Force (Split-Path $link) | Out-Null
    # New-Item cannot create a symlink past MAX_PATH; the .NET call adds \\?\ itself.
    if ($linkType -eq 'SymbolicLink') { [IO.Directory]::CreateSymbolicLink($link, $master) | Out-Null }
    else { New-Item -ItemType $linkType -Path $link -Target $master | Out-Null }
}

function Get-McpJson([string]$server) {
    @"
{
  "mcpServers": {
    "$server": { "command": "npx", "args": ["-y", "pkg"], "env": { "NOTE": "中文 值" } }
  }
}
"@
}

function New-Project([string]$root) {
    Write-Crlf (Get-Full $root '.mcp.json') (Get-McpJson 'project-crlf-server')
    New-Skill $root 'project-junction-skill' '.claude/skills' 'Junction'
    New-Skill $root 'project-symlink-skill' '.agents/skills' 'SymbolicLink'
    $entries = 'project-junction-skill', 'project-symlink-skill' | ForEach-Object {
        "`"$_`": { `"source`": `"owner/repo`", `"sourceType`": `"github`", `"skillPath`": `"$_/SKILL.md`", `"computedHash`": `"0`" }"
    }
    Write-Crlf (Get-Full $root 'skills-lock.json') "{ `"version`": 1, `"skills`": { $($entries -join ', ') } }`n"
}

# Refuse to overwrite: a profile that already has these is not disposable.
foreach ($existing in '.claude.json', '.aghub/global-junction-skill', '.aghub/global-symlink-skill') {
    if (Test-Path (Get-Full $userHome $existing)) { throw "$existing already exists in $userHome" }
}
Write-Crlf (Get-Full $userHome '.claude.json') (Get-McpJson 'global-crlf-server')
New-Skill $userHome 'global-junction-skill' '.claude/skills' 'Junction'
New-Skill $userHome 'global-symlink-skill' '.agents/skills' 'SymbolicLink'

# A process cannot start in a directory past MAX_PATH, so the root stops short
# of it and the skill files inside go beyond 260.
$long = Get-Full $work 'long path 長路徑'
while ($long.Length -lt 230) { $long = Get-Full $long ('p' * [Math]::Max(1, [Math]::Min(40, 234 - $long.Length))) }
$deepest = Get-Full $long '.aghub/project-junction-skill/SKILL.md'
if ($deepest.Length -le 260) { throw "long-path fixture is only $($deepest.Length) characters" }

$projects = [ordered]@{
    'spaces and Traditional Chinese' = Get-Full $work '我的 專案 with spaces'
    'path over 260'                  = $long
}
$notRun = @()
$otherRoot = $null
foreach ($drive in Get-PSDrive -PSProvider FileSystem) {
    if ($drive.Root -notmatch '^[A-Za-z]:\\$' -or $drive.Root -eq [IO.Path]::GetPathRoot($userHome)) { continue }
    $candidate = Get-Full $drive.Root "aghub shell test $PID"
    try { New-Item -ItemType Directory $candidate | Out-Null } catch { continue }
    $otherRoot = $candidate
    break
}
if ($otherRoot) { $projects["other drive ($otherRoot)"] = $otherRoot }
else { $notRun += 'other drive letter: this runner has no second writable drive' }
foreach ($root in $projects.Values) { New-Project $root }

# The batch file is ASCII and takes paths from the environment, so no path goes
# through cmd's code page or quoting.
$batch = Get-Full $work 'run.cmd'
Set-Content -Path $batch -Encoding ascii -Value '@"%CLI_BIN%" %CLI_ARGS% > "%CLI_OUT%" 2> "%CLI_ERR%"', '@exit %ERRORLEVEL%'

function Invoke-Cli([string]$shell, [string]$exe, [string]$line) {
    $out = Get-Full $work 'stdout.bin'
    $err = Get-Full $work 'stderr.txt'
    if ($shell -eq 'PowerShell') {
        $argv = -split $line
        & $exe @argv > $out 2> $err   # pwsh 7.4+ redirects native bytes untouched
    } else {
        $env:CLI_BIN = $exe
        $env:CLI_ARGS = $line
        $env:CLI_OUT = $out
        $env:CLI_ERR = $err
        & cmd.exe /d /c $batch
    }
    $code = $LASTEXITCODE
    if ($exe -eq $oracle) {
        $env:AGHUB_PARITY_FOR_PEOPLE = $out
        & $parity $userHome $PWD.ProviderPath
        if ($LASTEXITCODE -ne 0) { throw 'rewriting the oracle output failed' }
        Remove-Item env:AGHUB_PARITY_FOR_PEOPLE
    }
    $bytes = [IO.File]::ReadAllBytes($out)
    @{
        Code = $code
        Raw  = [Convert]::ToBase64String($bytes)
        Out  = [Text.Encoding]::UTF8.GetString($bytes)
        Err  = [string](Get-Content -Raw -Encoding utf8 $err)
    }
}

$commands = 'agents list', 'coverage -p', 'get skills --all -a all', 'get mcps --all -a all',
    'doctor', 'doctor --verify-links -a all', 'check skills'
# What the oracle must print, or the case compares two empty answers.
$mustContain = @{
    'get skills --all -a all --json' = 'project-junction-skill', 'project-symlink-skill', 'global-junction-skill', 'global-symlink-skill', '繁體中文說明'
    'get mcps --all -a all --json'   = 'project-crlf-server', 'global-crlf-server'
    'check skills --json'            = 'project-junction-skill', 'project-symlink-skill'
}

$passed = @()
$pending = @()
$failed = @()
foreach ($project in $projects.GetEnumerator()) {
    Push-Location -LiteralPath $project.Value
    foreach ($command in $commands) {
        foreach ($line in $command, "$command --json") {
            foreach ($shell in 'PowerShell', 'cmd.exe') {
                $case = "$($project.Key) | $shell | $line"
                $rust = Invoke-Cli $shell $oracle $line
                $missing = @($mustContain[$line] | Where-Object { $_ -and -not $rust.Out.Contains($_) })
                if ($missing) {
                    $failed += "$case (fixture not seen by the Rust oracle: $($missing -join ', '))"
                    Write-Host "--- $case`nrust exit $($rust.Code)`n$($rust.Out)`n$($rust.Err)"
                    continue
                }
                $go = Invoke-Cli $shell $goExe $line
                if ("$($go.Out)$($go.Err)".Contains('not implemented in the Go build yet')) {
                    $pending += $case
                } elseif ($go.Code -eq $rust.Code -and $go.Raw -ceq $rust.Raw) {
                    $passed += $case
                } else {
                    $failed += "$case (exit rust=$($rust.Code) go=$($go.Code))"
                    Write-Host "--- $case`n--- rust exit $($rust.Code)`n$($rust.Out)`n$($rust.Err)`n--- go exit $($go.Code)`n$($go.Out)`n$($go.Err)"
                }
            }
        }
    }
    Pop-Location
}

$summary = @(
    '### Windows shell parity'
    ''
    "passed: $($passed.Count), pending (not ported): $($pending.Count), mismatched: $($failed.Count)"
)
foreach ($section in @{ t = 'Mismatched'; l = $failed }, @{ t = 'Pending'; l = $pending }, @{ t = 'Not run'; l = $notRun }) {
    if ($section.l) { $summary += '', "#### $($section.t)", ''; $summary += $section.l | ForEach-Object { "- $_" } }
}
$summary | Write-Host
if ($env:GITHUB_STEP_SUMMARY) { $summary | Add-Content -Encoding utf8 $env:GITHUB_STEP_SUMMARY }
if ($failed) { exit 1 }
exit 0
