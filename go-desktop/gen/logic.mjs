// Records what the TypeScript of src/lib answers, for internal/logic to
// reproduce: every call its own *.test.ts files make, and the cases below for
// what they leave out.
//
//   node gen/logic.mjs <crates/desktop with node_modules> 3> internal/logic/testdata/vectors.golden >/dev/null
//
// The answers go to descriptor 3: the test files print their own results on 1.
import { readdirSync, realpathSync, writeSync } from "node:fs";
import { registerHooks } from "node:module";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { load } from "./load.mjs";

// Real, as the URLs node resolves imports to are.
const desktop = realpathSync(process.argv[2]);
const lib = path.join(desktop, "src/lib");
const modules = [
	"lib/agent-capabilities",
	"lib/app-update",
	"lib/apply-all-outcome",
	"lib/batch-names",
	"lib/bulk-errors",
	"lib/connection-form",
	"lib/connection-logic",
	"lib/coverage-matrix",
	"lib/deep-link",
	"lib/form-utils",
	"lib/git-token-forwarding",
	"lib/group-agent-plan",
	"lib/mcp-utils",
	"lib/remote-errors",
	"lib/skill-agent-filter",
	"lib/skill-collision",
	"lib/skill-context-cost",
	"lib/skill-group-expansion",
	"lib/skill-group-status",
	"lib/skill-migration",
	"lib/skill-tags",
	"lib/skill-update-batches",
	"lib/skills-page-url",
	"lib/source-coordinate",
	"lib/skill-search",
	"lib/mcp-search",
	"lib/source-skill-selection",
	"lib/source-skill-url",
	"lib/utils",
	"lib/sidebar-navigation",
	"lib/plugin-version",
	"lib/preference-write",
	"lib/store/disabled-agents",
	"requests/delete-skill",
	"pages/skills-sh/installed-set",
	"pages/skills-sh/featured",
	"hooks/use-last-skill-check",
	"components/skill-detail-helpers",
	"lib/key-pair-utils",
	"lib/group-plugins-by-marketplace",
];

const records = new Map();
const SKIP = Symbol("unserializable");

function encode(value) {
	if (typeof value === "function") throw SKIP;
	if (typeof value === "number" && !Number.isFinite(value)) throw SKIP;
	if (value === undefined || value === null) return null;
	if (typeof value !== "object") return value;
	if (value instanceof Set || Array.isArray(value))
		return [...value].map(encode);
	if (value instanceof Map) return encode(Object.fromEntries(value));
	if (value instanceof Date) return value.toISOString();
	if (value instanceof Error) throw SKIP;
	return Object.fromEntries(
		Object.entries(value)
			.filter(([, v]) => v !== undefined)
			.map(([k, v]) => [k, encode(v)]),
	);
}

function record(fn, args, outcome) {
	try {
		const line = JSON.stringify({ fn, args: encode(args), ...outcome() });
		records.set(line, fn);
	} catch (error) {
		if (error !== SKIP) throw error;
	}
}

globalThis.__wrap =
	(fn, real) =>
	(...args) => {
		// Taken before the call, which may change what it is given.
		let before;
		try {
			before = encode(args);
		} catch {
			return real(...args);
		}
		let out;
		try {
			out = real(...args);
		} catch (error) {
			record(fn, before, () => ({ throws: error.message }));
			throw error;
		}
		if (!(out instanceof Promise))
			record(fn, before, () => ({ out: encode(out) }));
		return out;
	};

// A test file gets each module through a copy whose functions are recorded.
const functions = new Map();
const real = {};
for (const name of modules) {
	real[name] = await load(desktop, "src/" + name + ".ts");
	const url = pathToFileURL(path.join(desktop, "src", name + ".ts")).href;
	functions.set(url, {
		name: name.split("/").at(-1),
		exports: Object.keys(real[name]).filter(
			(k) => typeof real[name][k] === "function" && /^[a-z]/.test(k),
		),
	});
}
registerHooks({
	resolve(specifier, context, next) {
		const found = next(specifier, context);
		if (
			context.parentURL?.endsWith(".test.ts") &&
			functions.has(found.url)
		) {
			return { ...found, url: found.url + "?record", shortCircuit: true };
		}
		return found;
	},
	load(url, context, next) {
		if (!url.endsWith("?record")) return next(url, context);
		const target = url.slice(0, -"?record".length);
		const { name, exports } = functions.get(target);
		const from = JSON.stringify(target);
		const source = [
			`export * from ${from};`,
			`import * as real from ${from};`,
			...exports.map(
				(e) =>
					`export const ${e} = globalThis.__wrap("${name}.${e}", real.${e});`,
			),
		].join("\n");
		return { format: "module", source, shortCircuit: true };
	},
});

process.on("exit", (code) => {
	if (code !== 0) return;
	const lines = [...records.keys()].sort();
	writeSync(3, "[\n" + lines.join(",\n") + "\n]\n");
});

for (const dir of [
	"lib",
	"lib/store",
	"requests",
	"hooks",
	"pages/skills-sh",
]) {
	for (const file of readdirSync(path.join(desktop, "src", dir)).sort()) {
		const name = dir + "/" + file.replace(/\.test\.ts$/, "");
		if (file.endsWith(".test.ts") && modules.includes(name)) {
			await import(
				pathToFileURL(path.join(desktop, "src", dir, file)).href
			);
		}
	}
}
// Tests of one module's rules that live under another module's name.
for (const file of [
	"skill-delete-targets.test.ts",
	"skill-context-cost.test.ts",
]) {
	await import(pathToFileURL(path.join(lib, file)).href);
}

await import("./logic-cases.mjs").then((m) => m.cases(real, record, encode));
await import("./plugin-install-cases.mjs").then((m) =>
	m.cases(desktop, record),
);
await import("./plugin-market-cases.mjs").then((m) => m.cases(desktop, record));
