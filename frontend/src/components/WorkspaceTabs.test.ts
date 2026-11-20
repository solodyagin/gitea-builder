// --- External ---
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { createMemoryHistory, createRouter } from 'vue-router';

// --- Common ---
import { initializeWorkspaceBridge } from '@/workspace/bridge';
import { refreshToken } from '@/api';

// --- Types ---
import type { VueWrapper } from '@vue/test-utils';

// --- Stores and composables ---
import { useAuthStore } from '@/stores/auth';
import { useTabsStore } from '@/stores/tabs';

// --- Components ---
import WorkspaceTabs from '@/components/WorkspaceTabs.vue';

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
		routes: ['/builds', '/projects', '/settings', '/users', '/builds/7', '/projects/:id/edit'].map((path) => ({
			path,
			component: { template: '<div />' },
			meta: { title: path, admin: path === '/users' },
		})),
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
	it('uses confirmed project names without losing them on activation or ready', async () => {
		const { router, store, view } = await render();
		await router.push('/projects/3/edit');
		await flushPromises();
		const settings = (view.get('iframe[title="/projects/:id/edit #3"]').element as HTMLIFrameElement).contentWindow!;
		await message(settings, { type: 'project-title', path: '/projects/4/edit', projectId: 4, name: 'wrong' });
		expect(store.tabs.at(-1)?.title).toBe('/projects/:id/edit #3');
		await message(settings, { type: 'project-title', path: '/projects/3/edit', projectId: 3, name: 'myapp' });
		expect(store.tabs.at(-1)?.title).toBe('Настройки проекта myapp');
		await router.push('/builds/7');
		await flushPromises();
		const build = (view.get('iframe[title="/builds/7"]').element as HTMLIFrameElement).contentWindow!;
		await message(build, { type: 'project-title', path: '/builds/7', projectId: 3, name: 'myapp' });
		expect(store.tabs.at(-1)?.title).toBe('Сборка myapp #7');
		await message(build, { type: 'ready', path: '/builds/7' });
		expect(store.tabs.at(-1)?.title).toBe('Сборка myapp #7');
		await router.push('/projects/3/edit');
		await flushPromises();
		expect(store.tabs.find((tab) => tab.id === '/projects/3/edit')?.title).toBe('Настройки проекта myapp');
		await message(settings, { type: 'project-title', path: '/projects/3/edit', projectId: 3, name: 'renamed' });
		expect(store.tabs.find((tab) => tab.id === '/builds/7')?.title).toBe('Сборка renamed #7');
	});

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
		expect(document.activeElement).toBe(view.get('[id="tab-/projects"]').element);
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
		await view.get('button[aria-label^="Закрыть:"]').trigger('click');
		expect(store.tabs).toHaveLength(2);
		vi.mocked(window.confirm).mockReturnValue(true);
		await view.get('button[aria-label^="Закрыть:"]').trigger('click');
		await flushPromises();
		expect(store.tabs.map((tab) => tab.id)).toEqual(['/builds']);
	});
});

describe('window and build status lifecycle', () => {
	it('updates an inactive build tab and rejects another page or build', async () => {
		const { router, view } = await render();
		await router.push('/builds/7');
		await flushPromises();
		const source = (view.get('iframe[title="/builds/7"]').element as HTMLIFrameElement).contentWindow!;
		await router.push('/projects');
		await flushPromises();
		const tab = () => view.findAll('[role="tab"]').find((tab) => tab.text().startsWith('/builds/7'))!;
		for (const status of ['pending', 'running', 'cancel_requested', 'success', 'failed', 'cancelled']) {
			await message(source, { type: 'build-status', buildId: 7, status });
			expect(tab().find('app-icon-stub').classes()).toContain(status);
		}
		await message(source, { type: 'build-status', buildId: 8, status: 'running' });
		await message(window, { type: 'build-status', buildId: 7, status: 'running' });
		const project = (view.get('iframe[title="/projects"]').element as HTMLIFrameElement).contentWindow!;
		await message(project, { type: 'build-status', buildId: 7, status: 'running' });
		expect(tab().find('app-icon-stub').classes()).toContain('cancelled');
		await tab().trigger('keydown', { key: 'Delete' });
		await router.push('/builds/7');
		await flushPromises();
		expect(tab().attributes('aria-label')).toBe('/builds/7');
		expect(tab().attributes('title')).toBeUndefined();
	});

	it.each([false, true])('closes a popup without restoration or explicitly returns it: %s', async (returning) => {
		const { router, view, store } = await render();
		// Use a genuine iframe Window as the registered popup source in jsdom.
		const helper = document.createElement('iframe');
		document.body.append(helper);
		const source = helper.contentWindow!;
		Object.defineProperty(source, 'closed', { configurable: true, value: false, writable: true });
		vi.spyOn(window, 'open').mockReturnValue(source);
		await router.push('/projects');
		await flushPromises();
		await command(view, '/projects', 'В отдельном окне');
		await message(source, { type: 'ready', path: '/projects' });
		expect(view.find('iframe[title="/projects"]').exists()).toBe(false);
		if (returning) await message(source, { type: 'return' });
		else Object.defineProperty(source, 'closed', { value: true });
		await vi.waitFor(() => expect(store.tabs.some((tab) => tab.id === '/projects')).toBe(returning));
		expect(view.find('iframe[title="/projects"]').exists()).toBe(returning);
		expect(store.activeId).toBe(returning ? '/projects' : '/builds');
		expect(localStorage.getItem('builder_tabs_1')!.includes('/projects')).toBe(returning);
		helper.remove();
	});
});

describe('unfinished window transfer', () => {
	it('keeps the original iframe if the popup closes before ready', async () => {
		const { router, view, store } = await render();
		await router.push('/projects');
		await flushPromises();
		const original = view.get('iframe[title="/projects"]').element;
		const helper = document.createElement('iframe');
		document.body.append(helper);
		const source = helper.contentWindow!;
		Object.defineProperty(source, 'closed', { configurable: true, value: false });
		vi.spyOn(window, 'open').mockReturnValue(source);
		await command(view, '/projects', 'В отдельном окне');
		Object.defineProperty(source, 'closed', { value: true });
		const items = await menu(view, '/projects');
		const detachItem = items.find((item) => item.textContent?.trim() === 'В отдельном окне')!;
		await vi.waitFor(() => expect(detachItem.getAttribute('aria-disabled')).not.toBe('true'));
		expect(view.get('iframe[title="/projects"]').element).toBe(original);
		expect(store.activeId).toBe('/projects');
		helper.remove();
	});
});

describe('middle mouse closure', () => {
	it('closes an inactive tab without activating it and protects root and pinned tabs', async () => {
		const { router, store, view } = await render();
		await router.push('/projects');
		await flushPromises();
		await router.push('/settings');
		await flushPromises();
		const tab = (title: string) => view.findAll('[role="tab"]').find((item) => item.text() === title)!;
		await tab('/projects').trigger('auxclick', { button: 1 });
		await flushPromises();
		expect(store.tabs.some((item) => item.id === '/projects')).toBe(false);
		expect(store.activeId).toBe('/settings');
		store.pin('/settings');
		await tab('/settings').trigger('auxclick', { button: 1 });
		await tab('/builds').trigger('auxclick', { button: 1 });
		expect(store.tabs.map((item) => item.id)).toEqual(['/builds', '/settings']);
	});
	it('keeps a dirty tab on cancellation and closes it after confirmation', async () => {
		const { router, store, view } = await render();
		await router.push('/projects');
		await flushPromises();
		await message((view.get('iframe[title="/projects"]').element as HTMLIFrameElement).contentWindow!, { type: 'dirty', dirty: true });
		const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
		const tab = view.findAll('[role="tab"]').find((item) => item.text() === '/projects')!;
		await tab.trigger('auxclick', { button: 1 });
		await flushPromises();
		expect(store.activeId).toBe('/projects');
		confirm.mockReturnValue(true);
		await tab.trigger('auxclick', { button: 1 });
		await flushPromises();
		expect(store.tabs.map((item) => item.id)).toEqual(['/builds']);
		expect(confirm).toHaveBeenCalledTimes(2);
	});
});

describe('frame visibility and opener identity', () => {
	it('uses the source frame as parent even when another tab is active', async () => {
		const { router, store, view } = await render();
		await router.push('/projects');
		await flushPromises();
		const source = (view.get('iframe[title="/projects"]').element as HTMLIFrameElement).contentWindow!;
		await router.push('/settings');
		await flushPromises();
		await message(source, { type: 'navigate', path: '/builds/7' });
		expect(store.tabs.find((tab) => tab.id === '/builds/7')?.parentId).toBe('/projects');
		await view.get('[aria-label="Закрыть: /builds/7"]').trigger('click');
		await flushPromises();
		expect(store.activeId).toBe('/projects');
	});
	it('keeps inactive panels mounted while removing them from focus and accessibility', async () => {
		const { router, view } = await render();
		const root = view.get('iframe[title="/builds"]').element;
		await router.push('/projects');
		await flushPromises();
		const panel = view.findAll('[role="tabpanel"]').find((item) => item.attributes('id') === 'panel-/builds')!;
		expect(panel.attributes('inert')).toBeDefined();
		expect(panel.attributes('aria-hidden')).toBe('true');
		expect((panel.element as HTMLElement).style.display).not.toBe('none');
		expect(view.get('iframe[title="/builds"]').element).toBe(root);
	});
});

describe('detached opener', () => {
	it('uses a registered popup as parent without changing it to the active tab', async () => {
		const { router, store, view } = await render();
		const helper = document.createElement('iframe');
		document.body.append(helper);
		const popup = helper.contentWindow!;
		Object.defineProperty(popup, 'closed', { configurable: true, value: false });
		vi.spyOn(window, 'open').mockReturnValue(popup);
		await router.push('/projects');
		await flushPromises();
		await command(view, '/projects', 'В отдельном окне');
		await message(popup, { type: 'ready', path: '/projects' });
		await router.push('/settings');
		await flushPromises();
		await message(popup, { type: 'navigate', path: '/builds/7' });
		expect(store.tabs.find((tab) => tab.id === '/builds/7')?.parentId).toBe('/projects');
		await view.get('[aria-label="Закрыть: /builds/7"]').trigger('click');
		await flushPromises();
		expect(store.activeId).toBe('/builds');
		helper.remove();
	});
});
