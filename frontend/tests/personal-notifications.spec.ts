import { test, expect, workspace } from './fixtures';

// Ссылки содержат тестовые токены: не сохраняем их в trace или скриншоты.
test.use({ trace: 'off' });

test('viewer verifies one address, manages personal subscriptions, and unsubscribes without login', async ({ page, request, browser }) => {
	test.setTimeout(120000);
	page.setDefaultTimeout(10000);
	const login = await request.post('/api/auth/login', { data: { username: 'admin', password: 'browser-test-password' } });
	const admin = await login.json();
	const headers = { Authorization: `Bearer ${admin.access_token}` };
	const created = await request.post('/api/projects', {
		headers,
		data: { name: 'Personal notification project', repo_url: 'https://example.org/personal.git', webhook_secret: 'personal-fixture-secret' },
	});
	expect(created.ok()).toBeTruthy();
	const project = await created.json();
	const username = `personal-viewer-${Date.now()}`;
	expect((await request.post('/api/users', { headers, data: { username, password: 'personal-browser-password', role: 'viewer' } })).ok()).toBeTruthy();
	const viewerLogin = await request.post('/api/auth/login', { data: { username, password: 'personal-browser-password' } });
	const viewer = await viewerLogin.json();
	const viewerHeaders = { Authorization: `Bearer ${viewer.access_token}` };
	await page.addInitScript((token) => localStorage.setItem('gb_access', token), viewer.access_token);
	await page.goto('/settings');
	const settings = workspace(page).locator('.personal-notifications');
	await expect(settings.getByRole('heading', { name: 'Мои почтовые уведомления' })).toBeVisible();
	await settings.locator('input[type=email]').fill(`${username}@example.com`);
	await settings.getByRole('button', { name: 'Подтвердить email', exact: true }).click();
	await expect(workspace(page).getByText('Письмо подтверждения отправлено. Проверьте почту.', { exact: true })).toBeVisible();
	let link = '';
	await expect
		.poll(async () => {
			const messages = (await (await request.get('http://127.0.0.1:18081/mail')).json()) as { recipients: string[]; message: string }[];
			const message = messages.find((item) => item.recipients.includes(`${username}@example.com`))?.message ?? '';
			link =
				message
					.replace(/=\r?\n/g, '')
					.replace(/=3D/g, '=')
					.match(/http:\/\/[^\s]+\/email\/confirm#token=[A-Za-z0-9_-]+/)?.[0] ?? '';
			return !!link;
		})
		.toBe(true);
	const anonymous = await browser.newContext();
	const action = await anonymous.newPage();
	action.setDefaultTimeout(10000);
	await action.goto(link);
	await expect(action.getByRole('heading', { name: 'Подтверждение email' })).toBeVisible();
	expect(new URL(action.url()).hash).toBe('');
	let profile = (await (await request.get('/api/me/notifications', { headers: viewerHeaders })).json()).profile;
	expect(profile.email).toBe('');
	await action.getByRole('button', { name: 'Подтвердить адрес', exact: true }).click();
	await expect(action.getByText('Email подтверждён. Настройки подписок сохранены.', { exact: true })).toBeVisible();
	await settings.getByRole('button', { name: 'Обновить статус', exact: true }).click();
	await expect(settings.getByText(`${username}@example.com`, { exact: true })).toBeVisible();
	await settings.locator('.el-switch').nth(0).click();
	await settings.locator('.el-switch').nth(1).click();
	await settings.getByRole('button', { name: 'Сохранить настройки писем', exact: true }).click();
	await expect(workspace(page).getByText('Настройки писем сохранены', { exact: true })).toBeVisible();
	profile = (await (await request.get('/api/me/notifications', { headers: viewerHeaders })).json()).profile;
	expect(profile.enabled).toBe(true);
	expect(profile.subscribed).toBe(true);

	// Реальный worker превращает завершение из изолированной БД в письмо SMTP.
	expect((await request.post('http://127.0.0.1:18081/complete-build', { data: { project_id: project.id } })).ok()).toBeTruthy();
	let unsubscribeLink = '';
	await expect
		.poll(
			async () => {
				const messages = (await (await request.get('http://127.0.0.1:18081/mail')).json()) as { recipients: string[]; message: string }[];
				const message = messages.filter((item) => item.recipients.includes(`${username}@example.com`)).at(-1)?.message ?? '';
				unsubscribeLink =
					message
						.replace(/=\r?\n/g, '')
						.replace(/=3D/g, '=')
						.match(/http:\/\/[^\s]+\/email\/unsubscribe#token=[A-Za-z0-9_.-]+/)?.[0] ?? '';
				return !!unsubscribeLink;
			},
			{ timeout: 10000 }
		)
		.toBe(true);
	await action.goto(unsubscribeLink);
	await expect(action.getByRole('heading', { name: 'Отписка от писем' })).toBeVisible();
	expect(new URL(action.url()).hash).toBe('');
	const inherited = await (await request.get(`/api/projects/${project.id}/email-subscription`, { headers: viewerHeaders })).json();
	expect(inherited.subscription.mode).toBe('inherit');
	await action.getByRole('button', { name: 'Только этот проект', exact: true }).click();
	await expect(action.getByText('Почтовые уведомления отключены. Остальные настройки сохранены.', { exact: true })).toBeVisible();
	let subscription = await (await request.get(`/api/projects/${project.id}/email-subscription`, { headers: viewerHeaders })).json();
	expect(subscription.subscription.mode).toBe('off');
	// Повторное открытие того же токена позволяет отключить все письма, сохранив общую подписку.
	await action.goto(unsubscribeLink);
	await action.getByRole('button', { name: 'Все уведомления', exact: true }).click();
	await expect(action.getByText('Почтовые уведомления отключены. Остальные настройки сохранены.', { exact: true })).toBeVisible();
	profile = (await (await request.get('/api/me/notifications', { headers: viewerHeaders })).json()).profile;
	expect(profile.enabled).toBe(false);
	expect(profile.subscribed).toBe(true);
	await page.goto(`/projects/${project.id}/notifications`);
	await expect(workspace(page).getByRole('heading', { name: 'Мои письма' })).toBeVisible();
	await expect(workspace(page).getByRole('heading', { name: 'Webhook проекта' })).toHaveCount(0);
	const select = workspace(page).locator('.project-email .el-select');
	await select.click();
	await workspace(page).getByRole('option', { name: 'Отдельные настройки проекта', exact: true }).click();
	await workspace(page).getByRole('button', { name: 'Сохранить мою подписку', exact: true }).click();
	await expect(workspace(page).getByText('Личная подписка сохранена', { exact: true })).toBeVisible();
	subscription = await (await request.get(`/api/projects/${project.id}/email-subscription`, { headers: viewerHeaders })).json();
	expect(subscription.subscription.mode).toBe('custom');
	// Без токена публичная страница не меняет настройки.
	await action.goto('/email/unsubscribe');
	await expect(action.getByText('В ссылке нет токена. Запросите новое письмо в настройках профиля.', { exact: true })).toBeVisible();
	await page.setViewportSize({ width: 390, height: 844 });
	await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	await anonymous.close();
});
