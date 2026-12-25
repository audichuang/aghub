# Turns Microsoft Defender back on, as on a user's machine: the runner images
# switch real-time protection off and exclude C:\ and D:\. Fails unless a test
# virus file is then blocked.
$ErrorActionPreference = 'Stop'
$p = Get-MpPreference
foreach ($name in 'ExclusionPath', 'ExclusionProcess', 'ExclusionExtension') {
    $drop = @($p.$name | Where-Object { $_ })
    if ($drop) { $remove = @{ $name = $drop }; Remove-MpPreference @remove }
}
$on = @{
    DisableRealtimeMonitoring = $false; DisableBehaviorMonitoring = $false; DisableIOAVProtection = $false
    DisableScriptScanning = $false; DisableArchiveScanning = $false
}

# The EICAR test string, in two halves so that this file is not flagged.
$eicar = 'X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-' + 'ANTIVIRUS-TEST-FILE!$H+H*'
# The service takes from seconds to minutes to start, and may drop a setting it
# gets before that. A new file each time: the verdict on an old one is cached.
foreach ($try in 1..60) {
    Set-MpPreference @on -ErrorAction Continue
    $file = Join-Path $env:RUNNER_TEMP "defender-probe-$try.txt"
    try {
        [IO.File]::WriteAllText($file, $eicar)
        Start-Sleep 5
        [IO.File]::ReadAllBytes($file) | Out-Null
        Remove-Item $file
    } catch {
        'Defender blocked the test file.'
        exit 0
    }
}
Get-MpComputerStatus | Format-List AMServiceEnabled, RealTimeProtectionEnabled, AntivirusEnabled
throw 'Defender is not protecting'
