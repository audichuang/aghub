// Records what the React app's own search, cost and ordering code answer, for
// the Go ports to be compared with.
//
//   node gen/vectors.mjs <crates/desktop with node_modules> > internal/app/testdata/vectors.golden
import { createRequire } from "node:module";
import path from "node:path";
import { pathToFileURL } from "node:url";

const desktop = path.resolve(process.argv[2] ?? "../crates/desktop");
const require = createRequire(path.join(desktop, "package.json"));
const Fuse = require("fuse.js").default ?? require("fuse.js");
const { estimateSkillContextCost } = await import(
	pathToFileURL(path.join(desktop, "src/lib/skill-context-cost.ts")).href
);

// A fixed seed, so a rerun writes the same file.
let seed = 1;
const random = (n) => {
	seed = (seed * 48271) % 2147483647;
	return seed % n;
};
const units = [..."abcde pdf-doc_X 技能文件中ñé😀.()"];
const word = (max) =>
	Array.from({ length: random(max) }, () => units[random(units.length)]).join(
		"",
	);
const texts = [
	"pdf",
	"docx",
	"skill-creator",
	"Use this skill whenever the user wants to do anything with PDF files",
	"建立、讀取、編輯 Word 文件（.docx）時使用",
	"   ",
	"",
];
const edit = (s) => {
	const c = [...s];
	for (let i = random(3); i >= 0; i--)
		c.splice(random(c.length + 1), random(2), units[random(units.length)]);
	return c.join("");
};

const search = [];
for (let i = 0; i < 4000; i++) {
	const text = i % 2 ? texts[random(texts.length)] : word(90);
	const chars = [...text];
	const from = random(chars.length + 1);
	// Mostly near misses of a piece of the text, a few long enough to chunk.
	let query =
		i % 3 === 0
			? word(8)
			: edit(
					chars
						.slice(from, from + 1 + random(i % 50 === 1 ? 70 : 12))
						.join(""),
				);
	// A half surrogate pair does not survive JSON.
	query = query.toWellFormed();
	if (!query) continue;
	const fuse = new Fuse([{ text }], { keys: ["text"], threshold: 0.4 });
	search.push([query, text, fuse.search(query).length > 0]);
}

const cost = [1, 3, 40, 200].map((count) => {
	const skills = Array.from({ length: count }, (_, i) => ({
		name: `s${i % (count - (count > 2 ? 1 : 0))}`,
		description: word(i % 7 === 0 ? 4000 : 200).toWellFormed(),
	}));
	const c = estimateSkillContextCost(skills);
	return {
		skills,
		chars: c.totalChars,
		tokens: c.totalTokens,
		demoted: c.minDemotedSkills,
	};
});

const names = [
	"zeta",
	"Alpha",
	"alpha",
	"_x",
	"-x",
	".x",
	"a-b",
	"a_b",
	"ab",
	"a b",
	"a10",
	"a9",
	"owner/repo",
	"owner-x/repo",
	"技能",
	"文件",
	"ébène",
	"ebene",
];
const sorted = [...names].sort((a, b) => a.localeCompare(b, "en"));

console.log(JSON.stringify({ search, cost, names, sorted }));
