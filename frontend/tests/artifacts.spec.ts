import { readFile } from 'node:fs/promises';
import { test, expect, workspace } from './fixtures';

test('build artifacts download individual files and ZIP with authentication', async ({ page }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await expect(page).toHaveURL(/builds/);
	const project = { id: 920001, name: 'Download artifacts', owner_id: null, repo_url: 'https://example.org/repo.git' };
	const build = { id: 920001, project_id: project.id, project, ref: 'main', commit_sha: 'a'.repeat(40), status: 'failed', steps: [], started_at: null, finished_at: null };
	await page.route('**/api/builds/920001', (route) => route.fulfill({ json: build }));
	await page.route('**/api/projects/920001/releases', (route) => route.fulfill({ json: { items: [] } }));
	await page.route('**/api/builds/920001/artifacts', (route) =>
		route.fulfill({
			json: {
				items: [
					{ path: 'nested/данные.txt', size: 5 },
					{ path: 'empty', size: 0 },
					{ path: `nested/${'long-name-'.repeat(15)}.txt`, size: 1234567 },
				],
			},
		})
	);
	await page.route('**/api/builds/920001/artifacts/download?*', (route) => {
		expect(route.request().headers().authorization).toMatch(/^Bearer /);
		expect(new URL(route.request().url()).searchParams.get('path')).toBe('nested/данные.txt');
		return route.fulfill({ contentType: 'application/octet-stream', body: 'hello' });
	});
	// Пустой валидный ZIP: бинарный ответ должен сохраниться без перекодирования.
	const archive = Buffer.from('504b0506000000000000000000000000000000000000', 'hex');
	await page.route('**/api/builds/920001/artifacts/archive', (route) => {
		expect(route.request().headers().authorization).toMatch(/^Bearer /);
		return route.fulfill({ contentType: 'application/zip', body: archive });
	});
	await page.goto('/builds/920001');
	await expect(workspace(page).getByRole('heading', { name: 'Артефакты', exact: true })).toBeVisible();
	const artifacts = workspace(page).locator('.build-artifacts');
	const fileRow = artifacts.getByRole('row').filter({ hasText: 'nested/данные.txt' });
	await expect(artifacts.getByRole('columnheader', { name: 'Файл', exact: true })).toBeVisible();
	await expect(artifacts.getByRole('columnheader', { name: 'Размер', exact: true })).toBeVisible();
	await expect(fileRow.getByRole('cell', { name: '5 Б', exact: true })).toBeVisible();
	await expect(fileRow.locator('.artifact-file svg[data-icon="file"]')).toBeVisible();
	await expect(fileRow.getByRole('button').locator('svg[data-icon="download"]')).toBeVisible();
	await expect(fileRow.getByRole('button')).toHaveText('');
	await fileRow.getByRole('button').focus();
	await expect(workspace(page).getByRole('tooltip')).toHaveText('Скачать nested/данные.txt');
	await expect(artifacts.getByRole('button', { name: 'Скачать всё ZIP' }).locator('svg[data-icon="download"]')).toBeVisible();
	await expect(artifacts.getByRole('row').filter({ hasText: 'empty' }).getByRole('cell', { name: '0 Б', exact: true })).toBeVisible();
	await expect(artifacts.getByRole('row').filter({ hasText: 'long-name-' }).getByRole('cell', { name: '1,2 МБ', exact: true })).toBeVisible();
	const singlePromise = page.waitForEvent('download');
	await workspace(page).getByRole('button', { name: 'Скачать nested/данные.txt', exact: true }).click();
	const single = await singlePromise;
	expect(single.suggestedFilename()).toBe('данные.txt');
	expect(await readFile((await single.path())!, 'utf8')).toBe('hello');
	const archivePromise = page.waitForEvent('download');
	await workspace(page).getByRole('button', { name: 'Скачать всё ZIP' }).click();
	const zip = await archivePromise;
	expect(zip.suggestedFilename()).toBe('build-920001-artifacts.zip');
	expect(await readFile((await zip.path())!)).toEqual(archive);
	await page.screenshot({ path: 'test-results/build-artifacts.png', fullPage: true });
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(workspace(page).getByRole('heading', { name: 'Артефакты', exact: true })).toBeVisible();
	await expect(fileRow.locator('.artifact-file')).toBeVisible();
	const longFile = artifacts.locator('.artifact-file > span').filter({ hasText: 'long-name-' });
	await expect(longFile).toBeVisible();
	expect(await longFile.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	await page.screenshot({ path: 'test-results/build-artifacts-mobile.png', fullPage: true });
});
