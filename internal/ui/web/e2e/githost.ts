import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { gzipSync } from 'node:zlib';

// A git host that a test plays: it gives the files of one repository at any
// commit, branch or tag, the way Gitea does. A server of the tests may reach
// 127.0.0.2 (serve.sh).

/** A .tar.gz with one folder at the top, as git hosts send a repository. */
function archive(files: Record<string, string>): Buffer {
	const parts: Buffer[] = [];
	for (const [name, text] of Object.entries(files)) {
		const body = Buffer.from(text);
		const head = Buffer.alloc(512);
		const octal = (n: number, digits: number) => n.toString(8).padStart(digits, '0') + '\0';
		head.write(`shop-main/${name}`, 0);
		head.write(octal(0o644, 7) + octal(0, 7) + octal(0, 7) + octal(body.length, 11) + octal(0, 11), 100);
		head.write(' '.repeat(8) + '0', 148); // the sum counts its own place as spaces
		head.write('ustar\0' + '00', 257);
		head.write(octal(head.reduce((sum, byte) => sum + byte, 0), 6) + ' ', 148);
		parts.push(head, body, Buffer.alloc((512 - (body.length % 512)) % 512));
	}
	return gzipSync(Buffer.concat([...parts, Buffer.alloc(1024)]));
}

export interface GitHost {
	/** The address of the repository, as a step takes it. */
	url: string;
	/** Its files, which a test changes as a push does. */
	files: Record<string, string>;
	close(): Promise<void>;
}

export async function gitHost(files: Record<string, string> = {}): Promise<GitHost> {
	const host = { files };
	const server = createServer((req, res) => {
		const found = /^\/api\/v1\/repos\/harbor\/shop\/archive\/[^/]+\.tar\.gz$/.test(req.url!);
		res.writeHead(found ? 200 : 404, { 'Content-Type': found ? 'application/gzip' : 'text/plain' });
		res.end(found ? archive(host.files) : 'not found');
	});
	await new Promise<void>((done) => server.listen(0, '127.0.0.2', done));
	return Object.assign(host, {
		url: `http://127.0.0.2:${(server.address() as AddressInfo).port}/harbor/shop`,
		close: () => new Promise<void>((done) => (server.closeAllConnections(), server.close(() => done())))
	});
}
