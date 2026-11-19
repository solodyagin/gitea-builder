import { globalIgnores } from 'eslint/config';
import { defineConfigWithVueTs, vueTsConfigs } from '@vue/eslint-config-typescript';
import pluginVue from 'eslint-plugin-vue';
import pluginPlaywright from 'eslint-plugin-playwright';
import pluginVitest from '@vitest/eslint-plugin';
import pluginOxlint from 'eslint-plugin-oxlint';
import skipFormatting from 'eslint-config-prettier/flat';

export default defineConfigWithVueTs(
	{ name: 'app/files-to-lint', files: ['**/*.{vue,ts,mts,tsx}'] },
	globalIgnores(['**/dist/**', '**/coverage/**', 'playwright-report/**', 'test-results/**', 'auto-imports.d.ts', 'components.d.ts']),
	...pluginVue.configs['flat/essential'],
	vueTsConfigs.recommended,
	{
		files: ['**/*.vue'],
		rules: {
			'vue/component-name-in-template-casing': ['error', 'PascalCase', { registeredComponentsOnly: false, ignores: [] }],
			// Существующие имена страниц и безопасный вывод подготовленного HTML сохраняются.
			'vue/multi-word-component-names': 'off',
			'vue/no-v-html': 'off',
		},
	},
	{ ...pluginPlaywright.configs['flat/recommended'], files: ['tests/**/*.ts'] },
	{ ...pluginVitest.configs.recommended, files: ['src/**/*.test.ts'] },
	...pluginOxlint.buildFromOxlintConfigFile('.oxlintrc.json'),
	skipFormatting
);
