# Turns Microsoft Defender back on, as on a user's machine: the runner images
# switch real-time protection off and exclude C:\ and D:\. Fails unless a test
# virus file is then actually blocked.
#
# -Keep lists folders to leave excluded, and then only real-time protection is
# switched: the arm64 image stops answering once its Go toolchain is scanned, or
# the other protections are switched on, and the tests are still running when the
# job times out.
param([string[]]$Keep = @())
$ErrorActionPreference = 'Stop'
if ($Keep) { Add-MpPreference -ExclusionPath $Keep }
$p = Get-MpPreference
foreach ($name in 'ExclusionPath', 'ExclusionProcess', 'ExclusionExtension') {
    $drop = @($p.$name | Where-Object { $_ -and $_ -notin $Keep })
    if ($drop) { $remove = @{ $name = $drop }; Remove-MpPreference @remove }
}
Set-MpPreference -DisableRealtimeMonitoring $false
if (-not $Keep) {
    Set-MpPreference -DisableBehaviorMonitoring $false -DisableIOAVProtection $false `
        -DisableScriptScanning $false -DisableArchiveScanning $false
}
Start-Sleep 5
$status = Get-MpComputerStatus
$status | Format-List AMRunningMode, AntivirusEnabled, RealTimeProtectionEnabled, BehaviorMonitorEnabled, IoavProtectionEnabled, AntivirusSignatureLastUpdated
"exclusions: $((Get-MpPreference).ExclusionPath -join ', ')"

# The EICAR test string, in two halves so that this file is not flagged.
$eicar = 'X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-' + 'ANTIVIRUS-TEST-FILE!$H+H*'
$file = Join-Path $env:RUNNER_TEMP 'defender-probe.txt'
$blocked = $false
try {
    [IO.File]::WriteAllText($file, $eicar)
    foreach ($try in 1..30) {
        Start-Sleep 1
        [IO.File]::ReadAllBytes($file) | Out-Null
    }
} catch { $blocked = $true }
if (-not $status.RealTimeProtectionEnabled -or -not $blocked) {
    throw "Defender is not protecting: real-time $($status.RealTimeProtectionEnabled), test file blocked $blocked"
}
'Defender real-time protection is on and blocked the test file.'
if ($env:GITHUB_STEP_SUMMARY) {
    "Defender: real-time protection on ($($status.AMRunningMode)), exclusions: $((Get-MpPreference).ExclusionPath -join ', '), test virus file blocked." |
        Add-Content -Encoding utf8 $env:GITHUB_STEP_SUMMARY
}
