// --- Common ---
import { test, expect, workspace } from './fixtures';

// --- Types ---
import type { Page } from '@playwright/test';

/** Подготавливает сборку с заданными правами и открывает её в рабочем пространстве или отдельном окне. */
async function openPipeline(page: Page, scenario: { role: string; owner_id: number | null; status: string; path: string }) {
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
	await page.goto(scenario.path);
	return project;
}

for (const scenario of [
	{ name: 'administrator', role: 'admin', owner_id: null, status: 'pending', path: '/builds/900', content: workspace, editorURL: /\/projects\/901\/edit$/, buildTabs: 1 },
	{
		name: 'owner in a detached window',
		role: 'developer',
		owner_id: 7,
		status: 'success',
		path: '/x/builds/900',
		content: (page: Page) => page,
		editorURL: /\/x\/projects\/901\/edit$/,
		buildTabs: 0,
	},
]) {
	test(`pipeline project navigation for ${scenario.name}`, async ({ page }, testInfo) => {
		const project = await openPipeline(page, scenario);
		const content = scenario.content(page);
		await expect(content.getByRole('heading', { name: /Pipeline project/ })).toBeVisible();
		const button = content.getByRole('button', { name: 'Проект', exact: true });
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
		await expect(page).toHaveURL(scenario.editorURL);
		await expect(content.getByRole('heading', { name: 'Настройки проекта', exact: true })).toBeVisible();
		await expect(content.getByLabel('Название', { exact: true })).toHaveValue(project.name);
		await expect(page.getByRole('tab', { name: /Сборка Pipeline project #900/ })).toHaveCount(scenario.buildTabs);
		await expect(page.getByRole('tab', { name: /Сборка Pipeline project #900/ })).toBeVisible({ visible: scenario.buildTabs === 1 });
	});
}

for (const scenario of [
	{ name: 'another developer', role: 'developer', owner_id: 8, status: 'running' },
	{ name: 'viewer', role: 'viewer', owner_id: null, status: 'failed' },
]) {
	test(`pipeline project navigation is unavailable for ${scenario.name}`, async ({ page }) => {
		await openPipeline(page, { ...scenario, path: '/builds/900' });
		const content = workspace(page);
		await expect(content.getByRole('heading', { name: /Pipeline project/ })).toBeVisible();
		await expect(content.getByRole('button', { name: 'Проект', exact: true })).toHaveCount(0);
	});
}
