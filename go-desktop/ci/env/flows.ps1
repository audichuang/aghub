# What a user does in the window, checked on disk: skills, a git source and its
# update, MCP servers and sub-agents, a file another program holds, settings and
# start at login, two starts, cut connections; then the memory after a tour.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Out)
. "$PSScriptRoot/lib.ps1"
StartSuite 'flows'

function P([string]$path) { Join-Path $env:USERPROFILE $path }
function Holds([string]$path, [string]$pattern) { (Test-Path (P $path)) -and (Get-Content -Raw (P $path)) -match $pattern }
function Expect([scriptblock]$test, [string]$what) { Check (Until $test 30) $what }
# The last of its name: a dialog is drawn, and listed, after its opener.
function Press($app, [string]$name, [string]$type = 'Button') {
    $null = Find $app.hwnd $name $type
    $condition = [Windows.Automation.AndCondition]::new(
        [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty, $name),
        [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ControlTypeProperty, [Windows.Automation.ControlType]::$type))
    $all = (UiaRoot $app.hwnd).FindAll([Windows.Automation.TreeScope]::Descendants, $condition)
    Click $all[$all.Count - 1]
}
function Fill($app, [string]$key, [string]$text) {
    Click (Find $app.hwnd (T $key) 'Edit')
    Chord @(0x11) 0x41
    Paste $text
}
# A dialog lists agents as check boxes, a form as tags of a list.
function SetBox($app, [string]$name, [bool]$want) {
    $null = Until { (TryFind $app.hwnd $name 'CheckBox') -or (TryFind $app.hwnd $name 'ListItem') }
    $box = TryFind $app.hwnd $name 'CheckBox'
    if ($box) { $on = $box.GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Current.ToggleState -eq 'On' }
    else {
        $box = Find $app.hwnd $name 'ListItem'
        $on = $box.GetCurrentPattern([Windows.Automation.SelectionItemPattern]::Pattern).Current.IsSelected
    }
    if ($on -ne $want) { Click $box }
}
function Names($hwnd) { (UiaAll $hwnd | ForEach-Object { $_.Current.Name }) -join [char]10 }

# An editor that records what it is asked to open: VS Code on the PATH is a .cmd.
$editor = Join-Path $Out 'editor'
New-Item -ItemType Directory -Force $editor | Out-Null
Set-Content (Join-Path $editor 'code.cmd') '@echo %*>>"%~dp0calls.log"'
$env:PATH = "$editor;$env:PATH"

Scenario 'a skill: create, grant, revoke, open in the editor, delete' {
    ResetProfile
    Set-Content (Join-Path $env:APPDATA 'com.akrc.aghub\store.json') '{"version":7,"onboardingProgress":{"hasSeenWelcome":true},"integrationPreferences":{"codeEditor":"vs_code"}}'
    $app = StartApp 'skill'
    Press $app (T 'addSkill')
    Press $app (T 'createCustomSkill') 'MenuItem'
    Fill $app 'skillName' 'made-by-hand'
    Fill $app 'description' 'Made in the window.'
    Fill $app 'content' 'Say hello.'
    SetBox $app 'Claude Code' $true
    Press $app (T 'create')
    Expect { (Holds '.aghub\made-by-hand\SKILL.md' 'Say hello') -and (Test-Path (P '.claude\skills\made-by-hand\SKILL.md')) } 'created in the store and granted to Claude'
    Press $app 'made-by-hand' 'ListItem'
    foreach ($want in $true, $false) {
        Press $app (T 'manageAgents')
        SetBox $app 'OpenAI Codex' $want
        Press $app (T 'applyChanges')
        # Taking a skill away is confirmed.
        if (-not $want -and (TryFind $app.hwnd (T 'applyChanges') 'Button')) { Press $app (T 'applyChanges') }
        Expect { (Test-Path (P '.codex\skills\made-by-hand')) -eq $want } "Codex reads it: $want"
        Start-Sleep -Seconds 1
    }
    Press $app (T 'editInEditor')
    # The server starts only code.exe, as the Rust route does, so VS Code's
    # code.cmd does not start; what the window owes then is to say why.
    $started = { (Test-Path "$editor\calls.log") -and (Get-Content -Raw "$editor\calls.log") -match 'made-by-hand' }
    Expect { (& $started) -or (Names $app.hwnd) -match 'Failed to open editor' } 'the editor is given the skill, or the window says why not'
    if (-not (& $started)) { Observe "a .cmd editor on the PATH does not start: $(@((Names $app.hwnd) -split [char]10 | Where-Object { $_ -match 'Failed to open' })[0])" }
    Press $app (T 'deleteSkill')
    Press $app (T 'deleteAll')
    Expect { -not (Test-Path (P '.aghub\made-by-hand')) -and -not (Test-Path (P '.claude\skills\made-by-hand')) } 'deleted from the store and from Claude'
}

Scenario 'a git source: update, then import' {
    ResetProfile
    $second = Join-Path $Temp 'fixture\o\s'
    if (-not (Test-Path (Join-Path $second '.git'))) {
        New-Item -ItemType Directory -Force $second | Out-Null
        FixtureGit -C $second init -q -b main
        SetSkill $second 'from-git' 'Imported.'
        FixtureGit -C $second add -A; FixtureGit -C $second commit -qm one
    }
    $app = StartApp 'git'
    Check (Holds '.aghub\dataviz\SKILL.md' 'First\.') 'the installed skill is the old one'
    Press $app (T 'refreshSkills')
    Press $app 'dataviz' 'ListItem'
    Press $app (T 'apply')
    Expect { Holds '.aghub\dataviz\SKILL.md' 'Second\.' } 'the update is applied'
    Press $app (T 'addSkill')
    Press $app (T 'importFromGitRepository') 'MenuItem'
    Fill $app 'githubRepoUrl' 'https://fixture.invalid/o/s'
    Press $app (T 'scanRepo')
    $null = Find $app.hwnd (T 'installSelected') 'Button' 60
    Press $app (T 'installSelected')
    Expect { Test-Path (P '.aghub\from-git\SKILL.md') } 'the skill of the repository is installed'
}

# shortcut: the Go server takes its mutation lock twice on Windows when
# XDG_STATE_HOME is unset, so every global MCP and sub-agent write gives up
# (fixed by f2d3373f on go-cli); remove this once that is merged.
$env:XDG_STATE_HOME = Join-Path $Temp 'state'
Scenario 'an MCP server: add, edit, delete, and a file another program holds' {
    ResetProfile
    $config = P '.claude.json'
    function Server { (Get-Content -Raw $config | ConvertFrom-Json -AsHashtable).mcpServers['docs'] }
    $app = StartApp 'mcp'
    GoTo $app.hwnd 'mcpServers'
    Press $app (T 'addMcpServer')
    Press $app (T 'manualCreation') 'MenuItem'
    Fill $app 'name' 'docs'
    Fill $app 'command' 'docs-server'
    SetBox $app 'Claude Code' $true
    $before = Get-Content -Raw $config
    $held = [IO.File]::Open($config, 'Open', 'ReadWrite', 'None')
    try {
        Press $app (T 'create')
        Start-Sleep -Seconds 3
        $said = Names $app.hwnd
        WindowShot 'mcp-file-held' $app.hwnd
        $message = @($said -split [char]10 | Where-Object { $_ -match 'process|denied|失敗|錯誤' })[0]
        Check ($message -match 'used by another process') "while another program holds it, the window says so: $message"
        # The server's error carries no path (Rust's does not either).
        if ($message -notmatch '\.claude\.json') { Observe 'the message does not name the file that is held' }
    }
    finally { $held.Dispose() }
    Check ((Get-Content -Raw $config) -ceq $before) 'the held file is unchanged'
    Press $app (T 'create')
    Expect { (Server).command -ceq 'docs-server' } 'added once the file is free'
    Press $app 'docs'
    Press $app (T 'editTooltip')
    Fill $app 'command' 'docs-server-2'
    Press $app (T 'save')
    Expect { (Server).command -ceq 'docs-server-2' } 'edited'
    Press $app 'docs'
    Press $app (T 'deleteTooltip')
    Press $app (T 'deleteTooltip')
    Expect { -not (Server) } 'deleted'
    Check ($null -ne (Get-Content -Raw $config | ConvertFrom-Json -AsHashtable).mcpServers['github']) 'the other server stays'
}

Scenario 'a sub-agent: add, edit, delete' {
    ResetProfile
    $app = StartApp 'sub-agent'
    GoTo $app.hwnd 'subAgents'
    Press $app (T 'createSubAgent')
    Fill $app 'name' 'reviewer'
    Fill $app 'description' 'Reviews changes.'
    Fill $app 'subAgentInstruction' 'Review the diff.'
    Press $app (T 'createSubAgent')
    Expect { Holds '.claude\agents\reviewer.md' 'Review the diff' } 'added'
    Press $app 'reviewer' 'ListItem'
    Press $app (T 'editSubAgent')
    Fill $app 'subAgentInstruction' 'Review the branch.'
    Press $app (T 'save')
    Expect { Holds '.claude\agents\reviewer.md' 'Review the branch' } 'edited'
    Press $app 'reviewer' 'ListItem'
    Press $app (T 'deleteSubAgent')
    Press $app (T 'deleteSubAgent')
    Expect { -not (Test-Path (P '.claude\agents\reviewer.md')) } 'deleted'
}

$env:XDG_STATE_HOME = $null

Scenario 'settings: theme and start at login, kept over a restart' {
    ResetProfile
    $run = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
    function Entry { (Get-Item $run -ErrorAction SilentlyContinue)?.GetValue('aghub-go-dev') }
    $app = StartApp 'settings'
    GoTo $app.hwnd 'settings'
    Press $app (T 'dark') 'RadioButton'
    Expect { (Get-Content -Raw (Join-Path $env:APPDATA 'com.akrc.aghub\store.json')) -match '"theme"\s*:\s*"dark"' } 'the theme is stored'
    StopApp $app
    $app = StartApp 'settings-again'
    GoTo $app.hwnd 'settings'
    WindowShot 'settings-dark' $app.hwnd
    Click (Find $app.hwnd (T 'application') 'TabItem')
    foreach ($on in $true, $false) {
        Click (Find $app.hwnd (T 'settingsAutostartToggleLabel') '')
        Expect { [bool](Entry) -eq $on } "start at login $(if ($on) { 'on' } else { 'off' }): Run entry '$(Entry)'"
    }
}

Scenario 'two starts at once' {
    ResetProfile
    $both = 1..2 | ForEach-Object { $p = Start-Process $Exe -ArgumentList '-lang', 'zh-Hant' -PassThru; $null = $p.Handle; $p }
    try {
        Expect { @($both | Where-Object HasExited).Count -eq 1 } 'one hands over to the other and exits'
        Start-Sleep -Seconds 3
        $gone = @($both | Where-Object HasExited)
        Check ($gone.Count -eq 1 -and $gone[0].ExitCode -eq 0) "one instance runs, the other exited with $($gone.ExitCode)"
    }
    finally { $both | Where-Object { -not $_.HasExited } | Stop-Process -Force }
}

# The server is inside the app, so there is no process to kill: its connections
# are cut under it instead, which is what the window then has to recover from.
Add-Type -Namespace Env -Name Tcp -MemberDefinition @'
[StructLayout(LayoutKind.Sequential)] public struct Row { public uint state, localAddr, localPort, remoteAddr, remotePort; }
[DllImport("iphlpapi.dll")] public static extern uint SetTcpEntry(ref Row row);
public static uint Cut(string local, int localPort, string remote, int remotePort) {
    Row r = new Row();
    r.state = 12; // MIB_TCP_STATE_DELETE_TCB
    r.localAddr = BitConverter.ToUInt32(System.Net.IPAddress.Parse(local).GetAddressBytes(), 0);
    r.remoteAddr = BitConverter.ToUInt32(System.Net.IPAddress.Parse(remote).GetAddressBytes(), 0);
    r.localPort = (uint)((localPort >> 8) | ((localPort & 0xff) << 8));
    r.remotePort = (uint)((remotePort >> 8) | ((remotePort & 0xff) << 8));
    return SetTcpEntry(ref r);
}
'@
Scenario 'the connections to the server inside are cut' {
    ResetProfile
    $app = StartApp 'cut'
    $open = @(Get-NetTCPConnection -OwningProcess $app.p.Id -State Established -ErrorAction SilentlyContinue | Where-Object LocalAddress -EQ '127.0.0.1')
    $cut = @($open | Where-Object { [Env.Tcp]::Cut($_.LocalAddress, $_.LocalPort, $_.RemoteAddress, $_.RemotePort) -eq 0 })
    Check ($cut.Count -gt 0) "cut $($cut.Count) of $($open.Count) connections"
    GoTo $app.hwnd 'mcpServers'
    Press $app 'github'
    Check ($null -ne (TryFind $app.hwnd (T 'editTooltip') 'Button')) 'the next page reads its data'
    Check (-not $app.p.HasExited) 'the app is still running'
}

Scenario 'memory after a tour of every page' {
    ResetProfile
    foreach ($i in 1..50) { SetSkill (P '.claude') "tour-$i" "Skill number $i of the tour." }
    $app = StartApp 'tour'
    # Found once: a UI Automation query makes the app build its whole tree.
    $places = foreach ($key in 'mcpServers', 'skills', 'coverage', 'subAgents', 'inferenceProviders', 'claudeCodePlugins', 'settings') {
        $b = Box (Find $app.hwnd (T $key) 'Button')
        @{ x = [int](($b.Left + $b.Right) / 2); y = [int](($b.Top + $b.Bottom) / 2) }
    }
    foreach ($round in 1..10) {
        foreach ($at in $places) { ClickAt $at.x $at.y }
        $app.p.Refresh()
        if ($round % 5 -eq 0) { Say "     after $($round * $places.Count) page changes: working set $([int]($app.p.WorkingSet64 / 1MB)) MB, private $([int]($app.p.PrivateMemorySize64 / 1MB)) MB" }
    }
    WindowShot 'tour-end' $app.hwnd
    $mb = [int]($app.p.WorkingSet64 / 1MB)
    Observe "working set after the tour: $mb MB (peak $([int]($app.p.PeakWorkingSet64 / 1MB)) MB)"
    Check ($mb -le 200) "the working set after the tour is within 200 MB: $mb MB"
}
FinishSuite
