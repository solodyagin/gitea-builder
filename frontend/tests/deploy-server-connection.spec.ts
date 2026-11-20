import { test, expect, workspace } from './fixtures';

test('SSH connection actions work in the table and dialog across themes and screen sizes', async ({ page }, testInfo) => {
	await page.route('**/api/deploy-servers', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						id: 701,
						name: 'SSH preview',
						description: 'Основное назначение\n' + 'ОченьДлинноеОписание'.repeat(12),
						kind: 'ssh',
						host: 'deploy.example.org',
						port: 22,
						user: 'deploy',
						host_key: '',
						allow_personal_projects: false,
					},
					{ id: 702, name: 'S3 preview', description: '', kind: 's3', s3_bucket: 'preview', s3_region: 'us-east-1', allow_personal_projects: false },
				],
			},
		})
	);
	await page.route('**/api/deploy-servers/701/test', (route) => route.fulfill({ status: 204 }));
	await page.route('**/api/deploy-servers/test', (route) => route.fulfill({ status: 502, json: { error: 'Не удалось установить SSH-соединение' } }));
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	const app = workspace(page);
	const card = app.locator('.settings-card').filter({ has: app.getByRole('heading', { name: 'Серверы для деплоя' }) });
	const sshRow = card.getByRole('row').filter({ hasText: 'SSH preview' });
	const s3Row = card.getByRole('row').filter({ hasText: 'S3 preview' });
	await expect(sshRow.getByRole('button', { name: 'Проверить соединение' })).toHaveText('');
	await expect(sshRow.getByRole('button', { name: 'Изменить' })).toHaveText('');
	await expect(sshRow.getByRole('button', { name: 'Удалить' })).toHaveText('');
	await expect(s3Row.getByRole('button', { name: 'Проверить соединение' })).toHaveCount(0);
	await expect(sshRow.locator('.server-description')).toContainText('Основное назначение');
	await expect(s3Row.locator('.server-description')).toHaveText('—');
	await sshRow.getByRole('button', { name: 'Проверить соединение' }).click();
	await expect(app.getByText('SSH-соединение установлено', { exact: true })).toBeVisible();
	for (const theme of ['light', 'dark']) {
		await page.evaluate((value) => {
			localStorage.setItem('builder_theme', value);
			window.dispatchEvent(new StorageEvent('storage', { key: 'builder_theme' }));
		}, theme);
		for (const width of [1440, 430]) {
			await page.setViewportSize({ width, height: 1000 });
			await card.getByRole('button', { name: 'Добавить назначение' }).click();
			const dialog = app.getByRole('dialog');
			const check = dialog.getByRole('button', { name: 'Проверить соединение' });
			await expect(check).toBeVisible();
			await check.focus();
			await expect(check).toBeFocused();
			await page.keyboard.press('Enter');
			await expect(app.getByText('Не удалось установить SSH-соединение', { exact: true }).last()).toBeVisible();
			await check.scrollIntoViewIfNeeded();
			const overflow = await dialog.evaluate((element) => element.scrollWidth > element.clientWidth);
			expect(overflow).toBe(false);
			await page.screenshot({ path: testInfo.outputPath(`ssh-dialog-${theme}-${width}.png`) });
			await dialog.getByRole('button', { name: 'Close this dialog' }).click();
			await expect(dialog).toHaveCount(0);
			await sshRow.getByRole('button', { name: 'Изменить' }).scrollIntoViewIfNeeded();
			await page.screenshot({ path: testInfo.outputPath(`ssh-table-${theme}-${width}.png`) });
		}
	}
});
