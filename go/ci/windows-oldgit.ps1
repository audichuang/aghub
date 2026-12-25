# Runs TestStrictOldGit with a git from 2016.
$ErrorActionPreference = 'Stop'
$archive = Join-Path $env:RUNNER_TEMP 'PortableGit-2.7.0.exe'
curl.exe -fsSL --retry 3 -o $archive 'https://github.com/git-for-windows/git/releases/download/v2.7.0.windows.1/PortableGit-2.7.0-64-bit.7z.exe'
if ($LASTEXITCODE -ne 0) { throw 'download failed' }
$sha = (Get-FileHash $archive -Algorithm SHA256).Hash
if ($sha -ne 'D7CF3F8CEEF88B824FD7DFA476E2BBFFD1BFF0011B7577BC864E7FBB61FB95F1') { throw "old git: sha256 $sha" }
$old = Join-Path $env:RUNNER_TEMP 'old-git'
7z x -y -bso0 -bsp0 -o"$old" $archive
if ($LASTEXITCODE -ne 0) { throw 'extract failed' }
$env:AGHUB_STRICT_OLD_GIT = "$old\cmd"
Set-Location (Split-Path $PSScriptRoot)
go test -count=1 -tags strict -v -run '^TestStrictOldGit$' ./internal/parity
exit $LASTEXITCODE
