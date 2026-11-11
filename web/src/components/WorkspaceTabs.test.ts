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
	return { store: useTabsStore(pinia), auth, router, view: wrapper };
}

/** Доставляет сообщение с настоящей ссылкой на окно iframe. */
async function message(source: Window, request: unknown) {
	window.dispatchEvent(new MessageEvent('message', { origin: location.origin, source, data: { channel: 'builder-workspace', id: 'test', request } }));
	await flushPromises();
}

/** Открывает меню конкретного заголовка и возвращает доступные пользователю пункты. */
async function menu(view: VueWrapper, title: string) {
	const tab = view.findAll('[role="tab"]').find((item) => item.text() === title)!;
	await tab.trigger('contextmenu', { clientX: 100, clientY: 100 });
	await flushPromises();
	return [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
}

/** Выбирает команду настоящего меню Element Plus. */
async function command(view: VueWrapper, title: string, label: string) {
	const items = await menu(view, title);
	items.find((item) => item.textContent?.trim() === label)!.click();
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

	it('opens the context menu without switching, toggles pinning and protects the root', async () => {
		const { router, store, view } = await render();
		await router.push('/projects');
		await flushPromises();
		const frame = view.get('iframe[title="/projects"]').element;
		let items = await menu(view, '/builds');
		expect(store.activeId).toBe('/projects');
		expect(items.map((item) => item.textContent?.trim())).toEqual([
			'Закрепить',
			'В отдельном окне',
			'Закрыть',
			'Закрыть все слева',
			'Закрыть все справа',
			'Закрыть другие',
			'Закрыть все',
		]);
		expect(items.slice(0, 4).every((item) => item.getAttribute('aria-disabled') === 'true')).toBe(true);
		await command(view, '/projects', 'Закрепить');
		expect(store.tabs.find((tab) => tab.id === '/projects')?.pinned).toBe(true);
		items = await menu(view, '/projects');
		expect(items[0]?.textContent?.trim()).toBe('Открепить');
		expect(items[1]?.getAttribute('aria-disabled')).toBe('true');
		expect(items[2]?.getAttribute('aria-disabled')).toBe('true');
		await command(view, '/projects', 'Открепить');
		expect(view.get('iframe[title="/projects"]').element).toBe(frame);
		expect(view.find('button[title="Закрепить"]').exists()).toBe(false);
	});

	it.each([
		['Закрыть', ['/builds', '/projects', '/users']],
		['Закрыть все слева', ['/builds', '/settings', '/users']],
		['Закрыть все справа', ['/builds', '/projects', '/settings']],
		['Закрыть другие', ['/builds', '/settings']],
		['Закрыть все', ['/builds']],
	] as const)('applies %s to the visible reordered tabs', async (label, expected) => {
		const { router, store, view, auth } = await render();
		auth.user!.role = 'admin';
		for (const path of ['/users', '/projects', '/settings']) {
			await router.push(path);
			await flushPromises();
		}
		store.move('/users', '/settings');
		const rootFrame = view.get('iframe[title="/builds"]').element;
		const persist = vi.spyOn(Storage.prototype, 'setItem');
		await command(view, '/settings', label);
		expect(store.orderedTabs.map((tab) => tab.id)).toEqual(expected);
		expect(view.get('iframe[title="/builds"]').element).toBe(rootFrame);
		expect(persist).toHaveBeenCalledTimes(1);
		expect(store.activeId).toBe(label === 'Закрыть' ? '/projects' : label === 'Закрыть все' ? '/builds' : '/settings');
	});

	it('confirms a dirty group once, cancels atomically and keeps pinned tabs', async () => {
		const { router, store, view } = await render();
		for (const path of ['/projects', '/settings']) {
			await router.push(path);
			await flushPromises();
			await message((view.get(`iframe[title="${path}"]`).element as HTMLIFrameElement).contentWindow!, { type: 'dirty', dirty: true });
		}
		const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
		await command(view, '/settings', 'Закрыть все');
		expect(confirm).toHaveBeenCalledTimes(1);
		expect(store.tabs).toHaveLength(3);
		confirm.mockReturnValue(true);
		await command(view, '/settings', 'Закрыть все');
		expect(confirm).toHaveBeenCalledTimes(2);
		expect(store.tabs.map((tab) => tab.id)).toEqual(['/builds']);
		await router.push('/projects');
		await flushPromises();
		store.pin('/projects');
		await router.push('/settings');
		await flushPromises();
		await command(view, '/settings', 'Закрыть все');
		expect(store.orderedTabs.map((tab) => tab.id)).toEqual(['/builds', '/projects']);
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
