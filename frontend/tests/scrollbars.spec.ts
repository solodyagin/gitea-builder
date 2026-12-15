import { test, expect, workspace } from './fixtures';

for (const theme of ['light', 'dark'] as const) {
	test(`page and help scrollbars support keyboard navigation in ${theme} theme`, async ({ page }) => {
		await page.emulateMedia({ colorScheme: theme });
		await page.route('**/api/me', async (route) => {
			const response = await route.fetch();
			await route.fulfill({ response, json: { ...(await response.json()), theme } });
		});
		await page.goto('/login');
		await page.locator('input[autocomplete="username"]').fill('admin');
		await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
		await page.getByRole('button', { name: 'Войти', exact: true }).click();
		await expect(page).toHaveURL(/builds/);
		await page.goto('/help/usage');
		const content = workspace(page);
		const scroll = content.locator('.workspace-page-scroll > .el-scrollbar__wrap');
		await expect(scroll).toHaveCSS('scrollbar-width', 'none');
		await expect(content.locator('html')).toHaveCSS('color-scheme', theme);
		await scroll.focus();
		await scroll.press('PageDown');
		await expect.poll(() => scroll.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
		expect(await scroll.evaluate(() => document.documentElement.scrollTop)).toBe(0);
		await expect(content.locator('.page-header')).toBeInViewport();

		const aside = content.locator('.page-layout-aside .el-scrollbar__wrap');
		await aside.focus();
		await aside.press('End');
		await expect.poll(() => aside.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
		await page.emulateMedia({ forcedColors: 'active' });
		await expect(scroll).toHaveCSS('scrollbar-width', 'auto');
		await expect(content.locator('.workspace-page-scroll > .el-scrollbar__bar.is-vertical')).toBeHidden();
		await page.emulateMedia({ forcedColors: 'none' });
		await page.setViewportSize({ width: 390, height: 844 });
		await expect(content.locator('.page-layout-aside .el-scrollbar__wrap')).not.toHaveCSS('max-height', /px/);
		await expect.poll(() => scroll.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
	});
}
