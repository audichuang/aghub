// Records what the React app's search (Fuse) answers, for search_test.go.
// Run: node search.mjs <path to fuse.js/dist/fuse.mjs>
import { writeFileSync } from "node:fs";

const { default: Fuse } = await import(process.argv[2]);

const names = [
	"github",
	"git",
	"gitlab-enterprise",
	"filesystem",
	"file system server",
	"memory",
	"sequential-thinking",
	"postgres",
	"sqlite",
	"Figma Dev Mode MCP",
	"context7",
	"playwright",
	"browser-tools",
	"搜尋伺服器",
	"公司內部知識庫 搜尋",
	"🚀 rocket",
	"a-very-long-server-name-that-goes-past-thirty-two-characters-and-more",
];
const agents = ["claude", "codex", "cursor"];
const groups = names.map((name, i) => ({
	mergeKey: String(i),
	items: [
		{
			name,
			source: i % 4 === 3 ? undefined : i % 2 ? "project" : "global",
			agent: agents[i % 3],
		},
		...(i % 5 === 0
			? [
					{
						name: `${name} copy`,
						source: "global",
						agent: agents[(i + 1) % 3],
					},
				]
			: []),
	],
}));
const queries = [
	"g",
	"git",
	"gthub",
	"github",
	"GITHUB",
	"file",
	"filesystm",
	"system file",
	"mem",
	"sql",
	"claude",
	"codx",
	"global",
	"project",
	"copy",
	"mcp",
	"搜尋",
	"知識",
	"🚀",
	"zzzz",
	"  git ",
	"a-very-long-server-name-that-goes-past-thirty-two",
	"sequential-thinking-server-with-a-long-query-string-here",
];
const fuse = new Fuse(groups, {
	keys: [
		{ name: "items.name", weight: 2 },
		{ name: "items.source", weight: 1 },
		{ name: "items.agent", weight: 1 },
	],
	threshold: 0.4,
	includeScore: true,
});
const want = queries.map((query) => ({
	query,
	keys: fuse.search(query).map((r) => r.item.mergeKey),
}));
writeFileSync(
	new URL("search.json", import.meta.url),
	`${JSON.stringify({ groups, want }, null, "\t")}\n`,
);
