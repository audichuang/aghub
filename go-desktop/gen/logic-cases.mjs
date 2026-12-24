// What the tests of src/lib leave out, mostly the places where Go and
// JavaScript read the same input differently.
export async function cases(real, record, encode) {
	// shown: how the arguments are written when they are not what was passed.
	const run = (name, args, shown = args) => {
		const [module, fn] = name.split(".");
		const file = Object.keys(real).find(
			(k) => k.split("/").at(-1) === module,
		);
		let out;
		try {
			out = real[file][fn](...args);
		} catch (error) {
			record(name, shown, () => ({ throws: error.message }));
			return;
		}
		record(name, shown, () => ({ out: encode(out) }));
	};

	const scopes = (global, project) => ({ global, project });
	const agent = (id, global, project) => ({
		id,
		display_name: id.toUpperCase(),
		capabilities: {
			mcp: {
				scopes: scopes(global, project),
				stdio: global,
				remote: project,
			},
			skills: {
				scopes: scopes(global, project),
				mutable_global: global,
				mutable_project: project,
			},
			sub_agents: { scopes: scopes(global, project) },
		},
	});
	for (const [g, p] of [
		[true, false],
		[false, true],
		[false, false],
	]) {
		const a = agent("a", g, p);
		for (const fn of ["supportsMcp", "supportsSkill", "supportsSubAgent"])
			run("agent-capabilities." + fn, [a]);
		for (const scope of ["global", "project"]) {
			for (const fn of [
				"supportsMcpScope",
				"supportsSkillScope",
				"supportsSkillMutation",
				"supportsSubAgentScope",
			]) {
				run("agent-capabilities." + fn, [a, scope]);
			}
		}
		for (const type of ["stdio", "sse"])
			run("agent-capabilities.supportsMcpTransport", [a, { type }]);
	}

	const t = (key, options) =>
		options?.count === undefined ? key : key + ":" + options.count;
	const failure = (name, error) => ({
		name,
		success: false,
		...(error ? { error } : {}),
	});
	for (const [
		failures,
		updated,
		unconfirmed,
		definiteFailureCount,
		failureDescription,
	] of [
		[[], 3, false, 0],
		[[], 2, true, 0, "Request timed out"],
		[[], 0, true, 0],
		[[failure("a")], 1, false, 0],
		[[failure("a", "no"), failure("b")], 0, false, 2, "refused"],
		[[], 0, false, 1, "refused"],
	]) {
		const outcome = {
			results: [],
			failures,
			updated,
			unconfirmed,
			definiteFailureCount,
			failureDescription,
		};
		run(
			"apply-all-outcome.applyAllToast",
			[outcome, t],
			[JSON.parse(JSON.stringify(outcome))],
		);
	}

	// Long enough that the divisors and every edge of the CJK blocks show.
	for (const text of ["技".repeat(100), "a".repeat(475), "技a".repeat(300)])
		run("skill-context-cost.estimateTokens", [text]);
	for (const code of [
		0x2fff, 0x3000, 0x30ff, 0x3100, 0x33ff, 0x3400, 0x4dbf, 0x4dc0, 0x4dff,
		0x4e00, 0x9fff, 0xa000, 0xf8ff, 0xf900, 0xfaff, 0xfb00, 0xfeff, 0xff00,
		0xffef, 0xfff0, 0x20000,
	]) {
		run("skill-context-cost.estimateTokens", [
			String.fromCodePoint(code).repeat(100),
		]);
	}

	const ref = (source, name) => ({ source, name });
	run("installed-set.buildInstalledSet", [
		[
			ref("github/o/r", "b"),
			ref("o/r", "b"),
			ref("github.com/o/r", "a"),
			ref("github/github/r", "c"),
		],
	]);
	for (const error of [
		undefined,
		"kind",
		["kind"],
		{},
		{ message: "m" },
		{ kind: null, hint: "h" },
		{ kind: "deployFailed", message: "m", stderr: "s" },
	]) {
		run("remote-errors.asRemotePayload", [error]);
	}
	for (const pair of [
		[["a"], ["b"]],
		[[], ["b"]],
		[null, []],
	])
		run("disabled-agents.resolveLegacyDisabledAgents", pair);
	const listed = ["a", "b", "c"].map((name) => ({
		name,
		skillPath: name + "/SKILL.md",
	}));
	for (const selected of [[], ["gone/SKILL.md", "c/SKILL.md"]])
		run("source-skill-selection.selectedSkills", [
			listed,
			new Set(selected),
		]);

	const items = Array.from({ length: 5 }, (_, i) => ({
		name: "s" + i,
		...(i % 2 ? { agent: "claude" } : { error: "boom" }),
	}));
	run("bulk-errors.bulkFailureItemsLabel", [items]);

	for (const port of [
		"",
		" 22 ",
		"0x16",
		"0b11",
		"1e3",
		"80.0",
		"+80",
		"-1",
		"65536",
		"abc",
		"1_000",
		"Infinity",
		".5e1",
		"8.5",
	]) {
		const form = {
			label: "\u3000x\ufeff",
			sshTarget: "h",
			user: " u ",
			port,
			remoteAghubPath: "",
		};
		run("connection-form.validateConnectionForm", [form]);
		if (port === "" || Number.isInteger(Number(port)))
			run("connection-form.formToConnection", [form]);
	}

	const b64 = (v) =>
		Buffer.from(typeof v === "string" ? v : JSON.stringify(v)).toString(
			"base64url",
		);
	const mcp = (payload) => "aghub://import?type=mcp&payload=" + payload;
	for (const url of [
		"aghub:import?type=skill&source=a&name=b",
		"aghub:/import?type=skill&source=a&name=b",
		"aghub:///import?type=skill&source=a&name=b",
		"AGHUB://import?type=skill&source=a&name=b",
		"aghub://IMPORT?type=skill&source=a&name=b",
		"  aghub://import?type=skill&source=+a+&name=%E4%B8%AD&title=%zz#frag",
		"aghub://user@import:12?type=skill&source=a&name=b&name=c",
		"aghub://import/?type=skill&source=a&name=b",
		"aghub://im port?type=skill",
		"aghub://import:x?type=skill",
		"not a url",
		"import?type=skill",
		"https://import?type=skill&source=a&name=b",
		mcp(
			b64({
				name: "n",
				transport: { type: "stdio", command: "c" },
				timeout: 1.5,
			}),
		),
		mcp(
			b64(
				"\ufeff" +
					JSON.stringify({
						name: "n",
						transport: { type: "sse", url: "u", headers: null },
					}),
			),
		),
		mcp(
			b64({
				name: "n",
				transport: { type: "stdio", command: "c", args: null },
			}),
		),
		mcp(
			b64({
				name: "n",
				transport: {
					type: "stdio",
					command: "c",
					args: [],
					env: { A: "1" },
				},
			}),
		),
		mcp(
			b64({
				name: "n",
				transport: { type: "stdio", command: "c", env: { A: 1 } },
			}),
		),
		mcp(
			b64({
				name: "n",
				transport: { type: "streamable_http", url: "u" },
				timeout: null,
			}),
		),
		mcp(b64("[1]")),
		mcp("%%%"),
		// What is passed on must be what the link has, not a typed copy of it.
		mcp(b64({ name: "n", transport: { type: "stdio", command: "c" } })),
		mcp(
			b64({
				name: "n",
				transport: {
					type: "stdio",
					command: "c",
					args: [],
					timeout: 1.5,
					extra: { a: [1, null] },
				},
				timeout: 2.5,
			}),
		),
		mcp(
			b64({
				name: "n",
				transport: {
					type: "stdio",
					command: "c",
					env: "",
					timeout: "soon",
				},
			}),
		),
		mcp(
			b64({
				name: "n",
				transport: { type: "stdio", command: "c", env: ["a"] },
			}),
		),
		mcp(
			b64({
				name: "n",
				transport: { type: "stdio", command: "c", env: [1] },
			}),
		),
		mcp(
			b64({
				name: "n",
				transport: { type: "sse", url: "u", headers: 0, command: 7 },
			}),
		),
		mcp(
			b64({
				name: "n",
				transport: { type: "sse", url: "u", headers: true },
			}),
		),
		mcp(b64({ name: "n", transport: ["stdio"] })),
		"aghub://a:b:1/x",
		"aghub://[x]/?type=skill",
		"aghub://imp%6Frt?type=skill&source=a&name=b",
	]) {
		run("deep-link.parseDeepLink", [url]);
	}

	for (const value of [
		"ß",
		"ﬁx",
		"İSTANBUL",
		"ǆA",
		"aΟΔΟΣ",
		"ΟΔΟΣ",
		"𐐨BC",
		"ŉa",
	]) {
		run("mcp-utils.capitalize", [value]);
	}

	const sidebar = real["lib/sidebar-navigation"];
	for (const items of [
		undefined,
		[],
		[
			{ id: "plugins", visible: false },
			{ id: "nope", visible: true },
			{ id: "plugins", visible: true },
			{ id: "mcp" },
		],
	]) {
		record(
			"sidebar-navigation.resolveSidebarItems",
			encode([items ?? null]),
			() => ({
				// The icon is drawing.
				out: encode(
					sidebar
						.resolveSidebarItems(items)
						.map(({ icon, ...item }) => item),
				),
			}),
		);
	}

	const identity = (key) => key;
	for (const value of [
		"",
		"  ",
		"http://a",
		"https://a.b/c?d",
		" https://a ",
		"http:a",
		"http:///x",
		"http:\\\\x",
		"http://",
		"http://a b",
		"http://a:99999",
		"http://a:80",
		"http://[::1]:8",
		"http://u:p@h",
		"ftp://x",
		"localhost:8080",
		"example.com",
		"//x",
		"foo:",
		"http://%41",
		"http://1.2.3.999",
		"http://1.2.3.4",
		"http://1.2.3.4.",
		"http://1.2.3.4.5",
		"http://999",
		"http://4294967295",
		"http://4294967296",
		"http://127.1",
		"http://0x7f.1",
		"http://0x",
		"http://09",
		"http://1.2.08",
		"http://a.09",
		"http://1.a",
		"http://a.0x1g",
		"http://256.1.1.1",
		"http://1..2",
		"http://.1",
		"http://a..",
		"http://[::1]",
		"http://[zz]",
		"http://[::1",
		"http://[::1]a",
		"http://[1.2.3.4]",
		"http://[fe80::1%25en0]",
		"http://a:b:1",
		"http://a%2Fb",
		"http://a%20b",
		"http://a%zz",
		"http://%ff",
		"http://a\u0001b",
		"http://a\u007fb",
		"http://a[",
		"http://u@",
		"http://:80",
		"ftp://999.999.999.999",
		"ws://a b",
		"wss://a:443",
		"ftp://ok:21",
	]) {
		run("form-utils.validateHttpUrl", [value, identity], [value]);
	}
	for (const value of [
		"",
		" ",
		"0",
		"00",
		"1",
		"007",
		" 1",
		"1.5",
		"-1",
		"１",
		"99999999999999999999",
	]) {
		run("form-utils.validatePositiveInteger", [value, identity], [value]);
	}
	const pairs = [
		["a", "1"],
		[" a ", "2"],
		["", ""],
		["", "x"],
		["b", " "],
		["c", "3"],
	].map(([key, value]) => ({ key, value }));
	run("form-utils.validateKeyPairs", [identity, pairs], [pairs]);

	run("git-token-forwarding.encodeGitTokensHeader", [
		{
			"https://h/<a&b>/中": {
				token: "t\u2028",
				origin: { scheme: "https", host: "h", port: null },
			},
		},
	]);

	for (const input of [
		'a "b c" d',
		"a\\ b",
		'"a\\"b" "c\\\\" "d\\e"',
		"'x\\'",
		'""',
		"'' x",
		"a\u3000b\ufeffc\u0085d",
		'un"closed',
		"中 文",
		"emoji 😀",
	]) {
		run("mcp-utils.parseArgs", [input]);
	}
	run("mcp-utils.formatArgs", [
		["", "a b", 'it\'s \\ "q"', 'say "x"', "plain", "a\u0085b", "a\u00a0b"],
	]);
	for (const value of ["", "stdio", "SSE", "éCOLE"]) {
		run("mcp-utils.capitalize", [value]);
		run("utils.formatAgentName", [value]);
	}

	const rows = [
		{ id: "1", key: "Z", value: "<1>" },
		{ id: "2", key: "a", value: "2" },
	];
	for (const type of ["stdio", "sse", "streamable_http"]) {
		for (const timeout of ["", "30", " 7s", "x", "-2"]) {
			run("mcp-utils.buildTransportFromForm", [
				type,
				{
					command: " npx ",
					args: "-y 'a b'",
					envVars: rows,
					url: " u ",
					httpHeaders: [],
					timeout,
				},
			]);
		}
	}
	const transports = [
		{
			type: "stdio",
			command: "npx",
			args: ["b", "a", "B"],
			env: { b: "2", A: "1", a: "\u2028\u001f<" },
			timeout: null,
		},
		{ type: "stdio", command: 'c "q"', args: [], env: null, timeout: 30 },
		{
			type: "stdio",
			command: "中",
			args: ["😀", "\uffff"],
			env: {},
			timeout: 0,
		},
		{ type: "sse", url: "https://x?a=1&b=2", headers: null, timeout: null },
		{
			type: "streamable_http",
			url: "u",
			headers: { Z: "z", Authorization: "Bearer t" },
			timeout: 5,
		},
		{ type: "streamable_http", url: "u", headers: {}, timeout: null },
	];
	for (const transport of transports) {
		run("utils.getMcpMergeKey", [transport]);
		run("mcp-utils.toMcpImportServerConfig", [transport]);
		run("mcp-utils.serializeMcpImportJson", ['my "srv"', transport]);
	}
	for (const sub of [
		{ name: "a", description: null, instruction: "i\n" },
		{ name: "中", description: "d" },
	]) {
		run("utils.getSubAgentMergeKey", [sub]);
	}

	const all = [{ id: "claude" }, { id: "codex" }, { id: "cursor" }];
	run("utils.sortAgents", [
		["zeta", "cursor", "Alpha", "claude", "beta", "codex"],
		all,
	]);
	run("utils.sortAgentObjects", [
		[
			{ agent: "zz" },
			{ agent: null },
			{ agent: "codex" },
			{},
			{ agent: "claude" },
		],
		all,
	]);
	run("utils.filterItemsByAgentIds", [
		[{ agent: "claude" }, { agent: "x" }, {}],
		new Set(["claude"]),
	]);

	const names = [
		"beta",
		"Alpha",
		"alpha",
		"中文",
		"abc",
		"a-b",
		"a_b",
		"a b",
		"ab",
		"10",
		"2",
		"Éclair",
		"eclair",
		"zeta",
		"ㄅ",
		"龍",
	];
	run("coverage-matrix.groupResourcesByName", [
		names.map((name) => ({ name, agent: "claude" })),
		["claude"],
	]);
	run("skill-tags.allTags", [{ x: names }]);

	const items2 = [["mcp"], []];
	for (const sidebar of [
		undefined,
		[],
		[
			{ id: "skills", visible: false },
			{ id: "gone", visible: true },
			{ id: "skills", visible: true },
			{ id: "mcp" },
			{ id: "plugins", visible: "no" },
		],
	]) {
		run("sidebar-navigation.normalizeSidebarItems", [sidebar]);
		run("sidebar-navigation.getDefaultSidebarHref", [sidebar]);
	}
	run("sidebar-navigation.getDefaultSidebarHref", [
		[
			"mcp",
			"inferenceProviders",
			"skills",
			"coverage",
			"skillsSh",
			"subAgents",
			"plugins",
		].map((id) => ({ id, visible: false })),
	]);
	for (const [path, href] of [
		["/mcp", "/mcp"],
		["/mcp/x", "/mcp"],
		["/mcpx", "/mcp"],
	])
		run("sidebar-navigation.isSidebarHrefActive", [path, href]);

	for (const version of [
		"",
		"latest",
		"v1",
		"#abc",
		"0123abc",
		"0123ABCDEF",
		"1.2.3",
		"1.2.3-rc.1",
		"1.2",
		"main",
	]) {
		run("plugin-version.formatPluginVersion", [version]);
	}
	for (const raw of ["", "  ", " a ", "\u3000b\ufeff"])
		run("skill-tags.normalizeTag", [raw]);
	run("key-pair-utils.keyPairToObject", [
		[...rows, { id: "3", key: "a", value: "3" }],
	]);
	const leaf = (name, children = []) => ({ name, children });
	for (const tree of [
		leaf("r"),
		leaf("r", [leaf("SKILL.md")]),
		leaf("r", [leaf("SKILL.md", [leaf("x")])]),
		leaf("r", [leaf("a", [leaf("b"), leaf("c")]), leaf("SKILL.md")]),
	]) {
		run("skill-detail-helpers.hasSupplementarySkillFiles", [tree]);
		run("skill-detail-helpers.countTreeNodes", [tree]);
	}
	const copy = (agent, source, source_path, canonical_path) => ({
		agent,
		source,
		source_path,
		canonical_path,
	});
	run("skill-detail-helpers.buildLocationGroups", [
		[
			copy("zed", "project", "/b", "/m"),
			copy("claude", "project", "/a"),
			copy("claude", "global", "/a"),
			copy("codex", "global", "/a"),
			copy("x", "global", "/A"),
			copy(null, "global", "/a"),
			copy("x", "global", null),
		],
		all,
	]);

	const plugins = [
		"a@z",
		"b@claude-plugins-official",
		"c",
		"d@Alpha",
		"e@z",
		"f@x@beta",
	].map((id) => ({ id }));
	for (const { id } of plugins)
		run("group-plugins-by-marketplace.pluginMarketplaceKey", [id]);
	const key = (p) =>
		real["lib/group-plugins-by-marketplace"].pluginMarketplaceKey(p.id);
	run(
		"group-plugins-by-marketplace.groupByMarketplace",
		[plugins, key, (p) => ({ label: key(p), isGithub: p.id > "c" })],
		[plugins],
	);

	// The two Fuse searches: which rows a query keeps.
	let seed = 7;
	const pick = (n) => (seed = (seed * 48271) % 2147483647) % n;
	const word = () =>
		Array.from({ length: 1 + pick(9) }, () => "abcde 中-"[pick(8)]).join(
			"",
		);
	for (let i = 0; i < 300; i++) {
		const query =
			i % 9 === 0 ? " " + word() + " " : word().slice(0, 1 + pick(6));
		const [name, description] = [
			word(),
			pick(4) ? word() + " " + word() + " " + word() : "",
		];
		const found = real["lib/skill-search"]
			.createSkillSearch([{ name, description }])
			.search(query);
		record("search.skill", [query, name, description], () => ({
			out: query.trim() === "" || found.length > 0,
		}));
		const rows = [
			{ name, source: "global", agent: word() },
			{ name: word() },
		];
		const group = [{ mergeKey: "k", items: rows }];
		const search = real["lib/mcp-search"].createMcpSearch(group);
		record("search.mcp", [query, rows], () => ({
			out: real["lib/mcp-search"].mcpGroupMatchesSearch(
				search,
				query,
				"k",
			),
		}));
	}

	for (const [path, ref] of [
		["a b/SKILL.md", "feat/x"],
		["SKILL.md", ""],
		["a//b", ""],
		["../a", ""],
	]) {
		for (const source of [
			"https://github.com/o/r",
			"https://GitHub.com:443/o/r.git/",
			"http://github.com/o/r",
			"https://github.com/o",
			"https://u@github.com/o/r",
			"https://github.com/o/r?x",
			"https://github.com:8/o/r",
			"github.com/o/r",
		]) {
			run("source-skill-url.sourceSkillUrl", [source, path, ref]);
		}
	}
	for (const last of [
		"",
		"2026-01-02T03:04:05Z",
		"2026-01-02T03:04:05.123456+08:00",
		"soon",
	]) {
		run("use-last-skill-check.backgroundUpdateNews", [
			{ updateAvailable: 2, finishedAt: last },
			null,
		]);
	}
}
