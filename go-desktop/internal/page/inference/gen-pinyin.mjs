// Writes pinyin.txt (how pinyin-pro reads each character alone) and
// pinyin-words.txt (the words it reads together) from the React app's copy:
//   node gen-pinyin.mjs <directory with node_modules/pinyin-pro>
import { writeFileSync } from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";

const root = path.resolve(process.argv[2], "node_modules/pinyin-pro/dist");
const load = (file) => import(pathToFileURL(path.join(root, file)));
const { pinyin } = await load("index.mjs");
const { PatternsNormal } = await load("esm/data/patterns.mjs");

// As makeLatinNameSuggestion in pages/inference-providers.tsx.
const latin = (value) =>
	pinyin(value, { toneType: "none", type: "array" })
		.join("")
		.toLowerCase()
		.replace(/[^a-z]/g, "");

const write = (name, lines) =>
	writeFileSync(new URL(name, import.meta.url), lines.join("\n") + "\n");

// Every character past ASCII: besides Chinese, a few accented letters turn
// into plain ones.
const bySyllable = new Map();
for (let code = 0x80; code <= 0x3ffff; code++) {
	if (code >= 0xd800 && code <= 0xdfff) continue;
	const char = String.fromCodePoint(code);
	const reading = latin(char);
	if (reading)
		bySyllable.set(reading, (bySyllable.get(reading) ?? "") + char);
}
write(
	"pinyin.txt",
	[...bySyllable].sort().map(([s, chars]) => s + " " + chars),
);

// Priority 1 leaves the surnames out, as pinyin does by default. Of two entries
// for a word the likelier one wins, the later one when they are equally likely.
const words = new Map();
for (const p of PatternsNormal) {
	if (p.priority !== 1) continue;
	const old = words.get(p.zh);
	if (!old || p.probability >= old.probability) words.set(p.zh, p);
}
// A third column marks the number rules, which are less likely than a word.
write(
	"pinyin-words.txt",
	[...words.values()].map((p) => {
		const reading = p.pinyin
			.split(" ")
			.slice(0, p.length)
			.join("")
			.normalize("NFD")
			// Tone marks go; the diaeresis stays, so that "lü" drops its u-umlaut.
			.replace(/[\u0300\u0301\u0304\u030c]/g, "")
			.normalize("NFC")
			.replace(/[^a-z]/g, "");
		return p.zh + " " + reading + (p.probability < 1e-8 ? " rule" : "");
	}),
);
