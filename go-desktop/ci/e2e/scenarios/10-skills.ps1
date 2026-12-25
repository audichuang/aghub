# Skills: what is installed. Each scenario starts on an empty home.

function Open-Skills { Press 'Skills' -Type Button; Expect 'Search skills...' }
function Open-Skill([string]$name) { Open-Skills; Press $name; Expect "Seeded $name skill." }

Scenario 'skills-browse' {
    New-Granted 'alpha-notes'
    New-Granted 'beta-review'
    Write-Text 'bin/code.cmd' "@echo code %*>>`"%~dp0calls.log`"`r`n"
    Boot
    $before = Get-Snapshot
    Step 'list' { Open-Skills; Expect 'alpha-notes'; Expect 'beta-review'; Expect-Cli claude skills 'alpha-notes' }
    Step 'search' {
        Fill 'Search skills...' 'beta'
        # The detail panel keeps the skill, and says it is not in the results.
        Expect 'This skill isn''t in your current search results.'
        $null = Wait-For { @(Find-Now 'alpha-notes' 'Button').Count -eq 0 } 'alpha-notes to leave the list'
        Expect 'beta-review'
        Snap 'filtered'
        Fill 'Search skills...' ''
        Expect 'alpha-notes'
    }
    Step 'select' {
        Press 'alpha-notes'
        Expect 'Seeded alpha-notes skill.'
        Expect-Match '\.claude[\\/]skills'
    }
    Step 'star' {
        Press 'Favorite' -Type Button
        $null = Wait-For { (Read-Prefs).starredSkills -ccontains 'alpha-notes' } 'the star in store.json'
    }
    # VS Code puts code.cmd on PATH, which the backend cannot start.
    Step 'open file with code.cmd' {
        Press 'Edit in editor' -Type Button
        Expect-Match 'Failed to open editor' 30
        if (Test-Path (P 'bin/calls.log')) { throw "code.cmd ran: $(Read-Text 'bin/calls.log')" }
        Add-KnownFailure '"Edit in editor" opens the file when the editor is code.cmd (how VS Code installs)' 'aghub-api starts "code", which finds code.exe only (crates/api/src/routes/integrations.rs, open_with_editor). The window says it failed.'
    }
    Step 'open file with an editor' {
        Copy-Item (Join-Path $script:Bin 'fakecode.exe') (P 'bin/code.exe')
        Press 'Edit in editor' -Type Button
        $null = Wait-For { (Read-Text 'bin/calls.log') -match 'code\.exe .*alpha-notes' } 'the editor to be given the file' 30
        Expect-Gone 'Failed to open editor*'
    }
    Step 'open folder' {
        Press 'Open folder' -Type Button
        $isFolder = [Windows.Automation.PropertyCondition]::new(
            [Windows.Automation.AutomationElement]::ClassNameProperty, 'CabinetWClass')
        $folders = { @([Windows.Automation.AutomationElement]::RootElement.FindAll([Windows.Automation.TreeScope]::Children, $isFolder)) }
        $everything = [Windows.Automation.Condition]::TrueCondition
        # The running Explorer belongs to the real profile and reads a folder
        # under this scenario's swapped home as its own, so what it can show is
        # "...\.claude\skills\alpha-notes is unavailable": still the folder asked for.
        $window = Wait-For {
            foreach ($one in & $folders) {
                if ($one.Current.Name -like '*alpha-notes*') { return $one }
                $said = $one.FindAll([Windows.Automation.TreeScope]::Descendants, $everything) | ForEach-Object { $_.Current.Name }
                if ($said -like '*\.claude\skills\alpha-notes is unavailable*') { return $one }
            }
        } 'Explorer to be asked for the skill folder' 60 # slow on the arm runner
        Shot 'open-folder' (ScreenRect)
        $ok = $window.FindFirst([Windows.Automation.TreeScope]::Descendants,
            [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty, 'OK'))
        if ($ok) { $ok.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke() }
        foreach ($one in & $folders) {
            [void][Win.Api]::PostMessage([IntPtr]$one.Current.NativeWindowHandle, 0x10, [IntPtr]::Zero, [IntPtr]::Zero)
        }
        [void][Win.Api]::SetForegroundWindow($script:Hwnd)
    }
    Expect-Unchanged $before
}

Scenario 'skill-create' -Wired {
    New-Granted 'alpha-notes'
    Boot
    $before = Get-Snapshot
    Step 'open the form' { Open-Skills; Press 'Add skill'; Press 'Create Custom Skill'; Expect 'Skill Name' }
    Step 'create' {
        Fill 'Skill Name' 'made-by-hand'
        Fill 'Description' 'Made in the window.'
        Fill 'Content' 'Say hello to everyone.'
        Set-Check 'Claude Code' $true
        Press 'Create' -Type Button -Last
        Expect-File '.aghub/made-by-hand/SKILL.md' 'Say hello to everyone\.'
        Expect-Link '.claude/skills/made-by-hand' '.aghub/made-by-hand'
        Expect 'made-by-hand'
        Expect-Cli claude skills 'made-by-hand'
    }
    Expect-Unchanged $before '.aghub/made-by-hand*', '.claude/skills/made-by-hand', '.agents*', '.aghub/.*'
}

Scenario 'skill-import-folder' -Wired {
    New-Granted 'alpha-notes'
    $source = Join-Path $script:Root 'import 匯入/gamma-tool'
    $null = [IO.Directory]::CreateDirectory($source)
    [IO.File]::WriteAllText("$source\SKILL.md", "---`nname: gamma-tool`ndescription: Imported.`n---`n`n# gamma`n")
    Boot
    Step 'open the panel' { Open-Skills; Press 'Add skill'; Press 'Import from File'; Expect 'File' }
    Step 'choose the file in the native dialog' {
        Press 'File' -Type Button
        $dialog = Wait-For { $h = [Win.Api]::FindShown($script:App.Id, '#32770'); if ($h -ne [IntPtr]::Zero) { $h } } 'the file dialog'
        if ([Win.Api]::GetWindow($dialog, 4) -ne $script:Hwnd) { throw 'the file dialog is not owned by the app window, so it can hide behind it' }
        [void][Win.Api]::SetForegroundWindow($dialog)
        Start-Sleep -Seconds 1
        Shot "$($script:Current)-dialog" (ScreenRect)
        $gone = { [Win.Api]::FindShown($script:App.Id, '#32770') -eq [IntPtr]::Zero }
        # A dialog still filling in can drop the typing (seen on arm64).
        foreach ($try in 1..3) {
            Send '%n' # the file name field
            Send '^a'
            Type-Text "$($source.Replace('/', '\'))\SKILL.md"
            Send '{ENTER}'
            if ($try -lt 3 -and -not (try { Wait-For $gone 'the dialog' 10 } catch { $false })) { Say '     the dialog is still open, typing again'; continue }
            break
        }
        $null = Wait-For $gone 'the dialog to close'
        Expect-Match 'gamma-tool'
    }
    Step 'import' {
        Set-Check 'Claude Code' $true
        Press 'Import' -Type Button -Last
        Expect-File '.aghub/gamma-tool/SKILL.md' '# gamma'
        Expect-Link '.claude/skills/gamma-tool' '.aghub/gamma-tool'
        Expect 'gamma-tool'
        Expect-Cli claude skills 'gamma-tool'
    }
}

Scenario 'skill-delete' {
    New-Granted 'alpha-notes' '.claude/skills', '.codex/skills'
    New-Granted 'beta-review' '.claude/skills', '.agents/skills'
    New-Granted 'keep-me'
    Boot
    $before = Get-Snapshot
    Step 'preview for one agent, cancelled' {
        Open-Skill 'alpha-notes'
        Press 'Delete' -Type Button -Near (Find '*.codex/skills*')
        Expect 'Cancel'
        Snap 'preview'
        Press 'Cancel' -Type Button -Last
        Expect-Unchanged $before
    }
    Step 'delete for one agent' {
        Press 'Delete' -Type Button -Near (Find '*.codex/skills*')
        Press 'Delete' -Type Button -Last
        Expect-Missing '.codex/skills/alpha-notes'
        Expect-Link '.claude/skills/alpha-notes' '.aghub/alpha-notes'
        Expect-File '.aghub/alpha-notes/SKILL.md'
        Expect-Cli codex skills 'alpha-notes' $false
        Expect-Cli claude skills 'alpha-notes'
    }
    Step 'preview for all, cancelled' {
        $now = Get-Snapshot
        Press 'Delete Skill' -Type Button
        Expect 'Delete All'
        Expect-Match '\.claude[\\/]skills'
        Snap 'preview'
        Press 'Cancel' -Type Button -Last
        Expect-Unchanged $now
    }
    Step 'delete all' {
        Press 'Delete Skill' -Type Button
        Press 'Delete All' -Type Button
        Expect-Missing '.claude/skills/alpha-notes'
        Expect-Missing '.aghub/alpha-notes/SKILL.md'
        Expect-Gone 'alpha-notes'
        Expect-Cli claude skills 'alpha-notes' $false
    }
    Step 'the shared slot stays' {
        Press 'beta-review'
        Expect 'Seeded beta-review skill.'
        Press 'Delete' -Type Button -Near (Find '*.claude/skills*')
        Press 'Delete' -Type Button -Last
        Expect-Missing '.claude/skills/beta-review'
        Expect-Link '.agents/skills/beta-review' '.aghub/beta-review'
        Expect-File '.aghub/beta-review/SKILL.md'
    }
    Expect-Unchanged $before '*alpha-notes*', '*beta-review*', '.aghub/.*', '.claude*', '.codex*', '.agents*'
    Expect-Link '.claude/skills/keep-me' '.aghub/keep-me'
}

Scenario 'skill-grant-revoke' {
    New-Granted 'alpha-notes'
    New-Skill '.aghub/held-back' 'held-back' # in the store, granted to nobody
    Boot
    Step 'grant to Codex' {
        Open-Skill 'alpha-notes'
        Press 'Manage Agents' -Type Button
        Set-Check 'OpenAI Codex' $true
        Press 'Apply changes' -Type Button
        Expect-Link '.codex/skills/alpha-notes' '.aghub/alpha-notes'
        Expect-Cli codex skills 'alpha-notes'
    }
    Step 'revoke one agent' {
        Press 'Manage Agents' -Type Button
        Set-Check 'OpenAI Codex' $false
        Press 'Apply changes' -Type Button
        Press 'Apply changes' -Type Button -Last # confirm the removal
        Expect-Missing '.codex/skills/alpha-notes'
        Expect-Link '.claude/skills/alpha-notes' '.aghub/alpha-notes'
        Expect-File '.aghub/alpha-notes/SKILL.md'
        Expect-Cli codex skills 'alpha-notes' $false
    }
    # Unticking every agent uninstalls the skill (core's reconcile drops the
    # stored copy when nobody is left), as in the React app.
    Step 'revoking the last agent uninstalls' {
        Press 'Manage Agents' -Type Button
        foreach ($agent in 'Claude Code', 'OpenAI Codex', 'OpenCode', 'Gemini CLI', 'Cursor') { Set-Check $agent $false }
        Press 'Apply changes' -Type Button
        Press 'Apply changes' -Type Button -Last
        Expect-Missing '.claude/skills/alpha-notes'
        Expect-Missing '.aghub/alpha-notes/SKILL.md'
        Expect-Cli claude skills 'alpha-notes' $false
        Expect-File '.aghub/held-back/SKILL.md'
    }
    Step 'a skill no agent reads is granted' {
        Expect-Match (Pattern '{{count}} skill(s) granted to no agent')
        Press 'Review' -Type Button
        Set-Check 'held-back Claude Code' $true
        Press 'Grant' -Type Button
        Expect-Link '.claude/skills/held-back' '.aghub/held-back'
        Expect-Cli claude skills 'held-back'
    }
}

Scenario 'skill-bulk' {
    'alpha-notes', 'beta-review', 'gamma-keep' | ForEach-Object { New-Granted $_ }
    Boot
    $before = Get-Snapshot
    Step 'select two' {
        Open-Skill 'alpha-notes'
        Press 'Multi-select mode'
        Press 'beta-review'
        Expect '2/3'
    }
    Step 'delete preview, cancelled' {
        Press 'Delete Selected' -Type Button
        Expect 'Bulk Delete'
        Snap 'preview'
        Press 'Cancel' -Type Button -Last
        Expect-Unchanged $before
    }
    Step 'delete the selected' {
        Press 'Delete Selected' -Type Button
        Press 'Delete Selected' -Type Button -Last
        Expect-Missing '.aghub/alpha-notes/SKILL.md'
        Expect-Missing '.aghub/beta-review/SKILL.md'
        Expect-Missing '.claude/skills/beta-review'
        Expect-Link '.claude/skills/gamma-keep' '.aghub/gamma-keep'
        Expect-Cli claude skills 'gamma-keep'
        Expect-Cli claude skills 'alpha-notes' $false
    }
}

Scenario 'skill-migrate' {
    # The layout from before the store: the only copy sits in the shared slot,
    # and one skill has a second real copy in an agent's own folder.
    New-Skill '.agents/skills/legacy-one' 'legacy-one' 'Old layout.'
    New-Skill '.agents/skills/forked-one' 'forked-one' 'Old layout.'
    New-Skill '.claude/skills/forked-one' 'forked-one' 'Old layout.'
    $entry = @{ source = 'acme/skills'; sourceType = 'github'; sourceUrl = 'https://github.com/acme/skills.git'
        skillFolderHash = 'abc'; installedAt = '2026-01-01T00:00:00.000Z'; updatedAt = '2026-01-01T00:00:00.000Z'
    }
    $skills = @{}
    foreach ($name in 'legacy-one', 'forked-one') { $skills[$name] = $entry + @{ skillPath = "skills/$name/SKILL.md" } }
    Write-Text '.agents/.skill-lock.json' (@{ version = 3; skills = $skills; dismissed = @{} } | ConvertTo-Json -Depth 8)

    Step 'as a user who never chose agents' {
        Boot
        Open-Skills
        Expect 'legacy-one'
        if (-not (Find @(L 'Preview migration') -Seconds 10 -Optional)) {
            $script:Defects.Add('The legacy layout is not offered for migration with the default agent selection (only installed agents on): the repair preview is empty. Backend behaviour (crates/core skills repair), same in aghub-cli repair.')
        }
    }
    Stop-App
    Stop-Backend
    # With every agent on, the backend offers it.
    Write-Text 'AppData/Roaming/aghub/agents.json' (@{ enabled = @('claude', 'codex', 'openclaw', 'opencode', 'gemini', 'cline', 'copilot', 'cursor', 'antigravity', 'kiro', 'windsurf', 'trae', 'zed', 'jetbrains-ai', 'roocode', 'kimi', 'mistral', 'pi', 'augmentcode', 'kilocode', 'amp', 'factory', 'warp', 'hermes', 'grok', 'omp', 'zcode', 'dsh') } | ConvertTo-Json)
    Boot
    $before = Get-Snapshot
    Step 'preview' {
        Open-Skills
        Press 'Preview migration' -Type Button
        Expect 'Migrate skill layout'
        Expect-Match 'legacy-one'
        Expect-Unchanged $before '.aghub*'
    }
    Step 'migrate' {
        $copy = Read-Text '.claude/skills/forked-one/SKILL.md'
        Press 'Migrate {{count}}' -Values @{ count = 2 } -Type Button -Last
        Expect-File '.aghub/legacy-one/SKILL.md' 'Old layout\.'
        Expect-File '.aghub/forked-one/SKILL.md' 'Old layout\.'
        Expect-Link '.agents/skills/forked-one' '.aghub/forked-one'
        Expect-Link '.codex/skills/legacy-one' '.aghub/legacy-one'
        # Migration moves the shared slot only: an agent's own second copy stays
        # a copy (the released CLI does the same).
        if ((Get-Entry '.claude/skills/forked-one').LinkTarget -or (Read-Text '.claude/skills/forked-one/SKILL.md') -cne $copy) {
            throw 'the second copy in .claude changed'
        }
        Expect-Cli codex skills 'legacy-one'
    }
}
