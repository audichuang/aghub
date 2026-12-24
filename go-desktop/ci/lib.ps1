# Shared by windows-smoke.ps1 and e2e/: dot-source it. Say and Check write to
# $script:ReportFile and collect in $script:failed.
Add-Type -Namespace Win -Name Api -MemberDefinition @'
[StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
[StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
[DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr value);
[DllImport("user32.dll")] public static extern bool SystemParametersInfo(uint action, int param, IntPtr ptr, uint flags);
[DllImport("user32.dll", EntryPoint = "SystemParametersInfo")] public static extern bool GetWorkArea(uint action, int param, ref RECT rect, uint flags);
[DllImport("user32.dll")] public static extern uint GetDpiForWindow(IntPtr hwnd);
[DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hwnd);
[DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr hwnd, IntPtr after, int x, int y, int cx, int cy, uint flags);
[DllImport("user32.dll")] public static extern bool GetClientRect(IntPtr hwnd, out RECT rect);
[DllImport("user32.dll")] public static extern bool ClientToScreen(IntPtr hwnd, ref POINT point);
[DllImport("user32.dll")] public static extern bool IsZoomed(IntPtr hwnd);
[DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
[DllImport("user32.dll")] public static extern void mouse_event(uint flags, int dx, int dy, int data, IntPtr extra);
[DllImport("user32.dll")] public static extern bool IsHungAppWindow(IntPtr hwnd);
[DllImport("user32.dll")] public static extern IntPtr SendMessageTimeout(IntPtr hwnd, uint message, IntPtr wp, IntPtr lp, uint flags, uint timeout, out IntPtr result);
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
[DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr hwnd);
[DllImport("user32.dll")] public static extern bool IsIconic(IntPtr hwnd);
[DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
[DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindow(string className, string title);
[DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr hwnd, out RECT rect);
[DllImport("user32.dll")] public static extern bool PostMessage(IntPtr hwnd, uint message, IntPtr wp, IntPtr lp);
[DllImport("user32.dll")] public static extern bool AllowSetForegroundWindow(uint process);
public delegate bool EnumProc(IntPtr hwnd, IntPtr lp);
[DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc callback, IntPtr lp);
[DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint process);
[DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr hwnd, char[] name, int max);
[DllImport("user32.dll")] public static extern IntPtr GetWindow(IntPtr hwnd, uint relation);
public static IntPtr FindShown(uint process, string className) {
    IntPtr found = IntPtr.Zero;
    EnumWindows(delegate(IntPtr hwnd, IntPtr lp) {
        uint owner;
        GetWindowThreadProcessId(hwnd, out owner);
        char[] name = new char[64];
        if (owner == process && IsWindowVisible(hwnd) && new string(name, 0, GetClassName(hwnd, name, name.Length)) == className) found = hwnd;
        return found == IntPtr.Zero;
    }, IntPtr.Zero);
    return found;
}
// The top level window of a class in a process, shown or not.
public static IntPtr Find(uint process, string className) {
    IntPtr found = IntPtr.Zero;
    EnumWindows(delegate(IntPtr hwnd, IntPtr lp) {
        uint owner;
        GetWindowThreadProcessId(hwnd, out owner);
        char[] name = new char[64];
        if (owner == process && new string(name, 0, GetClassName(hwnd, name, name.Length)) == className) found = hwnd;
        return found == IntPtr.Zero;
    }, IntPtr.Zero);
    return found;
}
'@
# Per monitor v2, so that every coordinate below is a physical pixel.
[void][Win.Api]::SetProcessDpiAwarenessContext([IntPtr](-4))
Add-Type -AssemblyName System.Windows.Forms, System.Drawing, UIAutomationClient, UIAutomationTypes

$failed = [Collections.Generic.List[string]]::new()
function Say([string]$line) { Write-Host $line; Add-Content $script:ReportFile $line -Encoding utf8 }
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
function FrameRect($hwnd) {
    $r = [Win.Api+RECT]::new()
    [void][Win.Api]::DwmGetWindowAttribute($hwnd, 9, [ref]$r, 16) # extended frame bounds
    $r
}
function WindowShot([string]$name, $hwnd) { Shot $name (FrameRect $hwnd) }
function Click([int]$x, [int]$y) {
    [void][Win.Api]::SetCursorPos($x, $y)
    Start-Sleep -Milliseconds 200
    [Win.Api]::mouse_event(2, 0, 0, 0, [IntPtr]::Zero) # left down, up
    [Win.Api]::mouse_event(4, 0, 0, 0, [IntPtr]::Zero)
    Start-Sleep -Milliseconds 800
}
function Until([scriptblock]$test) {
    foreach ($try in 1..50) {
        if (& $test) { return $true }
        Start-Sleep -Milliseconds 200
    }
    $false
}

# What the notification area posts to MyGo's application window for its first
# icon (WM_APP + 3): the runner has no reliable way to click the icon itself.
function TrayMessage($p, [int]$mouse) {
    $app = [Win.Api]::Find($p.Id, 'MyGoApp')
    [void][Win.Api]::AllowSetForegroundWindow($p.Id)
    [void][Win.Api]::PostMessage($app, 0x8003, [IntPtr]1, [IntPtr]$mouse)
}
function TrayDoubleClick($p) {
    TrayMessage $p 0x202 # left button up, twice
    TrayMessage $p 0x202
}
# The index-th item of the tray menu: show, then quit.
function TrayMenu($p, [int]$index, [string]$shot) {
    TrayMessage $p 0x205 # right button up
    Start-Sleep -Seconds 1
    if ($shot) { Shot $shot (ScreenRect) }
    $app = [Win.Api]::Find($p.Id, 'MyGoApp')
    foreach ($key in @(0x28) * $index + 0x0D) { # down, then enter
        [void][Win.Api]::PostMessage($app, 0x100, [IntPtr]$key, [IntPtr]::Zero)
        Start-Sleep -Milliseconds 200
    }
}
function Quit($p, [string]$run) {
    TrayMenu $p 2 "$run-tray-menu"
    $exited = $p.WaitForExit(15000)
    Check $exited "$run exits by the tray menu's Quit"
    if ($exited) { Check ($p.ExitCode -eq 0) "$run exit code $($p.ExitCode)" }
}
# The window exists whether or not it shows.
function MainWindow($p) {
    $null = Until { [Win.Api]::Find($p.Id, 'MyGoWindow') -ne [IntPtr]::Zero }
    [Win.Api]::Find($p.Id, 'MyGoWindow')
}
# The runner's desktop starts at 1024x768, too small for the 1200x800 window.
function Set-BestResolution {
$modes = for ($i = 0; ; $i++) {
    $mode = [Win.Api+DEVMODE]::new()
    $mode.dmSize = [Runtime.InteropServices.Marshal]::SizeOf($mode)
    if (-not [Win.Api]::EnumDisplaySettings([NullString]::Value, $i, [ref]$mode)) { break }
    if ($mode.dmBitsPerPel -eq 32 -and $mode.dmPelsWidth -le 1920) { $mode }
}
$best = $modes | Sort-Object { $_.dmPelsWidth * $_.dmPelsHeight } | Select-Object -Last 1
if ($best) { Say "     set $($best.dmPelsWidth)x$($best.dmPelsHeight): $([Win.Api]::ChangeDisplaySettings([ref]$best, 0))" }
Start-Sleep -Seconds 3
}
$theme = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize'
function Theme([int]$light) {
    New-Item -Path $theme -Force -ErrorAction SilentlyContinue | Out-Null
    Set-ItemProperty $theme AppsUseLightTheme $light
    Set-ItemProperty $theme SystemUsesLightTheme $light
}

