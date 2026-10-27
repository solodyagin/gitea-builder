import { defineConfig } from 'vitest/config';
import vue from '@vitejs/plugin-vue';

import Components from 'unplugin-vue-components/vite';
import AutoImport from 'unplugin-auto-import/vite';
import { ElementPlusResolver } from 'unplugin-vue-components/resolvers';

export default defineConfig({
	plugins: [
		vue(),
		AutoImport({
			resolvers: [ElementPlusResolver()],
		}),
		Components({
			resolvers: [ElementPlusResolver()],
		}),
	],

	server: {
		fs: { allow: ['.', '../docs', '../configs/config.example.yaml', '../examples/prometheus.yml', '../examples/myapp.service'] },
		proxy: {
			'/api': {
				target: 'http://localhost:8080',
				ws: true,
			},
		},
	},

	test: {
		environment: 'jsdom',
		include: ['src/**/*.test.ts'],
	},
});
