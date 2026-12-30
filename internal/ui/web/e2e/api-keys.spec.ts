import { test, expect, noSidewaysScroll, shot, theme } from './fixtures';

// A new key is shown once, so whoever makes it has to be able to copy it, on
// a phone too.
for (const mode of ['light', 'dark'] as const)
	test(`a new API key is copied and opens the server (${mode})`, async ({ page, playwright, baseURL }) => {
		await theme(page, mode);
		const name = `Laptop ${Date.now()}`;
		await page.goto('/settings#keys');
		await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
		const form = page.locator('form').filter({ has: page.getByRole('button', { name: 'New key' }) });
		await form.getByRole('textbox', { name: 'Name' }).fill(name);
		await form.getByLabel('Access').click();
		await page.getByRole('option', { name: 'Terminal, API and AI agents' }).click();
		await form.getByRole('button', { name: 'New key' }).click();

		// The key, and the address for AI agents, each with its button.
		const made = page.getByRole('alert').filter({ hasText: 'it will not be shown again' });
		await expect(made).toBeVisible();
		await made.scrollIntoViewIfNeeded();
		await noSidewaysScroll(page);
		const edge = (await made.boundingBox())!;
		for (const copy of await made.getByRole('button', { name: 'Copy' }).all()) {
			const at = (await copy.boundingBox())!;
			expect(at.x + at.width, 'the button passes the edge of its box').toBeLessThanOrEqual(edge.x + edge.width);
			if (page.viewportSize()!.width < 768) expect(at.height).toBeGreaterThanOrEqual(40);
		}
		await shot(page, 'key-made');
		await made.getByRole('button', { name: 'Copy' }).first().click();
		const token = await page.evaluate(() => navigator.clipboard.readText());
		expect(token).toMatch(/^c[a-z]{2}_\S{20,}$/);

		// With no session, only the key.
		const outside = await playwright.request.newContext({ baseURL, storageState: { cookies: [], origins: [] } });
		const me = () => outside.get('/api/v1/auth/me', { headers: { Authorization: `Bearer ${token}` } });
		expect((await me()).ok()).toBeTruthy();

		// The address copied from the page is where an agent gets in.
		await made.getByRole('button', { name: 'Copy' }).nth(1).click();
		const address = await page.evaluate(() => navigator.clipboard.readText());
		expect(address).toBe(new URL('/api/v1/mcp', page.url()).href);
		const hello = await outside.post(address, {
			headers: { Authorization: `Bearer ${token}`, Accept: 'application/json, text/event-stream' },
			data: {
				jsonrpc: '2.0',
				id: 1,
				method: 'initialize',
				params: { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'test', version: '1' } }
			}
		});
		expect(((await hello.json()) as any).result.serverInfo.name).toBe('capiflow');
		await page.getByRole('listitem').filter({ hasText: name }).getByRole('button', { name: 'Delete' }).click();
		await page.getByRole('alertdialog').getByRole('button', { name: 'Delete' }).click();
		await expect(page.getByText(name)).toHaveCount(0);
		expect((await me()).status()).toBe(401);
		await outside.dispose();
	});
