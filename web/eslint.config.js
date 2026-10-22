import vue from 'eslint-plugin-vue';
import ts from 'typescript-eslint';

export default [
	...ts.configs.recommended,

	...vue.configs['flat/essential'],

	{
		files: ['**/*.vue'],
		languageOptions: {
			parserOptions: {
				parser: ts.parser,
			},
		},
		rules: {
			'@typescript-eslint/no-explicit-any': 'off',
			'vue/component-name-in-template-casing': [
				'error',
				'PascalCase',
				{
					registeredComponentsOnly: false, // Чтобы работало и для глобальных UI-библиотек (Element Plus)
					ignores: [],
				},
			],
			'vue/multi-word-component-names': 'off',
			'vue/no-v-html': 'off',
		},
	},
	{
		ignores: ['dist/**', 'node_modules/**', 'playwright-report/**', 'test-results/**'],
	},
];
