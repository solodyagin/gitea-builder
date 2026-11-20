import { test, expect, workspace } from './fixtures';
import { generateKeyPairSync } from 'node:crypto';

/** Входит в изолированный сервер для проверки настроек и продвижения окружений. */
async function login(page: import('@playwright/test').Page) {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await expect(page).toHaveURL(/builds/);
}

test('independent environment plans and health checks are saved through the real API', async ({ page, request }) => {
	await login(page);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const headers = { Authorization: `Bearer ${token}` };
	const { privateKey } = generateKeyPairSync('ed25519');
	const response = await request.post('/api/deploy-servers', {
		headers,
		data: { name: 'Environment SSH', host: 'app.example.org', port: 22, user: 'deploy', ssh_key: privateKey.export({ type: 'pkcs8', format: 'pem' }).toString() },
	});
	expect(response.status()).toBe(200);
	const projectResponse = await request.post('/api/projects', {
		headers,
		data: { name: 'Environments UI', repo_url: 'https://example.org/app.git', webhook_secret: 'environment-ui-webhook' },
	});
	expect(projectResponse.status()).toBe(200);
	const project = await projectResponse.json();
	await page.goto('/projects');
	const card = workspace(page).locator('article.project-card').filter({ hasText: 'Environments UI' });
	await card.getByRole('button', { name: 'Настроить' }).click();
	const form = workspace(page).locator('form.project-form');
	await form.getByText('Разделить staging и production', { exact: true }).click();
	for (const name of ['staging', 'production']) {
		const section = form.locator(`section[aria-label="Настройки ${name}"]`);
		await section.getByRole('button', { name: 'Добавить цель SSH', exact: true }).click();
		const serverSelect = section.getByLabel('SSH-сервер', { exact: true });
		await expect(serverSelect).toHaveAttribute('role', 'combobox');
		await section.locator('.el-select').first().click();
		await workspace(page)
			.locator(`[id="${await serverSelect.getAttribute('aria-controls')}"]`)
			.getByRole('option', { name: 'Environment SSH', exact: true })
			.click();
		await section.getByLabel('Артефакт (относительно /artifacts)').fill('app');
		await section.getByLabel('Полный путь файла на сервере').fill(`/opt/${name}/app`);
		await section.getByLabel('Systemd-служба', { exact: true }).fill(`app-${name}`);
		await section.getByText('Переключать HAProxy MAINT/READY', { exact: true }).click();
		await expect(section.getByRole('checkbox', { name: 'Переключать HAProxy MAINT/READY', exact: true })).toBeChecked();
		const haproxySelect = section.getByLabel('SSH-сервер HAProxy', { exact: true });
		await expect(haproxySelect).toHaveAttribute('role', 'combobox');
		await section.locator('.el-select').nth(1).click();
		await workspace(page)
			.locator(`[id="${await haproxySelect.getAttribute('aria-controls')}"]`)
			.getByRole('option', { name: 'Environment SSH', exact: true })
			.click();
		await section.getByLabel('Backend', { exact: true }).fill('app');
		await section.getByLabel('Server', { exact: true }).fill(`app-${name}`);
		await section.getByLabel('Пауза после MAINT, секунд', { exact: true }).fill('5');
		await section.getByText('Проверять HTTP-готовность приложения', { exact: true }).first().click();
		await section.getByLabel('URL проверки (запрос с сервера Builder)').fill(`https://${name}.example.org/health`);
	}
	await form.locator('section[aria-label="Настройки production"]').getByText('Игнорировать ошибки HAProxy', { exact: true }).click();
	await form.locator('section[aria-label="Настройки production"]').getByText('Автоматически восстановить текущую цель SSH при ошибке', { exact: true }).click();
	await form.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(form).toBeHidden();
	const saved = (await (await request.get('/api/projects', { headers })).json()).items.find((item: { id: number }) => item.id === project.id);
	expect(saved.environments.staging.deploy_targets[0].deploy_path).toBe('/opt/staging/app');
	expect(saved.environments.production.deploy_targets[0].deploy_path).toBe('/opt/production/app');
	expect(saved.environments.production.health_check.url).toBe('https://production.example.org/health');
	expect(saved.environments.production.auto_rollback).toBe(true);
	expect(saved.environments.production.deploy_targets[0].haproxy_targets[0]).toEqual(expect.objectContaining({ backend: 'app', server: 'app-production', wait_seconds: 5 }));
	expect(saved.environments.staging.auto_rollback).toBe(false);
	expect(saved.environments.staging.deploy_targets[0].haproxy_targets[0].ignore_errors).toBe(false);
	expect(saved.environments.production.deploy_targets[0].haproxy_targets[0].ignore_errors).toBe(true);
	await card.getByRole('button', { name: 'Настроить' }).click();
	const stagingToggle = form.locator('section[aria-label="Настройки staging"]').getByRole('button', { name: 'Развернуть цель 1', exact: true });
	const productionToggle = form.locator('section[aria-label="Настройки production"]').getByRole('button', { name: 'Развернуть цель 1', exact: true });
	await expect(stagingToggle).toHaveAttribute('aria-expanded', 'false');
	await expect(productionToggle).toHaveAttribute('aria-expanded', 'false');
	await expect(stagingToggle).not.toHaveAttribute('aria-controls', (await productionToggle.getAttribute('aria-controls'))!);
	await productionToggle.click();
	await expect(form.locator('section[aria-label="Настройки production"]').getByLabel('Игнорировать ошибки HAProxy', { exact: true })).toBeChecked();
	await expect(stagingToggle).toHaveAttribute('aria-expanded', 'false');
	await expect(form.locator('section[aria-label="Настройки production"]').getByLabel('Systemd-служба', { exact: true })).toBeVisible();
	await expect(form.locator('section[aria-label="Настройки production"]').getByLabel('Systemd-служба', { exact: true })).toHaveValue('app-production');
	await page.evaluate(() => window.scrollTo(0, 0));
	await expect(workspace(page).getByText('Проект сохранён', { exact: true })).toBeHidden();
	await page.screenshot({ path: 'test-results/project-environments-settings.png', fullPage: true });
	await page.setViewportSize({ width: 390, height: 844 });
	await page.evaluate(() => window.scrollTo(0, 0));
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	await page.screenshot({ path: 'test-results/project-environments-settings-mobile.png', fullPage: true });
});

test('release history filters environments and confirms promotion without a rebuild', async ({ page }) => {
	await login(page);
	const config = { deploy_targets: [], health_check: null, auto_rollback: false };
	const project = { id: 970001, name: 'Environment releases', owner_id: null, repo_url: 'https://example.org/app.git', environments: { staging: config, production: config } };
	const build = {
		id: 970001,
		project_id: project.id,
		project,
		ref: 'main',
		commit_sha: 'a'.repeat(40),
		status: 'success',
		environment: 'staging',
		steps: [],
		started_at: null,
		finished_at: null,
	};
	await page.route('**/api/builds/970001', (route) => route.fulfill({ json: build }));
	await page.route('**/api/builds/970002', (route) =>
		route.fulfill({ json: { ...build, id: 970002, environment: 'production', promotion: true, source_release_id: 1, status: 'pending' } })
	);
	const releases = [
		{ id: 1, build_id: 970001, commit_sha: build.commit_sha, status: 'success', environment: 'staging', targets: [], artifacts: [] },
		{ id: 2, build_id: 970001, commit_sha: build.commit_sha, status: 'success', environment: 'production', targets: [], artifacts: [] },
	];
	await page.route('**/api/projects/970001/releases*', (route) => {
		const environment = new URL(route.request().url()).searchParams.get('environment');
		return route.fulfill({ json: { items: releases.filter((release) => !environment || release.environment === environment), next_cursor: '' } });
	});
	let promotions = 0;
	await page.route('**/api/releases/1/promote', (route) => {
		expect(route.request().method()).toBe('POST');
		promotions++;
		return route.fulfill({ json: { build_id: 970002 } });
	});
	await page.goto('/builds/970001');
	await expect(workspace(page).getByRole('button', { name: 'Продвинуть в production', exact: true })).toHaveCount(1);
	const history = workspace(page).getByRole('region', { name: 'История релизов' });
	await history.locator('.el-select').click();
	await workspace(page).getByRole('option', { name: 'Production', exact: true }).click();
	await expect(history.locator('.release-card')).toHaveCount(1);
	await expect(history.getByRole('button', { name: 'Продвинуть в production' })).toHaveCount(0);
	await history.locator('.el-select').click();
	await workspace(page).getByRole('option', { name: 'Staging', exact: true }).click();
	await history.getByRole('button', { name: 'Продвинуть в production', exact: true }).click();
	await workspace(page).getByRole('button', { name: 'Отмена', exact: true }).click();
	await expect(workspace(page).getByRole('dialog', { name: 'Продвижение в production' })).toBeHidden();
	expect(promotions).toBe(0);
	await page.screenshot({ path: '/tmp/gb-environments-releases.png', fullPage: true });
	await history.getByRole('button', { name: 'Продвинуть в production', exact: true }).click();
	await workspace(page).getByRole('button', { name: 'Продвинуть', exact: true }).click();
	await expect(page).toHaveURL(/builds\/970002/);
	await expect(workspace(page).getByText('Продвижение релиза #1 без пересборки', { exact: true })).toBeVisible();
	expect(promotions).toBe(1);
});
