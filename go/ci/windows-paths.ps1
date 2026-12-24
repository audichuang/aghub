# Runs the path-heavy part of the parity suite with the project somewhere else:
# past MAX_PATH, on a subst drive, a UNC share, behind a junction, or on another
# drive than the profile. Each case is "<variant>:<admin|standard>".
param([Parameter(Mandatory)][string]$Cases)
$ErrorActionPreference = 'Stop'
$tests = '^(TestCases|TestResources|TestSkillCases|TestSkillWrites|TestSkillUpdates|TestWriteScenarios|TestWindowsNames)$'
$base = 'C:\aghub-paths'
New-Item -ItemType Directory -Force $base | Out-Null
icacls $base /grant '*S-1-1-0:(OI)(CI)F' /Q | Out-Null # Everyone

function Get-Long([string]$start, [int]$length) {
    $path = "$start\長路徑 long path"
    while ($path.Length -lt $length) { $path += '\' + 'p' * [Math]::Max(1, [Math]::Min(40, $length - $path.Length - 1)) }
    $path
}

# Windows refuses a working directory past MAX_PATH to most programs; record
# what it does here, and compare the builds where it allows one.
function Test-DeepCwd([string]$value) {
    $deep = Get-Long "$base\cwd$value" 280
    New-Item -ItemType Directory -Force "$deep\.git", "$deep\.claude" | Out-Null
    $go = "$base\go-cwd.exe"
    go build -C (Split-Path $PSScriptRoot) -trimpath -o $go ./cmd/aghub-cli
    $answers = foreach ($exe in $env:AGHUB_ORACLE, $go) {
        $start = [Diagnostics.ProcessStartInfo]::new($exe, '-p get skills --json')
        $start.WorkingDirectory = $deep
        $start.RedirectStandardOutput = $true
        $start.RedirectStandardError = $true
        try {
            $process = [Diagnostics.Process]::Start($start)
            $text = $process.StandardOutput.ReadToEnd() + $process.StandardError.ReadToEnd()
            $process.WaitForExit()
            "exit $($process.ExitCode): $text"
        } catch { "not started: $($_.Exception.InnerException.Message)" }
    }
    $line = "working directory of $($deep.Length) characters, LongPathsEnabled=${value}: oracle $($answers[0].Trim()) | go $($answers[1].Trim())"
    $line
    $line | Add-Content -Encoding utf8 $env:GITHUB_STEP_SUMMARY
    # "not started" quotes each build's own path.
    $first = $answers | ForEach-Object { (($_ -split "`n")[0] -replace "process '[^']*'", 'process').Trim() }
    if ($first[0] -ne $first[1]) { throw 'the builds differ in a long working directory' }
}

$failed = @()
foreach ($case in $Cases -split ',') {
    $variant, $user = $case -split ':'
    foreach ($name in 'AGHUB_PARITY_BASE', 'AGHUB_PARITY_BASE_REAL', 'AGHUB_PARITY_PROJECT_JUNCTION', 'AGHUB_CI_SKIPS') {
        Remove-Item "env:$name" -ErrorAction SilentlyContinue
    }
    $before = ''
    switch ($variant) {
        { $_ -in 'long0', 'long1' } {
            $value = $variant.Substring(4)
            reg add 'HKLM\SYSTEM\CurrentControlSet\Control\FileSystem' /v LongPathsEnabled /t REG_DWORD /d $value /f | Out-Null
            "LongPathsEnabled = $((Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\FileSystem').LongPathsEnabled)"
            # Sandboxes add 19 characters and the project 5 more, so projects
            # stay startable and the files of their skills pass 260. The lock
            # files stay just short of it: Rust cannot write one that does not
            # (TestLongProjectLock).
            $env:AGHUB_PARITY_BASE = Get-Long "$base\$variant-$user" 209
            $env:AGHUB_CI_SKIPS = 'windows-long'
            New-Item -ItemType Directory -Force $env:AGHUB_PARITY_BASE | Out-Null
        }
        'subst' {
            New-Item -ItemType Directory -Force "$base\subst-$user\s" | Out-Null
            $env:AGHUB_PARITY_BASE = 'X:\s'
            $env:AGHUB_PARITY_BASE_REAL = "$base\subst-$user\s"
            # Drive letters belong to a logon session: map it inside the run.
            $before = "subst X: '$base\subst-$user'; if (`$LASTEXITCODE) { throw 'subst failed' }; "
        }
        'unc' {
            New-Item -ItemType Directory -Force "$base\unc-$user\u" | Out-Null
            New-SmbShare -Name "aghub-$user" -Path "$base\unc-$user" -FullAccess Everyone | Out-Null
            $env:AGHUB_PARITY_BASE = "\\localhost\aghub-$user\u"
            $env:AGHUB_PARITY_BASE_REAL = "$base\unc-$user\u"
        }
        'junction' {
            New-Item -ItemType Directory -Force "$base\junction-$user\real" | Out-Null
            New-Item -ItemType Junction -Path "$base\junction-$user\link" -Target "$base\junction-$user\real" | Out-Null
            $env:AGHUB_PARITY_BASE = "$base\junction-$user\link"
            $env:AGHUB_PARITY_BASE_REAL = "$base\junction-$user\real"
            $env:AGHUB_PARITY_PROJECT_JUNCTION = '1'
        }
        'drive' {
            if (-not (Test-Path 'D:\')) {
                "create vdisk file=C:\aghub.vhdx maximum=4096 type=expandable`nattach vdisk`ncreate partition primary`nformat fs=ntfs quick`nassign letter=D" |
                    Set-Content -Encoding ascii "$base\diskpart.txt"
                diskpart /s "$base\diskpart.txt"
                if ($LASTEXITCODE -ne 0) { throw 'no second drive' }
            }
            New-Item -ItemType Directory -Force "D:\aghub-$user\d" | Out-Null
            icacls "D:\aghub-$user" /grant '*S-1-1-0:(OI)(CI)F' /Q | Out-Null
            $env:AGHUB_PARITY_BASE = "D:\aghub-$user\d"
        }
        default { throw "unknown variant $variant" }
    }
    $env:AGHUB_CI_ENV = "paths $variant ($user), project under $env:AGHUB_PARITY_BASE"
    "=== $env:AGHUB_CI_ENV"
    & "$PSScriptRoot\windows-run.ps1" -User $user -Command "${before}go run ./ci/paritygate -run '$tests'"
    if ($LASTEXITCODE -ne 0) { $failed += $case }
    if ($variant -like 'long*' -and $user -eq 'admin') { Test-DeepCwd $variant.Substring(4) }
}
if ($failed) { "failed: $($failed -join ', ')"; exit 1 }
exit 0
