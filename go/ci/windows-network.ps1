# The network of a company Windows PC (#120), made real on a disposable runner:
#   - Windows Firewall keeps git and aghub from the internet, so the only way out is
#     the proxy on loopback (ci/blockproxy);
#   - the proxy is named in the user's Windows settings only, no environment variable;
#   - it opens TLS with a company certificate authority from the Windows store, and
#     refuses the git protocol.
# Every scenario installs, checks and updates with aghub-cli and through aghub-api,
# and must leave the files and the lock git leaves.
#
# It changes the firewall, the certificate store and the proxy settings, and writes to
# the real profile, so it runs in CI only. The runner's own agent stays reachable: the
# firewall rules name programs, and the proxy lets every host but GitHub's pass.
$ErrorActionPreference = 'Stop'
if ($env:CI -ne 'true' -or -not $IsWindows) { throw 'changes the firewall and the system proxy: Windows CI runners only' }

$userHome = $env:USERPROFILE
$installed = '.claude\skills', '.agents', '.aghub'
foreach ($dir in $installed) {
    if (Test-Path "$userHome\$dir") { throw "refusing: $userHome\$dir exists" }
}
$work = "$env:RUNNER_TEMP\company-network"
New-Item -ItemType Directory -Force $work, "$work\fake\o", "$userHome\.claude" | Out-Null
foreach ($program in 'cmd/aghub-cli', 'cmd/aghub-api', 'ci/blockproxy') {
    go build -C (Split-Path $PSScriptRoot) -trimpath -o "$work\bin\$(Split-Path -Leaf $program).exe" "./$program"
    if ($LASTEXITCODE) { throw "building $program failed" }
}
$cli = "$work\bin\aghub-cli.exe"
$gitExe = (Get-Command git).Source
$system = "$env:SystemRoot\System32"
$settings = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings'
$settingNames = 'ProxyEnable', 'ProxyServer', 'ProxyOverride', 'AutoConfigURL'
$rule = 'aghub-network-lab'

function Assert($condition, [string]$message) { if (-not $condition) { throw $message } }
function Assert-Text([string]$text, [string[]]$wants) {
    foreach ($want in $wants) { Assert $text.Contains($want) "no '$want' in:`n$text" }
}

# ── running programs ────────────────────────────────────────────────────────

$script:run = 0
$script:commands = @()

# A fresh machine: nothing installed, no cache, no lock.
function Reset-Machine {
    foreach ($dir in $installed) { if (Test-Path "$userHome\$dir") { Remove-Item -Recurse -Force "$userHome\$dir" } }
    $script:run++
    New-Item -ItemType Directory "$work\run$script:run" | Out-Null
}

# $extra are environment variables; none of a proxy or a token is inherited.
function New-Start([string]$program, [string[]]$arguments, [hashtable]$extra) {
    $start = [Diagnostics.ProcessStartInfo]::new($program)
    foreach ($a in $arguments) { $start.ArgumentList.Add($a) }
    $start.WorkingDirectory = $userHome
    $start.UseShellExecute = $false
    $start.RedirectStandardOutput = $start.RedirectStandardError = $true
    $start.StandardOutputEncoding = $start.StandardErrorEncoding = [Text.Encoding]::UTF8
    foreach ($name in 'HTTP_PROXY', 'HTTPS_PROXY', 'ALL_PROXY', 'NO_PROXY', 'GITHUB_TOKEN', 'GH_TOKEN', 'GIT_PASSWORD',
        'CLAUDE_CONFIG_DIR', 'CODEX_HOME') { [void]$start.Environment.Remove($name) }
    $state = "$work\run$script:run"
    $vars = @{
        XDG_STATE_HOME = "$state\state"; XDG_DATA_HOME = "$state\data"; XDG_CONFIG_HOME = "$state\config"
        AGHUB_DATA_DIR = "$state\app"; PATH = "$(Split-Path $gitExe);$system"
        # Git for Windows may not look into the Windows store.
        GIT_SSL_CAINFO = "$work\ca.pem"; GIT_CONFIG_GLOBAL = "$work\gitconfig"
    }
    foreach ($name in $extra.Keys) { $vars[$name] = $extra[$name] }
    foreach ($name in $vars.Keys) { $start.Environment[$name] = $vars[$name] }
    $start
}

# Runs to the end, or for $limit seconds (then Code is -1).
function Invoke-Program([string]$program, [string[]]$arguments, [hashtable]$extra = @{}, [int]$limit = 120) {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $p = [Diagnostics.Process]::Start((New-Start $program $arguments $extra))
    $out, $err = $p.StandardOutput.ReadToEndAsync(), $p.StandardError.ReadToEndAsync()
    $peak = 0
    while (-not $p.WaitForExit(15) -and $clock.Elapsed.TotalSeconds -lt $limit) {
        try { $p.Refresh(); $peak = [Math]::Max($peak, $p.PeakWorkingSet64) } catch { }
    }
    $code = -1
    if ($p.HasExited) { $code = $p.ExitCode } else { $p.Kill($true) }
    $r = @{ Code = $code; Text = $out.Result + $err.Result; Out = $out.Result; Seconds = $clock.Elapsed.TotalSeconds; PeakMB = $peak / 1MB }
    Write-Host ('$ {0} {1}  -> exit {2}, {3:n1} s, {4:n0} MB' -f (Split-Path -Leaf $program), ($arguments -join ' '), $code, $r.Seconds, $r.PeakMB)
    if ($program -eq $cli) {
        $script:commands += $r
        Assert ($r.Seconds -lt 60) "took $($r.Seconds) s:`n$($r.Text)"
        Assert ($r.PeakMB -lt 64) "used $($r.PeakMB) MB"
    }
    $r
}

function Invoke-Aghub([string]$line, [hashtable]$extra = @{}, [int]$code = 0) {
    $r = Invoke-Program $cli ($line -split ' ') $extra
    Assert ($r.Code -eq $code) "exit $($r.Code), expected $code`n$($r.Text)"
    $r
}

function Invoke-Git([string[]]$arguments) {
    $out = & $gitExe -c core.autocrlf=false -c user.name=t -c user.email=t@t @arguments
    if ($LASTEXITCODE) { throw "git $arguments failed" }
    $out
}

# What is installed: files with their hash, links with their target, and the lock
# without its times.
function Get-Installed {
    $lines = foreach ($dir in $installed) {
        if (-not (Test-Path "$userHome\$dir")) { continue }
        foreach ($item in Get-ChildItem -Recurse -Force "$userHome\$dir") {
            $name = $item.FullName.Substring($userHome.Length)
            if ($item.LinkType) { "$name -> $($item.Target)" }
            elseif ($item.PSIsContainer) { "$name\" }
            else { "$name $((Get-FileHash $item.FullName).Hash)" }
        }
    }
    $lock = "$work\run$script:run\state\skills\.skill-lock.json"
    if (Test-Path $lock) { $lines = @($lines) + ((Get-Content -Raw $lock) -replace '"(installedAt|updatedAt)": *"[^"]*"', '"$1": ""') }
    $lines -join "`n"
}

function Assert-Same([string]$got, [string]$want, [string]$what) {
    if ($got -cne $want) {
        $diff = Compare-Object ($want -split "`n") ($got -split "`n") | ForEach-Object { "$($_.SideIndicator) $($_.InputObject)" }
        throw "$what differs from git's:`n$($diff -join "`n")"
    }
}

# ── the network ─────────────────────────────────────────────────────────────

Add-Type -Namespace Lab -Name WinINet -MemberDefinition '[DllImport("wininet.dll")] public static extern bool InternetSetOption(IntPtr h, int option, IntPtr buffer, int length);'

# The user's proxy settings, as the Settings app writes them. Names not given are unset.
function Set-SystemProxy([hashtable]$values) {
    # Windows puts a proxy back that is only removed, not switched off.
    if (-not $values.ContainsKey('ProxyEnable')) { $values.ProxyEnable = 0 }
    foreach ($name in $settingNames) {
        if ($values.ContainsKey($name)) { Set-ItemProperty $settings $name $values[$name] }
        else { Remove-ItemProperty $settings $name -ErrorAction SilentlyContinue }
    }
    foreach ($option in 39, 37) { [void][Lab.WinINet]::InternetSetOption([IntPtr]::Zero, $option, [IntPtr]::Zero, 0) }
}

# See the policy type of ci/blockproxy.
function Set-Policy([hashtable]$policy) {
    ConvertTo-Json $policy | Set-Content -Encoding utf8NoBOM "$work\policy.json"
    $script:logStart = @(Get-ProxyLog -All).Count
}

function Get-ProxyLog([switch]$All) {
    if (-not (Test-Path "$work\proxy.log")) { return }
    $lines = @(Get-Content "$work\proxy.log")
    if ($All) { $lines } else { $lines | Select-Object -Skip $script:logStart }
}

function Set-Upstream([string]$commit) { Invoke-Git '--git-dir', "$work\fake\o\r.git", 'update-ref', 'refs/heads/main', $commit | Out-Null }

# ── install, check, and update after the source changed ─────────────────────

function Test-Cli([hashtable]$extra = @{}) {
    Reset-Machine
    Set-Upstream $first
    [void](Invoke-Aghub 'source sync o/r -g --install-missing --yes --json' $extra)
    Get-Installed
    $check = 'check skills --online --json -g'
    $r = Invoke-Aghub $check $extra
    Assert (([regex]::Matches($r.Out, '"status": "upToDate"')).Count -eq 2) "after the install:`n$($r.Text)"
    Set-Upstream $second
    Assert-Text (Invoke-Aghub $check $extra).Out '"status": "updateAvailable"', '"status": "upToDate"'
    Assert-Text (Invoke-Aghub 'apply-update skills --outdated --yes --json -g' $extra).Out '"success": true'
    $r = Invoke-Aghub $check $extra
    Assert (([regex]::Matches($r.Out, '"status": "upToDate"')).Count -eq 2) "after the update:`n$($r.Text)"
    Get-Installed
}

# Calls $body with a function that sends one request to a server on this machine.
function Use-Api([scriptblock]$body, [hashtable]$extra = @{}) {
    $p = [Diagnostics.Process]::Start((New-Start "$work\bin\aghub-api.exe" @('--port', '0') $extra))
    $err = $p.StandardError.ReadToEndAsync()
    try {
        $port = $p.StandardOutput.ReadLine() -replace '^AGHUB_API_PORT=', ''
        $send = {
            param([string]$request, [hashtable]$json)
            $method, $path = $request -split ' ', 2
            $call = @{ Method = $method; Uri = "http://127.0.0.1:$port/api/v1$path"; NoProxy = $true; SkipHttpErrorCheck = $true; TimeoutSec = 120 }
            if ($json) { $call.Body = ConvertTo-Json $json; $call.ContentType = 'application/json' }
            $clock = [Diagnostics.Stopwatch]::StartNew()
            $answer = Invoke-WebRequest @call
            Write-Host ('{0} -> {1}, {2:n1} s' -f $request, $answer.StatusCode, $clock.Elapsed.TotalSeconds)
            if ($clock.Elapsed.TotalSeconds -ge 60) { throw "$request took too long" }
            $answer
        }.GetNewClosure()
        & $body $send
        $p.Refresh()
        Write-Host ('aghub-api used {0:n0} MB' -f ($p.PeakWorkingSet64 / 1MB))
        Assert ($p.PeakWorkingSet64 -lt 64MB) "aghub-api used $($p.PeakWorkingSet64) bytes"
    } catch {
        $p.Kill()
        throw "$_`naghub-api:`n$($err.Result)"
    } finally {
        if (-not $p.HasExited) { $p.Kill() }
        $p.WaitForExit()
    }
}

function Test-Api([hashtable]$extra = @{}) {
    Reset-Machine
    Set-Upstream $first
    Use-Api -extra $extra {
        param($send)
        $scan = & $send 'POST /skills/git/scan' @{ url = 'https://github.com/o/r' }
        Assert-Text $scan.Content '"branches":["main"],"current_branch":"main"'
        $r = & $send 'POST /skills/git/install' @{ session_id = ($scan.Content | ConvertFrom-Json).session_id
            skill_paths = @('skills/alpha', 'skills/beta'); agents = @('claude'); scope = 'global' }
        Assert (([regex]::Matches($r.Content, '"success":true')).Count -eq 2) $r.Content
        Get-Installed
        Assert-Text (& $send 'GET /skills/check-updates?scope=global').Content '"status":"upToDate"'
        Set-Upstream $second
        Assert-Text (& $send 'GET /skills/check-updates?scope=global').Content '"status":"updateAvailable"', '"status":"upToDate"'
        Assert-Text (& $send 'POST /skills/apply-update' @{ name = 'alpha'; scope = 'global'; confirm = $true }).Content '"success":true'
        Get-Installed
    }
}

# Both programs, compared with what they leave where git works.
function Test-Lifecycle([hashtable]$extra = @{}) {
    foreach ($surface in 'Cli', 'Api') {
        $got = @(& "Test-$surface" $extra)
        Assert ($got.Count -eq 2) "Test-$surface returned $($got.Count) trees"
        Assert-Same $got[0] $want[$surface][0] "$surface install"
        Assert-Same $got[1] $want[$surface][1] "$surface update"
    }
    $served = Get-ProxyLog | Where-Object { $_ -match 'POST .*git-upload-pack' }
    Assert (-not $served) "git was used after all: $served"
}

$script:results = @()

function Test-Scenario([string]$name, [scriptblock]$body) {
    Write-Host "::group::$name"
    $script:commands = @()
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $failure = $null
    try {
        Set-SystemProxy @{ ProxyEnable = 1; ProxyServer = $proxy }
        & $body
    } catch { $failure = $_ }
    $slowest = ($script:commands | ForEach-Object { $_.Seconds } | Measure-Object -Maximum).Maximum
    $peak = ($script:commands | ForEach-Object { $_.PeakMB } | Measure-Object -Maximum).Maximum
    $script:results += '| {0} | {1} | {2:n0} s | {3:n1} s | {4:n0} MB |' -f $name, ($failure ? 'FAILED' : 'ok'), $clock.Elapsed.TotalSeconds, $slowest, $peak
    if ($failure) {
        Write-Host "$failure`n$($failure.ScriptStackTrace)`nproxy log:`n$((Get-ProxyLog | Select-Object -Last 60) -join "`n")"
        $script:failed = $true
    }
    Write-Host '::endgroup::'
    if ($failure) { Write-Host "::error::$name failed" }
}

# ── the fake github.com ─────────────────────────────────────────────────────

[IO.File]::WriteAllText("$work\gitconfig", "[http]`n`tsslBackend = openssl`n")
$source = "$work\source"
Invoke-Git 'init', '-q', '-b', 'main', $source | Out-Null
function Write-Source([string]$name, [string]$text) {
    New-Item -ItemType Directory -Force (Split-Path "$source\$name") | Out-Null
    [IO.File]::WriteAllText("$source\$name", $text)
}
function Save-Commit {
    Invoke-Git '-C', $source, 'add', '--all' | Out-Null
    Invoke-Git '-C', $source, 'update-index', '--chmod=+x', 'skills/alpha/scripts/run.sh' | Out-Null
    Invoke-Git '-C', $source, 'commit', '-q', '-m', 'x' | Out-Null
    Invoke-Git '-C', $source, 'rev-parse', 'HEAD'
}
Write-Source 'skills\alpha\SKILL.md' "---`nname: alpha`ndescription: v1`n---`n"
Write-Source 'skills\alpha\scripts\run.sh' "#!/bin/sh`necho v1`n"
Write-Source 'skills\beta\SKILL.md' "---`nname: beta`ndescription: v1`n---`n"
Write-Source 'skills\beta\data.bin' ("`0`r`n data" * 40000)
Write-Source '.gitattributes' ".gitattributes export-ignore`n/tests export-ignore`n*.sh text eol=lf`n"
Write-Source 'tests\only.txt' "not downloaded`n"
$first = Save-Commit
Write-Source 'skills\alpha\SKILL.md' "---`nname: alpha`ndescription: v2`n---`n"
Write-Source 'skills\alpha\added.txt' "new`n"
$second = Save-Commit
Invoke-Git 'clone', '-q', '--bare', $source, "$work\fake\o\r.git" | Out-Null

# ── the lab ─────────────────────────────────────────────────────────────────

$before = Get-ItemProperty $settings
$firewall = Get-NetFirewallProfile | Select-Object Name, Enabled
$gitRoot = Split-Path (Split-Path $gitExe)
$blocked = @(Get-ChildItem -Recurse -File $gitRoot -Filter 'git*.exe' | ForEach-Object FullName) + $cli + "$work\bin\aghub-api.exe"
$proxyProcess = $certificate = $null
try {
    Set-Policy @{ Real = $true; Git = 'refuse' }
    $proxyProcess = Start-Process "$work\bin\blockproxy.exe" -PassThru -NoNewWindow -RedirectStandardOutput "$work\proxy.url" -ArgumentList (
        '-policy', "$work\policy.json", '-ca', "$work\ca.pem", '-fake', "$work\fake", '-log', "$work\proxy.log")
    for ($i = 0; $i -lt 50 -and -not (Get-Content "$work\proxy.url" -ErrorAction SilentlyContinue); $i++) { Start-Sleep -Milliseconds 200 }
    $proxyURL = Get-Content "$work\proxy.url" -TotalCount 1
    $proxy = $proxyURL -replace '^http://', ''
    $certificate = Import-Certificate "$work\ca.pem" -CertStoreLocation Cert:\LocalMachine\Root

    Set-NetFirewallProfile -All -Enabled True
    foreach ($program in $blocked) {
        netsh advfirewall firewall add rule name=$rule dir=out action=block profile=any program=$program | Out-Null
        if ($LASTEXITCODE) { throw "no firewall rule for $program" }
    }
    Write-Host "$($blocked.Count) programs are blocked, the proxy is $proxy"

    Test-Scenario 'The lab holds' {
        # Asks nobody but the settings: shows what the scenarios start from.
        Get-ItemProperty $settings | Select-Object $settingNames | Format-List | Out-String | Write-Host
        $direct = Invoke-Program $gitExe @('ls-remote', 'https://github.com/git/git', 'HEAD') @{ GIT_TERMINAL_PROMPT = '0' } 20
        Write-Host $direct.Text
        Assert ($direct.Code -ne 0) 'git reaches github.com'
        $through = Invoke-Program $gitExe @('-c', "http.proxy=$proxyURL", 'ls-remote', 'https://github.com/git/git', 'HEAD')
        Assert ($through.Code -ne 0 -and $through.Text.Contains('403')) "git gets through the proxy: $($through.Text)"

        Set-SystemProxy @{}
        $r = Invoke-Aghub 'doctor --network --json'
        $routes = ($r.Out | ConvertFrom-Json).routes
        Assert ($routes.Count -eq 4 -and -not ($routes | Where-Object ok)) "aghub gets out by itself: $($r.Out)"
        Use-Api {
            param($send)
            $r = & $send 'POST /skills/git/scan' @{ url = 'https://github.com/mattpocock/skills' }
            Assert ($r.StatusCode -eq 400) "aghub-api gets out by itself: $($r.Content)"
        }

        Set-SystemProxy @{ ProxyEnable = 1; ProxyServer = $proxy }
        $download = "$work\by-powershell.zip"
        $command = "`$ProgressPreference = 'SilentlyContinue'; [Net.ServicePointManager]::SecurityProtocol = 'Tls12'; " +
            "Invoke-WebRequest -UseBasicParsing https://codeload.github.com/mattpocock/skills/zip/HEAD -OutFile '$download'"
        $r = Invoke-Program "$system\WindowsPowerShell\v1.0\powershell.exe" @('-NoProfile', '-Command', $command)
        Assert ($r.Code -eq 0 -and (Get-Item $download).Length -gt 1000) "Windows PowerShell cannot download: $($r.Text)"
        Assert ((Get-ProxyLog) -contains 'CONNECT codeload.github.com') 'Windows PowerShell went past the proxy'
    }

    # The reference: the same programs where the proxy lets git through.
    $want = @{}
    Test-Scenario 'Reference: git allowed' {
        Set-Policy @{ Block = @('api.github.com'); Git = 'allow' }
        foreach ($surface in 'Cli', 'Api') { $want[$surface] = @(& "Test-$surface") }
        Assert ([bool](Get-ProxyLog | Where-Object { $_ -match 'POST .*git-upload-pack' })) 'git was not used'
        foreach ($surface in 'Cli', 'Api') {
            Assert ($want[$surface].Count -eq 2 -and $want[$surface][0] -match 'data\.bin' -and $want[$surface][1] -match 'added\.txt') "unexpected reference: $($want[$surface])"
        }
        Write-Host $want.Cli[1]
    }

    Test-Scenario 'Git refused at once, API works' {
        Set-Policy @{ Git = 'refuse' }
        Test-Lifecycle
        $r = Invoke-Aghub 'doctor --network'
        Assert-Text $r.Out "Proxy: $proxyURL (system settings)", 'git-https', 'the git protocol is not allowed',
            'aghub will use the GitHub API, and the ZIP download where it would have used git', "signed again by 'CN=Example Company Root CA'"
    }

    Test-Scenario 'Git refused at once, api.github.com blocked' {
        Set-Policy @{ Block = @('api.github.com'); Git = 'refuse' }
        Test-Lifecycle
        Assert-Text (Invoke-Aghub 'doctor --network').Out 'aghub will use the ZIP download automatically'
    }

    Test-Scenario 'The same with a token' {
        Set-Policy @{ Block = @('api.github.com'); Git = 'refuse' }
        $got = @(Test-Cli @{ GITHUB_TOKEN = 'ghp_example' })
        Assert-Same $got[1] $want.Cli[1] 'update'
    }

    Test-Scenario 'Git hangs, its packets are dropped' {
        Set-Policy @{ Block = @('api.github.com'); Git = 'drop' }
        Test-Lifecycle
    }

    Test-Scenario 'No git installed' {
        Set-Policy @{ Block = @('api.github.com'); Git = 'refuse' }
        Test-Lifecycle @{ PATH = $system }
        Assert-Text (Invoke-Aghub 'doctor --network' @{ PATH = $system }).Out 'git is not installed'
    }

    Test-Scenario 'A 407 now and then' {
        Set-Policy @{ Block = @('api.github.com'); Git = 'refuse'; Flaky = $true }
        Test-Lifecycle
        Assert ([bool](Get-ProxyLog | Where-Object { $_ -like '407 *' })) 'the proxy never answered 407'
    }

    Test-Scenario 'A proxy that wants a password' {
        Set-Policy @{ Git = 'refuse'; Auth = 'Basic' }
        Reset-Machine
        $r = Invoke-Aghub 'source sync o/r -g --install-missing --yes --json' -code 1
        Assert-Text $r.Text 'ZIP download: Proxy Authentication Required: the proxy asks for a password'
        Assert-Text (Invoke-Aghub 'doctor --network').Out 'set HTTPS_PROXY=http://<user>:<password>@<host>:<port>'
        Assert (-not (Get-Installed)) "something was written: $(Get-Installed)"
        Test-Lifecycle @{ HTTPS_PROXY = "http://bob:s3cret@$proxy" }
        $r = Invoke-Aghub 'doctor --network --json' @{ HTTPS_PROXY = "http://bob:s3cret@$proxy" }
        Assert (-not $r.Text.Contains('s3cret')) $r.Text
    }

    foreach ($scheme in 'NTLM', 'Negotiate') {
        Test-Scenario "A proxy that wants the logged-in user ($scheme)" {
            Set-Policy @{ Block = @('api.github.com'); Git = 'refuse'; Auth = $scheme }
            Test-Lifecycle
            Assert ([bool](Get-ProxyLog | Where-Object { $_ -like "user *\$env:USERNAME" })) 'nobody signed in to the proxy'
            Assert-Text (Invoke-Aghub 'doctor --network').Out "The proxy asks for a sign-in ($scheme): aghub signs in as the logged-in Windows user"
            # A web server behind it asks for the same and must not get it.
            $r = Invoke-Aghub 'source sync https://github.com/o/sign-in -g --install-missing --yes' -code 1
            $asked = @(Get-ProxyLog | Where-Object { $_ -like '*/o/sign-in/*' })
            Assert ($asked.Count -gt 0) "the web server was not asked: $($r.Text)"
            Assert (-not ($asked | Where-Object { $_ -notlike '*auth=' })) "a web server was offered a sign-in: $asked"
        }
    }

    Test-Scenario 'Only an automatic configuration script (PAC)' {
        Set-SystemProxy @{ AutoConfigURL = "$proxyURL/proxy.pac" }
        Set-Policy @{ Block = @('api.github.com'); Git = 'refuse' }
        Test-Lifecycle
        Assert ((Get-ProxyLog -All) -contains 'PAC') 'the script was never read'
        Assert-Text (Invoke-Aghub 'doctor --network').Out "Proxy: $proxyURL (system settings); PAC script configured: $proxyURL/proxy.pac", '(PAC), which aghub follows'
        Set-Policy @{ Block = @('api.github.com'); Git = 'refuse'; Auth = 'Negotiate' }
        $got = @(Test-Cli)
        Assert-Same $got[1] $want.Cli[1] 'update with a sign-in'
    }

    Test-Scenario 'A PAC script that cannot be read' {
        Set-SystemProxy @{ AutoConfigURL = 'http://127.0.0.1:1/none.pac'; ProxyEnable = 1; ProxyServer = $proxy }
        Set-Policy @{ Block = @('api.github.com'); Git = 'refuse' }
        $got = @(Test-Cli)
        Assert-Same $got[1] $want.Cli[1] 'update'
        Assert-Text (Invoke-Aghub 'doctor --network').Out '(PAC), which could not be used'
    }

    Test-Scenario 'A list of hosts reached directly' {
        Set-SystemProxy @{ ProxyEnable = 1; ProxyServer = $proxy; ProxyOverride = '*.corp.example;10.*;<local>' }
        Set-Policy @{ Block = @('api.github.com'); Git = 'refuse' }
        Test-Lifecycle
        # The firewall stops what goes past the proxy, which shows that the list counts.
        Set-SystemProxy @{ ProxyEnable = 1; ProxyServer = $proxy; ProxyOverride = 'codeload.*;<local>' }
        Set-Policy @{ Block = @('api.github.com'); Git = 'refuse' }
        Reset-Machine
        [void](Invoke-Aghub 'source sync o/r -g --install-missing --yes' -code 1)
        Assert ((Get-ProxyLog) -contains 'CONNECT github.com' -and (Get-ProxyLog) -notcontains 'CONNECT codeload.github.com') 'the list was not followed'
    }

    Test-Scenario 'A slow proxy' {
        Set-Policy @{ Block = @('api.github.com'); Git = 'refuse'; Slow = 1500 }
        Test-Lifecycle
    }

    Test-Scenario 'ZIP downloads blocked as well' {
        Set-Policy @{ Block = @('api.github.com', 'codeload.github.com'); Git = 'refuse' }
        Reset-Machine
        Set-Upstream $first
        $r = Invoke-Aghub 'source sync o/r -g --install-missing --yes' -code 1
        Assert-Text $r.Text 'Download https://github.com/o/r/archive/main.zip in a browser', 'source sync https://github.com/o/r --archive <file.zip> --ref main --install-missing --yes'
        Assert (-not (Get-Installed)) "something was written: $(Get-Installed)"
        # As the browser of another machine saves it.
        Invoke-Git '--git-dir', "$work\fake\o\r.git", 'archive', '--format=zip', '--prefix=r-main/', '-o', "$work\r-main.zip", $first | Out-Null
        [void](Invoke-Aghub "source sync o/r -g --install-missing --yes --archive $work\r-main.zip")
        Assert-Same (Get-Installed) $want.Cli[0] 'the imported ZIP'
    }

    Test-Scenario 'The real github.com' {
        $sync = 'source sync mattpocock/skills -g --skill grilling --install-missing --yes'
        Set-Policy @{ Real = $true; Block = @('api.github.com'); Git = 'allow' }
        Reset-Machine
        [void](Invoke-Aghub $sync)
        $byGit = Get-Installed
        Set-Policy @{ Real = $true; Block = @('api.github.com'); Git = 'refuse'; Auth = 'Negotiate' }
        Reset-Machine
        [void](Invoke-Aghub $sync)
        Assert ($byGit -match 'grilling') "nothing installed: $byGit"
        Assert-Same (Get-Installed) $byGit 'install'
        Assert-Text (Invoke-Aghub 'check skills --online --json -g').Out '"status": "upToDate"'
        Assert-Text (Invoke-Aghub 'source diff mattpocock/skills -g').Out 'grilling'
        $doctor = (Invoke-Aghub 'doctor --network --json').Out | ConvertFrom-Json
        Assert (($doctor.routes | ForEach-Object ok) -join ' ' -eq 'False False True True') ($doctor | ConvertTo-Json -Depth 5)
    }

    # Add the scenarios of plugins here: Set-Policy, Reset-Machine, Invoke-Aghub 'plugin ...'.
} finally {
    netsh advfirewall firewall delete rule name=$rule | Out-Null
    foreach ($p in $firewall) { Set-NetFirewallProfile -Name $p.Name -Enabled $p.Enabled }
    $restore = @{}
    foreach ($name in $settingNames) { if ($null -ne $before.$name) { $restore[$name] = $before.$name } }
    Set-SystemProxy $restore
    if ($certificate) { Remove-Item "Cert:\LocalMachine\Root\$($certificate.Thumbprint)" }
    if ($proxyProcess) { Stop-Process $proxyProcess -ErrorAction SilentlyContinue }
    Reset-Machine
    $summary = @('### aghub on a company Windows network', '', '| scenario | result | took | slowest command | peak memory |', '| --- | --- | --- | --- | --- |') + $script:results
    $summary | Write-Host
    if ($env:GITHUB_STEP_SUMMARY) { $summary | Add-Content -Encoding utf8 $env:GITHUB_STEP_SUMMARY }
}
if ($script:failed) { exit 1 }
exit 0
