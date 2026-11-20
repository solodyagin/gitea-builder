import { test, expect, workspace } from './fixtures';

test('administrator searches authentication events and sees logout', async ({ page, request }) => {
	const failed = await request.post('/api/auth/login', { data: { username: 'audit-unknown', password: 'incorrect-password' } });
	expect(failed.status()).toBe(401);
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(page).toHaveURL(/builds/);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	await page.getByRole('link', { name: 'Журнал входов', exact: true }).click();
	await expect(workspace(page).getByRole('heading', { name: 'Журнал входов', exact: true })).toBeVisible();
	const search = workspace(page).getByPlaceholder('Пользователь, IP или ID запроса');
	await search.fill('audit-unknown');
	await workspace(page).getByRole('button', { name: 'Найти', exact: true }).click();
	await expect(workspace(page).getByRole('row').filter({ hasText: 'audit-unknown' })).toContainText('Неудачно');
	await expect(workspace(page).getByRole('row').filter({ hasText: 'audit-unknown' })).toContainText('Пароль');
	await search.fill('missing-user');
	await workspace(page).getByRole('button', { name: 'Найти', exact: true }).click();
	await expect(workspace(page).getByText('События не найдены', { exact: true })).toBeVisible();
	await workspace(page).getByRole('button', { name: 'Сбросить', exact: true }).click();
	await expect(workspace(page).getByRole('row').filter({ hasText: 'admin' }).first()).toContainText('Успешно');
	await page.screenshot({ path: 'test-results/auth-events-desktop.png', fullPage: true });
	await page.setViewportSize({ width: 390, height: 844 });
	await page.screenshot({ path: 'test-results/auth-events-mobile.png', fullPage: true });
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.getByRole('button', { name: 'Выйти', exact: true }).click();
	await page.getByRole('dialog', { name: 'Выход из аккаунта' }).getByRole('button', { name: 'Выйти', exact: true }).click();
	await expect(page).toHaveURL(/login/);
	const result = await request.get('/api/auth-events', { headers: { Authorization: `Bearer ${token}` } });
	expect(result.status()).toBe(401);
	const login = await request.post('/api/auth/login', { data: { username: 'admin', password: 'browser-test-password' } });
	expect(login.status()).toBe(200);
	const tokens = await login.json();
	const events = await request.get('/api/auth-events?event=auth.logout', { headers: { Authorization: `Bearer ${tokens.access_token}` } });
	expect(events.status()).toBe(200);
	expect((await events.json()).items[0]).toMatchObject({ username: 'admin', event: 'auth.logout', outcome: 'success' });
});

test('authentication table loads older events inside its viewport and resets on refresh', async ({ page }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await expect(page).toHaveURL(/builds/);
	const cursors: string[] = [];
	await page.route('**/api/auth-events**', async (route) => {
		const cursor = new URL(route.request().url()).searchParams.get('cursor') || '';
		cursors.push(cursor);
		const top = cursor ? Number(cursor) - 1 : 120;
		const items = Array.from({ length: Math.min(50, top) }, (_, index) => ({
			id: top - index,
			username: `auth-user-${top - index}`,
			event: 'auth.login',
			auth_method: 'password',
			outcome: 'success',
			ip: '127.0.0.1',
			request_id: `auth-request-${top - index}`,
			created_at: '2026-01-01T12:00:00Z',
		}));
		await route.fulfill({ json: { items, next_cursor: top > 50 ? String(top - 49) : '' } });
	});
	await page.goto('/auth-events');
	const rows = workspace(page).locator('.el-table__row');
	const viewport = workspace(page).locator('.el-table__body-wrapper .el-scrollbar__wrap');
	const header = workspace(page).locator('.el-table__header-wrapper');
	await expect(rows).toHaveCount(50);
	const headerBefore = await header.boundingBox();
	const scrollTop = await viewport.evaluate((element) => {
		element.scrollTop = element.scrollHeight - element.clientHeight - 100;
		return element.scrollTop;
	});
	await expect(rows).toHaveCount(100);
	expect(cursors).toEqual(['', '71']);
	await expect(header).toBeVisible();
	expect((await header.boundingBox())!.y).toBe(headerBefore!.y);
	expect(scrollTop).toBeGreaterThan(0);
	expect(await viewport.evaluate((element) => element.scrollTop)).toBe(scrollTop);
	await viewport.evaluate((element) => {
		element.scrollTop = element.scrollHeight;
	});
	await expect(rows).toHaveCount(120);
	await expect(workspace(page).getByRole('button', { name: 'Загрузить ещё' })).toHaveCount(0);
	await workspace(page).getByRole('button', { name: 'Обновить', exact: true }).click();
	await expect(rows).toHaveCount(50);
	expect(await viewport.evaluate((element) => element.scrollTop)).toBe(0);
	await page.screenshot({ path: '/tmp/gb-auth-scroll-desktop.png', fullPage: true });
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
	await page.screenshot({ path: '/tmp/gb-auth-scroll-mobile.png', fullPage: true });
});
