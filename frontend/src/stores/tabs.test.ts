// --- External ---
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createPinia, setActivePinia } from 'pinia';

// --- Stores and composables ---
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

describe('parent tabs', () => {
	it('keeps the first opener across reactivation, pinning and reordering', () => {
		const store = useTabsStore();
		store.restore(1, resolve, '/projects');
		store.open('/projects/new', '/projects');
		store.open('/settings');
		store.open('/projects/new', '/settings');
		store.pin('/projects');
		store.move('/projects/new', '/settings');
		expect(store.tabs.find((tab) => tab.id === '/projects/new')?.parentId).toBe('/projects');
		store.close('/projects/new');
		expect(store.activeId).toBe('/projects');
	});
	it('reparents descendants when a parent closes and skips detached ancestors', () => {
		const store = useTabsStore();
		store.restore(1, resolve, '/projects');
		store.open('/settings', '/projects');
		store.open('/users', '/settings');
		store.close('/settings');
		expect(store.activeId).toBe('/users');
		expect(store.tabs.find((tab) => tab.id === '/users')?.parentId).toBe('/projects');
		store.close('/users', new Set(['/projects']));
		expect(store.activeId).toBe('/builds');
	});
	it('follows the original chain when closing a group instead of choosing a reordered neighbor', () => {
		const store = useTabsStore();
		store.restore(1, resolve, '/projects');
		store.open('/users', '/builds');
		store.open('/settings', '/projects');
		store.open('/help', '/settings');
		store.move('/projects', '/users');
		store.closeMany(new Set(['/settings', '/help']));
		expect(store.activeId).toBe('/projects');
	});
	it('restores parents independently of saved order and reuses the current help identity', () => {
		const store = useTabsStore();
		store.restore(1, resolve, '/help/index');
		const helpID = store.activeId;
		store.open('/projects', helpID);
		store.open('/help/releases#one');
		store.open('/projects');
		store.move('/projects', helpID);
		store.restore(1, resolve, '/');
		expect(store.tabs.find((tab) => tab.id === '/projects')?.parentId).toBe('/help/releases');
		store.close('/projects');
		expect(store.activeId).toBe('/help/releases');
	});
	it.each(
		[
			[
				{ path: '/projects', pinned: false, parent_path: '/settings' },
				{ path: '/settings', pinned: false, parent_path: '/projects' },
			],
			[{ path: '/projects', pinned: false, parent_path: '/projects' }],
			[{ path: '/projects', pinned: false, parent_path: '/unknown' }],
			[{ path: '/projects', pinned: false, parent_path: 'https://example.org' }],
		].map((tabs) => ({ tabs }))
	)('drops invalid parent links: %j', ({ tabs }) => {
		localStorage.setItem('builder_tabs_1', JSON.stringify({ tabs, active: '/projects' }));
		const store = useTabsStore();
		store.restore(1, resolve, '/');
		expect(store.tabs.every((tab) => tab.parentId === null)).toBe(true);
	});
	it('preserves neighbor fallback for old snapshots and assigns root to direct entry', () => {
		localStorage.setItem(
			'builder_tabs_1',
			JSON.stringify({
				tabs: [
					{ path: '/projects', pinned: false },
					{ path: '/settings', pinned: false },
				],
				active: '/settings',
			})
		);
		const store = useTabsStore();
		store.restore(1, resolve, '/');
		store.close('/settings');
		expect(store.activeId).toBe('/projects');
		store.restore(2, resolve, '/users');
		expect(store.tabs.find((tab) => tab.id === '/users')?.parentId).toBe('/builds');
	});
});
