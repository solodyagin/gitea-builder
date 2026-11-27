import { execFile } from 'node:child_process';
import { createServer } from 'node:http';
import { mkdtemp, readFile, rm, stat } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { resolve, extname } from 'node:path';
import { promisify } from 'node:util';

import type { Server } from 'node:http';
import type { Page } from '@playwright/test';

import { test, expect, workspace } from './fixtures';

const execute = promisify(execFile);
let temporary = '';
let directory = '';
let server: Server;
let origin = '';
let failDownload = false;
let downloads = 0;
const types: Record<string, string> = {
	'.js': 'text/javascript',
	'.css': 'text/css',
	'.html': 'text/html',
	'.svg': 'image/svg+xml',
	'.webmanifest': 'application/manifest+json',
	'.png': 'image/png',
};

test.beforeAll(async () => {
	test.setTimeout(120000);
	temporary = await mkdtemp(resolve(tmpdir(), 'builder-pwa-'));
	for (const version of ['first', 'second']) {
		await execute('pnpm', ['exec', 'vite', 'build', '--outDir', resolve(temporary, version)], {
			cwd: process.cwd(),
			env: { ...process.env, VITE_APP_TITLE: `PWA ${version}` },
			maxBuffer: 1024 * 1024,
		});
	}
	server = createServer(async (request, response) => {
		const path = new URL(request.url ?? '/', 'http://localhost').pathname;
		if (path.startsWith('/api/')) {
			try {
				const headers = { ...request.headers };
				delete headers.host;
				const body: Buffer[] = [];
				for await (const part of request) body.push(Buffer.from(part));
				const upstream = await fetch(`http://127.0.0.1:18080${request.url}`, {
					method: request.method,
					headers: Object.fromEntries(Object.entries(headers).filter((entry): entry is [string, string] => typeof entry[1] === 'string')),
					body: body.length ? Buffer.concat(body) : undefined,
				});
				response.writeHead(upstream.status, Object.fromEntries(upstream.headers));
				response.end(Buffer.from(await upstream.arrayBuffer()));
			} catch {
				response.writeHead(502).end();
			}
			return;
		}
		if (request.headers['cache-control']?.includes('no-cache') || request.headers['cache-control']?.includes('no-store')) {
			if (path !== '/sw.js') downloads++;
		}
		if (failDownload && path.startsWith('/assets/') && directory.endsWith('second')) {
			response.writeHead(503).end();
			return;
		}
		try {
			let file = resolve(directory, path === '/' ? './index.html' : `.${path}`);
			if (!file.startsWith(`${directory}/`)) throw new Error('Invalid path');
			if (!(await stat(file).catch(() => null))?.isFile()) {
				if (path.startsWith('/assets/')) {
					response.writeHead(404).end();
					return;
				}
				file = resolve(directory, 'index.html');
			}
			response.writeHead(200, { 'Content-Type': types[extname(file)] ?? 'application/octet-stream', 'Cache-Control': 'no-store' });
			response.end(await readFile(file));
		} catch {
			response.writeHead(404).end();
		}
	});
	await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
	const address = server.address();
	if (!address || typeof address === 'string') throw new Error('Fixture server not started');
	origin = `http://127.0.0.1:${address.port}`;
});

test.beforeEach(() => {
	directory = resolve(temporary, 'first');
	failDownload = false;
	downloads = 0;
});

test.afterAll(async () => {
	await new Promise<void>((resolve) => server?.close(() => resolve()));
	if (temporary) await rm(temporary, { recursive: true, force: true });
});

async function controlled(page: Page) {
	await page.goto(`${origin}/login`);
	await page.evaluate(async () => {
		await navigator.serviceWorker.ready;
	});
	await expect.poll(() => page.evaluate(() => !!navigator.serviceWorker.controller)).toBe(true);
	await page.reload();
	await expect(page.locator('meta[name="builder-version"]')).toHaveCount(1);
}

async function update(page: Page) {
	directory = resolve(temporary, 'second');
	await page.evaluate(async () => {
		await (await navigator.serviceWorker.getRegistration())?.update();
	});
	await expect(page.getByRole('dialog', { name: 'Доступна новая версия интерфейса' })).toBeVisible();
}

async function version(page: Page) {
	return page.locator('meta[name="builder-version"]').getAttribute('content');
}

test('defers download, survives a failed download, then updates every open window', async ({ page, context }) => {
	await controlled(page);
	const previous = await version(page);
	const second = await context.newPage();
	await second.goto(`${origin}/login`);
	downloads = 0;
	await update(page);
	expect(downloads).toBe(0);
	for (const [theme, width] of [
		['light', 1280],
		['dark', 375],
	] as const) {
		await page.setViewportSize({ width, height: 800 });
		await page.emulateMedia({ colorScheme: theme });
		await expect(page.getByRole('button', { name: 'Скачать и установить', exact: true })).toBeInViewport();
		await page.screenshot({ path: test.info().outputPath(`update-${theme}-${width}.png`), animations: 'disabled' });
	}
	await page.getByRole('button', { name: 'Позже', exact: true }).focus();
	await page.keyboard.press('Tab');
	await expect(page.getByRole('button', { name: 'Скачать и установить', exact: true })).toBeFocused();
	await page.getByRole('button', { name: 'Позже', exact: true }).click();
	await page.getByRole('button', { name: 'Обновить интерфейс', exact: true }).click();
	failDownload = true;
	await page.getByRole('button', { name: 'Скачать и установить', exact: true }).click();
	await expect(page.getByRole('alert')).toBeVisible();
	expect(await version(page)).toBe(previous);
	failDownload = false;
	await page.getByRole('button', { name: 'Скачать и установить', exact: true }).click();
	await expect.poll(() => version(page), { timeout: 20000 }).not.toBe(previous);
	await expect.poll(() => version(second)).not.toBe(previous);
	await expect(page.getByRole('dialog')).toHaveCount(0);
	await expect(second.getByRole('dialog')).toHaveCount(0);
});

test('protects unsaved workspace forms when another window postpones installation', async ({ page, context }) => {
	await controlled(page);
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await page.getByRole('link', { name: 'Проекты', exact: true }).click();
	await workspace(page).getByRole('button', { name: 'Добавить проект', exact: true }).first().click();
	const name = workspace(page).getByLabel('Название', { exact: true });
	await name.fill('unsaved-update-project');
	const previous = await version(page);
	const second = await context.newPage();
	await second.goto(`${origin}/builds`);
	await update(second);
	await second.getByRole('button', { name: 'Скачать и установить', exact: true }).click();
	await expect(page.getByRole('dialog', { name: 'Подтвердите обновление интерфейса' })).toBeVisible();
	await page.getByRole('button', { name: 'Отложить', exact: true }).click();
	await expect(second.getByRole('alert')).toBeVisible();
	expect(await version(page)).toBe(previous);
	await page.getByRole('button', { name: 'Позже', exact: true }).click();
	await expect(name).toHaveValue('unsaved-update-project');
	await second.getByRole('button', { name: 'Скачать и установить', exact: true }).click();
	await page.getByRole('button', { name: 'Установить', exact: true }).click();
	await expect.poll(() => version(page), { timeout: 20000 }).not.toBe(previous);
	await expect(page.getByRole('tab', { name: 'Новый проект', exact: true })).toBeVisible();
	await expect(workspace(page).getByLabel('Название', { exact: true })).toHaveValue('');
});

test('closing all windows does not consent to downloading the next version', async ({ page, context }) => {
	await controlled(page);
	const previous = await version(page);
	await update(page);
	await page.close();
	const reopened = await context.newPage();
	await reopened.goto(`${origin}/login`);
	await expect(reopened.getByRole('dialog', { name: 'Доступна новая версия интерфейса' })).toBeVisible();
	expect(await version(reopened)).toBe(previous);
	await reopened.getByRole('button', { name: 'Скачать и установить', exact: true }).click();
	await expect.poll(() => version(reopened)).not.toBe(previous);
});
