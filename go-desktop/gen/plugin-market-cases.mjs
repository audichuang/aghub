// Renders the plugin market components themselves, with React, HeroUI and the
// queries replaced by stubs, and reads what they would draw off the element tree.
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { load } from "./load.mjs";

const jsx = (type, props, key) => ({ type, props, key });
// Any imported component or helper: it only has to be recognisable.
const tag = (name) =>
	new Proxy(function () {}, {
		get: (_, key) =>
			key === "$name" ? name : tag(name + "." + String(key)),
	});

// Every element of a tree, table rows included.
function* walk(node, rows) {
	if (Array.isArray(node)) for (const child of node) yield* walk(child, rows);
	else if (node?.props) {
		yield node;
		const { children, items } = node.props;
		if (typeof children !== "function") yield* walk(children, rows);
		else if (items) yield* walk(items.map(children), rows);
	}
}
const named = (tree, name) =>
	[...walk(tree)].filter((e) => e.type?.$name === name);

export async function cases(desktop, record) {
	const ts = createRequire(path.join(desktop, "package.json"))("typescript");
	const grouping = await load(
		desktop,
		"src/lib/group-plugins-by-marketplace.ts",
	);

	// State cells in declaration order; a test fills the ones it sets.
	let states = [];
	let modules = {};
	const react = {
		useState: (initial) => [
			states.length
				? states.shift()
				: typeof initial === "function"
					? initial()
					: initial,
			() => {},
		],
		useMemo: (f) => f(),
		useDeferredValue: (v) => v,
	};
	const fixed = {
		react,
		"react/jsx-runtime": { jsx, jsxs: jsx, Fragment: "Fragment" },
		"react-i18next": {
			useTranslation: () => ({
				t: (key, options) => ({ key, ...options }),
				i18n: { language: "en" },
			}),
		},
		"../../lib/group-plugins-by-marketplace": grouping,
	};
	const component = (file) => {
		const code = ts.transpileModule(
			readFileSync(path.join(desktop, "src/components", file), "utf8"),
			{
				compilerOptions: {
					module: ts.ModuleKind.CommonJS,
					jsx: ts.JsxEmit.ReactJSX,
					target: ts.ScriptTarget.ES2022,
				},
			},
		).outputText;
		const exports = {};
		new Function("require", "exports", code)(
			(spec) =>
				modules[spec] ??
				fixed[spec] ??
				new Proxy(
					{},
					{ get: (_, k) => (k === "__esModule" ? true : tag(k)) },
				),
			exports,
		);
		return exports;
	};

	let seed = 11;
	const pick = (list) => {
		seed = (seed * 48271) % 2147483647;
		return list[seed % list.length];
	};
	const some = (n, make) => Array.from({ length: n }, (_, i) => make(i));
	const words = ["", "a", "B", "ab", "Zed", "éclair", "_x", "中文", "a-b"];
	const markets = ["", "claude-plugins-official", "beta", "Alpha", "zed"];
	const urls = [
		"",
		"https://github.com/o/r",
		"https://github.com/o/r.git/",
		"https://github.com/anthropics/x/tree/main/p",
		"http://example.com/a/b",
		"https://gitlab.com/o/r",
		"github.com/Only",
		"/tree/x",
	];
	const scopes = ["global", "project", "local"];
	const plugin = (i) => ({
		id: "p" + i,
		name: pick(words) + pick(words),
		description: pick(words) + " " + pick(words),
		category: pick([undefined, "", "other", "lsp", "Testing", "aPI"]),
		installs: pick([0, 1, 5, 5, 900]),
		marketplace: pick(markets),
		github_url: pick(urls),
		installed_scopes: scopes.filter(() => pick([true, false])),
	});

	const table = component("plugin-market/market-table.tsx");
	// Where JavaScript's full case mapping differs from Go's per-rune one.
	const special = [
		["istanbul", "\u0130"],
		["\u039f\u0394\u039f\u03a3", "\u03bf\u03b4\u03bf\u03c2"],
	];

	for (let i = 0; i < 150 + special.length; i++) {
		const fixedCase = special[i - 150];
		const plugins = fixedCase
			? [{ ...plugin(0), name: fixedCase[0], category: "\u00dfa" }]
			: some(pick([0, 1, 3, 6]), plugin);
		const query =
			fixedCase?.[1] ??
			pick(["", "", " ", "a", " AB ", "é", "中", "zed", "nothing"]);
		const category = fixedCase
			? null
			: pick([null, null, "other", "lsp", "Testing"]);
		const transient = some(pick([0, 1, 2]), () =>
			pick([...plugins, plugin(90), plugin(91)]),
		);
		const installed = plugins
			.filter(() => pick([true, false, i % 5 === 0]))
			.map((p) => p.id);
		const marks = Object.fromEntries(
			plugins.map((p) => [
				p.id,
				pick([undefined, "installing", "installed"]),
			]),
		);
		const scope = pick(scopes);

		modules = {
			"./plugin-market/market-table": {
				PluginMarketTable: tag("Table"),
			},
			"../hooks/use-plugin-install-state": {
				usePluginInstallState: () => ({
					installStateById: {},
					transientPluginsById: Object.fromEntries(
						transient.map((p) => [p.id, p]),
					),
				}),
			},
			"@tanstack/react-query": {
				useQueryClient: () => ({}),
				useMutation: () => ({}),
				useQuery: (o) =>
					o.market ? { data: plugins } : { data: undefined },
			},
			"../requests/plugins": {
				pluginMarketQueryOptions: () => ({ market: true }),
				pluginListQueryOptions: () => ({}),
				installPluginMutationOptions: () => ({}),
			},
			"../hooks/use-api": { useApi: () => ({}) },
		};
		states = [query, category, "plugins"];
		const dialog = component("plugin-market-dialog.tsx").PluginMarketDialog(
			{ isOpen: true, installScope: scope },
		);
		const [{ props }] = named(dialog, "Table");
		// The dialog's transient rows are unique by id, as Go's are.
		const unique = Object.values(
			Object.fromEntries(transient.map((p) => [p.id, p])),
		);
		record(
			"plugin-market.filter",
			[plugins, query, category, unique],
			() => ({ out: props.plugins.map((p) => p.id) }),
		);
		record("plugin-market.categories", [plugins], () => ({
			out: named(dialog, "ListBox.Item")
				.slice(1)
				.map((e) => ({ id: e.key, ...e.props.children })),
		}));
		const installedCount = [...walk(dialog)]
			.map((e) => e.props.children)
			.find((c) => c?.key === "installedPluginsCount").count;
		record("plugin-market.installedCount", [plugins, scope], () => ({
			out: installedCount,
		}));

		modules = {};
		const manual = pick([null, null, [], ["beta"]]);
		const selected = [...plugins, plugin(92)]
			.filter(() => pick([true, false]))
			.map((p) => p.id);
		let chosen = [];
		states = [new Set(selected), manual && new Set(manual)];
		const drawn = table.PluginMarketTable({
			plugins: props.plugins,
			installedById: new Map(installed.map((id) => [id, {}])),
			searchQuery: query,
			installStates: marks,
			onInstallMany: (ids) => chosen.push(ids),
		});
		if (props.plugins.length === 0) continue;
		const [accordion] = named(drawn, "Accordion");
		record("plugin-market.groups", [props.plugins], () => ({
			out: named(drawn, "Accordion.Item").map((item) => {
				const inside = [...walk(item)];
				const [label] = inside.filter(
					(e) =>
						e.type === "span" &&
						e.props.className.includes("flex-1"),
				);
				return {
					key: item.key,
					label: label.props.children,
					isGithub: inside.some((e) => e.type === "svg"),
					items: inside
						.filter((e) => e.props.entry)
						.map((e) => e.props.entry.id),
				};
			}),
		}));
		record(
			"plugin-market.expanded",
			[props.plugins, query, manual, installed],
			() => ({ out: [...accordion.props.expandedKeys] }),
		);
		// The footer's two buttons: install selected, then install all.
		const buttons = named(drawn, "Button");
		for (const b of buttons) b.props.onPress();
		const [some_ = [], all = []] = chosen;
		record(
			"plugin-market.installable",
			[props.plugins, installed, marks, selected],
			() => ({ out: { all, selected: some_ } }),
		);
	}

	const sources = [
		{ kind: "github", repo: "o/r" },
		...[
			"https://github.com/o/r",
			"https://github.com/o/r.git",
			"https://github.com/o/r/",
			"http://github.com/o/r",
			"https://github.com/o/r/tree/main",
			"git@github.com:o/r.git",
		].map((url) => ({ kind: "git", url })),
		{ kind: "url", url: "https://github.com/o/r" },
		{ kind: "local", path: "/tmp/m" },
	];
	for (const name of ["mine", "claude-plugins-official"]) {
		for (const source of sources) {
			let target;
			modules = {
				"@tanstack/react-query": {
					useQueryClient: () => ({}),
					useMutation: () => ({}),
					useQuery: () => ({
						data: {
							marketplaces: [
								{ name, source, install_location: "" },
							],
						},
					}),
				},
				"../../requests/plugins": {
					marketplaceListQueryOptions: () => ({}),
					addMarketplaceMutationOptions: () => ({}),
					removeMarketplaceMutationOptions: () => ({}),
				},
				"../../hooks/use-api": { useApi: () => ({}) },
				"@tauri-apps/plugin-opener": {
					openUrl: (url) => (target = url),
					revealItemInDir: (p) => (target = p),
				},
				"@lobehub/icons-static-svg/icons/claudecode-color.svg?raw": {
					__esModule: true,
					default: "claude",
				},
				"@lobehub/icons-static-svg/icons/github.svg?raw": {
					__esModule: true,
					default: "github",
				},
			};
			const panel = component("plugin-market/marketplaces-panel.tsx");
			const drawn = panel.MarketplacesPanel({
				enabled: true,
				installScope: "global",
			});
			const link = [...walk(drawn)].find(
				(e) => e.type?.name === "SourceLink",
			);
			const shown = link.type(link.props);
			const inside = [...walk(shown)];
			shown.props.onClick({ preventDefault() {} });
			const icon =
				inside.find((e) => e.props.svg)?.props.svg ??
				(inside.some((e) => e.type?.$name === "GlobeAltIcon")
					? "globe"
					: "folder");
			const text = inside.find((e) => e.type === "span").props.children;
			record("plugin-market.sourceLink", [name, source], () => ({
				out: { Icon: icon, Text: text, Target: target },
			}));
			record("plugin-market.protected", [name], () => ({
				out: named(drawn, "Button").every(
					(b) => !b.props.className?.includes("text-danger"),
				),
			}));
		}
	}
}
