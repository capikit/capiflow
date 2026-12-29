// The throwaway server of the pictures: a data folder, a key and an account
// made now, which stop() takes away. CAPIFLOW_BIN names the program to
// photograph (default ../../../dist/capiflow, from internal/ui/web).
import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, openSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

const bin = path.resolve(process.env.CAPIFLOW_BIN ?? '../../../dist/capiflow');
const port = Number(process.env.SHOT_PORT ?? 7815);
export const base = `http://127.0.0.1:${port}`;
export const H = { 'X-Requested-With': 'capiflow' };
export const email = 'ana@example.com';
export const password = `shots-${Math.random().toString(36).slice(2)}-${Date.now()}`;

const dir = mkdtempSync(path.join(tmpdir(), 'capiflow-shots-'));
export const data = path.join(dir, 'data');
const env = {
	...process.env,
	CAPIFLOW_DATA_DIR: data,
	CAPIFLOW_PORT: String(port),
	// The services that the pictures play answer on this computer.
	CAPIFLOW_OUTBOUND_ALLOW: '127.0.0.0/8',
	CAPIFLOW_MASTER_KEY_FILE: path.join(dir, 'master.key'),
	CAPIFLOW_CTL_CONFIG: path.join(dir, 'ctl.yaml'),
	CAPIFLOW_NEW_PASSWORD: password
};

/** Runs a command of the program and gives what it wrote. */
export function capiflow(args, input) {
	const done = spawnSync(bin, args, { env, input, encoding: 'utf8' });
	if (done.status !== 0) throw new Error(`capiflow ${args[0]} ${args[1] ?? ''}: ${done.stderr}`);
	return done.stdout;
}

writeFileSync(env.CAPIFLOW_MASTER_KEY_FILE, capiflow(['local', 'keygen']), { mode: 0o600 });
capiflow(['local', 'user', 'create', '--admin', '--email', email, '--name', 'Ana Lima']);
const log = path.join(dir, 'server.log');
const server = spawn(bin, ['local', 'run'], { env, stdio: ['ignore', openSync(log, 'a'), openSync(log, 'a')] });

/** What the server wrote, for when something goes wrong. */
export const said = () => readFileSync(log, 'utf8');

export async function stop() {
	if (server.exitCode === null) {
		const gone = new Promise((ok) => server.once('exit', ok));
		server.kill('SIGTERM');
		await Promise.race([gone, wait(15_000)]);
	}
	rmSync(dir, { recursive: true, force: true });
}

export const wait = (ms) => new Promise((ok) => setTimeout(ok, ms));

/** Asks until the answer is good, for a minute at most. */
export async function until(what, ask, ms = 60_000) {
	for (const end = Date.now() + ms; Date.now() < end; await wait(250)) {
		const got = await ask().catch(() => undefined);
		if (got) return got;
	}
	throw new Error(`${what}: not after ${ms / 1000} s`);
}

/** Signs in with a browser context, and gives its requests to the API. */
export async function enter(context) {
	await until('the server', async () => (await fetch(`${base}/api/v1/health`)).ok);
	const r = await context.request.post('/api/v1/auth/login', { headers: H, data: { email, password } });
	if (!r.ok()) throw new Error(`sign-in: ${r.status()}`);
	return async (method, url, body) => {
		const r = await context.request.fetch(`${base}/api/v1${url}`, { method, headers: H, data: body });
		if (!r.ok()) throw new Error(`${method} ${url}: ${r.status()} ${await r.text()}`);
		return (await r.text()) ? r.json() : undefined;
	};
}
