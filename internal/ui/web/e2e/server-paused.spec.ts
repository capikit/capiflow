import { test, expect, noSidewaysScroll, theme } from './fixtures';

// A copy of a server opened with --paused says so on every screen.
for (const mode of ['light', 'dark'] as const)
	test(`a paused server says it is paused (${mode})`, async ({ page }, info) => {
		await theme(page, mode);
		await page.route('**/api/v1/auth/me', async (route) => {
			const res = await route.fetch();
			await route.fulfill({ response: res, json: { ...(await res.json()), paused: true } });
		});
		const notice = page.getByRole('status').filter({ hasText: 'This server is paused' });
		for (const name of ['Apps', 'Data']) {
			await page.goto('/' + name.toLowerCase());
			await expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
			await expect(notice).toBeVisible();
			await noSidewaysScroll(page);
		}
		if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/paused-${info.project.name}-${mode}.png` });
	});

test('a server that works says nothing about a pause', async ({ page }) => {
	await page.goto('/data');
	await expect(page.getByRole('heading', { level: 1, name: 'Data' })).toBeVisible();
	await expect(page.getByText('This server is paused')).toHaveCount(0);
});
