# The old app, installed by its own setup, takes the Go build through its own
# updater, the Go build then the next one, and the old setup is put back over it;
# then the same from the old MSI, and the uninstaller. $Old is build-old.sh's,
# $Releases has $env:FIRST and $env:NEXT of ci/release. For a throwaway runner.
param([Parameter(Mandatory)][string]$Old, [Parameter(Mandatory)][string]$Releases, [Parameter(Mandatory)][string]$Out)
if (-not $env:GITHUB_ACTIONS) { throw 'for a throwaway runner only' }
$Bin = $Releases
$first = $env:FIRST
$next = $env:NEXT
. "$PSScriptRoot/../env/lib.ps1"
$Old = (Resolve-Path $Old).Path
$Releases = (Resolve-Path $Releases).Path
StartSuite 'upgrade'

$dir = Join-Path $env:LOCALAPPDATA 'aghub'
$app = Join-Path $dir 'aghub.exe'
$prefs = Join-Path $env:APPDATA 'com.akrc.aghub\store.json'
$log = Join-Path $env:LOCALAPPDATA 'com.akrc.aghub\logs\aghub.log'
$served = Join-Path $env:RUNNER_TEMP 'served'
$startMenu = Join-Path ([Environment]::GetFolderPath('Programs')) 'aghub.lnk'
$desktop = Join-Path ([Environment]::GetFolderPath('Desktop')) 'aghub.lnk'
$run = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'

function Serve([string]$version) { Copy-Item -Force "$Releases\$version\latest-windows.json" "$served\latest.json" }
function Page([string]$step) {
    $answer = node "$PSScriptRoot/old-app.mjs" $step 2>&1
    if ($LASTEXITCODE) { throw "the page: $($answer -join ' ')" }
    Say "     $step $answer"
    [string]$answer
}
function Running([string]$path = $app) { Get-Process aghub -ErrorAction SilentlyContinue | Where-Object Path -EQ $path | Select-Object -First 1 }
function Version { if (Test-Path $app) { (Get-Item $app).VersionInfo.ProductVersion } }
# The Go app, once it runs as $version and shows its window.
function GoApp([string]$version) {
    $ok = Until { (Version) -eq $version -and (Running) } 90
    if (-not $ok) {
        Get-Process | Where-Object { $_.Modules.FileName -like "$dir\*" } | ForEach-Object { Say "     $($_.Name) $($_.Id) has a file of $dir open" }
        throw "version $version does not run from $app; there is $(Version), running: $((Get-Process aghub -ErrorAction SilentlyContinue).Path)"
    }
    $p = Running
    $hwnd = MainWindow $p.Id
    if ($hwnd -eq [IntPtr]::Zero) { throw "$version has no window" }
    Front $hwnd
    Settle $hwnd
    @{ p = $p; hwnd = $hwnd; run = $version }
}
function Shows($go, [string]$text) { [bool](UiaAll $go.hwnd | Where-Object { $_.Current.Name -like "*$text*" }) }
function Expect([scriptblock]$test, [string]$what, [int]$seconds = 30) { Check (Until $test $seconds) $what }
function Entries {
    'HKCU:\Software', 'HKLM:\Software', 'HKLM:\Software\WOW6432Node' | ForEach-Object {
        Get-ItemProperty "$_\Microsoft\Windows\CurrentVersion\Uninstall\*" -ErrorAction SilentlyContinue | Where-Object { $_.PSObject.Properties['DisplayName'] -and $_.DisplayName -like '*aghub*' }
    }
}
function Shortcuts {
    $shell = New-Object -ComObject WScript.Shell
    $places = 'Programs', 'CommonPrograms', 'Desktop', 'CommonDesktopDirectory' | ForEach-Object { [Environment]::GetFolderPath($_) }
    Get-ChildItem $places -Recurse -Filter '*aghub*.lnk' | ForEach-Object { "$($_.FullName) -> $($shell.CreateShortcut($_.FullName).TargetPath)" } | Sort-Object -Unique
}
function RunEntry { (Get-Item $run -ErrorAction SilentlyContinue)?.GetValue('aghub') }
# The runner is elevated, and then the old app writes the machine's Run entry; for
# a user it writes these.
function AutostartOfAUser {
    $null = Page 'autostart'
    foreach ($key in $run.Substring(5), '\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run') {
        $machine = Get-Item "HKLM:$key" -ErrorAction SilentlyContinue
        if ($null -eq $machine -or $null -eq $machine.GetValue('aghub')) { continue }
        if (-not (Test-Path "HKCU:$key")) { $null = New-Item "HKCU:$key" -Force }
        Set-ItemProperty "HKCU:$key" 'aghub' $machine.GetValue('aghub') -Type $machine.GetValueKind('aghub')
        Remove-ItemProperty "HKLM:$key" 'aghub'
    }
    Say "     Run entry: $(RunEntry)"
}
# One installed copy, whichever build it is.
function OneCopy([string]$version) {
    $entries = @(Entries)
    Check ($entries.Count -eq 1 -and $entries[0].DisplayName -eq 'aghub' -and $entries[0].DisplayVersion -eq $version) "one entry in the installed apps: $(($entries | ForEach-Object { "$($_.DisplayName) $($_.DisplayVersion) by $($_.Publisher) $($_.UninstallString)" }) -join '; ')"
    Check ($entries[0].InstallLocation -eq "`"$dir`"" -and $entries[0].UninstallString -eq "`"$dir\uninstall.exe`"") "for $dir"
    $links = @(Shortcuts)
    Check ($links.Count -eq 2 -and @($links | Where-Object { $_.EndsWith("-> $app") }).Count -eq 2) "one shortcut in the start menu and one on the desktop: $($links -join '; ')"
    Check (-not (Test-Path (Join-Path $env:ProgramFiles 'aghub'))) 'nothing in Program Files'
    Check ((Get-ItemPropertyValue 'HKCU:\Software\Classes\aghub\shell\open\command' '(default)') -eq "`"$app`" `"%1`"") 'aghub:// opens this copy'
}
function GoFiles {
    $files = @(Get-ChildItem $dir -Recurse -File -Name | Sort-Object)
    Check (($files -join ' ') -eq 'aghub.exe uninstall.exe') "its files: $($files -join ' ')"
}
function DataKept {
    $s = Get-Content -Raw $prefs | ConvertFrom-Json
    Check ($s.theme -eq 'dark' -and $s.language -eq 'zh-Hant') "theme and language: $($s.theme) $($s.language)"
    Check ("$($s.starredSkills)" -match 'pdf') "favourites: $($s.starredSkills)"
    Check (($s.skillTags | ConvertTo-Json -Compress) -match 'work') "tags: $($s.skillTags | ConvertTo-Json -Compress)"
    Check ($s.projects[0].path -eq '/tmp/demo') "projects: $($s.projects | ConvertTo-Json -Compress)"
}
function Press($go, [string]$name, [string]$type = 'Button') { Click (Find $go.hwnd $name $type) }
function About($go) { Press $go (T 'settings'); Press $go (T 'application') 'TabItem'; Settle $go.hwnd }

$skill = Join-Path $env:USERPROFILE '.claude\skills\pdf'
New-Item -ItemType Directory -Force $skill, $served | Out-Null
Set-Content (Join-Path $skill 'SKILL.md') "---`nname: pdf`ndescription: Reads PDF files.`n---`n`n# pdf`n"
Copy-Item -Recurse -Force "$Releases\*" $served
Serve $first
$server = Start-Process node -ArgumentList "$PSScriptRoot/server.mjs", $served -PassThru -NoNewWindow -RedirectStandardOutput (Join-Path $Out 'server.log') -RedirectStandardError (Join-Path $Out 'server.err.log')

Scenario 'the old app, installed by its setup and used' {
    Start-Process (Join-Path $Old 'old-setup.exe') -ArgumentList '/P' -Wait
    Say "     files: $((Get-ChildItem $dir -Recurse -File -Name) -join ' ')"
    Say "     place: $(Get-ItemPropertyValue 'HKCU:\Software\akrc\aghub' '(default)')"
    OneCopy '2.44.3'
    Start-Process $startMenu
    $null = Page 'seed'
    $null = Page 'provider'
    AutostartOfAUser
    $script:before = Page 'read'
    Start-Sleep -Seconds 3
    Shot 'old'
}

Scenario 'it updates itself to the Go app' {
    $null = Page 'update'
    $go = GoApp $first
    WindowShot 'updated' $go.hwnd
    Shot 'updated-desktop'
    OneCopy $first
    GoFiles
    Check (@(Get-Process aghub-api, 'aghub-*installer*' -ErrorAction SilentlyContinue).Count -eq 0) 'neither the old server nor the installer still runs'
    DataKept
    Expect { Shows $go 'demo' } 'the project is in the window'
    Check (Shows $go (T 'settings')) 'the window is in Traditional Chinese'
    $port = [regex]::Matches((Get-Content -Raw $log), 'embedded API server port=(\d+)')[-1].Groups[1].Value
    $key = Invoke-RestMethod "http://127.0.0.1:$port/api/v1/inference/providers/upgradetest/password"
    Check ($key.api_key -eq 'sk-from-the-old-app') "the provider's key comes from the Credential Manager"
    Check ("$(RunEntry)" -match 'aghub\.exe') "start at login is still on: $(RunEntry)"
    About $go
    $box = Find $go.hwnd (T 'settingsAutostartToggleLabel') ''
    Check ($box.GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Current.ToggleState -eq 'On') 'and the setting says so'
    WindowShot 'about' $go.hwnd
    Start-Process 'aghub://import?type=skill&source=owner/repo&name=probe'
    Expect { Shows $go 'probe' } 'a deep link reaches it'
    WindowShot 'link' $go.hwnd
    Check (@(Get-Process aghub).Count -eq 1) 'in the same process'
}

Scenario 'the Go app updates itself' {
    $p = Running
    $p.Kill(); $null = $p.WaitForExit(5000)
    Start-Process $startMenu
    $go = GoApp $first
    About $go
    node "$PSScriptRoot/spoil.mjs" "$Releases\$next\latest-windows.json" "$served\latest.json"
    Press $go (T 'checkForUpdates')
    Press $go (T 'downloadAndInstall')
    Expect { Shows $go (T 'updateError') } 'a changed signature is refused'
    WindowShot 'refused' $go.hwnd
    Check ((Version) -eq $first -and -not $go.p.HasExited) 'and changes nothing'
    Serve $next
    Press $go (T 'checkAgain')
    Expect { Shows $go $next } 'the next version is offered'
    WindowShot 'offered' $go.hwnd
    Press $go (T 'downloadAndInstall')
    $go = GoApp $next
    OneCopy $next
    GoFiles
    DataKept
    About $go
    Expect { Shows $go $next } 'it runs as the new version'
    Press $go (T 'checkForUpdates')
    Expect { Shows $go (T 'noUpdatesAvailable') } 'and is up to date'
    Serve $first
    Press $go (T 'checkAgain')
    Start-Sleep -Seconds 3
    Check (Shows $go (T 'noUpdatesAvailable')) 'an older version is not offered'
    Say "     left in TEMP: $((Get-ChildItem $env:TEMP -Filter 'aghub-*' -Name) -join ' ')"
}

Scenario 'the way back' {
    Start-Process (Join-Path $Old 'old-setup.exe') -ArgumentList '/P' -Wait
    OneCopy '2.44.3'
    Start-Process $startMenu
    $after = Page 'read'
    Check ($after -eq $script:before) 'the old app has its data'
    Shot 'back'
}

Scenario 'from the MSI, for all users, to the next version directly' {
    Serve $next
    Running | Stop-Process -Force
    Start-Process (Join-Path $dir 'uninstall.exe') -ArgumentList '/P' -Wait
    Expect { -not (Test-Path $app) } "the old build's uninstaller ran"
    # The place outlives the uninstaller, and the MSI would take it over.
    Remove-Item 'HKCU:\Software\akrc\aghub' -Recurse -ErrorAction SilentlyContinue
    Start-Process msiexec.exe -ArgumentList '/i', "`"$Old\old.msi`"", '/passive' -Wait
    $installed = Join-Path $env:ProgramFiles 'aghub\aghub.exe'
    Say "     entries: $((Entries | ForEach-Object { "$($_.DisplayName) $($_.DisplayVersion) $($_.UninstallString)" }) -join '; ')"
    Say "     shortcuts: $((Shortcuts) -join '; ')"
    Start-Process $installed
    AutostartOfAUser
    $null = Page 'update'
    $go = GoApp $next
    OneCopy $next
    GoFiles
    DataKept
    Check ("$(RunEntry)" -like "*$app*") "start at login follows: $(RunEntry)"
    WindowShot 'from-msi' $go.hwnd
}

Scenario 'uninstalling the Go app' {
    Start-Process (Join-Path $dir 'uninstall.exe') -ArgumentList '/P' -Wait
    Expect { -not (Test-Path $dir) } 'its folder is gone'
    Check (-not (Running)) 'it does not run any more'
    Check (@(Entries).Count -eq 0) 'no entry in the installed apps'
    Check (@(Shortcuts).Count -eq 0) 'no shortcut'
    Check ($null -eq (RunEntry)) 'no start at login'
    Check (-not (Test-Path 'HKCU:\Software\Classes\aghub')) 'no aghub://'
    Check (Test-Path $prefs) 'the settings stay, as the box to delete them was not ticked'
}

Copy-Item $log, $prefs $Out -ErrorAction SilentlyContinue
$server.Kill()
FinishSuite
