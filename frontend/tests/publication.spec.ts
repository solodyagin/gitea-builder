import { test, expect, workspace } from './fixtures';

test.use({ trace: 'off' });

test('публикация сохраняет ссылку при выпуске и отзыве токена', async ({ page, request }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await expect(page).toHaveURL(/builds/);
	const admin = await page.evaluate(() => localStorage.getItem('gb_access'));
	const response = await request.post('/api/projects', {
		headers: { Authorization: `Bearer ${admin}` },
		data: { name: 'Публикация', repo_url: 'https://example.org/publication.git', webhook_secret: 'test-publication-secret' },
	});
	expect(response.ok()).toBe(true);
	const project = await response.json();
	await page.goto(`/projects/${project.id}/edit`);
	const frame = workspace(page);
	const actions = frame.getByRole('button', { name: 'Действия', exact: true });
	const open = frame.getByText('Публикация артефакта', { exact: true });
	await actions.click();
	await expect(open).toBeVisible();
	await expect(frame.getByText('Публикация обновлений', { exact: true })).toHaveCount(0);
	await open.click();
	const dialog = frame.getByRole('dialog', { name: 'Публикация артефакта' });
	await dialog.getByText('Включить публикацию', { exact: true }).click();
	await dialog.getByLabel('Путь к файлу относительно /artifacts').fill('dist/app');
	await dialog.getByRole('button', { name: 'Сохранить публикацию' }).click();
	await expect(dialog.getByText('Настройки публикации сохранены')).toBeVisible();
	const url = new URL(`/api/projects/${project.id}/artifacts/latest`, page.url()).href;
	await expect(dialog.getByLabel('Постоянная ссылка')).toHaveValue(url);
	await dialog.getByRole('button', { name: 'Выпустить токен', exact: true }).click();
	const secret = dialog.getByLabel(/Сохраните токен/);
	const token = await secret.inputValue();
	const headers = { Authorization: `Bearer ${token}` };
	expect((await request.get(url, { headers })).status()).toBe(404);
	await secret.press('Escape');
	await expect(dialog).toBeHidden();
	await page.setViewportSize({ width: 390, height: 844 });
	await page.emulateMedia({ colorScheme: 'dark' });
	await actions.press('Enter');
	await open.press('Enter');
	await expect(dialog.getByLabel('Постоянная ссылка')).toHaveValue(url);
	await expect(secret).toHaveCount(0);
	expect(await dialog.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
	page.once('dialog', (confirmation) => confirmation.accept());
	await dialog.getByRole('button', { name: 'Отозвать токен' }).click();
	await expect(dialog.getByText('Токен отозван')).toBeVisible();
	expect((await request.get(url, { headers })).status()).toBe(401);
});
