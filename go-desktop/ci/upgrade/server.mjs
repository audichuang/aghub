// node server.mjs <folder>: the update server, and the go-between for the page of
// the old app. POST /run has it run the body and answers what that returned.
import { createReadStream, statSync } from "node:fs";
import { createServer } from "node:http";
import { join, normalize } from "node:path";

const root = process.argv[2];
const waiting = [];
const jobs = new Map();
let asks = null;
let last = 0;

function hand() {
	if (!asks || waiting.length === 0) return;
	asks.end(JSON.stringify(waiting.shift()));
	asks = null;
}

const body = async (req) => {
	let text = "";
	for await (const part of req) text += part;
	return text;
};

createServer(async (req, res) => {
	res.setHeader("Access-Control-Allow-Origin", "*");
	const url = new URL(req.url, "http://127.0.0.1");
	if (url.pathname === "/run") {
		const id = `${++last}`;
		const code = await body(req);
		jobs.set(id, res);
		waiting.push({ id, code });
		// Whoever asks for it has given up, as after a crash of the app.
		res.on("close", () => {
			jobs.delete(id);
			const i = waiting.findIndex((job) => job.id === id);
			if (i >= 0) waiting.splice(i, 1);
		});
		hand();
	} else if (url.pathname === "/next") {
		asks?.destroy();
		asks = res;
		res.on("close", () => {
			if (asks === res) asks = null;
		});
		hand();
	} else if (url.pathname === "/result") {
		jobs.get(url.search.slice(1))?.end(await body(req));
		res.end();
	} else {
		const file = join(root, normalize(url.pathname));
		const info = statSync(file, { throwIfNoEntry: false });
		console.log(req.method, req.url, info ? info.size : 404);
		if (!info?.isFile()) return res.writeHead(404).end();
		res.setHeader("Content-Length", info.size);
		createReadStream(file).pipe(res);
	}
}).listen(8421, "127.0.0.1");
