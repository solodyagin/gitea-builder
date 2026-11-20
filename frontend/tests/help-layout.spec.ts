import { test, expect, workspace } from './fixtures';

for (const theme of ['light', 'dark']) {
	test(`help panels and anchor offsets work on desktop and mobile in ${theme} theme`, async ({ page }, testInfo) => {
		await page.goto('/login');
		await page.locator('input[autocomplete="username"]').fill('admin');
		await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
		await page.getByRole('button', { name: 'Войти', exact: true }).click();
		await expect(page).toHaveURL(/builds/);
		await page.evaluate((value) => {
			localStorage.setItem('builder_theme', value);
			window.dispatchEvent(new StorageEvent('storage', { key: 'builder_theme' }));
		}, theme);
		for (const width of [1440, 390]) {
			await page.setViewportSize({ width, height: width === 1440 ? 2200 : 1400 });
			await page.goto('/help/usage');
			const header = workspace(page).locator('.page-header');
			const aside = workspace(page).locator('.page-layout-aside');
			await expect(header).toHaveCSS('position', 'sticky');
			await expect(aside).toHaveCSS('position', 'sticky');
			await workspace(page).locator('.help-toc').getByRole('link', { name: 'Сборки и артефакты', exact: true }).click();
			const target = workspace(page)
				.locator('.help-article h2')
				.filter({ hasText: /^Сборки и артефакты$/ });
			await expect(target).toBeInViewport();
			await expect
				.poll(() =>
					target.evaluate((el) => {
						const heading = document.querySelector('.page-header')!.getBoundingClientRect();
						const navigation = document.querySelector('.page-layout-aside')!.getBoundingClientRect();
						return el.getBoundingClientRect().top >= Math.max(heading.bottom, innerWidth <= 760 ? navigation.bottom : 0);
					})
				)
				.toBe(true);
			await expect
				.poll(() => aside.evaluate((el) => Math.abs(el.getBoundingClientRect().top - document.querySelector('.page-header')!.getBoundingClientRect().bottom) < 1))
				.toBe(true);
			await expect(workspace(page).getByLabel('Поиск по справке')).toBeInViewport();
			await page.screenshot({ path: testInfo.outputPath(`help-layout-${theme}-${width}.png`), animations: 'disabled' });
			expect(await header.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
		}
		const toggle = workspace(page).getByRole('button', { name: /Статьи и разделы/ });
		await toggle.focus();
		await expect(workspace(page).getByRole('tooltip', { name: 'Статьи и разделы', exact: true })).toBeVisible();
		await expect(toggle).toHaveAttribute('aria-controls', 'help-sections');
		await expect(toggle).toHaveAttribute('aria-expanded', 'false');
		await toggle.click();
		await expect(workspace(page).locator('.page-layout-aside')).toHaveCSS('position', 'static');
		await expect(workspace(page).locator('.page-header')).toHaveCSS('position', 'sticky');
		await workspace(page).locator('.help-sidebar').getByRole('link', { name: 'Подготовка сервера деплоя', exact: true }).click();
		await expect(toggle).toHaveAttribute('aria-expanded', 'false');
		await expect(workspace(page).locator('.page-layout-aside')).toHaveCSS('position', 'sticky');
		await expect(workspace(page).locator('.help-article h1')).toBeInViewport();
		await workspace(page).getByLabel('Поиск по справке').fill('smtp пароль');
		await workspace(page)
			.locator('.help-sidebar')
			.getByRole('link', { name: /уведомления/i })
			.click();
		await expect(workspace(page).locator('.help-article')).toContainText('STARTTLS');
		await page.goBack();
		await expect(workspace(page).locator('.help-article h1')).toHaveText('Подготовка сервера деплоя');
	});
}

test('standalone help respects a direct anchor and releases tall navigation on a short screen', async ({ page }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(page).toHaveURL(/builds/);
	await page.setViewportSize({ width: 390, height: 1200 });
	await page.goto('/x/help/usage#сборки-и-артефакты');
	const target = page.locator('.help-article h2').filter({ hasText: /^Сборки и артефакты$/ });
	await expect(target).toBeInViewport();
	await expect.poll(() => target.evaluate((el) => el.getBoundingClientRect().top >= document.querySelector('.page-layout-aside')!.getBoundingClientRect().bottom)).toBe(true);
	await page.reload();
	await expect(target).toBeInViewport();
	await page.setViewportSize({ width: 390, height: 600 });
	await page.getByRole('button', { name: /Статьи и разделы/ }).click();
	await expect(page.locator('.page-layout-aside')).toHaveCSS('position', 'static');
	await expect(page.locator('.page-header')).toHaveCSS('position', 'sticky');
	await page.locator('.help-article').evaluate((el) => el.scrollIntoView());
	await expect.poll(() => page.locator('.page-layout-aside').evaluate((el) => el.getBoundingClientRect().bottom)).toBeLessThan(0);
});
