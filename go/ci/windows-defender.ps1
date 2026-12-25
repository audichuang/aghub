# Turns Microsoft Defender back on, as on a user's machine: the runner images
# switch real-time protection off and exclude C:\ and D:\. Fails unless a test
# virus file is then blocked.
$ErrorActionPreference = 'Stop'
$p = Get-MpPreference
foreach ($name in 'ExclusionPath', 'ExclusionProcess', 'ExclusionExtension') {
    $drop = @($p.$name | Where-Object { $_ })
    if ($drop) { $remove = @{ $name = $drop }; Remove-MpPreference @remove }
}
Set-MpPreference -DisableRealtimeMonitoring $false -DisableBehaviorMonitoring $false -DisableIOAVProtection $false `
    -DisableScriptScanning $false -DisableArchiveScanning $false
Start-Sleep 5

# The EICAR test string, in two halves so that this file is not flagged.
$eicar = 'X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-' + 'ANTIVIRUS-TEST-FILE!$H+H*'
$file = Join-Path $env:RUNNER_TEMP 'defender-probe.txt'
try {
    [IO.File]::WriteAllText($file, $eicar)
    foreach ($try in 1..30) {
        Start-Sleep 1
        [IO.File]::ReadAllBytes($file) | Out-Null
    }
} catch {
    'Defender blocked the test file.'
    exit 0
}
throw 'Defender is not protecting'
