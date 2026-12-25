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
function Expect-Complaint($textBefore, [string]$Server) {
    $said = Wait-For {
        $new = (Get-ScreenText) -split "`n" | Where-Object { $_ -and $textBefore -cnotcontains $_ } |
            ForEach-Object { $Server ? $_.Replace($Server, '') : $_ } # a name is not a complaint
        $hit = $new | Where-Object { $_ -match 'denied|being used|read.only|failed|error|could not|couldn|refused|unreachable|失敗|錯誤|無法|拒絕|被' }
        if ($hit) { $hit -join ' / ' }
    } 'the window to say what went wrong' 30
    Say "     the window says: $said"
}
function Get-Lines { (Get-ScreenText) -split "`n" }

Scenario 'failure-config-locked' -StateHome {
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
            Expect-Complaint $seen 'while-locked'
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

Scenario 'failure-read-only' -StateHome {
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
        if ((Get-FileHash (P '.claude.json')).Hash -eq $hash) { Expect-Complaint $seen 'into-read-only' }
        else {
            # Replacing the file is a choice the backend may make; losing content is not.
            $script:Defects.Add('A read-only .claude.json is replaced by a save without any warning.')
            Expect-File '.claude.json' 'seed-stdio'
            Expect-Kept
        }
        if (Test-Path (P '.claude.json')) { Set-ItemProperty (P '.claude.json') IsReadOnly $false }
    }
}

Scenario 'failure-backend-killed' -StateHome {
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
        Expect-Complaint $seen 'during-crash'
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

Scenario 'failure-backend-slow' -StateHome {
    New-McpFiles
    Boot
    Step 'the backend does not answer: the window says so' {
        Press 'MCP Servers' -Type Button
        Expect 'seed-stdio'
        Suspend-Backend
        try {
            Press 'Refresh servers'
            foreach ($i in 1..4) { Expect-Responsive; Start-Sleep -Seconds 1 }
            # The client gives a read 10 s an attempt. The window words it as Go
            # does; the React app says "Request timed out".
            Expect-Match 'deadline exceeded|timed out' 90
            Expect-Responsive
            Expect 'seed-stdio' # what was read stays on screen
            Snap 'timed-out'
            Press 'Skills' -Type Button
            Expect-Responsive
            Press 'MCP Servers' -Type Button
            Expect 'seed-stdio'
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

Scenario 'failure-concurrent-cli' -StateHome {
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
        # What the CLI said it added has to be there: nothing lost in silence.
        $added = @(Select-String -LiteralPath $log -Pattern "added mcp '(from-cli-\d+)'" | ForEach-Object { $_.Matches[0].Groups[1].Value })
        if ($added.Count -lt 20) { throw "the CLI added only $($added.Count) of 40: $(Get-Content -Raw $log)" }
        $servers = (Read-Json '.claude.json').mcpServers
        $missing = @(@('seed-stdio') + $added | Where-Object { -not $servers.ContainsKey($_) })
        if ($missing) { throw "lost by the concurrent writes: $($missing -join ', ')" }
        if (-not $servers.ContainsKey('from-window')) {
            # Allowed only if the window says so and saving again works.
            if ((Get-ScreenText) -notmatch 'os error \d+|IO error') { throw 'the window''s write is gone and the window does not say so' }
            Shot 'concurrent-save-refused' (ScreenRect)
            Add-Defect 'Windows: a save can fail with "Access is denied. (os error 5)" while aghub-cli writes the same file. The window says so, nothing is lost and saving again works.'
            Press 'Create' -Type Button -Last
            $null = Wait-For { (Read-Json '.claude.json').mcpServers.ContainsKey('from-window') } 'the second save'
        }
    }
}

# No XDG_STATE_HOME, as on a user's machine. The backend locks its state folder
# once under the home it was given and once under the canonical home, which on
# Windows is always spelled \\?\..., so it waits for its own lock and gives up
# (crates/skill/src/lock/guard.rs, MutationScope::lock_path). Either the write
# works, or exactly that failure shows and nothing changes; anything else fails.
Scenario 'mcp-global-write-real-home' {
    New-McpFiles
    if (Test-Path Env:XDG_STATE_HOME) { throw 'XDG_STATE_HOME is set: this is not a real home' }
    Boot
    $hash = (Get-FileHash (P '.claude.json')).Hash
    Step 'a global MCP server is added, or the lock defect is reported' {
        Press 'MCP Servers' -Type Button
        Expect 'seed-stdio'
        $seen = Get-Lines
        Add-Server 'on-a-real-home'
        $outcome = Wait-For {
            if ((Read-Text '.claude.json') -match 'on-a-real-home') { 'written' }
            elseif (@((Get-ScreenText) -split "`n" | Where-Object { $seen -cnotcontains $_ -and $_ -match 'deadline exceeded|still in progress|mutation lock' })) { 'refused' }
        } 'the server to be written or refused' 60
        if ($outcome -eq 'written') {
            Say '     the server was written: the lock defect did not show'
            Expect-Kept; Expect-Cli claude mcps 'on-a-real-home'; return
        }
        if ((Get-FileHash (P '.claude.json')).Hash -ne $hash) { throw '.claude.json changed although the save failed' }
        Expect-Complaint $seen 'on-a-real-home'
        $log = Join-Path $script:Out "$($script:Current).backend1.log"
        $null = Wait-For { (Get-Content -Raw $log) -match "skill mutation lock held, 'MCP write' gave up" } 'the backend to log that it gave up on the lock' 30
        $cli = (& $env:AGHUB_E2E_CLI -g -a claude add mcps -n 'from-the-cli' -c 'node x.js' 2>&1) -join ' '
        Say "     the released CLI says: $cli"
        if ($LASTEXITCODE -eq 0 -or $cli -notmatch 'mutation lock') { throw 'the CLI does not fail the same way: this is not the known defect' }
        Add-KnownFailure 'WINDOWS: adding, editing or deleting a global MCP server or sub-agent under a real home' 'it always times out ("context deadline exceeded" in the window, "timed out waiting for the skill mutation lock" from aghub-cli): the process deadlocks against its own lock (crates/skill/src/lock/guard.rs: the global lock path is not canonicalized, the home-as-project one is).'
    }
}
