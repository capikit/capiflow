import { test, expect, noSidewaysScroll, shot, theme } from './fixtures';
import type { Page } from '@playwright/test';
import { box, KEY, things } from './box';

const H = { 'X-Requested-With': 'capiflow' };

/** A workspace of the test's own, open in the pages it opens from here on. */
async function room(page: Page, name: string): Promise<string> {
	const r = await page.request.post('/api/v1/workspaces', { headers: H, data: { name } });
	expect(r.ok(), await r.text()).toBeTruthy();
	const { id } = await r.json();
	await page.addInitScript((id) => localStorage.setItem('capiflow.ws', id), id);
	return id;
}

/** A workflow with the steps the tests open, by their names. */
async function steps(page: Page, ws: string, phone: boolean) {
	const nodes = [
		{ id: 'a', type: 'trigger.manual', name: 'Start' },
		{ id: 'b', type: 'capibox.action', name: 'Restart it' },
		{ id: 'c', type: 'git.fetch', name: 'Get it' },
		{ id: 'd', type: 'files.apply', name: 'Apply them' },
		{ id: 'e', type: 'core.code', name: 'Count them', params: { language: 'python', code: 'print("[]")' } }
	].map((n, i) => ({ params: {}, ...n, position: { x: 320 * i, y: 0 } }));
	const edges = nodes.slice(1).map((n, i) => ({ id: n.id, source: nodes[i].id, sourcePort: 'main', target: n.id, targetPort: 'main' }));
	const r = await page.request.post(`/api/v1/workspaces/${ws}/workflows`, { headers: H, data: { name: 'New version of the shop', graph: { nodes, edges } } });
	expect(r.ok(), await r.text()).toBeTruthy();
	const { id } = await r.json();
	return async (step: string) => {
		await page.goto(`/workflow/${id}`);
		if (phone) await page.getByRole('listitem').getByRole('button', { name: step }).first().click();
		else await page.locator('.svelte-flow__node').filter({ hasText: step }).dblclick();
	};
}

// The capibox of the whole server, in Settings > Server. There is one link for
// the server, so only one of the two browsers makes it.
test('the server is linked to a capibox, and unlinked', async ({ page, isMobile }) => {
	test.skip(!!isMobile, 'the phone looks at it below');
	const b = await box();
	const card = page.locator('#capibox');
	try {
		await page.goto('/settings/server#capibox');
		await expect(card.getByText('Only JavaScript runs on this server now').or(card.getByText('run on the Docker of this server'))).toBeVisible();
		await expect(card.getByRole('button', { name: 'Remove' })).toHaveCount(0);

		// A wrong key is said before anything is kept, at its box.
		await card.getByLabel('Address').fill(b.url);
		await card.getByLabel('API key').fill('not-the-key');
		await card.getByRole('button', { name: 'Test' }).click();
		await expect(card.getByText('The capibox does not know this API key')).toBeVisible();
		await expect(card.getByLabel('API key')).toHaveAttribute('aria-invalid', 'true');
		await card.getByLabel('API key').fill(KEY);
		await expect(card.getByText('The capibox does not know this API key')).toHaveCount(0);
		await expect(card.getByLabel('API key')).not.toHaveAttribute('aria-invalid');
		await card.getByRole('button', { name: 'Test' }).click();
		await expect(card.getByText('It answers. Version 0.1.0.')).toBeVisible();
		await page.reload();
		await expect(card.getByLabel('Address')).toHaveValue('');

		// http:// may be left out: the server completes the address.
		await card.getByLabel('Address').fill(b.url.replace('http://', ''));
		await card.getByLabel('API key').fill(KEY);
		await card.getByRole('button', { name: 'Save' }).click();
		await expect(card.getByText('Code steps in Python, Go and other languages run on it.')).toBeVisible();

		// The key is never shown again, and stays when nothing is typed there.
		await page.reload();
		await expect(card.getByLabel('Address')).toHaveValue(b.url);
		await expect(card.getByLabel('API key')).toHaveValue('');
		expect(await (await page.request.get('/api/v1/capibox', { headers: H })).text()).not.toContain(KEY);
		const save = card.getByRole('button', { name: 'Save' });
		await expect(save).toBeDisabled(); // nothing changed yet
		await card.getByLabel('Workspace on the capibox').fill('Bakery');
		await save.click();
		await expect(card.getByText('The API key of the capibox reaches no workspace called "Bakery"')).toBeVisible();
		await expect(card.getByLabel('Workspace on the capibox')).toHaveAttribute('aria-invalid', 'true');
		await shot(page, 'capibox-refused');
		await card.getByLabel('Workspace on the capibox').fill('Harbor Coffee');
		await save.click();
		await expect(page.getByText('Saved', { exact: true })).toBeVisible();
		await expect(card.getByText('It answers. Version 0.1.0.')).toBeVisible();

		await card.getByRole('button', { name: 'Remove' }).click();
		await page.getByRole('alertdialog').getByRole('button', { name: 'Remove' }).click();
		await expect(card.getByLabel('Address')).toHaveValue('');
		await expect(card.getByRole('button', { name: 'Remove' })).toHaveCount(0);
	} finally {
		await page.request.delete('/api/v1/capibox', { headers: H });
		await b.close();
	}
});

/** Half a second of silence, which every browser plays. */
function sound(): Buffer {
	const n = 4000;
	const b = Buffer.alloc(44 + n, 128);
	b.write('RIFF', 0);
	b.writeUInt32LE(36 + n, 4);
	b.write('WAVEfmt ', 8);
	b.writeUInt32LE(16, 16);
	b.writeUInt16LE(1, 20); // plain samples
	b.writeUInt16LE(1, 22); // one channel
	b.writeUInt32LE(8000, 24); // samples in a second
	b.writeUInt32LE(8000, 28); // bytes in a second
	b.writeUInt16LE(1, 32);
	b.writeUInt16LE(8, 34);
	b.write('data', 36);
	b.writeUInt32LE(n, 40);
	return b;
}

// The connection of a workspace is tried like any other, and what a capibox
// refuses is said in the person's language.
test('a connection to a capibox is tried before it is saved', async ({ page }) => {
	const b = await box();
	await room(page, `Office ${Date.now()}`);
	await page.addInitScript(() => localStorage.setItem('capiflow.locale', 'pt-BR'));
	try {
		await page.goto('/credentials');
		await page.getByRole('button', { name: 'Nova conexão' }).first().click();
		const form = page.getByRole('dialog', { name: 'Nova conexão' });
		await form.getByRole('combobox', { name: 'Tipo' }).click();
		await page.getByPlaceholder('Buscar').fill('capibox');
		await page.getByRole('option', { name: 'capibox' }).click();
		await form.getByLabel('Nome', { exact: true }).fill('Servidor da loja');
		await form.getByLabel('Endereço').fill(b.url);
		await form.getByLabel('Chave de API').fill('another-key');
		const result = form.getByRole('status');
		const test = form.getByRole('button', { name: 'Testar', exact: true });
		await test.click();
		await expect(result).toHaveText('O capibox não conhece esta chave de API: ela pode ter sido excluída lá');
		await noSidewaysScroll(page);
		await shot(page, 'capibox-connection');
		await form.getByLabel('Chave de API').fill(KEY);
		await test.click();
		await expect(result).toHaveText('Funciona: o serviço deixou o capiflow entrar.');
		await form.getByLabel('Endereço').fill('http://127.0.0.2:9');
		await test.click();
		await expect(result).toContainText('Ninguém respondeu ali. Confira o endereço e a porta.');
	} finally {
		await b.close();
	}
});

// The player gets its file from the capibox and, when it cannot, says why.
test('an app plays what is in a volume of a capibox', async ({ page, isMobile }) => {
	const b = await box();
	const ws = await room(page, `Films ${Date.now()}`);
	const send = async (path: string, data: object) => {
		const r = await page.request.post(`/api/v1/workspaces/${ws}${path}`, { headers: H, data });
		expect(r.ok(), await r.text()).toBeTruthy();
		return r.json();
	};
	const block = { type: 'video', x: 0, y: 0, w: 12, h: 6, props: { volume: 'films', file: 'bell.wav' } };
	const select = page.getByRole('button', { name: isMobile ? 'Select block' : /^Block video: drag to move/ });
	const { id } = await send('/apps', { name: 'Films', slug: `films-${Date.now()}`, pages: [{ title: 'Films', path: '', blocks: [block] }] });
	try {
		await page.goto(`/apps/${id}/edit`);
		await expect(page.getByText('This video cannot be played here')).toBeVisible();
		await select.click();
		await expect(page.getByText('This block needs a capibox')).toBeVisible();
		await expect(page.getByRole('link', { name: 'Open connections' })).toHaveAttribute('href', '/credentials');
		await noSidewaysScroll(page);
		await shot(page, 'capibox-video-needs');

		await send('/credentials', { type: 'capibox', name: 'Box of the shop', data: { url: b.url, apiKey: KEY } });
		await page.goto(`/apps/${id}/edit`);
		await expect(page.getByText('The file of this video is gone')).toBeVisible();
		await select.click();
		await expect(page.getByLabel('Volume')).toHaveValue('films');
		await expect(page.getByText('This block needs a capibox')).toHaveCount(0);

		b.files.set('films/bell.wav', sound());
		await page.goto(`/apps/${id}`);
		await expect.poll(() => page.locator('video').evaluate((v: HTMLVideoElement) => v.duration)).toBeCloseTo(0.5);
	} finally {
		await b.close();
	}
});

for (const mode of ['light', 'dark'] as const) {
	// The server's answers are played here.
	test(`the card says how the capibox is and where its values come from (${mode})`, async ({ page }) => {
		await theme(page, mode);
		const status = { url: 'https://box.example.com', workspace: '', container: 'capiflow', hasKey: true, from: 'panel', state: 'error', version: '', message: 'the capibox at https://box.example.com did not answer in time', code: '' };
		await page.route('**/api/v1/capibox', (r) => r.fulfill({ json: status }));
		await page.goto('/settings/server#capibox');
		const card = page.locator('#capibox');
		await expect(card.getByText('did not answer in time')).toBeVisible();
		await expect(card.getByText('Only JavaScript runs on this server now')).toBeVisible();
		await expect(card.getByRole('button', { name: 'Remove' })).toBeVisible();
		await noSidewaysScroll(page);
		await card.scrollIntoViewIfNeeded();
		await shot(page, 'capibox-error');

		// Values of the configuration file are changed there, not here.
		Object.assign(status, { from: 'config', state: 'ok', version: '0.1.0', message: '', code: 'capibox' });
		await page.reload();
		await expect(card.getByText('These values come from the configuration file of the server')).toBeVisible();
		for (const field of await card.getByRole('textbox').all()) await expect(field).toBeDisabled();
		for (const name of ['Save', 'Remove']) await expect(card.getByRole('button', { name })).toHaveCount(0);
		await noSidewaysScroll(page);
		await shot(page, 'capibox-config');
	});

	// A step that works on a capibox asks for a connection to one, and then
	// offers the names of what is there.
	test(`a step offers what the capibox has (${mode})`, async ({ page, isMobile }) => {
		await theme(page, mode);
		const b = await box();
		const ws = await room(page, `Capibox ${mode} ${Date.now()}`);
		const open = await steps(page, ws, !!isMobile);
		try {
			await open('Restart it');
			await expect(page.getByText('This step needs a capibox')).toBeVisible();
			await noSidewaysScroll(page);
			await shot(page, 'capibox-step-needs');
			await page.getByRole('button', { name: 'New connection' }).click();
			await page.getByLabel('Name', { exact: true }).fill('Box of the shop');
			await page.getByLabel('Address').fill(b.url);
			await page.getByLabel('API key').fill(KEY);
			await page.getByRole('button', { name: 'Save', exact: true }).click();
			await expect(page.getByText('This step needs a capibox')).toHaveCount(0);

			// The names of what the step acts on: they follow its kind.
			const name = page.locator('#p-name');
			const offered = page.locator('#p-name-names option');
			await expect(offered).toHaveCount(things.container.length);
			await expect(offered.first()).toHaveAttribute('value', 'shop');
			await expect(offered.first()).toHaveText('Running · 2/2 ready');
			await expect(offered.last()).toHaveText('Stopped');
			await page.getByRole('combobox', { name: 'Kind' }).click();
			await page.getByRole('option', { name: 'Volume' }).click();
			await expect(offered).toHaveCount(things.volume.length);
			await expect(offered.first()).toHaveAttribute('value', 'code');
			// Any other text is as good: what is not there yet, or an expression.
			await name.fill('{{ $json.volume }}');
			await name.press('Tab');
			await expect(name).toHaveValue('{{ $json.volume }}');
			await noSidewaysScroll(page);
			await shot(page, 'capibox-step');

			// The connection of this one is the git host's: the capibox is the
			// only one of the workspace, and nothing asks which.
			await open('Get it');
			await expect(page.getByText('This step needs a capibox')).toHaveCount(0);
			await expect(page.locator('#p-volume-names option')).toHaveCount(things.volume.length);
			await expect(page.locator('#p-capibox')).toBeHidden();
			await open('Count them');
			await expect(page.locator('#p-language')).toBeVisible();
			await expect(page.locator('#cred')).toHaveCount(0);

			// With a second one it asks, and offers their names.
			const second = await page.request.post(`/api/v1/workspaces/${ws}/credentials`, {
				headers: H,
				data: { type: 'capibox', name: 'Box at the office', data: { url: b.url, apiKey: KEY } }
			});
			expect(second.ok(), await second.text()).toBeTruthy();
			await open('Get it');
			await expect(page.locator('#p-capibox-names option')).toHaveCount(2);
			await expect(page.locator('#p-volume-names option')).toHaveCount(0);
			await page.locator('#p-capibox').fill('Box at the office');
			await page.locator('#p-capibox').press('Tab');
			await expect(page.locator('#p-volume-names option')).toHaveCount(things.volume.length);
			await noSidewaysScroll(page);
			await shot(page, 'capibox-step-which');
			// Code in another language runs on one of them.
			await open('Count them');
			await expect(page.locator('#cred')).toBeVisible();
			await expect(page.getByText('This workspace has more than one capibox. Choose which one this step uses.')).toBeVisible();
			await shot(page, 'capibox-code-which');

			// Without an answer the field is a plain one, and says nothing.
			await b.close();
			await open('Restart it');
			await expect(name).toBeVisible();
			await expect(offered).toHaveCount(0);
		} finally {
			await b.close();
		}
	});

	// Get the code has a connection of its own, for the git host: the notice
	// stands apart from it, and what it makes is a connection to a capibox.
	test(`a step with another connection says that it needs a capibox too (${mode})`, async ({ page, isMobile }) => {
		await theme(page, mode);
		const b = await box();
		const ws = await room(page, `Repository ${mode} ${Date.now()}`);
		const open = await steps(page, ws, !!isMobile);
		try {
			await open('Get it');
			await expect(page.getByText('This step needs a capibox')).toBeVisible();
			await expect(page.locator('#cred')).toBeVisible();
			await shot(page, 'capibox-fetch-needs');
			await page.getByRole('button', { name: 'New connection' }).first().click();
			await page.getByLabel('Name', { exact: true }).fill('Box of the shop');
			await page.getByLabel('Address').fill(b.url);
			await page.getByLabel('API key').fill(KEY);
			await page.getByRole('button', { name: 'Save', exact: true }).click();
			await expect(page.getByText('This step needs a capibox')).toHaveCount(0);
			await expect(page.locator('#p-volume-names option')).toHaveCount(things.volume.length);
			await expect(page.locator('#cred')).toHaveText('Select a connection');

			// A step that may do without one says nothing.
			await open('Apply them');
			await expect(page.locator('#p-folder')).toBeVisible();
			await expect(page.getByText('This step needs a capibox')).toHaveCount(0);
		} finally {
			await b.close();
		}
	});
}
