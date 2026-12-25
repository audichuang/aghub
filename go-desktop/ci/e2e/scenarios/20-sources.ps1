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
        Snap 'installed'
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

# One skill's Codex copy was edited apart from the stored one: update withholds
# it. An edit of the stored copy itself is overwritten, which aghub documents
# (skills/aghub-cli: an update restores the source).
Scenario 'skill-update-all' {
    $url = New-Repo 'upd' @{ one = 'one v1'; two = 'two v1'; three = 'three v1' }
    Install-Repo $url 'claude,codex'
    [IO.Directory]::Delete((P '.codex/skills/one')) # the link only, not what it points at
    Write-Text '.codex/skills/one/SKILL.md' ((Read-Text '.aghub/one/SKILL.md') + "edited by hand`n")
    Add-Content -LiteralPath (P '.aghub/three/SKILL.md') 'edited in place'
    foreach ($skill in 'one', 'two', 'three') { Set-RepoSkill 'upd' $skill "$skill v2" }
    Publish-Repo 'upd'
    $fork = Read-Text '.codex/skills/one/SKILL.md'
    $stored = Read-Text '.aghub/one/SKILL.md'
    Boot
    Step 'check for updates' {
        Press 'Skills' -Type Button
        Press 'Refresh skills'
        Expect-Match (Pattern '{{count}} skill(s) can update') 60
    }
    Step 'update all, the diverged skill withheld' {
        Press 'Update all' -Type Button
        Expect-File '.aghub/two/SKILL.md' 'two v2' 60
        Expect-File '.aghub/three/SKILL.md' 'three v2' 60
        Expect-Match ([regex]::Escape((K 'sourceUpdateSomeFailedOne').Replace('{{count}}', '1'))) 60
        Snap 'withheld'
        if ((Read-Text '.codex/skills/one/SKILL.md') -cne $fork) { throw 'the edited Codex copy changed' }
        if ((Read-Text '.aghub/one/SKILL.md') -cne $stored) { throw 'the stored copy of the withheld skill changed' }
        if ((Get-Entry '.codex/skills/one').LinkTarget) { throw 'the edited copy was replaced by a link' }
        Expect-Link '.claude/skills/one' '.aghub/one'
        Expect-Link '.claude/skills/two' '.aghub/two'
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
