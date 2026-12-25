# The end to end run: the real exe on this runner's desktop against a real
# aghub-api and real files. See ../WINDOWS.md. It repoints the account's profile
# folder and trusts a test certificate, so only a throwaway CI runner may run it.
# $env:AGHUB_E2E_API is the backend, $env:AGHUB_E2E_CLI the released CLI;
# -Bin holds aghub.exe, gitserver.exe and, while pages are missing, aghub-wired.exe.
param(
    [Parameter(Mandatory)][string]$Bin,
    [Parameter(Mandatory)][string]$Out,
    [ValidateSet('en', 'zh-Hant')][string]$Lang = 'en',
    [ValidateSet('light', 'dark')][string]$ThemeName = 'light',
    [int]$Shard = 1,
    [int]$Shards = 1,
    [string]$Only = '*'
)
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true') { throw 'this changes the runner account and its trusted certificates: CI only' }
foreach ($name in 'AGHUB_E2E_API', 'AGHUB_E2E_CLI') {
    if (-not (Test-Path -LiteralPath ([Environment]::GetEnvironmentVariable($name)))) { throw "$name is not a file" }
}

. (Join-Path $PSScriptRoot '../lib.ps1')
. (Join-Path $PSScriptRoot 'lib.ps1')
. (Join-Path $PSScriptRoot 'fixtures.ps1')
foreach ($file in Get-ChildItem (Join-Path $PSScriptRoot 'scenarios/*.ps1') | Sort-Object Name) { . $file.FullName }

$script:Out = (New-Item -ItemType Directory -Force $Out).FullName
$script:Bin = (Resolve-Path $Bin).Path
$script:ReportFile = Join-Path $script:Out 'e2e.txt'
$script:Lang = $Lang
$script:ThemeName = $ThemeName
$locales = Join-Path $PSScriptRoot '../../internal/assets/locales'
$script:En = Read-Locale (Join-Path $locales 'en.json')
$script:Loc = $Lang -eq 'en' ? $script:En : (Read-Locale (Join-Path $locales "$Lang.json"))
$script:WiredExe = (Test-Path (Join-Path $script:Bin 'aghub-wired.exe')) ? 'aghub-wired.exe' : 'aghub.exe'
$script:RealAppData = $env:APPDATA
$script:Path0 = $env:PATH
$script:Root = 'C:\e2e'
$script:Memory = [Collections.Generic.List[string]]::new()
$script:Defects = [Collections.Generic.List[string]]::new()
$script:NotCovered = [Collections.Generic.List[string]]::new()
$script:StepName = ''
$script:ArmEmulated = $false

# windows-11-arm starts with the first logon screens over the desktop.
$oobe = 'HKLM:\SOFTWARE\Policies\Microsoft\Windows\OOBE'
$null = New-Item -Force $oobe
Set-ItemProperty $oobe DisablePrivacyExperience 1 -Type DWord
Get-Process WWAHost, UserOOBEBroker, StartMenuExperienceHost, SearchHost -ErrorAction SilentlyContinue | ForEach-Object {
    Write-Host "closing $($_.ProcessName), which covers the desktop"
    Stop-Process $_ -Force -ErrorAction SilentlyContinue
}
Set-BestResolution
Theme ($ThemeName -eq 'light' ? 1 : 0)
$os = (Get-CimInstance Win32_OperatingSystem).Caption
$arch = [Runtime.InteropServices.RuntimeInformation]::OSArchitecture
Say "$os ($arch), $Lang, $ThemeName, shard $Shard of $Shards, screen $((ScreenRect).Right)x$((ScreenRect).Bottom)"
Say "cli: $(& $env:AGHUB_E2E_CLI --version)"

$saved = @{}
foreach ($name in 'USERPROFILE', 'HOME', 'HOMEDRIVE', 'HOMEPATH', 'APPDATA', 'LOCALAPPDATA', 'PATH', 'TEMP', 'TMP', 'XDG_STATE_HOME') {
    $saved[$name] = [Environment]::GetEnvironmentVariable($name)
}
$profilePath = (Get-ItemProperty -LiteralPath $script:ProfileKey).ProfileImagePath
function Restore-Account {
    Set-ItemProperty -LiteralPath $script:ProfileKey ProfileImagePath $profilePath
    # PowerShell hands SetEnvironmentVariable "" for $null, which would leave
    # an empty variable where there was none.
    foreach ($name in $saved.Keys) {
        if ($null -eq $saved[$name]) { Remove-Item "Env:$name" -ErrorAction SilentlyContinue }
        else { [Environment]::SetEnvironmentVariable($name, $saved[$name]) }
    }
}
$git = $null
try {
    # One git server and certificate for the run.
    $script:GitRoot = Join-Path $script:Root 'git'
    $null = New-Item -ItemType Directory -Force (Join-Path $script:GitRoot 'bare'), (Join-Path $script:GitRoot 'work')
    $pem = Join-Path $script:Root 'loopback.cer'
    $gitLog = Join-Path $script:Out 'gitserver.log'
    $git = Start-Process (Join-Path $script:Bin 'gitserver.exe') -PassThru -NoNewWindow `
        -ArgumentList '-root', (Join-Path $script:GitRoot 'bare'), '-cert', $pem `
        -RedirectStandardOutput $gitLog -RedirectStandardError "$gitLog.err"
    $script:GitPort = Wait-For { if ((Get-Content -Raw $gitLog) -match 'PORT=\s*(\d+)') { $Matches[1] } } 'the git server' 30
    $cert = Import-Certificate -FilePath $pem -CertStoreLocation Cert:\LocalMachine\Root
    $env:GIT_SSL_CAINFO = $pem
    # Nothing but loopback answers: whatever else is asked for goes to a port
    # nothing listens on.
    $env:HTTP_PROXY = $env:HTTPS_PROXY = $env:ALL_PROXY = 'http://127.0.0.1:9'
    $env:NO_PROXY = '127.0.0.1,localhost'

    $all = @($script:Scenarios | Where-Object { $_.Name -like $Only })
    $mine = @(for ($i = 0; $i -lt $all.Count; $i++) { if ($i % $Shards -eq $Shard - 1) { $all[$i] } })
    Say "$($mine.Count) of $($all.Count) scenarios"
    if (-not $mine) { throw 'no scenario selected' }
    if ($arch -eq 'Arm64') { Select-ArmBuild }
    foreach ($scenario in $mine) {
        Invoke-Scenario $scenario
        Restore-Account
    }
}
finally {
    Restore-Account
    if ($cert) { Remove-Item "Cert:\LocalMachine\Root\$($cert.Thumbprint)" -ErrorAction SilentlyContinue }
    if ($git -and -not $git.HasExited) { $git.Kill() }
    Remove-Item 'HKCU:\Software\Classes\aghub' -Recurse -ErrorAction SilentlyContinue

    foreach ($defect in $script:Defects) { Say "defect: $defect" }
    $summary = @(
        "## e2e: $os ($arch), $Lang, $ThemeName, shard $Shard/$Shards", ''
        (Get-Content $script:ReportFile | Where-Object { $_ -match '^(ok |PARTIAL |FAIL |== )' } | ForEach-Object { "- $_" })
        '', '| scenario | app at start, MB | at end, MB |', '| --- | --- | --- |', $script:Memory
        '', '### Product defects seen by this run (they do not fail it)', ($script:Defects | ForEach-Object { "- $_" })
        '', '### not covered'
        ($script:NotCovered | ForEach-Object { "- $_" })
        '- Update withholding a skill whose stored copy was edited by hand: there is no such behaviour, an update restores the source (skills/aghub-cli says so). A diverged agent copy is withheld and tested.'
        '- skills.sh search and install: a public service, blocked'
        '- What Explorer shows after "Open folder": it runs under the runner''s real profile and reads the swapped home as its own. Checked only that it was asked for ...\.claude\skills\alpha-notes.'
        '- Inference providers, Projects and Add Project: "Not ported yet" in this build'
        '- Connecting to or testing a remote host: there is none; only the dialog''s validation and saving'
        '- Confirming a skill deep link: it fetches from github.com'
        '- aghub:// import **in the shipped exe**: main.go never hands the parsed link to the import dialog. The dialog''s scenario ran on aghub-wired.exe.'
        '- Global MCP and sub-agent writes **under a real Windows home**: they fail (see the scenario mcp-global-write-real-home), so every other scenario that writes them runs with XDG_STATE_HOME set.'
    )
    if ($script:WiredExe -ne 'aghub.exe') {
        $summary += '- Create skill, import from folder, import from git, the source view and accept rename **in the shipped exe**: it says "Not ported yet". Their scenarios ran on aghub-wired.exe, built with ci/e2e/wiring/overlay.sh, which is CI only.'
    }
    if ($arch -eq 'Arm64') { $summary += '- A native arm64 backend and CLI: both are x64 under emulation.' }
    if ($script:ArmEmulated) { $summary += '- **Driving the native arm64 app**: its elements have no UI Automation rectangle. Every scenario of this job ran on the amd64 build under emulation; the native build was only started and its elements read by name.'
        $summary += '- The 200 MB memory budget and memory growth on this job: an emulated process, so the numbers are recorded and not judged.' }
    if ($env:GITHUB_STEP_SUMMARY) { $summary | Add-Content $env:GITHUB_STEP_SUMMARY -Encoding utf8 }
}
if ($script:failed.Count) { Say "$($script:failed.Count) scenario(s) failed"; exit 1 }
Say 'all scenarios passed'
exit 0 # else the step takes the exit code of the last command that was run
