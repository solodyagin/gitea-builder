import { test, expect } from './fixtures';

test('administrator reviews real actions and failures without exposing secrets; viewer cannot read audit', async ({ page, request, browser }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await expect(page).toHaveURL(/builds/);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const headers = { Authorization: `Bearer ${token}` };
	// Сервер общий для набора: период включает только действия этого сценария.
	const actionsStartedAt = new Date().toISOString();
	const secret = 'browser-audit-secret-must-stay-private';
	const projectResponse = await request.post('/api/projects', {
		headers,
		data: {
			name: 'Audit browser project',
			repo_url: 'https://example.org/private.git',
			webhook_secret: secret,
			git_username: 'git',
			git_token: secret,
			build_command: `echo ${secret}`,
		},
	});
	expect(projectResponse.status()).toBe(200);
	const project = await projectResponse.json();
	expect((await request.patch(`/api/projects/${project.id}`, { headers, data: { build_command: 'make', clear_git_credentials: true } })).status()).toBe(200);
	expect((await request.delete(`/api/projects/${project.id}`, { headers })).status()).toBe(204);
	const password = 'browser-audit-password-not-in-journal';
	expect((await request.post('/api/users', { headers, data: { username: 'action-audit-viewer', password, role: 'viewer' } })).status()).toBe(201);
	const login = await request.post('/api/auth/login', { data: { username: 'action-audit-viewer', password } });
	expect(login.status()).toBe(200);
	const viewerToken = (await login.json()).access_token;
	const viewerHeaders = { Authorization: `Bearer ${viewerToken}` };
	expect((await request.post('/api/deploy-servers', { headers: viewerHeaders, data: { ssh_key: secret } })).status()).toBe(403);
	expect((await request.get('/api/audit-events', { headers: viewerHeaders })).status()).toBe(403);
	const audit = await request.get('/api/audit-events', { headers });
	expect(audit.status()).toBe(200);
	expect(audit.headers()['cache-control']).toBe('no-store');
	const items = (await audit.json()).items;
	const period = await request.get('/api/audit-events', {
		headers,
		params: { from: actionsStartedAt, to: new Date(Date.now() + 3600000).toISOString() },
	});
	expect(period.status()).toBe(200);
	expect((await period.json()).items).toHaveLength(5);

	expect(JSON.stringify(items)).not.toContain(secret);
	expect(JSON.stringify(items)).not.toContain(password);
	expect(JSON.stringify(items)).not.toContain(token);
	expect(items.find((item: { action: string }) => item.action === 'project.delete')).toMatchObject({
		resource_id: project.id,
		project_id: project.id,
		outcome: 'success',
		status_code: 204,
	});
	await page.getByRole('link', { name: 'Журнал действий', exact: true }).click();
	await expect(page.getByRole('heading', { name: 'Журнал действий', exact: true })).toBeVisible();
	await expect(page.getByRole('row').filter({ hasText: 'action-audit-viewer' })).toContainText('Неудачно');
	await expect(page.getByRole('row').filter({ hasText: projectResponse.headers()['x-request-id'] })).toContainText('git_token');
	await page.screenshot({ path: '/tmp/gb-audit-desktop.png', fullPage: true });
	const search = page.getByPlaceholder('Пользователь, IP или ID запроса');
	await search.fill('action-audit-viewer');
	await page
		.locator('label')
		.filter({ hasText: /^Действие/ })
		.locator('.el-select')
		.click();
	await page.getByRole('option', { name: 'Создание сервера', exact: true }).click();
	await page.getByRole('button', { name: 'Найти', exact: true }).click();
	await expect(page.locator('.el-table__row')).toHaveCount(1);
	await expect(page.locator('.el-table__row')).toContainText('403');
	await search.fill('no-such-audit-user');
	await page.getByRole('button', { name: 'Найти', exact: true }).click();
	await expect(page.getByText('События не найдены', { exact: true })).toBeVisible();
	await page.getByRole('button', { name: 'Сбросить', exact: true }).click();
	await expect(page.locator('.el-table__row')).toHaveCount(items.length);
	await page.setViewportSize({ width: 390, height: 844 });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	await page.screenshot({ path: '/tmp/gb-audit-mobile.png', fullPage: true });
	const viewerContext = await browser.newContext();
	await viewerContext.addInitScript((value) => localStorage.setItem('gb_access', value), viewerToken);
	const viewerPage = await viewerContext.newPage();
	await viewerPage.goto('/audit-events');
	await expect(viewerPage).toHaveURL(/builds/);
	await expect(viewerPage.getByRole('link', { name: 'Журнал действий', exact: true })).toHaveCount(0);
	await viewerContext.close();
});
