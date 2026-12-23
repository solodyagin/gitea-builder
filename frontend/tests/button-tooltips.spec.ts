import { test, expect, workspace } from './fixtures';

test('project actions show tooltips only in the icon-only list', async ({ page }) => {
	await page.route('**/api/projects', (route) =>
		route.fulfill({ json: { items: [{ id: 999, name: 'Tooltip project', repo_url: 'https://example.org/project.git', target_branch: 'main', owner_id: null }] } })
	);
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(page).toHaveURL(/builds/);
	await page.goto('/projects');
	await page.clock.install();
	const content = workspace(page);
	for (const label of ['Уведомления', 'Настроить', 'Удалить']) {
		const action = content.getByRole('button', { name: label, exact: true });
		await expect(action).toHaveText(label);
		await action.hover();
		await page.clock.runFor(500);
		await expect(content.getByRole('tooltip', { name: label, exact: true })).toHaveCount(0);
		await action.focus();
		await page.mouse.move(0, 0);
		await page.clock.runFor(500);
		await expect(content.getByRole('tooltip', { name: label, exact: true })).toHaveCount(0);
	}
	await content.getByText('Список', { exact: true }).click();
	for (const label of ['Уведомления', 'Настроить', 'Удалить']) {
		const action = content.getByRole('button', { name: label, exact: true });
		await expect(action).toHaveText('');
		await action.hover();
		await expect(content.getByRole('tooltip', { name: label, exact: true })).toBeVisible();
	}
});

test('table actions keep accessible names and show tooltips on hover and keyboard focus', async ({ page }, testInfo) => {
	await page.route('**/api/users', (route) => route.fulfill({ json: { items: [{ id: 999, username: 'Tooltip user', role: 'developer', zitadel_subject: '' }] } }));
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(page).toHaveURL(/builds/);
	await page.goto('/users');
	const content = workspace(page);
	const row = content.getByRole('row').filter({ hasText: 'Tooltip user' });
	const edit = row.getByRole('button', { name: 'Изменить', exact: true });
	const remove = row.getByRole('button', { name: 'Удалить', exact: true });
	await expect(edit).toHaveText('');
	await expect(remove).toHaveText('');
	for (const theme of ['light', 'dark']) {
		await page.evaluate((value) => {
			localStorage.setItem('builder_theme', value);
			window.dispatchEvent(new StorageEvent('storage', { key: 'builder_theme' }));
		}, theme);
		for (const width of [1440, 390]) {
			await page.setViewportSize({ width, height: 900 });
			await edit.scrollIntoViewIfNeeded();
			await edit.hover();
			const editTooltip = content.getByRole('tooltip', { name: 'Изменить', exact: true });
			await expect(editTooltip).toBeVisible();
			await expect(editTooltip).toHaveAttribute('data-popper-placement', width === 1440 ? /^top$/ : /^(top|bottom)$/);
			await edit.focus();
			await page.mouse.move(0, 0);
			await expect(content.getByRole('tooltip', { name: 'Изменить', exact: true })).toBeVisible();
			await page.keyboard.press('Tab');
			await expect(remove).toBeFocused();
			await expect(content.getByRole('tooltip', { name: 'Удалить', exact: true })).toBeVisible();
			expect(await row.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
			await page.screenshot({ path: testInfo.outputPath(`table-actions-${theme}-${width}.png`), animations: 'disabled' });
			await page.keyboard.press('Tab');
			await expect(content.getByRole('tooltip')).toHaveCount(0);
		}
	}
	await edit.focus();
	await page.keyboard.press('Enter');
	await expect(content.getByRole('dialog')).toBeVisible();
	await expect(content.getByRole('dialog').getByLabel('Имя пользователя', { exact: true })).toHaveValue('Tooltip user');
	await content.getByRole('dialog').getByRole('button', { name: 'Close this dialog', exact: true }).click();
	await expect(content.getByRole('dialog')).toHaveCount(0);
	await remove.focus();
	await page.keyboard.press('Space');
	await expect(content.getByRole('dialog', { name: 'Удаление пользователя', exact: true })).toBeVisible();
});
