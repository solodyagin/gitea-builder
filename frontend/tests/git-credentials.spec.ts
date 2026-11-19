import { test, expect, workspace } from './fixtures';

test('project credentials are write-only, preserved on edit, rotated and removed', async ({ page, request }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await expect(page).toHaveURL(/builds/);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const headers = { Authorization: `Bearer ${token}` };
	const response = await request.post('/api/projects', {
		headers,
		data: { name: 'Private Git project', repo_url: 'https://example.org/private.git', webhook_secret: 'private-git-test-webhook' },
	});
	expect(response.status()).toBe(200);
	const project = await response.json();
	await page.goto('/projects');
	const card = workspace(page).locator('article.project-card').filter({ hasText: 'Private Git project' });
	await card.getByRole('button', { name: 'Настроить' }).click();
	const form = workspace(page).locator('form.project-form');
	await form.getByLabel('Git username', { exact: true }).fill('fixture-user');
	await form.getByLabel('Git token / пароль', { exact: true }).fill('browser-test-private-token');
	await form.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(form).toBeHidden();
	await card.getByRole('button', { name: 'Настроить' }).click();
	await expect(form.getByText(/Git credentials: настроены/)).toBeVisible();
	await expect(form.getByLabel('Git username', { exact: true })).toHaveValue('');
	await expect(form.getByLabel('Git token / пароль', { exact: true })).toHaveValue('');
	await form.getByLabel('Git username', { exact: true }).scrollIntoViewIfNeeded();
	await page.screenshot({ path: '/tmp/gb-git-project-desktop.png' });
	await page.setViewportSize({ width: 390, height: 844 });
	await page.screenshot({ path: '/tmp/gb-git-project-mobile.png' });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	await form.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(form).toBeHidden();
	let saved = (await (await request.get('/api/projects', { headers })).json()).items.find((item: { id: number }) => item.id === project.id);
	expect(saved.git_credentials_configured).toBe(true);
	expect(saved.git_token).toBeUndefined();
	expect(saved.git_username).toBeUndefined();
	await card.getByRole('button', { name: 'Настроить' }).click();
	await form.getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://another.example.org/private.git');
	await form.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(workspace(page).getByText('replace or clear Git credentials when changing repo_url')).toBeVisible();
	await form.getByLabel('Git username', { exact: true }).fill('replacement-user');
	await form.getByLabel('Git token / пароль', { exact: true }).fill('browser-test-rotated-token');
	await form.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(form).toBeHidden();
	await card.getByRole('button', { name: 'Настроить' }).click();
	await form.getByText('Удалить Git credentials', { exact: true }).click();
	await expect(form.getByLabel('Git token / пароль', { exact: true })).toBeDisabled();
	await form.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(form).toBeHidden();
	saved = (await (await request.get('/api/projects', { headers })).json()).items.find((item: { id: number }) => item.id === project.id);
	expect(saved.git_credentials_configured).toBe(false);
});
