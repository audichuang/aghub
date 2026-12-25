# Temporary: does the working set grow by itself, or because a UI Automation
# client keeps asking for elements?
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'lib.ps1')
$script:ReportFile = 'out/mem.txt'
Set-BestResolution
$stub = Start-Process bin/stubapi.exe -ArgumentList '-addr', '127.0.0.1:8765' -PassThru -NoNewWindow -RedirectStandardOutput out/stub.log -RedirectStandardError out/stub.err
Start-Sleep 2
$app = Start-Process bin/mem.exe -ArgumentList '-api', 'http://127.0.0.1:8765/api/v1' -PassThru -RedirectStandardOutput out/app.log -RedirectStandardError out/app.err
$mine = [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ProcessIdProperty, $app.Id)
function Show([string]$what) {
    $app.Refresh()
    "{0}: ws {1} MB, private {2} MB, {3}" -f $what, [int]($app.WorkingSet64 / 1MB), [int]($app.PrivateMemorySize64 / 1MB),
        (Get-Content out/app.err | Select-String 'heap' | Select-Object -Last 1)
}
Start-Sleep 8
$hwnd = [Win.Api]::Find($app.Id, 'MyGoWindow')
[void][Win.Api]::SetWindowPos($hwnd, [IntPtr](-1), 0, 0, 1400, 960, 0x40)
[void][Win.Api]::SetForegroundWindow($hwnd)
Start-Sleep 2
$names = 'Skills', 'Coverage', 'MCP Servers', 'Sub-agents', 'Settings'
function Get-Button([string]$name) {
    $window = [Windows.Automation.AutomationElement]::RootElement.FindFirst('Children', $mine)
    $window.FindAll('Descendants', [Windows.Automation.Condition]::TrueCondition) |
        Where-Object { $_.Current.Name -ceq $name -and $_.Current.ControlType -eq [Windows.Automation.ControlType]::Button } | Select-Object -First 1
}
$at = @{}
foreach ($name in $names) {
    $r = (Get-Button $name).Current.BoundingRectangle
    $at[$name] = @([int]($r.X + $r.Width / 2), [int]($r.Y + $r.Height / 2))
}
[GC]::Collect(); [GC]::WaitForPendingFinalizers()
Show 'start'
foreach ($i in 1..600) {
    $xy = $at[$names[$i % 5]]
    Click $xy[0] $xy[1]
    Start-Sleep -Milliseconds 300
    if ($i % 50 -eq 0) { Show "clicked $i" }
}
foreach ($i in 1..300) {
    $b = Get-Button $names[$i % 5]
    $r = $b.Current.BoundingRectangle
    Click ([int]($r.X + $r.Width / 2)) ([int]($r.Y + $r.Height / 2))
    Start-Sleep -Milliseconds 100
    if ($i % 50 -eq 0) { Show "asked $i" }
}
[GC]::Collect(); [GC]::WaitForPendingFinalizers(); [GC]::Collect()
Start-Sleep 5
Show 'client released'
foreach ($i in 1..300) {
    $xy = $at[$names[$i % 5]]
    Click $xy[0] $xy[1]
    Start-Sleep -Milliseconds 300
    if ($i % 100 -eq 0) { Show "after release, clicked $i" }
}
Stop-Process $app, $stub -Force
