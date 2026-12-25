# Shared by the suites of ci/env and ci/windows-smoke.ps1, which dot-source it after param(). Everything
# here drives a throwaway runner: it changes the registry, the display and the
# system's settings.
$ErrorActionPreference = 'Stop'

Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
namespace Env {
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
  [StructLayout(LayoutKind.Sequential)] public struct MOUSEINPUT { public int dx, dy; public uint data, flags, time; public IntPtr extra; }
  [StructLayout(LayoutKind.Sequential)] public struct KEYBDINPUT { public ushort vk, scan; public uint flags, time; public IntPtr extra; }
  [StructLayout(LayoutKind.Explicit)] public struct INPUTUNION { [FieldOffset(0)] public MOUSEINPUT mi; [FieldOffset(0)] public KEYBDINPUT ki; }
  [StructLayout(LayoutKind.Sequential)] public struct INPUT { public uint type; public INPUTUNION u; }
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
  [StructLayout(LayoutKind.Sequential)] public struct NOTIFYICONIDENTIFIER { public uint cbSize; public IntPtr hWnd; public uint uID; public Guid guidItem; }
  [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)] public struct NOTIFYICONDATA {
    public uint cbSize; public IntPtr hWnd; public uint uID, uFlags, uCallbackMessage; public IntPtr hIcon;
    [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 128)] public string szTip;
    public uint dwState, dwStateMask;
    [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 256)] public string szInfo;
    public uint uVersion;
    [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 64)] public string szInfoTitle;
    public uint dwInfoFlags; public Guid guidItem; public IntPtr hBalloonIcon;
  }
  [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)] public struct HIGHCONTRAST { public uint cbSize, dwFlags; [MarshalAs(UnmanagedType.LPWStr)] public string scheme; }

  [ComImport, Guid("71C6E74C-0F28-11D8-A82A-00065B84435C"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
  public interface IProfileMgr {
    [PreserveSig] int ActivateProfile(uint type, ushort langid, ref Guid clsid, ref Guid profile, IntPtr hkl, uint flags);
  }

  public static class Win {
    [DllImport("shell32.dll", CharSet = CharSet.Unicode)] public static extern bool Shell_NotifyIcon(uint message, ref NOTIFYICONDATA data);
    [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr value);
    [DllImport("user32.dll")] public static extern bool SystemParametersInfo(uint action, uint param, IntPtr ptr, uint flags);
    [DllImport("user32.dll", EntryPoint = "SystemParametersInfo")] public static extern bool GetWorkArea(uint action, uint param, ref RECT rect, uint flags);
    [DllImport("user32.dll", EntryPoint = "SystemParametersInfo", CharSet = CharSet.Unicode)] public static extern bool SetHighContrast(uint action, uint param, ref HIGHCONTRAST hc, uint flags);
    [DllImport("user32.dll")] public static extern uint GetDpiForWindow(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] public static extern bool AllowSetForegroundWindow(int process);
    [DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr hwnd, IntPtr after, int x, int y, int cx, int cy, uint flags);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr hwnd, out RECT rect);
    [DllImport("user32.dll")] public static extern bool GetClientRect(IntPtr hwnd, out RECT rect);
    [DllImport("user32.dll")] public static extern bool ClientToScreen(IntPtr hwnd, ref POINT point);
    [DllImport("user32.dll")] public static extern int GetMenuItemCount(IntPtr menu);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetMenuString(IntPtr menu, uint item, char[] text, int max, uint flags);
    // The items of a popup menu window of any process (MN_GETHMENU).
    public static string[] MenuItems(IntPtr window) {
      IntPtr menu; SendMessageTimeout(window, 0x01E1, IntPtr.Zero, IntPtr.Zero, 2, 5000, out menu);
      var list = new System.Collections.Generic.List<string>();
      for (uint i = 0; menu != IntPtr.Zero && i < GetMenuItemCount(menu); i++) {
        char[] n = new char[256]; list.Add(new string(n, 0, GetMenuString(menu, i, n, n.Length, 0x400)));
      }
      return list.ToArray();
    }
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool IsZoomed(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hwnd, int cmd);
    [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr hwnd, uint message, IntPtr wp, IntPtr lp);
    [DllImport("user32.dll")] public static extern IntPtr SendMessageTimeout(IntPtr hwnd, uint message, IntPtr wp, IntPtr lp, uint flags, uint timeout, out IntPtr result);
    [DllImport("user32.dll", CharSet = CharSet.Unicode, EntryPoint = "SendMessageTimeoutW")] public static extern IntPtr SendMessageTimeoutString(IntPtr hwnd, uint message, IntPtr wp, string lp, uint flags, uint timeout, out IntPtr result);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindow(string className, string title);
    public delegate bool EnumProc(IntPtr hwnd, IntPtr lp);
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc callback, IntPtr lp);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint process);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr hwnd, char[] name, int max);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr hwnd, char[] text, int max);
    [DllImport("user32.dll")] public static extern int GetSystemMetrics(int index);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern bool EnumDisplaySettings(string device, int mode, ref DEVMODE settings);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int ChangeDisplaySettings(ref DEVMODE settings, uint flags);
    [DllImport("dwmapi.dll")] public static extern int DwmGetWindowAttribute(IntPtr hwnd, int attribute, out RECT rect, int size);
    [DllImport("user32.dll")] public static extern IntPtr GetKeyboardLayout(uint thread);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr LoadKeyboardLayout(string id, uint flags);
    [DllImport("user32.dll")] public static extern uint MapVirtualKey(uint code, uint type);
    [DllImport("user32.dll", SetLastError = true)] public static extern uint SendInput(uint n, INPUT[] inputs, int size);
    [DllImport("shell32.dll")] public static extern int Shell_NotifyIconGetRect(ref NOTIFYICONIDENTIFIER id, out RECT rect);

    static void Send(INPUT i) {
      if (SendInput(1, new INPUT[] { i }, Marshal.SizeOf(typeof(INPUT))) != 1) throw new Exception("SendInput failed: " + Marshal.GetLastWin32Error());
    }
    // A virtual key as the keyboard sends it, with its scan code: input methods read both.
    public static void Key(int vk, bool up) {
      INPUT i = new INPUT(); i.type = 1;
      bool extended = (vk >= 0x21 && vk <= 0x2E) || vk == 0x5B;
      i.u.ki.vk = (ushort)vk; i.u.ki.scan = (ushort)MapVirtualKey((uint)vk, 0);
      i.u.ki.flags = (up ? 2u : 0u) | (extended ? 1u : 0u);
      Send(i);
    }
    // Text as characters, whatever the keyboard layout.
    public static void Unicode(string text) {
      foreach (char c in text) {
        for (uint up = 0; up < 2; up++) {
          INPUT i = new INPUT(); i.type = 1; i.u.ki.scan = c; i.u.ki.flags = 4u | (up * 2u); Send(i);
        }
      }
    }
    public static void Move(int x, int y) {
      int vx = GetSystemMetrics(76), vy = GetSystemMetrics(77), vw = GetSystemMetrics(78), vh = GetSystemMetrics(79);
      INPUT i = new INPUT(); i.type = 0;
      i.u.mi.dx = (int)Math.Ceiling((x - vx) * 65535.0 / (vw - 1));
      i.u.mi.dy = (int)Math.Ceiling((y - vy) * 65535.0 / (vh - 1));
      i.u.mi.flags = 0x0001 | 0x8000 | 0x4000;
      Send(i);
    }
    // The wheel tilted to the right, one notch at a time.
    public static void ScrollRight(int notches) {
      for (; notches > 0; notches--) { INPUT i = new INPUT(); i.type = 0; i.u.mi.data = 120; i.u.mi.flags = 0x1000; Send(i); }
    }
    public static void Button(bool up) { INPUT i = new INPUT(); i.type = 0; i.u.mi.flags = up ? 4u : 2u; Send(i); }

    public static IntPtr[] Windows(uint process) {
      var list = new System.Collections.Generic.List<IntPtr>();
      EnumWindows(delegate(IntPtr hwnd, IntPtr lp) {
        uint owner; GetWindowThreadProcessId(hwnd, out owner);
        if (process == 0 || owner == process) list.Add(hwnd);
        return true;
      }, IntPtr.Zero);
      return list.ToArray();
    }
    public static string ClassName(IntPtr hwnd) { char[] n = new char[256]; return new string(n, 0, GetClassName(hwnd, n, n.Length)); }
    public static string Title(IntPtr hwnd) { char[] n = new char[256]; return new string(n, 0, GetWindowText(hwnd, n, n.Length)); }

    // TF_PROFILETYPE_INPUTPROCESSOR for the whole session.
    public static int ActivateInputMethod(ushort langid, string clsid, string profile) {
      var type = Type.GetTypeFromCLSID(new Guid("33C53A50-F456-4884-B049-85FD643ECFED"));
      var mgr = (IProfileMgr)Activator.CreateInstance(type);
      Guid c = new Guid(clsid), p = new Guid(profile);
      return mgr.ActivateProfile(1, langid, ref c, ref p, IntPtr.Zero, 0x20000000u | 0x00000004u);
    }

    // {changed pixels, left, top, right, bottom} of two 32 bit pictures, leaving out a rectangle.
    public static int[] Diff(byte[] a, byte[] b, int w, int h, int exLeft, int exTop, int exRight, int exBottom) {
      int n = 0, l = w, t = h, r = 0, bottom = 0;
      for (int y = 0; y < h; y++) for (int x = 0; x < w; x++) {
        if (x >= exLeft && x < exRight && y >= exTop && y < exBottom) continue;
        int i = (y * w + x) * 4;
        if (Math.Abs(a[i] - b[i]) + Math.Abs(a[i + 1] - b[i + 1]) + Math.Abs(a[i + 2] - b[i + 2]) > 24) {
          n++; if (x < l) l = x; if (y < t) t = y; if (x + 1 > r) r = x + 1; if (y + 1 > bottom) bottom = y + 1;
        }
      }
      return new int[] { n, l, t, r, bottom };
    }
    // WCAG contrast of the darkest and lightest pixel.
    public static double Contrast(byte[] a) {
      double lo = 1, hi = 0;
      for (int i = 0; i + 3 < a.Length; i += 4) {
        double v = 0.0722 * Lin(a[i]) + 0.7152 * Lin(a[i + 1]) + 0.2126 * Lin(a[i + 2]);
        if (v < lo) lo = v; if (v > hi) hi = v;
      }
      return (hi + 0.05) / (lo + 0.05);
    }
    static double Lin(byte c) { double s = c / 255.0; return s <= 0.04045 ? s / 12.92 : Math.Pow((s + 0.055) / 1.055, 2.4); }
  }
}
'@
# Per monitor v2, so that every coordinate below is a physical pixel.
[void][Env.Win]::SetProcessDpiAwarenessContext([IntPtr](-4))
Add-Type -AssemblyName System.Windows.Forms, System.Drawing, UIAutomationClient, UIAutomationTypes
[Console]::OutputEncoding = [Text.Encoding]::UTF8

New-Item -ItemType Directory -Force $Out | Out-Null
$Out = (Resolve-Path $Out).Path
$Bin = (Resolve-Path $Bin).Path
$Exe = Join-Path $Bin 'aghub.exe'
$Root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$script:Passed = 0
$script:Failed = [Collections.Generic.List[string]]::new()
$script:Gaps = [Collections.Generic.List[string]]::new()
$script:Apps = [Collections.Generic.List[object]]::new()

# Strings of the interface by their key, so that no suite spells them out.
$script:Locales = @{}
function T([string]$key, [string]$lang = 'zh-Hant') {
    if (-not $script:Locales[$lang]) {
        $script:Locales[$lang] = Get-Content -Raw -Encoding utf8 (Join-Path $Root "internal/assets/locales/$lang.json") | ConvertFrom-Json -AsHashtable
    }
    $v = $script:Locales[$lang]
    if ($v.ContainsKey($key)) { return $v[$key] }
    foreach ($part in $key.Split('.')) { $v = $v[$part] }
    if ($null -eq $v) { throw "no string $key in $lang" }
    $v
}

function Say([string]$line) { Write-Host $line; Add-Content -Encoding utf8 (Join-Path $Out "$script:Suite.txt") $line }
function Check([bool]$ok, [string]$what) {
    if ($ok) { $script:Passed++; Say "ok   $what" } else { Say "FAIL $what"; $script:Failed.Add($what) }
}
function NotCovered([string]$name, [string]$why) { Say "NOT COVERED $name - $why"; $script:Gaps.Add("$name - $why") }
# What a run saw and does not judge, in the job summary too.
$script:Seen = [Collections.Generic.List[string]]::new()
function Observe([string]$what) { Say "     OBSERVED: $what"; if (-not $script:Seen.Contains($what)) { $script:Seen.Add($what) } }

function Until([scriptblock]$test, [int]$seconds = 10) {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    do {
        if (& $test) { return $true }
        Start-Sleep -Milliseconds 200
    } while ($clock.Elapsed.TotalSeconds -lt $seconds)
    $false
}

# ---- screen ----
function ScreenRect {
    $r = [Env.RECT]::new()
    $r.Right = [Env.Win]::GetSystemMetrics(0)
    $r.Bottom = [Env.Win]::GetSystemMetrics(1)
    $r
}
function Rect([int]$l, [int]$t, [int]$r, [int]$b) {
    $x = [Env.RECT]::new(); $x.Left = $l; $x.Top = $t; $x.Right = $r; $x.Bottom = $b; $x
}
function FrameRect($hwnd) {
    $r = [Env.RECT]::new()
    [void][Env.Win]::DwmGetWindowAttribute($hwnd, 9, [ref]$r, 16)
    $r
}
function WindowRect($hwnd) { $r = [Env.RECT]::new(); [void][Env.Win]::GetWindowRect($hwnd, [ref]$r); $r }
function WorkArea { $r = [Env.RECT]::new(); [void][Env.Win]::GetWorkArea(0x30, 0, [ref]$r, 0); $r }
function Describe($r) { "$($r.Left),$($r.Top) $($r.Right - $r.Left)x$($r.Bottom - $r.Top)" }
function Grab($r) {
    $w = [Math]::Max(1, $r.Right - $r.Left); $h = [Math]::Max(1, $r.Bottom - $r.Top)
    $bitmap = [Drawing.Bitmap]::new($w, $h, [Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $g = [Drawing.Graphics]::FromImage($bitmap)
    $g.CopyFromScreen($r.Left, $r.Top, 0, 0, $bitmap.Size)
    $g.Dispose()
    $bitmap
}
function Shot([string]$name, $r = (ScreenRect)) {
    try { $b = Grab $r; $b.Save((Join-Path $Out "$name.png")); $b.Dispose() }
    catch { Say "     no picture $name - $($_.Exception.Message)" }
}
function WindowShot([string]$name, $hwnd) { Shot $name (FrameRect $hwnd) }
function Bytes($bitmap) {
    $area = [Drawing.Rectangle]::new(0, 0, $bitmap.Width, $bitmap.Height)
    $data = $bitmap.LockBits($area, [Drawing.Imaging.ImageLockMode]::ReadOnly, [Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $bytes = [byte[]]::new($bitmap.Width * $bitmap.Height * 4)
    [Runtime.InteropServices.Marshal]::Copy($data.Scan0, $bytes, 0, $bytes.Length)
    $bitmap.UnlockBits($data)
    , $bytes
}
# How two pictures of the same size differ, outside a rectangle of theirs.
function PictureDiff($a, $b, $exclude = (Rect 0 0 0 0)) {
    if ($a.Size -ne $b.Size) { return @{ Count = $a.Width * $a.Height; Box = (Rect 0 0 $a.Width $a.Height) } }
    $d = [Env.Win]::Diff((Bytes $a), (Bytes $b), $a.Width, $a.Height, $exclude.Left, $exclude.Top, $exclude.Right, $exclude.Bottom)
    @{ Count = $d[0]; Box = (Rect $d[1] $d[2] $d[3] $d[4]) }
}

# ---- input ----
function KeyTap([int]$vk, [int]$pause = 60) {
    [Env.Win]::Key($vk, $false); [Env.Win]::Key($vk, $true); Start-Sleep -Milliseconds $pause
}
function Chord([int[]]$mods, [int]$vk) {
    foreach ($m in $mods) { [Env.Win]::Key($m, $false) }
    KeyTap $vk 30
    [array]::Reverse($mods)
    foreach ($m in $mods) { [Env.Win]::Key($m, $true) }
    Start-Sleep -Milliseconds 200
}
# Letters, digits, space and slash of a US keyboard, as key presses.
function TypeKeys([string]$keys) {
    foreach ($c in $keys.ToCharArray()) {
        $vk = switch ($c) { ' ' { 0x20 } '/' { 0xBF } '-' { 0xBD } ';' { 0xBA } ',' { 0xBC } '.' { 0xBE } default { [int][char]::ToUpperInvariant($c) } }
        KeyTap $vk 90
    }
    Start-Sleep -Milliseconds 700
}
function Unicode([string]$text) { [Env.Win]::Unicode($text); Start-Sleep -Milliseconds 500 }
function ClickAt([int]$x, [int]$y) {
    [Env.Win]::Move($x, $y); Start-Sleep -Milliseconds 100
    [Env.Win]::Button($false); Start-Sleep -Milliseconds 50; [Env.Win]::Button($true)
    Start-Sleep -Milliseconds 600
}
function Drag([int]$x, [int]$y, [int]$toX, [int]$toY) {
    [Env.Win]::Move($x, $y); Start-Sleep -Milliseconds 200
    [Env.Win]::Button($false); Start-Sleep -Milliseconds 200
    foreach ($i in 1..20) {
        [Env.Win]::Move([int]($x + ($toX - $x) * $i / 20), [int]($y + ($toY - $y) * $i / 20))
        Start-Sleep -Milliseconds 30
    }
    Start-Sleep -Milliseconds 200; [Env.Win]::Button($true); Start-Sleep -Seconds 1
}

# ---- UI Automation ----
function UiaRoot($hwnd) { [Windows.Automation.AutomationElement]::FromHandle($hwnd) }
function UiaAll($hwnd) {
    # A walk fails now and then with "Unrecognized error" while the tree changes under it.
    foreach ($try in 1..3) {
        try { return (UiaRoot $hwnd).FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.Condition]::TrueCondition) }
        catch { if ($try -eq 3) { throw }; Start-Sleep -Milliseconds 500 }
    }
}
function TypeOf($e) { $e.Current.ControlType.ProgrammaticName -replace '^ControlType\.', '' }
function Id($e) { $e.GetRuntimeId() -join '.' }
function Label($e) { if (-not $e) { '(none)' } else { try { "$(TypeOf $e) '$($e.Current.Name)'" } catch { '(gone)' } } }
function TryFind($hwnd, [string]$name, [string]$type) {
    $c = [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty, $name)
    if ($type) {
        $c = [Windows.Automation.AndCondition]::new($c, [Windows.Automation.PropertyCondition]::new(
                [Windows.Automation.AutomationElement]::ControlTypeProperty, [Windows.Automation.ControlType]::$type))
    }
    (UiaRoot $hwnd).FindFirst([Windows.Automation.TreeScope]::Descendants, $c)
}
function Find($hwnd, [string]$name, [string]$type, [int]$seconds = 10) {
    $null = Until { TryFind $hwnd $name $type } $seconds
    $e = TryFind $hwnd $name $type
    if (-not $e) { throw "no $type named '$name' in the window" }
    $e
}
function Box($e) {
    $b = $e.Current.BoundingRectangle
    # What is scrolled out of sight has the empty rectangle, at infinity.
    if ($b.IsEmpty) { return Rect 0 0 0 0 }
    Rect ([int]$b.X) ([int]$b.Y) ([int]($b.X + $b.Width)) ([int]($b.Y + $b.Height))
}
# On Windows 11 ARM64 the arm64 build's elements come back with an empty
# rectangle, a MyGo defect (ci/upstream/arm64rect). The rest of the suite then
# acts through UI Automation patterns, and leaves out what needs positions.
function HasRect($e) {
    if ($e.Current.BoundingRectangle.Width -gt 0) { return $true }
    if (-not $script:NoRects) {
        $script:NoRects = $true
        Observe "UI Automation gives the app's elements no rectangle (all are 0,0,0,0 on this image)"
        NotCovered 'what needs positions on screen (this build)' 'mouse clicks on controls, visible focus, contrast, text overlap, composition drawn inside the field and the place of the candidate window: the app gives UI Automation no rectangles here; the x64 job of this suite runs them on this image under emulation'
    }
    $false
}
function Click($e) {
    if (HasRect $e) { $b = Box $e; ClickAt ([int](($b.Left + $b.Right) / 2)) ([int](($b.Top + $b.Bottom) / 2)); return }
    $p = $null
    if ($e.TryGetCurrentPattern([Windows.Automation.InvokePattern]::Pattern, [ref]$p)) { $p.Invoke() }
    elseif ($e.TryGetCurrentPattern([Windows.Automation.SelectionItemPattern]::Pattern, [ref]$p)) { $p.Select() }
    else { $e.SetFocus() }
    Start-Sleep -Milliseconds 600
}
function ValueOf($e) {
    $p = $null
    if ($e.TryGetCurrentPattern([Windows.Automation.ValuePattern]::Pattern, [ref]$p)) { return [string]$p.Current.Value }
    if ($e.TryGetCurrentPattern([Windows.Automation.TextPattern]::Pattern, [ref]$p)) { return [string]$p.DocumentRange.GetText(-1) }
    throw "$(Label $e) has no value"
}
function Focused { [Windows.Automation.AutomationElement]::FocusedElement }
# The value of the focused element, which must be a field.
function Value { ValueOf (Focused) }

# ---- the engine of the app as it ships today ----
# A page in Edge, whose engine WebView2 is: the baseline for behaviour the native
# app should share with the current one. The page reports in its title, which
# starts with 'baseline:'.
function WithEdge([string]$name, [string]$body, [scriptblock]$then) {
    $edge = Join-Path ([Environment]::GetEnvironmentVariable('ProgramFiles(x86)')) 'Microsoft\Edge\Application\msedge.exe'
    $page = Join-Path $Out "$name.html"
    Set-Content -Encoding utf8 $page "<!doctype html><meta charset=utf-8><title>baseline:</title><body style='margin:0;font:20px Segoe UI'>$body"
    $data = Join-Path $env:TEMP "edge-$([guid]::NewGuid().ToString('N'))"
    $null = Start-Process $edge -ArgumentList "--app=$(([Uri]$page).AbsoluteUri)", "--user-data-dir=$data", '--no-first-run', '--no-default-browser-check', '--window-position=100,50', '--window-size=900,650'
    try {
        $find = {
            foreach ($p in Get-Process msedge -ErrorAction SilentlyContinue) {
                [Env.Win]::Windows($p.Id) | Where-Object { [Env.Win]::IsWindowVisible($_) -and [Env.Win]::Title($_) -like 'baseline:*' }
            }
        }
        if (-not (Until { & $find } 40)) { throw 'the Edge window did not open' }
        $hwnd = @(& $find)[0]
        Front $hwnd
        Start-Sleep -Seconds 2
        & $then $hwnd
    }
    finally { Stop-Process -Name msedge -Force -ErrorAction SilentlyContinue; Start-Sleep -Seconds 1 }
}
function Reported($hwnd) { [Env.Win]::Title($hwnd) -replace '^baseline:', '' }

# ---- what the app shows ----
# The app runs on the server inside it, over the runner's own home, which is
# seeded anew for every run: two skills of a git source with an update waiting,
# an MCP server and a sub-agent. git reads the source from a folder.
$Temp = if ($env:RUNNER_TEMP) { $env:RUNNER_TEMP } else { $env:TEMP }
$Source = 'https://fixture.invalid/o/r'
$env:GIT_CONFIG_NOSYSTEM = '1'
$env:GIT_CONFIG_GLOBAL = Join-Path $Temp 'fixture-gitconfig'
# Not 'Git': function names ignore case, so it would call itself.
function FixtureGit { git.exe @args; if ($LASTEXITCODE) { throw "git $args failed" } }
function SetSkill([string]$repo, [string]$name, [string]$text) {
    $dir = Join-Path $repo "skills\$name"
    New-Item -ItemType Directory -Force $dir | Out-Null
    Set-Content (Join-Path $dir 'SKILL.md') "---`nname: $name`ndescription: $text`n---`n`n# $name`n"
}
function NewSource {
    $repo = Join-Path $Temp 'fixture\o\r'
    if (Test-Path (Join-Path $repo '.git')) { return $repo }
    $url = 'file:///' + (Join-Path $Temp 'fixture').Replace('\', '/') + '/'
    Set-Content $env:GIT_CONFIG_GLOBAL "[user]`n`tname = ci`n`temail = ci@example.invalid`n[url `"$url`"]`n`tinsteadOf = https://fixture.invalid/"
    New-Item -ItemType Directory -Force $repo | Out-Null
    FixtureGit -C $repo init -q -b main
    SetSkill $repo 'dataviz' 'First.'; SetSkill $repo 'pdf' 'First.'
    FixtureGit -C $repo add -A; FixtureGit -C $repo commit -qm one; FixtureGit -C $repo tag one
    SetSkill $repo 'dataviz' 'Second.'
    FixtureGit -C $repo commit -qam two; FixtureGit -C $repo tag two
    $repo
}
function SeedHome {
    if (-not $env:GITHUB_ACTIONS) { throw 'this rewrites the home folder: for a throwaway runner only' }
    $repo = NewSource
    $mine = '.aghub', '.claude', '.agents', '.codex', '.claude.json' | ForEach-Object { Join-Path $env:USERPROFILE $_ }
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue ($mine + (Join-Path $env:APPDATA 'aghub'))
    'claude\agents', 'codex' | ForEach-Object { New-Item -ItemType Directory -Force (Join-Path $env:USERPROFILE ".$_") | Out-Null }
    FixtureGit -C $repo reset -q --hard one
    & (Join-Path $Bin 'aghub-cli.exe') source sync $Source --install-missing --yes -g -a claude | Out-Null
    if ($LASTEXITCODE) { throw 'the skills of the fixture were not installed' }
    FixtureGit -C $repo reset -q --hard two
    Set-Content (Join-Path $env:USERPROFILE '.claude.json') '{"mcpServers":{"github":{"type":"stdio","command":"cmd"}}}'
    Set-Content (Join-Path $env:USERPROFILE '.claude\agents\code-reviewer.md') "---`nname: code-reviewer`ndescription: Reviews.`n---`n`nReview.`n"
}

# ---- the app ----
# The window exists whether or not it shows.
function MainWindow([int]$process, [int]$seconds = 30) {
    $find = { [Env.Win]::Windows($process) | Where-Object { [Env.Win]::ClassName($_) -eq 'MyGoWindow' } | Select-Object -First 1 }
    $null = Until $find $seconds
    $h = & $find
    if ($h) { $h } else { [IntPtr]::Zero }
}
function Front($hwnd) {
    # Above the runner's console, where the app put itself.
    [void][Env.Win]::SetWindowPos($hwnd, [IntPtr](-1), 0, 0, 0, 0, 0x43)
    [void][Env.Win]::SetForegroundWindow($hwnd)
    Start-Sleep -Milliseconds 300
    $front = [Env.Win]::GetForegroundWindow()
    if ($front -ne $hwnd) {
        # Windows Search opens over the ARM image's first desktop; Esc closes it.
        Say "     the foreground window is $([Env.Win]::ClassName($front)) '$([Env.Win]::Title($front))'"
        KeyTap 0x1B 800
        [void][Env.Win]::SetForegroundWindow($hwnd)
        Start-Sleep -Milliseconds 300
    }
}
# Waits until the tree stops growing, so that the page is loaded.
function Settle($hwnd) {
    $last = -1; $same = 0
    foreach ($try in 1..30) {
        $n = (UiaAll $hwnd).Count
        if ($n -eq $last -and $n -gt 5) { $same++ } else { $same = 0; $last = $n }
        if ($same -ge 2) { return }
        Start-Sleep -Milliseconds 500
    }
    Say "     the tree did not settle: $last elements"
}
# Text through the clipboard: typed as characters, a Chinese input method may
# keep it in composition and take the Enter or Tab that follows.
function Paste([string]$text) { Set-Clipboard $text; Chord @(0x11) 0x56; Start-Sleep -Milliseconds 500 }
# Windows PowerShell, for the International module: pwsh cannot marshal to it.
function WinPS([string]$code) {
    $all = '$ErrorActionPreference = "Stop"; $ProgressPreference = "SilentlyContinue"; ' + $code
    $encoded = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($all))
    $out = powershell.exe -NoProfile -NonInteractive -OutputFormat Text -EncodedCommand $encoded
    if ($LASTEXITCODE -ne 0) { throw "powershell.exe failed: $code" }
    $out
}
# In Traditional Chinese unless the arguments say otherwise, on the skills page.
function StartApp([string]$run, [string[]]$arguments = @('-lang', 'zh-Hant'), [string]$path = $Exe) {
    CloseSetup
    $start = @{
        FilePath               = $path
        PassThru               = $true
        RedirectStandardOutput = Join-Path $Out "$run.stdout.log"
        RedirectStandardError  = Join-Path $Out "$run.stderr.log"
    }
    if ($arguments) { $start.ArgumentList = $arguments }
    $p = Start-Process @start
    $null = $p.Handle # or ExitCode stays empty
    $app = @{ p = $p; run = $run; hwnd = [IntPtr]::Zero }
    $script:Apps.Add($app)
    $app.hwnd = MainWindow $p.Id
    if ($app.hwnd -eq [IntPtr]::Zero) { throw "$run showed no window in 30 s" }
    Front $app.hwnd
    Settle $app.hwnd
    $skills = TryFind $app.hwnd (T 'skills') 'Button'
    if ($skills) { Click $skills; Settle $app.hwnd }
    Say "     $run client $(ClientSize $app.hwnd), window $(Describe (FrameRect $app.hwnd))"
    $app
}
function ClientSize($hwnd) { $r = [Env.RECT]::new(); [void][Env.Win]::GetClientRect($hwnd, [ref]$r); "$($r.Right)x$($r.Bottom)" }
function StopApp($app) {
    if (-not $app.p.HasExited) { $app.p.Kill(); $null = $app.p.WaitForExit(5000) }
    $log = Join-Path $Out "$($app.run).stderr.log"
    if (Test-Path $log) { Get-Content $log | Where-Object { $_ -match 'WARN|ERROR|panic|fatal' } | ForEach-Object { Say "     $($app.run) stderr: $_" } }
    [void]$script:Apps.Remove($app)
}
# A run starts without what the last one changed: the data, and the preferences
# the app keeps, as a user who has closed the welcome, which -FirstRun leaves in.
function ResetProfile([switch]$FirstRun) {
    SeedHome
    $prefs = Join-Path $env:APPDATA 'com.akrc.aghub'
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $prefs, (Join-Path $env:APPDATA 'aghub-go-dev\window-state.json')
    if ($FirstRun) { return }
    New-Item -ItemType Directory -Force $prefs | Out-Null
    Set-Content (Join-Path $prefs 'store.json') '{"version":7,"onboardingProgress":{"hasSeenWelcome":true}}'
}
# Through the sidebar, as a user goes.
function GoTo($hwnd, [string]$key) {
    Click (Find $hwnd (T $key) 'Button')
    Settle $hwnd
}
function SearchField($hwnd) { Find $hwnd (T 'searchSkills') 'Edit' }

# ---- the tray ----
# MyGo's hidden window, which owns the tray icon and hears the system.
function AppWindow($app) {
    [Env.Win]::Windows($app.p.Id) | Where-Object { [Env.Win]::ClassName($_) -eq 'MyGoApp' } | Select-Object -First 1
}
# What the notification area posts for MyGo's first icon (WM_APP + 3).
function TrayMessage($app, [int]$mouse) {
    [void][Env.Win]::AllowSetForegroundWindow($app.p.Id)
    [void][Env.Win]::PostMessage((AppWindow $app), 0x8003, [IntPtr]1, [IntPtr]$mouse)
}
# Through the tray menu's Quit, the third item: the app saves its state.
function QuitApp($app) {
    TrayMessage $app 0x205
    Start-Sleep -Seconds 1
    $w = AppWindow $app
    foreach ($key in 0x28, 0x28, 0x0D) { [void][Env.Win]::PostMessage($w, 0x100, [IntPtr]$key, [IntPtr]::Zero); Start-Sleep -Milliseconds 200 }
    if (-not $app.p.WaitForExit(15000)) { throw 'Quit did not end the app' }
    StopApp $app
}

# ---- display ----
$script:Scales = 100, 125, 150, 175, 200, 225, 250
function SetResolution([int]$w, [int]$h) {
    foreach ($i in 0..500) {
        $m = [Env.DEVMODE]::new(); $m.dmSize = [Runtime.InteropServices.Marshal]::SizeOf($m)
        if (-not [Env.Win]::EnumDisplaySettings([NullString]::Value, $i, [ref]$m)) { break }
        if ($m.dmBitsPerPel -eq 32 -and $m.dmPelsWidth -eq $w -and $m.dmPelsHeight -eq $h) {
            $r = [Env.Win]::ChangeDisplaySettings([ref]$m, 0)
            Start-Sleep -Seconds 3
            return ($r -eq 0)
        }
    }
    $false
}
function Modes {
    foreach ($i in 0..500) {
        $m = [Env.DEVMODE]::new(); $m.dmSize = [Runtime.InteropServices.Marshal]::SizeOf($m)
        if (-not [Env.Win]::EnumDisplaySettings([NullString]::Value, $i, [ref]$m)) { break }
        if ($m.dmBitsPerPel -eq 32) { "$($m.dmPelsWidth)x$($m.dmPelsHeight)" }
    }
}
# SPI_SETLOGICALDPIOVERRIDE, undocumented: steps from the recommended scaling,
# which is 100% on a runner. It applies without signing out.
function SetScale([int]$percent) {
    $i = $script:Scales.IndexOf($percent)
    $ok = [Env.Win]::SystemParametersInfo(0x9F, [uint32]$i, [IntPtr]::Zero, 1)
    Start-Sleep -Seconds 3
    $ok
}

# ---- the suite ----
# The ARM image starts in the privacy page of Windows Setup, which covers the
# desktop, does not minimize and keeps the keyboard, so its processes go.
function CloseSetup([switch]$Look) {
    # Something on the ARM image starts wsl.exe every couple of minutes, and its
    # "press any key to install" console takes the keyboard. systray.exe is a
    # window program that exits at once. Only ever on a runner.
    if ($Look -and $env:GITHUB_ACTIONS -and $env:RUNNER_ARCH -eq 'ARM64') {
        $key = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Image File Execution Options\wsl.exe'
        $null = New-Item $key -Force
        Set-ItemProperty $key Debugger "$env:SystemRoot\System32\systray.exe"
    }
    # wsl: the ARM image opens its console over the desktop some minutes in.
    $hosts = @(Get-Process WWAHost, UserOOBEBroker, CloudExperienceHostBroker, msoobe, FirstLogonAnim, wsl -ErrorAction SilentlyContinue)
    if ($Look) {
        New-Item -Force 'HKLM:\SOFTWARE\Policies\Microsoft\Windows\OOBE' | New-ItemProperty -Name DisablePrivacyExperience -Value 1 -PropertyType DWord -Force | Out-Null
        $page = [Windows.Automation.AutomationElement]::RootElement.FindFirst([Windows.Automation.TreeScope]::Descendants,
            [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty, 'Windows Setup'))
        if ($page) { $hosts += Get-Process -Id $page.Current.ProcessId }
        $mine = (Get-Process -Id $PID).SessionId
        Say "     processes of the session: $(@(Get-Process | Where-Object SessionId -EQ $mine | ForEach-Object Name | Sort-Object -Unique) -join ' ')"
        Shot "$script:Suite-before"
    }
    foreach ($p in $hosts) {
        Say "     closing Windows Setup: $($p.Name)"
        Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
        Start-Sleep -Seconds 2
    }
}
function StartSuite([string]$name) {
    $script:Suite = $name
    $os = Get-CimInstance Win32_OperatingSystem
    $script:Image = "$($os.Caption) $($os.Version) $env:PROCESSOR_ARCHITECTURE"
    Say $script:Image
    # Lets SetForegroundWindow work from a script.
    [void][Env.Win]::SystemParametersInfo(0x2001, 0, [IntPtr]::Zero, 0)
    (New-Object -ComObject Shell.Application).MinimizeAll()
    CloseSetup -Look
    if (-not (SetResolution 1920 1080)) { Say "     no 1920x1080 mode" }
    Say "     screen $(Describe (ScreenRect)), work area $(Describe (WorkArea)), UI culture $((Get-UICulture).Name)"
}
$script:Shots = 0
# A scenario that throws did not run, which fails the job.
function Scenario([string]$name, [scriptblock]$body) {
    Say "== $name"
    try { & $body }
    catch {
        Check $false "$name did not run to its end: $($_.Exception.Message)"
        Say "     $($_.ScriptStackTrace -replace [Environment]::NewLine, ' | ')"
        $script:Shots++
        Shot "$script:Suite-failed-$script:Shots"
    }
    finally { @($script:Apps) | ForEach-Object { StopApp $_ } }
}
function FinishSuite {
    $lines = @("## $script:Suite on $script:Image", '', "$script:Passed passed, $($script:Failed.Count) failed, $($script:Gaps.Count) not covered", '')
    $lines += $script:Failed | ForEach-Object { "- FAIL: $_" }
    $lines += $script:Gaps | ForEach-Object { "- not covered: $_" }
    $lines += $script:Seen | ForEach-Object { "- observed: $_" }
    if ($env:GITHUB_STEP_SUMMARY) { Add-Content -Encoding utf8 $env:GITHUB_STEP_SUMMARY ($lines -join [Environment]::NewLine) }
    Say ($lines -join [Environment]::NewLine)
    if ($script:Passed -eq 0 -and $script:Gaps.Count -eq 0) { Say 'nothing was checked'; exit 1 }
    if ($script:Failed.Count) { exit 1 }
    exit 0
}
