// Drives the real HeroUI components with the keyboard and prints what they do,
// the facts internal/kit's behaviour tests hold the native ones to.
//
//   cmd/kitgallery/react/build.sh <outdir> behaviour.mjs
import { readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import path from "node:path";

const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT ?? "playwright-core");
const dist = path.join(import.meta.dirname, "dist");
const types = {
	".js": "text/javascript",
	".css": "text/css",
	".html": "text/html",
};

const browser = await chromium.launch();
try {
	const page = await browser.newPage({
		viewport: { width: 880, height: 1100 },
		reducedMotion: "reduce",
	});
	await page.route("http://gallery/**", async (route) => {
		const name = new URL(route.request().url()).pathname;
		const file = path.join(dist, name === "/" ? "index.html" : name);
		await route.fulfill({
			body: await readFile(file),
			contentType:
				types[path.extname(file)] ?? "application/octet-stream",
		});
	});
	const wait = () => page.waitForTimeout(350);
	const reset = async () => {
		await page.goto("http://gallery/?sheet=live");
		await page.waitForSelector("body[data-ready]", { state: "attached" });
	};
	const focused = () =>
		page.evaluate(() => {
			const el = document.activeElement;
			const role = el.getAttribute("role") ?? el.tagName.toLowerCase();
			const name =
				el.getAttribute("aria-label") ??
				el.closest("label")?.textContent ??
				el.textContent;
			return `${role}:${name.trim().slice(0, 30)}`;
		});
	const press = async (key) => {
		await page.keyboard.press(key);
		await wait();
	};
	const count = (sel) => page.locator(sel).count();
	const log = async (what, extra = "") =>
		console.log(`${what} -> ${await focused()} ${extra}`);
	const to = async (selector) => {
		await page.locator(selector).first().focus();
		await wait();
	};

	for (const [trigger, dialog] of [
		["Open modal", "[role=dialog]"],
		["Open alert", "[role=alertdialog]"],
	]) {
		await reset();
		await to(`button:has-text("${trigger}")`);
		await press("Enter");
		await log(`${trigger}: Enter`);
		for (let i = 0; i < 5; i++) {
			await press("Tab");
			await log(`${trigger}: Tab`);
		}
		await press("Shift+Tab");
		await log(`${trigger}: Shift+Tab`);
		await press("Escape");
		await log(`${trigger}: Escape`, `open=${await count(dialog)}`);
		if ((await count(dialog)) === 0) {
			await press("Enter");
		}
		await page.mouse.click(5, 5);
		await wait();
		await log(`${trigger}: press outside`, `open=${await count(dialog)}`);
	}

	await reset();
	const select = ".select__trigger";
	const value = async () => page.locator(select).innerText();
	for (const [open, keys] of [
		[
			"Enter",
			["ArrowDown", "ArrowDown", "ArrowUp", "Home", "End", "Enter"],
		],
		["Space", ["ArrowUp", "Escape"]],
		["ArrowDown", ["Escape"]],
		["ArrowUp", ["c", "l", "Enter"]],
	]) {
		await to(select);
		await press(open);
		await log(
			`select: ${open}`,
			`open=${(await count("[role=listbox]:visible >> nth=1")) >= 0}`,
		);
		for (const k of keys) {
			await press(k);
			await log(`select: ${k}`, `value=${await value()}`);
		}
	}

	await reset();
	await to('button:has-text("Open menu")');
	for (const k of [
		"Enter",
		"ArrowDown",
		"ArrowDown",
		"ArrowDown",
		"End",
		"Home",
		"Escape",
		"ArrowDown",
		"Tab",
	]) {
		await press(k);
		await log(`menu: ${k}`, `open=${await count("[role=menu]")}`);
	}

	await reset();
	await to("[role=tab][aria-selected=true]");
	const tab = () =>
		page.locator("[role=tab][aria-selected=true]").innerText();
	for (const k of [
		"ArrowRight",
		"ArrowRight",
		"ArrowRight",
		"ArrowLeft",
		"Home",
		"End",
		"Tab",
	]) {
		await press(k);
		await log(`tabs: ${k}`, `selected=${await tab()}`);
	}

	await reset();
	await to("[role=radio], [data-slot=toggle-button]");
	for (const k of [
		"ArrowRight",
		"ArrowRight",
		"ArrowRight",
		"Space",
		"Tab",
		"Shift+Tab",
	]) {
		await press(k);
		await log(`toggles: ${k}`);
	}

	await reset();
	await to("[data-slot=checkbox-content] input, .checkbox input");
	const checked = () => page.locator(".checkbox input").isChecked();
	for (const k of ["Space", "Enter"]) {
		await press(k);
		await log(`checkbox: ${k}`, `checked=${await checked()}`);
	}
	await to(".switch input");
	const on = () => page.locator(".switch input").isChecked();
	for (const k of ["Space", "Enter"]) {
		await press(k);
		await log(`switch: ${k}`, `on=${await on()}`);
	}

	await reset();
	const many = "[role=listbox][aria-label=Many]";
	await to(`${many} [role=option]`);
	const chosen = () =>
		page.locator(`${many} [aria-selected=true]`).allInnerTexts();
	for (const k of [
		"ArrowDown",
		"Space",
		"ArrowDown",
		"Space",
		"ArrowDown",
		"Home",
		"End",
		"Enter",
		"Escape",
		"Tab",
	]) {
		await press(k);
		await log(`listbox: ${k}`, `chosen=${await chosen()}`);
	}

	await reset();
	await to(".accordion__trigger");
	const expanded = () => count(".accordion__trigger[aria-expanded=true]");
	for (const k of ["Enter", "Space", "ArrowDown", "Tab"]) {
		await press(k);
		await log(`accordion: ${k}`, `expanded=${await expanded()}`);
	}

	// Typing looks for an option of the list box; the tags have no such thing.
	for (const list of [
		`${many} [role=option]`,
		"[role=grid][aria-label=Picked] [role=row]",
	]) {
		await reset();
		await to(list);
		const picked = () =>
			page.evaluate(() =>
				document.activeElement.getAttribute("aria-selected"),
			);
		for (const [keys, pause] of [
			["c", 1200],
			["c u", 1200],
			["Home c l Space", 1200],
			["Space", 0],
		]) {
			for (const k of keys.split(" ")) {
				await page.keyboard.press(k);
				await page.waitForTimeout(100);
			}
			await log(
				`typeahead: ${keys} in ${list.slice(0, 16)}`,
				`selected=${await picked()}`,
			);
			await page.waitForTimeout(pause);
		}
	}

	await reset();
	const port = ".number-field__input";
	await to(port);
	const held = () => page.locator(port).inputValue();
	const stepped = async (what) =>
		log(`number: ${what}`, `value=${await held()}`);
	for (const k of ["ArrowUp", "ArrowDown", "End", "Home", "PageUp"]) {
		await press(k);
		await stepped(k);
	}
	for (const [text, key] of [
		["22ab5-", "Enter"],
		["99999", "Tab"],
		["0", "Enter"],
		["", "Tab"],
	]) {
		await to(port);
		await page.locator(port).fill("");
		await page.keyboard.type(text);
		await stepped(`typed ${text}`);
		await press(key);
		await stepped(`typed ${text}, ${key}`);
	}
	console.log(
		await page
			.locator(".number-field__group button")
			.evaluateAll((b) =>
				b.map((x) => [x.getAttribute("aria-label"), x.tabIndex]),
			),
	);

	await reset();
	page.on("console", (m) => console.log(m.text()));
	await to(".link");
	for (const k of ["Space", "Enter"]) {
		await press(k);
		await log(`link: ${k}`);
	}

	await reset();
	const search = "input[type=search]";
	await to(search);
	await page.keyboard.type("doc");
	await press("Escape");
	await log(
		"search: type doc, Escape",
		`value=${await page.locator(search).inputValue()}`,
	);

	// A list whose choice follows the focus.
	const forms = async () => {
		await page.goto("http://gallery/?sheet=live-forms");
		await page.waitForSelector("body[data-ready]", { state: "attached" });
	};
	await forms();
	const followed = () =>
		page
			.locator("[role=listbox] [aria-selected=true]")
			.first()
			.innerText({ timeout: 200 })
			.catch(() => "");
	await to("button:has-text('Before')");
	for (const k of [
		"Tab",
		"ArrowDown",
		"ArrowDown",
		"ArrowDown",
		"c",
		"Enter",
		"End",
		"Home",
		"Tab",
		"Shift+Tab",
	]) {
		await press(k);
		await log(`follow: ${k}`, `chosen=${await followed()}`);
	}
	await forms();
	await to("button:has-text('After')");
	await press("Shift+Tab");
	await log("follow: Shift+Tab into it", `chosen=${await followed()}`);

	// The search field in a select's popup.
	await forms();
	await to(select);
	for (const k of [
		"Enter",
		"Tab",
		"o",
		"ArrowDown",
		"Enter",
		"Tab",
		"ArrowDown",
		"o",
		"Shift+Tab",
		"Escape",
		"Escape",
		"ArrowDown",
		"Tab",
		"c",
		"Tab",
		"ArrowDown",
		"Enter",
	]) {
		await press(k);
		const popup = page.locator("[role=listbox]:not([aria-label])");
		await log(
			`search select: ${k}`,
			`value=${(await value()).trim()} options=${(await popup.locator("[role=option]").count()) || "closed"}`,
		);
	}

	// Enter in the controls of a form.
	for (const control of [
		"input[type=text]",
		"textarea",
		"input[type=search]",
		".number-field__input",
		"input[type=password]",
		".checkbox input",
		".switch input",
		"button:has-text('Other')",
	]) {
		await forms();
		await to(`form ${control}`);
		await press("Enter");
		await log(`form: Enter in ${control}`);
	}
} finally {
	await browser.close();
}
