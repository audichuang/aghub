// node old-app.mjs <step>: what a user does in the window of the old app, which
// has driver.js in its page. Prints what the step returns as JSON.
//
//	seed       a favourite, a tag, a project, the dark theme, Traditional Chinese
//	provider   a provider whose key goes to the system's keyring
//	autostart  start at login, on
//	read       what the app shows of all that
//	update     checks for the update and installs it, up to the restart
import { readFileSync } from "node:fs";

const locale = (tag) =>
	JSON.parse(
		readFileSync(
			new URL(
				`../../internal/assets/locales/${tag}.json`,
				import.meta.url,
			),
			"utf8",
		),
	);
const en = JSON.stringify(locale("en"));
const zh = JSON.stringify(locale("zh-Hant"));

// The interface is English until seed changes it.
const words = `
	const { click, fill, text, until, sleep } = old;
	const zh = localStorage.getItem("language") === "zh-Hant";
	const t = zh ? ${zh} : ${en};
	const { invoke } = __TAURI__.core;
	const api = async (path, init) => {
		const port = await invoke("start_server");
		const res = await fetch(\`http://127.0.0.1:\${port}/api/v1\${path}\`, init);
		if (!res.ok) throw new Error(path + " " + res.status + " " + (await res.text()));
		return res.json();
	};
	const about = async () => { await click(t.settings); await click(t.application); };
`;

const steps = {
	seed: `
		await until("page", () => document.querySelector("a, button"));
		await sleep(3000);
		// The welcome of a first start.
		const skip = [...document.querySelectorAll("[role=dialog] button")].at(0);
		if (skip) { skip.click(); await sleep(800); }
		await click(t.skills);
		await click("pdf").catch(async () => {
			const row = [...document.querySelectorAll("[role=option], [role=row], li")].find((e) => e.innerText.includes("pdf"));
			// The list was empty once while the skill was open beside it.
			row?.click();
			await sleep(500);
		});
		await click(t.starSkill);
		await click(t.manageTags);
		await fill(t.addTagPlaceholder, "work");
		await click(t.addTag);
		await click(t.close ?? "close");
		// The folder dialog is the system's, so the project goes in as that code writes it.
		const store = await __TAURI__.store.load("store.json");
		await store.set("projects", [{ id: "11111111-1111-4111-8111-111111111111", name: "demo", path: "/tmp/demo" }]);
		await store.save();
		await click(t.settings);
		await click(t.appearance);
		await click(t.dark);
		const before = document.querySelector("[aria-label='" + t.language + "'] button, button[aria-label*='" + t.language + "']")
			?? [...document.querySelectorAll("button")].find((e) => e.innerText.trim() === t.english);
		before.click();
		await sleep(500);
		await click(t.chineseTraditional);
		await sleep(500);
		return { theme: localStorage.getItem("theme"), language: localStorage.getItem("language") };`,
	provider: `
		await api("/inference/providers", {
			method: "POST",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify({ latin_name: "upgradetest", display_name: "Upgrade test", format: "openai_completions",
				api_base_url: "https://example.com/v1", preset: null, api_key: "sk-from-the-old-app", models: ["m"] }),
		});
		return api("/inference/providers/upgradetest/password");`,
	autostart: `
		await about();
		await click(t.settingsAutostartToggleLabel);
		await text(t.settingsAutostartEnabled);
		return true;`,
	read: `
		await until("page", () => document.querySelector("a, button"));
		const store = await __TAURI__.store.load("store.json");
		return {
			version: await __TAURI__.app.getVersion(),
			theme: localStorage.getItem("theme"),
			dark: document.documentElement.classList.contains("dark"),
			language: localStorage.getItem("language"),
			starredSkills: await store.get("starredSkills"),
			skillTags: await store.get("skillTags"),
			projects: await store.get("projects"),
			provider: await api("/inference/providers/upgradetest/password").catch(String),
		};`,
	update: `
		await about();
		await click(t.checkForUpdates);
		await text(t.updateAvailable.replace("{{version}}", served));
		const offered = document.body.innerText.includes(served);
		// Windows ends the app while this waits, so the click comes after the answer.
		setTimeout(() => click(t.downloadAndInstall).then(() => text(t.updateReadyRestart)).then(() => click(t.restartNow)), 300);
		return offered;`,
};

const step = steps[process.argv[2]];
if (!step) throw new Error(`no step ${process.argv[2]}`);
const feed = await fetch("http://127.0.0.1:8421/latest.json");
const served = `const served = ${JSON.stringify((await feed.json()).version)};`;
const res = await fetch("http://127.0.0.1:8421/run", {
	method: "POST",
	body: words + served + step,
	signal: AbortSignal.timeout(180_000),
});
const { value, error } = await res.json();
if (error) throw new Error(error);
console.log(JSON.stringify(value));
