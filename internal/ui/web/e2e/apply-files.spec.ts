import { test, expect, noSidewaysScroll, shot, theme } from './fixtures';
import { box, KEY } from './box';
import { gitHost } from './githost';

const H = { 'X-Requested-With': 'capiflow' };

// A push to a repository changes the workspace and the capibox: the files of
// a folder are applied. A wrong file is named with the reason, a right one
// says what it changed, and the activity says for whom.
for (const mode of ['dark', 'light'] as const) {
	test(`a step applies the files of a repository (${mode})`, async ({ page, isMobile }) => {
		await theme(page, mode);
		const b = await box();
		const git = await gitHost();
		const tag = `${mode}-${isMobile ? 'phone' : 'desktop'}-${Date.now()}`;
		const post = async (path: string, data: object) => {
			const r = await page.request.post('/api/v1' + path, { headers: H, data });
			expect(r.ok(), await r.text()).toBeTruthy();
			return r.json();
		};
		const { id: ws } = await post('/workspaces', { name: `Deploys ${tag}` });
		await page.addInitScript((id) => localStorage.setItem('capiflow.ws', id), ws);
		await post(`/workspaces/${ws}/credentials`, { type: 'capibox', name: 'Box of the shop', data: { url: b.url, apiKey: KEY } });
		const { id } = await post(`/workspaces/${ws}/workflows`, {
			name: 'Deploy the shop',
			graph: {
				nodes: [
					{ id: 'a', type: 'trigger.manual', name: 'Start', params: {}, position: { x: 0, y: 0 } },
					{ id: 'b', type: 'files.apply', name: 'Apply files', params: { repository: git.url, ref: 'main', provider: 'gitea' }, position: { x: 400, y: 0 } }
				],
				edges: [{ id: '1', source: 'a', sourcePort: 'main', target: 'b', targetPort: 'main' }]
			}
		});
		const open = async () => {
			if (isMobile) await page.getByRole('listitem').getByRole('button', { name: 'Apply files' }).first().click();
			else await page.locator('.svelte-flow__node').filter({ hasText: 'Apply files' }).dblclick();
		};
		const orders = 'table: orders\ncolumns:\n  - { name: item, type: text }\n';
		const shop = `kind: container\nname: shop-${mode}\nimage: ghcr.io/example/shop:2\n`;
		try {
			await page.goto(`/workflow/${id}`);
			// The step says on the canvas which files it applies.
			await expect(page.getByText('deploy', { exact: true }).last()).toBeVisible();
			await open();
			await expect(page.getByLabel('Folder or file')).toHaveValue('deploy');
			await expect(page.getByLabel('Secrets the files may use')).toHaveValue('');
			await expect(page.getByLabel('Wait until it works')).toBeChecked();
			const dryRun = page.getByLabel('Only say what would change');
			await expect(dryRun).toBeHidden();
			await page.getByRole('button', { name: 'Advanced' }).click();
			await expect(dryRun).not.toBeChecked();
			await noSidewaysScroll(page);
			await shot(page, 'apply-files-settings');

			git.files = { 'deploy/shop.yaml': `${orders}---\n${shop}values: { GREETING: hello }\n` };
			await page.goto(`/workflow/${id}`);
			await page.getByRole('button', { name: 'Test run' }).click();
			await expect(page.getByText(/deploy\/shop\.yaml.*values: unknown field/)).toBeVisible();
			await shot(page, 'apply-files-refused');

			git.files = { 'deploy/shop.yaml': `${orders}---\n${shop}` };
			await page.getByRole('button', { name: 'Test run' }).click();
			await open();
			await page.getByRole('tab', { name: 'Output' }).click();
			await expect(page.getByText('created', { exact: true })).toHaveCount(2);
			await shot(page, 'apply-files-output');
			expect(b.applied.has(`container/shop-${mode}`)).toBe(true);
			const tables = await (await page.request.get(`/api/v1/workspaces/${ws}/tables`, { headers: H })).json();
			expect(tables.map((t: { name: string }) => t.name)).toContain('orders');

			await page.goto('/executions?view=activity');
			await expect(page.getByText('step Apply files').first()).toBeVisible();
			await expect(page.getByText('on behalf of Test person').first()).toBeVisible();
			await noSidewaysScroll(page);
			await shot(page, 'apply-files-activity');
		} finally {
			await b.close();
			await git.close();
		}
	});
}
