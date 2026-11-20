// --- Common ---
import { test, expect, workspace } from './fixtures';

// --- Types ---
import type { Page } from '@playwright/test';

/** Выбирает изображение через штатную кнопку Element Plus без обращения к скрытому input. */
async function selectIcon(page: Page, file: { name: string; mimeType: string; buffer: Buffer }) {
	const chooser = page.waitForEvent('filechooser');
	await workspace(page).getByRole('button', { name: 'Выбрать иконку', exact: true }).last().click();
	await (await chooser).setFiles(file);
}

test('project icons preview, persist and update old builds', async ({ page, request }, testInfo) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти' }).click();
	await expect(page).toHaveURL(/builds/);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const headers = { Authorization: `Bearer ${token}` };
	const name = 'Иконка проекта — ' + 'длинноеназвание'.repeat(8);
	const response = await request.post('/api/projects', { headers, data: { name, repo_url: 'https://example.org/icon.git', webhook_secret: 'project-icons-secret' } });
	expect(response.ok()).toBe(true);
	const project = await response.json();
	const buildResponse = await request.post('/api/builds', { headers, data: { project_id: project.id } });
	expect(buildResponse.status()).toBe(202);
	const build = await buildResponse.json();
	const images = await page.evaluate(() => {
		const canvas = document.createElement('canvas');
		canvas.width = 256;
		canvas.height = 128;
		const context = canvas.getContext('2d')!;
		context.fillStyle = '#3067e2';
		context.fillRect(0, 0, 256, 128);
		context.fillStyle = '#ffffff';
		context.font = 'bold 80px sans-serif';
		context.fillText('NG', 56, 92);
		const png = canvas.toDataURL('image/png');
		context.fillStyle = '#29a06b';
		context.fillRect(0, 0, 256, 128);
		return { png, jpeg: canvas.toDataURL('image/jpeg') };
	});

	await page.goto(`/projects/${project.id}/edit`);
	const form = workspace(page).locator('form.project-form');
	const preview = form.locator('.project-icon img');
	await expect(form.locator('.project-icon svg')).toBeVisible();
	await selectIcon(page, { name: 'icon.png', mimeType: 'image/png', buffer: Buffer.from(images.png.split(',')[1]!, 'base64') });
	await expect(preview).toHaveAttribute('src', images.png);
	let saved = await request.get('/api/projects', { headers });
	expect((await saved.json()).items.find((item: { id: number }) => item.id === project.id).icon).toBe('');
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await page.goto(`/projects/${project.id}/edit`);
	await expect(preview).toHaveCount(0);
	await selectIcon(page, { name: 'icon.png', mimeType: 'image/png', buffer: Buffer.from(images.png.split(',')[1]!, 'base64') });
	await expect(preview).toBeVisible();
	for (const width of [1280, 390]) {
		await page.setViewportSize({ width, height: 900 });
		expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
		await page.screenshot({ path: testInfo.outputPath(`project-icon-settings-${width}.png`), fullPage: true });
	}
	await workspace(page).getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(page).toHaveURL(/\/projects$/);
	const card = workspace(page)
		.locator('.project-card')
		.filter({ has: page.getByRole('heading', { name, exact: true }) });
	await expect(card.locator('.project-icon img')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
	await page.screenshot({ path: testInfo.outputPath('project-icon-list-mobile.png'), fullPage: true });

	await page.goto(`/projects/${project.id}/edit`);
	await selectIcon(page, { name: 'replacement.jpg', mimeType: 'image/jpeg', buffer: Buffer.from(images.jpeg.split(',')[1]!, 'base64') });
	await expect(preview).toHaveAttribute('src', images.jpeg);
	await workspace(page).getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(page).toHaveURL(/\/projects$/);
	saved = await request.get(`/api/builds/${build.build_id}`, { headers });
	const normalized = (await saved.json()).project.icon;
	expect(normalized).toMatch(/^data:image\/png;base64,/);
	await page.goto('/builds');
	const buildCard = workspace(page)
		.locator('.build-card')
		.filter({ has: page.getByRole('link', { name: new RegExp(`#${build.build_id}\\b`) }) });
	await expect(buildCard.locator('.project-icon img')).toHaveAttribute('src', normalized);
	for (const width of [1280, 390]) {
		await page.setViewportSize({ width, height: 900 });
		expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
		await page.screenshot({ path: testInfo.outputPath(`project-icon-builds-${width}.png`), fullPage: true });
	}

	await page.goto(`/projects/${project.id}/edit`);
	await selectIcon(page, { name: 'invalid.svg', mimeType: 'image/svg+xml', buffer: Buffer.from('<svg/>') });
	await expect(form.getByRole('alert')).toContainText('Выберите PNG или JPEG');
	await expect(preview).toHaveAttribute('src', normalized);
	await form.getByRole('button', { name: 'Удалить иконку' }).click();
	await expect(preview).toHaveCount(0);
	await workspace(page).getByRole('button', { name: 'Сохранить проект' }).click();
	await expect(page).toHaveURL(/\/projects$/);
	await page.goto('/builds');
	await expect(buildCard.locator('.project-icon img')).toHaveCount(0);
	await expect(buildCard.locator('.project-icon svg')).toBeVisible();
});
