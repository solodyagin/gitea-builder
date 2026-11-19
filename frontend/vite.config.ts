import { fileURLToPath, URL } from 'node:url';

import { defineConfig, loadEnv } from 'vite';
import vue from '@vitejs/plugin-vue';
import vueDevTools from 'vite-plugin-vue-devtools';

import Components from 'unplugin-vue-components/vite';
import AutoImport from 'unplugin-auto-import/vite';
import { ElementPlusResolver } from 'unplugin-vue-components/resolvers';

// https://vitejs.dev/config/
export default defineConfig(({ mode }) => {
	const env = loadEnv(mode, process.cwd(), '');

	return {
		build: { outDir: '../web/app', emptyOutDir: true },
		plugins: [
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
