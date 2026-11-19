import { test, expect, workspace } from './fixtures';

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
	await page.route('**/api/auth/refresh', (route) => route.fulfill({ json: { access_token: 'local-session-token' } }));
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
	await expect(workspace(page).getByRole('heading', { name: /Сборки/ })).toBeVisible();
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

test('Zitadel account without a permitted role shows the server error without creating a session', async ({ page }) => {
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
	await page.route('**/api/auth/zitadel/token', (route) =>
		route.fulfill({ status: 403, json: { error: 'Zitadel account has no permitted role or is disabled; contact an administrator' } })
	);
	await page.goto('/login');
	await page.getByRole('button', { name: 'Войти через Zitadel' }).click();
	await expect(page.getByRole('alert')).toContainText('Zitadel account has no permitted role or is disabled; contact an administrator', { timeout: 15000 });
	await expect(page.getByRole('status')).toHaveCount(0);
	await expect(page).toHaveURL(/\/login$/);
	expect(await page.evaluate(() => localStorage.getItem('gb_access'))).toBeNull();
	await page.screenshot({ path: 'test-results/zitadel-unlinked.png', fullPage: true });
});

test('administrator submits the exact Zitadel subject without a local password', async ({ page }) => {
	// API подменён только для проверки формы; права и сохранение issuer проверяются Go-тестами.
	await page.addInitScript(() => localStorage.setItem('gb_access', 'browser-test-session'));
	await page.route('**/api/me', (route) => route.fulfill({ json: { id: 1, username: 'admin', role: 'admin' } }));
	await page.route('**/api/version', (route) => route.fulfill({ json: { version: 'browser-test' } }));
	const user = { id: 2, username: 'zitadel-demo', role: 'viewer', zitadel_subject: '123456789012345678', zitadel_issuer: 'https://identity.example' };
	let saved = false;
	await page.route('**/api/users', async (route) => {
		if (route.request().method() === 'POST') {
			saved = true;
			await route.fulfill({ status: 201, json: user });
		} else await route.fulfill({ json: { items: saved ? [user] : [] } });
	});
	await page.goto('/users');
	await workspace(page).getByRole('button', { name: 'Добавить пользователя', exact: true }).click();
	const dialog = workspace(page).getByRole('dialog');
	await dialog.getByLabel('Имя пользователя').fill(user.username);
	await dialog.getByRole('button', { name: 'Привязать к Zitadel', exact: true }).click();
	await dialog.getByLabel('Zitadel User ID (subject)').fill(user.zitadel_subject);
	await page.screenshot({ path: 'test-results/zitadel-user-binding.png', fullPage: true, animations: 'disabled' });
	const submission = page.waitForRequest((request) => request.url().endsWith('/api/users') && request.method() === 'POST');
	await dialog.getByRole('button', { name: 'Сохранить пользователя' }).click();
	expect((await submission).postDataJSON()).toMatchObject({ username: user.username, zitadel_subject: user.zitadel_subject });
	await expect(dialog).toBeHidden();
	await expect(workspace(page).getByRole('row').filter({ hasText: user.username })).toBeVisible();
});

test('administrator converts a Zitadel account with a new password and explicit local rights', async ({ page }) => {
	await page.addInitScript(() => localStorage.setItem('gb_access', 'browser-test-session'));
	await page.route('**/api/me', (route) => route.fulfill({ json: { id: 1, username: 'admin', role: 'admin' } }));
	await page.route('**/api/version', (route) => route.fulfill({ json: { version: 'browser-test' } }));
	const user = { id: 2, username: 'zitadel-demo', role: 'viewer', zitadel_subject: '123456789012345678', zitadel_issuer: 'https://identity.example' };
	let converted = false;
	await page.route('**/api/users', (route) => route.fulfill({ json: { items: [{ ...user, zitadel_subject: converted ? '' : user.zitadel_subject }] } }));
	await page.route('**/api/users/2', async (route) => {
		converted = true;
		await route.fulfill({ json: { ...user, zitadel_subject: '', zitadel_issuer: '' } });
	});
	await page.goto('/users');
	await workspace(page).getByRole('row').filter({ hasText: user.username }).getByRole('button', { name: 'Изменить' }).click();
	const dialog = workspace(page).getByRole('dialog');
	await expect(dialog.getByLabel('Zitadel User ID (subject)')).toBeDisabled();
	await expect(dialog.getByRole('combobox')).toBeDisabled();
	await expect(dialog.getByRole('checkbox', { name: 'Администратор', exact: true })).toHaveCount(0);
	await page.screenshot({ path: 'test-results/zitadel-managed-user.png', fullPage: true, animations: 'disabled' });
	await dialog.getByRole('button', { name: 'Преобразовать в локального', exact: true }).click();
	await expect(dialog.getByLabel('Zitadel User ID (subject)')).toHaveCount(0);
	await expect(dialog.getByRole('combobox')).toBeEnabled();
	await page.screenshot({ path: 'test-results/zitadel-convert-user.png', fullPage: true, animations: 'disabled' });
	await dialog.getByLabel('Пароль (не менее 12 символов)', { exact: true }).fill('converted-password');
	await dialog.locator('.el-select').click();
	await workspace(page).getByRole('option', { name: 'Разработчик (developer)' }).click();
	const submission = page.waitForRequest((request) => request.url().endsWith('/api/users/2') && request.method() === 'PATCH');
	await dialog.getByRole('button', { name: 'Сохранить пользователя' }).click();
	const payload = (await submission).postDataJSON();
	expect(payload).toMatchObject({ zitadel_subject: '', password: 'converted-password', role: 'developer' });
	await expect(dialog).toBeHidden();
	await expect(workspace(page).getByRole('row').filter({ hasText: user.username })).toContainText('Локальный');
});

test('Zitadel user cannot change a local password in settings', async ({ page }) => {
	await page.addInitScript(() => localStorage.setItem('gb_access', 'browser-test-session'));
	await page.route('**/api/me', (route) => route.fulfill({ json: { id: 2, username: 'zitadel-demo', role: 'viewer', zitadel_subject: 'subject' } }));
	await page.route('**/api/version', (route) => route.fulfill({ json: { version: 'browser-test' } }));
	await page.goto('/settings');
	await expect(workspace(page).getByRole('heading', { name: 'Вход через Zitadel', exact: true })).toBeVisible();
	await expect(workspace(page).getByRole('button', { name: 'Сменить пароль' })).toHaveCount(0);
	await expect(workspace(page).getByLabel('Текущий пароль')).toHaveCount(0);
});
