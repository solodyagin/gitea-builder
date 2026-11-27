import { test, expect } from './fixtures';

test('PWA caches the frontend without API data and recovers at the current URL', async ({ page, context }) => {
	await page.goto('/login');
	await page.evaluate(async () => {
		await navigator.serviceWorker.ready;
	});
	// Новый документ находится под управлением установленного worker.
	await page.reload();
	await expect.poll(() => page.evaluate(() => !!navigator.serviceWorker.controller)).toBe(true);
	const manifest = await page.request.get('/manifest.webmanifest');
	expect(await manifest.json()).toMatchObject({ name: 'Gitea Builder', display: 'standalone', start_url: '/', scope: '/' });
	await page.evaluate(() => fetch('/api/auth/providers').then((response) => response.json()));
	const cached = await page.evaluate(async () => {
		const keys = (await caches.keys()).filter((key) => key.startsWith('builder-pwa-'));
		return Promise.all(keys.flatMap((key) => caches.open(key).then(async (cache) => (await cache.keys()).map((request) => new URL(request.url).pathname))));
	});
	expect(cached.flat()).toContain('/index.html');
	expect(cached.flat().some((path) => path.startsWith('/assets/') && path.endsWith('.js'))).toBe(true);
	expect(cached.flat().some((path) => path.startsWith('/api/'))).toBe(false);
	await context.setOffline(true);
	await page.goto('/projects/42/edit');
	await expect(page.getByRole('heading', { name: 'Нет подключения' })).toBeVisible();
	await context.setOffline(false);
	await expect(page.getByRole('dialog')).toBeHidden();
	await expect(page).toHaveURL(/\/login$/);
	await expect(page.getByRole('heading', { name: 'Нет подключения' })).toHaveCount(0);
});

test('connection screen blocks the background and preserves form input', async ({ page, context }) => {
	await page.goto('/login');
	const input = page.locator('input').first();
	await input.fill('saved-input');
	await input.focus();
	await context.setOffline(true);
	await expect(page.getByRole('dialog')).toBeVisible();
	await expect(page.getByRole('button', { name: 'Повторить' })).toBeFocused();
	await expect(page.getByRole('dialog').getByRole('tooltip', { name: 'Повторить загрузку страницы', exact: true })).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(page.getByRole('dialog')).toBeVisible();
	await page.keyboard.press('Tab');
	// Фокус остаётся вне фоновой формы благодаря showModal().
	await expect(input).not.toBeFocused();
	await context.setOffline(false);
	await expect(page.getByRole('dialog')).toBeHidden();
	await expect(input).toHaveValue('saved-input');
	await expect(input).toBeFocused();
});

for (const theme of ['light', 'dark'] as const) {
	for (const width of [375, 1280]) {
		test(`offline screens support ${theme} theme at ${width}px`, async ({ page, context }) => {
			await page.setViewportSize({ width, height: 800 });
			await page.emulateMedia({ colorScheme: theme });
			await page.goto('/login');
			await page.evaluate(async (theme) => {
				localStorage.setItem('builder_theme', theme);
				await navigator.serviceWorker.ready;
			}, theme);
			await page.reload();
			await context.setOffline(true);
			await expect(page.getByRole('dialog')).toBeVisible();
			await expect(page.getByRole('button', { name: 'Повторить' })).toBeInViewport();
			await page.screenshot({ path: test.info().outputPath('offline-dialog.png') });
			await page.goto('/builds/42');
			await expect(page.getByRole('heading', { name: 'Нет подключения' })).toBeVisible();
			await expect(page.locator('html')).toHaveClass(theme === 'dark' ? 'dark' : '');
			await expect(page.getByRole('button', { name: 'Повторить' })).toBeInViewport();
			await page.screenshot({ path: test.info().outputPath('offline-page.png') });
			await context.setOffline(false);
		});
	}
}
