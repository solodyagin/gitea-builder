import { expect, test } from '@playwright/test';

test('справка: навигация, поиск, якоря, прямые ссылки и чтение без сети', async ({ page, context }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await page.getByRole('link', { name: 'Справка', exact: true }).click();
	await expect(page.locator('.help-article h1')).toHaveText('Справка Gitea Builder');
	await page.getByLabel('Поиск по справке').fill('smtp пароль');
	await page
		.locator('.help-sidebar')
		.getByRole('link', { name: /уведомления/i })
		.click();
	await expect(page.locator('.help-article')).toContainText('STARTTLS');
	await page.getByLabel('Поиск по справке').fill('несуществующееслово');
	await expect(page.getByRole('status')).toHaveText('Найдено статей: 0');
	await page.getByLabel('Поиск по справке').fill('');
	await page.locator('.help-sidebar').getByRole('link', { name: 'Подготовка сервера деплоя' }).click();
	await page.locator('.help-toc').getByRole('link', { name: 'Проверка подлинности сервера' }).click();
	await expect(page).toHaveURL(/#.*$/);
	await expect(page.locator('.help-article h2').filter({ hasText: 'Проверка подлинности сервера' })).toBeInViewport();
	await page.reload();
	await expect(page.locator('.help-article h1')).toHaveText('Подготовка сервера деплоя');
	await page.evaluate(() => window.scrollTo(0, 0));
	await page.screenshot({ path: '/tmp/gitea-builder-help-desktop.png', fullPage: true });
	await context.setOffline(true);
	await page.locator('.help-article').getByRole('link', { name: 'релизы SSH', exact: true }).click();
	await expect(page.locator('.help-article h1')).toHaveText('Релизы SSH, откат и готовность приложения');
	await page.goBack();
	await expect(page.locator('.help-article h1')).toHaveText('Подготовка сервера деплоя');
	await context.setOffline(false);
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(page.getByRole('button', { name: /Статьи и разделы/ })).toHaveAttribute('aria-expanded', 'false');
	await page.getByRole('button', { name: /Статьи и разделы/ }).click();
	await expect(page.locator('.help-sidebar').getByRole('link', { name: 'Подготовка сервера деплоя' })).toBeVisible();
	await page.getByRole('button', { name: /Статьи и разделы/ }).click();
	await page.evaluate(() => window.scrollTo(0, 0));
	await page.screenshot({ path: '/tmp/gitea-builder-help-mobile.png', fullPage: true });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
	await page.goto('/help/missing');
	await expect(page.getByRole('heading', { name: 'Статья не найдена' })).toBeVisible();
	await page.getByRole('link', { name: 'Открыть оглавление' }).click();
	await expect(page.locator('.help-article h1')).toHaveText('Справка Gitea Builder');
});
