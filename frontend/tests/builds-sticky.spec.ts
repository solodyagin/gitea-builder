import { test, expect, workspace } from './fixtures';

test('build header sticks when it fits, releases on short screens and keeps filters usable', async ({ page }, testInfo) => {
	await page.route('**/api/builds?*', (route) =>
		route.fulfill({
			json: {
				items: Array.from({ length: 30 }, (_, index) => ({
					id: index + 1,
					project_id: 1,
					project: { id: 1, name: 'Sticky panel test', icon: '', owner_id: null },
					commit_sha: '',
					commit_message: `Build ${index + 1}`,
					commit_author: '',
					ref: 'main',
					status: 'success',
					queued_at: '2026-11-11T08:00:00Z',
					started_at: null,
					finished_at: null,
					steps: [],
				})),
				next_cursor: '',
			},
		})
	);
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	const header = workspace(page).locator('.page-header');
	await expect(workspace(page).locator('.build-card')).toHaveCount(30);
	for (const theme of ['light', 'dark']) {
		await page.evaluate((theme) => {
			localStorage.setItem('builder_theme', theme);
			window.dispatchEvent(new StorageEvent('storage', { key: 'builder_theme' }));
		}, theme);
		await expect(workspace(page).locator('html')).toHaveClass(theme === 'dark' ? 'dark' : '');
		for (const width of [1440, 390]) {
			await page.setViewportSize({ width, height: 1400 });
			await expect(header).toHaveCSS('position', 'sticky');
			await header.evaluate(() => document.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollTo(0, 700));
			await expect.poll(() => header.evaluate((el) => Math.round(el.getBoundingClientRect().top))).toBe(0);
			await expect(header.locator('.page-title')).toBeVisible();
			await expect(header.locator('.summary-grid')).toBeVisible();
			await expect(workspace(page).getByText('ИСТОРИЯ СБОРОК', { exact: true })).toBeInViewport();
			await expect(workspace(page).getByText('Новые сверху', { exact: true })).toBeInViewport();
			for (const toggle of await header.locator('.filters-toggle[aria-expanded="false"]:visible').all()) await toggle.click();
			const from = header.getByRole('combobox', { name: 'С даты', exact: true });
			await from.click();
			await expect(workspace(page).locator('.el-picker-panel:visible')).toBeVisible();
			await from.press('Escape');
			await page.screenshot({ path: testInfo.outputPath(`builds-sticky-${theme}-${width}.png`), animations: 'disabled' });
			expect(await header.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
		}
	}
	await page.setViewportSize({ width: 390, height: 400 });
	await expect(header).toHaveCSS('position', 'static');
	await header.evaluate((el) => document.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollBy(0, el.getBoundingClientRect().bottom + 50));
	await expect.poll(() => header.evaluate((el) => el.getBoundingClientRect().bottom)).toBeLessThan(0);
	await expect(workspace(page).locator('.build-card').first()).toBeInViewport();
	await page.setViewportSize({ width: 1440, height: 1000 });
	await page.goto('/x/builds');
	const standaloneHeader = page.locator('.page-header');
	await expect(standaloneHeader).toHaveCSS('position', 'sticky');
	await standaloneHeader.evaluate(() => document.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollTo(0, 700));
	await expect.poll(() => standaloneHeader.evaluate((el) => Math.round(el.getBoundingClientRect().top))).toBe(0);
	await expect(page.getByText('ИСТОРИЯ СБОРОК', { exact: true })).toBeInViewport();
	await expect(page.getByText('Новые сверху', { exact: true })).toBeInViewport();
});
