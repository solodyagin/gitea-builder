import { test, expect } from '@playwright/test';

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
	const card = page.locator('article.project-card').filter({ hasText: 'Private Git project' });
	await card.getByRole('button', { name: 'Настроить' }).click();
	const dialog = page.getByRole('dialog');
	await dialog.getByLabel('Git username', { exact: true }).fill('fixture-user');
	await dialog.getByLabel('Git token / пароль', { exact: true }).fill('browser-test-private-token');
	await dialog.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(dialog).not.toBeVisible();
	await card.getByRole('button', { name: 'Настроить' }).click();
	await expect(dialog.getByText(/Git credentials: настроены/)).toBeVisible();
	await expect(dialog.getByLabel('Git username', { exact: true })).toHaveValue('');
	await expect(dialog.getByLabel('Git token / пароль', { exact: true })).toHaveValue('');
	await dialog.getByLabel('Git username', { exact: true }).scrollIntoViewIfNeeded();
	await page.screenshot({ path: '/tmp/gb-git-project-desktop.png' });
	await page.setViewportSize({ width: 390, height: 844 });
	await page.screenshot({ path: '/tmp/gb-git-project-mobile.png' });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	await dialog.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(dialog).not.toBeVisible();
	let saved = (await (await request.get('/api/projects', { headers })).json()).items.find((item: { id: number }) => item.id === project.id);
	expect(saved.git_credentials_configured).toBe(true);
	expect(saved.git_token).toBeUndefined();
	expect(saved.git_username).toBeUndefined();
	await card.getByRole('button', { name: 'Настроить' }).click();
	await dialog.getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://another.example.org/private.git');
	await dialog.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(dialog.getByText('replace or clear Git credentials when changing repo_url')).toBeVisible();
	await dialog.getByLabel('Git username', { exact: true }).fill('replacement-user');
	await dialog.getByLabel('Git token / пароль', { exact: true }).fill('browser-test-rotated-token');
	await dialog.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(dialog).not.toBeVisible();
	await card.getByRole('button', { name: 'Настроить' }).click();
	await dialog.getByText('Удалить Git credentials', { exact: true }).click();
	await expect(dialog.getByLabel('Git token / пароль', { exact: true })).toBeDisabled();
	await dialog.getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(dialog).not.toBeVisible();
	saved = (await (await request.get('/api/projects', { headers })).json()).items.find((item: { id: number }) => item.id === project.id);
	expect(saved.git_credentials_configured).toBe(false);
});
