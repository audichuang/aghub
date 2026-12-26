# Runs the path-heavy part of the parity suite as a standard user with the
# project somewhere else: near and past MAX_PATH, on a UNC share, a subst drive,
# another drive, or behind a junction.
param([Parameter(Mandatory)][ValidateSet('long', 'unc', 'subst', 'drive', 'junction')][string]$Variant)
$ErrorActionPreference = 'Stop'
$tests = '^(TestCases|TestResources|TestSkillCases|TestSkillWrites|TestSkillUpdates|TestWriteScenarios|TestWindowsNames)$'
$base = 'C:\aghub-paths'
New-Item -ItemType Directory -Force "$base\real\s" | Out-Null
icacls $base /grant '*S-1-1-0:(OI)(CI)F' /Q | Out-Null # Everyone
$before = ''
switch ($Variant) {
    'long' {
        reg add 'HKLM\SYSTEM\CurrentControlSet\Control\FileSystem' /v LongPathsEnabled /t REG_DWORD /d 0 /f | Out-Null
        # Sandboxes add 19 characters and the project 5 more, so projects stay
        # startable and the files of their skills pass 260. The lock files stay
        # just short of it: Rust cannot write one that does not
        # (TestLongProjectLock).
        $path = "$base\長路徑 long path"
        while ($path.Length -lt 209) { $path += '\' + 'p' * [Math]::Max(1, [Math]::Min(40, 209 - $path.Length - 1)) }
        New-Item -ItemType Directory -Force $path | Out-Null
        $env:AGHUB_PARITY_BASE = $path
        $env:AGHUB_CI_SKIPS = 'windows-long'
    }
    'unc' {
        New-SmbShare -Name aghub -Path "$base\real" -FullAccess Everyone | Out-Null
        $env:AGHUB_PARITY_BASE = '\\localhost\aghub\s'
        $env:AGHUB_PARITY_BASE_REAL = "$base\real\s"
    }
    'subst' {
        $env:AGHUB_PARITY_BASE = 'X:\s'
        $env:AGHUB_PARITY_BASE_REAL = "$base\real\s"
        # Drive letters belong to a logon session: map it inside the run.
        $before = "subst X: '$base\real'; if (`$LASTEXITCODE) { throw 'subst failed' }; "
    }
    'drive' {
        & "$PSScriptRoot\windows-disk.ps1" -Letter V -MB 4096
        New-Item -ItemType Directory -Force 'V:\s' | Out-Null
        icacls 'V:\s' /grant '*S-1-1-0:(OI)(CI)F' /Q | Out-Null
        $env:AGHUB_PARITY_BASE = 'V:\s'
    }
    'junction' {
        New-Item -ItemType Junction -Path "$base\link" -Target "$base\real\s" | Out-Null
        $env:AGHUB_PARITY_BASE = "$base\link"
        $env:AGHUB_PARITY_BASE_REAL = "$base\real\s"
        $env:AGHUB_PARITY_PROJECT_JUNCTION = '1'
    }
}
& "$PSScriptRoot\windows-user.ps1" -Command "${before}go run ./ci/paritygate -run '$tests'"
exit $LASTEXITCODE
