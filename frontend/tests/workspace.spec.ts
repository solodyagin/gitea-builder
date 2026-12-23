import { test, expect } from './fixtures';

// Тема общего тестового пользователя не должна зависеть от предыдущих сценариев.
test.beforeEach(async ({ page }) => {
	await page.route('**/api/me', async (route) => {
		const response = await route.fetch();
		await route.fulfill({ response, json: { ...(await response.json()), theme: null } });
	});
});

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

test.describe('loading workspace frames', () => {
	test.use({ serviceWorkers: 'block' });

	for (const theme of [
		{ name: 'system-dark', colorScheme: 'dark', saved: {}, rootClass: 'dark' },
		{ name: 'saved-dark', colorScheme: 'light', saved: { builder_theme: 'dark' }, rootClass: 'dark' },
		{ name: 'light', colorScheme: 'light', saved: {}, rootClass: '' },
	] as const) {
		test(`shows the workspace background until the frame loads in ${theme.name}`, async ({ page }) => {
			await page.emulateMedia({ colorScheme: theme.colorScheme });
			await page.route('**/api/me', async (route) => {
				const response = await route.fetch();
				await route.fulfill({ response, json: { ...(await response.json()), theme: theme.name === 'saved-dark' ? 'dark' : null } });
			});
			await page.addInitScript((saved) => {
				for (const [key, value] of Object.entries(saved)) localStorage.setItem(key, value);
			}, theme.saved);
			await login(page);
			const root = page.locator('html');
			await expect(root).toHaveClass(theme.rootClass);
			const background = await root.evaluate((el) => getComputedStyle(el).backgroundColor);
			const gate = Promise.withResolvers<void>();
			await page.route(
				(url) => url.pathname === '/projects',
				async (route) => {
					await gate.promise;
					await route.continue();
				}
			);
			await page.getByRole('link', { name: 'Проекты', exact: true }).click();
			const panel = page.getByRole('tabpanel', { name: 'Проекты', exact: true });
			try {
				await expect(panel).toHaveCSS('background-color', background);
				await expect(panel.locator('iframe')).toHaveCSS('visibility', 'hidden');
			} finally {
				gate.resolve();
			}
			const heading = content(page).getByRole('heading', { name: 'Проекты', exact: true });
			await expect(heading).toBeVisible();
			await page.getByRole('tab', { name: 'Сборки', exact: true }).click();
			await expect(content(page).getByRole('heading', { name: /^Сборки/ })).toBeVisible();
			await page.getByRole('tab', { name: 'Проекты', exact: true }).click();
			await expect(heading).toBeVisible();
		});
	}
});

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
	await page.getByRole('dialog', { name: 'Выход из аккаунта' }).getByRole('button', { name: 'Выйти', exact: true }).click();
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
	await form.getByRole('button', { name: 'Генерировать', exact: true }).click();
	await content(page).getByRole('button', { name: 'Сохранить проект', exact: true }).click();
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

test('closing a detached window removes its page from the saved workspace', async ({ page }) => {
	await login(page);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await expect(content(page).getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	const opened = page.waitForEvent('popup');
	await tabCommand(page, 'Проекты', 'В отдельном окне');
	const popup = await opened;
	await expect(popup.getByRole('button', { name: 'Вернуть во вкладки' })).toBeVisible();
	await expect(page.getByRole('tab', { name: 'Проекты', exact: true })).toHaveCount(0);
	await popup.close();
	await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('builder_tabs_1')!).tabs.some((tab: { path: string }) => tab.path === '/projects'))).toBe(false);
	await expect(page.getByRole('tab', { name: 'Сборки', exact: true })).toHaveAttribute('aria-selected', 'true');
	await page.reload();
	await expect(page.getByRole('tab', { name: 'Сборки', exact: true })).toBeVisible();
	await expect(page.getByRole('tab', { name: 'Проекты', exact: true })).toHaveCount(0);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await expect(content(page).getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
});

test('logout warns about a draft in an inactive tab and cancellation keeps it', async ({ page }) => {
	await login(page);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await content(page).getByRole('button', { name: 'Добавить проект', exact: true }).first().click();
	await content(page).getByLabel('Название', { exact: true }).fill('Logout draft');
	await page.getByRole('tab', { name: 'Сборки', exact: true }).click();
	await page.getByRole('button', { name: 'Выйти', exact: true }).click();
	const dialog = page.getByRole('dialog', { name: 'Выход из аккаунта' });
	await expect(dialog).toContainText('Несохранённые изменения');
	await dialog.getByRole('button', { name: 'Отмена', exact: true }).click();
	await page.getByRole('tab', { name: 'Новый проект', exact: true }).click();
	await expect(content(page).getByLabel('Название', { exact: true })).toHaveValue('Logout draft');
	await page.getByRole('button', { name: 'Выйти', exact: true }).click();
	await dialog.getByRole('button', { name: 'Выйти', exact: true }).click();
	await expect(page).toHaveURL(/\/login$/);
	await expect(page.locator('iframe')).toHaveCount(0);
});

test('build tab icons follow live updates while the build page is inactive', async ({ page }) => {
	await page.addInitScript(() => {
		class TestSocket {
			onopen: (() => void) | null = null;
			onmessage: (() => void) | null = null;
			onclose: (() => void) | null = null;
			update = () => this.onmessage?.();
			constructor() {
				window.addEventListener('test-build-update', this.update);
				queueMicrotask(() => this.onopen?.());
			}
			close() {
				window.removeEventListener('test-build-update', this.update);
			}
		}
		window.WebSocket = TestSocket as unknown as typeof WebSocket;
	});
	let status = 'pending';
	await page.route('**/api/builds/777', (route) =>
		route.fulfill({
			json: {
				id: 777,
				project_id: 777,
				project: { id: 777, name: 'Live icons', repo_url: 'https://example.org/live.git', owner_id: null, icon: '' },
				commit_message: '',
				commit_sha: '',
				commit_author: '',
				ref: 'main',
				status,
				steps: [],
				queued_at: new Date().toISOString(),
				started_at: null,
				finished_at: null,
			},
		})
	);
	await page.route('**/api/projects/777/releases?*', (route) => route.fulfill({ json: { items: [], next_cursor: '' } }));
	await page.route('**/api/builds/777/artifacts', (route) => route.fulfill({ json: { items: [] } }));
	await login(page);
	await page.goto('/builds/777');
	const tab = page.getByRole('tab', { name: /^Сборка Live icons #777/ });
	await expect(tab).toHaveAttribute('aria-label', 'Сборка Live icons #777 — В очереди');
	await tab.hover();
	await expect(page.getByRole('tooltip', { name: 'Сборка Live icons #777 — В очереди' })).toBeVisible();
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	for (const [nextStatus, label] of [
		['running', 'Выполняется'],
		['cancel_requested', 'Ожидает отмены'],
		['success', 'Успешно'],
		['failed', 'Ошибка'],
		['cancelled', 'Отменена'],
	]) {
		status = nextStatus!;
		await page.locator('iframe[title="Сборка Live icons #777"]').evaluate((el) => (el as HTMLIFrameElement).contentWindow!.dispatchEvent(new Event('test-build-update')));
		await expect(tab).toHaveAttribute('aria-label', `Сборка Live icons #777 — ${label}`);
		await tab.focus();
		await expect(page.getByRole('tooltip', { name: `Сборка Live icons #777 — ${label}` })).toBeVisible();
		await expect(tab.locator('.workspace-tab-icon')).toHaveClass(new RegExp(nextStatus!));
		await expect(tab).toHaveAttribute('aria-selected', 'false');
	}
});

test('confirmed logout closes a managed dirty window without another prompt', async ({ page }) => {
	await login(page);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await content(page).getByRole('button', { name: 'Добавить проект', exact: true }).first().click();
	await expect(content(page).getByLabel('Название', { exact: true })).toBeVisible();
	const opened = page.waitForEvent('popup');
	await tabCommand(page, 'Новый проект', 'В отдельном окне');
	const popup = await opened;
	await expect(popup.getByRole('button', { name: 'Вернуть во вкладки' })).toBeVisible();
	await expect(page.getByRole('tab', { name: 'Новый проект', exact: true })).toHaveCount(0);
	await popup.getByLabel('Название', { exact: true }).fill('Window draft');
	let prompts = 0;
	popup.on('dialog', async (dialog) => {
		prompts++;
		await dialog.dismiss();
	});
	await page.getByRole('button', { name: 'Выйти', exact: true }).click();
	const dialog = page.getByRole('dialog', { name: 'Выход из аккаунта' });
	await expect(dialog).toContainText('Несохранённые изменения');
	await dialog.getByRole('button', { name: 'Выйти', exact: true }).click();
	await expect(page).toHaveURL(/\/login$/);
	await expect.poll(() => popup.isClosed()).toBe(true);
	expect(prompts).toBe(0);
});

test('middle click closes ordinary tabs and preserves pinned, root and dirty tabs', async ({ page }) => {
	await login(page);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await expect(content(page).getByRole('heading', { name: 'Проекты', exact: true })).toBeVisible();
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	await page.getByRole('tab', { name: 'Проекты', exact: true }).click({ button: 'middle' });
	await expect(page.getByRole('tab', { name: 'Проекты', exact: true })).toHaveCount(0);
	await expect(page.getByRole('tab', { name: 'Настройки', exact: true })).toHaveAttribute('aria-selected', 'true');
	await tabCommand(page, 'Настройки', 'Закрепить');
	await page.getByRole('tab', { name: 'Настройки', exact: true }).click({ button: 'middle' });
	await page.getByRole('tab', { name: 'Сборки', exact: true }).click({ button: 'middle' });
	await expect(page.getByRole('tab', { name: 'Настройки', exact: true })).toBeVisible();
	await expect(page.getByRole('tab', { name: 'Сборки', exact: true })).toBeVisible();
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await content(page).getByRole('button', { name: 'Добавить проект', exact: true }).first().click();
	await content(page).getByLabel('Название', { exact: true }).fill('Middle-click draft');
	page.once('dialog', (dialog) => dialog.dismiss());
	await page.getByRole('tab', { name: 'Новый проект', exact: true }).click({ button: 'middle' });
	await expect(content(page).getByLabel('Название', { exact: true })).toHaveValue('Middle-click draft');
	page.once('dialog', (dialog) => dialog.accept());
	await page.getByRole('tab', { name: 'Новый проект', exact: true }).click({ button: 'middle' });
	await expect(page.getByRole('tab', { name: 'Новый проект', exact: true })).toHaveCount(0);
});

test('switching preserves document and nested table scroll without resizing frames', async ({ page }) => {
	await page.route('**/api/builds?*', (route) =>
		route.fulfill({
			json: {
				items: Array.from({ length: 35 }, (_, index) => ({
					id: index + 1,
					project_id: 1,
					project: { id: 1, name: 'Scroll preservation', icon: '', owner_id: null },
					commit_sha: '',
					commit_message: `Build ${index + 1}`,
					commit_author: '',
					ref: 'main',
					status: 'success',
					queued_at: '2026-11-12T08:00:00Z',
					started_at: null,
					finished_at: null,
					steps: [],
				})),
				next_cursor: '',
			},
		})
	);
	await page.route('**/api/audit-events**', (route) =>
		route.fulfill({
			json: {
				items: Array.from({ length: 60 }, (_, index) => ({
					id: index + 1,
					username: `scroll-user-${index}`,
					actor_type: 'user',
					action: 'project.update',
					resource_type: 'project',
					resource_id: 1,
					outcome: 'success',
					status_code: 200,
					ip: '127.0.0.1',
					request_id: `scroll-${index}`,
					created_at: '2026-11-12T08:00:00Z',
				})),
				next_cursor: '',
			},
		})
	);
	await page.setViewportSize({ width: 1440, height: 1000 });
	await login(page);
	await expect(content(page).locator('.build-card')).toHaveCount(35);
	const builds = page.frames().find((frame) => frame.parentFrame() && frame.url().endsWith('/builds'))!;
	await builds.evaluate(() => document.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollTo(0, 800));
	await expect.poll(() => builds.evaluate(() => document.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollTop)).toBe(800);
	const height = await builds.evaluate(() => innerHeight);
	await page.getByRole('link', { name: 'Справка', exact: true }).click();
	await expect(content(page).locator('.help-article h1')).toBeVisible();
	expect(await builds.evaluate(() => innerHeight)).toBe(height);
	expect(await builds.evaluate(() => document.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollTop)).toBe(800);
	await page.getByRole('tab', { name: 'Сборки', exact: true }).click();
	await expect.poll(() => builds.evaluate(() => document.querySelector('.workspace-page-scroll > .el-scrollbar__wrap')!.scrollTop)).toBe(800);
	await page.getByRole('link', { name: 'Журнал действий', exact: true }).click();
	const table = content(page).locator('.el-table__body-wrapper .el-scrollbar__wrap');
	await expect(content(page).locator('.el-table__row')).toHaveCount(60);
	await table.evaluate((el) => {
		el.scrollTop = 450;
	});
	await expect.poll(() => table.evaluate((el) => el.scrollTop)).toBe(450);
	await page.getByRole('tab', { name: 'Сборки', exact: true }).click();
	await page.getByRole('tab', { name: 'Сборки', exact: true }).press('End');
	await expect(page.getByRole('tab', { name: 'Журнал действий', exact: true })).toHaveAttribute('aria-selected', 'true');
	await expect.poll(() => table.evaluate((el) => el.scrollTop)).toBe(450);
	await expect(page.getByRole('tabpanel')).toHaveCount(1);
	await expect(page.locator('.workspace-panel[inert]')).toHaveCount(2);
	expect(page.frames()).toContain(builds);
});

test('closing returns a build to its audit opener across reordering and reload', async ({ page }) => {
	await page.route('**/api/audit-events**', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						id: 1,
						actor_type: 'user',
						username: 'admin',
						action: 'build.trigger',
						resource_type: 'build',
						resource_id: 902,
						build_id: 902,
						outcome: 'success',
						status_code: 202,
						ip: '127.0.0.1',
						request_id: 'opener',
						created_at: '2026-11-12T08:00:00Z',
					},
				],
				next_cursor: '',
			},
		})
	);
	await page.route('**/api/builds/902', (route) =>
		route.fulfill({
			json: {
				id: 902,
				project_id: 902,
				project: { id: 902, name: 'Opener test', repo_url: 'https://example.org/opener.git', owner_id: null },
				commit_message: '',
				commit_sha: '',
				commit_author: '',
				ref: 'main',
				status: 'pending',
				steps: [],
				queued_at: '2026-11-12T08:00:00Z',
				started_at: null,
				finished_at: null,
			},
		})
	);
	await page.route('**/api/projects/902/releases*', (route) => route.fulfill({ json: { items: [], next_cursor: '' } }));
	await login(page);
	await page.getByRole('link', { name: 'Журнал действий', exact: true }).click();
	await content(page).getByRole('link', { name: 'Задание #902', exact: true }).click();
	await expect(content(page).getByRole('heading', { name: /Opener test/ })).toBeVisible();
	await page.getByRole('link', { name: 'Настройки', exact: true }).click();
	await page.getByRole('tab', { name: /^Сборка Opener test #902/ }).click();
	await page.getByRole('tab', { name: /^Сборка Opener test #902/ }).press('Alt+ArrowRight');
	await page.reload();
	await expect(content(page).getByRole('heading', { name: /Opener test/ })).toBeVisible();
	await page.getByRole('button', { name: 'Закрыть: Сборка Opener test #902', exact: true }).click();
	await expect(page.getByRole('tab', { name: 'Журнал действий', exact: true })).toHaveAttribute('aria-selected', 'true');
	await expect(content(page).getByRole('heading', { name: 'Журнал действий', exact: true })).toBeVisible();
});

for (const method of ['button', 'middle', 'keyboard'] as const) {
	test(`closing a tab via ${method} restores focus without showing a tooltip`, async ({ page }) => {
		await page.clock.install();
		await login(page);
		await page.getByRole('link', { name: 'Проекты', exact: true }).click();
		await page.getByRole('link', { name: 'Настройки', exact: true }).click();
		const projects = page.getByRole('tab', { name: 'Проекты', exact: true });
		const settings = page.getByRole('tab', { name: 'Настройки', exact: true });
		const close = {
			button: () => page.getByRole('button', { name: 'Закрыть: Настройки', exact: true }).click(),
			middle: () => settings.click({ button: 'middle' }),
			keyboard: () => settings.press('Delete'),
		};
		await close[method]();
		await expect(settings).toHaveCount(0);
		await expect(projects).toHaveAttribute('aria-selected', 'true');
		await expect(projects).toBeFocused();
		await page.clock.runFor(1000);
		await expect(page.getByRole('tooltip')).toHaveCount(0);
		await projects.hover();
		await page.clock.runFor(1000);
		await expect(page.getByRole('tooltip', { name: 'Проекты', exact: true })).toHaveCount(0);
		await page.getByRole('link', { name: 'Сборки', exact: true }).focus();
		await page.mouse.move(0, 0);
		await page.clock.runFor(1000);
		await projects.focus();
		await page.clock.runFor(1000);
		await expect(page.getByRole('tooltip', { name: 'Проекты', exact: true })).toHaveCount(0);
	});
}

test('close control stays an icon without a button surface in either theme', async ({ page }, testInfo) => {
	await login(page);
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	const close = page.getByRole('button', { name: 'Закрыть: Проекты', exact: true });
	for (const theme of ['light', 'dark']) {
		await page.evaluate((value) => {
			localStorage.setItem('builder_theme', value);
			window.dispatchEvent(new StorageEvent('storage', { key: 'builder_theme' }));
		}, theme);
		await page.setViewportSize({ width: theme === 'dark' ? 390 : 1440, height: 1000 });
		await expect(close).toHaveCSS('border-top-width', '0px');
		await expect(close).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
		await close.hover();
		await expect(close).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
		await page.getByRole('tab', { name: 'Проекты', exact: true }).focus();
		await page.keyboard.press('Tab');
		await expect(close).toBeFocused();
		await expect(close).toHaveCSS('outline-style', 'solid');
		await page.screenshot({ path: testInfo.outputPath(`tab-close-${theme}.png`) });
	}
});

test('only ordinary tabs scroll and fixed overflow stays accessible in both themes', async ({ page }) => {
	await login(page);
	await page.evaluate(() =>
		localStorage.setItem(
			'builder_tabs_1',
			JSON.stringify({
				tabs: Array.from({ length: 18 }, (_, index) => ({ path: `/projects/${index + 1}/edit`, pinned: index < 6 })),
				active: '/builds',
			})
		)
	);
	await page.goto('/');
	const ordinary = page.locator('.workspace-tabs-ordinary .el-scrollbar__wrap');
	for (const width of [1280, 390]) {
		await page.setViewportSize({ width, height: 844 });
		for (const dark of [false, true]) {
			await page.evaluate((value) => document.documentElement.classList.toggle('dark', value), dark);
			const root = page.getByRole('tab', { name: 'Сборки', exact: true });
			await expect
				.poll(() => root.evaluate((el) => Math.abs(el.closest('.workspace-tabs')!.getBoundingClientRect().bottom - el.closest('.workspace-tab')!.getBoundingClientRect().bottom)))
				.toBeLessThan(1);
			const fixed = page.locator('.workspace-tabs-fixed');
			const before = await fixed.boundingBox();
			await ordinary.evaluate((el) => {
				el.scrollLeft = el.scrollWidth;
			});
			expect(await ordinary.evaluate((el) => el.scrollLeft)).toBeGreaterThan(0);
			await expect(root).toBeVisible();
			expect((await fixed.boundingBox())!.x).toBe(before!.x);
			expect(await fixed.evaluate((el) => el.scrollLeft)).toBe(0);
			expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
			await page.screenshot({ path: `test-results/tabs-${width}-${dark ? 'dark' : 'light'}.png` });
		}
	}
	const rootTab = page.getByRole('tab', { name: 'Сборки', exact: true });
	await expect(rootTab.locator('.workspace-label')).toBeHidden();
	await rootTab.hover();
	await expect(page.getByRole('tooltip', { name: 'Сборки', exact: true })).toBeVisible();
	await page.getByRole('button', { name: 'Другие закреплённые вкладки' }).click();
	await expect(page.getByRole('menuitem', { name: 'Настройки проекта #6', exact: true })).toBeVisible();
	await page.getByRole('menu').press('Escape');
	await page.getByRole('tab', { name: 'Сборки', exact: true }).press('End');
	await expect(page).toHaveURL(/projects\/18\/edit$/);
	expect(await ordinary.evaluate((el) => el.scrollLeft)).toBeGreaterThan(0);
});
