# Temporary: why are the UI Automation rectangles of the native arm64 app empty?
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
"process arch: $([Runtime.InteropServices.RuntimeInformation]::ProcessArchitecture), OS: $([Runtime.InteropServices.RuntimeInformation]::OSArchitecture)"
$stub = Start-Process bin/stubapi.exe -ArgumentList '-addr', '127.0.0.1:8765' -PassThru -NoNewWindow -RedirectStandardOutput out/stub.log -RedirectStandardError out/stub.err
Start-Sleep 2
$app = Start-Process bin/probe.exe -ArgumentList '-api', 'http://127.0.0.1:8765/api/v1' -PassThru -RedirectStandardOutput out/app.log -RedirectStandardError out/app.err
Start-Sleep 20
$mine = [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ProcessIdProperty, $app.Id)
foreach ($window in [Windows.Automation.AutomationElement]::RootElement.FindAll('Children', $mine)) {
    "window '$($window.Current.Name)' $($window.Current.BoundingRectangle)"
    $all = $window.FindAll('Descendants', [Windows.Automation.Condition]::TrueCondition)
    "$($all.Count) descendants"
    $all | Select-Object -First 6 | ForEach-Object {
        $c = $_.Current
        "'$($c.Name)' rect=$($c.BoundingRectangle) raw=$($_.GetCurrentPropertyValue([Windows.Automation.AutomationElement]::BoundingRectangleProperty)) offscreen=$($c.IsOffscreen)"
    }
}
Stop-Process $app, $stub -Force
"--- app stderr"
Get-Content out/app.err | Select-Object -First 40
