# Attaches a new NTFS volume of that size under that letter. Disposable runners only.
param([Parameter(Mandatory)][string]$Letter, [Parameter(Mandatory)][int]$MB)
$ErrorActionPreference = 'Stop'
$script = "$env:RUNNER_TEMP\diskpart-$Letter.txt"
"create vdisk file=C:\aghub-$Letter.vhdx maximum=$MB type=expandable`nattach vdisk`ncreate partition primary`nformat fs=ntfs quick`nassign letter=$Letter" |
    Set-Content -Encoding ascii $script
diskpart /s $script | Out-Host
if ($LASTEXITCODE -ne 0) { throw 'no new volume' }
