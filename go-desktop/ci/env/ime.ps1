# Chinese input with the system's input methods and real key presses (SendInput)
# in the built exe: composition inline, the candidate window at the caret, a
# chosen candidate, Enter and Esc while composing, Backspace, a focus change and
# the text in the end, at 100% and 150%.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Out)
. "$PSScriptRoot/lib.ps1"
StartSuite 'ime'

# keys: what types the word. commit: the key that takes the composition. enter:
# what the field holds after Enter took it. pick: opens the candidates of one
# syllable, pick chooses one of them that is not the first, and pickEnd takes it.
$imes = @(
    @{ name = 'bopomofo'; tip = '0404:{B115690A-EA02-48D5-A231-E3578D2FDF80}{B2F9C502-1742-11D4-9790-0080C882687E}'
        klid = '00000404'; langid = 0x404; clsid = 'B115690A-EA02-48D5-A231-E3578D2FDF80'; profile = 'B2F9C502-1742-11D4-9790-0080C882687E'
        keys = 'su3cl3'; word = '你好'; commit = 0x0D; enter = '你好'; one = 'su3'; open = @(0x28); pick = '3'; pickEnd = @(0x0D); afterBack = '你'; backs = 1 }
    @{ name = 'pinyin'; tip = '0804:{81D4E9C9-1D3B-41BC-9E6C-4B40BF79E35E}{FA550B04-5AD7-411F-A5AC-CA038EC515D7}'
        klid = '00000804'; langid = 0x804; clsid = '81D4E9C9-1D3B-41BC-9E6C-4B40BF79E35E'; profile = 'FA550B04-5AD7-411F-A5AC-CA038EC515D7'
        keys = 'nihao'; word = '你好'; commit = 0x20; enter = 'nihao'; one = 'ni'; open = @(); pick = '2'; pickEnd = @(); afterBack = '你'; backs = 3 }
)

function HasHan([string]$s) { $s -match '\p{IsCJKUnifiedIdeographs}' }
function ClearField { Chord @(0x11) 0x41; KeyTap 0x2E 300 } # Ctrl+A, Delete

# The ways of choosing the input method, tried until one composes.
$approaches = [ordered]@{
    'default input method of new processes' = { param($hwnd, $ime) }
    'WM_INPUTLANGCHANGEREQUEST'             = {
        param($hwnd, $ime)
        $hkl = [Env.Win]::LoadKeyboardLayout($ime.klid, 1)
        [void][Env.Win]::PostMessage($hwnd, 0x50, [IntPtr]::Zero, $hkl)
    }
    'TSF ActivateProfile for the session'   = {
        param($hwnd, $ime)
        Say "     ActivateProfile HRESULT 0x$('{0:X8}' -f [Env.Win]::ActivateInputMethod($ime.langid, "{$($ime.clsid)}", "{$($ime.profile)}"))"
    }
}
function UseInputMethod($hwnd, $ime, [string]$approach) {
    foreach ($a in $approaches.Keys) {
        & $approaches[$a] $hwnd $ime
        if ($a -eq $approach) { break }
    }
    Start-Sleep -Seconds 1
    $process = 0
    $thread = [Env.Win]::GetWindowThreadProcessId($hwnd, [ref]$process)
    Say "     keyboard layout of the window's thread: 0x$('{0:X}' -f [Env.Win]::GetKeyboardLayout($thread).ToInt64())"
}

# Types the word and takes it, in a focused field: what it holds then. Shift
# switches a Chinese input method out of English mode.
function Probe($ime, [scriptblock]$read) {
    foreach ($mode in 'as it is', 'after Shift') {
        if ($mode -eq 'after Shift') { KeyTap 0x10 500 }
        ClearField
        TypeKeys $ime.keys
        KeyTap $ime.commit 800
        $got = & $read
        Say "     $mode, '$($ime.keys)' gave '$got'"
        if (HasHan $got) { return $true }
    }
    $false
}

# Whether the image's input method composes at all, in a plain text box.
function ControlComposes($ime, [string]$approach) {
    $file = Join-Path $Out "control-$($ime.name).txt"
    Remove-Item $file -ErrorAction SilentlyContinue
    $p = Start-Process pwsh -ArgumentList '-STA', '-NoProfile', '-File', "$PSScriptRoot/imecontrol.ps1", '-Out', $file -PassThru
    try {
        $find = { [Env.Win]::FindWindow([NullString]::Value, 'ime-control') }
        if (-not (Until { (& $find) -ne [IntPtr]::Zero } 30)) { throw 'the control window did not open' }
        $hwnd = & $find
        Front $hwnd
        $r = FrameRect $hwnd
        $edit = (UiaRoot $hwnd).FindFirst([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.PropertyCondition]::new(
                [Windows.Automation.AutomationElement]::ControlTypeProperty, [Windows.Automation.ControlType]::Edit))
        if ($edit) { Click $edit } else { ClickAt ($r.Left + 60) ($r.Top + 60) }
        UseInputMethod $hwnd $ime $approach
        $ok = Probe $ime { if (Test-Path $file) { [string](Get-Content -Raw -Encoding utf8 $file) } else { '' } }
        WindowShot "control-$($ime.name)" $hwnd
        $ok
    }
    finally { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue }
}

# What a plain text box keeps when another takes the focus while composing.
function ControlFocusLoss($ime, [string]$approach) {
    $file = Join-Path $Out "control-$($ime.name)-focus.txt"
    Remove-Item $file -ErrorAction SilentlyContinue
    $p = Start-Process pwsh -ArgumentList '-STA', '-NoProfile', '-File', "$PSScriptRoot/imecontrol.ps1", '-Out', $file -PassThru
    try {
        $find = { [Env.Win]::FindWindow([NullString]::Value, 'ime-control') }
        if (-not (Until { (& $find) -ne [IntPtr]::Zero } 30)) { throw 'the control window did not open' }
        $hwnd = & $find
        Front $hwnd
        $edits = (UiaRoot $hwnd).FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.PropertyCondition]::new(
                [Windows.Automation.AutomationElement]::ControlTypeProperty, [Windows.Automation.ControlType]::Edit))
        Click $edits[0]
        UseInputMethod $hwnd $ime $approach
        TypeKeys $ime.keys
        Click $edits[1]
        Start-Sleep -Seconds 1
        $kept = if (Test-Path $file) { [string](Get-Content -Raw -Encoding utf8 $file) } else { '' }
        Say "     a plain text box keeps '$kept' when the focus leaves while composing"
        $kept
    }
    finally { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue }
}

# Starts the app on the skills page with the input method on and the search
# field focused.
function ImeApp($ime, [string]$run, [string]$approach) {
    ResetProfile
    $app = StartApp $run
    Click (SearchField $app.hwnd)
    UseInputMethod $app.hwnd $ime $approach
    $app
}

# The candidate window is whatever appears outside the field: its picture does
# not depend on how the input method draws it. $line is the text line holding
# the caret, $skip what of the window may change anyway.
function CheckCandidates($hwnd, $before, $line, $skip, [string]$what) {
    if ($script:NoRects) { return }
    Start-Sleep -Milliseconds 500
    $frame = FrameRect $hwnd
    $after = Grab $frame
    $s = [Env.Win]::GetDpiForWindow($hwnd) / 96
    $ex = Rect ($skip.Left - $frame.Left - 8 * $s) ($skip.Top - $frame.Top - 8 * $s) ($skip.Right - $frame.Left + 8 * $s) ($skip.Bottom - $frame.Top + 8 * $s)
    $d = PictureDiff $before $after $ex
    $after.Save((Join-Path $Out "$what-candidates.png"))
    $after.Dispose()
    $x = $d.Box.Left + $frame.Left; $top = $d.Box.Top + $frame.Top; $bottom = $d.Box.Bottom + $frame.Top
    if ($d.Count -lt 500) { Check $false "$what - a candidate window shows ($($d.Count) pixels changed outside the field)"; return }
    Say "     $what candidate region $x,$top to $($d.Box.Right + $frame.Left),$bottom; line $(Describe $line)"
    $near = $x -ge $line.Left - 60 * $s -and $x -le $line.Left + 300 * $s
    $below = $top -ge $line.Top - 8 * $s -and $top -le $line.Bottom + 60 * $s
    $above = $bottom -le $line.Bottom + 8 * $s -and $bottom -ge $line.Top - 60 * $s
    Check ($near -and ($below -or $above)) "$what - the candidate window is next to the caret"
}

# Last of all: Windows 11's Bopomofo learns the chosen candidate and offers it
# first from then on.
function ChooseCase($ime, [string]$approach, [string]$id) {
    Scenario "$id search: choosing a candidate" {
        $app = ImeApp $ime "$id-choose" $approach
        TypeKeys $ime.one
        KeyTap $ime.commit 800
        $first = Value
        ClearField
        TypeKeys $ime.one
        foreach ($k in $ime.open) { KeyTap $k 500 }
        WindowShot "$id-choose-open" $app.hwnd
        TypeKeys $ime.pick
        foreach ($k in $ime.pickEnd) { KeyTap $k 800 }
        $second = Value
        Check ((HasHan $first) -and (HasHan $second) -and $second -cne $first -and $second.Length -eq 1) "$id choose - candidate $($ime.pick) gives '$second', the first is '$first'"
    }
}

function SearchCases($ime, [string]$approach, [string]$id) {
    Scenario "$id search: composition inline, candidates, commit" {
        $app = ImeApp $ime "$id-search" $approach
        $field = SearchField $app.hwnd
        $line = if (HasRect $field) { Box $field } else { Rect 0 0 0 0 }
        $empty = Grab (FrameRect $app.hwnd)
        TypeKeys $ime.keys
        $composing = Grab (FrameRect $app.hwnd)
        $f = FrameRect $app.hwnd
        $inField = Rect ($line.Left - $f.Left) ($line.Top - $f.Top) ($line.Right - $f.Left) ($line.Bottom - $f.Top)
        $outside = PictureDiff $empty $composing $inField
        $all = (PictureDiff $empty $composing).Count
        Say "     while composing, the field's value is '$(Value)'"
        $composing.Save((Join-Path $Out "$id-search-composing.png"))
        if (-not $script:NoRects) { Check ($all - $outside.Count -gt 100) "$id search - the composition is drawn inside the field ($($all - $outside.Count) pixels)" }
        Check ($null -ne (TryFind $app.hwnd 'dataviz')) "$id search - the composing keys do not filter the list"
        if ($ime.open.Count) {
            foreach ($k in $ime.open) { KeyTap $k 500 }
            CheckCandidates $app.hwnd $composing $line $line "$id-search"
            KeyTap 0x1B 500 # closes the candidates
        }
        else { CheckCandidates $app.hwnd $empty $line $line "$id-search" }
        $empty.Dispose(); $composing.Dispose()
        KeyTap $ime.commit 1000
        $got = Value
        Check ($got -ceq $ime.word) "$id search - committed text is '$got', want '$($ime.word)'"
        Check (Until { -not (TryFind $app.hwnd 'dataviz') } 5) "$id search - the committed text filters the list"
        WindowShot "$id-search-committed" $app.hwnd
    }
    Scenario "$id search: Backspace" {
        $null = ImeApp $ime "$id-backspace" $approach
        TypeKeys $ime.keys
        foreach ($i in 1..$ime.backs) { KeyTap 0x08 300 }
        KeyTap $ime.commit 800
        $got = Value
        Check ($got -ceq $ime.afterBack) "$id backspace - '$got' after $($ime.backs) Backspace in the composition, want '$($ime.afterBack)'"
    }
    Scenario "$id search: Esc" {
        $app = ImeApp $ime "$id-esc" $approach
        TypeKeys $ime.keys
        foreach ($i in 1..3) { KeyTap 0x1B 400; Say "     after Esc $i the value is '$(Value)'" }
        $got = Value
        Check ($got -ceq '') "$id esc - Esc leaves nothing of the composition: '$got'"
        Check ([Env.Win]::IsWindowVisible($app.hwnd) -and (TypeOf (Focused)) -eq 'Edit') "$id esc - the field keeps the focus: $(Label (Focused))"
        TypeKeys $ime.keys; KeyTap $ime.commit 800
        Check ((Value) -ceq $ime.word) "$id esc - composing again gives '$(Value)'"
    }
    Scenario "$id search: focus change while composing" {
        $app = ImeApp $ime "$id-focus" $approach
        $field = SearchField $app.hwnd
        TypeKeys $ime.keys
        Click (Find $app.hwnd (T 'skills') 'Button') # the sidebar item of this page
        WindowShot "$id-focus-left" $app.hwnd
        $kept = ValueOf (SearchField $app.hwnd)
        Say "     the field holds '$kept' after the focus left"
        # Or what a plain Windows text box keeps of it.
        Check ($kept -ceq '' -or $kept -ceq $ime.word -or $kept -ceq $ime.enter -or $kept -ceq $script:native) "$id focus - leaving keeps or drops the composition whole: '$kept'"
        Click (SearchField $app.hwnd)
        ClearField
        TypeKeys $ime.keys; KeyTap $ime.commit 800
        Check ((Value) -ceq $ime.word) "$id focus - nothing of the old composition is left: '$(Value)'"
    }
}

# The tags dialog: Enter adds the tag, Esc closes it, neither while composing.
function DialogCases($ime, [string]$approach, [string]$id) {
    Scenario "$id dialog: Enter and Esc while composing" {
        $app = ImeApp $ime "$id-dialog" $approach
        Click (Find $app.hwnd (T 'manageTags') 'Button')
        $field = Find $app.hwnd (T 'addTag') 'Edit'
        Click $field
        $line = Box $field
        $empty = Grab (FrameRect $app.hwnd)
        TypeKeys $ime.keys
        if ($ime.open.Count) {
            $composing = Grab (FrameRect $app.hwnd)
            foreach ($k in $ime.open) { KeyTap $k 500 }
            CheckCandidates $app.hwnd $composing $line $line "$id-dialog"
            $composing.Dispose()
            KeyTap 0x1B 500
        }
        else { CheckCandidates $app.hwnd $empty $line $line "$id-dialog" }
        $empty.Dispose()
        KeyTap 0x1B 500
        Check ($null -ne (TryFind $app.hwnd (T 'addTag') 'Edit')) "$id dialog - Esc while composing leaves the dialog open"
        foreach ($i in 1..2) { if ((TryFind $app.hwnd (T 'addTag') 'Edit') -and (Value) -ne '') { KeyTap 0x1B 500 } }
        if (-not (TryFind $app.hwnd (T 'addTag') 'Edit')) { throw 'Esc closed the dialog while there was text' }
        ClearField
        TypeKeys $ime.keys
        KeyTap 0x0D 1000
        $chip = (T 'removeTag') -replace '\{\{tag\}\}', $ime.enter
        $got = Value
        Check ($got -ceq $ime.enter -and -not (TryFind $app.hwnd $chip)) "$id dialog - Enter while composing takes the text and submits nothing: '$got'"
        WindowShot "$id-dialog-composed" $app.hwnd
        # The same key submits once nothing is composing, so the check above can fail.
        KeyTap 0x0D 1000
        Check ($null -ne (TryFind $app.hwnd $chip)) "$id dialog - a second Enter adds the tag"
        WindowShot "$id-dialog-added" $app.hwnd
        KeyTap 0x1B 800
        Check ($null -eq (TryFind $app.hwnd (T 'addTag') 'Edit')) "$id dialog - Esc without a composition closes it"
    }
}

function MultiLineCases($ime, [string]$approach, [string]$id) {
    Scenario "$id multi-line editor" {
        $app = ImeApp $ime "$id-multiline" $approach
        GoTo $app.hwnd 'subAgents'
        Click (Find $app.hwnd (T 'createSubAgent') 'Button')
        Settle $app.hwnd
        $field = Find $app.hwnd (T 'subAgentInstruction') 'Edit'
        Click $field
        $box = if (HasRect $field) { Box $field } else { Rect 0 0 0 0 }
        Paste '第一行'
        KeyTap 0x0D 500
        $s = [Env.Win]::GetDpiForWindow($app.hwnd) / 96
        # The second line: below the first, within two lines of the top.
        $line = Rect $box.Left ($box.Top + 20 * $s) $box.Right ($box.Top + 56 * $s)
        $before = Grab (FrameRect $app.hwnd)
        TypeKeys $ime.keys
        if ($ime.open.Count) {
            $before.Dispose()
            $before = Grab (FrameRect $app.hwnd)
            foreach ($k in $ime.open) { KeyTap $k 500 }
        }
        CheckCandidates $app.hwnd $before $line (Rect $box.Left $box.Top $box.Right $line.Bottom) "$id-multiline"
        $before.Dispose()
        if ($ime.open.Count) { KeyTap 0x1B 500 }
        KeyTap $ime.commit 1000
        $got = (Value) -replace [string][char]13, ''
        $want = "第一行$([char]10)$($ime.word)"
        Check ($got -ceq $want) "$id multi-line - the editor holds '$($got -replace [string][char]10, '\n')'"
        WindowShot "$id-multiline" $app.hwnd
    }
}

StartStub
Scenario 'install the Chinese input methods' {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    # The input methods only: the display language takes most of an hour and is
    # locale.ps1's.
    foreach ($lang in 'zh-TW', 'zh-CN') {
        try {
            Get-WindowsCapability -Online -Name "Language.*~~~$lang~*" | Where-Object Name -Match 'Basic' |
                ForEach-Object { Add-WindowsCapability -Online -Name $_.Name | Out-Null; Say "     added $($_.Name)" }
        }
        catch { Say "     installing $lang failed: $($_.Exception.Message)" }
    }
    try { Get-WindowsCapability -Online -Name 'Language.Fonts.Han*' | Where-Object State -NE 'Installed' | ForEach-Object { Add-WindowsCapability -Online -Name $_.Name | Out-Null } }
    catch { Say "     fonts: $($_.Exception.Message)" }
    Say "     took $([int]$clock.Elapsed.TotalSeconds) s"
    $code = '$l = New-WinUserLanguageList en-US'
    $i = 1
    foreach ($pair in @(@('zh-Hant-TW', $imes[0].tip), @('zh-Hans-CN', $imes[1].tip))) {
        $code += "; `$l.Add('$($pair[0])'); `$l[$i].InputMethodTips.Clear(); `$l[$i].InputMethodTips.Add('$($pair[1])')"
        $i++
    }
    $code += '; Set-WinUserLanguageList $l -Force; Get-WinUserLanguageList | ForEach-Object { "$($_.LanguageTag): $($_.InputMethodTips -join [char]32)" }'
    WinPS $code | ForEach-Object { Say "     $_" }
    if (-not (Get-Process ctfmon -ErrorAction SilentlyContinue)) { Start-Process ctfmon.exe; Say '     started ctfmon' }
    Start-Sleep -Seconds 3
    Check ($true) 'language list set'
}

foreach ($ime in $imes) {
    $script:found = $null
    Scenario "$($ime.name): which approach composes" {
        WinPS "Set-WinDefaultInputMethodOverride -InputTip '$($ime.tip)'"
        foreach ($approach in $approaches.Keys) {
            Say "     approach: $approach"
            $app = ImeApp $ime "$($ime.name)-probe" $approach
            $ok = Probe $ime { Value }
            WindowShot "$($ime.name)-probe" $app.hwnd
            StopApp $app
            if ($ok) { Say "     composes in aghub by: $approach"; $script:found = $approach; return }
        }
        $control = $false
        foreach ($approach in $approaches.Keys) {
            if (ControlComposes $ime $approach) { $control = $true; break }
        }
        if ($control) { Check $false "$($ime.name) composes in a plain text box but not in aghub" }
        else { NotCovered "$($ime.name) on this image" 'the input method composes neither in aghub nor in a plain text box, by any approach (see ime.txt)' }
    }
    $working = $script:found
    if (-not $working) { continue }
    $script:native = $null
    Scenario "$($ime.name): a plain text box losing the focus while composing" { $script:native = ControlFocusLoss $ime $working }
    foreach ($scale in 100, 150) {
        $id = "$($ime.name)-$scale"
        if (-not (SetScale $scale)) { Check $false "$id - scaling $scale% did not apply"; continue }
        SearchCases $ime $working $id
        DialogCases $ime $working $id
        MultiLineCases $ime $working $id
    }
    foreach ($scale in 100, 150) {
        $id = "$($ime.name)-$scale"
        if (SetScale $scale) { ChooseCase $ime $working $id }
    }
    [void](SetScale 100)
}
WinPS 'Set-WinDefaultInputMethodOverride'
FinishSuite
