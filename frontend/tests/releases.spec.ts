import { test, expect, workspace } from './fixtures';

/** Входит в изолированный тестовый сервер под администратором. */
async function login(page: import('@playwright/test').Page) {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await expect(page).toHaveURL(/builds/);
}

test('project saves optional application checks and automatic rollback', async ({ page, request }) => {
	await login(page);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const headers = { Authorization: `Bearer ${token}` };
	const response = await request.post('/api/projects', {
		headers,
		data: { name: 'Health settings', repo_url: 'https://example.org/repo.git', webhook_secret: 'health-settings-secret' },
	});
	expect(response.status()).toBe(200);
	const project = await response.json();
	await page.goto('/projects');
	const row = workspace(page).locator('article.project-card').filter({ hasText: 'Health settings' });
	await row.getByRole('button', { name: 'Настроить' }).click();
	const form = workspace(page).locator('form.project-form');
	await form.getByText('Автоматически восстановить текущую цель SSH при ошибке', { exact: true }).click();
	await form.getByText('Проверять HTTP-готовность приложения', { exact: true }).click();
	await form.getByLabel('URL проверки (запрос с сервера Builder)').fill('http://app.internal:3001/health');
	await workspace(page).getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(form).toBeHidden();
	const saved = (await (await request.get('/api/projects', { headers })).json()).items.find((item: { id: number }) => item.id === project.id);
	expect(saved.auto_rollback).toBe(true);
	expect(saved.health_check).toEqual({ url: 'http://app.internal:3001/health', expected_status: 200, timeout_seconds: 30, successes: 2 });
	await row.getByRole('button', { name: 'Настроить' }).click();
	await expect(form.getByLabel('URL проверки (запрос с сервера Builder)')).toHaveValue('http://app.internal:3001/health');
	await form.getByText('Автоматически восстановить текущую цель SSH при ошибке', { exact: true }).scrollIntoViewIfNeeded();
	await page.screenshot({ path: 'test-results/release-health-settings.png', fullPage: true });
});

test('release history shows partial deployment and queues selected rollback', async ({ page }) => {
	await login(page);
	const project = { id: 900001, name: 'Release preview', owner_id: null, repo_url: 'https://example.org/repo.git' };
	const build = {
		id: 900001,
		project_id: project.id,
		project,
		ref: 'main',
		commit_sha: 'a'.repeat(40),
		commit_message: 'Release UI',
		status: 'success',
		steps: [],
		started_at: null,
		finished_at: null,
	};
	await page.route(/\/api\/builds\/90000[12]$/, (route) => route.fulfill({ json: { ...build, id: Number(route.request().url().split('/').at(-1)) } }));
	await page.route('**/api/projects/900001/releases', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						id: 2,
						build_id: 900001,
						commit_sha: 'b'.repeat(40),
						status: 'failed',
						targets: [
							{ host: 'app-1', deploy_path: '/opt/app', service_name: 'app.service', status: 'success' },
							{ host: 'app-2', deploy_path: '/opt/app', service_name: 'app.service', status: 'rolled_back' },
						],
						artifacts: [],
					},
					{
						id: 1,
						build_id: 900001,
						commit_sha: 'a'.repeat(40),
						status: 'success',
						targets: [{ host: 'app-1', deploy_path: '/opt/app', service_name: 'app.service', status: 'success' }],
						artifacts: [{ path: 'app', size: 6, sha256: 'f'.repeat(64) }],
					},
				],
				next_cursor: '',
			},
		})
	);
	let queued = false;
	await page.route('**/api/releases/1/rollback', (route) => {
		queued = true;
		return route.fulfill({ status: 202, json: { build_id: 900002, duplicate: false } });
	});
	await page.goto('/builds/900001');
	await expect(workspace(page).getByRole('heading', { name: 'Релизы SSH' })).toBeVisible();
	await expect(workspace(page).getByText('Восстановлена прежняя версия', { exact: false })).toBeVisible();
	await page.screenshot({ path: 'test-results/release-history.png', fullPage: true });
	await page.setViewportSize({ width: 390, height: 844 });
	await workspace(page).getByText('Артефакты и SHA-256', { exact: true }).last().click();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
	await page.screenshot({ path: 'test-results/release-history-mobile.png', fullPage: true });
	await page.setViewportSize({ width: 1280, height: 800 });
	await workspace(page).getByRole('button', { name: 'Откатить к этому релизу' }).click();
	await workspace(page).getByRole('button', { name: 'Развернуть', exact: true }).click();
	await expect(page).toHaveURL(/builds\/900002$/);
	expect(queued).toBe(true);
});
