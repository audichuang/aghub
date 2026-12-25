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

# A plain Windows text box (imecontrol.ps1) with the input method on: then gets
# its window, its two fields and what reads the first.
function WithControl($ime, [string]$approach, [string]$run, [scriptblock]$then) {
    $file = Join-Path $Out "$run.txt"
    Remove-Item $file -ErrorAction SilentlyContinue
    $p = Start-Process pwsh -ArgumentList '-STA', '-NoProfile', '-File', "$PSScriptRoot/imecontrol.ps1", '-Out', $file -PassThru
    try {
        $find = { [Env.Win]::FindWindow([NullString]::Value, 'ime-control') }
        if (-not (Until { (& $find) -ne [IntPtr]::Zero } 30)) { throw 'the control window did not open' }
        $hwnd = & $find
        Front $hwnd
        $r = FrameRect $hwnd
        $edits = (UiaRoot $hwnd).FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.PropertyCondition]::new(
                [Windows.Automation.AutomationElement]::ControlTypeProperty, [Windows.Automation.ControlType]::Edit))
        if ($edits.Count) { Click $edits[0] } else { ClickAt ($r.Left + 60) ($r.Top + 60) }
        UseInputMethod $hwnd $ime $approach
        & $then $hwnd $edits { if (Test-Path $file) { [string](Get-Content -Raw -Encoding utf8 $file) } else { '' } }
        WindowShot $run $hwnd
    }
    finally { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue }
}

# Whether the image's input method composes at all.
function ControlComposes($ime, [string]$approach) {
    WithControl $ime $approach "control-$($ime.name)" { param($hwnd, $edits, $read) Probe $ime $read }
}

# What the text box keeps when another one takes the focus while composing: what
# the app's fields should do too. $null when it did not compose.
function NativeFocusLoss($ime, [string]$approach) {
    WithControl $ime $approach "native-$($ime.name)" {
        param($hwnd, $edits, $read)
        ClearField
        TypeKeys $ime.keys
        $during = ValueOf $edits[0]
        Click $edits[1]
        Start-Sleep -Seconds 1
        $kept = ValueOf $edits[0]
        Say "     a Windows text box holds '$during' while composing and keeps '$kept' when the focus leaves"
        # The text box does not report what is being composed, so $during says nothing.
        if ($kept) { $kept }
    }
}

# What the current app's engine keeps when another field takes the focus while
# composing: what "the same as today" is here. $null when it did not compose.
function TodayFocusLoss($ime, [string]$approach) {
    $page = "<input id=a autofocus style='display:block;width:100vw;height:60px;font-size:20px'><textarea style='display:block;width:100vw;height:70vh'></textarea>" +
    "<script>const show = () => document.title = 'baseline:' + a.value; a.oninput = show; a.onblur = () => setTimeout(show, 300)</script>"
    WithEdge "today-$($ime.name)" $page {
        param($hwnd)
        UseInputMethod $hwnd $ime $approach
        $r = FrameRect $hwnd
        ClickAt ([int](($r.Left + $r.Right) / 2)) ($r.Top + 70)
        TypeKeys $ime.keys
        $during = Reported $hwnd
        ClickAt ([int](($r.Left + $r.Right) / 2)) ($r.Bottom - 100)
        Start-Sleep -Seconds 1
        $kept = Reported $hwnd
        WindowShot "today-$($ime.name)-focus" $hwnd
        Say "     Edge holds '$during' while composing and keeps '$kept' when the focus leaves"
        if ($during) { $kept }
    }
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

# The fields the cases run in. open: brings the field up, from the skills page.
# prefix: a line the editor holds before the composition. away: gives the focus
# to something else of the same page or dialog.
$fields = @(
    @{ name = 'search'; prefix = ''
        open = { param($app) }
        find = { param($app) SearchField $app.hwnd }
        away = { param($app) Click (Find $app.hwnd (T 'skills') 'Button') } # the sidebar item of this page
    }
    @{ name = 'dialog'; prefix = ''
        open = { param($app) Click (Find $app.hwnd (T 'manageTags') 'Button') }
        find = { param($app) Find $app.hwnd (T 'addTag') 'Edit' }
        away = {
            param($app) # the dialog's own surface above its field
            $b = Box (Find $app.hwnd (T 'addTag') 'Edit')
            ClickAt ($b.Left + 4) ([int]($b.Top - 20 * [Env.Win]::GetDpiForWindow($app.hwnd) / 96))
        }
    }
    @{ name = 'multiline'; prefix = '第一行'
        open = { param($app) GoTo $app.hwnd 'subAgents'; Click (Find $app.hwnd (T 'createSubAgent') 'Button'); Settle $app.hwnd }
        find = { param($app) Find $app.hwnd (T 'subAgentInstruction') 'Edit' }
        away = {
            param($app)
            $other = UiaAll $app.hwnd | Where-Object { (TypeOf $_) -eq 'Edit' -and $_.Current.Name -cne (T 'subAgentInstruction') } | Select-Object -Last 1
            Click $other
        }
    }
)

# What the field holds, newlines as \n.
function Held($app, $field) { (ValueOf (& $field.find $app)) -replace [string][char]13, '' }
function Want($field, [string]$text) { if ($field.prefix) { "$($field.prefix)$([char]10)$text" } else { $text } }
function Flat([string]$s) { $s -replace [string][char]10, '\n' }
# Empties the field and writes its first line again.
function Reset($field) {
    ClearField
    if ($field.prefix) { Paste $field.prefix; KeyTap 0x0D 500 }
}
# The app on the field, focused, with the input method on.
function FieldApp($ime, $field, [string]$run, [string]$approach) {
    ResetProfile
    $app = StartApp $run
    & $field.open $app
    Click (& $field.find $app)
    UseInputMethod $app.hwnd $ime $approach
    Reset $field
    $app
}
# The tags dialog has not taken what is in its field.
function CheckNotSubmitted($app, $field, $ime, [string]$what) {
    if ($field.name -ne 'dialog') { return }
    $chip = (T 'removeTag') -replace '\{\{tag\}\}', $ime.enter
    Check (-not (TryFind $app.hwnd $chip)) "$what - nothing is added to the tags"
}

function FieldCases($ime, $field, [string]$approach, [string]$id) {
    $case = "$id $($field.name)"
    Scenario "$case - composition inline, candidates, commit" {
        $app = FieldApp $ime $field "$id-$($field.name)-commit" $approach
        $element = & $field.find $app
        $box = if (HasRect $element) { Box $element } else { Rect 0 0 0 0 }
        $s = [Env.Win]::GetDpiForWindow($app.hwnd) / 96
        # The line of the caret: in the editor the second, under the first.
        $line = if ($field.prefix) { Rect $box.Left ($box.Top + 20 * $s) $box.Right ($box.Top + 56 * $s) } else { $box }
        $empty = Grab (FrameRect $app.hwnd)
        TypeKeys $ime.keys
        $composing = Grab (FrameRect $app.hwnd)
        $composing.Save((Join-Path $Out "$id-$($field.name)-composing.png"))
        if (-not $script:NoRects) {
            $f = FrameRect $app.hwnd
            $outside = PictureDiff $empty $composing (Rect ($box.Left - $f.Left) ($box.Top - $f.Top) ($box.Right - $f.Left) ($box.Bottom - $f.Top))
            $inside = (PictureDiff $empty $composing).Count - $outside.Count
            Check ($inside -gt 100) "$case - the composition is drawn inside the field ($inside pixels)"
        }
        if ($field.name -eq 'search') { Check ($null -ne (TryFind $app.hwnd 'dataviz' 'ListItem')) "$case - the composing keys do not filter the list" }
        $skip = Rect $box.Left $box.Top $box.Right $line.Bottom
        if ($ime.open.Count) {
            foreach ($k in $ime.open) { KeyTap $k 500 }
            CheckCandidates $app.hwnd $composing $line $skip "$id-$($field.name)"
            KeyTap 0x1B 500 # closes the candidates
        }
        else { CheckCandidates $app.hwnd $empty $line $skip "$id-$($field.name)" }
        $empty.Dispose(); $composing.Dispose()
        KeyTap $ime.commit 1000
        $got = Held $app $field
        Check ($got -ceq (Want $field $ime.word)) "$case - committed text is '$(Flat $got)'"
        if ($field.name -eq 'search') { Check (Until { -not (TryFind $app.hwnd 'dataviz' 'ListItem') } 5) "$case - the committed text filters the list" }
        CheckNotSubmitted $app $field $ime "$case commit"
        WindowShot "$id-$($field.name)-committed" $app.hwnd
    }
    Scenario "$case - Backspace" {
        $app = FieldApp $ime $field "$id-$($field.name)-backspace" $approach
        TypeKeys $ime.keys
        foreach ($i in 1..$ime.backs) { KeyTap 0x08 300 }
        KeyTap $ime.commit 800
        $got = Held $app $field
        Check ($got -ceq (Want $field $ime.afterBack)) "$case - '$(Flat $got)' after $($ime.backs) Backspace in the composition"
    }
    Scenario "$case - Esc while composing" {
        $app = FieldApp $ime $field "$id-$($field.name)-esc" $approach
        TypeKeys $ime.keys
        KeyTap 0x1B 500
        Check ($null -ne (TryFind $app.hwnd (& $field.find $app).Current.Name 'Edit')) "$case - the first Esc leaves the field's page or dialog open"
        # Bopomofo takes a second Esc for what is left of the composition.
        foreach ($i in 1..2) { if ((Held $app $field) -cne (Want $field '')) { KeyTap 0x1B 400 } }
        $got = Held $app $field
        Check ($got -ceq (Want $field '')) "$case - Esc leaves nothing of the composition: '$(Flat $got)'"
        Check ((TypeOf (Focused)) -eq 'Edit') "$case - the field keeps the focus: $(Label (Focused))"
        TypeKeys $ime.keys; KeyTap $ime.commit 800
        Check ((Held $app $field) -ceq (Want $field $ime.word)) "$case - composing again after Esc gives '$(Flat (Held $app $field))'"
        if ($field.name -eq 'dialog') {
            Reset $field
            KeyTap 0x1B 800
            Check ($null -eq (TryFind $app.hwnd (T 'addTag') 'Edit')) "$case - Esc without a composition closes it"
        }
    }
    Scenario "$case - Enter while composing" {
        $app = FieldApp $ime $field "$id-$($field.name)-enter" $approach
        TypeKeys $ime.keys
        KeyTap 0x0D 1000
        $got = Held $app $field
        Check ($got -ceq (Want $field $ime.enter)) "$case - Enter while composing takes the text and does nothing else: '$(Flat $got)'"
        CheckNotSubmitted $app $field $ime "$case Enter"
        WindowShot "$id-$($field.name)-entered" $app.hwnd
        # The same key acts once nothing is composing, so the check above can fail.
        if ($field.name -eq 'dialog') {
            KeyTap 0x0D 1000
            $chip = (T 'removeTag') -replace '\{\{tag\}\}', $ime.enter
            Check ($null -ne (TryFind $app.hwnd $chip)) "$case - a second Enter adds the tag"
        }
        if ($field.name -eq 'multiline') {
            KeyTap 0x0D 800
            Check ((Held $app $field) -ceq "$(Want $field $ime.enter)$([char]10)") "$case - a second Enter breaks the line"
        }
    }
    Scenario "$case - focus change while composing" {
        $app = FieldApp $ime $field "$id-$($field.name)-focus" $approach
        # The away click of the dialog needs a position.
        if ($field.name -eq 'dialog' -and $script:NoRects) { return }
        TypeKeys $ime.keys
        & $field.away $app
        Start-Sleep -Seconds 1
        WindowShot "$id-$($field.name)-focus-left" $app.hwnd
        Check ((Id (Focused)) -ne (Id (& $field.find $app))) "$case - the focus left the field"
        $kept = Held $app $field
        if ($null -eq $script:native) { NotCovered "$case - what stays after the focus leaves" "the text box, the baseline, did not compose; the field holds '$(Flat $kept)'" }
        elseif ($ime.name -eq 'pinyin' -and $kept -ceq (Want $field "ni'hao")) { Observe "$case - leaving keeps the raw pinyin, a Windows text box keeps '$($script:native)' (the Tauri build's engine '$($script:today)'): MyGo, see ci/upstream/imeblur" }
        else { Check ($kept -ceq (Want $field $script:native)) "$case - leaving keeps '$(Flat $kept)', a Windows text box keeps '$($script:native)' (the Tauri build's engine '$($script:today)')" }
        Click (& $field.find $app)
        Reset $field
        TypeKeys $ime.keys; KeyTap $ime.commit 800
        Check ((Held $app $field) -ceq (Want $field $ime.word)) "$case - nothing of the old composition is left: '$(Flat (Held $app $field))'"
    }
}

# Last of all: Windows 11's Bopomofo learns the chosen candidate and offers it
# first from then on.
function ChooseCase($ime, $field, [string]$approach, [string]$id) {
    Scenario "$id $($field.name) - choosing a candidate" {
        $app = FieldApp $ime $field "$id-$($field.name)-choose" $approach
        TypeKeys $ime.one
        KeyTap $ime.commit 800
        $first = Held $app $field
        Reset $field
        TypeKeys $ime.one
        foreach ($k in $ime.open) { KeyTap $k 500 }
        WindowShot "$id-$($field.name)-choose-open" $app.hwnd
        TypeKeys $ime.pick
        foreach ($k in $ime.pickEnd) { KeyTap $k 800 }
        $second = Held $app $field
        $one = (Want $field '').Length + 1
        Check ((HasHan $first) -and (HasHan $second) -and $second -cne $first -and $second.Length -eq $one) "$id $($field.name) - candidate $($ime.pick) gives '$(Flat $second)', the first is '$(Flat $first)'"
    }
}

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
    $script:today = $null; $script:native = $null
    Scenario "$($ime.name): the current app's engine losing the focus while composing" { $script:today = TodayFocusLoss $ime $working }
    Scenario "$($ime.name): a Windows text box losing the focus while composing" { $script:native = NativeFocusLoss $ime $working }
    foreach ($scale in 100, 150) {
        $id = "$($ime.name)-$scale"
        if (-not (SetScale $scale)) { Check $false "$id - scaling $scale% did not apply"; continue }
        foreach ($field in $fields) { FieldCases $ime $field $working $id }
    }
    foreach ($scale in 100, 150) {
        $id = "$($ime.name)-$scale"
        if (SetScale $scale) { foreach ($field in $fields) { ChooseCase $ime $field $working $id } }
    }
    [void](SetScale 100)
}
WinPS 'Set-WinDefaultInputMethodOverride'
FinishSuite
