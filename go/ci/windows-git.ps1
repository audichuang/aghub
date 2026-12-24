# The fetching commands under each core.autocrlf value, and with a git from 2016.
$ErrorActionPreference = 'Stop'
$failed = @()
foreach ($user in 'admin', 'standard') {
    foreach ($value in 'true', 'false', 'input') {
        $env:AGHUB_PARITY_AUTOCRLF = $value
        $env:AGHUB_CI_ENV = "git core.autocrlf=$value ($user)"
        "=== $env:AGHUB_CI_ENV"
        & "$PSScriptRoot\windows-run.ps1" -User $user -Command "go run ./ci/paritygate -run '^(TestUpdate.*|TestNoGit)`$'"
        if ($LASTEXITCODE -ne 0) { $failed += $env:AGHUB_CI_ENV }
    }
}
Remove-Item env:AGHUB_PARITY_AUTOCRLF

$archive = Join-Path $env:RUNNER_TEMP 'PortableGit-2.7.0.exe'
curl.exe -fsSL --retry 3 -o $archive 'https://github.com/git-for-windows/git/releases/download/v2.7.0.windows.1/PortableGit-2.7.0-64-bit.7z.exe'
if ($LASTEXITCODE -ne 0) { throw 'download failed' }
$sha = (Get-FileHash $archive -Algorithm SHA256).Hash
if ($sha -ne 'D7CF3F8CEEF88B824FD7DFA476E2BBFFD1BFF0011B7577BC864E7FBB61FB95F1') { throw "old git: sha256 $sha" }
$old = Join-Path $env:RUNNER_TEMP 'old-git'
7z x -y -bso0 -bsp0 -o"$old" $archive
if ($LASTEXITCODE -ne 0) { throw 'extract failed' }
& "$old\cmd\git.exe" --version
$env:AGHUB_PARITY_OLD_GIT = "$old\cmd"
$env:GOFLAGS = '-tags=oldgit'
$env:AGHUB_CI_ENV = 'git 2.7.0 (admin)'
& "$PSScriptRoot\windows-run.ps1" -User admin -Command "go run ./ci/paritygate -run '^TestOldGit`$'"
if ($LASTEXITCODE -ne 0) { $failed += $env:AGHUB_CI_ENV }
if ($failed) { "failed: $($failed -join ', ')"; exit 1 }
exit 0
