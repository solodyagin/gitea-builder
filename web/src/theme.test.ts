import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApp, defineComponent, nextTick } from 'vue';
import { mount } from '@vue/test-utils';
import Settings from './views/Settings.vue';
import { initializeTheme, useTheme } from './theme';

vi.mock('element-plus/es/components/base/style/css', () => ({}));
vi.mock('element-plus/es/components/switch/style/css', () => ({}));
vi.mock('element-plus/es/components/alert/style/css', () => ({}));
vi.mock('element-plus/es/components/input/style/css', () => ({}));
vi.mock('element-plus/es/components/button/style/css', () => ({}));
vi.mock('./components/DeployServers.vue', () => ({ default: { template: '<div />' } }));
vi.mock('./components/StorageSettings.vue', () => ({ default: { template: '<div />' } }));
vi.mock('./stores/auth', () => ({ useAuthStore: () => ({ isAdmin: false }) }));
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }));

let preference: EventTarget & { matches: boolean };
let dispose: (() => void) | undefined;

beforeEach(() => {
	localStorage.clear();
	document.documentElement.classList.remove('dark');
	preference = Object.assign(new EventTarget(), { matches: false });
	vi.stubGlobal(
		'matchMedia',
		vi.fn(() => preference)
	);
});

afterEach(() => {
	dispose?.();
	vi.unstubAllGlobals();
	localStorage.clear();
	document.documentElement.classList.remove('dark');
});

function changeSystemTheme(isDark: boolean) {
	preference.matches = isDark;
	preference.dispatchEvent(Object.assign(new Event('change'), { matches: isDark }));
}

describe('theme preference', () => {
	it.each([false, true])('uses the system theme (%s) without saving it', (isDark) => {
		preference.matches = isDark;
		dispose = initializeTheme();
		expect(document.documentElement.classList.contains('dark')).toBe(isDark);
		expect(useTheme().value).toBe(isDark);
		expect(localStorage.getItem('builder_theme')).toBeNull();
	});

	it('follows system changes in both directions without saving them', () => {
		dispose = initializeTheme();
		changeSystemTheme(true);
		expect(document.documentElement.classList.contains('dark')).toBe(true);
		changeSystemTheme(false);
		expect(document.documentElement.classList.contains('dark')).toBe(false);
		expect(localStorage.getItem('builder_theme')).toBeNull();
	});

	it.each(['light', 'dark'])('keeps the saved %s theme regardless of the system theme', (saved) => {
		localStorage.setItem('builder_theme', saved);
		preference.matches = saved !== 'dark';
		dispose = initializeTheme();
		changeSystemTheme(true);
		changeSystemTheme(false);
		expect(document.documentElement.classList.contains('dark')).toBe(saved === 'dark');
	});

	it.each([null, '', 'invalid'])('ignores the legacy key and treats %s as no preference', (saved) => {
		localStorage.setItem('gb_theme', 'dark');
		if (saved !== null) localStorage.setItem('builder_theme', saved);
		dispose = initializeTheme();
		expect(useTheme().value).toBe(false);
		changeSystemTheme(true);
		expect(useTheme().value).toBe(true);
		expect(localStorage.getItem('builder_theme')).toBe(saved);
	});

	it('uses a light theme when matchMedia is unavailable', () => {
		vi.stubGlobal('matchMedia', undefined);
		document.documentElement.classList.add('dark');
		dispose = initializeTheme();
		expect(document.documentElement.classList.contains('dark')).toBe(false);
	});

	it.each([false, true])('persists a manual choice (%s) across initialization and stops following the system', (isDark) => {
		dispose = initializeTheme();
		useTheme().value = isDark;
		changeSystemTheme(!isDark);
		expect(useTheme().value).toBe(isDark);
		expect(document.documentElement.classList.contains('dark')).toBe(isDark);
		expect(localStorage.getItem('builder_theme')).toBe(isDark ? 'dark' : 'light');
		dispose = initializeTheme();
		expect(useTheme().value).toBe(isDark);
	});

	it('removes the system listener when the application unmounts', () => {
		const app = createApp(defineComponent({ render: () => null }));
		dispose = initializeTheme();
		app.onUnmount(dispose);
		app.mount(document.createElement('div'));
		app.unmount();
		changeSystemTheme(true);
		expect(useTheme().value).toBe(false);
		expect(document.documentElement.classList.contains('dark')).toBe(false);
	});

	it('keeps the settings switch synchronized and saves manual toggles', async () => {
		dispose = initializeTheme();
		const wrapper = mount(Settings, {
			global: {
				stubs: {
					ElSwitch: { name: 'ElSwitch', props: ['modelValue'], emits: ['update:modelValue'], template: '<div />' },
					ElInput: true,
					ElButton: true,
					RouterLink: true,
					DeployServers: true,
					StorageSettings: true,
				},
			},
		});
		try {
			const toggle = wrapper.findComponent({ name: 'ElSwitch' });
			expect(toggle.props('modelValue')).toBe(false);
			changeSystemTheme(true);
			await nextTick();
			expect(toggle.props('modelValue')).toBe(true);
			toggle.vm.$emit('update:modelValue', false);
			await nextTick();
			expect(document.documentElement.classList.contains('dark')).toBe(false);
			expect(localStorage.getItem('builder_theme')).toBe('light');
			changeSystemTheme(true);
			await nextTick();
			expect(toggle.props('modelValue')).toBe(false);
		} finally {
			wrapper.unmount();
		}
	});
});
