import { test, expect, workspace } from './fixtures';

test.use({ trace: 'off' });

test('настройки подписанных обновлений показывают ссылки и открытый ключ', async ({ page, request }, testInfo) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await expect(page).toHaveURL(/builds/);
	const admin = await page.evaluate(() => localStorage.getItem('gb_access'));
	const response = await request.post('/api/projects', {
		headers: { Authorization: `Bearer ${admin}` },
		data: { name: 'Подписанные обновления', repo_url: 'https://example.org/updates.git', webhook_secret: 'test-update-publication-secret' },
	});
	expect(response.ok()).toBe(true);
	const project = await response.json();
	await page.goto(`/projects/${project.id}/edit`);
	const frame = workspace(page);
	await frame.getByRole('button', { name: 'Публикация обновлений', exact: true }).click();
	const dialog = frame.getByRole('dialog', { name: 'Публикация обновлений' });
	await expect(dialog.getByText('Администратор должен создать ключ перед включением публикации.')).toBeVisible();
	page.once('dialog', (confirmation) => confirmation.accept());
	await dialog.getByRole('button', { name: 'Создать ключ', exact: true }).click();
	await expect(dialog.getByLabel('Открытый ключ', { exact: true })).toHaveValue(/BEGIN PUBLIC KEY/);
	await dialog.getByLabel('Публичный HTTPS-префикс').fill('https://builder.example');
	await dialog.getByLabel('Linux amd64: путь к бинарнику относительно /artifacts').fill('linux/application');
	await dialog.getByLabel('Linux amd64: путь к JSON метаданных').fill('linux/release.json');
	await dialog.getByLabel('Windows amd64: путь к бинарнику относительно /artifacts').fill('windows/application.exe');
	await dialog.getByLabel('Windows amd64: путь к JSON метаданных').fill('windows/release.json');
	await dialog.getByText('Включить публикацию обновлений', { exact: true }).click();
	await dialog.getByRole('button', { name: 'Сохранить публикацию', exact: true }).click();
	await expect(dialog.getByText('Настройки сохранены. Ожидается следующая успешная сборка.')).toBeVisible();
	await expect(dialog.getByLabel('linux-amd64', { exact: true })).toHaveValue(`https://builder.example/api/projects/${project.id}/updates/linux-amd64/latest.manifest.json`);
	await expect(dialog.getByLabel('windows-amd64', { exact: true })).toHaveValue(`https://builder.example/api/projects/${project.id}/updates/windows-amd64/latest.manifest.json`);
	const downloadPromise = page.waitForEvent('download');
	await dialog.getByRole('button', { name: 'Скачать открытый ключ' }).click();
	expect((await downloadPromise).suggestedFilename()).toBe('release-public.pem');
	for (const colorScheme of ['light', 'dark'] as const) {
		await page.emulateMedia({ colorScheme });
		for (const width of [1280, 390]) {
			await page.setViewportSize({ width, height: 900 });
			await expect(dialog).toBeVisible();
			await dialog.locator('.el-scrollbar__wrap').evaluate((element) => element.scrollTo(0, 0));
			await expect(dialog.getByRole('heading', { name: 'Публикация обновлений', exact: true })).toBeVisible();
			expect(await dialog.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
			await page.screenshot({ path: testInfo.outputPath(`updates-${colorScheme}-${width}.png`) });
		}
	}
	await dialog.getByLabel('windows-amd64', { exact: true }).press('Escape');
	await expect(dialog).toBeHidden();
});
