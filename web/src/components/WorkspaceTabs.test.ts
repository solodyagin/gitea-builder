import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { createMemoryHistory, createRouter } from 'vue-router';
import WorkspaceTabs from '@/components/WorkspaceTabs.vue';
import { useAuthStore } from '@/stores/auth';
import { useTabsStore } from '@/stores/tabs';
import { initializeWorkspaceBridge } from '@/workspace/bridge';
import { refreshToken } from '@/api';

vi.mock('@/api', () => ({ refreshToken: vi.fn<() => Promise<string>>(), isAuthenticationFailure: () => false, http: {} }));
let wrapper: VueWrapper | undefined;
let stop: (() => void) | undefined;
afterEach(() => {
	wrapper?.unmount();
	stop?.();
	localStorage.clear();
	vi.restoreAllMocks();
});

/** Создаёт оболочку с реальным роутером и хранилищем без загрузки страниц из сети. */
async function render() {
	const pinia = createPinia();
	const auth = useAuthStore(pinia);
	auth.user = { id: 1, username: 'viewer', role: 'viewer' };
	const router = createRouter({
		history: createMemoryHistory(),
		routes: ['/builds', '/projects', '/settings', '/users'].map((path) => ({ path, component: { template: '<div />' }, meta: { title: path, admin: path === '/users' } })),
	});
	await router.push('/builds');
	stop = initializeWorkspaceBridge(() => {});
	wrapper = mount(WorkspaceTabs, { attachTo: document.body, global: { plugins: [pinia, router], stubs: { AppIcon: true } } });
	await flushPromises();
	return { store: useTabsStore(pinia), router, view: wrapper };
}

/** Доставляет сообщение с настоящей ссылкой на окно iframe. */
async function message(source: Window, request: unknown) {
	window.dispatchEvent(new MessageEvent('message', { origin: location.origin, source, data: { channel: 'builder-workspace', id: 'test', request } }));
	await flushPromises();
}

describe('workspace host', () => {
	it('preserves iframe identity across switching and reordering', async () => {
		const { router, store, view } = await render();
		await router.push('/projects');
		await flushPromises();
		const frame = view.get('iframe[title="/projects"]').element;
		await router.push('/settings');
		await flushPromises();
		store.move('/projects', '/settings');
		await router.push('/projects');
		await flushPromises();
		expect(view.get('iframe[title="/projects"]').element).toBe(frame);
		expect(view.findAll('iframe')).toHaveLength(3);
	});

	it('ignores unknown windows, filters role-protected routes, and confirms dirty closure', async () => {
		const { router, store, view } = await render();
		await message(window, { type: 'refresh' });
		expect(refreshToken).not.toHaveBeenCalled();
		await message(window, { type: 'navigate', path: '/projects' });
		expect(store.tabs).toHaveLength(1);
		const source = (view.get('iframe').element as HTMLIFrameElement).contentWindow!;
		await message(source, { type: 'navigate', path: '/users' });
		expect(store.tabs).toHaveLength(1);
		await router.push('/projects');
		await flushPromises();
		const projectSource = (view.get('iframe[title="/projects"]').element as HTMLIFrameElement).contentWindow!;
		await message(projectSource, { type: 'dirty', dirty: true });
		vi.spyOn(window, 'confirm').mockReturnValue(false);
		await view.get('button[title="Закрыть"]').trigger('click');
		expect(store.tabs).toHaveLength(2);
		vi.mocked(window.confirm).mockReturnValue(true);
		await view.get('button[title="Закрыть"]').trigger('click');
		await flushPromises();
		expect(store.tabs.map((tab) => tab.id)).toEqual(['/builds']);
	});
});
