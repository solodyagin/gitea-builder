import { test, expect, workspace } from './fixtures';

test.use({ timezoneId: 'Europe/Berlin' });

test('build period uses local dates and clears each boundary independently', async ({ page }, testInfo) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await expect(page).toHaveURL(/builds/);
	await page.route('**/api/builds?*', (route) => route.fulfill({ json: { items: [], next_cursor: '' } }));
	const from = workspace(page).getByRole('combobox', { name: 'С даты', exact: true });
	const to = workspace(page).getByRole('combobox', { name: 'По дату', exact: true });
	await from.fill('06.11.2026 09:15');
	await from.press('Enter');
	await from.press('Escape');
	const filtered = page.waitForRequest((request) => {
		const url = new URL(request.url());
		return url.pathname === '/api/builds' && url.searchParams.has('from') && url.searchParams.has('to');
	});
	await to.fill('06.11.2026 18:45');
	await to.press('Enter');
	await to.press('Escape');
	const params = new URL((await filtered).url()).searchParams;
	expect(params.get('from')).toBe('2026-11-06T08:15:00.000Z');
	expect(params.get('to')).toBe('2026-11-06T17:45:00.000Z');
	for (const theme of ['light', 'dark']) {
		await page.evaluate((theme) => {
			localStorage.setItem('builder_theme', theme);
			document.documentElement.classList.toggle('dark', theme === 'dark');
		}, theme);
		for (const width of [1440, 390]) {
			await page.setViewportSize({ width, height: 844 });
			await from.click();
			const panel = workspace(page).locator('.el-picker-panel:visible');
			await expect(panel.getByText('Ноябрь', { exact: true })).toBeVisible();
			await expect(panel.getByRole('button', { name: 'Ок', exact: true })).toBeVisible();
			await page.screenshot({ path: testInfo.outputPath(`build-dates-${theme}-${width}.png`), fullPage: true, animations: 'disabled' });
			await from.press('Escape');
			expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
		}
	}
	for (const [index, picker] of [from, to].entries()) {
		const cleared = page.waitForRequest((request) => {
			const url = new URL(request.url());
			return url.pathname === '/api/builds' && !url.searchParams.has('from') && url.searchParams.has('to') === (index === 0);
		});
		await picker.hover();
		await workspace(page).locator('.el-date-editor').nth(index).locator('.clear-icon').click();
		await cleared;
		await expect(picker).toHaveValue('');
		await expect(to).toHaveValue(index === 0 ? '06.11.2026 18:45' : '');
	}
});
