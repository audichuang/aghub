# Sub-agents, Claude Code plugins and the coverage table.

Scenario 'sub-agents' -StateHome {
    Write-Text '.claude/agents/seed-agent.md' "---`nname: seed-agent`ndescription: A seeded sub-agent.`n---`n`nYou help.`n"
    $seed = Read-Text '.claude/agents/seed-agent.md'
    Boot
    Step 'create' {
        Press 'Sub-agents' -Type Button
        Press 'Create sub-agent' -Type Button
        Set-Check 'Claude Code' $true
        Fill 'Name' 'helper-bot' -Last
        Fill 'Description' 'Helps a little.'
        Fill 'Instruction' 'Do the thing.'
        Press 'Create sub-agent' -Type Button -Last
        Expect-File '.claude/agents/helper-bot.md' 'Helps a little\.[\s\S]*Do the thing\.'
        Expect-Cli claude sub-agents 'helper-bot'
    }
    Step 'edit' {
        Press 'helper-bot'
        Press 'Edit sub-agent' -Type Button
        Fill 'Description' 'Helps a lot.'
        Press 'Save' -Type Button -Last
        Expect-File '.claude/agents/helper-bot.md' 'Helps a lot\.[\s\S]*Do the thing\.'
    }
    Step 'copy to OpenCode' {
        Press 'helper-bot'
        Press 'Add to Agent' -Type Button
        Set-Check 'OpenCode' $true
        Press 'Apply changes' -Type Button
        Expect-File '.config/opencode/agents/helper-bot.md' 'Do the thing\.'
        Expect-File '.claude/agents/helper-bot.md' 'Do the thing\.'
        Expect-Cli opencode sub-agents 'helper-bot'
    }
    Step 'delete' {
        Press 'helper-bot'
        Press 'Delete sub-agent' -Type Button
        Press 'Delete sub-agent' -Type Button -Last
        Expect-Missing '.claude/agents/helper-bot.md'
        Expect-Cli claude sub-agents 'helper-bot' $false
        if ((Read-Text '.claude/agents/seed-agent.md') -cne $seed) { throw 'the other sub-agent changed' }
    }
}

Scenario 'plugins' {
    New-FakeClaude
    Boot
    function Expect-Call([string]$call) {
        $null = Wait-For { (Read-Text 'bin/calls.log') -match [regex]::Escape($call) } "claude to be run with '$call'"
    }
    Step 'list' {
        Press 'Claude Code Plugins' -Type Button
        Expect 'demo'
        Expect 'e2e-market'
        Press 'demo'
        Expect 'Uninstall Plugin'
    }
    Step 'disable' { Press 'Disable plugin'; Expect-Call 'plugin disable demo@e2e-market'; Expect 'Enable plugin' }
    Step 'enable' { Press 'Enable plugin'; Expect-Call 'plugin enable demo@e2e-market'; Expect 'Disable plugin' }
    Step 'uninstall' {
        Press 'Uninstall Plugin' -Type Button
        Press 'Uninstall' -Type Button -Last
        Expect-Call 'plugin uninstall demo@e2e-market'
        Expect-Gone 'demo'
    }
}

Scenario 'coverage' {
    New-Granted 'alpha-notes'
    Boot
    function Cell([string]$agent, [string]$state) {
        (K 'coverageCellLabel').Replace('{{resource}}', 'alpha-notes').Replace('{{agent}}', $agent).Replace('{{state}}', (K $state))
    }
    Step 'the table' {
        Press 'Coverage' -Type Button
        Expect (Cell 'Claude Code' 'coverageStateInstalled')
        Expect (Cell 'OpenAI Codex' 'coverageStateAvailable')
    }
    Step 'install from a cell' {
        Press (Cell 'OpenAI Codex' 'coverageStateAvailable')
        Expect-Link '.codex/skills/alpha-notes' '.aghub/alpha-notes'
        Expect (Cell 'OpenAI Codex' 'coverageStateInstalled')
        Expect-Cli codex skills 'alpha-notes'
    }
    Step 'remove from a cell' {
        Press (Cell 'OpenAI Codex' 'coverageStateInstalled')
        Expect-Missing '.codex/skills/alpha-notes'
        Expect-Link '.claude/skills/alpha-notes' '.aghub/alpha-notes'
        Expect-Cli codex skills 'alpha-notes' $false
    }
}
