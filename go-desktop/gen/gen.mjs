// Turns the React app's locale tables and icon components into the files the
// native app embeds, so no string or path is retyped by hand.
//
//   node gen/gen.mjs <crates/desktop> [outdir]
//
// Locales need only node (>= 22.18, which strips types). Icons also need that
// directory's node_modules (bun install) and are skipped without it.
import {
	existsSync,
	globSync,
	mkdirSync,
	readFileSync,
	writeFileSync,
} from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { pathToFileURL } from "node:url";

const desktop = path.resolve(process.argv[2] ?? "../crates/desktop");
const out = path.resolve(process.argv[3] ?? "internal/assets");
const load = (file) => import(pathToFileURL(path.join(desktop, file)).href);

mkdirSync(path.join(out, "locales"), { recursive: true });
for (const lang of ["en", "zh-Hans", "zh-Hant"]) {
	const { default: table } = await load(`src/lib/locales/${lang}.ts`);
	// The strings of what only the native app has.
	const own = readFileSync(
		new URL(`locales/${lang}.json`, import.meta.url),
		"utf8",
	);
	writeFileSync(
		path.join(out, "locales", `${lang}.json`),
		JSON.stringify({ ...table, ...JSON.parse(own) }, null, "\t") + "\n",
	);
}

if (!existsSync(path.join(desktop, "node_modules"))) {
	console.log("locales written; icons skipped (no node_modules)");
	process.exit(0);
}

const require = createRequire(path.join(desktop, "package.json"));
const { createElement } = require("react");
const { renderToStaticMarkup } = require("react-dom/server");
const solid = require("@heroicons/react/24/solid");
const outline = require("@heroicons/react/24/outline");
const { siGithub } = require("simple-icons");
const heroui = await load(
	"node_modules/@heroui/react/dist/components/icons.js",
);
const { SpinnerRoot } = await load(
	"node_modules/@heroui/react/dist/components/spinner/spinner.js",
);

const svg = (component) => {
	// HeroUI's spinner wraps its <svg> in a <span>.
	let markup = renderToStaticMarkup(createElement(component));
	markup = markup.slice(
		markup.indexOf("<svg"),
		markup.lastIndexOf("</svg>") + 6,
	);
	if (!markup.includes("xmlns="))
		markup = markup.replace(
			"<svg",
			'<svg xmlns="http://www.w3.org/2000/svg"',
		);
	return markup + "\n";
};

// Every heroicon the app imports: the solid ones by their name, the outline
// ones with "Outline" after it.
const icons = {};
for (const file of globSync("src/**/*.{ts,tsx}", { cwd: desktop })) {
	const source = readFileSync(path.join(desktop, file), "utf8");
	for (const [, names, set] of source.matchAll(
		/import\s*\{([^}]*)\}\s*from\s*"@heroicons\/react\/24\/(solid|outline)"/g,
	)) {
		for (const [icon] of names.matchAll(/\b\w+Icon\b/g)) {
			const component = (set === "solid" ? solid : outline)[icon];
			if (component)
				icons[icon.replace(/Icon$/, set === "solid" ? "" : "Outline")] =
					svg(component);
		}
	}
}
// What a row of the app turns its outline chevron to when open.
icons.ChevronUpOutline = svg(outline.ChevronUpIcon);
// Check is HeroUI's own glyph, below.
icons.CheckMark = icons.Check;
icons.SelectChevron = svg(heroui.IconChevronDown);
icons.SelectChevronUp = svg(heroui.IconChevronUp);
icons.StepMinus = svg(heroui.IconMinus);
icons.StepPlus = svg(heroui.IconPlus);
icons.Search = svg(heroui.IconSearch);
icons.Close = svg(heroui.CloseIcon);
icons.Info = svg(heroui.InfoIcon);
icons.Danger = svg(heroui.DangerIcon);
icons.Warning = svg(heroui.WarningIcon);
icons.Success = svg(heroui.SuccessIcon);
// The glyphs HeroUI draws inside its check box, without the dash trick that
// hides them while unchecked.
const stroke = (box, width, shape) =>
	`<svg xmlns="http://www.w3.org/2000/svg" viewBox="${box}" fill="none" stroke="currentColor" stroke-width="${width}" stroke-linecap="round" stroke-linejoin="round">${shape}</svg>\n`;
icons.Check = stroke("0 0 17 18", 2, '<polyline points="1 9 7 14 15 4"/>');
icons.Dash = stroke("0 0 24 24", 3, '<line x1="3" x2="21" y1="12" y2="12"/>');
icons.Spinner = svg(SpinnerRoot);
icons.GitHub = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="${siGithub.path}"/></svg>\n`;

mkdirSync(path.join(out, "icons"), { recursive: true });
for (const [name, markup] of Object.entries(icons))
	writeFileSync(path.join(out, "icons", `${name}.svg`), markup);
console.log(`locales and ${Object.keys(icons).length} icons written to ${out}`);
