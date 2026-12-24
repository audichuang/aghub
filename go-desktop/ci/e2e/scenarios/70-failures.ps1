# Failures as a user meets them: the window says so, keeps answering, and
# nothing is lost.

function Add-Server([string]$name) {
    Open-NewMcp
    Fill 'Name' $name -Last
    Fill 'Command' 'node'
    Set-McpAgents 'Claude Code'
    Press 'Create' -Type Button -Last
}
# Something new on screen that reads as a failure, the form's error or a toast.
function Expect-Complaint($textBefore) {
    $said = Wait-For {
        $new = (Get-ScreenText) -split "`n" | Where-Object { $_ -and $textBefore -cnotcontains $_ }
        $hit = $new | Where-Object { $_ -match 'denied|being used|read.only|failed|error|could not|couldn|refused|unreachable|失敗|錯誤|無法|拒絕|被' }
        if ($hit) { $hit -join ' / ' }
    } 'the window to say what went wrong' 30
    Say "     the window says: $said"
}
function Get-Lines { (Get-ScreenText) -split "`n" }

Scenario 'failure-config-locked' {
    New-McpFiles
    Boot
    $hash = (Get-FileHash (P '.claude.json')).Hash
    Step 'another program holds the file' {
        Press 'MCP Servers' -Type Button
        Expect 'seed-stdio'
        $lock = [IO.File]::Open((P '.claude.json'), 'Open', 'ReadWrite', 'None')
        try {
            $seen = Get-Lines
            Add-Server 'while-locked'
            Expect-Complaint $seen
        }
        finally { $lock.Dispose() }
        if ((Get-FileHash (P '.claude.json')).Hash -ne $hash) { throw '.claude.json changed' }
    }
    Step 'released, the same form saves' {
        Press 'Create' -Type Button -Last
        Expect-File '.claude.json' 'while-locked'
        Expect-File '.claude.json' 'seed-stdio'
        Expect-Kept
    }
}

Scenario 'failure-read-only' {
    New-McpFiles
    Boot
    $hash = (Get-FileHash (P '.claude.json')).Hash
    Step 'a read-only file' {
        Press 'MCP Servers' -Type Button
        Expect 'seed-stdio'
        Set-ItemProperty (P '.claude.json') IsReadOnly $true
        $seen = Get-Lines
        Add-Server 'into-read-only'
        Start-Sleep -Seconds 3
        if ((Get-FileHash (P '.claude.json')).Hash -eq $hash) { Expect-Complaint $seen }
        else {
            # Replacing the file is a choice the backend may make; losing content is not.
            $script:Defects.Add('A read-only .claude.json is replaced by a save without any warning.')
            Expect-File '.claude.json' 'seed-stdio'
            Expect-Kept
        }
        if (Test-Path (P '.claude.json')) { Set-ItemProperty (P '.claude.json') IsReadOnly $false }
    }
}

Scenario 'failure-backend-killed' {
    New-McpFiles
    Boot
    $hash = (Get-FileHash (P '.claude.json')).Hash
    Step 'killed with a write in flight' {
        Press 'MCP Servers' -Type Button
        Expect 'seed-stdio'
        Open-NewMcp
        Fill 'Name' 'during-crash' -Last
        Fill 'Command' 'node'
        Set-McpAgents 'Claude Code'
        Suspend-Backend # the request is accepted by the socket and never read
        $seen = Get-Lines
        Press 'Create' -Type Button -Last
        Stop-Backend
        Expect-Complaint $seen
        if ((Get-FileHash (P '.claude.json')).Hash -ne $hash) { throw '.claude.json changed' }
    }
    Step 'started again, the window recovers' {
        Start-Backend $script:Port
        Press 'Create' -Type Button -Last
        Expect-File '.claude.json' 'during-crash' 30
        Expect 'seed-stdio'
        Expect-Kept
    }
}

Scenario 'failure-backend-slow' {
    New-McpFiles
    Boot
    Step 'the backend does not answer' {
        Press 'MCP Servers' -Type Button
        Expect 'seed-stdio'
        Suspend-Backend
        try {
            Press 'Refresh servers'
            Press 'Skills' -Type Button
            foreach ($i in 1..4) { Expect-Responsive; Start-Sleep -Seconds 3 }
            Press 'MCP Servers' -Type Button
            Expect 'seed-stdio' # what was read stays on screen
        }
        finally { Resume-Backend }
    }
    Step 'and then answers' {
        Add-Server 'after-the-wait'
        Expect-File '.claude.json' 'after-the-wait' 40
        Expect-Kept
    }
}

Scenario 'failure-two-starts' {
    New-Granted 'alpha-notes'
    Start-Backend
    Step 'two starts at once' {
        $exe = Join-Path $script:Bin 'aghub.exe'
        $url = "http://127.0.0.1:$($script:Port)/api/v1"
        $both = 1..2 | ForEach-Object { $p = Start-Process $exe -ArgumentList '-api', $url -PassThru; $null = $p.Handle; $p }
        $null = Wait-For { @($both | Where-Object HasExited).Count -ge 1 } 'one of them to hand over' 30
        Start-Sleep -Seconds 3
        $alive = @($both | Where-Object { -not $_.HasExited })
        if ($alive.Count -ne 1) { throw "$($alive.Count) instances run" }
        $gone = $both | Where-Object HasExited
        if ($gone.ExitCode -ne 0) { throw "the second exited with $($gone.ExitCode)" }
        $script:App = $alive[0]
        $script:Hwnd = Wait-For { $h = [Win.Api]::Find($script:App.Id, 'MyGoWindow'); if ($h -ne [IntPtr]::Zero) { $h } } 'the window'
        [void][Win.Api]::SetWindowPos($script:Hwnd, [IntPtr](-1), 0, 0, 1400, 960, 0x40)
        [void][Win.Api]::SetForegroundWindow($script:Hwnd)
        Press 'Skills' -Type Button
        Expect 'alpha-notes'
    }
}

Scenario 'failure-concurrent-cli' {
    New-McpFiles
    Boot
    Step 'the CLI writes the same file while the window saves' {
        Open-NewMcp
        Fill 'Name' 'from-window' -Last
        Fill 'Command' 'node'
        Set-McpAgents 'Claude Code'
        $log = Join-Path $script:Out 'concurrent.cli.log'
        $writer = Start-ThreadJob -ArgumentList $env:AGHUB_E2E_CLI, $log {
            param($cli, $log)
            foreach ($i in 1..40) { & $cli -g -a claude add mcps -n "from-cli-$i" -c 'node x.js' *>> $log }
        }
        Start-Sleep -Milliseconds 500
        Press 'Create' -Type Button -Last
        $null = Wait-Job $writer -Timeout 120
        Remove-Job $writer -Force
        Start-Sleep -Seconds 2
        Expect-Kept
        $servers = (Read-Json '.claude.json').mcpServers
        $missing = @(@('seed-stdio', 'from-window') + @(1..40 | ForEach-Object { "from-cli-$_" }) | Where-Object { -not $servers.ContainsKey($_) })
        if ($missing) { throw "lost by the concurrent writes: $($missing -join ', ')" }
    }
}
