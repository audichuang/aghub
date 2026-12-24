# The built exe on other screens: scalings, a change of scaling and of
# resolution while it runs, a 1024x768 screen, snapping, dragging the title bar
# and resizing with the real mouse.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Out)
. "$PSScriptRoot/lib.ps1"
StartSuite 'display'
StartStub
Say "     modes: $((Modes | Select-Object -Unique) -join ' ')"

# The window's size without the borders Windows keeps out of sight.
function Fits($hwnd) {
    $f = FrameRect $hwnd; $w = WorkArea
    $f.Left -ge $w.Left - 1 -and $f.Top -ge $w.Top - 1 -and $f.Right -le $w.Right + 1 -and $f.Bottom -le $w.Bottom + 1
}
# Enough of the title bar shows to take the window back with the mouse.
function Reachable($hwnd) {
    $f = FrameRect $hwnd; $w = WorkArea
    $across = [Math]::Min($f.Right, $w.Right) - [Math]::Max($f.Left, $w.Left)
    $across -ge 200 -and $f.Top -ge $w.Top - 1 -and $f.Top -le $w.Bottom - 32
}
function Placed($hwnd) { "window $(Describe (FrameRect $hwnd)), work area $(Describe (WorkArea)), DPI $([Env.Win]::GetDpiForWindow($hwnd))" }
function NotTopmost($hwnd) { [void][Env.Win]::SetWindowPos($hwnd, [IntPtr](-2), 0, 0, 0, 0, 0x13) }
function Move-To($hwnd, [int]$x, [int]$y, [int]$w, [int]$h) {
    [void][Env.Win]::SetWindowPos($hwnd, [IntPtr]::Zero, $x, $y, $w, $h, 0x14)
    [void][Env.Win]::SetForegroundWindow($hwnd)
    Start-Sleep -Seconds 1
}

foreach ($scale in 100, 125, 150, 200) {
    Scenario "scaling $scale%" {
        ResetProfile
        if (-not (SetScale $scale)) { NotCovered "scaling $scale%" 'the system refused the scaling'; return }
        $app = StartApp "scale-$scale"
        $dpi = [Env.Win]::GetDpiForWindow($app.hwnd)
        if ($dpi -ne [int](96 * $scale / 100)) { NotCovered "scaling $scale%" "this screen offers no more than DPI $dpi"; return }
        Say "     $(Placed $app.hwnd)"
        $work = WorkArea
        if (1024 * $scale / 100 -le $work.Right - $work.Left -and 600 * $scale / 100 -le $work.Bottom - $work.Top) {
            Check (Fits $app.hwnd) "scaling $scale% - the first window fits the work area"
        }
        else {
            # 1024x600 DIPs, the minimum of this build and of the Tauri one, do not fit.
            Say "     OBSERVED: the minimum size does not fit this screen at $scale%"
            Check (Reachable $app.hwnd) "scaling $scale% - the title bar is reachable"
        }
        Check ($null -ne (TryFind $app.hwnd (T 'searchSkills') 'Edit')) "scaling $scale% - the page is there"
        Shot "scale-$scale"
    }
}
[void](SetScale 100)

Scenario 'scaling changed while the window is open' {
    try {
        ResetProfile
        $app = StartApp 'live-scale'
        foreach ($scale in 150, 100) {
            if (-not (SetScale $scale)) { throw "scaling $scale% did not apply" }
            $want = [int](96 * $scale / 100)
            Check (Until { [Env.Win]::GetDpiForWindow($app.hwnd) -eq $want }) "live $scale% - the window takes DPI $want"
            Start-Sleep -Seconds 2
            Say "     $(Placed $app.hwnd)"
            Check (Fits $app.hwnd) "live $scale% - the window still fits the work area"
            $field = Box (SearchField $app.hwnd)
            Check (($field.Bottom - $field.Top) -ge 24 * $scale / 100) "live $scale% - the search field is drawn at the new size: $(Describe $field)"
            Shot "live-scale-$scale"
        }
    }
    finally { [void](SetScale 100) }
}

Scenario 'resolution change that leaves the window off screen' {
    try {
        ResetProfile
        $app = StartApp 'resolution'
        NotTopmost $app.hwnd
        Move-To $app.hwnd 800 300 1100 700
        if (-not (SetResolution 1024 768)) { throw 'no 1024x768 mode' }
        Say "     $(Placed $app.hwnd)"
        Shot 'resolution-shrunk'
        Check (Reachable $app.hwnd) "the open window can still be reached after the screen shrank: $(Describe (FrameRect $app.hwnd))"
    }
    finally { [void](SetResolution 1920 1080) }
}

Scenario 'saved position off screen' {
    try {
        ResetProfile
        $app = StartApp 'save-far'
        Move-To $app.hwnd 800 300 1100 700
        QuitApp $app
        if (-not (SetResolution 1024 768)) { throw 'no 1024x768 mode' }
        $app = StartApp 'restore-far'
        Say "     $(Placed $app.hwnd)"
        Shot 'restore-off-screen'
        Check (Fits $app.hwnd) "a saved position outside the screen is brought inside it: $(Describe (FrameRect $app.hwnd))"
    }
    finally { [void](SetResolution 1920 1080) }
}

Scenario 'a 1024x768 screen' {
    try {
        if (-not (SetResolution 1024 768)) { throw 'no 1024x768 mode' }
        ResetProfile
        $app = StartApp 'small-screen'
        Say "     $(Placed $app.hwnd)"
        Shot 'small-screen'
        # The minimum width is the screen's: the borders alone may stick out.
        $f = FrameRect $app.hwnd; $w = WorkArea
        Say "     OBSERVED: $($f.Right - $w.Right) px of the window are past the right edge"
        Check ((Reachable $app.hwnd) -and $f.Right - $w.Right -le 10 -and $f.Bottom -le $w.Bottom) "the first window is on a 1024x768 screen but for the borders of the minimum width: $(Describe $f)"
        Check ($null -ne (TryFind $app.hwnd (T 'searchSkills') 'Edit')) 'the page is there'
    }
    finally { [void](SetResolution 1920 1080) }
}

Scenario 'title bar drag, double click and snapping' {
    ResetProfile
    $app = StartApp 'drag'
    $h = $app.hwnd
    NotTopmost $h
    Move-To $h 100 60 1100 700
    $a = FrameRect $h
    $x = [int](($a.Left + $a.Right) / 2); $y = $a.Top + 16
    Drag $x $y ($x + 300) ($y + 150)
    $b = FrameRect $h
    Check ([Math]::Abs($b.Left - $a.Left - 300) -le 3 -and [Math]::Abs($b.Top - $a.Top - 150) -le 3) "dragging the title bar moves the window: $(Describe $a) to $(Describe $b)"
    function DoubleClickTitle {
        $f = FrameRect $h
        [Env.Win]::Move([int](($f.Left + $f.Right) / 2), $f.Top + 16); Start-Sleep -Milliseconds 800
        foreach ($i in 1..2) { [Env.Win]::Button($false); [Env.Win]::Button($true); Start-Sleep -Milliseconds 60 }
    }
    DoubleClickTitle
    Check (Until { [Env.Win]::IsZoomed($h) } 5) 'a double click on the title bar maximizes'
    Start-Sleep -Seconds 1
    DoubleClickTitle
    Check (Until { -not [Env.Win]::IsZoomed($h) } 5) 'a second double click restores'
    Start-Sleep -Seconds 1

    $work = WorkArea
    foreach ($side in @(@{ name = 'Win+Left'; key = 0x25 }, @{ name = 'Win+Right'; key = 0x27 })) {
        Move-To $h 300 100 1100 700
        Chord @(0x5B) $side.key
        Start-Sleep -Seconds 2
        KeyTap 0x1B 800 # the choice of a window for the other half
        $f = FrameRect $h
        Say "     $($side.name): $(Describe $f)"
        Shot "snap-$($side.name)"
        # Half the screen is under the minimum width: the window keeps its own, at the edge.
        $edge = if ($side.key -eq 0x25) { [Math]::Abs($f.Left - $work.Left) -le 2 } else { [Math]::Abs($f.Right - $work.Right) -le 2 }
        Check ($edge -and [Math]::Abs(($f.Bottom - $f.Top) - ($work.Bottom - $work.Top)) -le 2) "$($side.name) snaps the window to that edge at full height"
    }
    Move-To $h 300 100 1100 700
    Chord @(0x5B) 0x26
    Check (Until { [Env.Win]::IsZoomed($h) } 5) 'Win+Up maximizes'
    Start-Sleep -Seconds 1
    Chord @(0x5B) 0x28
    Check (Until { -not [Env.Win]::IsZoomed($h) } 5) 'Win+Down restores'
}

Scenario 'resizing to the minimum' {
    try {
        ResetProfile
        $app = StartApp 'minimum'
        $h = $app.hwnd
        foreach ($scale in 100, 150) {
            if (-not (SetScale $scale)) { throw "scaling $scale% did not apply" }
            $s = $scale / 100
            Move-To $h 20 20 ([int](1100 * $s)) ([int](650 * $s))
            $f = FrameRect $h
            Drag ($f.Right - 1) ($f.Bottom - 1) ($f.Left + 200) ($f.Top + 150)
            $g = FrameRect $h
            $w = $g.Right - $g.Left; $t = $g.Bottom - $g.Top
            Say "     at $scale% dragged to $(Describe $g)"
            # 1024x600 DIPs, plus borders.
            Check ($w -ge 1024 * $s - 2 -and $w -le 1048 * $s -and $t -ge 600 * $s - 2 -and $t -le 648 * $s) "minimum at $scale% - the mouse cannot make the window smaller than 1024x600 DIPs: $($w)x$t px"
            Check ($null -ne (TryFind $h (T 'searchSkills') 'Edit')) "minimum at $scale% - the page is there"
            WindowShot "minimum-$scale" $h
        }
    }
    finally { [void](SetScale 100) }
}
NotCovered 'a second monitor' 'the runner has one Hyper-V display, and adding another takes a third party display driver, which this job does not install'
FinishSuite
