import { fileURLToPath, URL } from 'node:url';
import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { resolve } from 'node:path';

import { defineConfig, loadEnv } from 'vite';
import vue from '@vitejs/plugin-vue';
import vueDevTools from 'vite-plugin-vue-devtools';
import { VitePWA } from 'vite-plugin-pwa';

import Components from 'unplugin-vue-components/vite';
import AutoImport from 'unplugin-auto-import/vite';
import { ElementPlusResolver } from 'unplugin-vue-components/resolvers';

// https://vitejs.dev/config/
export default defineConfig(({ mode }) => {
	const env = loadEnv(mode, process.cwd(), '');
	let pwaOutput = '';

	return {
		build: { outDir: '../web/app', emptyOutDir: true },
		plugins: [
			{
				name: 'pwa-integrity-path',
				configResolved(config) {
					pwaOutput = resolve(config.root, config.build.outDir);
				},
			},
			VitePWA({
				strategies: 'injectManifest',
				registerType: 'prompt',
				injectRegister: false,
				manifest: false,
				srcDir: 'public',
				filename: 'sw.js',
				injectManifest: {
					globPatterns: ['**/*.{html,js,css,json,webmanifest,svg,png,ico,woff,woff2,ttf,yaml,yml,service}'],
					maximumFileSizeToCacheInBytes: 8 * 1024 * 1024,
					manifestTransforms: [
						async (entries) => {
							const worker = await readFile(fileURLToPath(new URL('./public/sw.js', import.meta.url)));
							const manifest = await Promise.all(
								entries.map(async (entry) => {
									const content = await readFile(resolve(pwaOutput, entry.url));
									return {
										...entry,
										revision: createHash('sha256').update(content).update(worker).digest('hex'),
										integrity: `sha256-${createHash('sha256').update(content).digest('base64')}`,
									};
								})
							);
							return { manifest: manifest.sort((a, b) => a.url.localeCompare(b.url)), warnings: [] };
						},
					],
				},
			}),
			vue(),
			vueDevTools(),
			AutoImport({
				resolvers: [ElementPlusResolver()],
			}),
			Components({
				resolvers: [ElementPlusResolver()],
			}),
		],

		resolve: {
			alias: {
				'@': fileURLToPath(new URL('./src', import.meta.url)),
			},
		},

		server: {
			fs: {
				// Vite проверяет и путь файла, и полный ID импорта с query; разрешаем только вложения справки.
				allow: [
					'.',
					'../docs',
					...['../configs/config.example.yaml', '../examples/prometheus.yml', '../examples/myapp.service'].flatMap((file) => [file, `${file}?url&no-inline`]),
				],
			},
			proxy: {
				[env.VITE_APP_API || '/api']: {
					target: env.VITE_APP_DEV_SERVER,
					changeOrigin: true,
					secure: false,
					ws: true,
				},
			},
		},
	};
});
