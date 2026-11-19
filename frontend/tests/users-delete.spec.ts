import { test, expect, workspace } from './fixtures';

test('administrator deletes a user and transfers personal projects', async ({ page, request }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(page).toHaveURL(/builds/);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const headers = { Authorization: `Bearer ${token}` };
	const created = await request.post('/api/users', {
		headers,
		data: { username: 'delete-browser-owner', password: 'owner-password-123', role: 'viewer' },
	});
	expect(created.status()).toBe(201);
	const user = await created.json();
	const createdProject = await request.post('/api/projects', {
		headers,
		data: { name: 'Deletion transfer project', repo_url: 'https://example.com/transfer.git', webhook_secret: 'transfer-webhook-secret', owner_id: user.id },
	});
	expect(createdProject.status()).toBe(200);
	const project = await createdProject.json();
	await page.goto('/users');
	const adminRow = workspace(page)
		.getByRole('row')
		.filter({ has: page.getByRole('cell', { name: 'admin', exact: true }) });
	await expect(adminRow.getByRole('button', { name: 'Удалить', exact: true })).toBeDisabled();
	const row = workspace(page).getByRole('row').filter({ hasText: user.username });
	await row.getByRole('button', { name: 'Удалить', exact: true }).click();
	const dialog = workspace(page).getByRole('dialog', { name: 'Удаление пользователя' });
	await expect(dialog).toContainText(user.username);
	await expect(dialog.getByRole('combobox')).toHaveValue('');
	await dialog.getByRole('button', { name: 'Отмена', exact: true }).click();
	await expect(dialog).toBeHidden();
	await expect(row).toBeVisible();
	await row.getByRole('button', { name: 'Удалить', exact: true }).click();
	await dialog.getByRole('button', { name: 'Удалить пользователя', exact: true }).click();
	await expect(dialog.getByRole('alert')).toContainText('select a new owner');
	await dialog.getByText('Выберите пользователя', { exact: true }).click();
	await expect(workspace(page).getByRole('option', { name: user.username, exact: true })).toHaveCount(0);
	await workspace(page).getByRole('option', { name: 'admin', exact: true }).click();
	await expect(workspace(page).getByRole('option', { name: 'admin', exact: true })).toBeHidden();
	await expect(dialog.getByRole('alert')).toHaveCount(0);
	await page.screenshot({ path: 'test-results/users-delete.png', fullPage: true });
	let releaseDeletion!: () => void;
	const gate = new Promise<void>((resolve) => {
		releaseDeletion = resolve;
	});
	let markRequested!: () => void;
	const requested = new Promise<void>((resolve) => {
		markRequested = resolve;
	});
	await page.route(`**/api/users/${user.id}`, async (route) => {
		if (route.request().method() === 'DELETE') {
			markRequested();
			await gate;
		}
		await route.continue();
	});
	const deletion = page.waitForResponse((response) => response.request().method() === 'DELETE' && response.url().endsWith(`/api/users/${user.id}`));
	await dialog.getByRole('button', { name: 'Удалить пользователя', exact: true }).click();
	await requested;
	await expect(dialog.getByRole('button', { name: 'Удалить пользователя', exact: true })).toBeDisabled();
	await expect(dialog.getByRole('button', { name: 'Отмена', exact: true })).toBeDisabled();
	releaseDeletion();
	expect((await deletion).status()).toBe(204);
	await expect(dialog).toBeHidden();
	await expect(row).toHaveCount(0);
	const projects = await (await request.get('/api/projects', { headers })).json();
	const me = await (await request.get('/api/me', { headers })).json();
	expect(projects.items.find((item: { id: number }) => item.id === project.id).owner_id).toBe(me.id);
});
