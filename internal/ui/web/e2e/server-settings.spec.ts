import { test, expect, theme, noSidewaysScroll } from './fixtures';
import type { Page } from '@playwright/test';

const H = { 'X-Requested-With': 'capiflow' };

async function shot(page: Page, isMobile: boolean, mode: string, name: string) {
	if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/settings-${isMobile ? 'phone' : 'desktop'}-${mode}-${name}.png`, animations: 'disabled' });
}

/** Every letter of a command is seen, without scrolling it, and so is the button that copies it. */
async function whole(page: Page, command: string) {
	const block = page.locator('[data-slot=code-block]', { hasText: command });
	const code = block.locator('[data-slot=code-block-content]');
	await code.scrollIntoViewIfNeeded();
	await expect(code).toHaveText(command);
	expect(await code.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
	const copy = block.getByRole('button', { name: 'Copy' });
	const [outer, text, button] = [(await block.boundingBox())!, (await code.boundingBox())!, (await copy.boundingBox())!];
	expect(button.x).toBeGreaterThanOrEqual(text.x + text.width - 1);
	expect(button.x + button.width).toBeLessThan(outer.x + outer.width);
	expect(button.y).toBeGreaterThan(outer.y);
	expect(button.y + button.height).toBeLessThan(outer.y + outer.height);
	return copy;
}

for (const mode of ['light', 'dark'] as const) {
	// A key that was not deleted still works, so it stays in the list.
	test(`deleting an API key asks first, and a key that stays is still listed (${mode})`, async ({ page, isMobile }) => {
		await theme(page, mode);
		const name = `Backup script ${Date.now()}`;
		const made = await page.request.post('/api/v1/api-keys', { headers: H, data: { name, scopes: ['api'], readOnly: true } });
		expect(made.ok(), await made.text()).toBeTruthy();
		await page.goto('/settings');
		const row = page.getByRole('listitem').filter({ hasText: name });
		const ask = page.getByRole('alertdialog');

		await row.getByRole('button', { name: 'Delete' }).click();
		await expect(ask).toContainText(`Delete "${name}"?`);
		await expect(ask).toContainText('Whatever uses this key stops working at once.');
		await shot(page, isMobile, mode, 'key-delete');
		await ask.getByRole('button', { name: 'Cancel' }).click();
		await expect(row).toBeVisible();

		await page.route('**/api/v1/api-keys/*', (r) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The database is busy' } } }));
		await row.getByRole('button', { name: 'Delete' }).click();
		await ask.getByRole('button', { name: 'Delete' }).click();
		await expect(page.getByText('The database is busy')).toBeVisible();
		await expect(row).toBeVisible();
		await page.unroute('**/api/v1/api-keys/*');

		await row.getByRole('button', { name: 'Delete' }).click();
		await ask.getByRole('button', { name: 'Delete' }).click();
		await expect(row).toHaveCount(0);
		const left = (await (await page.request.get('/api/v1/api-keys', { headers: H })).json()) as { name: string }[];
		expect(left.some((k) => k.name === name)).toBe(false);
	});

	// The programs of a plan somebody already pays are signed in on the server.
	test(`a provider that is a program shows the command that signs it in (${mode})`, async ({ page, isMobile }) => {
		await theme(page, mode);
		await page.goto('/settings/workspace#providers');
		const add = page.getByRole('button', { name: 'Add provider' });
		if (await add.isVisible()) await add.click();
		for (const [kind, command] of [
			['ChatGPT (Codex CLI)', 'codex login'],
			['Antigravity (CLI)', 'agy --gemini_dir ~/.cache/capiflow/antigravity login']
		]) {
			await page.locator('#prov-kind').click();
			await page.getByRole('option', { name: kind }).click();
			await whole(page, command);
			await expect(page.getByText('The sign-in has to belong to the user capiflow runs as.')).toBeVisible();
			await noSidewaysScroll(page);
		}
		await shot(page, isMobile, mode, 'provider');
	});
}
