import { test, expect, workspace } from './fixtures';

for (const scenario of [
	{ name: 'administrator', role: 'admin', owner_id: null, allowed: true, detached: false, status: 'pending' },
	{ name: 'owner in a detached window', role: 'developer', owner_id: 7, allowed: true, detached: true, status: 'success' },
	{ name: 'another developer', role: 'developer', owner_id: 8, allowed: false, detached: false, status: 'running' },
	{ name: 'viewer', role: 'viewer', owner_id: null, allowed: false, detached: false, status: 'failed' },
]) {
	test(`pipeline project navigation for ${scenario.name}`, async ({ page }, testInfo) => {
		const project = { id: 901, name: 'Pipeline project', repo_url: 'https://example.org/project.git', owner_id: scenario.owner_id, icon: '' };
		await page.route('**/api/me', (route) => route.fulfill({ json: { id: 7, username: 'browser-user', role: scenario.role } }));
		await page.route('**/api/builds/900', (route) =>
			route.fulfill({
				json: {
					id: 900,
					project_id: project.id,
					project,
					commit_message: 'Project navigation',
					commit_sha: '',
					commit_author: '',
					ref: 'main',
					status: scenario.status,
					steps: [],
					queued_at: new Date().toISOString(),
					started_at: null,
					finished_at: null,
				},
			})
		);
		await page.route('**/api/projects/901/releases*', (route) => route.fulfill({ json: { items: [], next_cursor: '' } }));
		await page.route('**/api/projects', (route) => route.fulfill({ json: { items: [project] } }));
		await page.route('**/api/deploy-servers', (route) => route.fulfill({ json: { items: [] } }));
		await page.goto('/login');
		await page.locator('input[autocomplete="username"]').fill('admin');
		await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
		await page.getByRole('button', { name: 'Войти', exact: true }).click();
		await expect(page).toHaveURL(/builds/);
		await page.goto(scenario.detached ? '/x/builds/900' : '/builds/900');
		const content = scenario.detached ? page : workspace(page);
		await expect(content.getByRole('heading', { name: /Pipeline project/ })).toBeVisible();
		const button = content.getByRole('button', { name: 'Проект', exact: true });
		if (!scenario.allowed) {
			await expect(button).toHaveCount(0);
			return;
		}
		for (const theme of ['light', 'dark']) {
			await page.evaluate((value) => {
				localStorage.setItem('builder_theme', value);
				window.dispatchEvent(new StorageEvent('storage', { key: 'builder_theme' }));
			}, theme);
			for (const width of [1440, 390]) {
				await page.setViewportSize({ width, height: 1000 });
				await expect(button).toBeVisible();
				expect(await button.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
				await page.screenshot({ path: testInfo.outputPath(`project-button-${theme}-${width}.png`) });
			}
		}
		await button.focus();
		await expect(button).toBeFocused();
		await button.press('Enter');
		await expect(page).toHaveURL(scenario.detached ? /\/x\/projects\/901\/edit$/ : /\/projects\/901\/edit$/);
		await expect(content.getByRole('heading', { name: 'Настройки проекта', exact: true })).toBeVisible();
		await expect(content.getByLabel('Название', { exact: true })).toHaveValue(project.name);
		if (!scenario.detached) await expect(page.getByRole('tab', { name: /Сборка Pipeline project #900/ })).toBeVisible();
	});
}
