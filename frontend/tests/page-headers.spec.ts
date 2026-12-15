import { test, expect, workspace } from './fixtures';

test('page headers adapt to viewport height in frames and standalone windows', async ({ page }, testInfo) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(page).toHaveURL(/builds/);
	for (const theme of ['light', 'dark']) {
		await page.evaluate((theme) => {
			localStorage.setItem('builder_theme', theme);
			window.dispatchEvent(new StorageEvent('storage', { key: 'builder_theme' }));
		}, theme);
		for (const path of ['/projects', '/users', '/audit-events', '/settings', '/help/usage']) {
			await page.goto(path);
			const header = workspace(page).locator('.page-header');
			for (const width of [1440, 390]) {
				await page.setViewportSize({ width, height: 1400 });
				await expect(header).toHaveCSS('position', 'sticky');
				await header.evaluate(() => {
					document.querySelector<HTMLElement>('.page')!.style.minHeight = '3000px';
					document.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollTo(0, 600);
				});
				await expect.poll(() => header.evaluate((el) => Math.round(el.getBoundingClientRect().top))).toBe(0);
				await expect(header.getByRole('heading', { level: 1 })).toBeVisible();
				expect(await header.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
				await page.screenshot({ path: testInfo.outputPath(`header-${path.slice(1).replaceAll('/', '-')}-${theme}-${width}.png`) });
			}
		}
	}
	await page.setViewportSize({ width: 390, height: 600 });
	await page.goto('/audit-events');
	await expect(workspace(page).locator('.page-header')).toHaveCSS('position', 'static');
	await page.setViewportSize({ width: 1440, height: 1000 });
	await page.goto('/x/audit-events');
	const header = page.locator('.page-header');
	await expect(header).toHaveCSS('position', 'sticky');
	await header.evaluate(() => {
		document.querySelector<HTMLElement>('.page')!.style.minHeight = '3000px';
		document.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollTo(0, 600);
	});
	await expect.poll(() => header.evaluate((el) => Math.round(el.getBoundingClientRect().top))).toBe(0);
	await header
		.locator('.el-select')
		.filter({ has: page.getByRole('combobox', { name: 'Действие', exact: true }) })
		.click();
	await expect(page.getByRole('option', { name: 'Настройка уведомлений', exact: true })).toBeVisible();
});
