import { fileURLToPath } from 'node:url';
import { mergeConfig, defineConfig } from 'vitest/config';
import viteConfig from './vite.config.ts';

export default defineConfig((configEnv) =>
	mergeConfig(
		viteConfig(configEnv),
		defineConfig({
			test: {
				// Vite преобразует CJS-валидатор Element Plus так же, как при сборке приложения.
				server: { deps: { inline: ['element-plus'] } },
				environment: 'jsdom',
				include: ['src/**/*.test.ts'],
				root: fileURLToPath(new URL('./', import.meta.url)),
			},
		})
	)
);
