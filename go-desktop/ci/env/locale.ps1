# A system in Traditional Chinese and no -lang: the interface, the tray menu,
# dates, the font of untagged Chinese, and the system's folder and save dialogs.
# Run after ime.ps1, which installs zh-TW.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Out)
. "$PSScriptRoot/lib.ps1"
StartSuite 'locale'
StartStub

# The display language of a user takes effect at the next sign-in, which a
# runner cannot do: processes started from now on read these.
Scenario 'make the system Traditional Chinese' {
    try { Set-WinUILanguageOverride -Language zh-TW } catch { Say "     Set-WinUILanguageOverride: $($_.Exception.Message)" }
    Set-Culture zh-TW
    $desktop = 'HKCU:\Control Panel\Desktop'
    Set-ItemProperty $desktop PreferredUILanguages -Type MultiString -Value @('zh-TW')
    Set-ItemProperty $desktop PreferredUILanguagesPending -Type MultiString -Value @('zh-TW')
    $list = New-WinUserLanguageList zh-Hant-TW
    $list.Add('en-US')
    Set-WinUserLanguageList $list -Force
    $probe = & (Join-Path $Bin 'probe.exe') 2>&1 | Out-String
    $probe.Trim().Split([char]10) | ForEach-Object { Say "     probe: $($_.Trim())" }
    Check ($probe -match 'preferred languages: \[zh') 'a new process gets Chinese as the preferred UI language'
}

function Han([string]$run, [string[]]$arguments) {
    ResetProfile
    $app = StartApp $run $arguments
    $field = SearchField $app.hwnd
    Click $field
    Unicode '直骨，。'
    KeyTap 0x09 800 # the blinking caret leaves the picture
    $b = Grab (Box $field)
    $b.Save((Join-Path $Out "$run-han.png"))
    StopApp $app
    $b
}

Scenario 'interface language and font without -lang' {
    ResetProfile
    $app = StartApp 'zh-default'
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
    $d = PictureDiff $a $b
    Check ($d.Count -eq 0) "untagged Chinese is drawn as in a zh-Hant window: $($d.Count) pixels off"
}

Scenario 'tray menu' {
    ResetProfile
    $app = StartApp 'zh-tray'
    $app0 = [Env.Win]::Windows($app.p.Id) | Where-Object { [Env.Win]::ClassName($_) -eq 'MyGoApp' } | Select-Object -First 1
    [void][Env.Win]::AllowSetForegroundWindow($app.p.Id)
    # What the notification area posts for a right click on the first icon.
    [void][Env.Win]::PostMessage($app0, 0x8003, [IntPtr]1, [IntPtr]0x205)
    Start-Sleep -Seconds 1
    Shot 'zh-tray-menu'
    $menu = [Env.Win]::FindWindow('#32768', [NullString]::Value)
    $names = if ($menu -ne [IntPtr]::Zero) { @(UiaAll $menu | ForEach-Object { $_.Current.Name } | Where-Object { $_ }) } else { @() }
    Say "     tray menu: $($names -join ' | ')"
    Check ($names -contains '顯示 aghub' -and $names -contains '退出 aghub') 'the tray menu is in Traditional Chinese'
    KeyTap 0x1B 500
}

# The first window of the dialog class that belongs to a process.
function DialogOf([int]$process) {
    [Env.Win]::Windows($process) | Where-Object { [Env.Win]::ClassName($_) -eq '#32770' -and [Env.Win]::IsWindowVisible($_) } | Select-Object -First 1
}
function DialogNames($dialog) { @(UiaAll $dialog | ForEach-Object { $_.Current.Name } | Where-Object { $_ }) }

# A folder with Chinese and a space in its name, typed into the dialog's field.
$folder = Join-Path $env:TEMP 'aghub 匯出 資料夾'
New-Item -ItemType Directory -Force $folder | Out-Null

Scenario 'save dialog of the log export' {
    ResetProfile
    $app = StartApp 'zh-save'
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
    Check (($names -join ' ') -match '儲存|存檔') 'the save dialog is in Traditional Chinese'
    $file = Join-Path $folder '日誌.zip'
    Remove-Item $file -ErrorAction SilentlyContinue
    Chord @(0x12) 0x4E # Alt+N: the file name field
    Chord @(0x11) 0x41
    Unicode $file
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
        Check (($names -join ' ') -match '選擇資料夾|選取資料夾') 'the folder dialog is in Traditional Chinese'
        [void][Env.Win]::SetForegroundWindow($dialog)
        Unicode $folder
        KeyTap 0x0D 1500
        if (DialogOf $p.Id) { KeyTap 0x0D 1500 } # the first Enter only went into the folder
        Check ($p.WaitForExit(15000)) 'the folder dialog closed'
        $got = (Get-Content -Raw -Encoding utf8 $stdout).Trim()
        Check ($got -ceq $folder) "the chosen folder is '$got'"
    }
    finally { if (-not $p.HasExited) { $p.Kill() } }
}
FinishSuite
