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
	const releaseArtifacts = [{ path: 'old/app', size: 5, sha256: 'd'.repeat(64) }];
	await page.route('**/api/projects/920001/releases', (route) =>
		route.fulfill({
			json: {
				items: [
					{ id: 1, build_id: 920002, status: 'failed', commit_sha: 'b'.repeat(40), targets: [], artifacts: releaseArtifacts },
					{ id: 2, build_id: 920003, artifact_build_id: 920002, source_release_id: 1, status: 'success', commit_sha: 'b'.repeat(40), targets: [], artifacts: releaseArtifacts },
					{ id: 3, build_id: 920004, status: 'success', commit_sha: 'c'.repeat(40), artifacts_expired_at: '2026-01-01T00:00:00Z', targets: [], artifacts: releaseArtifacts },
				],
				next_cursor: '',
			},
		})
	);
	await page.route(/\/api\/builds\/92000[23]\/artifacts\/download\?/, (route) => {
		expect(route.request().headers().authorization).toMatch(/^Bearer /);
		expect(new URL(route.request().url()).searchParams.get('path')).toBe('old/app');
		return route.fulfill({ contentType: 'application/octet-stream', body: 'older' });
	});
	await page.route('**/api/builds/920001/artifacts', (route) =>
		route.fulfill({
			json: {
				items: [
					{ path: 'nested/данные.txt', size: 5, sha256: 'a'.repeat(64) },
					{ path: 'empty', size: 0, sha256: 'b'.repeat(64) },
					{ path: `nested/${'long-name-'.repeat(15)}.txt`, size: 1234567, sha256: 'c'.repeat(64) },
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
	await page.route(/\/api\/builds\/92000[23]\/artifacts\/archive$/, (route) => {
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
	await expect(fileRow.locator('.artifact-checksum')).toHaveText('a'.repeat(64));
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
	await artifacts.getByRole('button', { name: 'Скачать всё ZIP' }).click();
	const zip = await archivePromise;
	expect(zip.suggestedFilename()).toBe('build-920001-artifacts.zip');
	expect(await readFile((await zip.path())!)).toEqual(archive);
	const cards = workspace(page).locator('.release-card');
	for (const [index, buildId] of [920002, 920003].entries()) {
		const card = cards.nth(index);
		await card.locator('summary').click();
		const filePromise = page.waitForEvent('download');
		await card.getByRole('button', { name: 'Скачать old/app', exact: true }).click();
		const file = await filePromise;
		expect(file.suggestedFilename()).toBe('app');
		expect(await readFile((await file.path())!, 'utf8')).toBe('older');
		const zipPromise = page.waitForEvent('download');
		await card.getByRole('button', { name: 'Скачать всё ZIP' }).click();
		const releaseZip = await zipPromise;
		expect(releaseZip.suggestedFilename()).toBe(`build-${buildId}-artifacts.zip`);
		expect(await readFile((await releaseZip.path())!)).toEqual(archive);
	}
	await cards.nth(2).locator('summary').click();
	await expect(cards.nth(2).getByRole('button', { name: /Скачать/ })).toHaveCount(0);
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

for (const theme of ['light', 'dark']) {
	for (const width of [1440, 390]) {
		test(`artifact checksums and downloads remain accessible in ${theme} at ${width}px`, async ({ page }) => {
			await page.goto('/login');
			await page.locator('input[autocomplete="username"]').fill('admin');
			await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
			await page.getByRole('button', { name: /^Войти/ }).click();
			await expect(page).toHaveURL(/builds/);
			await page.evaluate((value) => localStorage.setItem('builder_theme', value), theme);
			await page.setViewportSize({ width, height: 1100 });
			const project = { id: 920010, name: 'Artifact themes', owner_id: null, repo_url: 'https://example.org/repo.git' };
			const items = [{ path: 'nested/' + 'long-name-'.repeat(15), size: 5, sha256: 'a'.repeat(64) }];
			await page.route('**/api/builds/920010', (route) =>
				route.fulfill({ json: { id: 920010, project_id: project.id, project, status: 'success', steps: [], ref: 'main', commit_sha: 'a'.repeat(40) } })
			);
			await page.route('**/api/builds/920010/artifacts', (route) => route.fulfill({ json: { items } }));
			await page.route('**/api/projects/920010/releases*', (route) =>
				route.fulfill({ json: { items: [{ id: 1, build_id: 920010, status: 'success', commit_sha: 'a'.repeat(40), targets: [], artifacts: items }] } })
			);
			await page.goto('/x/builds/920010');
			await expect(page.locator('.artifact-checksum')).toHaveText('a'.repeat(64));
			await page.locator('.release-artifacts summary').click();
			const button = page.locator('.release-artifacts').getByRole('button', { name: 'Скачать ' + items[0]!.path, exact: true });
			await button.focus();
			await expect(button).toBeFocused();
			await expect(page.getByRole('tooltip')).toHaveText('Скачать ' + items[0]!.path);
			expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
			const checksum = page.locator('.artifact-checksum');
			await checksum.scrollIntoViewIfNeeded();
			expect(await checksum.evaluate((element) => element.getBoundingClientRect().width <= element.parentElement!.clientWidth)).toBe(true);
			await page.screenshot({ path: `test-results/artifacts-${theme}-${width}.png`, fullPage: true });
		});
	}
}
