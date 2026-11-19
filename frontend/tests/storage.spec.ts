import { test, expect, workspace } from './fixtures';

/** Входит в изолированный сервер для административных сценариев хранилища. */
async function login(page: import('@playwright/test').Page) {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: /^Войти/ }).click();
	await expect(page).toHaveURL(/builds/);
}

test('administrator previews storage and explicitly confirms cleanup', async ({ page }) => {
	await login(page);
	const report = {
		policy: { enabled: false, artifact_days: 30, log_days: 30, keep_artifacts: 20, max_bytes: 1024, min_free_bytes: 1024 },
		interval_seconds: 3600,
		usage: {
			artifacts_bytes: 4096,
			logs_bytes: 1024,
			backup_bytes: 512,
			total_bytes: 5632,
			protected_artifacts: 3,
			disks: [{ device: 1, total_bytes: 1000000, free_bytes: 512 }],
			over_limit: true,
			low_disk: true,
		},
		dry_run: true,
		artifact_sets: 2,
		log_sets: 3,
		reclaimable_bytes: 2048,
		freed_bytes: 0,
		last_run: null,
		last_error: false,
	};
	await page.route('**/api/storage', (route) => route.fulfill({ json: report }));
	let cleanups = 0;
	await page.route('**/api/storage/cleanup', (route) => {
		expect(route.request().postDataJSON()).toEqual({ dry_run: false });
		cleanups++;
		return route.fulfill({ json: { ...report, dry_run: false, freed_bytes: 2048 } });
	});
	await page.goto('/settings');
	await expect(workspace(page).getByRole('heading', { name: 'Хранение и место на диске' })).toBeVisible();
	await expect(workspace(page).getByText('Достигнут лимит хранения или мало свободного места.', { exact: false })).toBeVisible();
	await workspace(page).getByRole('button', { name: 'Выполнить очистку' }).click();
	await workspace(page).getByRole('button', { name: 'Отмена', exact: true }).click();
	expect(cleanups).toBe(0);
	await workspace(page).getByRole('button', { name: 'Выполнить очистку' }).click();
	await workspace(page).getByRole('button', { name: 'Очистить', exact: true }).click();
	await expect(workspace(page).getByText('Удалено: 2 комплектов артефактов', { exact: false })).toBeVisible();
	expect(cleanups).toBe(1);
	await workspace(page).getByRole('heading', { name: 'Хранение и место на диске' }).scrollIntoViewIfNeeded();
	await page.screenshot({ path: 'test-results/storage-settings.png', fullPage: true });
	await page.setViewportSize({ width: 390, height: 844 });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	await page.screenshot({ path: 'test-results/storage-settings-mobile.png', fullPage: true });
});

test('release pin changes protection and expired artifacts cannot be deployed', async ({ page }) => {
	await login(page);
	const project = { id: 910001, name: 'Protected releases', owner_id: null, repo_url: 'https://example.org/repo.git' };
	const build = {
		id: 910001,
		project_id: project.id,
		project,
		ref: 'main',
		commit_sha: 'a'.repeat(40),
		commit_message: 'Retention UI',
		status: 'success',
		steps: [],
		started_at: null,
		finished_at: null,
	};
	await page.route('**/api/builds/910001', (route) => route.fulfill({ json: build }));
	let pinned = false;
	await page.route('**/api/projects/910001/releases', (route) =>
		route.fulfill({
			json: {
				items: [
					{ id: 1, build_id: 910001, commit_sha: 'a'.repeat(40), status: 'success', pinned, targets: [], artifacts: [] },
					{ id: 2, build_id: 910001, commit_sha: 'b'.repeat(40), status: 'success', pinned: false, artifacts_expired_at: '2026-01-01T00:00:00Z', targets: [], artifacts: [] },
				],
				next_cursor: '',
			},
		})
	);
	await page.route('**/api/releases/1', (route) => {
		pinned = route.request().postDataJSON().pinned;
		return route.fulfill({ json: { pinned } });
	});
	await page.goto('/builds/910001');
	await expect(workspace(page).getByText('Артефакты удалены по политике хранения', { exact: true })).toBeVisible();
	await expect(workspace(page).getByRole('button', { name: 'Откатить к этому релизу' })).toHaveCount(1);
	await workspace(page).getByRole('button', { name: 'Закрепить релиз', exact: true }).click();
	await expect(workspace(page).getByRole('button', { name: 'Снять закрепление' })).toBeVisible();
	await expect(workspace(page).getByText('Закреплён: артефакты защищены от очистки')).toBeVisible();
	await page.screenshot({ path: 'test-results/pinned-release.png', fullPage: true });
	await workspace(page).getByRole('button', { name: 'Снять закрепление' }).click();
	await expect(workspace(page).getByRole('button', { name: 'Закрепить релиз', exact: true })).toBeVisible();
});

test('expired logs show retention notice without opening a log stream', async ({ page }) => {
	await login(page);
	const project = { id: 920001, name: 'Expired logs', owner_id: null, repo_url: 'https://example.org/repo.git' };
	const build = {
		id: 920001,
		project_id: project.id,
		project,
		ref: 'main',
		commit_sha: 'a'.repeat(40),
		commit_message: 'Expired log UI',
		status: 'success',
		steps: [{ id: 920001, name: 'build', status: 'success', log_expired_at: '2026-01-01T00:00:00Z' }],
		started_at: null,
		finished_at: null,
	};
	let logRequests = 0;
	await page.route('**/api/builds/920001', (route) => route.fulfill({ json: build }));
	await page.route('**/api/projects/920001/releases', (route) => route.fulfill({ json: { items: [], next_cursor: '' } }));
	await page.route('**/api/builds/920001/steps/**', (route) => {
		logRequests++;
		return route.fulfill({ status: 410, json: { error: 'logs expired' } });
	});
	await page.goto('/builds/920001');
	await expect(workspace(page).getByText('Логи удалены по политике хранения', { exact: true })).toBeVisible();
	expect(logRequests).toBe(0);
});
