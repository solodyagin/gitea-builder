import { test, expect, workspace } from './fixtures';
import { generateKeyPairSync } from 'node:crypto';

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
	await workspace(page).getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(form.getByText('Введите название проекта', { exact: true })).toBeVisible();
	await expect(form.getByText('Введите URL репозитория', { exact: true })).toBeVisible();
	expect(saves).toBe(0);
	await form.getByLabel('Название', { exact: true }).fill('Discarded project');
	await page.reload();
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('');
	await form.getByLabel('Название', { exact: true }).fill('Cancelled project');
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await expect(page).toHaveURL(/\/projects$/);
	await page.goBack();
	await expect(page).toHaveURL(/\/projects\/new$/);
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('Cancelled project');
	await form.getByLabel('Название', { exact: true }).fill('Routed project');
	await form.getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/routed.git');
	await form.getByRole('button', { name: 'Генерировать', exact: true }).click();
	await expect(form.getByLabel('Секрет вебхука', { exact: true })).toHaveValue(/^[a-f0-9]{64}$/);
	await expect(form.getByLabel('Хост', { exact: true })).toHaveCount(0);
	await expect(form.getByLabel('Сервер для деплоя', { exact: true })).toHaveCount(0);
	await form.getByRole('button', { name: 'Добавить цель SSH', exact: true }).click();
	await expect(form.locator('.target-editor .el-select__placeholder')).toHaveText('Выберите SSH-сервер');
	await expect(form.getByLabel('Артефакт (относительно /artifacts)')).toHaveValue('myapp');
	expect(saves).toBe(0);
	await form.getByRole('button', { name: 'Удалить цель', exact: true }).click();
	const confirmation = workspace(page).getByRole('dialog', { name: 'Удаление цели SSH', exact: true });
	await expect(confirmation).toContainText('вместе со всеми её HAProxy');
	await confirmation.getByRole('button', { name: 'Отмена', exact: true }).click();
	await expect(form.getByLabel('Артефакт (относительно /artifacts)')).toHaveValue('myapp');
	await form.getByRole('button', { name: 'Удалить цель', exact: true }).click();
	await confirmation.press('Escape');
	await expect(confirmation).toBeHidden();
	await expect(form.getByLabel('Артефакт (относительно /artifacts)')).toHaveValue('myapp');
	await form.getByRole('button', { name: 'Удалить цель', exact: true }).click();
	await confirmation.getByRole('button', { name: 'Удалить', exact: true }).click();
	await expect(form.getByLabel('Артефакт (относительно /artifacts)')).toHaveCount(0);
	await expect(form.getByLabel('Хост', { exact: true })).toHaveCount(0);
	await workspace(page).getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(page).toHaveURL(/\/projects\/\d+\/edit$/);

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
	const deployHelp = workspace(page).getByRole('link', { name: 'Подготовка SSH-сервера и настройка деплоя' });
	await editor.press('Tab');
	await expect(deployHelp).toBeFocused();
	await deployHelp.press('Shift+Tab');
	await expect(editor).toBeFocused();

	const command = '# сборка\nif [ -n "$GIT_BRANCH" ]; then\n  echo "Сборка $GIT_BRANCH"\n\tmake all\nfi\n\n';
	await editor.fill(command);
	await expect(editor.locator('.bash-keyword').first()).toBeVisible();
	await expect(editor.locator('.bash-comment').first()).toHaveText('# сборка');
	await workspace(page).getByLabel('Название', { exact: true }).fill('Bash editor project');
	await workspace(page).getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/bash-editor.git');
	await workspace(page).getByRole('button', { name: 'Генерировать', exact: true }).click();
	const save = page.waitForResponse((response) => response.url().endsWith('/api/projects') && response.request().method() === 'POST');
	await workspace(page).getByRole('button', { name: 'Сохранить проект' }).click();
	const response = await save;
	expect(response.request().postDataJSON().build_command).toBe(command);
	expect(response.ok()).toBe(true);
	const project = await response.json();
	await page.goto(`/projects/${project.id}/edit`);
	await expect(editor).toContainText('Сборка $GIT_BRANCH');

	for (const theme of ['light', 'dark'] as const) {
		await page.emulateMedia({ colorScheme: theme });
		await page.reload();
		await expect(editor).toBeVisible();
		await expect(editor.locator('.bash-keyword').first()).toHaveCSS('color', theme === 'dark' ? 'rgb(212, 161, 255)' : 'rgb(133, 58, 194)');
		for (const width of [1800, 1280, 390]) {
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
	const { privateKey } = generateKeyPairSync('ed25519');
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const serverResponse = await page.request.post('/api/deploy-servers', {
		headers: { Authorization: `Bearer ${token}` },
		data: { name: 'Commands SSH', host: 'deploy.example.org', port: 22, user: 'deploy', ssh_key: privateKey.export({ type: 'pkcs8', format: 'pem' }).toString() },
	});
	expect(serverResponse.ok()).toBe(true);
	// Перезагрузка формы получает созданный сервер каталога до добавления цели.
	await page.reload();
	await workspace(page).getByLabel('Название', { exact: true }).fill('Deployment commands project');
	await workspace(page).getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/commands.git');
	await workspace(page).getByRole('button', { name: 'Генерировать', exact: true }).click();
	await workspace(page).getByRole('button', { name: 'Добавить цель SSH', exact: true }).click();
	const serverSelect = workspace(page).getByLabel('SSH-сервер', { exact: true });
	await workspace(page).locator('.target-editor .el-select').first().click();
	await workspace(page)
		.locator(`[id="${await serverSelect.getAttribute('aria-controls')}"]`)
		.getByRole('option', { name: 'Commands SSH', exact: true })
		.click();
	await workspace(page).getByLabel('Артефакт (относительно /artifacts)').fill('app');
	await workspace(page).getByLabel('Полный путь файла на сервере').fill('/opt/app');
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
	for (const theme of ['light', 'dark'] as const) {
		await page.emulateMedia({ colorScheme: theme });
		await page.reload();
		await expect(prepare).toHaveValue('./app prepare\nprintf ready');
		for (const width of [1800, 1280, 390]) {
			await page.setViewportSize({ width, height: 900 });
			await prepare.scrollIntoViewIfNeeded();
			await expect(prepare).toBeVisible();
			expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
			await page.screenshot({ path: testInfo.outputPath(`deployment-commands-${theme}-${width}.png`), fullPage: true });
		}
	}
});

test('compact settings dialogs and SSH panels support keyboard, themes and narrow screens', async ({ page }, testInfo) => {
	await page.route('**/api/projects', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						id: 990,
						name: 'Compact project',
						repo_url: 'https://example.org/compact.git',
						owner_id: null,
						git_credentials_configured: true,
						go_proxy: 'direct',
						deploy_targets: [{ server_id: 1, artifact: 'app', deploy_path: '/opt/' + 'long-app-path-'.repeat(20), service_name: 'app.service', rootless: false }],
					},
				],
			},
		})
	);
	await page.route('**/api/deploy-servers', (route) =>
		route.fulfill({ json: { items: [{ id: 1, kind: 'ssh', name: 'Test SSH', description: 'Окружение\n<b>Production</b>', allow_personal_projects: true }] } })
	);
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(page).toHaveURL(/builds/);
	await page.goto('/projects/990/edit');
	const content = workspace(page);
	const actions = content.getByRole('button', { name: 'Действия', exact: true });
	const actionsTooltip = content.getByRole('tooltip').filter({ hasText: 'Дополнительные действия проекта' });
	await expect(actions).not.toHaveAttribute('title');
	await actions.hover();
	await expect(actionsTooltip).toBeVisible();
	await expect(actionsTooltip).toHaveAttribute('data-popper-placement', 'top');
	await content.getByRole('heading', { name: 'Настройки проекта' }).hover();
	await expect(actionsTooltip).toBeHidden();
	await actions.focus();
	await expect(actionsTooltip).toBeVisible();
	const goItem = content.getByRole('menuitem', { name: 'Настроить Go-модули', exact: true });
	const gitButton = content.getByRole('button', { name: 'Изменить Git credentials', exact: true });
	await expect(content.locator('.server-note')).toHaveText('Окружение\n<b>Production</b>');
	await expect(content.locator('.server-note b')).toHaveCount(0);
	const panel = content.getByRole('treeitem').first();
	const artifact = content.getByLabel('Артефакт (относительно /artifacts)');
	await content.getByRole('button', { name: 'Клонировать цель' }).click();
	await artifact.fill('changed');
	await panel.focus();
	await panel.press('Enter');
	await expect(artifact).toHaveValue('app');
	for (const theme of ['light', 'dark'] as const) {
		await page.emulateMedia({ colorScheme: theme });
		for (const { width, axis, size } of [
			{ width: 1800, axis: 'x', size: 'width' },
			{ width: 1280, axis: 'x', size: 'width' },
			{ width: 390, axis: 'y', size: 'height' },
		] as const) {
			await page.setViewportSize({ width, height: 900 });
			await panel.scrollIntoViewIfNeeded();
			const treeBox = (await content.getByRole('tree').boundingBox())!;
			const fieldsBox = (await artifact.boundingBox())!;
			expect(fieldsBox[axis]).toBeGreaterThanOrEqual(treeBox[axis] + treeBox[size]);
			expect(await panel.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
			await page.screenshot({ path: testInfo.outputPath(`compact-panels-${theme}-${width}.png`), animations: 'disabled' });
			async function checkDialog(title: string, field: string, initial: string) {
				const dialog = content.getByRole('dialog', { name: title, exact: true });
				const input = dialog.getByLabel(field, { exact: true });
				await expect(input).toHaveValue(initial);
				await input.fill('discarded');
				expect(await dialog.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
				await page.screenshot({ path: testInfo.outputPath(`compact-${title}-${theme}-${width}.png`), animations: 'disabled' });
				await input.press('Escape');
				await expect(dialog).toBeHidden();
			}

			await actions.focus();
			await expect(actions).toBeFocused();
			await actions.press('Enter');
			await goItem.press('Enter');
			await checkDialog('Go-модули', 'GOPROXY', 'direct');
			await expect(actions).toHaveAttribute('aria-expanded', 'false');

			await gitButton.focus();
			await expect(gitButton).toBeFocused();
			await gitButton.press('Enter');
			await checkDialog('Git credentials', 'Git token / пароль', '');
			await expect(gitButton).toBeFocused();
		}
	}
	await actions.click();
	await goItem.click();
	const dialog = content.getByRole('dialog', { name: 'Go-модули', exact: true });
	await dialog.getByLabel('GOPROXY', { exact: true }).fill('https://proxy.example.org');
	await dialog.getByRole('button', { name: 'Применить', exact: true }).click();
	await actions.click();
	await goItem.click();
	await expect(dialog.getByLabel('GOPROXY', { exact: true })).toHaveValue('https://proxy.example.org');
	await dialog.getByRole('button', { name: 'Отмена', exact: true }).click();
});
