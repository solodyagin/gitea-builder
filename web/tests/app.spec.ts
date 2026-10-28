import { test, expect } from './fixtures';
import { createHmac, generateKeyPairSync } from 'node:crypto';

test('login → timeline → webhook build → step logs', async ({ page, request }) => {
	await page.goto('/builds');
	await expect(page).toHaveURL(/login/);
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await expect(page).toHaveURL(/builds/);
	await expect(page.getByRole('heading', { name: /Сборки/ })).toBeVisible();
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const headers = { Authorization: `Bearer ${token}` };
	const secret = 'browser-webhook-secret';
	const response = await request.post('/api/projects', {
		headers,
		data: {
			name: 'Browser test',
			repo_url: 'https://example.com/test.git',
			webhook_secret: secret,
		},
	});
	expect(response.status()).toBe(200);
	const project = await response.json();
	const body = JSON.stringify({
		ref: 'refs/heads/main',
		after: 'a'.repeat(40),
		head_commit: { message: 'Test the live timeline', author: { name: 'Browser test' } },
	});
	const webhook = await request.post(`/api/webhook/${project.id}`, {
		data: body,
		headers: {
			'X-Gitea-Event': 'push',
			'X-Gitea-Signature': createHmac('sha256', secret).update(body).digest('hex'),
			'Content-Type': 'application/json',
		},
	});
	expect(webhook.status()).toBe(202);
	const build = await webhook.json();
	await page.goto(`/builds/${build.build_id}`);
	await expect(page.getByRole('heading', { name: /Browser test/ })).toBeVisible();
	await page.getByRole('button', { name: /clone/ }).click();
	await expect(page.locator('.log-output')).toContainText('Starting clone');
	await page.screenshot({ path: 'test-results/build-detail.png', fullPage: true });
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	await expect(page.getByRole('heading', { name: 'Настройки', exact: true })).toBeVisible();
	await page.screenshot({ path: 'test-results/settings.png', fullPage: true });
});

test('unauthenticated client cannot mutate projects', async ({ request }) => {
	const r = await request.post('/api/projects', { data: { name: 'unauthorized' } });
	expect(r.status()).toBe(401);
});

test('administrator creates a project owner and promotes them', async ({ page, browser }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await page.getByRole('link', { name: 'Пользователи', exact: true }).click();
	await page.getByRole('button', { name: 'Добавить пользователя', exact: true }).click();
	const dialog = page.getByRole('dialog');
	await dialog.getByLabel('Имя пользователя').fill('browser-owner');
	await dialog.getByLabel('Пароль (не менее 12 символов)', { exact: true }).fill('owner-password-123');
	await dialog.getByText('Создавать свои проекты', { exact: true }).click();
	await expect(dialog.getByRole('checkbox', { name: 'Создавать свои проекты', exact: true })).toBeChecked();
	await dialog.getByText('Отменять задачи в очереди общих проектов', { exact: true }).click();
	await expect(dialog.getByRole('checkbox', { name: 'Отменять задачи в очереди общих проектов', exact: true })).toBeChecked();
	await dialog.getByRole('button', { name: 'Сохранить пользователя' }).click();
	await expect(dialog).toBeHidden();
	const row = page.getByRole('row').filter({ hasText: 'browser-owner' });
	await expect(row).toContainText('Свои проекты');
	await expect(row).toContainText('Отмена задач в очереди');
	await page.screenshot({ path: 'test-results/users.png', fullPage: true });

	const context = await browser.newContext();
	const owner = await context.newPage();
	await owner.goto('http://127.0.0.1:18080/login');
	await owner.locator('input[autocomplete="username"]').fill('browser-owner');
	await owner.locator('input[autocomplete="current-password"]').fill('owner-password-123');
	await owner.getByRole('button', { name: 'Войти' }).click();
	await expect(owner).toHaveURL(/builds/);
	await expect(owner.getByRole('link', { name: 'Пользователи', exact: true })).toHaveCount(0);
	await owner.getByRole('link', { name: 'Проекты', exact: true }).click();
	await owner
		.getByRole('button', { name: /Добавить проект/ })
		.first()
		.click();
	const project = owner.locator('form.project-form');
	await project.getByLabel('Название', { exact: true }).fill('Owner private project');
	await project.getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/private.git');
	await project.getByRole('button', { name: 'Создать', exact: true }).click();
	await project.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(project).toBeHidden();
	await expect(owner.getByText('Мой проект', { exact: true })).toBeVisible();

	await row.getByRole('button', { name: 'Изменить' }).click();
	await dialog.getByText('Администратор', { exact: true }).click();
	await expect(dialog.getByRole('checkbox', { name: 'Администратор', exact: true })).toBeChecked();
	await dialog.getByRole('button', { name: 'Сохранить пользователя' }).click();
	await expect(row).toContainText('Администратор — полный доступ');
	await owner.reload();
	await expect(owner).toHaveURL(/login/);
	await owner.locator('input[autocomplete="username"]').fill('browser-owner');
	await owner.locator('input[autocomplete="current-password"]').fill('owner-password-123');
	await owner.getByRole('button', { name: 'Войти' }).click();
	await expect(owner.getByRole('link', { name: 'Пользователи', exact: true })).toBeVisible();
	await owner.getByRole('link', { name: 'Пользователи', exact: true }).click();
	await owner.getByRole('row').filter({ hasText: 'browser-owner' }).getByRole('button', { name: 'Изменить' }).click();
	await owner.getByRole('dialog').getByRole('button', { name: 'Сохранить пользователя' }).click();
	await expect(owner).toHaveURL(/login/);
	await context.close();
});

test('administrator configures SSH and S3 destinations and selects them in projects', async ({ page, request }) => {
	const { privateKey } = generateKeyPairSync('ed25519');
	const key = privateKey.export({ type: 'pkcs8', format: 'pem' }).toString();
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	await page.getByRole('button', { name: 'Добавить назначение' }).click();
	const dialog = page.getByRole('dialog');
	await dialog.getByLabel('Название сервера', { exact: true }).fill('Browser deploy');
	await dialog.getByLabel('SSH host', { exact: true }).fill('deploy.example.org');
	await dialog.getByLabel('Приватный SSH-ключ (обязательно)', { exact: true }).fill(key);
	await dialog.getByRole('button', { name: 'Сохранить сервер' }).click();
	await expect(dialog).toBeHidden();
	await expect(page.getByRole('row').filter({ hasText: 'Browser deploy' })).toContainText('deploy@deploy.example.org:22');
	await page.screenshot({ path: 'test-results/deploy-servers.png', fullPage: true });
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const response = await request.get('/api/deploy-servers', {
		headers: { Authorization: `Bearer ${token}` },
	});
	const data = await response.json();
	expect(JSON.stringify(data)).not.toContain('ssh_key');
	const server = data.items.find((s: { name: string }) => s.name === 'Browser deploy');
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await page
		.getByRole('button', { name: /Добавить проект/ })
		.first()
		.click();
	const form = page.locator('form.project-form');
	await form.getByLabel('Название', { exact: true }).fill('Server-backed project');
	await form.getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/app.git');
	await form.getByRole('button', { name: 'Создать', exact: true }).click();
	await form.locator('.el-select').click();
	await page.getByRole('option', { name: /Browser deploy/ }).click();
	await expect(form.getByLabel('Хост', { exact: true })).toHaveCount(0);
	await form.getByLabel('Путь', { exact: true }).fill('/opt/app');
	await form.getByLabel('Systemd-служба', { exact: true }).fill('app.service');
	await form.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(form).toBeHidden();
	const projects = await request.get('/api/projects', {
		headers: { Authorization: `Bearer ${token}` },
	});
	expect((await projects.json()).items.find((p: { name: string }) => p.name === 'Server-backed project').deploy_server_id).toBe(server.id);
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	await page.getByRole('button', { name: 'Добавить назначение' }).click();
	await dialog.getByLabel('Название сервера', { exact: true }).fill('Browser S3');
	await dialog.locator('.el-select').click();
	await page.getByRole('option', { name: 'S3', exact: true }).click();
	await dialog.getByLabel('Bucket', { exact: true }).fill('browser-bucket');
	await dialog.getByLabel('Access key ID', { exact: true }).fill('test-access');
	await dialog.getByLabel('Secret access key', { exact: true }).fill('test-secret');
	await dialog.getByRole('button', { name: 'Сохранить сервер' }).click();
	await expect(dialog).toBeHidden();
	await expect(page.getByRole('row').filter({ hasText: 'Browser S3' })).toContainText('s3://browser-bucket');
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await page
		.getByRole('button', { name: /Добавить проект/ })
		.first()
		.click();
	await form.getByLabel('Название', { exact: true }).fill('S3 website');
	await form.getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/site.git');
	await form.getByRole('button', { name: 'Создать', exact: true }).click();
	await form.locator('.el-select').click();
	await page.getByRole('option', { name: /Browser S3/ }).click();
	await expect(form.getByLabel('Systemd-служба')).toHaveCount(0);
	await form.getByLabel('Префикс объектов (можно пустой)').fill('site/');
	await form.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(form).toBeHidden();
	await expect(page.getByRole('heading', { name: 'S3 website' })).toBeVisible();
	await page.screenshot({ path: 'test-results/s3-project.png', fullPage: true });

	await test.step('ordered SSH targets with HAProxy can be saved, edited and reordered', async () => {
		const token = await page.evaluate(() => localStorage.getItem('gb_access'));
		const headers = { Authorization: `Bearer ${token}` };
		const { privateKey } = generateKeyPairSync('ed25519');
		const serverResponse = await request.post('/api/deploy-servers', {
			headers,
			data: {
				name: 'Rolling SSH',
				host: 'app.example.org',
				port: 22,
				user: 'deploy',
				ssh_key: privateKey.export({ type: 'pkcs8', format: 'pem' }).toString(),
			},
		});
		expect(serverResponse.status()).toBe(200);
		const server = await serverResponse.json();
		await page.goto('/projects');
		await page
			.getByRole('button', { name: /Добавить проект/ })
			.first()
			.click();
		const form = page.locator('form.project-form');
		await form.getByLabel('Название', { exact: true }).fill('Rolling myapp');
		await form.getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/myapp.git');
		await form.getByLabel('Артефакты (glob)').fill('myapp');
		await form.getByRole('button', { name: 'Создать', exact: true }).click();
		for (const instance of [3001, 3002]) {
			await form.getByRole('button', { name: 'Добавить цель SSH', exact: true }).click();
			const target = form.locator('.deploy-target').last();
			const serverSelect = target.getByRole('combobox').first();
			await target.locator('.el-select').first().click();
			// При закрытии предыдущего списка Element Plus ещё держит его в DOM для анимации.
			const listboxID = await serverSelect.getAttribute('aria-controls');
			await page.locator(`[id="${listboxID}"]`).getByRole('option', { name: 'Rolling SSH', exact: true }).click();
			await target.getByLabel('Полный путь файла на сервере').fill(`/opt/myapp-${instance}`);
			await target.getByLabel('Systemd-служба', { exact: true }).fill(`myapp@${instance}.service`);
			await target.getByText('Переключать HAProxy MAINT/READY', { exact: true }).click();
			await target.getByLabel('Backend', { exact: true }).fill('apps');
			await target.getByLabel('Server', { exact: true }).fill(`myapp-${instance}`);
		}
		await form.screenshot({ path: 'test-results/rolling-deploy.png' });
		await form.getByRole('button', { name: 'Сохранить проект' }).click();
		await expect(form).toBeHidden();
		const card = page.locator('.project-card').filter({ hasText: 'Rolling myapp' });
		await expect(card).toContainText('2 целей (последовательно)');
		await card.getByRole('button', { name: 'Настроить' }).click();
		await expect(form.locator('.deploy-target')).toHaveCount(2);
		await form.locator('.deploy-target').last().getByRole('button', { name: '↑ Выше' }).click();
		await expect(form.locator('.deploy-target').first().getByLabel('Systemd-служба', { exact: true })).toHaveValue('myapp@3002.service');
		await form.getByRole('button', { name: 'Сохранить проект' }).click();
		await expect(form).toBeHidden();
		const projects = await request.get('/api/projects', { headers });
		const project = (await projects.json()).items.find((p: { name: string }) => p.name === 'Rolling myapp');
		expect(project.deploy_targets.map((t: { service_name: string }) => t.service_name)).toEqual(['myapp@3002.service', 'myapp@3001.service']);
		expect(project.deploy_targets[0].haproxy.server_id).toBe(server.id);
	});
});
