# What a screen reader and a keyboard get, on every page and dialog of the built
# exe: the UI Automation rules of a scan (names, roles, patterns), a Tab walk
# that visits everything and comes round with visible focus, Esc closing dialogs
# and focus returning, then high contrast and 200% text.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Out)
. "$PSScriptRoot/lib.ps1"
StartSuite 'a11y'

# The same from the few lines of ci/upstream/arm64rect, on an ARM processor:
# that it is MyGo's doing, not the app's.
if ($env:RUNNER_ARCH -eq 'ARM64') { Scenario 'the rectangle of a button of a minimal MyGo window' {
    $p = Start-Process (Join-Path $Bin 'arm64rect.exe') -PassThru
    try {
        $hwnd = MainWindow $p.Id
        Start-Sleep -Seconds 2
        $button = Find $hwnd 'where am I' 'Button'
        Observe "arm64rect.exe ($(Split-Path -Leaf $Bin)): its window is $(Describe (WindowRect $hwnd)), its button $(Describe (Box $button))"
        Check $true 'the minimal window was read'
    }
    finally { $p.Kill() }
} }

$needName = 'Button', 'CheckBox', 'RadioButton', 'ComboBox', 'Edit', 'Hyperlink', 'ListItem', 'MenuItem',
'SplitButton', 'TabItem', 'TreeItem', 'Slider', 'Spinner', 'DataItem', 'Tab'
$needInvoke = 'Button', 'SplitButton', 'Hyperlink', 'MenuItem'
# Reached by the arrow keys of their group, as in the browser.
$arrowed = 'ListItem', 'RadioButton', 'TabItem', 'TreeItem', 'DataItem', 'MenuItem'

function ScanTree($elements, [string]$where) {
    $findings = [ordered]@{}
    $count = 0
    foreach ($e in $elements) {
        try {
            $c = $e.Current
            $count++
            if ($c.IsOffscreen) { continue }
            $type = TypeOf $e
            $named = ($c.Name -and $c.Name.Trim()) -or $c.LabeledBy
            $at = Describe (Box $e)
            if ($needName -contains $type -and -not $named) { $findings["unnamed-control $type at $at"] = $true }
            elseif ($c.IsKeyboardFocusable -and -not $named -and $type -ne 'Window') { $findings["unnamed-focusable $type at $at"] = $true }
            if ($c.IsKeyboardFocusable -and -not $c.IsControlElement) { $findings["focusable-not-control $type '$($c.Name)'"] = $true }
            if ($needInvoke -contains $type -and $c.IsEnabled) {
                $patterns = ($e.GetSupportedPatterns() | ForEach-Object { $_.ProgrammaticName }) -join ' '
                if ($patterns -notmatch 'Invoke|Toggle|ExpandCollapse|SelectionItem') { $findings["no-invoke $type '$($c.Name)'"] = $true }
            }
        }
        catch [Windows.Automation.ElementNotAvailableException] { }
    }
    Say "     $where scanned $count elements"
    Check ($count -gt 0 -and $findings.Count -eq 0) "$where - names, roles and actions: $(if ($findings.Count) { $findings.Keys -join '; ' } else { 'clean' })"
}

function InList($e) {
    $walker = [Windows.Automation.TreeWalker]::ControlViewWalker
    $p = $walker.GetParent($e)
    while ($p) {
        if ('List', 'ListItem', 'Menu', 'Tab', 'DataGrid' -contains (TypeOf $p)) { return $true }
        $p = $walker.GetParent($p)
    }
    $false
}

# Presses Tab until focus is back at the first stop. $inside, when given, holds
# the ids focus must stay in, those of a dialog.
function TabWalk($app, [string]$where, $inside) {
    $hwnd = $app.hwnd
    $known = @{}
    foreach ($e in (UiaAll $hwnd)) { $known[(Id $e)] = $true }
    $s = [Env.Win]::GetDpiForWindow($hwnd) / 96
    $problems = [Collections.Generic.List[string]]::new()
    $visited = @{}
    $stops = [Collections.Generic.List[string]]::new()
    $first = $null; $cycle = 0
    $before = Grab (FrameRect $hwnd)
    foreach ($n in 1..250) {
        KeyTap 0x09 350
        $f = Focused
        if ($n -eq 1 -and $f -and $f.Current.ProcessId -ne $app.p.Id -and [Env.Win]::GetForegroundWindow() -ne $hwnd) {
            # Windows Search opened in between and took the key.
            Front $hwnd
            KeyTap 0x09 350
            $f = Focused
        }
        $now = Grab (FrameRect $hwnd)
        if (-not $f) { $problems.Add("Tab $n focused nothing"); break }
        if ($f.Current.ProcessId -ne $app.p.Id) { $problems.Add("Tab $n left the app: $(Label $f)"); break }
        $id = Id $f
        $stops.Add((Label $f))
        if ($id -eq $first) { $cycle = $n; break }
        if (-not $first) { $first = $id }
        $visited[$id] = $true
        if (-not $known[$id]) {
            foreach ($e in (UiaAll $hwnd)) { $known[(Id $e)] = $true }
            if (-not $known[$id]) { $problems.Add("Tab $n focused an element that is not in the tree: $(Label $f)") }
        }
        if ($inside -and -not $inside[$id]) { $problems.Add("Tab $n left the dialog: $(Label $f)") }
        if (-not $f.Current.Name.Trim()) { $problems.Add("Tab $n focused an element without a name: $(Label $f) at $(Describe (Box $f))") }
        # The element's picture must differ from the stop before, where it was not focused.
        $b = Box $f
        $frame = FrameRect $hwnd
        $l = [Math]::Max(0, $b.Left - $frame.Left - 5 * $s); $t = [Math]::Max(0, $b.Top - $frame.Top - 5 * $s)
        $r = [Math]::Min($now.Width, $b.Right - $frame.Left + 5 * $s); $bt = [Math]::Min($now.Height, $b.Bottom - $frame.Top + 5 * $s)
        if ($r - $l -gt 2 -and $bt - $t -gt 2 -and $before.Size -eq $now.Size) {
            $area = [Drawing.Rectangle]::new([int]$l, [int]$t, [int]($r - $l), [int]($bt - $t))
            $x = $before.Clone($area, $before.PixelFormat); $y = $now.Clone($area, $now.PixelFormat)
            if ((PictureDiff $x $y).Count -lt 8) {
                $problems.Add("focus is not visible on $(Label $f)")
                $now.Save((Join-Path $Out "$($where -replace '\W', '-')-invisible-$n.png"))
            }
            $x.Dispose(); $y.Dispose()
        }
        $before.Dispose()
        $before = $now
    }
    $before.Dispose()
    if (-not $cycle) { $problems.Add("focus never came back to the first stop in $($stops.Count) presses") }
    $missed = @{}
    foreach ($e in (UiaAll $hwnd)) {
        $c = $e.Current
        if (-not $c.IsKeyboardFocusable -or -not $c.IsEnabled -or $c.IsOffscreen) { continue }
        if ($visited[(Id $e)] -or ($inside -and -not $inside[(Id $e)])) { continue }
        if ($arrowed -contains (TypeOf $e) -or (InList $e)) { continue }
        if ((TypeOf $e) -eq 'MenuBar') { continue } # Windows' own, in the title bar: Alt+Space opens it
        # A box that holds stops, as a dialog itself, takes focus without
        # being one, as in the browser.
        if ('Pane', 'Group', 'Window' -contains (TypeOf $e) -and ($e.FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.Condition]::TrueCondition) | Where-Object { $visited[(Id $_)] })) { continue }
        $missed[(Label $e)] = $true
    }
    if ($missed.Count) { $problems.Add("Tab never reached: $($missed.Keys -join ', ')") }
    Say "     $where Tab order: $($stops -join ' > ')"
    Check ($problems.Count -eq 0) "$where - Tab walk ($($visited.Count) stops): $(if ($problems.Count) { @($problems | Select-Object -Unique) -join '; ' } else { 'clean' })"
}

# What a screen reader does to press a control, whichever way it offers.
function Invoke($e) {
    $p = $null
    if ($e.TryGetCurrentPattern([Windows.Automation.InvokePattern]::Pattern, [ref]$p)) { $p.Invoke() }
    elseif ($e.TryGetCurrentPattern([Windows.Automation.TogglePattern]::Pattern, [ref]$p)) { $p.Toggle() }
    elseif ($e.TryGetCurrentPattern([Windows.Automation.ExpandCollapsePattern]::Pattern, [ref]$p)) { $p.Expand() }
    else { throw "$(Label $e) cannot be invoked" }
    Start-Sleep -Milliseconds 800
}

# Sidebar item, then the tab of the settings page.
function OpenPage($hwnd, $page) {
    GoTo $hwnd $page.nav
    if ($page.tab) { Click (Find $hwnd (T $page.tab) 'TabItem'); Settle $hwnd }
}

$pages = @(
    @{ id = 'skills'; nav = 'skills' }
    @{ id = 'mcp'; nav = 'mcpServers' }
    @{ id = 'inference'; nav = 'inferenceProviders' }
    @{ id = 'coverage'; nav = 'coverage' }
    @{ id = 'skills-sh'; nav = 'skillsSh' }
    @{ id = 'sub-agents'; nav = 'subAgents' }
    @{ id = 'plugins'; nav = 'claudeCodePlugins' }
    @{ id = 'settings-appearance'; nav = 'settings' }
    @{ id = 'settings-agents'; nav = 'settings'; tab = 'agentManagement' }
    @{ id = 'settings-integrations'; nav = 'settings'; tab = 'integrations' }
    @{ id = 'settings-logs'; nav = 'settings'; tab = 'logs' }
    @{ id = 'settings-about'; nav = 'settings'; tab = 'application' }
)

# open: the button, by its string's key or, with name, by its text. select: a
# row to choose first. alert: an alert dialog, which Esc leaves open, as
# HeroUI's do; its Cancel closes it.
$dialogs = @(
    @{ id = 'tags'; nav = 'skills'; open = 'manageTags' }
    @{ id = 'delete-skill'; nav = 'skills'; open = 'deleteSkill' }
    @{ id = 'skill-agents'; nav = 'skills'; open = 'manageAgents' }
    @{ id = 'skill-copy'; nav = 'skills'; open = 'transfer' }
    @{ id = 'skill-sync'; nav = 'skills'; open = 'syncFromSource' }
    @{ id = 'skill-add-menu'; nav = 'skills'; open = 'addSkill' }
    @{ id = 'mcp-add-menu'; nav = 'mcpServers'; open = 'addMcpServer' }
    @{ id = 'mcp-delete'; nav = 'mcpServers'; open = 'deleteTooltip' }
    @{ id = 'mcp-copy'; nav = 'mcpServers'; open = 'transfer' }
    @{ id = 'mcp-agents'; nav = 'mcpServers'; open = 'addToAgent' }
    @{ id = 'subagent-delete'; nav = 'subAgents'; select = 'code-reviewer'; open = 'deleteSubAgent' }
    @{ id = 'subagent-copy'; nav = 'subAgents'; select = 'code-reviewer'; open = 'transfer' }
    @{ id = 'subagent-agents'; nav = 'subAgents'; select = 'code-reviewer'; open = 'addToAgent' }
    @{ id = 'log-rotation'; nav = 'settings'; tab = 'logs'; open = 'logRotationSettings' }
    @{ id = 'clear-logs'; nav = 'settings'; tab = 'logs'; open = 'clearLogs'; alert = $true }
    @{ id = 'add-credential'; nav = 'settings'; tab = 'integrations'; open = 'createCredential' }
    @{ id = 'add-project'; nav = 'skills'; open = 'addProject' }
)

foreach ($page in $pages) {
    Scenario "page $($page.id)" {
        ResetProfile
        $app = StartApp "page-$($page.id)"
        OpenPage $app.hwnd $page
        WindowShot "page-$($page.id)" $app.hwnd
        ScanTree (UiaAll $app.hwnd) $page.id
        TabWalk $app $page.id
    }
}

Scenario 'welcome dialog of the first run' {
    ResetProfile -FirstRun
    $app = StartApp 'welcome'
    Check ($null -ne (TryFind $app.hwnd (T 'onboardingWizardTitle') '')) 'welcome - it opens on a first run'
    WindowShot 'dialog-welcome' $app.hwnd
    ScanTree (UiaAll $app.hwnd) 'welcome dialog'
    TabWalk $app 'welcome dialog'
    KeyTap 0x1B 1000
    Check ($null -eq (TryFind $app.hwnd (T 'onboardingWizardTitle') '')) 'welcome - Esc closes it'
}

foreach ($d in $dialogs) {
    Scenario "dialog $($d.id)" {
        ResetProfile
        $app = StartApp "dialog-$($d.id)"
        OpenPage $app.hwnd $d
        if ($d.select) { Click (Find $app.hwnd $d.select 'ListItem'); Settle $app.hwnd }
        $name = if ($d.name) { $d.name } else { T $d.open }
        $opener = Find $app.hwnd $name 'Button'
        $opened = Id $opener
        $before = @{}
        foreach ($e in (UiaAll $app.hwnd)) { $before[(Id $e)] = $true }
        $opener.SetFocus()
        Start-Sleep -Milliseconds 500
        KeyTap 0x0D 800
        # A tooltip under a resting pointer would take the first Esc.
        [Env.Win]::Move(2, 2)
        Settle $app.hwnd
        $new = @(UiaAll $app.hwnd | Where-Object { -not $before[(Id $_)] })
        if ($new.Count -lt 2) { throw "Enter on '$name' opened nothing" }
        Check $true "$($d.id) - Enter opens it ($($new.Count) elements)"
        WindowShot "dialog-$($d.id)" $app.hwnd
        ScanTree $new "$($d.id) dialog"
        $inside = @{}
        foreach ($e in $new) { $inside[(Id $e)] = $true }
        # A menu moves focus by the arrow keys, and Tab closes it.
        if ($d.id -notlike '*-menu') { TabWalk $app "$($d.id) dialog" $inside }
        KeyTap 0x1B 1000
        $left = @(UiaAll $app.hwnd | Where-Object { $inside[(Id $_)] -and $_.Current.IsKeyboardFocusable })
        if ($d.alert) {
            Check ($left.Count -gt 0) "$($d.id) - Esc leaves the alert dialog open"
            Click (Find $app.hwnd (T 'cancel') 'Button')
            Start-Sleep -Seconds 1
            $left = @(UiaAll $app.hwnd | Where-Object { $inside[(Id $_)] -and $_.Current.IsKeyboardFocusable })
            Check ($left.Count -eq 0) "$($d.id) - Cancel closes it ($($left.Count) focusable elements left)"
        }
        else { Check ($left.Count -eq 0) "$($d.id) - Esc closes it ($($left.Count) focusable elements left)" }
        $now = Focused
        Check ((Id $now) -eq $opened -or $now.Current.Name -ceq $name) "$($d.id) - focus returns to '$name': $(Label $now)"
        if ($left.Count -eq 0) {
            $shown = @{}
            foreach ($e in (UiaAll $app.hwnd)) { $shown[(Id $e)] = $true }
            Invoke (Find $app.hwnd $name 'Button')
            Settle $app.hwnd
            $count = @(UiaAll $app.hwnd | Where-Object { -not $shown[(Id $_)] }).Count
            Check ($count -ge 2) "$($d.id) - invoking it through UI Automation opens it ($count elements)"
        }
    }
}

# The forms behind the add menus and the edit buttons, which take the page's
# place. open opens, menu is then invoked in the menu that opened.
$forms = @(
    @{ id = 'skill-create'; nav = 'skills'; open = 'addSkill'; menu = 'createCustomSkill' }
    @{ id = 'skill-import-file'; nav = 'skills'; open = 'addSkill'; menu = 'importFromFile' }
    @{ id = 'skill-import-remote'; nav = 'skills'; open = 'addSkill'; menu = 'importRemoteSource' }
    @{ id = 'mcp-create'; nav = 'mcpServers'; open = 'addMcpServer'; menu = 'manualCreation' }
    @{ id = 'mcp-import-json'; nav = 'mcpServers'; open = 'addMcpServer'; menu = 'importFromJson' }
    @{ id = 'mcp-edit'; nav = 'mcpServers'; open = 'editTooltip' }
    @{ id = 'subagent-create'; nav = 'subAgents'; open = 'createSubAgent' }
    @{ id = 'subagent-edit'; nav = 'subAgents'; select = 'code-reviewer'; open = 'editSubAgent' }
)

foreach ($d in $forms) {
    Scenario "form $($d.id)" {
        ResetProfile
        $app = StartApp "form-$($d.id)"
        OpenPage $app.hwnd $d
        if ($d.select) { Click (Find $app.hwnd $d.select 'ListItem'); Settle $app.hwnd }
        $before = @{}
        foreach ($e in (UiaAll $app.hwnd)) { $before[(Id $e)] = $true }
        Invoke (Find $app.hwnd (T $d.open) 'Button')
        Settle $app.hwnd
        if ($d.menu) {
            Invoke (Find $app.hwnd (T $d.menu) 'MenuItem')
            Settle $app.hwnd
        }
        $new = @(UiaAll $app.hwnd | Where-Object { -not $before[(Id $_)] })
        WindowShot "form-$($d.id)" $app.hwnd
        if ($new.Count -lt 2) { throw "invoking it opened nothing" }
        Check $true "$($d.id) - invoking it opens the form ($($new.Count) elements)"
        ScanTree $new "$($d.id) form"
        TabWalk $app "$($d.id) form"
    }
}

# Every line of text on screen keeps its contrast (WCAG's 3:1 of large text).
function CheckContrast($hwnd, [string]$where) {
    if ($script:NoRects) { return }
    $frame = FrameRect $hwnd
    $picture = Grab $frame
    $low = [Collections.Generic.List[string]]::new()
    $n = 0
    foreach ($e in (UiaAll $hwnd)) {
        $c = $e.Current
        if ((TypeOf $e) -ne 'Text' -or $c.IsOffscreen -or -not $c.IsEnabled -or -not $c.Name.Trim()) { continue }
        $b = Box $e
        # A line the scroll area cuts has too little of its glyphs to measure.
        $s = Shown $e
        if ($s.Bottom - $s.Top -lt $b.Bottom - $b.Top) { continue }
        $area = [Drawing.Rectangle]::Intersect([Drawing.Rectangle]::new($b.Left - $frame.Left, $b.Top - $frame.Top, $b.Right - $b.Left, $b.Bottom - $b.Top), [Drawing.Rectangle]::new(0, 0, $picture.Width, $picture.Height))
        if ($area.Width -lt 4 -or $area.Height -lt 4) { continue }
        $crop = $picture.Clone($area, $picture.PixelFormat)
        $ratio = [Env.Win]::Contrast((Bytes $crop))
        $crop.Dispose()
        $n++
        if ($ratio -lt 3) { $low.Add("'$($c.Name)' $([Math]::Round($ratio, 2)):1") }
    }
    $picture.Dispose()
    Check ($n -gt 5 -and $low.Count -eq 0) "$where - $n texts read at 3:1 or better$(if ($low.Count) { ', not: ' + ($low -join ', ') })"
}

# What of an element shows: its box within those around it, which scroll and
# cut it.
function Shown($e) {
    $walker = [Windows.Automation.TreeWalker]::ControlViewWalker
    $box = Box $e
    for ($p = $walker.GetParent($e); $p -and (TypeOf $p) -ne 'Window'; $p = $walker.GetParent($p)) {
        $o = Box $p
        $box = Rect ([Math]::Max($box.Left, $o.Left)) ([Math]::Max($box.Top, $o.Top)) ([Math]::Min($box.Right, $o.Right)) ([Math]::Min($box.Bottom, $o.Bottom))
    }
    $box
}

# Lines of text must not lie on one another.
function CheckOverlap($hwnd, [string]$where, [int]$least = 4) {
    if ($script:NoRects) { return }
    $texts = @(UiaAll $hwnd | Where-Object { (TypeOf $_) -eq 'Text' -and -not $_.Current.IsOffscreen -and $_.Current.Name.Trim() } |
            ForEach-Object { @{ name = $_.Current.Name; box = (Shown $_) } })
    $bad = [Collections.Generic.List[string]]::new()
    for ($i = 0; $i -lt $texts.Count; $i++) {
        for ($j = $i + 1; $j -lt $texts.Count; $j++) {
            $a = $texts[$i].box; $b = $texts[$j].box
            $w = [Math]::Min($a.Right, $b.Right) - [Math]::Max($a.Left, $b.Left)
            $h = [Math]::Min($a.Bottom, $b.Bottom) - [Math]::Max($a.Top, $b.Top)
            if ($w -gt 3 -and $h -gt 3 -and $texts[$i].name -cne $texts[$j].name) { $bad.Add("'$($texts[$i].name)' on '$($texts[$j].name)'") }
        }
    }
    Check ($texts.Count -ge $least -and $bad.Count -eq 0) "$where - $($texts.Count) texts, none on another$(if ($bad.Count) { ': ' + ($bad -join ', ') })"
}

$shown = 'skills', 'mcp', 'settings-appearance', 'settings-logs'
function ContrastTheme([bool]$on) {
    $hc = [Env.HIGHCONTRAST]::new()
    $hc.cbSize = [Runtime.InteropServices.Marshal]::SizeOf($hc)
    $hc.dwFlags = if ($on) { 1 } else { 0 }
    $hc.scheme = 'High Contrast Black'
    $ok = [Env.Win]::SetHighContrast(0x43, $hc.cbSize, [ref]$hc, 3)
    Start-Sleep -Seconds 5
    $ok
}
Scenario 'high contrast theme' {
    try {
        Check (ContrastTheme $true) 'the system takes the high contrast theme'
        foreach ($page in $pages | Where-Object { $shown -contains $_.id }) {
            ResetProfile
            $app = StartApp "contrast-$($page.id)"
            OpenPage $app.hwnd $page
            WindowShot "contrast-$($page.id)" $app.hwnd
            CheckContrast $app.hwnd "high contrast $($page.id)"
            StopApp $app
        }
    }
    finally { [void](ContrastTheme $false) }
}

# How high a line of 20 px text is on screen in the current app's engine.
function EngineLine([string]$name) {
    $body = "<span id=a>Text</span><script>document.title = 'baseline:' + Math.round(a.getBoundingClientRect().height * devicePixelRatio)</script>"
    WithEdge $name $body { param($hwnd) [double](Reported $hwnd) }
}

Scenario 'text size 200%' {
    $key = 'HKCU:\Software\Microsoft\Accessibility'
    if (-not (Test-Path $key)) { New-Item -Force $key | Out-Null }
    function TextHeight($hwnd) {
        # The list may still be loading.
        $null = Until { $script:measured = UiaAll $hwnd | Where-Object { (TypeOf $_) -eq 'Text' -and $_.Current.Name -ceq 'o/r' } | Select-Object -First 1; $script:measured } 30
        $t = $script:measured
        if (-not $t) { throw "no text 'o/r' to measure" }
        $b = Box $t; $b.Bottom - $b.Top
    }
    $engine = EngineLine 'engine-text-100'
    ResetProfile
    $app = StartApp 'text-100'
    if ($script:NoRects) { return }
    $small = TextHeight $app.hwnd
    StopApp $app
    try {
        Set-ItemProperty $key TextScaleFactor 200 -Type DWord
        $engineRatio = (EngineLine 'engine-text-200') / $engine
        ResetProfile
        $app = StartApp 'text-200'
        $large = TextHeight $app.hwnd
        StopApp $app
        $ratio = $large / $small
        Check ([Math]::Abs($ratio - $engineRatio) -lt 0.25) "the text follows the Windows text size as the current app's engine does: a line is $small px at 100% and $large px at 200% (x$([Math]::Round($ratio, 2))), the engine's x$([Math]::Round($engineRatio, 2))"
        if ($ratio -lt 1.5) { NotCovered 'overlap of texts at 200% text size' 'the app did not enlarge its text, so there is nothing to lie on anything' }
        else {
            foreach ($page in $pages | Where-Object { $shown -contains $_.id }) {
                ResetProfile
                $app = StartApp "text-200-$($page.id)"
                OpenPage $app.hwnd $page
                WindowShot "text-200-$($page.id)" $app.hwnd
                CheckOverlap $app.hwnd "text 200% $($page.id)" 1
                # The page keeps a readable width and scrolls sideways; the detail is over there.
                $r = FrameRect $app.hwnd
                [Env.Win]::Move($r.Right - 60, [int](($r.Top + $r.Bottom) / 2))
                [Env.Win]::ScrollRight(12)
                Start-Sleep -Seconds 1
                WindowShot "text-200-$($page.id)-right" $app.hwnd
                CheckOverlap $app.hwnd "text 200% $($page.id), scrolled right"
                StopApp $app
            }
        }
    }
    finally { Remove-ItemProperty $key TextScaleFactor -ErrorAction SilentlyContinue }
}
FinishSuite
