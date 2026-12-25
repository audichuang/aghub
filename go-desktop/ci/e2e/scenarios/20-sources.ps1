# Skills from git: install, update, rename. The sources are on the loopback
# HTTPS server.

Scenario 'skill-import-git' -Wired {
    New-Granted 'alpha-notes'
    $url = New-Repo 'market' @{ one = 'one v1'; two = 'two v1' }
    Boot
    $before = Get-Snapshot
    Step 'scan the repository' {
        Press 'Skills' -Type Button
        Press 'Add skill'
        Press 'Import Remote Source'
        Fill 'Repository URL' $url
        Press 'Scan' -Type Button
        Expect 'Select skills to install' 60
        Expect 'one'
        Expect 'two'
    }
    Step 'choose one skill and two agents' {
        Set-Check 'one' $true
        Set-Check 'two' $false
        Set-Check 'Claude Code' $true
        Set-Check 'OpenAI Codex' $true
        foreach ($agent in 'OpenCode', 'Gemini CLI', 'Cursor') { Set-Check $agent $false }
    }
    Step 'install' {
        Press 'Install Selected' -Type Button
        Expect 'Done' 60 # "Installation complete" is on screen but not in its header's name
        Add-Defect 'Import from git: the heading changes to "Installation complete" but its accessible name stays "Install" (internal/page/skillimport/git.go card: head.Label(c.title()) is read once), so a screen reader is not told.'
        Expect-File '.aghub/one/SKILL.md' 'one v1'
        Expect-Link '.claude/skills/one' '.aghub/one'
        Expect-Link '.codex/skills/one' '.aghub/one'
        Expect-Missing '.aghub/two'
        Expect-File '.agents/.skill-lock.json' "127\.0\.0\.1:$($script:GitPort)/market"
        Expect-Cli claude skills 'one'
        Expect-Cli codex skills 'one'
        Expect-Cli claude skills 'two' $false
    }
    Expect-Unchanged $before '.aghub/one*', '.claude/skills/one', '.codex*', '.agents*', '.aghub/.*'
}

Scenario 'skill-update-all' {
    $url = New-Repo 'upd' @{ one = 'one v1'; two = 'two v1' }
    Install-Repo $url
    Add-Content -LiteralPath (P '.aghub/one/SKILL.md') 'edited by hand'
    Set-RepoSkill 'upd' 'one' 'one v2'
    Set-RepoSkill 'upd' 'two' 'two v2'
    Publish-Repo 'upd'
    Boot
    Step 'check for updates' {
        Press 'Skills' -Type Button
        Press 'Refresh skills'
        Expect-Match (Pattern '{{count}} skill(s) can update') 60
    }
    # A local edit is not withheld: the released CLI documents that an update
    # restores the upstream text, and the React button asks nothing either.
    Step 'update all, the edited skill included' {
        Press 'Update all' -Type Button
        Expect-File '.aghub/two/SKILL.md' 'two v2' 60
        Expect-File '.aghub/one/SKILL.md' 'one v2' 60
        $kept = Get-ChildItem -LiteralPath $script:HomeDir -Recurse -File -Force | Where-Object FullName -NotMatch '\\AppData\\' | Where-Object { Select-String -LiteralPath $_.FullName -SimpleMatch 'edited by hand' -Quiet }
        if (-not $kept) { $script:Defects.Add('Update all overwrites a hand edited skill without warning and keeps no copy of the edit (backend behaviour, the same in the React app and the CLI).') }
        Expect-Link '.claude/skills/one' '.aghub/one'
        Expect-Cli claude skills 'two'
    }
}

Scenario 'skill-update-one' -Wired {
    $url = New-Repo 'single' @{ one = 'one v1'; two = 'two v1' }
    Install-Repo $url
    Set-RepoSkill 'single' 'one' 'one v2'
    Set-RepoSkill 'single' 'two' 'two v2'
    Publish-Repo 'single'
    Boot
    Step 'open the source' {
        Press 'Skills' -Type Button
        Press 'Refresh skills'
        Expect-Match (Pattern '{{count}} skill(s) can update') 60
        Press 'View in Sources'
        Expect 'Update' 60
    }
    Step 'update one skill' {
        Press 'Update' -Type Button -Near (Find 'two' -Last)
        Expect-File '.aghub/two/SKILL.md' 'two v2' 60
        Expect-File '.aghub/one/SKILL.md' 'one v1'
        Expect-Cli claude skills 'two'
    }
}

Scenario 'skill-accept-rename' -Wired {
    $url = New-Repo 'ren' @{ 'old-name' = 'the body' }
    Install-Repo $url
    $work = Join-Path $script:GitRoot 'work/ren'
    # A rename is a new name in the same folder; a moved folder is a removal.
    [IO.File]::WriteAllText("$work\skills\old-name\SKILL.md", "---`nname: new-name`ndescription: From git old-name.`n---`n`nthe body`n")
    Publish-Repo 'ren'
    Boot
    Step 'the rename shows on the source' {
        Press 'Skills' -Type Button
        Press 'Refresh skills'
        Press 'View in Sources' -Seconds 60
        Expect 'Accept rename' 60
    }
    Step 'accept it' {
        Press 'Accept rename' -Type Button
        Expect-File '.aghub/new-name/SKILL.md' 'name: new-name' 60
        Expect-Link '.claude/skills/new-name' '.aghub/new-name'
        Expect-Missing '.claude/skills/old-name'
        Expect-Missing '.aghub/old-name/SKILL.md'
        Expect-Cli claude skills 'new-name'
        Expect-Cli claude skills 'old-name' $false
    }
}
