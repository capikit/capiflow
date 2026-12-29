import type { Browser, Page } from '@playwright/test';
import { test, expect, noSidewaysScroll, theme } from './fixtures';
import { choose, H, shop, shot, type Shop } from './apps';

// An app can have an address of its own. Names under localhost lead to this
// machine in the browser too, so the whole way is tried here.

const heading = (text: string) => ({ type: 'heading', x: 0, y: 0, w: 12, h: 1, props: { text } });

/** Somebody who was never here: no session, a browser as it came. */
const visitor = (browser: Browser, more = {}) => browser.newContext({ ...more, storageState: { cookies: [], origins: [] } });

/** Gives an app an address of its own, and says where people open it there. */
async function give(page: Page, s: Shop, baseURL: string | undefined): Promise<string> {
	const domain = `app-${s.id.slice(-8)}.localhost`;
	const r = await page.request.put(`${s.api}/apps/${s.id}/address`, { headers: H, data: { domain } });
	expect(r.ok(), await r.text()).toBeTruthy();
	return `http://${domain}:${new URL(baseURL!).port}`;
}

for (const mode of ['light', 'dark'] as const) {
	// How the address is doing is the server's to say, and is played here: a
	// name of the internet leads nowhere from a test.
	test(`the address is written in the app's settings, which say how it is (${mode})`, async ({ page }) => {
		await theme(page, mode);
		const s = await shop(page);
		const now = { domain: '', url: '', state: 'off', message: '', https: 'own' };
		await page.route(`**/apps/${s.id}/address`, async (r) => {
			if (r.request().method() === 'PUT') {
				const { domain } = r.request().postDataJSON();
				if (domain.startsWith('taken'))
					return r.fulfill({ status: 400, json: { error: { code: 'invalid', field: 'domain', message: `domain: ${domain} is already the address of another app of this server` } } });
				Object.assign(now, { domain, state: domain ? 'waiting' : 'off', message: domain && 'The certificate is being asked for.' });
			}
			await r.fulfill({ json: now });
		});
		try {
			await page.goto(`/apps/${s.id}/edit`);
			await choose(page, 'App settings');
			const settings = page.getByRole('dialog');
			const field = settings.getByLabel('Address of its own');
			const save = settings.getByRole('button', { name: 'Save' });
			const status = settings.getByRole('status');
			await expect(field).toHaveValue('');
			await expect(save).toBeDisabled();
			await expect(status).toHaveCount(0);

			await field.fill('taken.example.com');
			await save.click();
			await expect(settings.getByText('taken.example.com is already the address of another app of this server')).toBeVisible();
			await expect(field).toHaveAttribute('aria-invalid', 'true');
			await field.scrollIntoViewIfNeeded();
			await shot(page, `app-address-taken-${mode}`);

			// What is pasted from the browser is as good as the name alone.
			await field.fill('https://Shop.example.com/menu');
			await save.click();
			await expect(field).toHaveValue('shop.example.com');
			await expect(status).toContainText('The certificate is being asked for.');
			await expect(save).toBeDisabled();
			await shot(page, `app-address-waiting-${mode}`);

			// It is looked at again until it works.
			Object.assign(now, { state: 'ok', url: 'https://shop.example.com', message: '' });
			await expect(status).toContainText('The app answers at this address.', { timeout: 8000 });
			await expect(status).toContainText('capiflow itself does the HTTPS of this address.');
			await expect(status.getByRole('link', { name: 'https://shop.example.com' })).toHaveAttribute('href', 'https://shop.example.com');
			await noSidewaysScroll(page);
			await status.scrollIntoViewIfNeeded();
			await shot(page, `app-address-works-${mode}`);

			// Links to it stop working without it, so it asks.
			const ask = page.getByRole('alertdialog');
			await field.fill('');
			await save.click();
			await expect(ask).toContainText('Take away the address shop.example.com?');
			await ask.getByRole('button', { name: 'Cancel' }).click();
			await expect(field).toHaveValue('shop.example.com');
			await field.fill('');
			await save.click();
			await ask.getByRole('button', { name: 'Remove' }).click();
			await expect(status).toHaveCount(0);
			await expect(field).toHaveValue('');
			expect(now.domain).toBe('');
		} finally {
			await s.remove();
		}
	});
}

// An app at an address of its own is its maker's site: the panel's notices
// have no place there, and neither has the panel.
test('an app at its own address shows only the app', async ({ page, browser, baseURL }) => {
	const s = await shop(
		page,
		() => [
			{ title: 'Home', path: '', blocks: [heading('Welcome in'), { type: 'text', x: 0, y: 1, w: 12, h: 2, props: { text: 'See the [prices](/prices).' } }] },
			{ title: 'Prices', path: 'prices', blocks: [heading('What it costs')] }
		],
		{ access: 'public' }
	);
	const guest = await visitor(browser, { baseURL });
	try {
		const home = await give(page, s, baseURL);
		const site = await guest.newPage();
		// The notice does show on the panel's own pages.
		await site.goto('/login');
		await expect(site.getByRole('region', { name: 'Privacy and cookies' })).toBeVisible();
		await site.goto(home);
		await expect(site.getByRole('heading', { name: 'Welcome in' })).toBeVisible();
		await site.waitForTimeout(500);
		await expect(site.getByRole('region', { name: 'Privacy and cookies' })).toHaveCount(0);

		await site.getByRole('link', { name: 'prices', exact: true }).click();
		await expect(site.getByRole('heading', { name: 'What it costs' })).toBeVisible();
		expect(site.url()).toBe(home + '/prices');
		await site.reload();
		await expect(site.getByRole('heading', { name: 'What it costs' })).toBeVisible();
		await noSidewaysScroll(site);
		// A page of the panel is none of the app's.
		await site.goto(home + '/settings');
		await expect(site.getByText('Page not found')).toBeVisible();
	} finally {
		await guest.close();
		await s.remove();
	}
});

test('an app for members asks who comes at its own address', async ({ page, browser, baseURL }) => {
	const s = await shop(page, () => [{ title: 'Home', path: '', blocks: [heading('Only for the team')] }], { access: 'internal' });
	const guest = await visitor(browser);
	try {
		const home = await give(page, s, baseURL);
		const site = await guest.newPage();
		await site.goto(home);
		await site.getByLabel('E-mail').fill('person@example.test');
		await site.getByLabel('Password').fill(process.env.E2E_PASSWORD!);
		await site.getByRole('button', { name: 'Sign in' }).click();
		await expect(site.getByRole('heading', { name: 'Only for the team' })).toBeVisible();
		expect(site.url()).toBe(home + '/');
	} finally {
		await guest.close();
		await s.remove();
	}
});

// Who comes for an app never chose a theme: its pages follow their device, at
// the panel's address or at one of its own. The panel starts dark all the same.
for (const scheme of ['light', 'dark'] as const) {
	test(`an app opens in the theme of its visitor's device (${scheme})`, async ({ page, browser, baseURL, isMobile }) => {
		const cards = ['Steps', 'Apps', 'Tables'].map((title, i) => ({ type: 'card', x: i * 4, y: 3, w: 4, h: 3, props: { title, text: `What ${title.toLowerCase()} are for.`, link: 'https://example.com' } }));
		const blocks = [heading('Welcome in'), { type: 'text', x: 0, y: 1, w: 12, h: 2, props: { text: 'Pick a part to start with.' } }, ...cards];
		const s = await shop(page, () => [{ title: 'Home', path: '', blocks }], { access: 'public' });
		const guest = await visitor(browser, { baseURL, colorScheme: scheme });
		try {
			const home = await give(page, s, baseURL);
			const site = await guest.newPage();
			const dark = () => site.evaluate(() => document.documentElement.classList.contains('dark'));
			for (const address of [`/apps/${s.id}`, home]) {
				await site.goto(address);
				await expect(site.getByRole('heading', { name: 'Welcome in' })).toBeVisible();
				await expect.poll(dark).toBe(scheme === 'dark');
			}
			if (process.env.SHOTS) await site.screenshot({ path: `${process.env.SHOTS}/visitor-${isMobile ? 'phone' : 'desktop'}-${scheme}.png` });
			await site.goto('/login');
			await expect(site.locator('input').first()).toBeVisible();
			await expect.poll(dark).toBe(true);
		} finally {
			await guest.close();
			await s.remove();
		}
	});
}
