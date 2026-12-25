# Starts aghub.exe against the stub API on a Windows runner's desktop, captures
# the screen, types into the search field and works the window buttons, the tray,
# the aghub:// scheme and start at login. It writes to the user's registry, so it
# is for a throwaway runner. Images and logs go to -Out; the exit code is 1 when
# a check failed.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Out)
. "$PSScriptRoot/env/lib.ps1"
$script:Suite = 'smoke'

# The index-th window button from the right edge: MyGo draws them 46x32 DIPs.
function ClickCaption($hwnd, [int]$index) {
    $client = [Env.RECT]::new()
    [void][Env.Win]::GetClientRect($hwnd, [ref]$client)
    $origin = [Env.POINT]::new()
    [void][Env.Win]::ClientToScreen($hwnd, [ref]$origin)
    $scale = [Env.Win]::GetDpiForWindow($hwnd) / 96
    ClickAt ([int]($origin.X + $client.Right - (46 * $index + 23) * $scale)) ([int]($origin.Y + 16 * $scale))
}

# The first field of the page, whatever language names it.
function FirstField($hwnd) {
    $isEdit = [Windows.Automation.PropertyCondition]::new(
        [Windows.Automation.AutomationElement]::ControlTypeProperty, [Windows.Automation.ControlType]::Edit)
    $find = { (UiaRoot $hwnd).FindFirst([Windows.Automation.TreeScope]::Descendants, $isEdit) }
    $null = Until $find
    & $find
}

# Through UI Automation, so the check does not depend on where the field is.
function TypeInSearch($hwnd, [string]$run) {
    $field = FirstField $hwnd
    Check ($null -ne $field) "$run search field is in the UI Automation tree"
    if (-not $field) { return }
    $box = $field.Current.BoundingRectangle
    Say "     $run search field '$($field.Current.Name)' at $box"
    ClickAt ([int]($box.X + $box.Width / 2)) ([int]($box.Y + $box.Height / 2))
    foreach ($text in 'doc', '技能') {
        [Windows.Forms.SendKeys]::SendWait('^a')
        [Windows.Forms.SendKeys]::SendWait($text)
        Start-Sleep -Seconds 1
        $value = $field.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).Current.Value
        Check ($value -ceq $text) "$run typed '$text', the field holds '$value'"
        WindowShot "$run-typed-$(if ($text -eq 'doc') { 'latin' } else { 'chinese' })" $hwnd
    }
    # For the font check: Japanese and Chinese fonts draw these differently.
    # Tab takes the blinking caret out of the picture.
    [Windows.Forms.SendKeys]::SendWait('^a')
    [Windows.Forms.SendKeys]::SendWait('直骨，。')
    [Windows.Forms.SendKeys]::SendWait('{TAB}')
    Start-Sleep -Seconds 1
    $rect = [Env.RECT]::new()
    $rect.Left = [int]$box.X
    $rect.Top = [int]$box.Y
    $rect.Right = [int]($box.X + $box.Width)
    $rect.Bottom = [int]($box.Y + $box.Height)
    Shot "$run-han" $rect
}

# How many pixels two runs' pictures of the search field differ in.
function HanDifference([string]$a, [string]$b) {
    $x = [Drawing.Bitmap]::new((Join-Path $Out "$a-han.png"))
    $y = [Drawing.Bitmap]::new((Join-Path $Out "$b-han.png"))
    $n = if ($x.Size -eq $y.Size) { 0 } else { $x.Width * $x.Height }
    if ($n -eq 0) {
        foreach ($i in 0..($x.Width - 1)) {
            foreach ($j in 0..($x.Height - 1)) {
                if ($x.GetPixel($i, $j) -ne $y.GetPixel($i, $j)) { $n++ }
            }
        }
    }
    $x.Dispose()
    $y.Dispose()
    $n
}

# The windows the script reads show the stub's data, not the runner's.
$stubApi = '-api', 'http://127.0.0.1:8899/api/v1'
# Where the app keeps the window's size and position.
$stateFile = Join-Path $env:APPDATA 'aghub-go-dev\window-state.json'
$logFile = Join-Path $env:APPDATA 'aghub-go-dev\logs\aghub.log'

# A first run opens the welcome dialog, which covers the pages checked here.
$store = Join-Path $env:APPDATA 'com.akrc.aghub\store.json'
function SeedStore([string]$more) {
    New-Item -ItemType Directory -Force (Split-Path $store) | Out-Null
    Set-Content $store "{`"version`":7,`"onboardingProgress`":{`"hasSeenWelcome`":true}$more}"
}

function TrayDoubleClick($p) {
    TrayMessage @{ p = $p } 0x202 # left button up, twice
    TrayMessage @{ p = $p } 0x202
}
# The index-th item of the tray menu: show, then quit.
function TrayMenu($p, [int]$index, [string]$shot) {
    TrayMessage @{ p = $p } 0x205 # right button up
    Start-Sleep -Seconds 1
    if ($shot) { Shot $shot (ScreenRect) }
    $app = AppWindow @{ p = $p }
    foreach ($key in @(0x28) * $index + 0x0D) { # down, then enter
        [void][Env.Win]::PostMessage($app, 0x100, [IntPtr]$key, [IntPtr]::Zero)
        Start-Sleep -Milliseconds 200
    }
}
function Quit($p, [string]$run) {
    TrayMenu $p 2 "$run-tray-menu"
    $exited = $p.WaitForExit(15000)
    Check $exited "$run exits by the tray menu's Quit"
    if ($exited) { Check ($p.ExitCode -eq 0) "$run exit code $($p.ExitCode)" }
}
function CheckHidden($p, $hwnd, [string]$what) {
    $hidden = Until { -not [Env.Win]::IsWindowVisible($hwnd) }
    Check ($hidden -and -not $p.HasExited) "$what hides the window and keeps running"
}
function CheckShown($hwnd, [string]$what) {
    $shown = Until { [Env.Win]::IsWindowVisible($hwnd) -and -not [Env.Win]::IsIconic($hwnd) }
    Check $shown "$what shows the window"
}
function CheckFront($hwnd, [string]$what) {
    Check (Until { [Env.Win]::GetForegroundWindow() -eq $hwnd }) "$what brings the window to the front"
}
# The names of everything on the taskbar, buttons of windows and tray icons.
function TaskbarNames {
    $bar = [Windows.Automation.AutomationElement]::FromHandle([Env.Win]::FindWindow('Shell_TrayWnd', [NullString]::Value))
    $bar.FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.Condition]::TrueCondition) |
        ForEach-Object { $_.Current.Name } | Where-Object { $_ }
}
# Windows names a window's button after its title and the number of windows.
function TaskbarButton { TaskbarNames | Where-Object { $_ -match '^aghub\b.*window' } }
# A second start hands over to the first one and exits.
function StartAgain([string]$what) {
    $second = Start-Process $exe -PassThru
    $null = $second.Handle
    $exited = $second.WaitForExit(15000)
    Check ($exited -and $second.ExitCode -eq 0) "$what second instance exits"
    if (-not $exited) { $second.Kill() }
}
function Launch([string]$run, [string[]]$arguments) {
    $start = @{
        FilePath               = $exe
        PassThru               = $true
        RedirectStandardOutput = Join-Path $Out "$run.stdout.log"
        RedirectStandardError  = Join-Path $Out "$run.stderr.log"
    }
    $start.ArgumentList = $stubApi + @($arguments | Where-Object { $_ })
    $p = Start-Process @start
    $null = $p.Handle # or ExitCode stays empty
    $p
}

function LinkLines { @(Select-String -SimpleMatch 'deep link: skill-market-install' $logFile).Count }

function TrayAndLinks {
    Remove-Item $stateFile -ErrorAction SilentlyContinue
    $p = Launch 'tray' @('-lang', 'zh-Hant')
    try {
        $hwnd = MainWindow $p.Id
        CheckShown $hwnd 'tray: start'
        # Above the runner's console, for the caption buttons.
        [void][Env.Win]::SetWindowPos($hwnd, [IntPtr](-1), 0, 0, 0, 0, 0x41)
        [void][Env.Win]::SetForegroundWindow($hwnd)
        Start-Sleep -Seconds 5
        $command = (Get-Item 'HKCU:\Software\Classes\aghub\shell\open\command' -ErrorAction SilentlyContinue)?.GetValue('')
        Check ($command -eq "`"$exe`" `"%1`"") "aghub:// is registered as $command"

        Say "     taskbar: $((TaskbarNames) -join ' | ')"
        Check (Until { TaskbarButton }) 'the shown window has a taskbar button'
        Shot 'tray-taskbar-shown' (ScreenRect)
        ClickCaption $hwnd 2
        CheckHidden $p $hwnd 'tray: the minimize button'
        Check (Until { -not (TaskbarButton) }) 'the minimized window has no taskbar button'
        Shot 'tray-taskbar-minimized' (ScreenRect)
        StartAgain 'tray:'
        CheckShown $hwnd 'tray: a second start'
        CheckFront $hwnd 'tray: a second start'
        Start-Sleep -Seconds 1

        # As the taskbar and the window menu minimize.
        [void][Env.Win]::PostMessage($hwnd, 0x112, [IntPtr]0xF020, [IntPtr]::Zero) # SC_MINIMIZE
        CheckHidden $p $hwnd 'tray: SC_MINIMIZE'
        TrayDoubleClick $p
        CheckShown $hwnd 'tray: a double click after SC_MINIMIZE'
        Start-Sleep -Seconds 1

        ClickCaption $hwnd 0
        CheckHidden $p $hwnd 'tray: the close button'
        TrayDoubleClick $p
        CheckShown $hwnd 'tray: a double click on the icon'

        [void][Env.Win]::PostMessage($hwnd, 0x10, [IntPtr]::Zero, [IntPtr]::Zero) # WM_CLOSE
        CheckHidden $p $hwnd 'tray: WM_CLOSE'
        TrayMenu $p 1
        CheckShown $hwnd "tray: the menu's Show"

        [void][Env.Win]::PostMessage($hwnd, 0x10, [IntPtr]::Zero, [IntPtr]::Zero)
        CheckHidden $p $hwnd 'tray: WM_CLOSE again'
        Start-Process 'aghub://import?type=skill&source=owner/repo&name=probe-skill'
        CheckShown $hwnd 'tray: an aghub:// link'
        # The log says only what kind of link came, not what it names.
        $got = Until { Select-String -Quiet -SimpleMatch 'deep link: skill-market-install' (Join-Path $Out 'tray.stderr.log') }
        Check $got 'the link reaches the running app'
        $got = Select-String -Quiet 'INFO \[aghub\] deep link: skill-market-install' $logFile
        Check $got "the link is in $logFile"

        # A link the app cannot use is answered by a toast.
        [void][Env.Win]::PostMessage($hwnd, 0x10, [IntPtr]::Zero, [IntPtr]::Zero)
        CheckHidden $p $hwnd 'tray: WM_CLOSE before a bad link'
        Start-Process 'aghub://import?type=skill'
        CheckShown $hwnd 'tray: a bad aghub:// link'
        $isToast = [Windows.Automation.PropertyCondition]::new(
            [Windows.Automation.AutomationElement]::NameProperty, '此技能連結缺少必要欄位。')
        $got = Until {
            [Windows.Automation.AutomationElement]::FromHandle($hwnd).FindFirst([Windows.Automation.TreeScope]::Descendants, $isToast)
        }
        Check $got 'a bad link shows a toast'
        WindowShot 'tray-bad-link' $hwnd

        # Quit from the tray with the window minimized into it, as a user
        # would: the next start must not take the minimized rectangle.
        [void][Env.Win]::SetWindowPos($hwnd, [IntPtr]::Zero, 120, 40, 1100, 700, 0x14) # keep z order, no activation
        Start-Sleep -Seconds 1
        $before = Describe (WindowRect $hwnd)
        ClickCaption $hwnd 2
        CheckHidden $p $hwnd 'tray: the minimize button before quitting'
        Quit $p 'tray'
        Check (-not (Select-String -Quiet 'did not take the tray icon' (Join-Path $Out 'tray.stderr.log'))) 'the notification area took the icon'
    }
    finally { StopApp @{ p = $p; run = 'tray' } }

    # A link with the app not running: the shell starts the registered command.
    Check (-not (Get-Process aghub -ErrorAction SilentlyContinue)) 'no aghub is running before the cold start'
    $linksBefore = LinkLines
    Start-Process 'aghub://import?type=skill&source=owner/repo&name=cold-skill'
    $null = Until { Get-Process aghub -ErrorAction SilentlyContinue }
    $p = Get-Process aghub -ErrorAction SilentlyContinue | Select-Object -First 1
    Check ($null -ne $p) 'a link starts the app'
    if (-not $p) { return }
    $null = $p.Handle
    try {
        $hwnd = MainWindow $p.Id
        CheckShown $hwnd 'restore: start'
        Start-Sleep -Seconds 3
        $after = Describe (WindowRect $hwnd)
        Check ($after -eq $before) "the window comes back at $after, was $before"
        $got = Until { (LinkLines) -gt $linksBefore }
        Check $got "the link that started the app is in $logFile"

        # Maximized survives the tray and a restart.
        [void][Env.Win]::SetWindowPos($hwnd, [IntPtr](-1), 0, 0, 0, 0, 0x43) # topmost, where it is
        ClickCaption $hwnd 1
        Check ([Env.Win]::IsZoomed($hwnd)) 'restore: maximize button maximizes'
        ClickCaption $hwnd 0
        CheckHidden $p $hwnd 'restore: closing the maximized window'
        TrayDoubleClick $p
        CheckShown $hwnd 'restore: a double click on the icon'
        Check ([Env.Win]::IsZoomed($hwnd)) 'the window comes back from the tray maximized'
        Start-Sleep -Seconds 1
        Quit $p 'restore'
    }
    finally { StopApp @{ p = $p; run = 'restore' } }

    $p = Launch 'maximized' @()
    try {
        $hwnd = MainWindow $p.Id
        CheckShown $hwnd 'maximized: start'
        Start-Sleep -Seconds 3
        Check ([Env.Win]::IsZoomed($hwnd)) 'the next start is maximized again'
        Quit $p 'maximized'
    }
    finally { StopApp @{ p = $p; run = 'maximized' } }
}

function StartAtLogin {
    $runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
    if (-not (Test-Path $runKey)) { New-Item $runKey | Out-Null }
    # An upgrade in place: the entry the Tauri build wrote becomes this build's.
    Set-ItemProperty $runKey 'aghub' "$exe --minimized"
    $p = Launch 'login-upgrade' @('--minimized')
    try {
        $hwnd = MainWindow $p.Id
        Start-Sleep -Seconds 5
        Check ($hwnd -ne [IntPtr]::Zero -and -not [Env.Win]::IsWindowVisible($hwnd)) 'login-upgrade starts in the tray'
        $entries = Get-Item $runKey
        Check ($null -eq $entries.GetValue('aghub') -and $entries.GetValue('aghub-go-dev')) "the Tauri build's Run entry is taken over"
        Quit $p 'login-upgrade'
    }
    finally { StopApp @{ p = $p; run = 'login-upgrade' } }
    # The entry of an app installed elsewhere is not this one's.
    Set-ItemProperty $runKey 'aghub' 'C:\elsewhere\aghub.exe --minimized'
    Start-Process $exe -ArgumentList '-autostart', 'off' -Wait
    Check ($null -ne (Get-Item $runKey).GetValue('aghub')) 'the Run entry of another installation stays'
    Remove-ItemProperty $runKey 'aghub' -ErrorAction SilentlyContinue

    $on = Start-Process $exe -ArgumentList '-autostart', 'on' -PassThru -Wait
    Check ($on.ExitCode -eq 0) "-autostart on exit code $($on.ExitCode)"
    $command = (Get-Item $runKey).GetValue('aghub-go-dev')
    Check ($command -eq "`"$exe`" --mygo-opened-at-login") "Run entry: $command"
    # MyGo's entry, and the one the Tauri build wrote.
    foreach ($arg in '--mygo-opened-at-login', '--minimized') {
        $run = "login$arg"
        $p = Launch $run @($arg)
        try {
            $hwnd = MainWindow $p.Id
            Start-Sleep -Seconds 5
            Check ($hwnd -ne [IntPtr]::Zero -and -not [Env.Win]::IsWindowVisible($hwnd) -and -not $p.HasExited) "$arg starts in the tray"
            TrayDoubleClick $p
            CheckShown $hwnd "$arg then a double click"
            Start-Sleep -Seconds 2
            WindowShot "$run-window" $hwnd
            Quit $p $run
        }
        finally { StopApp @{ p = $p; run = $run } }
    }
    $off = Start-Process $exe -ArgumentList '-autostart', 'off' -PassThru -Wait
    Check ($off.ExitCode -eq 0 -and $null -eq (Get-Item $runKey).GetValue('aghub-go-dev')) '-autostart off removes the Run entry'

    # An entry the Tauri build left behind would keep the app starting.
    foreach ($value in 'on', 'off') {
        Set-ItemProperty $runKey 'aghub' "$exe --minimized"
        Start-Process $exe -ArgumentList '-autostart', $value -Wait
        $entries = Get-Item $runKey
        $mine = $null -ne $entries.GetValue('aghub-go-dev')
        Check ($null -eq $entries.GetValue('aghub') -and $mine -eq ($value -eq 'on')) "-autostart $value removes the Tauri build's entry, own entry: $mine"
    }

    # Turned off in Task Manager stays off.
    $approved = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run'
    if (-not (Test-Path $approved)) { New-Item -Force $approved | Out-Null }
    Set-ItemProperty $runKey 'aghub' "$exe --minimized"
    Set-ItemProperty $approved 'aghub' ([byte[]](3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)) -Type Binary
    $p = Launch 'login-disabled' @()
    try {
        $null = MainWindow $p.Id
        Start-Sleep -Seconds 3
        $entries = Get-Item $runKey
        Check ($null -eq $entries.GetValue('aghub') -and $null -eq $entries.GetValue('aghub-go-dev') -and $null -eq (Get-Item $approved).GetValue('aghub')) 'an entry turned off in Task Manager is removed, not turned on'
        Quit $p 'login-disabled'
    }
    finally { StopApp @{ p = $p; run = 'login-disabled' } }
}

# The Tauri build's preferences file, with the system in light mode.
function StoredPreferences {
    SeedStore ',"theme":"dark","language":"zh-TW"'
    $p = Launch 'stored-theme' @()
    try {
        $hwnd = MainWindow $p.Id
        CheckShown $hwnd 'stored-theme: start'
        [void][Env.Win]::SetWindowPos($hwnd, [IntPtr](-1), 0, 0, 0, 0, 0x41)
        Start-Sleep -Seconds 5
        WindowShot 'stored-theme' $hwnd
        $name = (FirstField $hwnd)?.Current.Name
        # The first page is the MCP servers.
        Check ($name -eq '搜尋伺服器...') "a stored language wins over an English system: '$name'"
        $image = [Drawing.Bitmap]::new((Join-Path $Out 'stored-theme.png'))
        $brightness = $image.GetPixel([int]($image.Width / 2), 16).GetBrightness() # the empty title bar
        $image.Dispose()
        Check ($brightness -lt 0.3) "a stored dark theme wins over a light system: brightness $brightness"
        Quit $p 'stored-theme'
    }
    finally {
        StopApp @{ p = $p; run = 'stored-theme' }
        Remove-Item $store
    }
}

# Without -api: the server inside the exe, over the runner's own home.
function EmbeddedServer {
    $log = Join-Path $Out 'embedded.stderr.log'
    $p = Start-Process $exe -PassThru -RedirectStandardError $log -RedirectStandardOutput (Join-Path $Out 'embedded.stdout.log')
    $null = $p.Handle
    try {
        $null = MainWindow $p.Id
        Check (Until { (Get-Content $log -Raw -ErrorAction SilentlyContinue) -match '/api/v1/agents -> 200' }) 'embedded: the exe answers from its own server'
        Quit $p 'embedded'
    }
    finally { StopApp @{ p = $p; run = 'embedded' } }
}

function Run([string]$run, [string[]]$arguments, [string]$close, [int]$dpi, [switch]$type, [switch]$maximize, [string]$name = 'aghub.exe') {
    # Every picture starts from the default size and position.
    Remove-Item $stateFile -ErrorAction SilentlyContinue
    $start = @{
        FilePath               = Join-Path $Bin $name
        PassThru               = $true
        RedirectStandardOutput = Join-Path $Out "$run.stdout.log"
        RedirectStandardError  = Join-Path $Out "$run.stderr.log"
    }
    $start.ArgumentList = $stubApi + @($arguments | Where-Object { $_ })
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $p = Start-Process @start
    $null = $p.Handle # or ExitCode stays empty
    try {
        while ($p.MainWindowHandle -eq 0 -and -not $p.HasExited -and $clock.Elapsed.TotalSeconds -lt 60) {
            Start-Sleep -Milliseconds 200
            $p.Refresh()
        }
        $hwnd = $p.MainWindowHandle
        Check ($hwnd -ne 0) "$run window '$($p.MainWindowTitle)' after $([int]$clock.Elapsed.TotalMilliseconds) ms"
        if ($hwnd -eq 0) { return }
        # Above the runner's console, at the top left so that it fits.
        [void][Env.Win]::SetWindowPos($hwnd, [IntPtr](-1), 0, 0, 0, 0, 0x41) # topmost, keep the size
        [void][Env.Win]::SetForegroundWindow($hwnd)
        Start-Sleep -Seconds 8
        $p.Refresh()
        Check (-not $p.HasExited -and $p.Responding) "$run alive and responding after 8 s"
        if ($p.HasExited) { return }
        $got = [Env.Win]::GetDpiForWindow($hwnd)
        Check ($got -eq $dpi) "$run window DPI $got, want $dpi"
        $client = [Env.RECT]::new()
        [void][Env.Win]::GetClientRect($hwnd, [ref]$client)
        Say "     $run client $($client.Right)x$($client.Bottom) px, working set $([int]($p.WorkingSet64 / 1MB)) MB"
        $work = [Env.RECT]::new()
        [void][Env.Win]::GetWorkArea(0x30, 0, [ref]$work, 0) # SPI_GETWORKAREA
        $frame = FrameRect $hwnd
        $size = "$($frame.Right - $frame.Left)x$($frame.Bottom - $frame.Top)"
        $room = "$($work.Right - $work.Left)x$($work.Bottom - $work.Top)"
        Check ($frame.Right - $frame.Left -le $work.Right - $work.Left -and $frame.Bottom - $frame.Top -le $work.Bottom - $work.Top) "$run window $size fits the work area $room"
        # At 150% 800 DIPs do not fit a 1080-row screen.
        if ($dpi -eq 96) { Check ($client.Right -eq 1200 -and $client.Bottom -eq 800) "$run page is 1200x800" }
        WindowShot "$run-window" $hwnd
        $named = FirstField $hwnd
        if ($named) { Say "     $run search field is named '$($named.Current.Name)'" }
        Shot "$run-screen" (ScreenRect)
        if ($maximize) {
            ClickCaption $hwnd 1
            Check ([Env.Win]::IsZoomed($hwnd)) "$run maximize button maximizes"
            WindowShot "$run-maximized" $hwnd
            ClickCaption $hwnd 1
            Check (-not [Env.Win]::IsZoomed($hwnd)) "$run restore button restores"
        }
        if ($type) { TypeInSearch $hwnd $run }
        if ($close -eq 'button') { ClickCaption $hwnd 0 } else { [void]$p.CloseMainWindow() }
        CheckHidden $p $hwnd "$run closing by $close"
        Quit $p $run
    }
    finally {
        if (-not $p.HasExited) { $p.Kill() }
        Get-Content $start.RedirectStandardError | ForEach-Object { Say "     $run stderr: $_" }
    }
}

# The runner's desktop starts at 1024x768, too small for the 1200x800 window.
if (-not (SetResolution 1920 1080)) { Say 'no 1920x1080 mode' }
$os = Get-CimInstance Win32_OperatingSystem
$screen = ScreenRect
$script:Image = "$($os.Caption) $($os.Version)"
Say "$script:Image; screen $($screen.Right)x$($screen.Bottom); culture $((Get-Culture).Name)"
Get-CimInstance Win32_VideoController | ForEach-Object { Say "video: $($_.Name)" }

$theme = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize'
function Theme([int]$light) {
    New-Item -Path $theme -Force -ErrorAction SilentlyContinue | Out-Null
    Set-ItemProperty $theme AppsUseLightTheme $light
    Set-ItemProperty $theme SystemUsesLightTheme $light
}

$stub = Start-Process (Join-Path $Bin 'stubapi.exe') -PassThru -NoNewWindow `
    -RedirectStandardOutput (Join-Path $Out 'stub.stdout.log') -RedirectStandardError (Join-Path $Out 'stub.log')
try {
    foreach ($try in 1..50) {
        try { Invoke-RestMethod http://127.0.0.1:8899/api/v1/agents | Out-Null; break } catch { Start-Sleep -Milliseconds 200 }
    }

    Theme 1
    SeedStore
    Run '100-light' @('-lang', 'zh-Hant') 'button' 96 -type -maximize
    # No -lang: what the system's languages give.
    Run '100-default-lang' @() 'WM_CLOSE' 96 -type
    # The same exe built without platform.TagChinese: the comparison must see it.
    Run '100-untagged' @() 'WM_CLOSE' 96 -type -name 'aghub-untagged.exe'
    $off = HanDifference '100-default-lang' '100-light'
    Check ($off -eq 0) "untagged Chinese in the exe is drawn as in a zh-Hant window: $off pixels off"
    $off = HanDifference '100-untagged' '100-light'
    Check ($off -gt 0) "without TagChinese the exe draws it in another font: $off pixels off"
    Theme 0
    Run '100-dark' @('-lang', 'zh-Hant') 'WM_CLOSE' 96 -type

    # SPI_SETLOGICALDPIOVERRIDE, undocumented: steps from the recommended
    # scaling, 2 is 150% here. It applies without signing out.
    $set = SetScale 150
    Say "150% scaling requested: $set"
    if ($set) {
        Theme 1
        Run '150-light' @('-lang', 'zh-Hant') 'button' 144 -type -maximize
    }
    [void](SetScale 100)
    Theme 1
    TrayAndLinks
    StartAtLogin
    StoredPreferences
    EmbeddedServer
}
finally {
    Remove-Item 'HKCU:\Software\Classes\aghub' -Recurse -ErrorAction SilentlyContinue
    Remove-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' 'aghub-go-dev', 'aghub' -ErrorAction SilentlyContinue
    [void](SetScale 100)
    Stop-Process -Id $stub.Id -Force
}

FinishSuite
