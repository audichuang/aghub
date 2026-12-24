# Starts aghub.exe against the stub API on a Windows runner's desktop, captures
# the screen, types into the search field, works the window buttons and closes
# it. Images and logs go to -Out; the exit code is 1 when a check failed.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Out)
$ErrorActionPreference = 'Stop'

Add-Type -Namespace Win -Name Api -MemberDefinition @'
[StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
[StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
[DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr value);
[DllImport("user32.dll")] public static extern bool SystemParametersInfo(uint action, int param, IntPtr ptr, uint flags);
[DllImport("user32.dll")] public static extern uint GetDpiForWindow(IntPtr hwnd);
[DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hwnd);
[DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr hwnd, IntPtr after, int x, int y, int cx, int cy, uint flags);
[DllImport("user32.dll")] public static extern bool GetClientRect(IntPtr hwnd, out RECT rect);
[DllImport("user32.dll")] public static extern bool ClientToScreen(IntPtr hwnd, ref POINT point);
[DllImport("user32.dll")] public static extern bool IsZoomed(IntPtr hwnd);
[DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
[DllImport("user32.dll")] public static extern void mouse_event(uint flags, int dx, int dy, uint data, IntPtr extra);
[DllImport("user32.dll")] public static extern int GetSystemMetrics(int index);
[StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)] public struct DEVMODE {
    [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 32)] public string dmDeviceName;
    public ushort dmSpecVersion, dmDriverVersion, dmSize, dmDriverExtra;
    public uint dmFields, dmPositionX, dmPositionY, dmDisplayOrientation, dmDisplayFixedOutput;
    public short dmColor, dmDuplex, dmYResolution, dmTTOption, dmCollate;
    [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 32)] public string dmFormName;
    public ushort dmLogPixels;
    public uint dmBitsPerPel, dmPelsWidth, dmPelsHeight, dmDisplayFlags, dmDisplayFrequency, dmICMMethod,
        dmICMIntent, dmMediaType, dmDitherType, dmReserved1, dmReserved2, dmPanningWidth, dmPanningHeight;
}
[DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern bool EnumDisplaySettings(string device, int mode, ref DEVMODE settings);
[DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int ChangeDisplaySettings(ref DEVMODE settings, uint flags);
[DllImport("dwmapi.dll")] public static extern int DwmGetWindowAttribute(IntPtr hwnd, int attribute, out RECT rect, int size);
'@
# Per monitor v2, so that every coordinate below is a physical pixel.
[void][Win.Api]::SetProcessDpiAwarenessContext([IntPtr](-4))
Add-Type -AssemblyName System.Windows.Forms, System.Drawing, UIAutomationClient, UIAutomationTypes

New-Item -ItemType Directory -Force $Out | Out-Null
$Out = (Resolve-Path $Out).Path
$Bin = (Resolve-Path $Bin).Path
$failed = [Collections.Generic.List[string]]::new()
function Say([string]$line) { Write-Host $line; Add-Content (Join-Path $Out 'smoke.txt') $line }
function Check([bool]$ok, [string]$what) {
    if ($ok) { Say "ok   $what" } else { Say "FAIL $what"; $failed.Add($what) }
}

function Shot([string]$name, $rect) {
    $w = $rect.Right - $rect.Left
    $h = $rect.Bottom - $rect.Top
    $bitmap = [Drawing.Bitmap]::new($w, $h)
    $g = [Drawing.Graphics]::FromImage($bitmap)
    $g.CopyFromScreen($rect.Left, $rect.Top, 0, 0, $bitmap.Size)
    $bitmap.Save((Join-Path $Out "$name.png"))
    $g.Dispose()
    $bitmap.Dispose()
}
# Not Windows Forms' Screen: it keeps the size it first saw.
function ScreenRect {
    $r = [Win.Api+RECT]::new()
    $r.Right = [Win.Api]::GetSystemMetrics(0)
    $r.Bottom = [Win.Api]::GetSystemMetrics(1)
    $r
}
function WindowShot([string]$name, $hwnd) {
    $r = [Win.Api+RECT]::new()
    [void][Win.Api]::DwmGetWindowAttribute($hwnd, 9, [ref]$r, 16) # extended frame bounds
    Shot $name $r
}
function Click([int]$x, [int]$y) {
    [void][Win.Api]::SetCursorPos($x, $y)
    Start-Sleep -Milliseconds 200
    [Win.Api]::mouse_event(2, 0, 0, 0, [IntPtr]::Zero) # left down, up
    [Win.Api]::mouse_event(4, 0, 0, 0, [IntPtr]::Zero)
    Start-Sleep -Milliseconds 800
}
# The index-th window button from the right edge: MyGo draws them 46x32 DIPs.
function ClickCaption($hwnd, [int]$index) {
    $client = [Win.Api+RECT]::new()
    [void][Win.Api]::GetClientRect($hwnd, [ref]$client)
    $origin = [Win.Api+POINT]::new()
    [void][Win.Api]::ClientToScreen($hwnd, [ref]$origin)
    $scale = [Win.Api]::GetDpiForWindow($hwnd) / 96
    Click ([int]($origin.X + $client.Right - (46 * $index + 23) * $scale)) ([int]($origin.Y + 16 * $scale))
}

# Its name is in the interface language.
function SearchField($hwnd) {
    $root = [Windows.Automation.AutomationElement]::FromHandle($hwnd)
    $isEdit = [Windows.Automation.PropertyCondition]::new(
        [Windows.Automation.AutomationElement]::ControlTypeProperty, [Windows.Automation.ControlType]::Edit)
    foreach ($try in 1..20) {
        $field = $root.FindFirst([Windows.Automation.TreeScope]::Descendants, $isEdit)
        if ($field) { return $field }
        Start-Sleep -Milliseconds 500
    }
}

# Through UI Automation, so the check does not depend on where the field is.
function TypeInSearch($hwnd, [string]$run) {
    $field = SearchField $hwnd
    Check ($null -ne $field) "$run search field is in the UI Automation tree"
    if (-not $field) { return }
    $box = $field.Current.BoundingRectangle
    Say "     $run search field '$($field.Current.Name)' at $box"
    Click ([int]($box.X + $box.Width / 2)) ([int]($box.Y + $box.Height / 2))
    foreach ($text in 'doc', '技能') {
        [Windows.Forms.SendKeys]::SendWait('^a')
        [Windows.Forms.SendKeys]::SendWait($text)
        Start-Sleep -Seconds 1
        $value = $field.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).Current.Value
        Check ($value -ceq $text) "$run typed '$text', the field holds '$value'"
        WindowShot "$run-typed-$(if ($text -eq 'doc') { 'latin' } else { 'chinese' })" $hwnd
    }
}

function Run([string]$run, [string[]]$arguments, [string]$close, [int]$dpi, [switch]$type, [switch]$maximize) {
    $start = @{
        FilePath               = Join-Path $Bin 'aghub.exe'
        PassThru               = $true
        RedirectStandardOutput = Join-Path $Out "$run.stdout.log"
        RedirectStandardError  = Join-Path $Out "$run.stderr.log"
    }
    if ($arguments) { $start.ArgumentList = $arguments }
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
        [void][Win.Api]::SetWindowPos($hwnd, [IntPtr](-1), 0, 0, 0, 0, 0x41) # topmost, keep the size
        [void][Win.Api]::SetForegroundWindow($hwnd)
        Start-Sleep -Seconds 8
        $p.Refresh()
        Check (-not $p.HasExited -and $p.Responding) "$run alive and responding after 8 s"
        if ($p.HasExited) { return }
        $got = [Win.Api]::GetDpiForWindow($hwnd)
        Check ($got -eq $dpi) "$run window DPI $got, want $dpi"
        $client = [Win.Api+RECT]::new()
        [void][Win.Api]::GetClientRect($hwnd, [ref]$client)
        Say "     $run client $($client.Right)x$($client.Bottom) px, working set $([int]($p.WorkingSet64 / 1MB)) MB"
        WindowShot "$run-window" $hwnd
        $named = SearchField $hwnd
        if ($named) { Say "     $run search field is named '$($named.Current.Name)'" }
        Shot "$run-screen" (ScreenRect)
        if ($maximize) {
            ClickCaption $hwnd 1
            Check ([Win.Api]::IsZoomed($hwnd)) "$run maximize button maximizes"
            WindowShot "$run-maximized" $hwnd
            ClickCaption $hwnd 1
            Check (-not [Win.Api]::IsZoomed($hwnd)) "$run restore button restores"
        }
        if ($type) { TypeInSearch $hwnd $run }
        if ($close -eq 'button') { ClickCaption $hwnd 0 } else { [void]$p.CloseMainWindow() }
        $exited = $p.WaitForExit(15000)
        Check $exited "$run exits after closing by $close"
        if ($exited) { Check ($p.ExitCode -eq 0) "$run exit code $($p.ExitCode)" }
    }
    finally {
        if (-not $p.HasExited) { $p.Kill() }
        Get-Content $start.RedirectStandardError | ForEach-Object { Say "     $run stderr: $_" }
    }
}

# The runner's desktop starts at 1024x768, too small for the 1200x800 window.
$modes = for ($i = 0; ; $i++) {
    $mode = [Win.Api+DEVMODE]::new()
    $mode.dmSize = [Runtime.InteropServices.Marshal]::SizeOf($mode)
    if (-not [Win.Api]::EnumDisplaySettings($null, $i, [ref]$mode)) { break }
    if ($mode.dmBitsPerPel -eq 32 -and $mode.dmPelsWidth -le 1920) { $mode }
}
$best = $modes | Sort-Object { $_.dmPelsWidth * $_.dmPelsHeight } | Select-Object -Last 1
if ($best) { Say "     set $($best.dmPelsWidth)x$($best.dmPelsHeight): $([Win.Api]::ChangeDisplaySettings([ref]$best, 0))" }
Start-Sleep -Seconds 3
$os = Get-CimInstance Win32_OperatingSystem
$screen = ScreenRect
Say "$($os.Caption) $($os.Version); screen $($screen.Right)x$($screen.Bottom); culture $((Get-Culture).Name)"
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
    Run '100-light' @('-lang', 'zh-Hant') 'button' 96 -type -maximize
    # No -lang: what the system's languages give.
    Run '100-default-lang' @() 'WM_CLOSE' 96
    # Ask for a Traditional Chinese desktop without its language pack. The log
    # tells whether the window followed; a runner may not let it.
    $desktop = 'HKCU:\Control Panel\Desktop'
    Set-ItemProperty $desktop PreferredUILanguages -Type MultiString -Value @('zh-TW')
    Run '100-zh-system' @() 'WM_CLOSE' 96
    Remove-ItemProperty $desktop PreferredUILanguages
    Theme 0
    Run '100-dark' @('-lang', 'zh-Hant') 'WM_CLOSE' 96 -type

    # SPI_SETLOGICALDPIOVERRIDE, undocumented: steps from the recommended
    # scaling, 2 is 150% here. It applies without signing out.
    $set = [Win.Api]::SystemParametersInfo(0x9F, 2, [IntPtr]::Zero, 1)
    Say "150% scaling requested: $set"
    if ($set) {
        Start-Sleep -Seconds 3
        Theme 1
        Run '150-light' @('-lang', 'zh-Hant') 'button' 144 -type -maximize
    }
}
finally {
    [void][Win.Api]::SystemParametersInfo(0x9F, 0, [IntPtr]::Zero, 1)
    Stop-Process -Id $stub.Id -Force
}

if ($failed.Count) { Say "$($failed.Count) check(s) failed"; exit 1 }
Say 'all checks passed'
