import { beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { reactive } from 'vue';
import App from '@/App.vue';
import { http } from '@/api';

const state = vi.hoisted(() => ({ auth: {} as { user: { id: number; username: string; role: string } | null; isAdmin: boolean }, route: {} as { path: string } }));
vi.mock('@/api', () => ({ http: { get: vi.fn<typeof http.get>() } }));
vi.mock('@/stores/auth', () => ({ useAuthStore: () => state.auth }));
vi.mock('vue-router', () => ({ useRoute: () => state.route, useRouter: () => ({ push: vi.fn<() => void>() }) }));

function renderApp() {
	return mount(App, { global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, RouterView: true, WorkspaceTabs: true, AppIcon: true, OfflineScreen: true } } });
}

describe('server build version', () => {
	beforeEach(() => {
		vi.resetAllMocks();
		state.auth = reactive({ user: null, isAdmin: false });
		state.route = reactive({ path: '/login' });
	});

	it('loads the server version after login without reloading the page', async () => {
		vi.mocked(http.get).mockResolvedValue({ data: { version: 'v1.2.0-3-g1234567-dirty' } });
		const wrapper = renderApp();
		expect(http.get).not.toHaveBeenCalled();
		expect(wrapper.find('.version').exists()).toBe(false);
		state.auth.user = { id: 1, username: 'user', role: 'viewer' };
		state.route.path = '/builds';
		await flushPromises();
		expect(http.get).toHaveBeenCalledWith('/version');
		expect(wrapper.find('.topbar').exists()).toBe(false);
		expect(wrapper.get('.sidebar-bottom .version').text()).toBe('SELF-HOSTED · v1.2.0-3-g1234567-dirty');
		wrapper.unmount();
	});

	it('keeps the interface usable when version loading fails', async () => {
		vi.mocked(http.get).mockRejectedValue(new Error('offline'));
		state.auth.user = { id: 1, username: 'user', role: 'viewer' };
		state.route.path = '/builds';
		const wrapper = renderApp();
		await flushPromises();
		expect(wrapper.get('.sidebar-bottom .version').text()).toContain('Версия недоступна');
		expect(wrapper.get('nav').text()).toContain('Сборки');
		wrapper.unmount();
	});

	it('ignores the previous session response after logout', async () => {
		let resolve!: (value: unknown) => void;
		vi.mocked(http.get).mockReturnValue(
			new Promise((done) => {
				resolve = done;
			})
		);
		state.auth.user = { id: 1, username: 'user', role: 'viewer' };
		state.route.path = '/builds';
		const wrapper = renderApp();
		state.auth.user = null;
		await flushPromises();
		resolve({ data: { version: 'old-session' } });
		await flushPromises();
		expect(wrapper.get('.sidebar-bottom .version').text()).toContain('Версия недоступна');
		wrapper.unmount();
	});
});
