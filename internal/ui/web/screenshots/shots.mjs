// Takes the pictures of the README (docs/images) from a throwaway server,
// filled with screenshots/seed by the command line. From internal/ui/web:
//
//   CAPIFLOW_BIN=../../../dist/capiflow bun screenshots/shots.mjs [picture…]
//
//   CAPIFLOW_BIN  the program to photograph
//   SHOT_OUT      where the pictures go (default ../../../docs/images)
//
// Look at each one before it goes in (docs/development.md, "Pictures").
import { chromium } from '@playwright/test';
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { base, capiflow, enter, said, stop, wait } from './server.mjs';

const out = path.resolve(process.env.SHOT_OUT ?? '../../../docs/images');
const only = process.argv.slice(2);
const seed = (name) => path.join(import.meta.dirname, 'seed', name);

const browser = await chromium.launch();
try {
	const ctx = await browser.newContext({ baseURL: base, viewport: { width: 1280, height: 800 }, locale: 'en-US', timezoneId: 'America/Sao_Paulo', colorScheme: 'dark' });
	const call = await enter(ctx);
	const ws = await call('POST', '/workspaces', { name: 'Harbor Coffee' });
	const key = await call('POST', '/api-keys', { name: 'Pictures', scopes: ['api'] });
	capiflow(['login', base, '--with-token', '--name', 'shots', '--workspace', ws.name], key.token);
	capiflow(['apply', '-f', seed('orders.yaml')]);
	capiflow(['table', 'import', 'orders', seed('orders.csv')]);
	const connect = (type, name, data) => call('POST', `/workspaces/${ws.id}/credentials`, { type, name, data });
	await connect('smtp', 'Team mailbox', { host: 'smtp.example.com', port: 587, username: 'team@example.com', password: 'made-up', from: 'team@example.com' });
	await connect('capibox', 'Office server', { url: 'https://capibox.example.com', apiKey: 'made-up' });
	capiflow(['apply', '-f', seed('sales.yaml'), '-f', seed('order.yaml'), '-f', seed('deploy.yaml'), '--publish']);

	const id = async (kind, name) => (await call('GET', `/workspaces/${ws.id}/${kind}`)).find((x) => x.name === name).id;
	const deploy = await id('workflows', 'Update the shop');
	// Six steps in one row would be too small to read: they go in two.
	const { graph, revision } = await call('GET', `/workspaces/${ws.id}/workflows/${deploy}`);
	graph.nodes.forEach((n, i) => (n.position = { x: (i % 3) * 380, y: Math.floor(i / 3) * 240 }));
	await call('PUT', `/workspaces/${ws.id}/workflows/${deploy}/graph`, { graph, revision });
	await call('POST', `/workspaces/${ws.id}/workflows/${deploy}/publish`, {});
	/** Each picture: its address and height; a workflow is shown whole. */
	const pictures = {
		editor: [`/workflow/${await id('workflows', 'New order from the website')}`, 720],
		deploy: [`/workflow/${deploy}`, 720],
		app: [`/apps/${await id('apps', 'Sales')}`, 860],
		data: ['/data?table=orders', 860]
	};

	await ctx.addInitScript((id) => {
		localStorage.setItem('capiflow.ws', id);
		localStorage.setItem('mode-watcher-mode', 'dark');
	}, ws.id);
	const page = await ctx.newPage();
	// The tour and the cookie notice of a new account, once.
	await page.goto('/');
	for (const name of ['Skip the tour', 'Got it']) await page.getByRole('button', { name }).click({ timeout: 3000 }).catch(() => {});
	mkdirSync(out, { recursive: true });
	for (const [name, [url, height]] of Object.entries(pictures)) {
		if (only.length && !only.includes(name)) continue;
		await page.setViewportSize({ width: 1280, height });
		await page.goto(url);
		await wait(2500);
		if (url.startsWith('/workflow/')) await page.getByRole('button', { name: 'Fit to screen' }).click();
		await page.mouse.move(640, 5);
		await wait(600);
		await page.screenshot({ path: path.join(out, `${name}.png`) });
		console.log(name);
	}
} catch (e) {
	console.error(e, said().split('\n').slice(-15).join('\n'));
	process.exitCode = 1;
} finally {
	await stop();
	await browser.close();
}
