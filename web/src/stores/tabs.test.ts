import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createPinia, setActivePinia } from 'pinia';
import { useTabsStore } from '@/stores/tabs';

/** Разрешает ограниченный набор маршрутов для проверки восстановления и отказов. */
function resolve(path: string) {
	return /^\/(builds|projects|settings|users|help)(\/|\?|#|$)/.test(path) ? { path, title: path } : null;
}

beforeEach(() => {
	setActivePinia(createPinia());
	localStorage.clear();
	vi.restoreAllMocks();
});

describe('workspace tabs', () => {
	it('keeps the root, deduplicates pages by path/query and reuses help across articles', () => {
		const store = useTabsStore();
		store.restore(1, resolve, '/projects');
		store.open('/projects');
		store.open('/projects#one');
		expect(store.tabs.map((tab) => tab.id)).toEqual(['/builds', '/projects']);
		store.open('/projects?owner=1');
		store.open('/help/releases');
		store.open('/help/usage#install');
		expect(store.tabs).toHaveLength(4);
		expect(store.tabs.at(-1)?.path).toBe('/help/usage#install');
		store.close('/builds');
		store.pin('/builds');
		expect(store.orderedTabs[0]).toMatchObject({ id: '/builds', root: true, pinned: false });
	});

	it('pins and moves only within a group; closing selects the nearest available tab', () => {
		const store = useTabsStore();
		store.restore(1, resolve, '/projects');
		store.open('/settings');
		store.open('/users');
		store.pin('/settings');
		store.move('/users', '/settings');
		expect(store.orderedTabs.map((tab) => tab.id)).toEqual(['/builds', '/settings', '/projects', '/users']);
		store.close('/settings');
		expect(store.tabs).toHaveLength(4);
		store.close('/users', new Set(['/projects']));
		expect(store.activeId).toBe('/settings');
		store.pin('/settings');
		store.move('/settings', '/projects');
		expect(store.orderedTabs.map((tab) => tab.id)).toEqual(['/builds', '/settings', '/projects']);
	});

	it('closes a group once, preserves protected tabs and chooses a surviving available neighbor', () => {
		const store = useTabsStore();
		store.restore(1, resolve, '/projects');
		store.open('/settings');
		store.pin('/settings');
		store.open('/users');
		store.open('/help');
		store.open('/users');
		const persist = vi.spyOn(Storage.prototype, 'setItem');
		store.closeMany(new Set(['/builds', '/settings', '/projects', '/users']), new Set(['/settings']));
		expect(store.orderedTabs.map((tab) => tab.id)).toEqual(['/builds', '/settings', '/help']);
		expect(store.activeId).toBe('/builds');
		expect(persist).toHaveBeenCalledTimes(1);
		store.closeMany(new Set(['/help']));
		expect(store.activeId).toBe('/builds');
	});

	it('restores order and pins, gives direct URLs priority and isolates users', () => {
		const store = useTabsStore();
		store.restore(1, resolve, '/projects');
		store.open('/settings');
		store.pin('/settings');
		store.restore(1, resolve, '/projects');
		expect(store.activeId).toBe('/projects');
		expect(store.orderedTabs.map((tab) => tab.id)).toEqual(['/builds', '/settings', '/projects']);
		store.restore(2, resolve, '/builds');
		expect(store.tabs.map((tab) => tab.id)).toEqual(['/builds']);
		store.restore(1, (path) => (path === '/settings' ? null : resolve(path)), '/');
		expect(store.tabs.map((tab) => tab.id)).toEqual(['/builds', '/projects']);
	});

	it.each(['{', 'null', '{"tabs":[null,{}, {"path":"https://evil.test","pinned":true}]}'])('ignores malformed storage: %s', (saved) => {
		localStorage.setItem('builder_tabs_1', saved);
		const store = useTabsStore();
		store.restore(1, resolve, '/builds');
		expect(store.tabs.map((tab) => tab.id)).toEqual(['/builds']);
	});

	it('restores the current help article when entering at the application root', () => {
		const store = useTabsStore();
		store.restore(1, resolve, '/help');
		store.open('/help/releases#rollback');
		store.restore(1, resolve, '/');
		expect(store.tabs.find((tab) => tab.id === store.activeId)?.path).toBe('/help/releases#rollback');
	});

	it('works in memory when storage is unavailable and never persists form fields', () => {
		vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
			throw new Error('quota');
		});
		const store = useTabsStore();
		store.restore(1, resolve, '/projects');
		store.open('/settings');
		expect(store.tabs).toHaveLength(3);
		store.reset();
		expect(store.tabs).toEqual([]);
	});
});
