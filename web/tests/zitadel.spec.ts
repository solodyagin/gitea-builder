import { test, expect } from './fixtures';

test('Zitadel login shows a code and opens the workspace after confirmation', async ({ page }) => {
	await page.route('**/api/auth/providers', (route) => route.fulfill({ json: { zitadel: true } }));
	await page.route('**/api/auth/zitadel/device', (route) =>
		route.fulfill({
			json: {
				flow_id: 'test-flow',
				user_code: 'TEST-CODE',
				verification_uri: 'https://identity.example/device',
				verification_uri_complete: 'https://identity.example/device?user_code=TEST-CODE',
				expires_in: 60,
				interval: 5,
			},
		})
	);
	await page.route('**/api/auth/zitadel/token', (route) => route.fulfill({ json: { access_token: 'local-session-token' } }));
	await page.route('**/api/me', (route) => route.fulfill({ json: { id: 2, username: 'zitadel-user', role: 'viewer' } }));
	await page.route('**/api/version', (route) => route.fulfill({ json: { version: 'browser-test' } }));
	await page.route('**/api/builds?*', (route) => route.fulfill({ json: { items: [], next_cursor: '' } }));
	await page.route('**/api/projects', (route) => route.fulfill({ json: { items: [] } }));
	await page.goto('/login');
	await page.getByRole('button', { name: 'Войти через Zitadel' }).click();
	await expect(page.getByRole('status')).toContainText('TEST-CODE');
	await expect(page.getByRole('link', { name: 'Открыть Zitadel' })).toHaveAttribute('href', 'https://identity.example/device?user_code=TEST-CODE');
	await page.screenshot({ path: 'test-results/zitadel-device-login.png', fullPage: true });
	// Первый опрос выполняется через 5 секунд; ожидание должно учитывать и ответы API.
	await expect(page).toHaveURL(/\/builds$/, { timeout: 15000 });
	await expect(page.getByRole('heading', { name: /Сборки/ })).toBeVisible();
	expect(await page.evaluate(() => localStorage.getItem('gb_access'))).toBe('local-session-token');
});

test('Zitadel login can be cancelled and is hidden when disabled', async ({ page }) => {
	await page.route('**/api/auth/providers', (route) => route.fulfill({ json: { zitadel: true } }));
	await page.route('**/api/auth/zitadel/device', (route) =>
		route.fulfill({
			json: {
				flow_id: 'test-flow',
				user_code: 'TEST-CODE',
				verification_uri: 'https://identity.example/device',
				expires_in: 60,
				interval: 5,
			},
		})
	);
	await page.goto('/login');
	await page.getByRole('button', { name: 'Войти через Zitadel' }).click();
	await expect(page.getByRole('status')).toContainText('TEST-CODE');
	await page.getByRole('button', { name: 'Отменить вход' }).click();
	await expect(page.getByRole('status')).toHaveCount(0);
	await page.route('**/api/auth/providers', (route) => route.fulfill({ json: { zitadel: false } }));
	await page.reload();
	await expect(page.getByRole('button', { name: 'Войти через Zitadel' })).toHaveCount(0);
});
