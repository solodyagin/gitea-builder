import { expect, test, workspace } from './fixtures';

test('справка: навигация, поиск, якоря, прямые ссылки и восстановление связи', async ({ page, context }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await page.getByRole('link', { name: 'Справка', exact: true }).click();
	await expect(workspace(page).locator('.help-article h1')).toHaveText('Справка Gitea Builder');
	await expect(workspace(page).locator('.help-sidebar')).not.toContainText('VALIDATION');
	await workspace(page).getByLabel('Поиск по справке').fill('smtp пароль');
	await workspace(page)
		.locator('.help-sidebar')
		.getByRole('link', { name: /уведомления/i })
		.click();
	await expect(workspace(page).locator('.help-article')).toContainText('STARTTLS');
	await workspace(page).getByLabel('Поиск по справке').fill('несуществующееслово');
	await expect(workspace(page).getByRole('status')).toHaveText('Найдено статей: 0');
	await workspace(page).getByLabel('Поиск по справке').fill('');
	await workspace(page).locator('.help-sidebar').getByRole('link', { name: 'Подготовка сервера деплоя' }).click();
	await workspace(page).locator('.help-toc').getByRole('link', { name: 'Проверка подлинности сервера' }).click();
	await expect(page).toHaveURL(/#.*$/);
	await expect(workspace(page).locator('.help-article h2').filter({ hasText: 'Проверка подлинности сервера' })).toBeInViewport();
	await page.reload();
	await expect(workspace(page).locator('.help-article h1')).toHaveText('Подготовка сервера деплоя');
	await workspace(page)
		.locator('html')
		.evaluate((element) => element.ownerDocument.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollTo(0, 0));
	await page.screenshot({ path: '/tmp/gitea-builder-help-desktop.png', fullPage: true });
	await context.setOffline(true);
	await expect(page.getByRole('dialog')).toBeVisible();
	await context.setOffline(false);
	await expect(page.getByRole('dialog')).toBeHidden();
	await workspace(page).locator('.help-article').getByRole('link', { name: 'релизы SSH', exact: true }).click();
	await expect(workspace(page).locator('.help-article h1')).toHaveText('Релизы SSH, откат и готовность приложения');
	await page.goBack();
	await expect(workspace(page).locator('.help-article h1')).toHaveText('Подготовка сервера деплоя');
	await context.setOffline(false);
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(workspace(page).getByRole('button', { name: /Статьи и разделы/ })).toHaveAttribute('aria-expanded', 'false');
	await workspace(page)
		.getByRole('button', { name: /Статьи и разделы/ })
		.click();
	await expect(workspace(page).locator('.help-sidebar').getByRole('link', { name: 'Подготовка сервера деплоя' })).toBeVisible();
	await workspace(page)
		.getByRole('button', { name: /Статьи и разделы/ })
		.click();
	await workspace(page)
		.locator('html')
		.evaluate((element) => element.ownerDocument.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollTo(0, 0));
	await page.screenshot({ path: '/tmp/gitea-builder-help-mobile.png', fullPage: true });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
	await page.goto('/help/missing');
	await expect(workspace(page).getByRole('heading', { name: 'Статья не найдена' })).toBeVisible();
	await workspace(page).getByRole('link', { name: 'Открыть оглавление' }).click();
	await expect(workspace(page).locator('.help-article h1')).toHaveText('Справка Gitea Builder');
});
