// Records the HTTP requests of src/lib/api.ts, method by method, for the Go
// client to reproduce.
//
//   node gen/requests.mjs <crates/desktop with node_modules> > internal/api/testdata/requests.golden
import { load } from "./load.mjs";

const { createApi } = await load(process.argv[2], "src/lib/api.ts");
const { bulkUninstallPluginsMutationOptions, reinstallPluginMutationOptions } =
	await load(process.argv[2], "src/requests/plugins.ts");
const { repairSkillsMutationOptions } = await load(
	process.argv[2],
	"src/requests/skills.ts",
);

let log = [];
globalThis.fetch = async (request) => {
	const url = new URL(request.url);
	const text = await request.text();
	const reply =
		url.pathname.endsWith("/inference/providers") &&
		request.method === "GET"
			? [{ latin_name: "my p", models: ["a", "b"] }]
			: {};
	log.push({
		method: request.method,
		path: url.pathname.replace("/api/v1/", ""),
		query: Object.fromEntries(url.searchParams),
		body: text === "" ? null : JSON.parse(text),
		forward: request.headers.get("x-aghub-git-tokens") ?? "",
		reply,
	});
	return new Response(JSON.stringify(reply), {
		headers: { "content-type": "application/json" },
	});
};

const raw = createApi("http://aghub.test/api/v1");
const called = new Set();
const api = Object.fromEntries(
	Object.entries(raw).map(([group, methods]) => [
		group,
		Object.fromEntries(
			Object.entries(methods).map(([name, fn]) => [
				name,
				(...args) => (called.add(group + "." + name), fn(...args)),
			]),
		),
	]),
);

const cases = [];
// go: the Go method and its arguments; run: the same intent through api.ts.
async function add(method, args, run) {
	log = [];
	await run();
	cases.push({ method, args, requests: log });
}

const fwd = "dG9rZW4=";
const headers = { "X-Aghub-Git-Tokens": fwd };
const stdio = {
	type: "stdio",
	command: "npx",
	args: ["-y", "<a&b>"],
	env: null,
	timeout: null,
};
const stdioEnv = { ...stdio, args: [], env: { B: "2", A: "1" }, timeout: 30 };
const sse = {
	type: "sse",
	url: "https://e.x/sse",
	headers: null,
	timeout: null,
};
const http = {
	type: "streamable_http",
	url: "https://e.x/mcp",
	headers: { A: "1" },
	timeout: 5,
};
const locator = {
	agent: "claude",
	scope: "global",
	project_root: null,
	name: "s",
};
const transfer = {
	source: locator,
	destinations: [{ agent: "codex", scope: "project", project_root: "/p q" }],
};
const reconcile = { source: locator, added: ["codex"], removed: null };

await add("ListAgents", [], () => api.agents.list());
await add("AgentAvailability", [], () => api.agents.availability());
await add("DisabledAgents", [], () => api.agents.disabled());
await add("SetDisabledAgents", [["a", "b"]], () =>
	api.agents.setDisabled(["a", "b"]),
);
await add("SetDisabledAgents", [[]], () => api.agents.setDisabled([]));
await add("SkillCoverage", ["global", ""], () =>
	api.agents.skillCoverage("global", null),
);
await add("SkillCoverage", ["project", "/p q"], () =>
	api.agents.skillCoverage("project", "/p q"),
);

await add("SkillHolders", ["a b/c?", "", ""], () =>
	api.skills.holders("a b/c?"),
);
await add("ListSkills", ["", "", false], () => api.skills.listAll());
await add("ListSkills", ["all", "/p", true], () =>
	api.skills.listAll("all", "/p", true),
);
const skill = {
	name: "s",
	description: "d",
	author: null,
	version: null,
	content: null,
	tools: [],
};
await add("CreateSkill", ["claude", skill, ""], () =>
	api.skills.create("claude", skill),
);
await add("CreateSkill", ["claude", { ...skill, tools: null }, "/p"], () =>
	api.skills.create("claude", { ...skill, tools: null }, "/p"),
);
await add("ImportSkill", ["claude", { path: "/z.skill" }, ""], () =>
	api.skills.import("claude", { path: "/z.skill" }),
);
await add("RepairSkills", [{ scope: "global", dry_run: true }], () =>
	api.skills.repair({
		scope: "global",
		project_root: undefined,
		name: undefined,
		dry_run: true,
	}),
);
await add(
	"RepairSkills",
	[{ scope: "project", project_root: "/p", name: "s", dry_run: false }],
	() =>
		api.skills.repair({
			scope: "project",
			project_root: "/p",
			name: "s",
			dry_run: false,
		}),
);
const install = {
	source: "github/o/r",
	agents: ["claude"],
	skills: [],
	scope: "global",
	project_path: null,
	install_all: true,
};
await add("InstallSkill", [install], () => api.skills.install(install));
await add("GetSkill", ["claude", "a b", "global", ""], () =>
	api.skills.get("claude", "a b", "global", null),
);
await add("DeleteSkill", ["claude", "s", "", "", false, null], () =>
	api.skills.delete("claude", "s"),
);
await add("DeleteSkill", ["claude", "s", "global", "", false, ["claude"]], () =>
	api.skills.delete("claude", "s", "global", undefined, false, ["claude"]),
);
await add(
	"DeleteSkill",
	[
		"claude",
		"s",
		"project",
		"/p",
		true,
		["codex", "claude", "codex", "cursor"],
	],
	() =>
		api.skills.delete("claude", "s", "project", "/p", true, [
			"codex",
			"claude",
			"codex",
			"cursor",
		]),
);
await add("OpenSkillFolder", ["/s"], () => api.skills.openFolder("/s"));
await add("EditSkillFolder", ["/s"], () => api.skills.editFolder("/s"));
await add("SkillContent", ["/s <x>", "", ""], () =>
	api.skills.getContent("/s <x>"),
);
await add("SkillTree", ["/s", "project", "/p"], () =>
	api.skills.getTree("/s", "project", "/p"),
);
await add("GlobalSkillLock", [], () => api.skills.getGlobalLock());
await add("SkillUsage", [], () => api.skills.usage());
await add("WithheldSkills", ["project", "/p"], () =>
	api.skills.withheld("project", "/p"),
);
await add("ProjectSkillLock", [""], () => api.skills.getProjectLock());
await add("ProjectSkillLock", ["/p"], () => api.skills.getProjectLock("/p"));
await add("TransferSkill", [transfer], () => api.skills.transfer(transfer));
await add("ReconcileSkill", [reconcile], () => api.skills.reconcile(reconcile));
await add(
	"ReconcileSkill",
	[{ ...reconcile, added: [], removed: ["codex"], confirm: true }],
	() =>
		api.skills.reconcile({
			...reconcile,
			added: [],
			removed: ["codex"],
			confirm: true,
		}),
);
const byPath = {
	source_path: "/s",
	confirm: true,
	agents: [],
	scope: "global",
	project_root: null,
};
await add("DeleteSkillByPath", [byPath], () => api.skills.deleteByPath(byPath));
const byName = {
	name: "s",
	scopes: [{ scope: "global", project_root: null, agents: ["claude"] }],
	confirm: true,
};
await add("DeleteSkillByName", [byName], () => api.skills.deleteByName(byName));
const prune = { scope: "global", projectRoot: null, confirm: true };
await add("PruneSkillLock", [prune], () => api.skills.pruneLock(prune));
await add("GitCredentialStatus", ["https://github.com/o/r?a=1&b"], () =>
	api.skills.gitCredentialStatus("https://github.com/o/r?a=1&b"),
);
const scan = {
	url: "https://x/r",
	credential_id: null,
	branch: null,
	session_id: null,
};
await add("GitScan", [scan, ""], () => api.skills.gitScan(scan));
await add("GitScan", [scan, fwd], () => api.skills.gitScan(scan, headers));
const gitInstall = {
	session_id: "1",
	skill_paths: ["a"],
	agents: ["claude"],
	scope: "global",
	project_root: null,
};
await add("GitInstall", [gitInstall], () => api.skills.gitInstall(gitInstall));
const sync = {
	session_id: "1",
	name: "s",
	scope: "global",
	project_root: null,
	skill_path: "a",
	source_paths: [],
};
await add("GitSync", [sync], () => api.skills.gitSync(sync));
await add("CheckSkillUpdates", ["", "", false, ""], () =>
	api.skills.checkUpdates(),
);
await add("CheckSkillUpdates", ["project", "/p", true, fwd], () =>
	api.skills.checkUpdates(
		{ offline: true, scope: "project", projectRoot: "/p" },
		headers,
	),
);
const apply = { name: "s", scope: "global", projectRoot: null, confirm: true };
await add("ApplySkillUpdate", [apply, fwd], () =>
	api.skills.applyUpdate(apply, headers),
);
await add("ApplySkillUpdate", [{ ...apply, judgedCommit: "abc" }, ""], () =>
	api.skills.applyUpdate({ ...apply, judgedCommit: "abc" }),
);
const rename = {
	oldName: "a",
	newName: "b",
	scope: "global",
	projectRoot: null,
	confirm: null,
};
await add("AcceptSkillRename", [rename, ""], () =>
	api.skills.acceptRename(rename),
);
const batch = {
	source: "o/r",
	names: ["a", "b"],
	scope: "global",
	projectRoot: null,
	confirm: true,
};
await add("ApplySkillUpdates", [batch, ""], () =>
	api.skills.applyUpdates(batch),
);
await add(
	"ApplySkillUpdates",
	[{ ...batch, judgedCommits: { a: "1" } }, fwd],
	() =>
		api.skills.applyUpdates(
			{ ...batch, judgedCommits: { a: "1" } },
			headers,
		),
);
await add("SkillSources", ["", ""], () => api.skills.getSources());
await add("DiffSkillSource", ["", "", "o/r", "", ""], () =>
	api.skills.diffSource({ source: "o/r" }),
);
await add("DiffSkillSource", ["project", "/p", "o/r", "main", fwd], () =>
	api.skills.diffSource(
		{ scope: "project", projectRoot: "/p", source: "o/r", gitRef: "main" },
		headers,
	),
);

await add("ListMcps", ["all", "/p"], () => api.mcps.listAll("all", "/p"));
await add("GetMcp", ["m", "claude", "global"], () =>
	api.mcps.get("m", "claude", "global"),
);
for (const transport of [stdio, stdioEnv, sse, http]) {
	const body = { name: "m", transport, timeout: null };
	await add("CreateMcp", ["claude", "global", body, ""], () =>
		api.mcps.create("claude", "global", body),
	);
}
const many = {
	agents: ["claude", "codex"],
	mcp: { name: "m", transport: http, timeout: 9 },
};
await add("CreateMcpBatch", ["project", many, "/p"], () =>
	api.mcps.createBatch("project", many, "/p"),
);
const toggle = { name: null, transport: null, enabled: false, timeout: null };
await add("UpdateMcp", ["m", "claude", "global", toggle, ""], () =>
	api.mcps.update("m", "claude", "global", toggle),
);
await add(
	"DeleteMcp",
	["m", "claude", "project", "/p", ["cursor", "claude"]],
	() => api.mcps.delete("m", "claude", "project", "/p", ["cursor", "claude"]),
);
await add("DeleteMcp", ["m", "claude", "global", "", null], () =>
	api.mcps.delete("m", "claude", "global"),
);
await add("TransferMcp", [transfer], () => api.mcps.transfer(transfer));
await add("ReconcileMcp", [reconcile], () => api.mcps.reconcile(reconcile));

await add("ListAllSubAgents", ["", ""], () => api.subAgents.listAll());
await add("ListSubAgents", ["claude", "project", "/p"], () =>
	api.subAgents.list("claude", "project", "/p"),
);
await add("GetSubAgent", ["a", "claude", "global", ""], () =>
	api.subAgents.get("a", "claude", "global"),
);
const sub = { name: "a", description: "d", instruction: "do" };
await add("CreateSubAgent", ["claude", "global", sub, ""], () =>
	api.subAgents.create("claude", "global", sub),
);
await add("UpdateSubAgent", ["a", "claude", "project", sub, "/p"], () =>
	api.subAgents.update("a", "claude", "project", sub, "/p"),
);
await add("DeleteSubAgent", ["a", "claude", "global", ""], () =>
	api.subAgents.delete("a", "claude", "global"),
);
await add("TransferSubAgent", [transfer], () =>
	api.subAgents.transfer(transfer),
);
await add("ReconcileSubAgent", [reconcile], () =>
	api.subAgents.reconcile(reconcile),
);

await add("SearchMarket", ["a b", 0], () => api.market.search("a b"));
await add("SearchMarket", ["x", 100], () => api.market.search("x", 100));
await add("ListCodeEditors", [], () => api.integrations.listCodeEditors());
await add("OpenWithEditor", ["/p", "vs_code"], () =>
	api.integrations.openWithEditor("/p", "vs_code"),
);

await add("ListCredentials", [], () => api.credentials.list());
await add("ListSourceBindings", [], () => api.credentials.listSourceBindings());
const credential = { name: "n", token: "t" };
await add("CreateCredential", [credential], () =>
	api.credentials.create(credential),
);
const binding = { source: "o/r", credentialId: null };
await add("BindSource", [binding], () => api.credentials.bindSource(binding));
await add("DeleteCredential", ["id1"], () => api.credentials.delete("id1"));

const inf = api.inferenceProviders;
await add("ListProviders", [], () => inf.list());
await add("ListProviderPresets", [], () => inf.listPresets());
await add("ListAgentProviders", ["opencode"], () => inf.listOpenCode());
await add("ListAgentProviders", ["codex"], () => inf.listCodex());
await add("CodexState", [], () => inf.getCodexState());
await add("ClaudeState", [], () => inf.getClaudeState());
await add("ClearAgentState", ["codex"], () => inf.clearCodexState());
await add("ClearAgentState", ["claude"], () => inf.clearClaudeState());
await add("ProviderPassword", ["my p/1"], () => inf.getPassword("my p/1"));
const create = {
	latin_name: "p",
	display_name: "P",
	format: "anthropic",
	api_base_url: "u",
	preset: null,
	api_key: "k",
	models: [],
};
await add("CreateProvider", [create], () => inf.create(create));
const keep = {
	latin_name: null,
	display_name: "P",
	format: null,
	api_base_url: null,
	api_key: null,
	models: null,
};
await add("UpdateProvider", ["p", keep], () => inf.update("p", keep));
await add("UpdateProvider", ["p", { ...keep, preset: "x", models: [] }], () =>
	inf.update("p", { ...keep, preset: "x", models: [] }),
);
await add("DeleteProvider", ["my p"], () => inf.delete("my p"));
const agentProvider = { inference_provider_id: "i" };
await add("CreateAgentProvider", ["opencode", agentProvider], () =>
	inf.createOpenCode(agentProvider),
);
await add("CreateAgentProvider", ["codex", agentProvider], () =>
	inf.createCodex(agentProvider),
);
await add("CreateAgentProvider", ["claude", agentProvider], () =>
	inf.createClaude(agentProvider),
);
const change = { name: null, api_key: "k" };
await add("UpdateAgentProvider", ["opencode", "a b", change], () =>
	inf.updateOpenCode("a b", change),
);
await add("UpdateAgentProvider", ["codex", "c", change], () =>
	inf.updateCodex("c", change),
);
await add("UpdateClaudeProvider", ["c", change], () =>
	inf.updateClaude("c", change),
);
for (const [agent, sync, drop] of [
	["opencode", inf.syncOpenCode, inf.deleteOpenCode],
	["codex", inf.syncCodex, inf.deleteCodex],
	["claude", inf.syncClaude, inf.deleteClaude],
]) {
	await add("SyncAgentProvider", [agent, "i d"], () => sync("i d"));
	await add("DeleteAgentProvider", [agent, "i d"], () => drop("i d"));
}
const profile = { profile_id: "x" };
await add("UpdateCodexActiveProfile", [profile], () =>
	inf.updateCodexActiveProfile(profile),
);
const provider = { provider_id: "x" };
await add("UpdateCodexProfileProvider", ["a b", provider], () =>
	inf.updateCodexProfileProvider("a b", provider),
);
await add("CreateModel", ["my p", "c"], () => inf.createModel("my p", "c"));
await add("UpdateModel", ["my p", "a", "z"], () =>
	inf.updateModel("my p", "a", "z"),
);
await add("DeleteModel", ["my p", "b"], () => inf.deleteModel("my p", "b"));

const plugins = api.plugins;
await add("ListPlugins", [], () => plugins.list());
await add("PluginDetail", ["a@m"], () => plugins.detail("a@m"));
await add("EnablePlugin", ["a@m"], () => plugins.enable("a@m"));
await add("DisablePlugin", ["a@m"], () => plugins.disable("a@m"));
const pluginInstall = { plugin_id: "a@m", scope: "user" };
await add("InstallPlugin", [pluginInstall], () =>
	plugins.install(pluginInstall),
);
const uninstall = {
	plugin_id: "a@m",
	scope: "user",
	keep_data: false,
	prune: false,
};
await add("UninstallPlugin", [uninstall], () => plugins.uninstall(uninstall));
await add("UpdatePlugin", [pluginInstall], () => plugins.update(pluginInstall));
await add("OpenPluginFolder", ["a@m", ""], () => plugins.openFolder("a@m"));
await add("OpenPluginFolder", ["a@m", "local"], () =>
	plugins.openFolder("a@m", "local"),
);
const openSkill = {
	plugin_id: "a@m",
	scope: "user",
	skill_name: "s",
	editor: "vs_code",
};
await add("OpenPluginSkillInEditor", [openSkill], () =>
	plugins.openSkillInEditor(openSkill),
);
await add("PluginConfig", ["a@m"], () => plugins.getConfig("a@m"));
const config = { plugin_id: "a@m", config: '{"k":"<v>"}' };
await add("UpdatePluginConfig", [config], () => plugins.updateConfig(config));
await add("DeletePluginConfig", ["a@m"], () => plugins.deleteConfig("a@m"));
await add("PluginMarket", [], () => plugins.listMarket());
await add("ListMarketplaces", [], () => plugins.listMarketplaces());
const market = { source: "o/r", scope: "user", sparse: [] };
await add("AddMarketplace", [market], () => plugins.addMarketplace(market));
await add("RemoveMarketplace", ["a b"], () => plugins.removeMarketplace("a b"));
await add("UpdateMarketplace", ["a b"], () =>
	plugins.updateMarketplaceOne("a b"),
);
await add("PluginCliStatus", [], () => plugins.getCliStatus());
const pluginPrune = { scope: "user", dry_run: true };
await add("PrunePlugins", [pluginPrune], () => plugins.prune(pluginPrune));
const validate = { path: "/p" };
await add("ValidatePlugin", [validate], () => plugins.validate(validate));

// The writes of requests/*.ts that take more than one request.
const flow = (options, variables) => options.mutationFn(variables);
await add("ReinstallPlugin", ["a@m", "user", false], () =>
	flow(reinstallPluginMutationOptions({ api }), {
		plugin_id: "a@m",
		scope: "user",
	}),
);
await add("ReinstallPlugin", ["a@m", "local", true], () =>
	flow(reinstallPluginMutationOptions({ api }), {
		plugin_id: "a@m",
		scope: "local",
		keep_data: true,
	}),
);
const installed = [
	{
		id: "a@m",
		scopes: [{ scope: "user" }, { scope: "project" }, { scope: "user" }],
	},
	{ id: "b@m", scopes: [{ scope: "user" }] },
	{ id: "c@m", scopes: [] },
];
await add("UninstallPlugins", [installed], () =>
	flow(bulkUninstallPluginsMutationOptions({ api }), installed),
);
for (const names of [undefined, ["b", "a"], []]) {
	await add(
		"RepairSkillsNamed",
		[
			{ scope: "project", project_root: "/p", dry_run: false },
			names ?? null,
		],
		() =>
			flow(repairSkillsMutationOptions({ api }), {
				scope: "project",
				projectRoot: "/p",
				names,
				dryRun: false,
			}),
	);
}

const missed = Object.entries(raw)
	.flatMap(([group, methods]) =>
		Object.keys(methods).map((name) => group + "." + name),
	)
	.filter((name) => !called.has(name));
if (missed.length > 0)
	throw new Error("api.ts methods without a case: " + missed.join(", "));

process.stdout.write(
	"[\n" + cases.map((c) => JSON.stringify(c)).join(",\n") + "\n]\n",
);
