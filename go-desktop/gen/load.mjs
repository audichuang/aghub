// Imports the React app's own TypeScript: node strips the types, and this adds
// the resolution its bundler does (no extension, directory index).
import { registerHooks } from "node:module";
import path from "node:path";
import { pathToFileURL } from "node:url";

registerHooks({
	resolve(specifier, context, next) {
		try {
			return next(specifier, context);
		} catch (error) {
			for (const suffix of [".ts", ".tsx", "/index.ts"]) {
				try {
					return next(specifier + suffix, context);
				} catch {}
			}
			throw error;
		}
	},
});

export const load = (desktop, file) =>
	import(pathToFileURL(path.join(path.resolve(desktop), file)).href);
