import { test, expect, workspace } from './fixtures';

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
	await expect(workspace(page).getByRole('heading', { name: 'Журнал действий', exact: true })).toBeVisible();
	await expect(workspace(page).getByRole('row').filter({ hasText: 'action-audit-viewer' })).toContainText('Неудачно');
	for (const item of items) expect(item).not.toHaveProperty('fields');
	await expect(workspace(page).getByRole('columnheader', { name: 'Поля запроса', exact: true })).toHaveCount(0);
	await expect(workspace(page).getByRole('row').filter({ hasText: projectResponse.headers()['x-request-id'] })).toContainText('Создание проекта');
	await page.screenshot({ path: '/tmp/gb-audit-desktop.png', fullPage: true });
	const search = workspace(page).getByPlaceholder('Пользователь, IP или ID запроса');
	await search.fill('action-audit-viewer');
	await workspace(page)
		.locator('.el-select')
		.filter({ has: page.getByRole('combobox', { name: 'Действие', exact: true }) })
		.click();
	await workspace(page).getByRole('option', { name: 'Создание сервера', exact: true }).click();
	await workspace(page).getByRole('button', { name: 'Найти', exact: true }).click();
	await expect(workspace(page).locator('.el-table__row')).toHaveCount(1);
	await expect(workspace(page).locator('.el-table__row')).toContainText('403');
	await search.fill('no-such-audit-user');
	await workspace(page).getByRole('button', { name: 'Найти', exact: true }).click();
	await expect(workspace(page).getByText('События не найдены', { exact: true })).toBeVisible();
	await workspace(page).getByRole('button', { name: 'Сбросить', exact: true }).click();
	await expect(workspace(page).locator('.el-table__row')).toHaveCount(items.length);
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

test('audit table loads older events inside its viewport and resets on refresh', async ({ page }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await expect(page).toHaveURL(/builds/);
	const cursors: string[] = [];
	await page.route('**/api/audit-events**', async (route) => {
		const cursor = new URL(route.request().url()).searchParams.get('cursor') || '';
		cursors.push(cursor);
		const top = cursor ? Number(cursor) - 1 : 120;
		const items = Array.from({ length: Math.min(50, top) }, (_, index) => ({
			id: top - index,
			username: `audit-user-${top - index}`,
			actor_type: 'user',
			action: 'project.update',
			resource_type: 'project',
			resource_id: 1,
			outcome: 'success',
			status_code: 200,
			ip: '127.0.0.1',
			request_id: `audit-request-${top - index}`,
			created_at: '2026-01-01T12:00:00Z',
		}));
		await route.fulfill({ json: { items, next_cursor: top > 50 ? String(top - 49) : '' } });
	});
	await page.goto('/audit-events');
	const rows = workspace(page).locator('.el-table__row');
	const viewport = workspace(page).locator('.el-table__body-wrapper .el-scrollbar__wrap');
	const header = workspace(page).locator('.el-table__header-wrapper');
	await expect(rows).toHaveCount(50);
	await expect(workspace(page).getByRole('button', { name: 'Загрузить ещё', exact: true })).toBeInViewport();
	await expect
		.poll(() =>
			workspace(page)
				.locator('.audit-footer')
				.evaluate((el) => innerHeight - el.getBoundingClientRect().bottom)
		)
		.toBeCloseTo(16, 0);
	const headerBefore = await header.boundingBox();
	await viewport.evaluate((element) => {
		element.scrollTop = element.scrollHeight - element.clientHeight - 100;
	});
	await expect(rows).toHaveCount(100);
	expect(cursors).toEqual(['', '71']);
	await expect(header).toBeVisible();
	expect((await header.boundingBox())!.y).toBe(headerBefore!.y);
	expect(await viewport.evaluate((element) => element.scrollTop)).toBeGreaterThan(0);
	await viewport.evaluate((element) => {
		element.scrollTop = element.scrollHeight;
	});
	await expect(rows).toHaveCount(120);
	await expect(workspace(page).getByRole('button', { name: 'Загрузить ещё' })).toHaveCount(0);
	await expect
		.poll(() =>
			workspace(page)
				.locator('.el-table')
				.evaluate((el) => innerHeight - el.getBoundingClientRect().bottom)
		)
		.toBeCloseTo(16, 0);
	await workspace(page).getByRole('button', { name: 'Обновить', exact: true }).click();
	await expect(rows).toHaveCount(50);
	expect(await viewport.evaluate((element) => element.scrollTop)).toBe(0);
	await page.screenshot({ path: '/tmp/gb-audit-scroll-desktop.png', fullPage: true });
	await page.setViewportSize({ width: 390, height: 844 });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	expect(await viewport.evaluate((element) => element.scrollWidth > element.clientWidth)).toBe(true);
	await viewport.evaluate((element) => {
		element.scrollLeft = 300;
	});
	expect(await viewport.evaluate((element) => element.scrollLeft)).toBeGreaterThan(0);
	await viewport.evaluate((element) => {
		element.scrollTop = element.scrollHeight;
	});
	await expect(rows).toHaveCount(100);
	await page.screenshot({ path: '/tmp/gb-audit-scroll-mobile.png', fullPage: true });
});

test('audit project names link to settings and unavailable projects retain their IDs', async ({ page }) => {
	await page.route('**/api/projects', (route) => route.fulfill({ json: { items: [{ id: 81, name: 'myapp', repo_url: 'https://example.org/myapp.git', owner_id: null }] } }));
	await page.route('**/api/deploy-servers', (route) => route.fulfill({ json: { items: [] } }));
	await page.route('**/api/audit-events**', (route) =>
		route.fulfill({
			json: {
				items: [81, 82].map((id) => ({
					id,
					project_id: id,
					resource_id: id,
					resource_type: 'project',
					action: 'project.update',
					actor_type: 'user',
					username: 'admin',
					outcome: 'success',
					status_code: 200,
					created_at: '2026-01-01T12:00:00Z',
				})),
				next_cursor: '',
			},
		})
	);
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await page.getByRole('link', { name: 'Журнал действий', exact: true }).click();
	await expect(workspace(page).getByText('Проект #82', { exact: true })).toBeVisible();
	await expect(workspace(page).getByRole('link', { name: 'Проект #82' })).toHaveCount(0);
	await workspace(page).getByRole('link', { name: 'Проект myapp', exact: true }).click();
	await expect(page).toHaveURL(/projects\/81\/edit$/);
	await expect(page.getByRole('tab', { name: 'Настройки проекта myapp', exact: true })).toHaveAttribute('aria-selected', 'true');
	await page.reload();
	await expect(page.getByRole('tab', { name: 'Настройки проекта myapp', exact: true })).toBeVisible();
});
