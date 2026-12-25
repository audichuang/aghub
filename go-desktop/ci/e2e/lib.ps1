# The end to end harness, dot-sourced by run.ps1 after ../lib.ps1. A scenario
# drives the app only through the screen: it finds things by UI Automation,
# clicks and types with real input, and checks the window, the disk and the
# released CLI. Setting a home up before the app starts is not a driven step.

Add-Type -Namespace Win -Name Nt -MemberDefinition @'
[DllImport("ntdll.dll")] public static extern int NtSuspendProcess(IntPtr process);
[DllImport("ntdll.dll")] public static extern int NtResumeProcess(IntPtr process);
'@

$script:Scenarios = [Collections.Generic.List[object]]::new()
# -Wired: the scenario needs a page this branch does not mount yet, so it runs
# the exe built with wiring/overlay.sh.
# -StateHome: give the backend and the CLI an XDG_STATE_HOME. Without it every
# global MCP or sub-agent write fails on Windows (see the scenario
# mcp-global-write-real-home), and nothing behind such a write could be tested.
function Scenario([string]$Name, [scriptblock]$Body, [switch]$Wired, [switch]$StateHome) {
    $script:Scenarios.Add(@{ Name = $Name; Body = $Body; Wired = [bool]$Wired; StateHome = [bool]$StateHome })
}

# ---- language: scenarios name things in English -------------------------------

function Read-Locale([string]$file) {
    $flat = [Collections.Generic.Dictionary[string, string]]::new([StringComparer]::Ordinal)
    function Add-Keys($node, [string]$prefix) {
        foreach ($key in $node.Keys) {
            if ($node[$key] -is [string]) { $flat[$prefix + $key] = $node[$key] }
            else { Add-Keys $node[$key] "$prefix$key." }
        }
    }
    Add-Keys (Get-Content -Raw -Encoding utf8 $file | ConvertFrom-Json -AsHashtable) ''
    $flat
}

# What the window may call an English interface string; anything else (a skill's
# name) is itself. -Values fills the {{placeholders}}.
function L([string]$English, [hashtable]$Values) {
    $found = @()
    if ($script:Lang -ne 'en') {
        $found = @(foreach ($key in $script:En.Keys) {
                if ($script:En[$key] -ceq $English -and $script:Loc.ContainsKey($key)) { $script:Loc[$key] }
            }) | Select-Object -Unique
    }
    if (-not $found) { $found = @($English) }
    foreach ($text in $found) {
        if ($Values) { foreach ($key in $Values.Keys) { $text = $text.Replace("{{$key}}", [string]$Values[$key]) } }
        $text
    }
}

# The interface string of a dictionary key, in the language of this run.
function K([string]$Key) { $script:Lang -eq 'en' ? $script:En[$Key] : $script:Loc[$Key] }
# A string with placeholders, as a regular expression: digits where a count goes.
function Pattern([string]$English) {
    (@(L $English) | ForEach-Object { [regex]::Escape($_).Replace('\{\{count}}', '\d+') }) -join '|'
}

# ---- the window ---------------------------------------------------------------

# FindAll over a window. When it keeps failing, the tree is walked node by node,
# so that one broken node costs only itself; the failure is reported as a defect.
function Get-Descendants($window, $all) {
    foreach ($try in 1, 2) {
        try { return $window.FindAll([Windows.Automation.TreeScope]::Descendants, $all) }
        catch { $why = "$_"; Start-Sleep -Milliseconds 300 }
    }
    $defect = "$($script:Current): UI Automation FindAll over the window fails ($why), so a screen reader's scan of this view may fail too."
    if (-not ($script:Defects -like "$($script:Current): UI Automation FindAll*")) { $script:Defects.Add($defect) }
    $walker = [Windows.Automation.TreeWalker]::ControlViewWalker
    $todo = [Collections.Generic.Stack[object]]::new()
    $todo.Push($window)
    $seen = 0
    while ($todo.Count -and $seen -lt 2000) {
        $parent = $todo.Pop()
        $children = [Collections.Generic.List[object]]::new()
        try {
            for ($child = $walker.GetFirstChild($parent); $child; $child = $walker.GetNextSibling($child)) {
                $children.Add($child)
                if ($children.Count -gt 500) { break }
            }
        }
        catch { }
        for ($i = $children.Count - 1; $i -ge 0; $i--) { $todo.Push($children[$i]) }
        if ($parent -ne $window) { $seen++; $parent }
    }
}

# Every node of every top level window of the app, so that a native file dialog
# and a native menu are found like anything else.
function Get-Nodes {
    $mine = [Windows.Automation.PropertyCondition]::new(
        [Windows.Automation.AutomationElement]::ProcessIdProperty, $script:App.Id)
    $all = [Windows.Automation.Condition]::TrueCondition
    foreach ($window in [Windows.Automation.AutomationElement]::RootElement.FindAll([Windows.Automation.TreeScope]::Children, $mine)) {
        foreach ($element in @($window) + @(Get-Descendants $window $all)) {
            try {
                $c = $element.Current
                [pscustomobject]@{
                    E = $element; Name = $c.Name; Type = $c.ControlType.ProgrammaticName.Substring(12)
                    Box = $c.BoundingRectangle; Enabled = $c.IsEnabled; Off = $c.IsOffscreen
                }
            }
            catch { } # gone between the two calls
        }
    }
}
function Test-Visible($node) {
    -not $node.Off -and -not $node.Box.IsEmpty -and $node.Box.Width -gt 0 -and $node.Box.Height -gt 0
}
function Get-Value($node) {
    $pattern = $null
    try {
        if ($node.E.TryGetCurrentPattern([Windows.Automation.ValuePattern]::Pattern, [ref]$pattern)) { $pattern.Current.Value }
    }
    catch { }
}

# Visible nodes named one of $Names; a name with * is a wildcard.
function Find-Now([string[]]$Names, [string]$Type) {
    foreach ($node in Get-Nodes) {
        if ($Type -and $node.Type -ne $Type) { continue }
        if (-not (Test-Visible $node)) { continue }
        foreach ($name in $Names) {
            if ($name.Contains('*') ? $node.Name -clike $name : $node.Name -ceq $name) { $node; break }
        }
    }
}

function Find {
    param([string[]]$Names, [string]$Type, [switch]$Last, $Near, [int]$Seconds = 15, [switch]$Optional)
    $clock = [Diagnostics.Stopwatch]::StartNew()
    do {
        $hits = @(Find-Now $Names $Type)
        if ($hits.Count) {
            if ($Near) {
                $y = $Near.Box.Y + $Near.Box.Height / 2
                return $hits | Sort-Object { [Math]::Abs($_.Box.Y + $_.Box.Height / 2 - $y) } | Select-Object -First 1
            }
            return $Last ? $hits[-1] : $hits[0]
        }
        Start-Sleep -Milliseconds 300
    } while ($clock.Elapsed.TotalSeconds -lt $Seconds)
    if (-not $Optional) { throw "not on screen after ${Seconds}s: $($Names -join ' | ') $Type" }
}

function Click-Node($node) {
    if (-not $node.Enabled) { throw "disabled: '$($node.Name)'" }
    Click ([int]($node.Box.X + $node.Box.Width / 2)) ([int]($node.Box.Y + $node.Box.Height / 2))
}

# Clicks what is named so, as soon as it is enabled.
function Press {
    param([string]$Text, [string]$Type, [switch]$Last, $Near, [int]$Seconds = 15, [hashtable]$Values)
    $names = @(L $Text $Values)
    $node = Find $names -Type $Type -Last:$Last -Near $Near -Seconds $Seconds
    if (-not $node.Enabled) {
        $null = Wait-For { (Find $names -Type $Type -Last:$Last -Near $Near -Seconds 1).Enabled } "'$Text' to be enabled"
        $node = Find $names -Type $Type -Last:$Last -Near $Near
    }
    Click-Node $node
}

# The wheel over a node until what is wanted shows.
function Add-Defect([string]$What) {
    if (-not $script:Defects.Contains($What)) { $script:Defects.Add($What) }
}
# A check that ran and failed on a known defect this app cannot fix. It does not
# fail the job, so its scenario is reported as PARTIAL, not ok, and the check is
# listed under "not covered" with the reason.
function Add-KnownFailure([string]$Check, [string]$Why) {
    if (-not $script:Partial.Contains($Check)) { $script:Partial.Add($Check) }
    $line = "$Check - FAILS today: $Why"
    if (-not $script:NotCovered.Contains($line)) { $script:NotCovered.Add($line) }
    Say "     KNOWN FAILURE: $line"
}

# -Above: a button under the scrolled area, so that what the area still cuts off
# does not count as shown.
function Scroll-To([string]$Text, [string]$Over, [string]$Type, [string]$Above) {
    $names = @(L $Text)
    $area = Find @(L $Over) -Seconds 5 # once: it may scroll away
    foreach ($try in 1..25) {
        $node = Find $names -Type $Type -Seconds 1 -Optional
        $floor = $Above ? (Find @(L $Above) -Type Button -Last).Box.Y - 16 : [double]::MaxValue
        if ($node -and ($node.Box.Y + $node.Box.Height) -le $floor) { return $node }
        [void][Win.Api]::SetCursorPos([int]($area.Box.X + $area.Box.Width / 2), [int]($area.Box.Y + $area.Box.Height / 2))
        [Win.Api]::mouse_event(0x0800, 0, 0, -360, [IntPtr]::Zero)
        Start-Sleep -Milliseconds 400
    }
    throw "scrolled '$Over' without finding '$Text'"
}

function Send([string]$keys) {
    [Windows.Forms.SendKeys]::SendWait($keys)
    Start-Sleep -Milliseconds 300
}
function Type-Text([string]$text) {
    Send (($text -replace '([+^%~(){}\[\]])', '{$1}') -replace "`r?`n", '{ENTER}')
}
# Replaces what a field holds, by clicking it and typing.
function Fill([string]$Field, [string]$Text, [switch]$Last, [string]$Type = 'Edit') {
    foreach ($try in 1..3) {
        Press $Field -Type $Type -Last:$Last
        Send '^a'
        if ($Text) { Type-Text $Text } else { Send '{DEL}' }
        # A panel still sliding in takes the click somewhere else.
        $value = Get-Value (Find @(L $Field) -Type $Type -Last:$Last)
        if ($null -eq $value -or $value -ceq $Text) { return }
        Say "     '$Field' holds '$value' after typing, again"
    }
    throw "'$Field' does not take the text"
}

# The state of a checkbox, switch, radio or selectable row, $null without one.
function Get-Checked($node) {
    $pattern = $null
    if ($node.E.TryGetCurrentPattern([Windows.Automation.TogglePattern]::Pattern, [ref]$pattern)) {
        return $pattern.Current.ToggleState -eq [Windows.Automation.ToggleState]::On
    }
    if ($node.E.TryGetCurrentPattern([Windows.Automation.SelectionItemPattern]::Pattern, [ref]$pattern)) {
        return $pattern.Current.IsSelected
    }
}
function Set-Check([string]$Text, [bool]$Want) {
    $names = @(L $Text)
    $null = Find $names
    # The name can be on screen before the control that carries the state is.
    $node = Wait-For { @(Find-Now $names | Where-Object { $null -ne (Get-Checked $_) })[-1] } "'$Text' to have a checked state"
    if ((Get-Checked $node) -ne $Want) {
        if (-not $node.Enabled) { # a dialog still reading what it offers
            $node = Wait-For { @(Find-Now $names | Where-Object { $null -ne (Get-Checked $_) -and $_.Enabled })[-1] } "'$Text' to be enabled"
        }
        Click-Node $node
        $null = Wait-For { (Get-Checked @(Find-Now $names | Where-Object { $null -ne (Get-Checked $_) })[-1]) -eq $Want } "'$Text' checked=$Want"
    }
}

function Get-ScreenText {
    (Get-Nodes | Where-Object { Test-Visible $_ } | ForEach-Object { $_.Name; Get-Value $_ }) -join "`n"
}
function Wait-For([scriptblock]$Test, [string]$What, [int]$Seconds = 20) {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $last = $null
    do {
        try { $value = & $Test; if ($value) { return $value } }
        catch { $last = $_ }
        Start-Sleep -Milliseconds 300
    } while ($clock.Elapsed.TotalSeconds -lt $Seconds)
    throw "timed out after ${Seconds}s waiting for $What $last"
}
function Expect([string]$Text, [int]$Seconds = 20, [hashtable]$Values) {
    $null = Find @(L $Text $Values) -Seconds $Seconds
}
# Text anywhere in the window, as a regular expression.
function Expect-Match([string]$Pattern, [int]$Seconds = 20) {
    $null = Wait-For { (Get-ScreenText) -match $Pattern } "text matching '$Pattern'" $Seconds
}
function Expect-Gone([string]$Text, [int]$Seconds = 20, [string]$Type) {
    $names = @(L $Text)
    $null = Wait-For { @(Find-Now $names $Type).Count -eq 0 } "'$Text' to go" $Seconds
}

function Expect-Responsive {
    if ($script:App.HasExited) { throw "the app exited with $($script:App.ExitCode)" }
    if ([Win.Api]::IsHungAppWindow($script:Hwnd)) { throw 'the window is hung' }
    $result = [IntPtr]::Zero
    if ([Win.Api]::SendMessageTimeout($script:Hwnd, 0, [IntPtr]::Zero, [IntPtr]::Zero, 2, 3000, [ref]$result) -eq [IntPtr]::Zero) {
        throw 'the window does not answer a message within 3 s'
    }
    $job = Start-ThreadJob -ArgumentList $script:Hwnd {
        param($hwnd)
        [Windows.Automation.AutomationElement]::FromHandle($hwnd).FindAll(
            [Windows.Automation.TreeScope]::Descendants, [Windows.Automation.Condition]::TrueCondition).Count
    }
    if (-not (Wait-Job $job -Timeout 10)) { throw 'UI Automation did not answer within 10 s' }
    Remove-Job $job -Force
}

# A picture in the middle of a step, where what it claims does not last to the
# step's own picture.
function Snap([string]$Label) {
    Shot ('{0}-{1:d2}a-{2}' -f $script:Current, $script:StepNo, $Label) (ScreenRect)
}

# A step: what it does and checks, then a numbered picture.
function Step([string]$What, [scriptblock]$Body) {
    $script:StepNo++
    $script:StepName = $What
    . $Body
    Expect-Responsive
    $slug = ($What -replace '[^\w]+', '-').Trim('-')
    if ($slug.Length -gt 40) { $slug = $slug.Substring(0, 40) }
    Shot ('{0}-{1:d2}-{2}' -f $script:Current, $script:StepNo, $slug) (ScreenRect)
    Say "  ok   $What"
}

# ---- disk ---------------------------------------------------------------------

function P([string]$rel) { [IO.Path]::GetFullPath((Join-Path $script:HomeDir $rel)) }
function Write-Text([string]$rel, [string]$text) {
    $path = P $rel
    $null = [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($path))
    [IO.File]::WriteAllText($path, $text)
}
function Read-Text([string]$rel) { [IO.File]::ReadAllText((P $rel)) }
function Read-Json([string]$rel) { Read-Text $rel | ConvertFrom-Json -AsHashtable }
function New-Skill([string]$dir, [string]$name, [string]$description = "Seeded $name skill.") {
    Write-Text "$dir/SKILL.md" "---`nname: $name`ndescription: $description`n---`n`n# $name`n"
}
function New-Link([string]$rel, [string]$targetRel) {
    $null = [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName((P $rel)))
    $null = New-Item -ItemType SymbolicLink -Path (P $rel) -Target (P $targetRel)
}
# A skill in the store, granted to the agents whose skills folders are given.
function New-Granted([string]$name, [string[]]$dirs = @('.claude/skills'), [string]$description = "Seeded $name skill.", [string]$Folder = $name) {
    New-Skill ".aghub/$Folder" $name $description
    foreach ($dir in $dirs) { New-Link "$dir/$Folder" ".aghub/$Folder" }
}
function Get-Entry([string]$rel) { Get-Item -LiteralPath (P $rel) -Force -ErrorAction SilentlyContinue }
function Expect-Link([string]$rel, [string]$targetRel, [int]$Seconds = 20) {
    $want = P $targetRel
    $null = Wait-For {
        $item = Get-Entry $rel
        $item -and $item.LinkTarget -and
        [IO.Path]::GetFullPath($item.LinkTarget, [IO.Path]::GetDirectoryName($item.FullName)).TrimEnd('\') -eq $want
    } "$rel to link to $targetRel (is: $((Get-Entry $rel)?.LinkTarget))" $Seconds
}
function Expect-File([string]$rel, [string]$Pattern, [int]$Seconds = 20) {
    $null = Wait-For {
        (Test-Path -LiteralPath (P $rel)) -and (-not $Pattern -or (Read-Text $rel) -cmatch $Pattern)
    } "$rel to hold '$Pattern'" $Seconds
}
function Expect-Missing([string]$rel, [int]$Seconds = 20) {
    $null = Wait-For { $null -eq (Get-Entry $rel) } "$rel to be gone" $Seconds
}

# Every entry of the home but AppData and the fake tools: a file's hash, a link's
# target.
function Get-Snapshot {
    $map = [Collections.Generic.Dictionary[string, string]]::new()
    $todo = [Collections.Generic.Stack[string]]::new()
    $todo.Push($script:HomeDir)
    while ($todo.Count) {
        foreach ($item in Get-ChildItem -LiteralPath $todo.Pop() -Force) {
            $rel = $item.FullName.Substring($script:HomeDir.Length + 1).Replace('\', '/')
            # OneDrive: Windows 11 writes it into a profile by itself.
            if ($rel -in 'AppData', 'bin', 'OneDrive') { continue }
            if ($item.LinkTarget) { $map[$rel] = "-> $($item.LinkTarget)" }
            elseif ($item.PSIsContainer) { $map[$rel] = 'dir'; $todo.Push($item.FullName) }
            else { $map[$rel] = (Get-FileHash -LiteralPath $item.FullName).Hash }
        }
    }
    $map
}
# Nothing but what matches one of $Except differs from $Before, byte for byte.
function Expect-Unchanged($Before, [string[]]$Except = @()) {
    $after = Get-Snapshot
    $changed = @(@($Before.Keys) + @($after.Keys) | Sort-Object -Unique | Where-Object {
            $path = $_
            $Before[$path] -cne $after[$path] -and -not ($Except | Where-Object { $path -like $_ })
        })
    if ($changed) { throw "changed on disk and should not have: $($changed -join ', ')" }
}

# ---- the released CLI, for a second opinion ------------------------------------

function Invoke-Cli { # not "Cli": that is a built in alias of Clear-Item
    $errors = Join-Path $script:Out 'cli.err.log'
    $out = & $env:AGHUB_E2E_CLI @args --json 2>$errors
    if ($LASTEXITCODE -ne 0) { throw "aghub-cli $args exit ${LASTEXITCODE}: $out $(Get-Content -Raw $errors)" }
    ($out -join "`n") | ConvertFrom-Json
}
function Expect-Cli([string]$Agent, [string]$Resource, [string]$Name, [bool]$There = $true) {
    $names = @(Invoke-Cli -g -a $Agent get $Resource | ForEach-Object { $_.name })
    if (($names -ccontains $Name) -ne $There) {
        throw "aghub-cli lists $Resource of $Agent as [$($names -join ', ')], '$Name' there should be $There"
    }
}

# ---- home, backend, app -------------------------------------------------------

# Rust reads the profile folder, not USERPROFILE, so a fresh home is the
# runner account's profile path pointed elsewhere, restored after the run.
$script:ProfileKey = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\' +
[Security.Principal.WindowsIdentity]::GetCurrent().User.Value

function Set-Home([string]$dir) {
    $script:HomeDir = $dir
    $null = [IO.Directory]::CreateDirectory("$dir\AppData\Roaming\aghub")
    $null = [IO.Directory]::CreateDirectory("$dir\AppData\Local\Temp")
    # Without them a file dialog opens on "Location is not available".
    foreach ($folder in 'Desktop', 'Documents', 'Downloads') { $null = [IO.Directory]::CreateDirectory("$dir\$folder") }
    Set-ItemProperty -LiteralPath $script:ProfileKey ProfileImagePath $dir
    Remove-Item Env:XDG_STATE_HOME -ErrorAction SilentlyContinue # see -StateHome
    $env:USERPROFILE = $env:HOME = $dir
    $env:HOMEDRIVE = Split-Path -Qualifier $dir
    $env:HOMEPATH = Split-Path -NoQualifier $dir
    $env:APPDATA = "$dir\AppData\Roaming"
    $env:LOCALAPPDATA = "$dir\AppData\Local"
    $env:AGHUB_DATA_DIR = "$dir\AppData\Roaming\aghub"
    $env:PATH = "$dir\bin;$script:Path0"
    # An agent counts as installed when its command is on PATH.
    foreach ($tool in 'claude', 'codex', 'gemini', 'opencode', 'cursor') { Write-Text "bin/$tool.cmd" "@exit /b 0`r`n" }
}
# The app's preferences. Without -Fresh the welcome and the tours are done.
function Set-Prefs([hashtable]$More = @{}, [switch]$Fresh) {
    $prefs = @{ version = 7; theme = $script:ThemeName; language = $script:Lang -eq 'en' ? 'en' : 'zh-TW' }
    if (-not $Fresh) {
        $prefs.onboardingProgress = @{ hasSeenWelcome = $true; completedTours = @{ productMap = $true; projectWorkflow = $true } }
    }
    foreach ($key in $More.Keys) { $prefs[$key] = $More[$key] }
    Write-Text 'AppData/Roaming/com.akrc.aghub/store.json' ($prefs | ConvertTo-Json -Depth 8)
}
function Read-Prefs { Read-Json 'AppData/Roaming/com.akrc.aghub/store.json' }

function Start-Backend([int]$Port = 0) {
    $script:BackendNo++
    $log = Join-Path $script:Out "$($script:Current).backend$($script:BackendNo).log"
    $script:Api = Start-Process $env:AGHUB_E2E_API -ArgumentList '--port', $Port -PassThru -NoNewWindow `
        -RedirectStandardOutput $log -RedirectStandardError "$log.err"
    $script:Port = Wait-For {
        if ((Get-Content -Raw $log) -match 'AGHUB_API_PORT=(\d+)') { [int]$Matches[1] }
    } 'the backend to print its port' 30
}
function Stop-Backend {
    if ($script:Api -and -not $script:Api.HasExited) { $script:Api.Kill(); $null = $script:Api.WaitForExit(10000) }
}
function Suspend-Backend { [void][Win.Nt]::NtSuspendProcess($script:Api.Handle) }
function Resume-Backend { [void][Win.Nt]::NtResumeProcess($script:Api.Handle) }

function Start-App([string]$Until = 'Skills') {
    $exe = Join-Path $script:Bin ($script:Wired ? $script:WiredExe : 'aghub.exe')
    $run = "$($script:Current).app"
    Remove-Item (Join-Path $script:RealAppData 'aghub-go-dev\window-state.json') -ErrorAction SilentlyContinue
    $script:App = Start-Process $exe -ArgumentList '-api', "http://127.0.0.1:$($script:Port)/api/v1" -PassThru `
        -RedirectStandardOutput (Join-Path $script:Out "$run.stdout.log") -RedirectStandardError (Join-Path $script:Out "$run.stderr.log")
    $null = $script:App.Handle
    $script:Hwnd = Wait-For { $h = [Win.Api]::Find($script:App.Id, 'MyGoWindow'); if ($h -ne [IntPtr]::Zero) { $h } } 'the window' 40
    # Above the runner's console, and tall enough that little needs scrolling.
    [void][Win.Api]::SetWindowPos($script:Hwnd, [IntPtr](-1), 0, 0, 1400, 960, 0x40)
    [void][Win.Api]::SetForegroundWindow($script:Hwnd)
    if ($Until) { $null = Find @(L $Until) -Seconds 40 }
    Start-Sleep -Seconds 1
    $script:App.Refresh()
    $script:MemoryStart = [int]($script:App.WorkingSet64 / 1MB)
}
function Stop-App {
    if ($script:App -and -not $script:App.HasExited) { $script:App.Kill(); $null = $script:App.WaitForExit(10000) }
}
function Boot {
    Start-Backend
    Start-App
}

# The native arm64 app is started first. Where UI Automation gives its elements
# no rectangle a mouse has nowhere to click, so the scenarios then run on the
# amd64 build under emulation, and the run says so.
function Select-ArmBuild {
    $script:Current = 'arm64-native'
    $script:Wired = $false
    $script:BackendNo = 0
    try {
        Set-Home (Join-Path $script:Root $script:Current)
        Set-Prefs
        Start-Backend
        Start-App ''
        # The first logon Start menu can still be over the window: a click on
        # the title bar closes it, so that it cannot be what is measured.
        Start-Sleep -Seconds 3
        Click 600 16
        [void][Win.Api]::SetForegroundWindow($script:Hwnd)
        $names = @(L 'Skills')
        $entry = { Get-Nodes | Where-Object { $_.Type -eq 'Button' -and $_.Name -cin $names } | Select-Object -First 1 }
        $skills = Wait-For $entry 'the native arm64 app to name its Skills entry' 40
        $placed = try { Wait-For { $now = & $entry; if ($now.Box.Width -gt 0) { $now } } 'a rectangle' 20 } catch { $null }
        Shot 'arm64-native' (ScreenRect)
        Stop-App
        if ($placed) { Say "ok arm64-native: the elements have rectangles ('Skills' at $($placed.Box))"; return }
        Say "     arm64-native: 'Skills' is at $($skills.Box)"
        Add-Defect 'Native arm64 build: UI Automation gives the elements of the window empty rectangles (MyGo v1.0.0-beta.15), so a screen reader or UI tool cannot locate them. Screenshot arm64-native.png.'
        $script:ArmEmulated = $true
        foreach ($exe in 'aghub', 'aghub-wired') {
            $x64 = Join-Path $script:Bin "$exe-x64.exe"
            if (Test-Path $x64) { Copy-Item $x64 (Join-Path $script:Bin "$exe.exe") -Force }
        }
    }
    finally {
        Stop-App
        Stop-Backend
        Restore-Account
    }
}

# ---- what a failure leaves behind ---------------------------------------------

function Save-Diagnostics {
    $dir = Join-Path $script:Out "fail-$($script:Current)"
    $null = New-Item -ItemType Directory -Force $dir
    try { Shot "fail-$($script:Current)/screen" (ScreenRect) } catch { Say "     no screenshot: $_" }
    try {
        if ($script:App -and -not $script:App.HasExited) {
            Get-Nodes | ForEach-Object {
                "{0} '{1}' = '{2}' @{3}{4}{5}" -f $_.Type, $_.Name, (Get-Value $_), $_.Box, ($_.Enabled ? '' : ' disabled'), ($_.Off ? ' offscreen' : '')
            } | Set-Content (Join-Path $dir 'tree.txt') -Encoding utf8
        }
        else { Say '     the app is not running' }
    }
    catch { Say "     no UI Automation tree: $_" }
    Get-ChildItem -LiteralPath $script:HomeDir -Recurse -Force -ErrorAction SilentlyContinue |
        Where-Object { $_.FullName -notmatch '\\AppData\\Local\\' } |
        ForEach-Object { "$($_.FullName) $($_.LinkType) $($_.LinkTarget) $($_.PSIsContainer ? '' : $_.Length)" } |
        Set-Content (Join-Path $dir 'home.txt') -Encoding utf8
    Copy-Item (Join-Path $script:RealAppData 'aghub-go-dev\logs\aghub.log') $dir -ErrorAction SilentlyContinue
    Copy-Item -LiteralPath (P 'bin/calls.log') $dir -ErrorAction SilentlyContinue
}

# Under emulation the number is not the app's own, so it is only recorded.
function Assert-Budget([int]$Mb) {
    if ($Mb -gt 200 -and -not $script:ArmEmulated) { throw "working set $Mb MB is over the 200 MB budget" }
}

function Invoke-Scenario($scenario) {
    $script:Current = $scenario.Name
    $script:Wired = $scenario.Wired
    $script:StepNo = 0
    $script:BackendNo = 0
    $script:App = $script:Api = $null
    $script:Partial = [Collections.Generic.List[string]]::new()
    $clock = [Diagnostics.Stopwatch]::StartNew()
    Say "== $($script:Current)$($script:Wired ? " (on $($script:WiredExe))" : '')"
    try {
        Set-Home (Join-Path $script:Root "$($script:Current)")
        if ($scenario.StateHome) { $env:XDG_STATE_HOME = "$script:HomeDir\.state" }
        Set-Prefs
        & $scenario.Body
        # An app that asks the backend again and again would pass every check.
        $asked = @(Select-String -Path (Join-Path $script:Out "$($script:Current).backend*.log") -SimpleMatch 'api request started').Count
        if ($asked -gt 1000) { throw "the app made $asked requests of the backend" }
        if ($script:App -and -not $script:App.HasExited) {
            $script:App.Refresh()
            $end = [int]($script:App.WorkingSet64 / 1MB)
            $script:Memory.Add("| $($script:Current) | $($script:MemoryStart) | $end |")
            Assert-Budget $end
        }
        $verdict = $script:Partial.Count ? "PARTIAL $($script:Current) (known failure: $($script:Partial -join '; '))" : "ok $($script:Current)"
        Say "$verdict in $([int]$clock.Elapsed.TotalSeconds)s"
    }
    catch {
        $line = "FAIL $($script:Current) at step '$($script:StepName)': $_ (line $($_.InvocationInfo.ScriptLineNumber) of $(Split-Path -Leaf "$($_.InvocationInfo.ScriptName)"))"
        Say $line
        Say $_.ScriptStackTrace
        $script:failed.Add($line)
        Save-Diagnostics
    }
    finally {
        $script:StepName = ''
        Stop-App
        Stop-Backend
        Get-Process aghub, aghub-wired -ErrorAction SilentlyContinue | Stop-Process -Force
    }
}
