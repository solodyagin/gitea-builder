import { test, expect, workspace } from './fixtures';

test('project and pipeline headers stay still from the first scroll pixel and redundant return controls are removed', async ({ page }, testInfo) => {
	await page.route('**/api/builds/900', (route) =>
		route.fulfill({
			json: {
				id: 900,
				project_id: 900,
				project: { id: 900, name: 'Stable pipeline', repo_url: 'https://example.org/stable.git', owner_id: null, icon: '' },
				commit_message: 'Check fixed header',
				commit_sha: '',
				commit_author: '',
				ref: 'main',
				status: 'pending',
				steps: [],
				queued_at: new Date().toISOString(),
				started_at: null,
				finished_at: null,
			},
		})
	);
	await page.route('**/api/projects/900/releases*', (route) => route.fulfill({ json: { items: [], next_cursor: '' } }));
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(page).toHaveURL(/builds/);
	for (const theme of ['light', 'dark']) {
		await page.evaluate((value) => {
			localStorage.setItem('builder_theme', value);
			window.dispatchEvent(new StorageEvent('storage', { key: 'builder_theme' }));
		}, theme);
		for (const path of ['/projects/new', '/builds/900']) {
			await page.setViewportSize({ width: 1440, height: 1200 });
			await page.goto(path);
			const header = workspace(page).locator('.page-header');
			await expect(header).toContainText(path.startsWith('/projects') ? 'Новый проект' : 'Stable pipeline');
			await expect(header).toHaveCSS('position', 'sticky');
			await expect(workspace(page).getByRole('button', { name: 'Все сборки', exact: true })).toHaveCount(0);
			await expect(workspace(page).getByRole('button', { name: 'К списку проектов', exact: true })).toHaveCount(0);
			const positions = await header.evaluate(async (el) => {
				document.querySelector<HTMLElement>('.page')!.style.minHeight = '3000px';
				const positions: number[] = [];
				for (const y of [0, 1, 2, 5, 24, 34, 100, 400, 20, 0]) {
					window.scrollTo(0, y);
					await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
					positions.push(el.getBoundingClientRect().top);
				}
				return positions;
			});
			expect(positions.every((position) => Math.abs(position) < 1)).toBe(true);
			await page.screenshot({ path: testInfo.outputPath(`fixed-${path.startsWith('/projects') ? 'project' : 'pipeline'}-${theme}.png`) });
		}
	}
	await page.goto('/projects/900/notifications');
	await expect(workspace(page).getByRole('link', { name: 'Проекты', exact: true })).toHaveCount(0);
});

test('settings cards use two columns on wide screens and one on narrow screens', async ({ page }, testInfo) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	const grid = workspace(page).locator('.settings-grid');
	for (const width of [1440, 390]) {
		await page.setViewportSize({ width, height: 1000 });
		await expect(grid).toBeVisible();
		await expect.poll(() => grid.evaluate((el) => getComputedStyle(el).gridTemplateColumns.split(' ').length)).toBe(width === 1440 ? 2 : 1);
		expect(await grid.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
		await page.screenshot({ path: testInfo.outputPath(`settings-columns-${width}.png`) });
	}
});
