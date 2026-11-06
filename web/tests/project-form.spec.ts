import { test, expect, workspace } from './fixtures';

test('project pages support direct URLs, refresh, cancellation and browser history', async ({ page, request }) => {
	page.on('dialog', (dialog) => dialog.accept());
	await page.goto('/projects/new');
	await expect(page).toHaveURL(/login/);
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await expect(page).toHaveURL(/builds/);

	await page.goto('/projects/new');
	const form = workspace(page).locator('form.project-form');
	await expect(workspace(page).getByRole('heading', { name: 'Новый проект', exact: true })).toBeVisible();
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
	await workspace(page).getByRole('button', { name: 'К списку проектов' }).click();
	await expect(page).toHaveURL(/\/projects$/);
	await page.goBack();
	await expect(page).toHaveURL(/\/projects\/new$/);
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('Cancelled project');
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
	await expect(workspace(page).getByRole('heading', { name: 'Updated routed project', exact: true })).toBeVisible();
	expect(saves).toBe(2);

	await page.goto('/projects/2147483647/edit');
	await expect(workspace(page).getByText('Проект не найден или недоступен', { exact: false })).toBeVisible();
	await expect(form).toHaveCount(0);
});

test('build command editor highlights Bash, resizes and preserves the script', async ({ page }, testInfo) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await expect(page).toHaveURL(/builds/);
	await page.goto('/projects/new');
	const editor = workspace(page).getByRole('textbox', { name: 'Команда сборки', exact: true });
	const box = workspace(page).locator('.build-command-editor .cm-editor');
	const scroller = workspace(page).locator('.build-command-editor .cm-scroller');
	await expect(editor).toBeVisible();
	await expect.poll(async () => (await box.boundingBox())!.height).toBe(210);
	await editor.fill(Array.from({ length: 12 }, () => 'echo "$GIT_BRANCH"').join('\n'));
	await expect.poll(async () => (await box.boundingBox())!.height).toBe(306);
	await editor.fill(Array.from({ length: 35 }, () => 'echo "$GIT_BRANCH"').join('\n'));
	await expect.poll(async () => (await box.boundingBox())!.height).toBe(498);
	expect(await scroller.evaluate((element) => element.scrollHeight > element.clientHeight)).toBe(true);
	await editor.fill(`echo "${'long-value-'.repeat(100)}"`);
	expect(await scroller.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
	await editor.fill('echo test');
	await expect.poll(async () => (await box.boundingBox())!.height).toBe(210);
	await editor.press('End');
	await editor.press('Enter');
	await expect(page).toHaveURL(/\/projects\/new$/);
	await expect(editor).toHaveText('echo test');
	await editor.press('Tab');
	await expect(workspace(page).locator('input[name="go_proxy"]')).toBeFocused();
	await workspace(page).locator('input[name="go_proxy"]').press('Shift+Tab');
	await expect(editor).toBeFocused();

	const command = '# сборка\nif [ -n "$GIT_BRANCH" ]; then\n  echo "Сборка $GIT_BRANCH"\n\tmake all\nfi\n\n';
	await editor.fill(command);
	await expect(editor.locator('.bash-keyword').first()).toBeVisible();
	await expect(editor.locator('.bash-comment').first()).toHaveText('# сборка');
	await workspace(page).getByLabel('Название', { exact: true }).fill('Bash editor project');
	await workspace(page).getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/bash-editor.git');
	await workspace(page).getByRole('button', { name: 'Создать', exact: true }).click();
	const save = page.waitForResponse((response) => response.url().endsWith('/api/projects') && response.request().method() === 'POST');
	await workspace(page).getByRole('button', { name: 'Сохранить проект' }).click();
	const response = await save;
	expect(response.request().postDataJSON().build_command).toBe(command);
	expect(response.ok()).toBe(true);
	const project = await response.json();
	await page.goto(`/projects/${project.id}/edit`);
	await expect(editor).toContainText('Сборка $GIT_BRANCH');

	for (const theme of ['light', 'dark']) {
		await page.evaluate((value) => localStorage.setItem('builder_theme', value), theme);
		await page.reload();
		await expect(editor).toBeVisible();
		await expect(editor.locator('.bash-keyword').first()).toHaveCSS('color', theme === 'dark' ? 'rgb(212, 161, 255)' : 'rgb(133, 58, 194)');
		for (const width of [1280, 390]) {
			await page.setViewportSize({ width, height: 900 });
			await editor.scrollIntoViewIfNeeded();
			expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
			await page.screenshot({ path: testInfo.outputPath(`build-command-${theme}-${width}.png`), fullPage: true });
		}
	}
});

test('deployment commands persist and remain usable in both themes and viewport sizes', async ({ page }, testInfo) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await expect(page).toHaveURL(/builds/);
	await page.goto('/projects/new');
	await workspace(page).getByLabel('Название', { exact: true }).fill('Deployment commands project');
	await workspace(page).getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/commands.git');
	await workspace(page).getByRole('button', { name: 'Создать', exact: true }).click();
	await workspace(page).getByLabel('Хост', { exact: true }).fill('deploy.example.org');
	await workspace(page).getByLabel('Пользователь', { exact: true }).fill('deploy');
	await workspace(page).getByLabel('Путь', { exact: true }).fill('/opt/app');
	await workspace(page).getByLabel('Systemd-служба', { exact: true }).fill('app.service');
	await workspace(page).getByText('Автоматически восстановить текущую цель SSH при ошибке', { exact: true }).click();
	await expect(workspace(page).getByLabel('Автоматически восстановить текущую цель SSH при ошибке')).toBeChecked();
	const prepare = workspace(page).getByLabel('Команды перед запуском службы', { exact: true });
	const rollback = workspace(page).getByLabel('Команды при откате', { exact: true });
	const timeout = workspace(page).getByRole('spinbutton', { name: 'Таймаут команд' });
	await prepare.fill('./app prepare\nprintf ready');
	await rollback.fill('./app undo-prepare');
	await timeout.fill('900');
	await rollback.focus();
	await rollback.press('Tab');
	await expect(timeout).toBeFocused();
	const saved = page.waitForResponse((response) => response.url().endsWith('/api/projects') && response.request().method() === 'POST');
	await workspace(page).getByRole('button', { name: 'Сохранить проект' }).click();
	const response = await saved;
	expect(response.ok()).toBe(true);
	const project = await response.json();
	await page.goto(`/projects/${project.id}/edit`);
	await expect(prepare).toHaveValue('./app prepare\nprintf ready');
	await expect(rollback).toHaveValue('./app undo-prepare');
	await expect(timeout).toHaveValue('900');
	for (const theme of ['light', 'dark']) {
		await page.evaluate((theme) => {
			localStorage.setItem('builder_theme', theme);
		}, theme);
		await page.reload();
		await expect(prepare).toHaveValue('./app prepare\nprintf ready');
		for (const width of [1280, 390]) {
			await page.setViewportSize({ width, height: 900 });
			await prepare.scrollIntoViewIfNeeded();
			await expect(prepare).toBeVisible();
			expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
			await page.screenshot({ path: testInfo.outputPath(`deployment-commands-${theme}-${width}.png`), fullPage: true });
		}
	}
});
