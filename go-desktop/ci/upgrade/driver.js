// Put into the page of the old app by inject.mjs: runs what the test sends to
// server.mjs, so that the test uses the real window on both systems.
(() => {
	const server = "http://127.0.0.1:8421";
	const sleep = (ms) => new Promise((done) => setTimeout(done, ms));
	const named = (name) =>
		[
			...document.querySelectorAll(
				"button, a, input, [role=tab], [role=option], [role=row], [role=radio], [role=switch], [role=menuitem]",
			),
		].filter(
			(e) =>
				e.getAttribute("aria-label") === name ||
				e.textContent.trim() === name,
		);
	const until = async (what, find) => {
		for (let i = 0; i < 150; i++) {
			const found = find();
			if (found) return found;
			await sleep(200);
		}
		throw new Error(
			`no ${what} in: ${document.body.innerText.slice(0, 600)}`,
		);
	};
	window.old = {
		sleep,
		until,
		// The last of its name: a dialog comes after what opened it.
		click: async (name) => {
			(await until(name, () => named(name).at(-1))).click();
			await sleep(400);
		},
		text: (part) =>
			until(part, () => document.body.innerText.includes(part)),
		// As typing does, which React listens to.
		fill: async (placeholder, value) => {
			const input = await until(placeholder, () =>
				document.querySelector(`input[placeholder="${placeholder}"]`),
			);
			Object.getOwnPropertyDescriptor(
				HTMLInputElement.prototype,
				"value",
			).set.call(input, value);
			input.dispatchEvent(new Event("input", { bubbles: true }));
			await sleep(200);
		},
	};
	(async () => {
		for (;;) {
			try {
				const { id, code } = await (
					await fetch(`${server}/next`)
				).json();
				let answer;
				try {
					answer = {
						value: await (0, eval)(`(async () => {${code}})()`),
					};
				} catch (error) {
					answer = { error: String(error) };
				}
				await fetch(`${server}/result?${id}`, {
					method: "POST",
					body: JSON.stringify(answer),
				});
			} catch {
				await sleep(300);
			}
		}
	})();
})();
