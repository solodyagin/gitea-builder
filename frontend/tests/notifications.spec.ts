import { test, expect, workspace } from './fixtures';
import { generateKeyPairSync } from 'node:crypto';

test('project manager saves webhook subscriptions and verifies signed delivery through the real worker', async ({ page, request, browser }) => {
	const login = await request.post('/api/auth/login', { data: { username: 'admin', password: 'browser-test-password' } });
	expect(login.ok()).toBeTruthy();
	const tokens = await login.json();
	const headers = { Authorization: `Bearer ${tokens.access_token}` };
	const created = await request.post('/api/projects', {
		headers,
		data: { name: 'Webhook notifications', repo_url: 'https://example.org/fixture.git', webhook_secret: 'fixture-webhook-secret' },
	});
	expect(created.ok()).toBeTruthy();
	const project = await created.json();
	const apiPath = `/api/projects/${project.id}/notifications`;
	const settings = await request.get(apiPath, { headers });
	const configuration = await settings.json();
	expect(configuration.enabled).toBe(true);
	expect(configuration.channels).toEqual(['browser-fixture']);
	expect(JSON.stringify(configuration)).not.toContain('secret_env');
	expect(JSON.stringify(configuration)).not.toContain('/hook');

	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await workspace(page).locator('.project-card').filter({ hasText: 'Webhook notifications' }).getByRole('button', { name: 'Уведомления', exact: true }).click();
	await expect(workspace(page).getByRole('heading', { name: 'Уведомления', exact: true })).toBeVisible();
	await workspace(page).getByRole('button', { name: 'Добавить правило', exact: true }).click();
	await expect(workspace(page).getByLabel('Ошибка сборки или деплоя', { exact: true })).toBeChecked();
	await expect(workspace(page).getByLabel('Восстановление после ошибки', { exact: true })).toBeChecked();
	await expect(workspace(page).getByText('Без окружения', { exact: true })).toHaveCount(2);
	await workspace(page).getByRole('button', { name: 'Сохранить правила', exact: true }).click();
	await expect(workspace(page).getByText('Правила уведомлений сохранены', { exact: true })).toBeVisible();
	const saved = await (await request.get(apiPath, { headers })).json();
	expect(saved.rules).toHaveLength(1);
	expect(saved.rules[0].events).toEqual(['build.failed', 'build.recovered']);

	await workspace(page).getByRole('button', { name: 'Отправить тест', exact: true }).click();
	await expect(workspace(page).getByText('Тест поставлен в очередь', { exact: true })).toBeVisible();
	await expect(workspace(page).getByText('Доставлено', { exact: true })).toBeVisible({ timeout: 15000 });
	await workspace(page).locator('.el-table__expand-icon').first().click();
	await expect(workspace(page).getByText(/HTTP 204/)).toBeVisible();
	await page.evaluate(() => scrollTo(0, 0));
	await page.screenshot({ path: '/tmp/gb-notifications-desktop.png', fullPage: true });
	await page.setViewportSize({ width: 390, height: 844 });
	await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	await page.screenshot({ path: '/tmp/gb-notifications-mobile.png', fullPage: true });
	const history = await (await request.get(`${apiPath}/deliveries`, { headers })).json();
	expect(history.items).toHaveLength(1);
	expect(history.items[0].status).toBe('delivered');
	expect(history.items[0].attempts).toHaveLength(1);
	for (const excluded of ['payload', 'endpoint_hash', 'X-GB-Signature', '/hook']) expect(JSON.stringify(history)).not.toContain(excluded);

	const viewerResult = await request.post('/api/users', { headers, data: { username: 'notification-viewer', password: 'viewer-fixture-password', role: 'viewer' } });
	expect(viewerResult.ok()).toBeTruthy();
	const viewerLogin = await request.post('/api/auth/login', { data: { username: 'notification-viewer', password: 'viewer-fixture-password' } });
	const viewerTokens = await viewerLogin.json();
	const viewerHeaders = { Authorization: `Bearer ${viewerTokens.access_token}` };
	expect((await request.get(apiPath, { headers: viewerHeaders })).status()).toBe(403);
	expect((await request.put(apiPath, { headers: viewerHeaders, data: { rules: [] } })).status()).toBe(403);
	expect((await request.post(`${apiPath}/test`, { headers: viewerHeaders, data: { channel: 'browser-fixture' } })).status()).toBe(403);
	expect((await request.get(`${apiPath}/deliveries`, { headers: viewerHeaders })).status()).toBe(403);
	const context = await browser.newContext();
	await context.addInitScript((token) => localStorage.setItem('gb_access', token), viewerTokens.access_token);
	const viewerPage = await context.newPage();
	await viewerPage.goto('/projects');
	await expect(workspace(viewerPage).getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	await expect(workspace(viewerPage).getByRole('button', { name: 'Уведомления', exact: true })).not.toHaveCount(0);
	await workspace(viewerPage).locator('.project-card').filter({ hasText: 'Webhook notifications' }).getByRole('button', { name: 'Уведомления', exact: true }).click();
	await expect(workspace(viewerPage).getByRole('heading', { name: 'Мои письма', exact: true })).toBeVisible();
	await expect(workspace(viewerPage).getByRole('button', { name: 'Сохранить правила', exact: true })).toHaveCount(0);
	await context.close();

	await page.setViewportSize({ width: 1280, height: 900 });
	await workspace(page).getByRole('button', { name: 'Удалить правило', exact: true }).click();
	await workspace(page).getByRole('button', { name: 'Сохранить правила', exact: true }).click();
	await expect.poll(async () => (await (await request.get(apiPath, { headers })).json()).rules.length).toBe(0);
});

test('production notification rules and tests remain separate from staging', async ({ page, request }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await expect(page).toHaveURL(/builds/);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const headers = { Authorization: `Bearer ${token}` };
	const { privateKey } = generateKeyPairSync('ed25519');
	const serverResult = await request.post('/api/deploy-servers', {
		headers,
		data: { name: 'Notification environment fixture', host: 'app.example.org', port: 22, user: 'deploy', ssh_key: privateKey.export({ type: 'pkcs8', format: 'pem' }).toString() },
	});
	expect(serverResult.ok()).toBeTruthy();
	const server = await serverResult.json();
	const environment = (name: string) => ({
		deploy_targets: [{ server_id: server.id, artifact: 'app', deploy_path: `/opt/${name}/app`, service_name: `app-${name}`, rootless: false }],
		health_check: null,
		auto_rollback: false,
	});
	const created = await request.post('/api/projects', {
		headers,
		data: {
			name: 'Environment notifications',
			repo_url: 'https://example.org/environment.git',
			webhook_secret: 'fixture-environment-secret',
			environments: { staging: environment('staging'), production: environment('production') },
		},
	});
	expect(created.ok()).toBeTruthy();
	const project = await created.json();
	await page.goto(`/projects/${project.id}/notifications`);
	await workspace(page).getByRole('button', { name: 'Добавить правило', exact: true }).click();
	await workspace(page).locator('.notification-rule .el-select').nth(1).click();
	await workspace(page).getByRole('option', { name: 'production', exact: true }).click();
	await workspace(page).getByText('Успешное продвижение в production', { exact: true }).click();
	await workspace(page).getByRole('button', { name: 'Сохранить правила', exact: true }).click();
	await expect(workspace(page).getByText('Правила уведомлений сохранены', { exact: true })).toBeVisible();
	const saved = await (await request.get(`/api/projects/${project.id}/notifications`, { headers })).json();
	expect(saved.rules).toHaveLength(1);
	expect(saved.rules[0].environment).toBe('production');
	expect(saved.rules[0].events).toContain('release.promoted');
	await workspace(page).getByRole('button', { name: 'Добавить правило', exact: true }).click();
	await expect(workspace(page).locator('.notification-rule')).toHaveCount(2);
	await workspace(page).getByRole('button', { name: 'Сохранить правила', exact: true }).click();
	await expect.poll(async () => (await (await request.get(`/api/projects/${project.id}/notifications`, { headers })).json()).rules.length).toBe(2);
	await workspace(page).locator('.rule-controls').last().locator('.el-select').nth(1).click();
	await workspace(page).getByRole('option', { name: 'production', exact: true }).click();
	await workspace(page).getByRole('button', { name: 'Отправить тест', exact: true }).click();
	await expect(workspace(page).getByText('Доставлено', { exact: true })).toBeVisible({ timeout: 15000 });
	const history = await (await request.get(`/api/projects/${project.id}/notifications/deliveries`, { headers })).json();
	expect(history.items[0].environment).toBe('production');
});
