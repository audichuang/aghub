// Runs after the frontend build of the old app: adds driver.js to its page.
import { copyFileSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const page = "dist/index.html";
const html = readFileSync(page, "utf8");
if (!html.includes("</head>")) throw new Error(`${page} has no head`);
writeFileSync(
	page,
	html.replace("</head>", '<script src="/driver.js"></script></head>'),
);
copyFileSync(
	join(dirname(fileURLToPath(import.meta.url)), "driver.js"),
	"dist/driver.js",
);
