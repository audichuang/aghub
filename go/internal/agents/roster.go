package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

// PathOverrideVars are the variables that outrank $HOME when resolving a
// global path. Anything isolating a run must clear all of them.
var PathOverrideVars = []string{
	"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "XDG_CONFIG_HOME", "CODEX_HOME",
	"COPILOT_HOME", "KIMI_SHARE_DIR", "VIBE_HOME", "HERMES_HOME", "GROK_HOME",
	"OPENCLAW_CONFIG_PATH", "OPENCLAW_STATE_DIR", "DSH_HOME", "DSH_AGENTS_HOME",
}

func under(base, rel string) string {
	if base == "" {
		return ""
	}
	return paths.Join(base, rel)
}

func home(rel string) func() string {
	return func() string { return under(paths.Home(), rel) }
}

func project(rel string) func(string) string {
	return func(root string) string { return paths.Join(root, rel) }
}

func homeDirs(rels ...string) func() []string {
	return func() []string {
		var out []string
		for _, rel := range rels {
			out = append(out, under(paths.Home(), rel))
		}
		return out
	}
}

func projectDirs(rels ...string) func(string) []string {
	return func(root string) []string {
		var out []string
		for _, rel := range rels {
			out = append(out, paths.Join(root, rel))
		}
		return out
	}
}

// envOrHome is $env when non-empty, else ~/rel.
func envOrHome(env, rel string) func() string {
	return func() string {
		if v := os.Getenv(env); v != "" {
			return v
		}
		return under(paths.Home(), rel)
	}
}

// child appends rel to a directory func.
func child(dir func() string, rel string) func() string {
	return func() string { return under(dir(), rel) }
}

// firstFile is the first candidate that is a file, else root/fallback.
func firstFile(root, fallback string, candidates ...string) string {
	for _, c := range candidates {
		p := paths.Join(root, c)
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return p
		}
	}
	return paths.Join(root, fallback)
}

func skills(global, proj string) (*GlobalSkills, *ProjectSkills) {
	return &GlobalSkills{Write: home(global)}, &ProjectSkills{Write: project(proj)}
}

// jsonMap is the common "mcpServers" dialect, adjusted by edit.
func jsonMap(edit ...func(*Dialect)) *Dialect {
	d := &Dialect{
		Format:          JSONMap,
		ServerKey:       "mcpServers",
		TagKey:          "type",
		StdioTag:        "stdio",
		SSETag:          "sse",
		HTTPTag:         "http",
		HTTPReadAliases: []string{"http", "streamable-http", "streamableHttp"},
		URLKey:          "url",
		EnvKey:          "env",
	}
	for _, f := range edit {
		f(d)
	}
	return d
}

func disabledToggle(d *Dialect) { d.Toggle, d.ToggleKey = ToggleDisabled, "disabled" }

func untypedStreamable(d *Dialect) { d.UntypedStreamable = true }

var markdown = SubAgentFormat{Suffix: ".md"}

// ── per-agent directories ───────────────────────────────────────────────────

var (
	codexHome   = envOrHome("CODEX_HOME", ".codex")
	copilotHome = envOrHome("COPILOT_HOME", ".copilot")
	kimiHome    = envOrHome("KIMI_SHARE_DIR", ".kimi")
	vibeHome    = envOrHome("VIBE_HOME", ".vibe")
	grokHome    = envOrHome("GROK_HOME", ".grok")
	dshHome     = envOrHome("DSH_HOME", ".dsh")
	dshAgents   = envOrHome("DSH_AGENTS_HOME", ".agents")
)

// openclawEnv trims, unlike the other overrides.
func openclawEnv(name string) string { return strings.TrimSpace(os.Getenv(name)) }

// expandHome replaces a leading "~" component.
func expandHome(path string) string {
	h := paths.Home()
	rest, ok := strings.CutPrefix(path, "~")
	if h == "" || !ok || (rest != "" && !os.IsPathSeparator(rest[0])) {
		return path
	}
	for rest != "" && os.IsPathSeparator(rest[0]) {
		rest = rest[1:]
	}
	return paths.Join(h, rest)
}

func openclawConfig() string {
	if p := openclawEnv("OPENCLAW_CONFIG_PATH"); p != "" {
		return expandHome(p)
	}
	if p := openclawEnv("OPENCLAW_STATE_DIR"); p != "" {
		return paths.Join(expandHome(p), "openclaw.json")
	}
	return under(paths.Home(), ".openclaw/openclaw.json")
}

func openclawData() string {
	if p := openclawEnv("OPENCLAW_STATE_DIR"); p != "" {
		return expandHome(p)
	}
	return under(paths.Home(), ".openclaw")
}

// openclawSkills follows whichever of its historical homes exists.
func openclawSkills() string {
	h := paths.Home()
	if h == "" {
		return ""
	}
	for _, dir := range []string{".openclaw", ".clawdbot", ".moltbot"} {
		if paths.Exists(paths.Join(h, dir)) {
			return paths.Join(paths.Join(h, dir), "skills")
		}
	}
	return paths.Join(h, ".openclaw/skills")
}

// openclawBundledSkills is the skills dir shipped beside the installed binary.
func openclawBundledSkills() []string {
	bin, err := exec.LookPath("openclaw")
	if err != nil {
		return nil
	}
	real, err := paths.Canonicalize(bin)
	if err != nil {
		return nil
	}
	if real, err = filepath.Abs(real); err != nil {
		return nil
	}
	dir := paths.Join(filepath.Dir(real), "skills")
	if !paths.Exists(dir) {
		return nil
	}
	return []string{dir}
}

func opencodeDir() string {
	if v := os.Getenv("OPENCODE_CONFIG_DIR"); v != "" {
		return v
	}
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return paths.Join(v, "opencode")
	}
	return under(paths.Home(), ".config/opencode")
}

func opencodeConfig() string {
	if v := os.Getenv("OPENCODE_CONFIG"); v != "" {
		return v
	}
	if dir := opencodeDir(); dir != "" {
		return firstFile(dir, "opencode.json", "opencode.json", "opencode.jsonc")
	}
	return ""
}

func kiloDir() string {
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return paths.Join(v, "kilo")
	}
	return under(under(paths.Home(), ".config"), "kilo") // two joins, as printed on Windows
}

func copilotProjectMCP(root string) string {
	primary, github := paths.Join(root, ".mcp.json"), paths.Join(root, ".github/mcp.json")
	if !paths.Exists(primary) && paths.Exists(github) {
		return github
	}
	return primary
}

var ampDir = home(".config/amp")

func zedDir() string {
	switch runtime.GOOS {
	case "darwin":
		return under(paths.Home(), ".config/zed")
	case "windows":
		return under(paths.ConfigDir(), "Zed")
	}
	return under(paths.ConfigDir(), "zed")
}

func hermesHome() string {
	if v := os.Getenv("HERMES_HOME"); v != "" {
		return v
	}
	if runtime.GOOS == "windows" {
		return under(paths.DataLocalDir(), "hermes")
	}
	return under(paths.Home(), ".hermes")
}

// ── roster ──────────────────────────────────────────────────────────────────

// All holds every descriptor, in model.AllAgents order.
var All []*Descriptor

func init() {
	for _, d := range roster() {
		if d.CLIName == "" {
			d.CLIName = string(d.ID)
		}
		d.ValidateArgs = []string{"--version"}
		All = append(All, d)
	}
}

func roster() []*Descriptor {
	agentsProject := projectDirs(".agents/skills")
	agentsHome := homeDirs(".agents/skills")

	claude := &Descriptor{
		ID: model.Claude, DisplayName: "Claude Code",
		MCP: jsonMap(), MCPGlobalPath: home(".claude.json"), MCPProjectPath: project(".mcp.json"),
		DataDir: home(".claude"), MCPStdio: true, MCPRemote: true,
		SubAgents:      &SubAgents{markdown, home(".claude/agents"), project(".claude/agents")},
		ProjectMarkers: []string{".claude", ".mcp.json"}, SkillsCLIName: "claude-code",
	}
	claude.GlobalSkills, claude.ProjectSkills = skills(".claude/skills", ".claude/skills")

	codexReads := func() []string {
		h := paths.Home()
		if h == "" {
			return nil
		}
		out := []string{paths.Join(h, ".agents/skills")}
		if runtime.GOOS != "windows" {
			out = append(out, "/etc/codex/skills")
		}
		return out
	}
	codex := &Descriptor{
		ID: model.Codex, DisplayName: "OpenAI Codex",
		MCP: &Dialect{Format: CodexTOML}, MCPGlobalPath: child(codexHome, "config.toml"),
		MCPProjectPath: project(".codex/config.toml"), DataDir: codexHome,
		MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		GlobalSkills:  &GlobalSkills{child(codexHome, "skills"), codexReads},
		ProjectSkills: &ProjectSkills{project(".codex/skills"), agentsProject},
		// Sub-agents ignore CODEX_HOME.
		SubAgents:      &SubAgents{SubAgentFormat{TOML: true, Suffix: ".toml"}, home(".codex/agents"), project(".codex/agents")},
		ProjectMarkers: []string{".codex"}, SkillsCLIName: "codex",
	}

	openclaw := &Descriptor{
		ID: model.Openclaw, DisplayName: "OpenClaw",
		MCP: &Dialect{Format: OpenClawJSON}, MCPGlobalPath: openclawConfig, DataDir: openclawData,
		MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		GlobalSkills:   &GlobalSkills{openclawSkills, openclawBundledSkills},
		ProjectMarkers: []string{".openclaw"}, SkillsCLIName: "openclaw",
	}

	opencode := &Descriptor{
		ID: model.OpenCode, DisplayName: "OpenCode",
		MCP: &Dialect{Format: OpenCodeJSON}, MCPGlobalPath: opencodeConfig,
		MCPProjectPath: func(root string) string {
			return firstFile(root, "opencode.json",
				"opencode.json", "opencode.jsonc", ".opencode/opencode.json", ".opencode/opencode.jsonc")
		},
		DataDir: opencodeDir, MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		GlobalSkills:   &GlobalSkills{child(opencodeDir, "skills"), agentsHome},
		ProjectSkills:  &ProjectSkills{project(".opencode/skills"), agentsProject},
		SubAgents:      &SubAgents{markdown, child(opencodeDir, "agents"), project(".opencode/agents")},
		ProjectMarkers: []string{"opencode.json", "opencode.jsonc", ".opencode"}, SkillsCLIName: "opencode",
	}

	gemini := &Descriptor{
		ID: model.Gemini, DisplayName: "Gemini CLI",
		MCP:           jsonMap(func(d *Dialect) { d.HTTPURLKey = "httpUrl" }),
		MCPGlobalPath: home(".gemini/settings.json"), MCPProjectPath: project(".gemini/settings.json"),
		DataDir: home(".gemini"), MCPStdio: true, MCPRemote: true,
		GlobalSkills:   &GlobalSkills{Write: home(".gemini/skills")},
		ProjectSkills:  &ProjectSkills{project(".gemini/skills"), agentsProject},
		ProjectMarkers: []string{".gemini"}, SkillsCLIName: "gemini-cli",
	}

	cline := &Descriptor{
		ID: model.Cline, DisplayName: "Cline",
		MCP:           jsonMap(disabledToggle, func(d *Dialect) { d.HTTPTag = "streamableHttp" }),
		MCPGlobalPath: home(".cline/data/settings/cline_mcp_settings.json"),
		DataDir:       home(".cline"), MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		GlobalSkills:   &GlobalSkills{Write: home(".agents/skills")},
		ProjectSkills:  &ProjectSkills{project(".cline/skills"), projectDirs(".clinerules/skills", ".agents/skills")},
		ProjectMarkers: []string{".cline"}, SkillsCLIName: "cline",
	}

	copilot := &Descriptor{
		ID: model.Copilot, DisplayName: "GitHub Copilot",
		MCP: jsonMap(untypedStreamable), MCPGlobalPath: child(copilotHome, "mcp-config.json"),
		MCPProjectPath: copilotProjectMCP, DataDir: copilotHome, MCPStdio: true, MCPRemote: true,
		GlobalSkills:   &GlobalSkills{home(".copilot/skills"), agentsHome},
		ProjectSkills:  &ProjectSkills{project(".github/skills"), agentsProject},
		SubAgents:      &SubAgents{SubAgentFormat{Suffix: ".agent.md"}, child(copilotHome, "agents"), project(".github/agents")},
		ProjectMarkers: []string{".mcp.json", ".github"}, SkillsCLIName: "github-copilot",
	}

	cursor := &Descriptor{
		ID: model.Cursor, DisplayName: "Cursor",
		MCP: jsonMap(), MCPGlobalPath: home(".cursor/mcp.json"), MCPProjectPath: project(".cursor/mcp.json"),
		DataDir: home(".cursor"), MCPStdio: true, MCPRemote: true,
		GlobalSkills:   &GlobalSkills{home(".cursor/skills"), agentsHome},
		ProjectSkills:  &ProjectSkills{project(".cursor/skills"), agentsProject},
		ProjectMarkers: []string{".cursor"}, SkillsCLIName: "cursor",
	}

	antigravity := &Descriptor{
		ID: model.Antigravity, DisplayName: "Antigravity",
		MCP: jsonMap(disabledToggle, func(d *Dialect) {
			d.URLKey, d.LegacyURLKeys = "serverUrl", []string{"url"}
		}),
		MCPGlobalPath: home(".gemini/config/mcp_config.json"), MCPProjectPath: project(".agents/mcp_config.json"),
		DataDir: home(".gemini/antigravity"), MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		GlobalSkills: &GlobalSkills{home(".gemini/config/skills"),
			homeDirs(".gemini/antigravity/skills", ".gemini/antigravity-cli/skills")},
		ProjectSkills:  &ProjectSkills{project(".agent/skills"), agentsProject},
		SubAgents:      &SubAgents{SubAgentFormat{NestedFile: "agent.md"}, home(".gemini/config/agents"), project(".agents/agents")},
		ProjectMarkers: []string{".agents/mcp_config.json"}, SkillsCLIName: "antigravity",
	}

	kiro := &Descriptor{
		ID: model.Kiro, DisplayName: "Kiro",
		MCP:           jsonMap(disabledToggle),
		MCPGlobalPath: home(".kiro/settings/mcp.json"), MCPProjectPath: project(".kiro/settings/mcp.json"),
		DataDir: home(".kiro"), MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		ProjectMarkers: []string{".kiro"}, SkillsCLIName: "kiro-cli",
	}
	kiro.GlobalSkills, kiro.ProjectSkills = skills(".kiro/skills", ".kiro/skills")

	windsurf := &Descriptor{
		ID: model.Windsurf, DisplayName: "Windsurf",
		MCP: jsonMap(func(d *Dialect) {
			d.URLKey, d.LegacyURLKeys = "serverUrl", []string{"url"}
		}),
		MCPGlobalPath: home(".codeium/windsurf/mcp_config.json"),
		DataDir:       home(".codeium/windsurf"), MCPStdio: true, MCPRemote: true,
		ProjectMarkers: []string{".windsurf"}, SkillsCLIName: "windsurf",
	}
	windsurf.GlobalSkills, windsurf.ProjectSkills = skills(".codeium/windsurf/skills", ".windsurf/skills")

	trae := &Descriptor{
		ID: model.Trae, DisplayName: "Trae",
		MCP: jsonMap(), MCPProjectPath: project(".trae/mcp.json"),
		DataDir: child(paths.ConfigDir, "Trae"), MCPStdio: true, MCPRemote: true,
		ProjectSkills:  &ProjectSkills{Write: project(".trae/skills")},
		ProjectMarkers: []string{".trae"}, SkillsCLIName: "trae",
	}

	zed := &Descriptor{
		ID: model.Zed, DisplayName: "Zed",
		MCP:            jsonMap(func(d *Dialect) { d.ServerKey = "context_servers" }),
		MCPGlobalPath:  child(zedDir, "settings.json"),
		MCPProjectPath: project(".zed/settings.json"), DataDir: zedDir, MCPStdio: true, MCPRemote: true,
		ProjectMarkers: []string{".zed"},
	}

	jetbrains := &Descriptor{
		ID: model.JetBrainsAI, DisplayName: "JetBrains AI", CLIName: "jetbrains",
		DataDir: child(paths.ConfigDir, "JetBrains"),
	}

	roocode := &Descriptor{
		ID: model.RooCode, DisplayName: "RooCode",
		MCP:            jsonMap(disabledToggle, func(d *Dialect) { d.HTTPTag = "streamable-http" }),
		MCPProjectPath: project(".roo/mcp.json"), DataDir: home(".roo"),
		MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		ProjectMarkers: []string{".roo"}, SkillsCLIName: "roo",
	}
	roocode.GlobalSkills, roocode.ProjectSkills = skills(".roo/skills", ".roo/skills")

	kimi := &Descriptor{
		ID: model.Kimi, DisplayName: "Kimi Code CLI",
		MCP:           jsonMap(untypedStreamable, func(d *Dialect) { d.TagKey = "transport" }),
		MCPGlobalPath: child(kimiHome, "mcp.json"), DataDir: kimiHome,
		SkillsUniversal: true, MCPStdio: true, MCPRemote: true,
		GlobalSkills:   &GlobalSkills{Write: home(".config/agents/skills")},
		ProjectSkills:  &ProjectSkills{project(".kimi/skills"), agentsProject},
		ProjectMarkers: []string{".kimi"}, SkillsCLIName: "kimi-cli",
	}

	mistral := &Descriptor{
		ID: model.Mistral, DisplayName: "Mistral Le Chat",
		MCP: &Dialect{Format: MistralTOML}, MCPGlobalPath: child(vibeHome, "config.toml"),
		MCPProjectPath: project(".vibe/config.toml"), DataDir: vibeHome,
		MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		ProjectMarkers: []string{".vibe"}, SkillsCLIName: "mistral-vibe",
	}
	// Skills ignore VIBE_HOME.
	mistral.GlobalSkills, mistral.ProjectSkills = skills(".vibe/skills", ".vibe/skills")

	pi := &Descriptor{
		ID: model.Pi, DisplayName: "Pi Coding Agent",
		DataDir:        home(".pi/agent"),
		GlobalSkills:   &GlobalSkills{home(".pi/agent/skills"), agentsHome},
		ProjectSkills:  &ProjectSkills{project(".pi/skills"), agentsProject},
		ProjectMarkers: []string{".pi"}, SkillsCLIName: "pi",
	}

	augment := &Descriptor{
		ID: model.AugmentCode, DisplayName: "AugmentCode",
		MCP: jsonMap(), MCPGlobalPath: home(".augment/settings.json"),
		DataDir: home(".augment"), MCPStdio: true, MCPRemote: true,
		ProjectMarkers: []string{".augment"}, SkillsCLIName: "augment",
	}
	augment.GlobalSkills, augment.ProjectSkills = skills(".augment/skills", ".augment/skills")

	kilo := &Descriptor{
		ID: model.KiloCode, DisplayName: "KiloCode",
		MCP: &Dialect{Format: OpenCodeJSON},
		MCPGlobalPath: func() string {
			if dir := kiloDir(); dir != "" {
				return firstFile(dir, "kilo.json", "kilo.jsonc", "kilo.json")
			}
			return ""
		},
		MCPProjectPath: func(root string) string {
			return firstFile(root, "kilo.json", ".kilo/kilo.jsonc", ".kilo/kilo.json", "kilo.jsonc", "kilo.json")
		},
		DataDir: kiloDir, MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		ProjectMarkers: []string{"kilo.json", "kilo.jsonc", ".kilo", ".kilocode"}, SkillsCLIName: "kilo",
	}
	kilo.GlobalSkills, kilo.ProjectSkills = skills(".kilocode/skills", ".kilocode/skills")

	amp := &Descriptor{
		ID: model.Amp, DisplayName: "Amp",
		MCP: jsonMap(disabledToggle, func(d *Dialect) {
			d.ServerKey, d.TagKey, d.StdioTag = "amp.mcpServers", "transport", ""
		}),
		MCPGlobalPath: func() string {
			if dir := ampDir(); dir != "" {
				return firstFile(dir, "settings.json", "settings.jsonc", "settings.json")
			}
			return ""
		},
		MCPProjectPath: func(root string) string {
			return firstFile(paths.Join(root, ".amp"), "settings.json", "settings.jsonc", "settings.json")
		},
		DataDir: ampDir, SkillsUniversal: true, MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		ProjectMarkers: []string{".amp"}, SkillsCLIName: "amp",
	}
	amp.GlobalSkills, amp.ProjectSkills = skills(".config/agents/skills", ".agents/skills")

	factory := &Descriptor{
		ID: model.Factory, DisplayName: "Factory",
		MCP:           jsonMap(disabledToggle),
		MCPGlobalPath: home(".factory/mcp.json"), MCPProjectPath: project(".factory/mcp.json"),
		DataDir: home(".factory"), MCPStdio: true, MCPRemote: true,
		ProjectMarkers: []string{".factory"}, SkillsCLIName: "factory",
	}
	factory.GlobalSkills, factory.ProjectSkills = skills(".factory/skills", ".factory/skills")

	warp := &Descriptor{
		ID: model.Warp, DisplayName: "Warp",
		MCP: jsonMap(), MCPGlobalPath: home(".warp/.mcp.json"), MCPProjectPath: project(".warp/.mcp.json"),
		DataDir: home(".warp"), MCPStdio: true, MCPRemote: true,
		GlobalSkills:   &GlobalSkills{Write: home(".agents/skills")},
		ProjectSkills:  &ProjectSkills{project(".warp/skills"), agentsProject},
		ProjectMarkers: []string{".warp"}, SkillsCLIName: "warp",
	}

	hermes := &Descriptor{
		ID: model.Hermes, DisplayName: "Hermes",
		MCP: &Dialect{Format: HermesYAML}, MCPGlobalPath: child(hermesHome, "config.yaml"),
		DataDir: hermesHome, MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		GlobalSkills: &GlobalSkills{Write: child(hermesHome, "skills")},
	}

	grok := &Descriptor{
		ID: model.Grok, DisplayName: "Grok",
		MCP: &Dialect{Format: GrokTOML}, MCPGlobalPath: child(grokHome, "config.toml"),
		MCPProjectPath: project(".grok/config.toml"), DataDir: grokHome,
		MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		GlobalSkills:   &GlobalSkills{child(grokHome, "skills"), agentsHome},
		ProjectSkills:  &ProjectSkills{project(".grok/skills"), agentsProject},
		SubAgents:      &SubAgents{markdown, child(grokHome, "agents"), project(".grok/agents")},
		ProjectMarkers: []string{".grok"}, SkillsCLIName: "grok",
	}

	omp := &Descriptor{
		ID: model.Omp, DisplayName: "Oh My Pi",
		MCP: jsonMap(untypedStreamable, func(d *Dialect) {
			d.Toggle, d.ToggleKey = ToggleEnabled, "enabled"
		}),
		MCPGlobalPath: home(".omp/agent/mcp.json"), MCPProjectPath: project(".omp/mcp.json"),
		DataDir: home(".omp/agent"), MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		GlobalSkills:   &GlobalSkills{home(".omp/agent/skills"), agentsHome},
		ProjectSkills:  &ProjectSkills{project(".omp/skills"), agentsProject},
		ProjectMarkers: []string{".omp"},
	}

	zcode := &Descriptor{
		ID: model.ZCode, DisplayName: "ZCode",
		MCP: jsonMap(untypedStreamable, func(d *Dialect) {
			d.ServerKey, d.Toggle, d.ToggleKey = "mcp.servers", ToggleEnabled, "enable"
		}),
		MCPGlobalPath: home(".zcode/cli/config.json"), MCPProjectPath: project(".zcode/config.json"),
		DataDir: home(".zcode"), MCPStdio: true, MCPRemote: true, MCPEnableDisable: true,
		GlobalSkills:   &GlobalSkills{home(".zcode/skills"), agentsHome},
		ProjectSkills:  &ProjectSkills{project(".zcode/skills"), agentsProject},
		ProjectMarkers: []string{".zcode"},
	}

	dsh := &Descriptor{
		ID: model.Dsh, DisplayName: "DeepSeek Harness",
		DataDir: dshHome,
		GlobalSkills: &GlobalSkills{child(dshHome, "skills"), func() []string {
			if dir := under(dshAgents(), "skills"); dir != "" {
				return []string{dir}
			}
			return nil
		}},
		ProjectSkills:  &ProjectSkills{project(".dsh/skills"), agentsProject},
		ProjectMarkers: []string{".dsh"},
	}

	return []*Descriptor{
		claude, codex, openclaw, opencode, gemini, cline, copilot, cursor,
		antigravity, kiro, windsurf, trae, zed, jetbrains, roocode, kimi,
		mistral, pi, augment, kilo, amp, factory, warp, hermes, grok, omp,
		zcode, dsh,
	}
}
