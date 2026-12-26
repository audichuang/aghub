// Screenshots gallery.tsx, built into ./dist, one PNG per sheet and theme, and
// writes the theme's computed colors to tokens.json. No server: the browser's
// requests are answered from dist.
//
//   PLAYWRIGHT=<dir of playwright-core> node shoot.mjs <outdir>
import { readFile, writeFile, mkdir } from "node:fs/promises";
import { createRequire } from "node:module";
import path from "node:path";

const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT ?? "playwright-core");
const out = path.resolve(process.argv[2]);
const dist = path.join(import.meta.dirname, "dist");
const types = {
	".js": "text/javascript",
	".css": "text/css",
	".html": "text/html",
};
export const sheets = [
	"buttons",
	"fields",
	"choices",
	"selects",
	"tabs",
	"display",
	"alerts",
	"form",
	"disclosure",
	"modal",
	"confirm",
	"pending",
	"menu",
	"select-open",
	"tooltip",
	"toasts",
	"toast",
	"toast-action",
	"toast-lines",
	"toast-error",
	"patterns",
	"extras",
	"menu-sections",
	"menu-add",
	"select-action",
	"accordions",
	"lists",
	"select-search",
	"select-none",
	"select-loading",
	"select-narrow",
	"confirm-warning",
];

await mkdir(out, { recursive: true });
const browser = await chromium.launch();
try {
	const page = await browser.newPage({
		viewport: { width: 880, height: 560 },
		reducedMotion: "reduce",
	});
	page.on("pageerror", (e) => console.error(e.message));
	await page.route("http://gallery/**", async (route) => {
		const name = new URL(route.request().url()).pathname;
		const file = path.join(dist, name === "/" ? "index.html" : name);
		await route.fulfill({
			body: await readFile(file),
			contentType:
				types[path.extname(file)] ?? "application/octet-stream",
		});
	});
	for (const theme of ["light", "dark"]) {
		for (const sheet of sheets) {
			await page.goto(`http://gallery/?sheet=${sheet}&theme=${theme}`);
			await page.waitForSelector("body[data-ready]", {
				state: "attached",
			});
			await page.waitForTimeout(700);
			await page.screenshot({
				path: path.join(out, `${sheet}-${theme}.png`),
			});
		}
	}
} finally {
	await browser.close();
}
