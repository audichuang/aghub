# MCP servers: a JSON file with other content (Claude), a TOML file with a
# comment (Codex) and a JSONC file with a comment (OpenCode).

function New-McpFiles {
    Write-Text '.claude.json' '{"numStartups":7,"mcpServers":{"seed-stdio":{"type":"stdio","command":"npx","args":["-y","seed-server"],"env":{"A":"1"}}},"keep":{"中文":"保留 🚀"}}'
    Write-Text '.codex/config.toml' "# keep this comment`nmodel = `"o3`"`n`n[mcp_servers.toml-seed]`ncommand = `"uvx`"`nargs = [`"t`"]`n"
    Write-Text '.config/opencode/opencode.jsonc' "{`n  // keep this comment`n  `"theme`": `"x`",`n  `"mcp`": {}`n}`n"
}
function Expect-Kept {
    $claude = Read-Json '.claude.json'
    if ($claude.numStartups -ne 7 -or $claude.keep.'中文' -cne '保留 🚀') { throw "other content of .claude.json was lost: $(Read-Text '.claude.json')" }
    Expect-File '.codex/config.toml' 'model = "o3"'
    if ((Read-Text '.codex/config.toml') -notmatch '# keep this comment') {
        Add-Defect 'Adding or editing an MCP server of Codex rewrites ~/.codex/config.toml and drops every comment (crates/agents/src/format/toml_format.rs writes a toml::Value). The app, the React app and aghub-cli 2.44.3 alike.'
    }
    Expect-File '.config/opencode/opencode.jsonc' '// keep this comment[\s\S]*"theme"'
}
function Open-NewMcp {
    Press 'MCP Servers' -Type Button
    Press 'Add MCP server'
    Press 'Manual Creation'
    Expect 'Create MCP Server'
}
function Set-McpAgents([string]$only) {
    foreach ($agent in 'Claude Code', 'OpenAI Codex', 'OpenCode', 'Gemini CLI', 'Cursor') {
        if (Find @($agent) -Seconds 2 -Optional) { Set-Check $agent ($agent -eq $only) }
    }
}
function Set-Transport([string]$kind) {
    Press 'Transport Type' -Type ComboBox
    Press $kind -Last
}

Scenario 'mcp-add-three-transports' -StateHome {
    New-McpFiles
    Boot
    Step 'stdio for Claude Code' {
        Open-NewMcp
        Fill 'Name' 'added-stdio' -Last
        Fill 'Command' 'node'
        Fill 'Arguments' 'server.js --port 1'
        Press 'Add pair' -Type Button
        Fill 'Key' 'TOKEN' -Last
        Fill 'Value' 'abc123' -Last
        Set-McpAgents 'Claude Code'
        Press 'Create' -Type Button -Last
        Expect-File '.claude.json' 'added-stdio'
        $server = (Read-Json '.claude.json').mcpServers.'added-stdio'
        if ($server.command -cne 'node' -or ($server.args -join ' ') -cne 'server.js --port 1' -or $server.env.TOKEN -cne 'abc123') {
            throw "added-stdio was written as $($server | ConvertTo-Json -Compress)"
        }
        Expect 'added-stdio'
        Expect-Kept
        Expect-Cli claude mcps 'added-stdio'
    }
    Step 'streamable HTTP for Codex, in TOML' {
        Open-NewMcp
        Fill 'Name' 'added-http' -Last
        Set-Transport 'streamable_http'
        Fill 'URL' 'http://127.0.0.1:9/mcp'
        Set-McpAgents 'OpenAI Codex'
        Press 'Create' -Type Button -Last
        Expect-File '.codex/config.toml' 'added-http[\s\S]*127\.0\.0\.1:9/mcp'
        Expect-Kept
        Expect-Cli codex mcps 'added-http'
    }
    Step 'SSE for OpenCode is refused, nothing written' {
        Open-NewMcp
        Fill 'Name' 'added-sse' -Last
        Set-Transport 'sse'
        Fill 'URL' 'http://127.0.0.1:9/sse'
        Set-McpAgents 'OpenCode'
        $before = Get-Snapshot
        Press 'Create' -Type Button -Last
        Expect-Match 'no SSE MCP transport'
        Expect-Unchanged $before
        Set-McpAgents 'Claude Code'
        Press 'Create' -Type Button -Last
        Expect-File '.claude.json' 'added-sse[\s\S]*127\.0\.0\.1:9/sse'
        Expect-Kept
        Expect-Cli claude mcps 'added-sse'
    }
    Step 'streamable HTTP for OpenCode, in JSONC' {
        Open-NewMcp
        Fill 'Name' 'added-oc' -Last
        Set-Transport 'streamable_http'
        Fill 'URL' 'http://127.0.0.1:9/oc'
        Set-McpAgents 'OpenCode'
        Press 'Create' -Type Button -Last
        Expect-File '.config/opencode/opencode.jsonc' 'added-oc[\s\S]*127\.0\.0\.1:9/oc'
        Expect-Kept
        Expect-Cli opencode mcps 'added-oc'
    }
}

Scenario 'mcp-edit-delete-transfer' -StateHome {
    New-McpFiles
    Boot
    $toml = Read-Text '.codex/config.toml'
    $jsonc = Read-Text '.config/opencode/opencode.jsonc'
    Step 'edit a server' {
        Press 'MCP Servers' -Type Button
        Press 'seed-stdio'
        Press 'Edit server' -Type Button
        Expect 'Edit MCP Server'
        Fill 'Command' 'node'
        Press 'Save' -Type Button -Last
        Expect-File '.claude.json' '"command"\s*:\s*"node"'
        if ((Read-Json '.claude.json').mcpServers.'seed-stdio'.env.A -cne '1') { throw 'the environment was lost on save' }
        Expect-Kept
        if ((Read-Text '.codex/config.toml') -cne $toml -or (Read-Text '.config/opencode/opencode.jsonc') -cne $jsonc) { throw 'another agent''s file changed' }
    }
    Step 'give a Codex server to Claude Code' {
        Press 'toml-seed'
        Press 'Add to Agent' -Type Button
        Set-Check 'Claude Code' $true
        Press 'Apply changes' -Type Button
        Expect-File '.claude.json' 'toml-seed'
        Expect-Kept
        Expect-Cli claude mcps 'toml-seed'
        Expect-Cli codex mcps 'toml-seed'
    }
    Step 'delete a server, cancel first' {
        Press 'seed-stdio'
        $now = Get-Snapshot
        Press 'Delete server' -Type Button
        Press 'Cancel' -Type Button -Last
        Expect-Unchanged $now
        Press 'Delete server' -Type Button
        Press 'Delete server' -Type Button -Last
        $null = Wait-For { -not (Read-Json '.claude.json').mcpServers.ContainsKey('seed-stdio') } 'seed-stdio to leave .claude.json'
        Expect-Gone 'seed-stdio'
        Expect-Kept
        Expect-Cli claude mcps 'seed-stdio' $false
        Expect-Cli claude mcps 'toml-seed'
    }
}
