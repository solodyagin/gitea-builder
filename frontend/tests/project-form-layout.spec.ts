import { test, expect, workspace } from './fixtures';

for (const scenario of [
	{ name: 'creation', path: '/projects/new', method: 'POST' },
	{ name: 'editing', path: '/projects/991/edit', method: 'PATCH' },
]) {
	test(`project ${scenario.name} uses responsive columns and saves both sections`, async ({ page }, testInfo) => {
		await page.route('**/api/projects', (route) =>
			route.fulfill({ json: { items: [{ id: 991, name: 'Layout project', repo_url: 'https://example.org/layout.git', owner_id: null }] } })
		);
		await page.route('**/api/projects/991', (route) => route.fulfill({ json: {} }));
		await page.route('**/api/deploy-servers', (route) => route.fulfill({ json: { items: [{ id: 1, kind: 'ssh', name: 'Layout SSH' }] } }));
		await page.goto('/login');
		await page.locator('input[autocomplete="username"]').fill('admin');
		await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
		await page.getByRole('button', { name: 'Войти', exact: true }).click();
		await expect(page).toHaveURL(/builds/);
		await page.goto(scenario.path);
		const content = workspace(page);
		const form = content.locator('form.project-form');
		const main = form.locator('.project-main-settings');
		const build = form.locator('.project-build-settings');
		const deployment = form.locator('.project-deployment');
		await expect(deployment.getByRole('heading', { name: 'Развёртывание', exact: true })).toBeVisible();
		for (const theme of ['light', 'dark']) {
			await page.evaluate((value) => {
				localStorage.setItem('builder_theme', value);
				window.dispatchEvent(new StorageEvent('storage', { key: 'builder_theme' }));
			}, theme);
			for (const viewport of [
				{ width: 1440, beside: true, below: false },
				{ width: 1100, beside: false, below: true },
				{ width: 390, beside: false, below: true },
			]) {
				await page.setViewportSize({ width: viewport.width, height: 1000 });
				await expect
					.poll(async () => {
						const left = (await main.boundingBox())!;
						const right = (await build.boundingBox())!;
						const bottom = (await deployment.boundingBox())!;
						const columns = (await form.locator('.project-form-columns').boundingBox())!;
						return {
							beside: left.x + left.width <= right.x,
							below: left.y + left.height <= right.y,
							equal: Math.abs(left.width - right.width) < 1,
							deploymentBelow: Math.max(left.y + left.height, right.y + right.height) <= bottom.y,
							fullWidth: Math.abs(bottom.width - columns.width) < 1 && Math.abs(bottom.x - columns.x) < 1,
						};
					})
					.toEqual({ beside: viewport.beside, below: viewport.below, equal: true, deploymentBelow: true, fullWidth: true });
				expect(await form.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
				await page.screenshot({ path: testInfo.outputPath(`project-columns-${theme}-${viewport.width}.png`), fullPage: true, animations: 'disabled' });
			}
		}
		await expect(build.getByLabel('Артефакты (glob)')).toBeVisible();
		await expect(build.getByRole('textbox', { name: 'Команда сборки', exact: true })).toBeVisible();
		await expect(build.getByRole('button', { name: 'Очистить кэш', exact: true })).toHaveCount(scenario.method === 'PATCH' ? 1 : 0);
		await form.getByLabel('Название', { exact: true }).fill('');
		await form.getByLabel('URL репозитория (HTTP/HTTPS)').fill('');
		await workspace(page).getByRole('button', { name: 'Сохранить проект', exact: true }).click();
		await expect(form.getByText('Введите название проекта', { exact: true })).toBeVisible();
		await expect(form.getByText('Введите URL репозитория', { exact: true })).toBeVisible();
		await form.getByLabel('Название', { exact: true }).fill('Saved from two columns');
		await form.getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/layout.git');
		await build.getByLabel('Артефакты (glob)').fill('output/*');
		await build.getByRole('textbox', { name: 'Команда сборки', exact: true }).fill('make release');
		await deployment.getByRole('button', { name: 'Добавить цель SSH', exact: true }).click();
		await deployment.locator('.el-select').click();
		await content.getByRole('option', { name: 'Layout SSH', exact: true }).click();
		await deployment.getByLabel('Артефакт (относительно /artifacts)').fill('app');
		await deployment.getByLabel('Полный путь файла на сервере').fill('/opt/layout');
		await deployment.getByLabel('Systemd-служба', { exact: true }).fill('layout.service');
		await form.getByRole('button', { name: 'Настроить Go-модули', exact: true }).focus();
		await page.keyboard.press('Tab');
		await expect(deployment.getByRole('link', { name: /Подготовка SSH-сервера/ })).toBeFocused();
		const saved = page.waitForRequest((request) => /\/api\/projects(?:\/991)?$/.test(request.url()) && request.method() === scenario.method);
		await workspace(page).getByRole('button', { name: 'Сохранить проект', exact: true }).click();
		expect((await saved).postDataJSON()).toMatchObject({
			name: 'Saved from two columns',
			repo_url: 'https://example.org/layout.git',
			artifact_glob: 'output/*',
			build_command: 'make release',
			deploy_targets: [expect.objectContaining({ server_id: 1, artifact: 'app', deploy_path: '/opt/layout', service_name: 'layout.service' })],
		});
		await expect(form).toBeHidden();
	});
}
