// --- External ---
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { defineComponent, reactive } from 'vue';

// --- Common ---
import { confirmation } from '@/confirmation';
import { http } from '@/api';

// --- Components ---
import App from '@/App.vue';

const state = vi.hoisted(() => ({
	auth: {} as { user: { id: number; username: string; role: string } | null; isAdmin: boolean; logout: () => Promise<void> },
	dirty: false,
	route: {} as { path: string },
}));
vi.mock('@/api', () => ({ http: { get: vi.fn<typeof http.get>() } }));
vi.mock('@/stores/auth', () => ({ useAuthStore: () => state.auth }));
vi.mock('vue-router', () => ({ useRoute: () => state.route, useRouter: () => ({ push: vi.fn<() => void>() }) }));

function renderApp() {
	return mount(App, {
		global: {
			stubs: {
				RouterLink: { template: '<a><slot /></a>' },
				RouterView: true,
				WorkspaceTabs: defineComponent({
					setup(_, { expose }) {
						expose({ hasUnsavedChanges: () => state.dirty });
						return () => null;
					},
				}),
				AppIcon: true,
				OfflineScreen: true,
			},
		},
	});
}

describe('server build version', () => {
	beforeEach(() => {
		vi.resetAllMocks();
		state.auth = reactive({ user: null, isAdmin: false, logout: vi.fn<() => Promise<void>>().mockResolvedValue(undefined) });
		state.route = reactive({ path: '/login' });
		state.dirty = false;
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

describe('logout confirmation', () => {
	it.each([false, true])('confirms logout and includes the dirty warning: %s', async (dirty) => {
		state.auth = reactive({ user: { id: 1, username: 'user', role: 'viewer' }, isAdmin: false, logout: vi.fn<() => Promise<void>>().mockResolvedValue(undefined) });
		state.route = reactive({ path: '/builds' });
		state.dirty = dirty;
		let accept!: () => void;
		const confirm = vi.spyOn(confirmation, 'confirm').mockImplementation(
			() =>
				new Promise((resolve) => {
					accept = () => resolve('confirm');
				})
		);
		const view = renderApp();
		await view.get('[aria-label="Выйти"]').trigger('click');
		await view.get('[aria-label="Выйти"]').trigger('click');
		expect(confirm).toHaveBeenCalledTimes(1);
		expect(String(confirm.mock.calls[0]?.[0]).includes('Несохранённые')).toBe(dirty);
		expect(state.auth.logout).not.toHaveBeenCalled();
		accept();
		await flushPromises();
		expect(state.auth.logout).toHaveBeenCalledTimes(1);
		view.unmount();
		confirm.mockRestore();
	});
	it('keeps the session when confirmation is cancelled', async () => {
		state.auth = reactive({ user: { id: 1, username: 'user', role: 'viewer' }, isAdmin: false, logout: vi.fn<() => Promise<void>>() });
		state.route = reactive({ path: '/builds' });
		const confirm = vi.spyOn(confirmation, 'confirm').mockRejectedValue('cancel');
		const view = renderApp();
		await view.get('[aria-label="Выйти"]').trigger('click');
		await flushPromises();
		expect(state.auth.logout).not.toHaveBeenCalled();
		expect(view.get('[aria-label="Выйти"]').attributes('disabled')).toBeUndefined();
		view.unmount();
		confirm.mockRestore();
	});
});

describe('desktop navigation', () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		localStorage.clear();
		state.auth = reactive({ user: { id: 1, username: 'user', role: 'viewer' }, isAdmin: false, logout: vi.fn<() => Promise<void>>() });
		state.route = reactive({ path: '/builds' });
		vi.mocked(http.get).mockResolvedValue({ data: { version: 'dev' } });
	});

	it('remembers collapse and restores it after remounting', async () => {
		const view = renderApp();
		await view.get('[aria-label="Свернуть панель"]').trigger('click');
		expect(view.get('[aria-label="Развернуть панель"]').attributes('aria-expanded')).toBe('false');
		expect(localStorage.getItem('builder_sidebar_collapsed')).toBe('true');
		view.unmount();
		const restored = renderApp();
		expect(restored.find('[aria-label="Развернуть панель"]').exists()).toBe(true);
		await restored.get('[aria-label="Развернуть панель"]').trigger('click');
		expect(localStorage.getItem('builder_sidebar_collapsed')).toBe('false');
		restored.unmount();
	});

	it('can collapse and expand when persistent storage is unavailable', async () => {
		vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
			throw new Error('storage unavailable');
		});
		vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
			throw new Error('storage unavailable');
		});
		const view = renderApp();
		await view.get('[aria-label="Свернуть панель"]').trigger('click');
		expect(view.find('[aria-label="Развернуть панель"]').exists()).toBe(true);
		await view.get('[aria-label="Развернуть панель"]').trigger('click');
		expect(view.find('[aria-label="Свернуть панель"]').exists()).toBe(true);
		view.unmount();
	});

	it('shows administrative sections only to administrators in either panel state', async () => {
		const view = renderApp();
		expect(view.find('[aria-label="Пользователи"]').exists()).toBe(false);
		state.auth.isAdmin = true;
		await flushPromises();
		expect(view.find('[aria-label="Пользователи"]').exists()).toBe(true);
		await view.get('[aria-label="Свернуть панель"]').trigger('click');
		state.auth.isAdmin = false;
		await flushPromises();
		expect(view.find('[aria-label="Пользователи"]').exists()).toBe(false);
		expect(view.find('[aria-label="Журнал входов"]').exists()).toBe(false);
		expect(view.find('[aria-label="Журнал действий"]').exists()).toBe(false);
		view.unmount();
	});
});
