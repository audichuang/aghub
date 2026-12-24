# What scenarios set up outside the app: git repositories the loopback server
# serves, and a fake claude that records what it was asked.

function Invoke-Git {
    & git -c user.name=e2e -c user.email=e2e@example.invalid -c core.autocrlf=false -c init.defaultBranch=main @args 2>&1 | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "git $args exit $LASTEXITCODE" }
}
# A repository of skills/<name>/SKILL.md, served over HTTPS; returns its URL.
# $Skills maps a skill's name to a line of its body.
function New-Repo([string]$name, [hashtable]$Skills) {
    $work = Join-Path $script:GitRoot "work/$name"
    foreach ($skill in $Skills.Keys) { Set-RepoSkill $name $skill $Skills[$skill] }
    Invoke-Git -C $work init -q
    Invoke-Git -C $work add -A
    Invoke-Git -C $work commit -qm first
    Invoke-Git clone -q --bare $work (Join-Path $script:GitRoot "bare/$name.git")
    "https://127.0.0.1:$($script:GitPort)/$name.git"
}
function Set-RepoSkill([string]$repo, [string]$skill, [string]$body) {
    $dir = Join-Path $script:GitRoot "work/$repo/skills/$skill"
    $null = [IO.Directory]::CreateDirectory($dir)
    [IO.File]::WriteAllText("$dir/SKILL.md", "---`nname: $skill`ndescription: From git $skill.`n---`n`n$body`n")
}
function Publish-Repo([string]$name) {
    $work = Join-Path $script:GitRoot "work/$name"
    Invoke-Git -C $work add -A
    Invoke-Git -C $work commit -qm next
    Invoke-Git -C $work push -q (Join-Path $script:GitRoot "bare/$name.git") HEAD:main
}
# Installs a whole repository with the released CLI, as setup.
function Install-Repo([string]$url, [string]$agents = 'claude') {
    $log = Join-Path $script:Out "$($script:Current).setup.log"
    & $env:AGHUB_E2E_CLI -g -a $agents source sync $url --install-missing --yes *>> $log
    if ($LASTEXITCODE -ne 0) { throw "setup: source sync exit $LASTEXITCODE, see $log" }
}

# claude.cmd with one marketplace and one plugin; disable and enable change what
# the next list says. Every call is a line of bin/calls.log.
function New-FakeClaude {
    $at = P 'plugin-files'
    Write-Text 'plugin-files/.claude-plugin/plugin.json' '{"name":"demo","version":"1.0.0","description":"A demo plugin"}'
    $plugin = @{ id = 'demo@e2e-market'; version = '1.0.0'; scope = 'user'; enabled = $true; installPath = $at
        installedAt = '2026-01-01T00:00:00Z'; lastUpdated = '2026-01-01T00:00:00Z'
    }
    Write-Text 'bin/on.json' (ConvertTo-Json @($plugin))
    Write-Text 'bin/plugins.json' (ConvertTo-Json @($plugin))
    $plugin.enabled = $false
    Write-Text 'bin/off.json' (ConvertTo-Json @($plugin))
    Write-Text 'bin/none.json' '[]'
    Write-Text 'bin/available.json' '{"installed":[],"available":[]}'
    Write-Text 'bin/marketplaces.json' (ConvertTo-Json @(@{ name = 'e2e-market'; source = 'directory'; path = $at; installLocation = $at }))
    Write-Text 'bin/claude.cmd' (@'
@echo off
echo %*>>"%~dp0calls.log"
if "%~2"=="list" if "%~4"=="--available" type "%~dp0available.json" & exit /b 0
if "%~2"=="list" type "%~dp0plugins.json" & exit /b 0
if "%~2"=="marketplace" if "%~3"=="list" type "%~dp0marketplaces.json" & exit /b 0
if "%~2"=="disable" copy /y "%~dp0off.json" "%~dp0plugins.json" >nul
if "%~2"=="enable" copy /y "%~dp0on.json" "%~dp0plugins.json" >nul
if "%~2"=="uninstall" copy /y "%~dp0none.json" "%~dp0plugins.json" >nul
exit /b 0
'@ -replace "`r?`n", "`r`n")
}
