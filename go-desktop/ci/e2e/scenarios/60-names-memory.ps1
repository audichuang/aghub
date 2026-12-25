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
    function Get-Memory { $script:App.Refresh(); [int]($script:App.WorkingSet64 / 1MB) }
    # The first 50 switches fill caches; the heap then takes about 50 more to
    # reach its size. From 100 on it must stay level: the mean of the last 100
    # switches against the mean of the 100 before. A leak under about 0.1 MB a
    # switch is not seen.
    Step '300 page switches' {
        $pages = 'Skills', 'Coverage', 'MCP Servers', 'Sub-agents', 'Settings'
        $at = @{}
        foreach ($i in 1..300) {
            Press $pages[$i % $pages.Count] -Type Button
            if ($i % 25 -eq 0) { $at[$i] = Get-Memory; Say "     after $i switches: $($at[$i]) MB" }
        }
        $mean = { param($from) (@(0..3 | ForEach-Object { $at[$from + 25 * $_] }) | Measure-Object -Average).Average }
        $before, $last = (& $mean 125), (& $mean 225)
        $script:Memory.Add("| memory-page-switches: after 50 / mean of 125-200 / mean of 225-300 | $($at[50]) | $([int]$before) / $([int]$last) |")
        # Emulated, the number also counts the translator's cache: not judged.
        if (-not $script:ArmEmulated) {
            if ($last - $before -gt 10) { throw "working set grows: mean $([int]$before) MB over switches 125-200, $([int]$last) MB over 225-300" }
            if ($at[300] - $at[50] -gt 60) { throw "working set grew from $($at[50]) MB after 50 switches to $($at[300]) MB after 300" }
        }
        Assert-Budget (($at.Values | Measure-Object -Maximum).Maximum)
    }
}
