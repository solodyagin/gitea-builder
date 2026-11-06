import { test, expect, workspace } from './fixtures';

test.use({ timezoneId: 'Europe/Berlin' });

for (const journal of ['auth-events', 'audit-events']) {
	test(`${journal} selects local dates with Russian Element Plus controls`, async ({ page }) => {
		await page.goto('/login');
		await page.locator('input[autocomplete="username"]').fill('admin');
		await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
		await page.getByRole('button', { name: /^Войти/ }).click();
		await expect(page).toHaveURL(/builds/);
		await page.route(`**/api/${journal}**`, (route) => route.fulfill({ json: { items: [], next_cursor: '' } }));
		await page.goto(`/${journal}`);
		const from = workspace(page).getByRole('combobox', { name: 'Начало периода' });
		const to = workspace(page).getByRole('combobox', { name: 'Конец периода' });
		await from.fill('06.11.2026 09:15');
		await from.press('Enter');
		await from.press('Escape');
		await to.fill('06.11.2026 18:45');
		await to.press('Enter');
		await to.press('Escape');
		const request = page.waitForRequest((request) => request.url().includes(`/api/${journal}?`) && request.url().includes('from='));
		await workspace(page).getByRole('button', { name: 'Найти', exact: true }).click();
		const params = new URL((await request).url()).searchParams;
		expect(params.get('from')).toBe('2026-11-06T08:15:00.000Z');
		expect(params.get('to')).toBe('2026-11-06T17:45:00.000Z');

		for (const theme of ['light', 'dark']) {
			await page.evaluate((theme) => {
				localStorage.setItem('builder_theme', theme);
				document.documentElement.classList.toggle('dark', theme === 'dark');
			}, theme);
			for (const width of [1280, 390]) {
				await page.setViewportSize({ width, height: 844 });
				await from.click();
				const panel = workspace(page).locator('.el-picker-panel:visible');
				await expect(panel.getByText('Ноябрь', { exact: true })).toBeVisible();
				await expect(panel.getByRole('button', { name: 'Ок', exact: true })).toBeVisible();
				await page.screenshot({ path: `test-results/${journal}-${theme}-${width}.png`, fullPage: true, animations: 'disabled' });
				await from.press('Escape');
				expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
			}
		}
		await page.setViewportSize({ width: 1280, height: 844 });
		await from.click();
		const panel = workspace(page).locator('.el-picker-panel:visible');
		await panel.locator('td.available').filter({ hasText: /^10$/ }).click();
		await panel.getByRole('button', { name: 'Ок', exact: true }).click();
		await expect(from).toHaveValue('10.11.2026 09:15');
		await from.click();
		await panel.getByPlaceholder('Выбрать время').click();
		const time = workspace(page).locator('.el-time-panel:visible');
		await expect(time.locator('.el-time-spinner__wrapper')).toHaveCount(2);
		await time.locator('.el-time-spinner__wrapper').first().getByText('10', { exact: true }).click();
		await time.getByRole('button', { name: 'Ок', exact: true }).click();
		await expect(time).toBeHidden();
		await panel.getByRole('button', { name: 'Ок', exact: true }).click();
		await expect(from).toHaveValue('10.11.2026 10:15');
		await from.hover();
		await workspace(page).locator('.el-date-editor').first().locator('.clear-icon').click();
		await expect(from).toHaveValue('');
		await expect(to).toHaveValue('06.11.2026 18:45');
		await workspace(page).getByRole('button', { name: 'Сбросить', exact: true }).click();
		await expect(to).toHaveValue('');
	});
}
