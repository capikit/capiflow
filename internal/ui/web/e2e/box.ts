import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';

// A capibox that a test plays: it knows one API key and has these things in
// its only workspace. A server of the tests may reach 127.0.0.2 (serve.sh).

export const KEY = 'capibox-key-of-the-tests';

type Thing = { name: string; state: string; summary?: string };
export const things: Record<string, Thing[]> = {
	container: [
		{ name: 'shop', state: 'ready', summary: '2/2 ready' },
		{ name: 'old-site', state: 'stopped' }
	],
	job: [{ name: 'nightly-copy', state: 'idle', summary: 'last run ended well' }],
	build: [{ name: 'shop-image', state: 'ready', summary: 'shop:14' }],
	volume: [
		{ name: 'code', state: 'idle' },
		{ name: 'films', state: 'idle' }
	]
};

export interface Box {
	url: string;
	/** What was asked of it, as "GET /health". */
	asked: string[];
	/** The documents that were applied, by KIND/NAME. */
	applied: Map<string, string>;
	/** The files of its volumes, by VOLUME/PATH. */
	files: Map<string, Buffer>;
	close(): Promise<void>;
}

export async function box(): Promise<Box> {
	const asked: string[] = [];
	const applied = new Map<string, string>();
	const files = new Map<string, Buffer>();

	/** Applies YAML documents: it reads no more of them than a test needs, and
	 *  refuses the field it does not have. */
	function apply({ yaml, dryRun }: { yaml: string; dryRun: boolean }) {
		const results: object[] = [];
		for (const doc of yaml.split(/^---$/m).filter((d) => d.trim())) {
			const [kind, name] = ['kind', 'name'].map((k) => new RegExp(`^${k}: *(\\S+)`, 'm').exec(doc)?.[1] ?? '');
			const at = `${kind}/${name}`;
			if (/^values:/m.test(doc)) return { status: 400, body: { results, error: { code: 'invalid', message: 'values: unknown field', resource: at } } };
			const before = applied.get(at);
			results.push({ kind, name, action: before === undefined ? 'created' : before === doc ? 'unchanged' : 'updated' });
			if (!dryRun) applied.set(at, doc);
		}
		return { status: 200, body: { results } };
	}

	const server = createServer(async (req, res) => {
		const { pathname, searchParams } = new URL(req.url!, 'http://box');
		const path = pathname.replace(/^\/api\/v1/, '');
		asked.push(`${req.method} ${path}`);
		const say = (body: unknown, status = 200) => {
			res.writeHead(status, { 'Content-Type': 'application/json' });
			res.end(JSON.stringify(body));
		};
		let sent = '';
		for await (const part of req) sent += part;
		const known = req.headers.authorization === `Bearer ${KEY}`;
		if (path === '/health') return say({ status: 'ok', ...(known && { version: '0.1.0' }) });
		if (!known) return say({ error: { code: 'unauthorized', message: 'unknown or expired API key' } }, 401);
		if (path === '/workspaces') return say([{ id: 'ws1', name: 'Harbor Coffee' }]);
		const volume = /^\/workspaces\/ws1\/volumes\/([^/]+)\/files\/content$/.exec(path)?.[1];
		const file = volume && files.get(`${volume}/${searchParams.get('path')}`);
		if (file) return res.writeHead(200, { 'Content-Length': file.length }).end(file);
		const [, kind, name, action] = /^\/workspaces\/ws1\/infra\/(\w+)(?:\/([^/]+))?(?:\/actions\/(\w+))?$/.exec(path) ?? [];
		if (kind === 'apply') {
			const { status, body } = apply(JSON.parse(sent));
			return say(body, status);
		}
		if (action === 'wait') return say({ works: true, state: 'ready', summary: '1/1 ready' });
		const list = [...(things[kind] ?? []), ...[...applied.keys()].filter((k) => k.startsWith(kind + '/')).map((k) => ({ name: k.split('/')[1], state: 'ready' }))];
		const objects = list.map(({ name, ...status }) => ({ kind, name, status }));
		if (kind in things && !name) return say(objects);
		const one = objects.find((x) => x.name === name);
		if (one) return say(one);
		say({ error: { code: 'not_found', message: 'not found' } }, 404);
	});
	await new Promise<void>((done) => server.listen(0, '127.0.0.2', done));
	return {
		url: `http://127.0.0.2:${(server.address() as AddressInfo).port}`,
		asked,
		applied,
		files,
		close: () => new Promise((done) => (server.closeAllConnections(), server.close(() => done())))
	};
}
