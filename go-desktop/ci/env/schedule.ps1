# The scheduled skill check against this runner's Task Scheduler: register, run,
# read the result, remove, and what the Tauri build left (TestRealSchedule of
# internal/page/settings), with the aghub-cli built here and with the released
# one, which is what a user of the Tauri build has.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Out)
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force $Out | Out-Null
$released = Join-Path $env:RUNNER_TEMP 'released'
Invoke-WebRequest https://github.com/audichuang/aghub/releases/latest/download/aghub-cli-x86_64-pc-windows-msvc.zip -OutFile "$released.zip"
Expand-Archive "$released.zip" $released -Force
$failed = $false
foreach ($cli in (Resolve-Path "$Bin/aghub-cli.exe").Path, "$released\aghub-cli.exe") {
    $env:AGHUB_SCHEDULE_CLI = $cli
    $log = & "$Bin/settings.test.exe" '-test.run' 'TestRealSchedule' '-test.v' 2>&1
    $code = $LASTEXITCODE
    $log | Tee-Object -Append "$Out/schedule.log"
    # A skipped test exits 0 too.
    if ($code -or -not ($log -match '--- PASS: TestRealSchedule')) { $failed = $true }
}
if ($failed) { exit 1 }
