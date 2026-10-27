import { test, expect } from '@playwright/test';

test('shows the running server version after login and page reload', async ({ page, request }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await expect(page).toHaveURL(/builds/);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const response = await request.get('/api/version', { headers: { Authorization: `Bearer ${token}` } });
	expect(response.status()).toBe(200);
	expect(response.headers()['cache-control']).toBe('no-store');
	const { version } = await response.json();
	expect(version).toMatch(/^[0-9a-f]{7}(-dirty)?$/);
	await expect(page.locator('.version')).toHaveText(`SELF-HOSTED · ${version}`);
	await page.reload();
	await expect(page.locator('.version')).toHaveText(`SELF-HOSTED · ${version}`);
	await page.screenshot({ path: 'test-results/server-version.png', fullPage: true });
});
