import { test, expect, workspace } from './fixtures';

for (const theme of ['light', 'dark'] as const) {
	test(`navigation preserves workspace and works in both mobile orientations in ${theme}`, async ({ page }, testInfo) => {
		await page.setViewportSize({ width: 1440, height: 900 });
		await page.emulateMedia({ colorScheme: theme });
		await page.goto('/login');
		await page.locator('input[autocomplete="username"]').fill('admin');
		await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
		await page.getByRole('button', { name: 'Войти', exact: true }).click();
		await expect(workspace(page).getByRole('heading', { name: /^Сборки/ })).toBeVisible();
		await page.getByRole('link', { name: 'Проекты', exact: true }).click();
		await workspace(page).getByRole('button', { name: 'Добавить проект', exact: true }).first().click();
		const name = workspace(page).getByLabel('Название', { exact: true });
		await name.fill('Navigation draft');
		const frame = page.locator('.workspace-frame:visible');
		await frame.evaluate((el) => el.setAttribute('data-navigation-test', 'preserved'));
		await page.getByRole('button', { name: 'Свернуть панель', exact: true }).click();
		await expect(page.locator('.sidebar')).toHaveCSS('width', '72px');
		const projects = page.getByRole('link', { name: 'Проекты', exact: true });
		await page.mouse.move(1400, 890);
		await projects.focus();
		const projectsTooltip = page.getByRole('tooltip', { name: 'Проекты', exact: true });
		await expect(projectsTooltip).toBeVisible();
		await expect(projectsTooltip).toHaveAttribute('data-popper-placement', 'top-start');
		await expect(name).toHaveValue('Navigation draft');
		await page.screenshot({ path: testInfo.outputPath(`desktop-collapsed-${theme}.png`) });

		for (const viewport of [
			{ width: 390, height: 844 },
			{ width: 844, height: 390 },
		]) {
			const frames = await page.locator('.workspace-frame').count();
			await page.setViewportSize(viewport);
			const hamburger = page.getByRole('button', { name: 'Открыть меню', exact: true });
			const drawer = page.getByRole('dialog', { name: 'Навигация', exact: true });
			await expect(hamburger).toHaveAttribute('aria-expanded', 'false');
			await expect(page.getByRole('link', { name: 'Настройки', exact: true })).toBeHidden();
			await expect(name).toHaveValue('Navigation draft');
			await expect(page.locator('.workspace-frame')).toHaveCount(frames);
			await expect(frame).toHaveAttribute('data-navigation-test', 'preserved');
			await hamburger.click();
			await expect(drawer).toBeVisible();
			await expect(drawer).toHaveCSS('width', '320px');
			await expect.poll(async () => Math.abs((await drawer.boundingBox())?.x ?? -1)).toBeLessThan(1);
			await page.keyboard.press('Tab');
			await expect.poll(() => drawer.evaluate((el) => el.contains(document.activeElement))).toBe(true);
			await page.screenshot({ path: testInfo.outputPath(`mobile-menu-top-${theme}-${viewport.width}.png`) });
			const logout = drawer.getByRole('button', { name: 'Выйти', exact: true });
			await logout.scrollIntoViewIfNeeded();
			await expect(logout).toBeInViewport();
			await page.screenshot({ path: testInfo.outputPath(`mobile-menu-${theme}-${viewport.width}.png`) });
			await page.keyboard.press('Escape');
			await expect(drawer).toBeHidden();
			await expect(hamburger).toBeFocused();
			await hamburger.click();
			await drawer.getByRole('button', { name: 'Close this dialog' }).click();
			await expect(drawer).toBeHidden();
			await hamburger.click();
			await page.locator('.el-overlay.is-drawer').click({ position: { x: viewport.width - 10, y: 20 } });
			await expect(drawer).toBeHidden();
			await hamburger.click();
			await drawer.getByRole('link', { name: 'Настройки', exact: true }).click();
			await expect(drawer).toBeHidden();
			await expect(workspace(page).getByRole('heading', { name: 'Настройки', exact: true })).toBeVisible();
			await hamburger.click();
			await drawer.getByRole('link', { name: 'Настройки', exact: true }).click();
			await expect(drawer).toBeHidden();
			await page.getByRole('tab', { name: 'Новый проект', exact: true }).click();
			await expect(name).toHaveValue('Navigation draft');
			expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
			await page.screenshot({ path: testInfo.outputPath(`mobile-closed-${theme}-${viewport.width}.png`) });
		}
		await page.setViewportSize({ width: 1100, height: 800 });
		await page.getByRole('button', { name: 'Открыть меню', exact: true }).click();
		await page.setViewportSize({ width: 1101, height: 800 });
		await expect(page.getByRole('dialog')).toBeHidden();
		await expect(page.getByRole('button', { name: 'Развернуть панель', exact: true })).toBeVisible();
		await expect(name).toHaveValue('Navigation draft');
		page.once('dialog', (dialog) => dialog.accept());
		await page.reload();
		await expect(page.getByRole('button', { name: 'Развернуть панель', exact: true })).toBeVisible();
		await page.setViewportSize({ width: 1440, height: 900 });
		await page.getByRole('button', { name: 'Развернуть панель', exact: true }).click();
		await expect(page.locator('.sidebar')).toHaveCSS('width', '236px');
		await page.screenshot({ path: testInfo.outputPath(`desktop-expanded-${theme}.png`) });
	});
}
