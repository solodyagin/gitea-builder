import { computed, ref } from 'vue';
import { defineStore } from 'pinia';

export interface WorkspacePage {
	path: string;
	title: string;
}
export interface WorkspaceTab extends WorkspacePage {
	id: string;
	pinned: boolean;
	root: boolean;
}

/** Хранит только конфигурацию вкладок; окна, формы и секреты не сериализуются. */
export const useTabsStore = defineStore('tabs', () => {
	const tabs = ref<WorkspaceTab[]>([]);
	const activeId = ref('');
	const orderedTabs = computed(() => [...tabs.value].sort((a, b) => Number(b.root) - Number(a.root) || Number(b.pinned) - Number(a.pinned)));
	let storageKey = '';
	let resolvePage: (path: string) => WorkspacePage | null = () => null;

	/** Сохраняет конфигурацию, сохраняя работоспособность при запрете localStorage. */
	function persist() {
		if (!storageKey) return;
		try {
			localStorage.setItem(
				storageKey,
				JSON.stringify({ tabs: orderedTabs.value.map(({ path, pinned }) => ({ path, pinned })), active: tabs.value.find((tab) => tab.id === activeId.value)?.path ?? '/builds' })
			);
		} catch {
			// Приватный режим или исчерпанная квота не мешают работе в памяти.
		}
	}

	/** Открывает страницу без дубликатов; hash не участвует в идентичности вкладки. */
	function open(path: string) {
		const page = resolvePage(path);
		if (!page) return null;
		const id = page.path.split('#')[0] ?? page.path;
		let tab = tabs.value.find((item) => item.id === id || (id.startsWith('/help') && item.id.startsWith('/help')));
		if (!tab) {
			tab = { ...page, id, root: id === '/builds', pinned: false };
			tabs.value.push(tab);
		} else {
			tab.path = page.path;
			tab.title = page.title;
		}
		activeId.value = tab.id;
		persist();
		return tab;
	}

	/** Загружает проверенный снимок до первой записи конфигурации. */
	function restore(userID: number, resolver: typeof resolvePage, initialPath: string) {
		let saved: unknown;
		try {
			saved = JSON.parse(localStorage.getItem(`builder_tabs_${userID}`) || 'null');
		} catch {
			saved = null;
		}
		resolvePage = resolver;
		storageKey = `builder_tabs_${userID}`;
		tabs.value = [];
		activeId.value = '';
		open('/builds');
		if (saved && typeof saved === 'object' && 'tabs' in saved && Array.isArray(saved.tabs)) {
			for (const item of saved.tabs.slice(0, 100)) {
				if (!item || typeof item !== 'object' || typeof item.path !== 'string' || typeof item.pinned !== 'boolean') continue;
				const tab = open(item.path);
				if (tab && !tab.root) tab.pinned = item.pinned;
			}
		}
		const previous = saved && typeof saved === 'object' && 'active' in saved && typeof saved.active === 'string' ? saved.active : '/builds';
		if (!open(initialPath === '/' ? previous : initialPath)) open('/builds');
		persist();
	}

	/** Закрывает группу обычных вкладок, один раз выбирая соседа и сохраняя конфигурацию. */
	function closeMany(ids: ReadonlySet<string>, unavailable: ReadonlySet<string> = new Set()) {
		const ordered = orderedTabs.value;
		const closing = new Set(ordered.filter((tab) => ids.has(tab.id) && !tab.root && !tab.pinned).map((tab) => tab.id));
		if (!closing.size) return;
		const index = ordered.findIndex((tab) => tab.id === activeId.value);
		tabs.value = tabs.value.filter((tab) => !closing.has(tab.id));
		if (closing.has(activeId.value)) {
			activeId.value = [...ordered.slice(0, index).reverse(), ...ordered.slice(index + 1)].find((tab) => !closing.has(tab.id) && !unavailable.has(tab.id))?.id ?? '/builds';
		}
		persist();
	}

	/** Закрывает обычную вкладку и выбирает ближайшего доступного соседа. */
	function close(id: string, unavailable: ReadonlySet<string> = new Set()) {
		closeMany(new Set([id]), unavailable);
	}

	/** Закрепляет вкладку или возвращает её в обычную группу. */
	function pin(id: string) {
		const tab = tabs.value.find((item) => item.id === id);
		if (!tab || tab.root) return;
		tab.pinned = !tab.pinned;
		persist();
	}

	/** Меняет порядок только внутри одной перемещаемой группы. */
	function move(id: string, targetID: string) {
		const ordered = orderedTabs.value;
		const from = ordered.findIndex((tab) => tab.id === id);
		const to = ordered.findIndex((tab) => tab.id === targetID);
		const tab = ordered[from];
		const target = ordered[to];
		if (!tab || !target || tab.root || target.root || tab.pinned !== target.pinned) return;
		ordered.splice(from, 1);
		ordered.splice(to, 0, tab);
		tabs.value = ordered;
		persist();
	}

	/** Очищает состояние предыдущей сессии без удаления сохранённой конфигурации. */
	function reset() {
		tabs.value = [];
		activeId.value = '';
		storageKey = '';
	}

	return { tabs, activeId, orderedTabs, restore, open, close, closeMany, pin, move, persist, reset };
});
