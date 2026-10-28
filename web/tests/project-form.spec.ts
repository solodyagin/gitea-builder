import { test, expect } from './fixtures';

test('project pages support direct URLs, refresh, cancellation and browser history', async ({ page, request }) => {
	await page.goto('/projects/new');
	await expect(page).toHaveURL(/login/);
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await expect(page).toHaveURL(/builds/);

	await page.goto('/projects/new');
	const form = page.locator('form.project-form');
	await expect(page.getByRole('heading', { name: 'Новый проект', exact: true })).toBeVisible();
	let saves = 0;
	page.on('request', (request) => {
		if (/\/api\/projects(?:\/\d+)?$/.test(request.url()) && ['POST', 'PATCH'].includes(request.method())) saves++;
	});
	await form.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(form.getByText('Введите название проекта', { exact: true })).toBeVisible();
	await expect(form.getByText('Введите URL репозитория', { exact: true })).toBeVisible();
	expect(saves).toBe(0);
	await form.getByLabel('Название', { exact: true }).fill('Discarded project');
	await page.reload();
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('');
	await form.getByLabel('Название', { exact: true }).fill('Cancelled project');
	await page.getByRole('button', { name: 'К списку проектов' }).click();
	await expect(page).toHaveURL(/\/projects$/);
	await page.goBack();
	await expect(page).toHaveURL(/\/projects\/new$/);
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('');
	await form.getByLabel('Название', { exact: true }).fill('Routed project');
	await form.getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/routed.git');
	await form.getByRole('button', { name: 'Создать', exact: true }).click();
	await expect(form.getByLabel('Секрет вебхука', { exact: true })).toHaveValue(/^[a-f0-9]{64}$/);
	await form.getByRole('button', { name: 'Добавить цель SSH', exact: true }).click();
	await expect(form.getByLabel('Артефакт (относительно /artifacts)')).toHaveValue('myapp');
	expect(saves).toBe(0);
	await form.getByRole('button', { name: 'Удалить цель', exact: true }).click();
	await form.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(page).toHaveURL(/\/projects$/);

	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const response = await request.get('/api/projects', { headers: { Authorization: `Bearer ${token}` } });
	const project = (await response.json()).items.find((item: { name: string }) => item.name === 'Routed project');
	expect(project).toBeTruthy();
	await page.goto(`/projects/${project.id}/edit`);
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('Routed project');
	await form.getByLabel('Название', { exact: true }).fill('Unsaved name');
	await page.reload();
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('Routed project');
	await page.screenshot({ path: 'test-results/project-settings-page.png', fullPage: true });
	await page.setViewportSize({ width: 390, height: 844 });
	await page.screenshot({ path: 'test-results/project-settings-page-mobile.png', fullPage: true });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	await form.getByLabel('Название', { exact: true }).fill('Updated routed project');
	await form.getByLabel('Название', { exact: true }).press('Enter');
	await expect(page).toHaveURL(/\/projects$/);
	await expect(page.getByRole('heading', { name: 'Updated routed project', exact: true })).toBeVisible();
	expect(saves).toBe(2);

	await page.goto('/projects/2147483647/edit');
	await expect(page.getByText('Проект не найден или недоступен', { exact: false })).toBeVisible();
	await expect(form).toHaveCount(0);
});
