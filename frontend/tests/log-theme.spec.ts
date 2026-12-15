import { test, expect } from './fixtures';

const message = `Preserve commit details\n\nSecond paragraph\n${'long-message-'.repeat(40)}`;

test.beforeEach(async ({ page }) => {
	const build = {
		id: 901,
		project_id: 901,
		project: { id: 901, name: 'Log theme', repo_url: 'https://example.org/theme.git', owner_id: null, icon: '' },
		commit_message: message,
		commit_sha: '',
		commit_author: '',
		ref: 'main',
		status: 'success',
		queued_at: '2026-11-12T08:00:00Z',
		started_at: null,
		finished_at: null,
		steps: [{ id: 1, name: 'build', status: 'success', started_at: null, finished_at: null, exit_code: 0, truncated: false }],
	};
	await page.route('**/api/builds?*', (route) => route.fulfill({ json: { items: [build], next_cursor: '' } }));
	await page.route('**/api/builds/901', (route) => route.fulfill({ json: build }));
	await page.route('**/api/projects/901/releases*', (route) => route.fulfill({ json: { items: [], next_cursor: '' } }));
	await page.route('**/api/builds/901/artifacts', (route) => route.fulfill({ json: { items: [] } }));
	await page.route('**/api/builds/901/steps/1/logs?*', (route) =>
		route.fulfill({
			json: {
				items: [
					{ ts: '2026-11-12T08:00:00Z', stream: 'stdout', line: 'Plain output' },
					{ ts: '2026-11-12T08:00:00Z', stream: 'stdout', line: '\u001b[39mDefault foreground\u001b[49mDefault background' },
					{ ts: '2026-11-12T08:00:00Z', stream: 'stderr', line: 'Error output' },
				],
				next_cursor: 3,
				truncated: false,
			},
		})
	);
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(page).toHaveURL(/builds/);
});

for (const theme of ['light', 'dark']) {
	for (const width of [1440, 390]) {
		test(`commit messages keep all lines in ${theme} theme at ${width}px`, async ({ page }) => {
			await page.evaluate((value) => localStorage.setItem('builder_theme', value), theme);
			await page.setViewportSize({ width, height: 1100 });
			for (const path of ['/x/builds', '/x/builds/901']) {
				await page.goto(path);
				const commit = page.locator('.commit-message');
				await expect(commit).toHaveText(message);
				// Проверяем видимую высоту и отсутствие обрезания, включая длинную строку без пробелов.
				expect(await commit.evaluate((el) => el.clientHeight >= parseFloat(getComputedStyle(el).lineHeight) * 4 && el.scrollWidth <= el.clientWidth)).toBe(true);
				expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
			}
		});
	}
}

test('logs follow theme changes and keep search accessible at desktop and mobile widths', async ({ page }, testInfo) => {
	await page.goto('/x/builds/901');
	for (const theme of ['light', 'dark']) {
		await page.evaluate((value) => {
			localStorage.setItem('builder_theme', value);
			window.dispatchEvent(new StorageEvent('storage', { key: 'builder_theme' }));
		}, theme);
		await expect(page.locator('html')).toHaveClass(theme === 'dark' ? 'dark' : '');
		for (const width of [1440, 390]) {
			await page.setViewportSize({ width, height: 1100 });
			const panel = page.locator('.log-panel');
			await expect(panel.locator('pre')).toHaveCount(3);
			await expect(panel).toHaveCSS('background-color', theme === 'light' ? 'rgb(245, 247, 250)' : 'rgb(16, 21, 28)');
			await expect(panel.locator('header')).toHaveCSS('background-color', theme === 'light' ? 'rgb(255, 255, 255)' : 'rgb(23, 30, 39)');
			await expect(panel.locator('pre').first()).toHaveCSS('color', theme === 'light' ? 'rgb(36, 48, 68)' : 'rgb(227, 233, 239)');
			await expect(panel.locator('pre').nth(1).locator('span').first()).toHaveCSS('color', theme === 'light' ? 'rgb(36, 48, 68)' : 'rgb(227, 233, 239)');
			const search = panel.getByPlaceholder('Поиск по логу');
			await page.keyboard.press('ControlOrMeta+f');
			await expect(search).toBeFocused();
			await search.fill('Error');
			await expect(panel.locator('pre')).toHaveCount(1);
			await search.fill('');
			await page.screenshot({ path: testInfo.outputPath(`log-${theme}-${width}.png`), fullPage: true });
		}
	}
});

test('log scrollbar follows the end and resumes after keyboard scrolling', async ({ page }) => {
	await page.route('**/api/builds/901/steps/1/logs?*', (route) =>
		route.fulfill({
			json: {
				items: Array.from({ length: 100 }, (_, index) => ({ ts: '2026-11-12T08:00:00Z', stream: 'stdout', line: `Output ${index}` })),
				next_cursor: 100,
				truncated: false,
			},
		})
	);
	await page.goto('/x/builds/901');
	const panel = page.locator('.log-panel');
	const scroll = panel.locator('.log-output > .el-scrollbar__wrap');
	await expect(panel.locator('pre')).toHaveCount(100);
	await expect.poll(() => scroll.evaluate((el) => el.scrollHeight - el.clientHeight - el.scrollTop)).toBeLessThan(2);
	await scroll.focus();
	await scroll.press('Home');
	await expect.poll(() => scroll.evaluate((el) => el.scrollTop)).toBe(0);
	await panel.getByRole('button', { name: 'Прокрутить вниз', exact: true }).click();
	await expect.poll(() => scroll.evaluate((el) => el.scrollHeight - el.clientHeight - el.scrollTop)).toBeLessThan(2);
	await expect(panel.getByRole('button', { name: 'Автопрокрутка', exact: true })).toBeVisible();
});
