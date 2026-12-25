# Settings, onboarding, the connection dialog and aghub:// links.

function Open-Settings([string]$tab) { Press 'Settings' -Type Button; Press $tab }

# The mean brightness of the window, 0 black to 1 white.
function Get-Brightness {
    $rect = FrameRect $script:Hwnd
    $bitmap = [Drawing.Bitmap]::new($rect.Right - $rect.Left, $rect.Bottom - $rect.Top)
    $g = [Drawing.Graphics]::FromImage($bitmap)
    $g.CopyFromScreen($rect.Left, $rect.Top, 0, 0, $bitmap.Size)
    $sum = 0.0; $n = 0
    for ($x = 20; $x -lt $bitmap.Width; $x += 40) {
        for ($y = 20; $y -lt $bitmap.Height; $y += 40) { $sum += $bitmap.GetPixel($x, $y).GetBrightness(); $n++ }
    }
    $g.Dispose(); $bitmap.Dispose()
    $sum / $n
}

Scenario 'settings-agents' {
    Boot
    $agents = { (Read-Json 'AppData/Roaming/aghub/agents.json').enabled }
    Step 'turn an agent off' {
        Open-Settings 'Agent'
        Press 'Toggle {{name}}' -Values @{ name = 'Cursor' }
        $null = Wait-For { (Test-Path (P 'AppData/Roaming/aghub/agents.json')) -and (& $agents) -cnotcontains 'cursor' } 'cursor to be off in agents.json'
        if ((& $agents) -cnotcontains 'claude') { throw 'claude was turned off too' }
    }
    Step 'it stays off after a restart, and on again' {
        Stop-App
        Start-App
        Open-Settings 'Agent'
        Press 'Toggle {{name}}' -Values @{ name = 'Cursor' }
        $null = Wait-For { (& $agents) -ccontains 'cursor' } 'cursor to be on in agents.json'
    }
}

Scenario 'settings-theme-language' {
    Boot
    $other = $script:ThemeName -eq 'light' ? 'dark' : 'light'
    Step 'the theme of the run' {
        Open-Settings 'Appearance'
        $b = Get-Brightness
        if (($script:ThemeName -eq 'light') -ne ($b -gt 0.5)) { throw "the $($script:ThemeName) window has brightness $b" }
    }
    Step 'switch the theme' {
        Press ($other -eq 'dark' ? 'Dark' : 'Light') -Type RadioButton
        $null = Wait-For { (Read-Prefs).theme -ceq $other } 'the theme in store.json'
        Start-Sleep -Seconds 1
        $b = Get-Brightness
        if (($other -eq 'light') -ne ($b -gt 0.5)) { throw "after choosing $other the brightness is $b" }
    }
    Step 'switch the language' {
        $to = $script:Lang -eq 'en' ? 'zh-Hant' : 'en'
        $name = K ($to -eq 'en' ? 'english' : 'chineseTraditional')
        Press (K 'language') -Type ComboBox
        Press $name -Last
        $null = Wait-For { (Read-Prefs).language -ceq $to } 'the language in store.json'
        $want = $to -eq 'en' ? 'Appearance' : '外觀'
        $null = Find @($want)
    }
    Step 'both survive a restart' {
        Stop-App
        $script:Lang = $script:Lang -eq 'en' ? 'zh-Hant' : 'en'
        $keep = $script:Loc
        $script:Loc = $script:Lang -eq 'en' ? $script:En : (Read-Locale (Join-Path $PSScriptRoot '../../../internal/assets/locales/zh-Hant.json'))
        try { Start-App }
        finally {
            $script:Lang = $script:Lang -eq 'en' ? 'zh-Hant' : 'en'
            $script:Loc = $keep
        }
        $b = Get-Brightness
        if (($other -eq 'light') -ne ($b -gt 0.5)) { throw "after a restart the brightness is $b" }
    }
}

Scenario 'settings-credentials' {
    Boot
    $secret = 'ghp_e2eSECRET0123456789'
    Step 'add a credential' {
        Open-Settings 'Integrations'
        Press 'Add Credential' -Type Button
        Fill 'Name' 'e2e-token' -Last
        foreach ($try in 1, 2) {
            Press 'Token' -Type Edit -Last
            Type-Text $secret
            Press 'Create' -Type Button -Last
            if (Find @('e2e-token') -Type Text -Seconds 10 -Optional) { break }
            Say '     the token field did not take the typing, again'
        }
        Expect 'e2e-token'
        $stored = (cmdkey /list) -join "`n"
        Say "     credential targets: $(($stored -split "`n" | Select-String 'Target:.*aghub') -join ' | ')"
        if ($stored -notmatch 'aghub') { throw 'no aghub entry in the Credential Manager' }
        $leak = Get-ChildItem -LiteralPath $script:HomeDir -Recurse -File -Force | Where-Object { Select-String -LiteralPath $_.FullName -SimpleMatch $secret -Quiet }
        if ($leak) { throw "the token is in $($leak.FullName -join ', ')" }
    }
    Step 'delete it' {
        Press '*e2e-token' -Type Button -Last
        Press 'Delete' -Type Button -Last
        Expect-Gone 'e2e-token'
        if ((cmdkey /list) -match 'aghub.*e2e') { throw 'the credential is still in the Credential Manager' }
    }
}

Scenario 'onboarding' {
    Set-Prefs -Fresh
    Start-Backend
    Start-App -Until 'Welcome to Aghub'
    $before = Get-Snapshot
    Step 'the welcome' { Expect 'Welcome to Aghub' }
    Step 'through it' {
        foreach ($try in 1..12) {
            if (-not (Find @(L 'Welcome to Aghub') -Seconds 2 -Optional)) { break }
            $next = Find @(@(L 'Get Started') + @(L 'Next')) -Type Button -Seconds 5 -Last
            Click-Node $next
        }
        Expect-Gone 'Welcome to Aghub'
        $null = Wait-For { (Read-Prefs).onboardingProgress.hasSeenWelcome } 'hasSeenWelcome in store.json'
    }
    Step 'it does not come back' {
        Stop-App
        Start-App
        if (Find @(L 'Welcome to Aghub') -Seconds 3 -Optional) { throw 'the welcome shows again' }
    }
    Expect-Unchanged $before '.aghub*', '.agents*'
}

Scenario 'connection-dialog' {
    Boot
    Step 'open' {
        Press 'Connection'
        Press 'Manage connections…'
        Expect 'Add connection'
    }
    Step 'empty form is refused' {
        Press 'Save' -Type Button -Last
        Expect 'Label is required.'
        Expect 'SSH host is required.'
        if ((Read-Prefs).connections) { throw 'an invalid connection was saved' }
    }
    # The number field corrects what is out of range once it loses the focus.
    Step 'a bad port is corrected' {
        Fill 'Label' 'build box' -Last
        Fill 'SSH host' 'e2e@example.invalid' -Last
        Press 'Port' -Type Edit -Last
        Send '^a'
        Type-Text '0'
        Send '{TAB}'
        $null = Wait-For { (Get-Value (Find @(L 'Port') -Type Edit -Last)) -ceq '1' } "the port 0 to become 1 (holds '$(Get-Value (Find @(L 'Port') -Type Edit -Last))')"
    }
    Step 'it is saved and listed' {
        Press 'Save' -Type Button -Last
        $null = Wait-For { (Read-Prefs).connections[0].sshTarget -ceq 'e2e@example.invalid' } 'the connection in store.json'
        $port = (Read-Prefs).connections[0].port
        if ($port -ne 1) { throw "saved port $port" }
        Expect 'build box'
    }
}

Scenario 'deeplink-cancel-confirm' -Wired -StateHome {
    New-McpFiles
    Boot
    $before = Get-Snapshot
    Step 'a skill link, cancelled' {
        Start-Process 'aghub://import?type=skill&source=owner/repo&name=linked-skill'
        Expect 'Review Import' 30
        Expect-Match 'linked-skill'
        Snap 'skill-link'
        Press 'Cancel' -Type Button -Last
        Expect-Gone 'Review Import'
        Expect-Unchanged $before
    }
    $payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('{"name":"linked-docs","transport":{"type":"stdio","command":"npx","args":["-y","linked"]}}')).TrimEnd('=').Replace('+', '-').Replace('/', '_')
    Step 'an MCP link, confirmed' {
        Start-Process "aghub://import?type=mcp&payload=$payload"
        Expect 'Review Import' 30
        Expect-Match 'linked-docs'
        Expect-Unchanged $before
        Set-Check 'I understand this import can persist an executable command for agents to run later.' $true
        $null = Scroll-To 'Claude Code' -Over 'linked-docs' -Type ListItem -Above 'Install'
        Set-Check 'Claude Code' $true
        Press 'Install' -Type Button -Last
        Expect 'Installed successfully'
        Snap 'installed'
        Expect-File '.claude.json' 'linked-docs'
        Expect-Kept
        Expect-Cli claude mcps 'linked-docs'
        Press 'Done' -Type Button -Last
    }
}
