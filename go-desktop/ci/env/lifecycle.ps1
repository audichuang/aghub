# What happens to the built exe over its life: the clipboard, no WebView2,
# another kind of user and a read-only folder, the session ending, sleep, a
# restarted Explorer, a crash.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Out)
. "$PSScriptRoot/lib.ps1"
StartSuite 'lifecycle'
StartStub

$data = Join-Path $env:APPDATA 'aghub-go-dev'
function Send($hwnd, [int]$message, [int]$wp, [int]$lp = 0) {
    $result = [IntPtr]::Zero
    $sent = [Env.Win]::SendMessageTimeout($hwnd, $message, [IntPtr]$wp, [IntPtr]$lp, 2, 10000, [ref]$result)
    if ($sent -eq [IntPtr]::Zero) { throw "message $message was not answered" }
    $result.ToInt64()
}
function Bounds($hwnd) { Describe (WindowRect $hwnd) }
function OwnWindows($app) { @([Env.Win]::Windows($app.p.Id) | Where-Object { [Env.Win]::ClassName($_) -like 'MyGo*' }) }

Scenario 'clipboard with Chinese and emoji' {
    ResetProfile
    $app = StartApp 'clipboard'
    $text = '中文剪貼簿 測試 😀👍🏽👨‍👩‍👧'
    Click (SearchField $app.hwnd)
    Set-Clipboard -Value $text
    Chord @(0x11) 0x56
    Start-Sleep -Seconds 1
    Check ((Value) -ceq $text) "Ctrl+V pastes '$(Value)'"
    WindowShot 'clipboard-pasted' $app.hwnd
    Set-Clipboard -Value 'x'
    Chord @(0x11) 0x41
    Chord @(0x11) 0x43
    Start-Sleep -Seconds 1
    $got = Get-Clipboard -Raw
    Check ($got -ceq $text) "Ctrl+C copies '$got'"
    Chord @(0x11) 0x41
    KeyTap 0x2E 500
    Unicode $text
    Check ((Value) -ceq $text) "typed as characters, the field holds '$(Value)'"
    KeyTap 0x23 200; KeyTap 0x08 500 # End, Backspace
    $left = '中文剪貼簿 測試 😀👍🏽'
    Check ((Value) -ceq $left) "one Backspace removes the whole family emoji: '$(Value)'"
}

Scenario 'the app does not need WebView2' {
    ResetProfile
    $app = StartApp 'webview'
    foreach ($page in 'mcpServers', 'claudeCodePlugins', 'skillsSh', 'settings') { GoTo $app.hwnd $page }
    $modules = @((Get-Process -Id $app.p.Id).Modules | ForEach-Object ModuleName | Where-Object { $_ -match 'WebView2|EmbeddedBrowser' })
    Check ($modules.Count -eq 0) "no WebView2 module is loaded: $($modules -join ', ')"
    $children = @(Get-CimInstance Win32_Process -Filter "ParentProcessId = $($app.p.Id)" | ForEach-Object Name)
    Check ($children -notcontains 'msedgewebview2.exe') "no WebView2 process: $($children -join ', ')"
}

function WebViewVersion {
    $key = 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
    (Get-ItemProperty $key -ErrorAction SilentlyContinue).pv
}
function WebViewFiles([string]$name) {
    $root = [Environment]::GetEnvironmentVariable('ProgramFiles(x86)')
    Get-ChildItem (Join-Path $root "Microsoft\EdgeWebView\Application\*\$name") -ErrorAction SilentlyContinue
}
# The runtime is taken off this runner, which is thrown away.
Scenario 'started with the WebView2 runtime uninstalled' {
    Say "     WebView2 runtime before: '$(WebViewVersion)'"
    $setup = WebViewFiles 'Installer\setup.exe' | Select-Object -First 1
    if ($setup) {
        $p = Start-Process $setup.FullName -ArgumentList '--uninstall', '--msedgewebview', '--system-level', '--verbose-logging', '--force-uninstall' -PassThru
        if (-not $p.WaitForExit(120000)) { $p.Kill() }
        Start-Sleep -Seconds 5
    }
    $left = WebViewFiles 'msedgewebview2.exe' | Select-Object -First 1
    if ($left) { NotCovered 'start without the WebView2 runtime' "it could not be uninstalled ($($left.FullName) is still there); the module check above stands"; return }
    ResetProfile
    $app = StartApp 'no-webview'
    Check ($null -ne (TryFind $app.hwnd (T 'searchSkills') 'Edit')) "without the WebView2 runtime ('$(WebViewVersion)') the window shows its page"
    GoTo $app.hwnd 'settings'
    WindowShot 'no-webview' $app.hwnd
}

Scenario 'a standard user with a Chinese name, from a read-only folder' {
    $user = '測試 使用者'
    $password = "Aa1!$([guid]::NewGuid().ToString('N').Substring(0, 16))"
    $secure = ConvertTo-SecureString $password -AsPlainText -Force
    New-LocalUser -Name $user -Password $secure | Out-Null
    Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $user
    $admins = @(Get-LocalGroupMember -SID 'S-1-5-32-544' | ForEach-Object Name)
    Check (-not ($admins -match [regex]::Escape($user))) 'the user is not an administrator'
    $folder = Join-Path $env:ProgramFiles 'aghub 唯讀'
    New-Item -ItemType Directory -Force $folder | Out-Null
    Copy-Item $Exe $folder
    $listing = (Get-ChildItem -Recurse $folder | ForEach-Object { "$($_.Name) $($_.Length)" }) -join ';'
    $path = Join-Path $folder 'aghub.exe'
    # CreateProcessWithLogonW gives the new user access to this desktop.
    $p = Start-Process $path -ArgumentList '-lang', 'zh-Hant' -Credential ([pscredential]::new($user, $secure)) -WorkingDirectory $folder -LoadUserProfile -UseNewEnvironment -PassThru
    try {
        $hwnd = MainWindow $p.Id 60
        if ($hwnd -eq [IntPtr]::Zero) { throw "no window for the standard user; exited: $($p.HasExited)" }
        Front $hwnd
        Settle $hwnd
        $owner = Get-CimInstance Win32_Process -Filter "ProcessId = $($p.Id)" | Invoke-CimMethod -MethodName GetOwner
        Check ($owner.User -eq $user) "the process runs as '$($owner.User)'"
        Check ($null -ne (TryFind $hwnd (T 'onboardingWizardTitle') '')) "the new user's first run shows the welcome"
        WindowShot 'standard-user' $hwnd
        $profileDir = (Get-CimInstance Win32_UserProfile | Where-Object { $_.LocalPath -match [regex]::Escape($user) }).LocalPath
        Say "     profile: $profileDir"
        $log = Join-Path $profileDir 'AppData\Roaming\aghub-go-dev\logs\aghub.log'
        Check ((Test-Path $log) -and (Select-String -Quiet -SimpleMatch 'setup started' $log)) "its log is written under the Chinese profile: $log"
        if (Test-Path $log) { Copy-Item $log (Join-Path $Out 'standard-user-aghub.log'); Get-Content $log | Where-Object { $_ -match 'WARN|ERROR' } | ForEach-Object { Say "     log: $_" } }
        $after = (Get-ChildItem -Recurse $folder | ForEach-Object { "$($_.Name) $($_.Length)" }) -join ';'
        Check ($after -ceq $listing) "nothing is written beside the exe: $after"
    }
    finally {
        if (-not $p.HasExited) { Stop-Process -Id $p.Id -Force }
    }
}

# Sign-out and shutdown send these two to every top level window; after the
# second the process is ended. MyGo also saves the window's place by itself
# 300 ms after it settles, so the process is moved, told and ended within that,
# and the control shows that without the messages the place is then lost.
$settles = 300
function MoveThenEnd($app, [bool]$tell, [int]$x) {
    $windows = OwnWindows $app
    $main = AppWindow $app
    $clock = [Diagnostics.Stopwatch]::StartNew()
    [void][Env.Win]::SetWindowPos($app.hwnd, [IntPtr]::Zero, $x, 70, 1100, 700, 0x14)
    $moved = Bounds $app.hwnd
    if ($tell) {
        $answers = @(foreach ($w in $windows) { Send $w 0x11 0 })
        [void](Send $main 0x16 1)
    }
    if (-not $app.p.HasExited) { $app.p.Kill() } # as Windows would now
    $took = $clock.ElapsedMilliseconds
    $null = $app.p.WaitForExit(5000)
    if ($tell) { Check ($answers -notcontains 0) "$($app.run) - all $($windows.Count) windows agree to WM_QUERYENDSESSION" }
    @{ took = $took; moved = $moved }
}
foreach ($hidden in $false, $true) {
    $id = if ($hidden) { 'session end in the tray' } else { 'session end' }
    Scenario $id {
        foreach ($tell in $false, $true) {
            ResetProfile
            $app = StartApp "session-$([int]$hidden)-$([int]$tell)"
            [void][Env.Win]::SetWindowPos($app.hwnd, [IntPtr]::Zero, 60, 40, 1100, 700, 0x14)
            Start-Sleep -Seconds 1 # this place is saved
            $old = Bounds $app.hwnd
            if ($hidden) {
                [void][Env.Win]::PostMessage($app.hwnd, 0x10, [IntPtr]::Zero, [IntPtr]::Zero)
                if (-not (Until { -not [Env.Win]::IsWindowVisible($app.hwnd) })) { throw 'the window did not hide' }
            }
            $end = MoveThenEnd $app $tell 240
            $took = $end.took
            StopApp $app
            if ($took -ge $settles) { Check $false "$id - moving, telling and ending took $took ms, over the $settles ms in which only the messages can save the place"; continue }
            $app = StartApp "session-after-$([int]$hidden)-$([int]$tell)"
            $after = Bounds $app.hwnd
            StopApp $app
            if ($tell) { Check ($after -eq $end.moved) "$id - WM_ENDSESSION saves the window's place ($took ms after moving): the next start has it at $after, it was moved to $($end.moved) from $old" }
            else { Check ($after -eq $old) "$id - control: ended $took ms after moving without the messages, the move is lost: $after, before the move $old" }
        }
    }
}

# The messages Windows broadcasts; the machine itself does not sleep.
Scenario 'sleep and resume broadcast' {
    ResetProfile
    $app = StartApp 'sleep'
    $windows = OwnWindows $app
    foreach ($kind in 4, 18, 7) { foreach ($w in $windows) { [void](Send $w 0x218 $kind) }; Start-Sleep -Seconds 1 }
    $app.p.Refresh()
    Check (-not $app.p.HasExited -and $app.p.Responding) 'the app answers after suspend and resume'
    GoTo $app.hwnd 'mcpServers'
    Check ($null -ne (TryFind $app.hwnd 'github')) 'a page opens after resume'
    WindowShot 'sleep-resumed' $app.hwnd
}

# Whether the notification area holds the icon, shown or in its overflow: a
# change of nothing succeeds only for one it has.
function HasTrayIcon($app) {
    $data = [Env.NOTIFYICONDATA]::new()
    $data.cbSize = [Runtime.InteropServices.Marshal]::SizeOf($data)
    $data.hWnd = AppWindow $app
    $data.uID = 1
    [Env.Win]::Shell_NotifyIcon(1, [ref]$data)
}
# Where the icon is, nothing when the notification area does not say.
function TrayIcon($app) {
    $id = [Env.NOTIFYICONIDENTIFIER]::new()
    $id.cbSize = [Runtime.InteropServices.Marshal]::SizeOf($id)
    $id.hWnd = AppWindow $app
    $id.uID = 1
    $r = [Env.RECT]::new()
    if ([Env.Win]::Shell_NotifyIconGetRect([ref]$id, [ref]$r) -eq 0) { $r }
}
# The classic taskbar then shows every icon; it reads this as it starts, below.
Set-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer' EnableAutoTray 0 -Type DWord
Scenario 'Explorer restarted' {
    ResetProfile
    $app = StartApp 'explorer'
    Check (Until { HasTrayIcon $app } 15) 'the notification area has the tray icon'
    [void][Env.Win]::PostMessage($app.hwnd, 0x10, [IntPtr]::Zero, [IntPtr]::Zero)
    Check (Until { -not [Env.Win]::IsWindowVisible($app.hwnd) }) 'the window is in the tray'
    $old = @(Get-Process explorer -ErrorAction SilentlyContinue | ForEach-Object Id)
    Stop-Process -Name explorer -Force
    if (-not (Until { Get-Process explorer -ErrorAction SilentlyContinue | Where-Object { $old -notcontains $_.Id } } 15)) { Start-Process explorer.exe }
    if (-not (Until { [Env.Win]::FindWindow('Shell_TrayWnd', [NullString]::Value) -ne [IntPtr]::Zero } 60)) { throw 'the taskbar did not come back' }
    Check (Until { HasTrayIcon $app } 60) 'the tray icon comes back with Explorer'
    Start-Sleep -Seconds 5
    Shot 'explorer-restarted'
    TrayMessage $app 0x202; TrayMessage $app 0x202
    Check (Until { [Env.Win]::IsWindowVisible($app.hwnd) }) 'two clicks of the icon bring the window back'
    # A real click, when the icon sits on the taskbar and not in its overflow.
    [void][Env.Win]::PostMessage($app.hwnd, 0x10, [IntPtr]::Zero, [IntPtr]::Zero)
    $null = Until { -not [Env.Win]::IsWindowVisible($app.hwnd) }
    function DoubleClickIcon {
        $icon = TrayIcon $app
        if (-not $icon) { return $false }
        [Env.Win]::Move([int](($icon.Left + $icon.Right) / 2), [int](($icon.Top + $icon.Bottom) / 2)); Start-Sleep -Milliseconds 500
        foreach ($i in 1..2) { [Env.Win]::Button($false); [Env.Win]::Button($true); Start-Sleep -Milliseconds 80 }
        Say "     double click at $(Describe $icon)"
        Until { [Env.Win]::IsWindowVisible($app.hwnd) } 5
    }
    $icon = TrayIcon $app
    $clicked = DoubleClickIcon
    if (-not $clicked -and $icon) {
        # New icons wait in the overflow, whose button the rectangle was: open
        # it, then the icon has a rectangle of its own.
        KeyTap 0x1B 500
        ClickAt ([int](($icon.Left + $icon.Right) / 2)) ([int](($icon.Top + $icon.Bottom) / 2))
        Start-Sleep -Seconds 1
        Shot 'tray-overflow'
        $clicked = DoubleClickIcon
    }
    if ($clicked) { Check $true 'a real double click on the tray icon brings the window back' }
    else { Shot 'tray-real-click'; NotCovered 'a real mouse click on the tray icon' "no double click reached the icon (the taskbar keeps new icons in its overflow); see tray-real-click.png" }
}

Scenario 'a crash leaves a log and the next start is clean' {
    ResetProfile
    Remove-Item -Recurse -Force (Join-Path $data 'logs') -ErrorAction SilentlyContinue
    # aghub-crash.exe is this build with a goroutine that panics after a while.
    $p = Start-Process (Join-Path $Bin 'aghub-crash.exe') -ArgumentList '-lang', 'zh-Hant' -PassThru
    $null = $p.Handle
    Check ((MainWindow $p.Id) -ne [IntPtr]::Zero) 'the app is up before it crashes'
    if (-not $p.WaitForExit(60000)) { $p.Kill(); throw 'it did not crash' }
    Check ($p.ExitCode -ne 0) "exit code $($p.ExitCode)"
    $log = Join-Path $data 'logs\crash.log'
    $text = [string](Get-Content -Raw $log -ErrorAction SilentlyContinue)
    Check ($text -match 'ci: crash on purpose' -and $text -match 'goroutine \d+') 'crash.log holds the panic and its stack'
    if (Test-Path $log) { Copy-Item $log $Out }
    $app = StartApp 'after-crash'
    Check ($null -ne (TryFind $app.hwnd (T 'searchSkills') 'Edit')) 'the next start shows the page'
    StopApp $app
    $bad = @(Get-Content (Join-Path $Out 'after-crash.stderr.log') | Where-Object { $_ -match 'WARN|ERROR|panic' })
    Check ($bad.Count -eq 0) "the next start logs no problem: $($bad -join ' / ')"
}
NotCovered 'a real sign-out, shutdown and sleep' 'the job would end with them; their window messages are sent above'
FinishSuite
