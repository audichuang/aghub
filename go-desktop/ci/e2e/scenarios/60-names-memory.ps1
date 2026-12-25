# Odd names and places, and memory over many page switches.

# Chinese, spaces and an emoji; and 200 characters.
$script:OddName = "技能 樣本 $([char]::ConvertFromUtf32(0x1F680)) x"
$script:LongName = 'l' * 200

Scenario 'names-odd' {
    Set-Home (Join-Path $script:Root '使用者 王 小明')
    $env:XDG_STATE_HOME = "$script:HomeDir\.state" # as -StateHome, for this home
    Set-Prefs
    # The folder the store gives a skill of that name, as `npx skills` would.
    New-Granted $script:OddName -Folder 'x'
    New-Granted $script:LongName
    New-McpFiles
    Boot
    Step 'listed' {
        Press 'Skills' -Type Button
        Expect $script:OddName
        Expect $script:LongName
        Expect-Cli claude skills $script:OddName
        Expect-Cli claude skills $script:LongName
    }
    Step 'granted to a second agent' {
        foreach ($name in $script:OddName, $script:LongName) {
            Press $name
            Press 'Manage Agents' -Type Button
            Set-Check 'OpenAI Codex' $true
            Press 'Apply changes' -Type Button
            $folder = $name -ceq $script:OddName ? 'x' : $name
            Expect-Link ".codex/skills/$folder" ".aghub/$folder"
            Expect-Cli codex skills $name
        }
        Add-Defect 'A skill whose name is not ASCII is stored under the ASCII rest only ("技能 樣本 🚀 x" in "x", an all Chinese name in "unnamed-skill"), so different skills can ask for the same folder. crates/skill/src/sanitize.rs, the same in the React app and the CLI.'
    }
    Step 'deleted' {
        Press $script:OddName
        Press 'Delete Skill' -Type Button
        Press 'Delete All' -Type Button
        Expect-Missing '.aghub/x/SKILL.md'
        Expect-Missing '.codex/skills/x'
        Expect-Link ".claude/skills/$($script:LongName)" ".aghub/$($script:LongName)"
    }
    Step 'an MCP server with such a name, typed' {
        $name = "中文 伺服器 $([char]::ConvertFromUtf32(0x1F680))"
        Open-NewMcp
        Fill 'Name' $name -Last
        Fill 'Command' 'node'
        Set-McpAgents 'Claude Code'
        Press 'Create' -Type Button -Last
        $null = Wait-For { (Read-Json '.claude.json').mcpServers.ContainsKey($name) } 'the server in .claude.json'
        Expect $name
        Expect-Kept
        Expect-Cli claude mcps $name
    }
}

Scenario 'names-long-project-path' {
    $project = Join-Path $script:Root (('p' * 100) + '\' + ('q' * 100) + '\' + ('r' * 80))
    $null = [IO.Directory]::CreateDirectory("$project\.claude\skills\deep-skill")
    [IO.File]::WriteAllText("$project\.claude\skills\deep-skill\SKILL.md", "---`nname: deep-skill`ndescription: Seeded deep-skill skill.`n---`n")
    Say "     project path is $($project.Length) characters"
    Set-Prefs @{ projects = @(@{ id = 'p1'; name = 'deep project'; path = $project }) }
    Boot
    Step 'its skills are listed' {
        Press 'Skills' -Type Button
        Press 'Scope'
        Press 'deep project' -Last
        Expect 'deep-skill' 30
        Press 'deep-skill'
        Expect 'Seeded deep-skill skill.'
    }
    Step 'and one can be deleted' {
        Press 'Delete Skill' -Type Button
        Press 'Delete All' -Type Button
        $null = Wait-For { -not (Test-Path -LiteralPath "$project\.claude\skills\deep-skill\SKILL.md") } 'the project skill to be gone'
    }
}

Scenario 'memory-page-switches' {
    1..40 | ForEach-Object { New-Granted "skill-$_" }
    New-McpFiles
    Boot
    function Get-Memory {
        $script:App.Refresh()
        [pscustomobject]@{ Ws = [int]($script:App.WorkingSet64 / 1MB); Private = [int]($script:App.PrivateMemorySize64 / 1MB) }
    }
    Step '300 page switches' {
        $pages = 'Skills', 'Coverage', 'MCP Servers', 'Sub-agents', 'Settings'
        # Where the entries are, asked once: a UI Automation client that keeps
        # asking makes the app keep what it was asked for.
        $at = @{}
        foreach ($page in $pages) {
            $box = (Find @(L $page) -Type Button).Box
            $at[$page] = @([int]($box.X + $box.Width / 2), [int]($box.Y + $box.Height / 2))
        }
        $seen = @{}
        foreach ($i in 1..300) {
            $xy = $at[$pages[$i % $pages.Count]]
            Click $xy[0] $xy[1]
            Start-Sleep -Milliseconds 400
            if ($i % 25 -eq 0) {
                $seen[$i] = Get-Memory
                Say "     after $i switches: working set $($seen[$i].Ws) MB, private $($seen[$i].Private) MB"
            }
        }
        Snap 'after-clicks'
        foreach ($i in 1..100) {
            Press $pages[$i % $pages.Count] -Type Button
            if ($i % 25 -eq 0) { $now = Get-Memory; Say "     UI Automation asked, $i switches: working set $($now.Ws) MB, private $($now.Private) MB" }
        }
    }
}
