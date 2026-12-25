# A system in Traditional Chinese and no -lang: the interface, the tray menu,
# dates, the font of untagged Chinese, and the system's folder and save dialogs.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Out)
. "$PSScriptRoot/lib.ps1"
StartSuite 'locale'
StartStub

# The display language of a user takes effect at the next sign-in, which a
# runner cannot do: processes started from now on read these.
Scenario 'make the system Traditional Chinese' {
    if (Get-Command Install-Language -ErrorAction SilentlyContinue) {
        $clock = [Diagnostics.Stopwatch]::StartNew()
        Install-Language zh-TW | Out-Null
        Say "     Install-Language zh-TW took $([int]$clock.Elapsed.TotalSeconds) s"
    }
    WinPS 'Set-WinUILanguageOverride -Language zh-TW; Set-Culture zh-TW; $l = New-WinUserLanguageList zh-Hant-TW; $l.Add("en-US"); Set-WinUserLanguageList $l -Force'
    $desktop = 'HKCU:\Control Panel\Desktop'
    Set-ItemProperty $desktop PreferredUILanguages -Type MultiString -Value @('zh-TW')
    Set-ItemProperty $desktop PreferredUILanguagesPending -Type MultiString -Value @('zh-TW')
    $probe = & (Join-Path $Bin 'probe.exe') 2>&1 | Out-String
    $probe.Trim().Split([char]10) | ForEach-Object { Say "     probe: $($_.Trim())" }
    $script:system = $probe -match 'preferred languages: \[zh'
    if (-not $script:system -and -not (Get-Command Install-Language -ErrorAction SilentlyContinue)) {
        NotCovered 'a Chinese display language (interface language, tray menu, date, font and dialog language without -lang)' 'this image has no Install-Language, and setting the language list does not change the UI language without a display language pack'
    }
    else { Check $script:system 'a new process gets Chinese as the preferred UI language' }
}
# Without a Chinese system the dialogs are still driven, in the app's zh-Hant.
$arguments = if ($script:system) { @() } else { @('-lang', 'zh-Hant') }

function Han([string]$run, [string[]]$arguments) {
    ResetProfile
    $app = StartApp $run $arguments
    $field = SearchField $app.hwnd
    Click $field
    Paste '直骨，。'
    KeyTap 0x09 800 # the blinking caret leaves the picture
    if (-not (HasRect $field)) { StopApp $app; return }
    $b = Grab (Box $field)
    $b.Save((Join-Path $Out "$run-han.png"))
    StopApp $app
    $b
}

if ($script:system) { Scenario 'interface language and font without -lang' {
    ResetProfile
    $app = StartApp 'zh-default' @()
    Check ($null -ne (TryFind $app.hwnd (T 'searchSkills') 'Edit')) 'the search field is named in Traditional Chinese'
    Check ($null -ne (TryFind $app.hwnd (T 'subAgents') 'Button')) 'the sidebar is in Traditional Chinese'
    WindowShot 'zh-skills' $app.hwnd
    # usage.json of the stub gives pdf a last use.
    $text = (UiaAll $app.hwnd | ForEach-Object { $_.Current.Name }) -join ' | '
    $date = [regex]::Match($text, '\d{4}[/年]\s?\d{1,2}[/月]\s?\d{1,2}日?').Value
    Say "     date shown: '$date'"
    Check ($date -ne '') 'a date is written year first, as zh-TW writes it'
    StopApp $app
    $a = Han 'han-default' @()
    $b = Han 'han-zh-Hant' @('-lang', 'zh-Hant')
    if ($a -and $b) {
        $d = PictureDiff $a $b
        Check ($d.Count -eq 0) "untagged Chinese is drawn as in a zh-Hant window: $($d.Count) pixels off"
    }
} }

if ($script:system) { Scenario 'tray menu' {
    ResetProfile
    $app = StartApp 'zh-tray' @()
    TrayMessage $app 0x205 # right button up
    Start-Sleep -Seconds 1
    Shot 'zh-tray-menu'
    $menu = [Env.Win]::FindWindow('#32768', [NullString]::Value)
    $names = if ($menu -ne [IntPtr]::Zero) { @([Env.Win]::MenuItems($menu) | Where-Object { $_ }) } else { @() }
    Say "     tray menu: $($names -join ' | ')"
    Check ($names -contains '顯示 aghub' -and $names -contains '退出 aghub') 'the tray menu is in Traditional Chinese'
    KeyTap 0x1B 500
} }

# The first window of the dialog class that belongs to a process.
function DialogOf([int]$process) {
    [Env.Win]::Windows($process) | Where-Object { [Env.Win]::ClassName($_) -eq '#32770' -and [Env.Win]::IsWindowVisible($_) } | Select-Object -First 1
}
function DialogNames($dialog) { @(UiaAll $dialog | ForEach-Object { $_.Current.Name } | Where-Object { $_ }) }

# A folder with Chinese and a space in its name, typed into the dialog's field.
$folder = 'C:\aghub-ci\aghub 匯出 資料夾'
New-Item -ItemType Directory -Force $folder | Out-Null

Scenario 'save dialog of the log export' {
    ResetProfile
    $app = StartApp 'zh-save' $arguments
    GoTo $app.hwnd 'settings'
    Click (Find $app.hwnd (T 'logs') 'TabItem')
    Settle $app.hwnd
    Click (Find $app.hwnd (T 'exportLogs') 'Button')
    if (-not (Until { DialogOf $app.p.Id } 20)) { throw 'no save dialog opened' }
    $dialog = DialogOf $app.p.Id
    Start-Sleep -Seconds 2
    Shot 'zh-save-dialog'
    $names = DialogNames $dialog
    Say "     save dialog '$([Env.Win]::Title($dialog))': $($names -join ' | ')"
    if ($script:system) { Check (($names -join ' ') -match '儲存|存檔') 'the save dialog is in Traditional Chinese' }
    $file = Join-Path $folder '日誌.zip'
    Remove-Item $file -ErrorAction SilentlyContinue
    Chord @(0x12) 0x4E # Alt+N: the file name field
    Chord @(0x11) 0x41
    Paste $file
    KeyTap 0x0D 2000
    Check (Until { Test-Path $file }) "the logs are written to $file"
    Check ($null -eq (DialogOf $app.p.Id)) 'the save dialog closed'
}

# The skill import panel is not wired into this build, so its dialog is opened
# by folderpick.exe with the same MyGo call and options.
Scenario 'folder dialog (MyGo call of the import panel, by folderpick.exe)' {
    $stdout = Join-Path $Out 'folderpick.stdout.log'
    $p = Start-Process (Join-Path $Bin 'folderpick.exe') -PassThru -RedirectStandardOutput $stdout -RedirectStandardError (Join-Path $Out 'folderpick.stderr.log')
    $null = $p.Handle
    try {
        if (-not (Until { DialogOf $p.Id } 30)) { throw 'no folder dialog opened' }
        $dialog = DialogOf $p.Id
        Start-Sleep -Seconds 2
        Shot 'zh-folder-dialog'
        $names = DialogNames $dialog
        Say "     folder dialog '$([Env.Win]::Title($dialog))': $($names -join ' | ')"
        if ($script:system) { Check (($names -join ' ') -match '選擇資料夾|選取資料夾') 'the folder dialog is in Traditional Chinese' }
        [void][Env.Win]::SetForegroundWindow($dialog)
        # A click into its field: the folder the export opened may hold the focus.
        $field = UiaAll $dialog | Where-Object { (TypeOf $_) -eq 'Edit' -and $_.Current.Name -match '^(資料夾|Folder)[:：]' } | Select-Object -First 1
        if (-not $field) { throw 'the folder dialog has no field for a path' }
        Click $field
        Paste $folder
        Shot 'zh-folder-typed'
        KeyTap 0x0D 1500
        # Enter only goes into the folder; its button takes it.
        if (DialogOf $p.Id) {
            $button = UiaAll $dialog | Where-Object { (TypeOf $_) -eq 'Button' -and $_.Current.Name -match '^(選擇資料夾|選取資料夾|Select Folder)$' } | Select-Object -First 1
            if ($button) { Click $button }
        }
        Check ($p.WaitForExit(15000)) 'the folder dialog closed'
        $got = "$(Get-Content -Raw -Encoding utf8 $stdout)".Trim()
        Check ($got -ceq $folder) "the chosen folder is '$got'"
    }
    finally { if (-not $p.HasExited) { $p.Kill() } }
}

Scenario 'open file dialog (MyGo call of the import panel, by folderpick.exe -file)' {
    $file = Join-Path $folder '中文 技能.zip'
    Set-Content $file 'not opened, only chosen'
    $stdout = Join-Path $Out 'filepick.stdout.log'
    $p = Start-Process (Join-Path $Bin 'folderpick.exe') -ArgumentList '-file' -PassThru -RedirectStandardOutput $stdout -RedirectStandardError (Join-Path $Out 'filepick.stderr.log')
    $null = $p.Handle
    try {
        if (-not (Until { DialogOf $p.Id } 30)) { throw 'no open file dialog opened' }
        $dialog = DialogOf $p.Id
        Start-Sleep -Seconds 2
        Shot 'zh-open-dialog'
        $names = DialogNames $dialog
        Say "     open dialog '$([Env.Win]::Title($dialog))': $($names -join ' | ')"
        if ($script:system) { Check (($names -join ' ') -match '開啟') 'the open file dialog is in Traditional Chinese' }
        [void][Env.Win]::SetForegroundWindow($dialog)
        Chord @(0x12) 0x4E # Alt+N: the file name field
        Chord @(0x11) 0x41
        Paste $file
        KeyTap 0x0D 1500
        Check ($p.WaitForExit(15000)) 'the open file dialog closed'
        $got = "$(Get-Content -Raw -Encoding utf8 $stdout)".Trim()
        Check ($got -ceq $file) "the chosen file is '$got'"
    }
    finally { if (-not $p.HasExited) { $p.Kill() } }
}
FinishSuite
