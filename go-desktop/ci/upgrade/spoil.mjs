// node spoil.mjs <latest.json> <out>: the feed with one bit of every signature
// changed.
import { readFileSync, writeFileSync } from "node:fs";

const feed = JSON.parse(readFileSync(process.argv[2], "utf8"));
for (const platform of Object.values(feed.platforms)) {
	const lines = atob(platform.signature).split("\n");
	const raw = Buffer.from(lines[1], "base64");
	raw[40] ^= 1;
	lines[1] = raw.toString("base64");
	platform.signature = btoa(lines.join("\n"));
}
writeFileSync(process.argv[3], JSON.stringify(feed));
