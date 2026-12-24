// Runs hooks/use-plugin-install-state.ts itself, with React's state kept in
// plain cells and a clock that only moves when told to.
import { registerHooks } from "node:module";
import { mock } from "node:test";
import { load } from "./load.mjs";

const HOOK = "use-plugin-install-state.ts";
const react = `
export const cells = [];
export const useState = (value) => {
	const cell = { value };
	cells.push(cell);
	return [value, (update) => { cell.value = update(cell.value); }];
};
export const useRef = (current) => ({ current });
export const useCallback = (f) => f;
export const useEffect = () => {};
`;
const reactURL = "data:text/javascript," + encodeURIComponent(react);

export async function cases(desktop, record) {
	registerHooks({
		resolve: (specifier, context, next) =>
			specifier === "react" && context.parentURL?.endsWith(HOOK)
				? { url: reactURL, format: "module", shortCircuit: true }
				: next(specifier, context),
	});
	const { usePluginInstallState } = await load(desktop, "src/hooks/" + HOOK);
	const { cells } = await import(reactURL);

	const run = (ops) => {
		mock.timers.enable({ apis: ["Date", "setTimeout"], now: 1_000_000 });
		cells.length = 0;
		const hook = usePluginInstallState();
		const [states, transient] = cells;
		const out = [];
		for (const { do: op, id, ms } of ops) {
			if (op === "installing") hook.markInstalling(id, { id });
			if (op === "installed") hook.markInstalled(id);
			if (op === "clear") hook.clearInstallState(id);
			if (op !== "wait") continue;
			// Only read once time has passed: a timer of 0 ms is not due yet.
			mock.timers.tick(ms);
			out.push({
				states: { ...states.value },
				transient: Object.keys(transient.value).sort(),
			});
		}
		mock.timers.reset();
		record("use-plugin-install-state.usePluginInstallState", [ops], () => ({
			out,
		}));
	};

	const wait = (ms) => ({ do: "wait", ms });
	const act = (op, id = "a") => ({ do: op, id });
	run([act("installing"), wait(100), act("installed"), wait(699), wait(1)]);
	run([act("installing"), wait(900), act("installed"), wait(1)]);
	run([act("installed"), wait(799), wait(1), act("installed"), wait(1)]);
	// Marked again before the first feedback ended.
	run([
		act("installing"),
		act("installed"),
		wait(400),
		act("installing"),
		wait(500),
		act("installed"),
		wait(299),
		wait(1),
	]);
	run([act("installing"), act("installed"), act("clear"), wait(800)]);

	let seed = 7;
	const pick = (list) => {
		seed = (seed * 48271) % 2147483647;
		return list[seed % list.length];
	};
	for (let i = 0; i < 60; i++) {
		run(
			Array.from({ length: 24 }, () =>
				pick([true, false])
					? wait(pick([1, 100, 399, 400, 799, 800]))
					: act(
							pick([
								"installing",
								"installed",
								"installed",
								"clear",
							]),
							pick(["a", "b"]),
						),
			),
		);
	}
}
