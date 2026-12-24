// Writes pinyin.txt, the readings pinyin-pro gives each Chinese character alone:
//   node gen-pinyin.mjs <directory with node_modules/pinyin-pro>
import { createRequire } from "node:module";
import { writeFileSync } from "node:fs";
import path from "node:path";

const require = createRequire(path.resolve(process.argv[2], "noop.js"));
const { pinyin } = require("pinyin-pro");

const bySyllable = new Map();
for (let code = 0x3400; code <= 0x9fff; code++) {
	const char = String.fromCodePoint(code);
	// As makeLatinNameSuggestion in pages/inference-providers.tsx.
	const latin = pinyin(char, { toneType: "none", type: "array" })
		.join("")
		.toLowerCase()
		.replace(/[^a-z]/g, "");
	if (latin) bySyllable.set(latin, (bySyllable.get(latin) ?? "") + char);
}
const lines = [...bySyllable].sort().map(([s, chars]) => s + " " + chars);
writeFileSync(new URL("pinyin.txt", import.meta.url), lines.join("\n") + "\n");
