import { test, expect } from './fixtures';

/** Выполняет команду контекстного меню указанной вкладки. */
async function tabCommand(page: import('@playwright/test').Page, title: string, command: string) {
	await page.getByRole('tab', { name: title, exact: true }).click({ button: 'right' });
	await page.getByRole('menuitem', { name: command, exact: true }).click();
}

/** Находит содержимое активной вкладки независимо от сохранённых скрытых iframe. */
function content(page: import('@playwright/test').Page) {
	return page.frameLocator('.workspace-frame:visible');
}

/** Входит в изолированный тестовый сервер. */
async function login(page: import('@playwright/test').Page) {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(content(page).getByRole('heading', { name: /^Сборки/ })).toBeVisible();
}

test('workspace preserves forms, orders tabs, restores configuration and protects destruction', async ({ page }) => {
	await login(page);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await content(page).getByRole('button', { name: 'Добавить проект', exact: true }).first().click();
	await expect(page).toHaveURL(/\/projects\/new$/);
	const form = content(page).locator('form.project-form');
	await form.getByLabel('Название', { exact: true }).fill('Workspace draft');
	const frameCount = await page.locator('iframe').count();
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	await expect(content(page).getByRole('heading', { name: 'Настройки', exact: true })).toBeVisible();
	await page.getByRole('tab', { name: 'Новый проект', exact: true }).click();
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('Workspace draft');
	await expect(page.locator('iframe')).toHaveCount(frameCount + 1);
	await tabCommand(page, 'Новый проект', 'Закрепить');
	await expect(page.getByRole('button', { name: 'Закрыть: Новый проект', exact: true })).toHaveCount(0);
	await tabCommand(page, 'Новый проект', 'Открепить');
	page.once('dialog', (dialog) => dialog.dismiss());
	await page.getByRole('button', { name: 'Закрыть: Новый проект', exact: true }).click();
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('Workspace draft');
	await page.getByRole('tab', { name: 'Новый проект', exact: true }).press('Alt+ArrowRight');
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('Workspace draft');
	await tabCommand(page, 'Проекты', 'Закрепить');
	page.once('dialog', (dialog) => dialog.accept());
	await page.reload();
	await expect(content(page).getByRole('heading', { name: 'Новый проект', exact: true })).toBeVisible();
	await expect(form.getByLabel('Название', { exact: true })).toHaveValue('');
	await page.getByRole('tab', { name: 'Проекты', exact: true }).click({ button: 'right' });
	await expect(page.getByRole('menuitem', { name: 'Открепить', exact: true })).toBeVisible();
	await page.getByRole('menu').press('Escape');
	await expect(page.getByRole('tab', { name: 'Сборки', exact: true })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Закрыть: Сборки', exact: true })).toHaveCount(0);
	await page.screenshot({ path: 'test-results/workspace-light.png' });
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	await content(page).getByText('Тёмная тема', { exact: true }).click();
	await expect(content(page).getByRole('switch', { name: 'Тёмная тема' })).toBeChecked();
	await expect(page.locator('html')).toHaveClass('dark');
	await page.setViewportSize({ width: 390, height: 844 });
	await page.screenshot({ path: 'test-results/workspace-dark-mobile.png' });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test('workspace detaches only after loading and returns windows; blocked popups preserve content', async ({ page }) => {
	await login(page);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await expect(content(page).getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	await page.evaluate(() => {
		window.open = () => null;
	});
	await tabCommand(page, 'Проекты', 'В отдельном окне');
	await expect(page.getByText('Браузер заблокировал окно.', { exact: false })).toBeVisible();
	await expect(content(page).getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	await page.reload();
	await expect(content(page).getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	const popupPromise = page.waitForEvent('popup');
	await tabCommand(page, 'Проекты', 'В отдельном окне');
	const popup = await popupPromise;
	await expect(popup.getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	await expect(page.getByRole('tab', { name: 'Проекты', exact: true })).toHaveCount(0);
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	await tabCommand(page, 'Сборки', 'Закрыть все');
	expect(popup.isClosed()).toBe(false);
	await expect(popup.getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	await popup.getByRole('button', { name: 'Вернуть во вкладки' }).click();
	await expect(content(page).getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	await expect.poll(() => popup.isClosed()).toBe(true);
});

test('managed frames share refresh and logout; detached windows survive parent reload independently', async ({ page }) => {
	await login(page);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await expect(content(page).getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	await expect(content(page).getByRole('heading', { name: 'Настройки', exact: true })).toBeVisible();
	let refreshes = 0;
	let release!: () => void;
	const gate = new Promise<void>((resolve) => {
		release = resolve;
	});
	await page.route('**/api/auth/refresh', async (route) => {
		refreshes++;
		await gate;
		await route.continue();
	});
	const frames = page.frames().filter((frame) => frame.parentFrame());
	const refreshing = Promise.all(
		frames.map((frame) =>
			frame.evaluate(
				() =>
					new Promise<boolean>((resolve) => {
						const id = `test-refresh-${crypto.randomUUID()}`;
						const timer = setTimeout(() => {
							window.removeEventListener('message', receive);
							resolve(false);
						}, 10000);
						/** Принимает ответ только от родительского окна. */
						function receive(event: MessageEvent) {
							if (event.origin !== location.origin || event.source !== parent || event.data?.reply !== id) return;
							clearTimeout(timer);
							window.removeEventListener('message', receive);
							resolve(event.data.ok === true && typeof event.data.value === 'string');
						}
						window.addEventListener('message', receive);
						parent.postMessage({ channel: 'builder-workspace', id, request: { type: 'refresh' } }, location.origin);
					})
			)
		)
	);
	await expect.poll(() => refreshes).toBe(1);
	release();
	expect(await refreshing).toEqual(frames.map(() => true));
	expect(refreshes).toBe(1);
	await page.unroute('**/api/auth/refresh');
	const popupPromise = page.waitForEvent('popup');
	await tabCommand(page, 'Проекты', 'В отдельном окне');
	const popup = await popupPromise;
	await expect(popup.getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	await expect(page.getByRole('tab', { name: 'Проекты', exact: true })).toHaveCount(0);
	await page.reload();
	await expect(page.getByRole('tab', { name: 'Проекты', exact: true })).toBeVisible();
	await expect(popup.getByRole('button', { name: 'Вернуть во вкладки' })).toHaveCount(0);
	await expect(popup.getByRole('link', { name: 'Открыть Gitea Builder' })).toBeVisible();
	await page.getByRole('button', { name: 'Выйти', exact: true }).click();
	await expect(page).toHaveURL(/\/login$/);
	await expect(popup.locator('input[autocomplete="username"]')).toBeVisible();
	await expect(page.locator('iframe')).toHaveCount(0);
	await popup.close();
});

test('saving a project closes its editor and updates launch choices in the preserved builds tab', async ({ page }) => {
	await login(page);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await content(page).getByRole('button', { name: 'Добавить проект', exact: true }).first().click();
	const form = content(page).locator('form.project-form');
	const name = `Workspace project ${Date.now()}`;
	await form.getByLabel('Название', { exact: true }).fill(name);
	await form.getByLabel('URL репозитория (HTTP/HTTPS)').fill('https://example.org/workspace.git');
	await form.getByRole('button', { name: 'Создать', exact: true }).click();
	await form.getByRole('button', { name: 'Сохранить проект', exact: true }).click();
	await expect(content(page).getByRole('heading', { name, exact: true })).toBeVisible();
	await expect(page.getByRole('tab', { name: 'Новый проект', exact: true })).toHaveCount(0);
	await page.getByRole('tab', { name: 'Сборки', exact: true }).click();
	await content(page).getByRole('button', { name: 'Запустить сборку', exact: true }).click();
	await content(page).getByRole('dialog').locator('.el-select').click();
	await expect(content(page).getByRole('option', { name, exact: true })).toBeVisible();
});

test('tab menu supports keyboard, stays inside the viewport and closes a group without reloading survivors', async ({ page }, testInfo) => {
	await login(page);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await expect(content(page).getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	const settings = page.getByRole('tab', { name: 'Настройки', exact: true });
	const projects = page.getByRole('tab', { name: 'Проекты', exact: true });
	await settings.press('Shift+F10');
	await expect(page.getByRole('menu')).toBeVisible();
	await expect(page.getByRole('menu')).toBeFocused();
	await page.getByRole('menu').press('ArrowUp');
	await expect(page.getByRole('menuitem', { name: 'Закрыть все', exact: true })).toBeFocused();
	await page.keyboard.press('ArrowDown');
	await expect(page.getByRole('menuitem', { name: 'Закрепить', exact: true })).toBeFocused();
	await page.keyboard.press('End');
	await expect(page.getByRole('menuitem', { name: 'Закрыть все', exact: true })).toBeFocused();
	await page.keyboard.press('Home');
	await expect(page.getByRole('menuitem', { name: 'Закрепить', exact: true })).toBeFocused();
	await page.keyboard.press('Enter');
	await expect(settings.locator('..')).toHaveClass(/pinned/);
	await expect(settings).toBeFocused();
	await settings.press('ContextMenu');
	await page.getByRole('menu').press('Escape');
	await expect(page.getByRole('menu')).toBeHidden();
	await expect(settings).toBeFocused();
	await projects.click({ button: 'right' });
	await expect(settings).toHaveAttribute('aria-selected', 'true');
	await page.getByRole('menuitem', { name: 'Закрыть все', exact: true }).click();
	await expect(projects).toHaveCount(0);
	await expect(settings).toBeVisible();
	await expect(settings).toHaveAttribute('aria-selected', 'true');
	await expect(content(page).getByRole('heading', { name: 'Настройки', exact: true })).toBeVisible();
	await expect(content(page).getByRole('switch', { name: 'Тёмная тема' })).not.toBeChecked();
	for (const theme of ['dark', 'light']) {
		await content(page).getByText('Тёмная тема', { exact: true }).click();
		await expect(page.locator('html')).toHaveClass(theme === 'dark' ? 'dark' : '');
		await page.setViewportSize({ width: 390, height: 844 });
		await settings.click({ button: 'right', position: { x: 95, y: 20 } });
		const menu = page.getByRole('menu');
		await expect(menu).toBeVisible();
		await expect
			.poll(async () => {
				const box = await menu.boundingBox();
				return !!box && box.x >= 0 && box.y >= 0 && box.x + box.width <= 390 && box.y + box.height <= 844;
			})
			.toBe(true);
		await page.screenshot({ path: testInfo.outputPath(`tabs-menu-${theme}.png`), animations: 'disabled' });
		await menu.press('Escape');
	}
});
