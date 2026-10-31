import { test, expect } from './fixtures';

test('shows the running server version after login and page reload', async ({ page, request }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await expect(page).toHaveURL(/builds/);
	await expect(page.locator('.topbar')).toHaveCount(0);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const response = await request.get('/api/version', { headers: { Authorization: `Bearer ${token}` } });
	expect(response.status()).toBe(200);
	expect(response.headers()['cache-control']).toBe('no-store');
	const { version } = await response.json();
	expect(version).toMatch(/^[0-9a-f]{7}(-dirty)?$/);
	await expect(page.locator('.sidebar-bottom .version')).toHaveText(`SELF-HOSTED · ${version}`);
	await page.reload();
	await expect(page.locator('.sidebar-bottom .version')).toHaveText(`SELF-HOSTED · ${version}`);
	await page.screenshot({ path: 'test-results/server-version.png', fullPage: true });
});

for (const theme of ['light', 'dark'] as const) {
	test(`keeps a long sidebar version within its bounds in the ${theme} theme`, async ({ page }) => {
		const version = `v1.2.0-${'1234567890'.repeat(10)}-dirty`;
		await page.addInitScript((theme) => localStorage.setItem('builder_theme', theme), theme);
		await page.route('**/api/version', (route) => route.fulfill({ json: { version } }));
		await page.goto('/login');
		await page.locator('input[autocomplete="username"]').fill('admin');
		await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
		await page.getByRole('button', { name: 'Войти' }).click();
		await expect(page).toHaveURL(/builds/);
		await expect(page.locator('html')).toHaveClass(theme === 'dark' ? 'dark' : '');
		expect(await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--el-color-primary').trim())).toBe(theme === 'dark' ? '#55cbaa' : '#17896b');
		const versionLabel = page.locator('.sidebar-bottom .version');
		await expect(versionLabel).toHaveText(`SELF-HOSTED · ${version}`);
		await expect(page.locator('.topbar')).toHaveCount(0);

		for (const width of [1280, 1100]) {
			await page.setViewportSize({ width, height: 900 });
			await expect(versionLabel).toBeVisible();
			const bounds = await versionLabel.evaluate((element) => ({ scrollWidth: element.scrollWidth, clientWidth: element.clientWidth }));
			expect(bounds.scrollWidth).toBeLessThanOrEqual(bounds.clientWidth);
			const profile = await page.locator('.sidebar-bottom button').boundingBox();
			const label = await versionLabel.boundingBox();
			expect(profile).not.toBeNull();
			expect(label).not.toBeNull();
			expect(label!.y).toBeGreaterThanOrEqual(profile!.y + profile!.height);
			await page.screenshot({ path: `test-results/sidebar-version-${theme}-${width}.png`, fullPage: true });
		}

		await page.setViewportSize({ width: 760, height: 900 });
		await expect(page.locator('.sidebar-bottom')).toBeHidden();
		await expect(versionLabel).toBeHidden();
		await page.screenshot({ path: `test-results/sidebar-version-${theme}-760.png`, fullPage: true });
	});
}
