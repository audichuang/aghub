# The updater behind a company proxy that is only in the Windows settings and wants
# the logged-in user (NTLM, Negotiate): it finds, downloads and verifies the
# published release. ../go/ci/blockproxy checks the sign-in with Windows itself.
if (-not $env:GITHUB_ACTIONS) { throw 'for a throwaway runner only' }
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path "$PSScriptRoot/../..").Path
$work = Join-Path $env:RUNNER_TEMP 'sign-in-proxy'
New-Item -ItemType Directory -Force $work | Out-Null
go -C "$root/../go" build -o "$work\blockproxy.exe" ./ci/blockproxy
if ($LASTEXITCODE) { throw 'blockproxy does not build' }
go -C $root test -c -o "$work\updater.test.exe" ./internal/updater
if ($LASTEXITCODE) { throw 'the test does not build' }

# Programs read the settings again only when told.
Add-Type -Namespace Lab -Name WinINet -MemberDefinition @'
[DllImport("wininet.dll")] public static extern bool InternetSetOption(IntPtr session, int option, IntPtr buffer, int length);
'@
$settings = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings'
function Set-SystemProxy([int]$enable, [string]$server) {
    Set-ItemProperty $settings ProxyServer $server
    Set-ItemProperty $settings ProxyEnable $enable
    foreach ($option in 39, 37) { [void][Lab.WinINet]::InternetSetOption([IntPtr]::Zero, $option, [IntPtr]::Zero, 0) }
}

$env:AGHUB_SIGN_IN_PROXY = '1'
foreach ($scheme in 'NTLM', 'Negotiate') {
    Set-Content -Encoding utf8NoBOM "$work\policy.json" "{`"Auth`": `"$scheme`"}"
    $log = "$work\$scheme.log"
    $url = "$work\$scheme.url"
    $proxy = Start-Process "$work\blockproxy.exe" -PassThru -NoNewWindow -RedirectStandardOutput $url -ArgumentList '-policy', "$work\policy.json", '-log', $log
    try {
        for ($i = 0; $i -lt 50 -and -not (Get-Content $url -ErrorAction SilentlyContinue); $i++) { Start-Sleep -Milliseconds 200 }
        Set-SystemProxy 1 ((Get-Content $url -TotalCount 1) -replace '^http://', '')
        Push-Location "$root/internal/updater"
        & "$work\updater.test.exe" '-test.v' '-test.run' '^TestThroughASignInProxy$'
        $code = $LASTEXITCODE
        Pop-Location
        Get-Content $log
        if ($code) { throw "$scheme`: the updater did not get through" }
        if (-not (Select-String -Quiet -SimpleMatch "\$env:USERNAME" $log)) { throw "$scheme`: nobody signed in" }
    } finally {
        Set-SystemProxy 0 ''
        Stop-Process $proxy
    }
}
