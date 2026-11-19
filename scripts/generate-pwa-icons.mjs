import { createRequire } from 'node:module';
import { readFile, mkdir } from 'node:fs/promises';

const require = createRequire(new URL('../frontend/package.json', import.meta.url));
const { chromium } = require('@playwright/test');
const svg = await readFile(new URL('../frontend/public/favicon.svg', import.meta.url), 'utf8');
const output = new URL('../frontend/public/icons/', import.meta.url);
await mkdir(output, { recursive: true });
const browser = await chromium.launch();
try {
	for (const [name, size, maskable] of [
		['pwa-192.png', 192, false],
		['pwa-512.png', 512, false],
		['pwa-maskable-512.png', 512, true],
		['apple-touch-icon.png', 180, false],
	]) {
		const page = await browser.newPage({
			viewport: { width: size, height: size },
			deviceScaleFactor: 1,
		});
		// Масштаб 70% оставляет знак внутри безопасной области maskable-иконки.
		await page.setContent(`<style>body{margin:0;background:#56d6b0;display:grid;place-items:center;height:100vh}svg{width:${maskable ? 70 : 100}%;height:auto}</style>${svg}`);
		await page.screenshot({ path: new URL(name, output).pathname });
		await page.close();
	}
} finally {
	await browser.close();
}
