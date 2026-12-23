<script setup lang="ts">
	// --- External ---
	import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue';
	import { useRoute, useRouter } from 'vue-router';
	import { ElMessage, ElScrollbar } from 'element-plus';

	// --- Common ---
	import { isAuthenticationFailure, refreshToken } from '@/api';
	import { handleWorkspaceRequests, initialWorkspacePath, sendCommand, WorkspaceRequestError } from '@/workspace/bridge';

	// --- Types ---
	import type { ComponentPublicInstance } from 'vue';
	import type { DropdownInstance } from 'element-plus';
	import type { WorkspaceTab } from '@/stores/tabs';
	import type { WorkspaceRequest, BuildTabStatus } from '@/workspace/bridge';

	// --- Stores and composables ---
	import { useAuthStore } from '@/stores/auth';
	import { useTabsStore } from '@/stores/tabs';
	import { unsavedWarning } from '@/composables/unsavedChanges';
	import { useTheme } from '@/composables/theme';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	const router = useRouter();
	const route = useRoute();
	const auth = useAuthStore();
	const store = useTabsStore();
	const dark = useTheme();
	const frames = new Map<string, HTMLIFrameElement>();
	const popups = new Map<string, Window>();
	const dirty = reactive(new Set<string>());
	const buildStatuses = reactive(new Map<string, BuildTabStatus>());
	defineExpose({
		hasUnsavedChanges: () => dirty.size > 0,
		hasEmbeddedUnsavedChanges: () => [...dirty].some((id) => !detached.has(id)),
		unsavedRevision: () => JSON.stringify([[...frames.keys()], [...dirtyVersions].filter(([id]) => !detached.has(id))]),
		prepareUpdate,
	});
	const dirtyVersions = new Map<string, number>();
	const launches = reactive(new Map<string, { version: number; started: number }>());
	const rendered = reactive(new Set<string>());
	const detached = reactive(new Set<string>());
	const framePaths = reactive(new Map<string, string>());
	const revisions = reactive(new Map<string, number>());
	const dragging = ref('');
	const tabButtons = new Map<string, HTMLButtonElement>();
	const restoringTabFocusId = ref('');
	const pageProjects = reactive(new Map<string, { id: number; name: string }>());
	const tabStrip = ref<HTMLElement>();
	const compactFixed = ref(false);
	const fixedLimit = ref(100);
	const labelWidths = new Map<string, number>();
	const truncatedTabs = ref(new Set<string>());
	let stripObserver: ResizeObserver | undefined;
	const visibleTabs = computed(() => store.orderedTabs.filter((tab) => !detached.has(tab.id)));
	const fixedTabs = computed(() => visibleTabs.value.filter((tab) => tab.root || tab.pinned));
	const ordinaryTabs = computed(() => visibleTabs.value.filter((tab) => !tab.root && !tab.pinned));
	const shownFixedTabs = computed(() => {
		if (!compactFixed.value) return fixedTabs.value;
		const shown = fixedTabs.value.slice(0, fixedLimit.value);
		const active = fixedTabs.value.find((tab) => tab.id === store.activeId);
		if (active && !shown.includes(active) && shown.length > 1) shown[shown.length - 1] = active;
		return shown;
	});
	const overflowTabs = computed(() => fixedTabs.value.filter((tab) => !shownFixedTabs.value.includes(tab)));
	const tabGroups = computed(() => [shownFixedTabs.value, ordinaryTabs.value]);

	/** Оставляет место обычным вкладкам; избыток закреплённых доступен через меню. */
	function measureTabs() {
		const strip = tabStrip.value;
		if (!strip) return;
		const width = strip.clientWidth;
		if (!width) return;
		const budget = Math.max(44, width - (ordinaryTabs.value.length ? Math.max(80, width / 2) : 16));
		let naturalWidth = 0;
		for (const tab of fixedTabs.value) {
			const label = tabButtons.get(tab.id)?.querySelector<HTMLElement>('.workspace-label');
			if (label) labelWidths.set(tab.id, label.scrollWidth);
			naturalWidth += (labelWidths.get(tab.id) ?? 200) + (tab.pinned ? 72 : 52);
		}
		compactFixed.value = naturalWidth > budget;
		fixedLimit.value = Math.max(2, Math.floor((budget - 40) / 44));
		void nextTick(() => {
			const truncated = new Set<string>();
			for (const [id, button] of tabButtons) {
				const label = button.querySelector('.workspace-label');
				if (label && label.getBoundingClientRect().right > button.getBoundingClientRect().right) truncated.add(id);
			}
			truncatedTabs.value = truncated;
		});
	}
	watch(
		() => visibleTabs.value.map((tab) => `${tab.id}:${tab.pinned}:${tab.title}`).join('|'),
		async () => {
			await nextTick();
			measureTabs();
		}
	);
	// Порядок iframe не зависит от порядка заголовков: перестановка DOM перезагружает iframe.
	const contentTabs = computed(() => [...store.tabs].sort((a, b) => a.id.localeCompare(b.id)));
	const statusNames: Record<BuildTabStatus, string> = {
		pending: 'В очереди',
		running: 'Выполняется',
		cancel_requested: 'Ожидает отмены',
		success: 'Успешно',
		failed: 'Ошибка',
		cancelled: 'Отменена',
	};
	const statusIcons = { pending: 'clock', running: 'spinner', cancel_requested: 'stopping', success: 'check', failed: 'error', cancelled: 'cancelled' } as const;
	/** Выбирает иконку страницы или последнее подтверждённое состояние сборки. */
	function tabIcon(tab: WorkspaceTab): InstanceType<typeof AppIcon>['$props']['name'] {
		const path = router.resolve(tab.path).path;
		if (/^\/builds\/[^/]+$/.test(path)) return statusIcons[buildStatuses.get(tab.id)!] ?? 'build';
		if (path === '/builds') return 'legend';
		if (path.endsWith('/notifications')) return 'bell';
		if (path.endsWith('/edit')) return 'edit';
		if (path === '/projects/new') return 'plus';
		if (path.startsWith('/projects')) return 'dataset';
		if (path === '/users') return 'users';
		if (path === '/auth-events') return 'auth';
		if (path === '/audit-events') return 'audit';
		if (path === '/settings') return 'settings';
		return 'help';
	}
	/** Дополняет подсказку вкладки текущим состоянием сборки. */
	function tabDescription(tab: WorkspaceTab) {
		const status = buildStatuses.get(tab.id);
		return status ? `${tab.title} — ${statusNames[status]}` : tab.title;
	}
	type CloseCommand = 'close' | 'left' | 'right' | 'others' | 'all';
	type MenuCommand = 'pin' | 'detach' | CloseCommand;
	const contextMenu = ref<DropdownInstance>();
	const menuAnchor = ref<HTMLElement>();
	const menuTabId = ref('');
	const menuPosition = reactive({ left: '0px', top: '0px' });
	const menuTab = computed(() => visibleTabs.value.find((tab) => tab.id === menuTabId.value));
	const menuItems = computed(
		() =>
			[
				{ command: 'pin', label: menuTab.value?.pinned ? 'Открепить' : 'Закрепить', icon: 'pin', disabled: !menuTab.value || menuTab.value.root },
				{ command: 'detach', label: 'В отдельном окне', icon: 'external', disabled: !menuTab.value || menuTab.value.root || menuTab.value.pinned || launches.has(menuTabId.value) },
				...(
					[
						['close', 'Закрыть', 'close'],
						['left', 'Закрыть все слева', 'left'],
						['right', 'Закрыть все справа', 'right'],
						['others', 'Закрыть другие', 'dataset'],
						['all', 'Закрыть все', 'broom'],
					] as const
				).map(([command, label, icon]) => ({ command, label, icon, disabled: !closeCandidates(command).length })),
			] as const
	);

	/** Выбирает обычные видимые вкладки относительно текущего заголовка меню. */
	function closeCandidates(command: CloseCommand) {
		const index = visibleTabs.value.findIndex((tab) => tab.id === menuTabId.value);
		if (index < 0) return [];
		return visibleTabs.value.filter((tab, position) => {
			if (tab.root || tab.pinned) return false;
			switch (command) {
				case 'close':
					return position === index;
				case 'left':
					return position < index;
				case 'right':
					return position > index;
				case 'others':
					return position !== index;
				case 'all':
					return true;
			}
		});
	}

	/** Показывает общее меню у указателя или заголовка без активации вкладки. */
	async function showMenu(event: MouseEvent | KeyboardEvent, tab: WorkspaceTab) {
		event.preventDefault();
		contextMenu.value?.handleClose();
		await nextTick();
		menuTabId.value = tab.id;
		const rect = tabButtons.get(tab.id)?.getBoundingClientRect();
		const mouse = event instanceof MouseEvent;
		menuPosition.left = `${mouse ? event.clientX : (rect?.left ?? 0)}px`;
		menuPosition.top = `${mouse ? event.clientY : (rect?.bottom ?? 0)}px`;
		await nextTick();
		contextMenu.value?.handleOpen();
	}

	/** Возвращает фокус к заголовку после закрытия меню. */
	async function menuVisibility(visible: boolean) {
		if (visible) return;
		await nextTick();
		tabButtons.get(menuTabId.value)?.focus({ preventScroll: true });
	}

	const updateReplies = new Map<string, { source: Window; finish: (ready: boolean) => void }>();
	/** Подготавливает iframe через существующий мост, включая скрытые вкладки. */
	async function prepareUpdate(allowed: boolean) {
		if (!allowed) {
			for (const pending of updateReplies.values()) pending.finish(false);
			updateReplies.clear();
			for (const frame of frames.values()) if (frame.contentWindow) sendCommand(frame.contentWindow, { type: 'update-reload', allowed: false, token: '' });
			return true;
		}
		const answers = await Promise.all(
			[...frames.values()].map(
				(frame) =>
					new Promise<boolean>((resolve) => {
						const source = frame.contentWindow;
						if (!source) {
							resolve(false);
							return;
						}
						const token = crypto.randomUUID();
						const timer = setTimeout(() => finish(false), 5000);
						function finish(ready: boolean) {
							clearTimeout(timer);
							updateReplies.delete(token);
							resolve(ready);
						}
						updateReplies.set(token, { source, finish });
						sendCommand(source, { type: 'update-reload', allowed: true, token });
					})
			)
		);
		return answers.every(Boolean);
	}

	/** Скрывает меню при переходе фокуса в содержимое iframe. */
	function hideMenu() {
		contextMenu.value?.handleClose();
	}

	/** Переводит фокус по доступным пунктам вертикального контекстного меню. */
	function menuKeydown(event: KeyboardEvent) {
		if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
		event.preventDefault();
		event.stopPropagation();
		const menu = event.currentTarget as HTMLElement;
		const items = [...menu.querySelectorAll<HTMLElement>('[role="menuitem"]:not([aria-disabled="true"])')];
		const index = items.findIndex((item) => item === document.activeElement);
		const target =
			event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1 : event.key === 'ArrowUp' ? (index <= 0 ? items.length - 1 : index - 1) : (index + 1) % items.length;
		items[target]?.focus();
	}

	/** Выполняет доступную команду меню; перенос окна остаётся синхронным с кликом. */
	function menuCommand(command: MenuCommand) {
		const tab = menuTab.value;
		if (!tab || menuItems.value.find((item) => item.command === command)?.disabled) return;
		if (command === 'pin') {
			store.pin(tab.id);
			void nextTick(() => tabButtons.get(tab.id)?.focus({ preventScroll: true }));
		} else if (command === 'detach') detach(tab);
		else void closeTabs(closeCandidates(command));
	}

	let poll: ReturnType<typeof setInterval> | undefined;
	let disposed = false;
	let firstRestore = true;

	/** Разрешает только известные внутренние маршруты и доступные текущей роли страницы. */
	function resolvePage(path: string) {
		if (!path.startsWith('/') || path.startsWith('//') || path.startsWith('/x/') || path.length > 8192) return null;
		const resolved = router.resolve(path);
		if (!resolved.meta.title || (resolved.meta.admin && !auth.isAdmin)) return null;
		const suffix = resolved.params.id ? ` #${String(resolved.params.id)}` : '';
		const project = pageProjects.get(resolved.path);
		const title =
			project && resolved.path === `/projects/${project.id}/edit`
				? `Настройки проекта ${project.name}`
				: project && /^\/builds\/[^/]+$/.test(resolved.path)
					? `Сборка ${project.name} #${resolved.path.split('/')[2]}`
					: `${String(resolved.meta.title)}${suffix}`;
		return { path: resolved.fullPath, title };
	}

	/** Находит только зарегистрированное окно, исключая сообщения посторонних вкладок. */
	function sourceTab(source: Window) {
		return store.tabs.find((tab) => frames.get(tab.id)?.contentWindow === source || popups.get(tab.id) === source);
	}

	/** Обновляет URL родителя при выборе вкладки без повторного создания iframe. */
	async function syncURL(replace = false) {
		const tab = store.tabs.find((item) => item.id === store.activeId);
		if (!tab || detached.has(tab.id)) return;
		if (route.fullPath !== tab.path) await (replace ? router.replace(tab.path) : router.push(tab.path));
		await nextTick();
		const button = tabButtons.get(tab.id);
		const strip = button?.closest<HTMLElement>('.workspace-tabs-ordinary .el-scrollbar__wrap');
		if (!button || !strip) return;
		const tabRect = button.getBoundingClientRect();
		const stripRect = strip.getBoundingClientRect();
		if (tabRect.left < stripRect.left) strip.scrollLeft += tabRect.left - stripRect.left;
		else if (tabRect.right > stripRect.right) strip.scrollLeft += tabRect.right - stripRect.right;
	}

	/** Активирует существующую вкладку или фокусирует её отдельное окно. */
	async function open(path: string, replace = false, parentId: string | null = store.activeId || '/builds') {
		const page = resolvePage(path);
		if (!page) return;
		let existing = store.tabs.find((tab) => tab.id === page.path.split('#')[0] || (page.path.startsWith('/help') && tab.id.startsWith('/help')));
		const popup = existing && popups.get(existing.id);
		if (popup && !popup.closed) {
			popup.focus();
			await syncURL(true);
			return;
		}
		if (existing && popup?.closed && detached.has(existing.id)) {
			forgetWindow(existing.id);
			existing = undefined;
		}
		const oldPath = existing?.path;
		const previousActiveID = store.activeId;
		const alreadyRendered = existing && rendered.has(existing.id);
		const tab = store.open(page.path, parentId);
		if (!tab) return;
		if (!framePaths.has(tab.id)) framePaths.set(tab.id, tab.path);
		if (oldPath && oldPath !== tab.path && frames.get(tab.id)?.contentWindow) sendCommand(frames.get(tab.id)!.contentWindow!, { type: 'navigate', path: tab.path });
		rendered.add(tab.id);
		await syncURL(replace);
		const target = frames.get(tab.id)?.contentWindow;
		if (target && alreadyRendered && previousActiveID !== tab.id) sendCommand(target, { type: 'activate' });
	}

	/** Подтверждает уничтожение страницы с несохранёнными изменениями. */
	function canDiscard(id: string) {
		return !dirty.has(id) || window.confirm(unsavedWarning);
	}

	/** Разрешает уничтожение подтверждённой формы без повторного beforeunload в дочернем окне. */
	function discard(id: string) {
		const target = frames.get(id)?.contentWindow ?? popups.get(id);
		if (target) sendCommand(target, { type: 'discard' });
		dirty.delete(id);
	}

	/** Удаляет служебные данные закрытой страницы из памяти оболочки. */
	function forget(id: string) {
		rendered.delete(id);
		framePaths.delete(id);
		revisions.delete(id);
		dirty.delete(id);
		dirtyVersions.delete(id);
		launches.delete(id);
		buildStatuses.delete(id);
	}

	/** Удаляет закрытое отдельное окно из текущей и сохранённой конфигурации. */
	function forgetWindow(id: string) {
		popups.delete(id);
		detached.delete(id);
		forget(id);
		store.close(id, detached);
	}

	/** Подтверждает закрытие всей группы до удаления страниц и синхронизирует оболочку один раз. */
	async function closeTabs(tabs: WorkspaceTab[]) {
		const candidates = tabs.filter((tab) => !tab.root && !tab.pinned && !detached.has(tab.id));
		if (!candidates.length || (candidates.some((tab) => dirty.has(tab.id)) && !window.confirm(unsavedWarning))) return;
		const previousActiveID = store.activeId;
		for (const tab of candidates) {
			discard(tab.id);
			popups.get(tab.id)?.close();
			popups.delete(tab.id);
			forget(tab.id);
		}
		store.closeMany(new Set(candidates.map((tab) => tab.id)), detached);
		rendered.add(store.activeId);
		const active = store.tabs.find((tab) => tab.id === store.activeId);
		if (active && !framePaths.has(active.id)) framePaths.set(active.id, active.path);
		await syncURL();
		if (previousActiveID !== store.activeId) {
			const target = frames.get(store.activeId)?.contentWindow;
			if (target) sendCommand(target, { type: 'activate' });
		}
		// Автоматический возврат фокуса не должен открывать подсказку вкладки.
		restoringTabFocusId.value = store.activeId;
		await nextTick();
		tabButtons.get(store.activeId)?.focus({ preventScroll: true });
		restoringTabFocusId.value = '';
	}

	/** Закрывает обычную вкладку с общей защитой несохранённых изменений. */
	async function close(tab: WorkspaceTab) {
		await closeTabs([tab]);
	}

	/** Перезагружает содержимое только по явному обновлению или возврату из отдельного окна. */
	function reload(id: string) {
		revisions.set(id, (revisions.get(id) ?? 0) + 1);
		const tab = store.tabs.find((item) => item.id === id);
		if (tab) framePaths.set(id, tab.path);
		dirty.delete(id);
	}

	/** Создаёт окно непосредственно в обработчике клика; исходная страница живёт до ready. */
	function detach(tab: WorkspaceTab) {
		if (tab.root || tab.pinned || popups.has(tab.id) || !canDiscard(tab.id)) return;
		const popup = window.open(`/x${tab.path}`, '_blank', 'popup,width=1100,height=800');
		if (!popup) {
			ElMessage.warning('Браузер заблокировал окно. Разрешите всплывающие окна для этого сайта.');
			return;
		}
		popups.set(tab.id, popup);
		launches.set(tab.id, { version: dirtyVersions.get(tab.id) ?? 0, started: Date.now() });
		// Если загрузка не завершилась, исходный iframe остаётся доступен.
	}

	/** Восстанавливает вкладку по явному возврату из окна. */
	async function restore(id: string) {
		popups.delete(id);
		detached.delete(id);
		reload(id);
		const tab = store.tabs.find((item) => item.id === id);
		if (tab) await open(tab.path);
	}

	/** Обрабатывает минимальный набор операций принадлежащих оболочке страниц. */
	async function handleRequest(source: Window, request: WorkspaceRequest) {
		const tab = sourceTab(source);
		if (!tab) throw new WorkspaceRequestError('unknown-window');
		if (!auth.user) throw new WorkspaceRequestError('unauthorized');
		switch (request.type) {
			case 'project-title': {
				const path = router.resolve(tab.path).path;
				if (router.resolve(request.path).path !== path || (path !== `/projects/${request.projectId}/edit` && !/^\/builds\/[^/]+$/.test(path)))
					throw new Error('Неверная страница проекта');
				if (detached.has(tab.id) ? popups.get(tab.id) !== source : frames.get(tab.id)?.contentWindow !== source) return;
				pageProjects.set(path, { id: request.projectId, name: request.name });
				for (const [key, project] of pageProjects) {
					if (project.id === request.projectId) pageProjects.set(key, { id: project.id, name: request.name });
				}
				for (const item of store.tabs) item.title = resolvePage(item.path)?.title ?? item.title;
				return;
			}
			case 'build-status':
				if (router.resolve(tab.path).path !== `/builds/${request.buildId}`) throw new Error('Неверная сборка');
				if (detached.has(tab.id) ? popups.get(tab.id) !== source : frames.get(tab.id)?.contentWindow !== source) return;
				buildStatuses.set(tab.id, request.status);
				return;
			case 'update-ready': {
				const pending = updateReplies.get(request.token);
				if (pending?.source === source) pending.finish(true);
				return;
			}
			case 'ping':
				return true;
			case 'refresh':
				try {
					return await refreshToken();
				} catch (error) {
					throw new WorkspaceRequestError(isAuthenticationFailure(error) ? 'unauthorized' : 'unavailable');
				}
			case 'dirty':
				if (popups.get(tab.id) === source && !detached.has(tab.id)) return;
				if (request.dirty) {
					dirty.add(tab.id);
					dirtyVersions.set(tab.id, (dirtyVersions.get(tab.id) ?? 0) + 1);
				} else dirty.delete(tab.id);
				return;
			case 'ready': {
				const page = resolvePage(request.path);
				if (!page || (page.path.split('#')[0] !== tab.id && !(tab.id.startsWith('/help') && page.path.startsWith('/help')))) throw new Error('Неверная страница');
				tab.path = page.path;
				tab.title = page.title;
				store.persist();
				if (store.activeId === tab.id && !detached.has(tab.id)) await syncURL(true);
				sendCommand(source, { type: 'theme', dark: dark.value });
				if (popups.get(tab.id) === source && !detached.has(tab.id)) {
					const launch = launches.get(tab.id);
					if (launch && launch.version !== (dirtyVersions.get(tab.id) ?? 0) && !canDiscard(tab.id)) {
						popups.delete(tab.id);
						launches.delete(tab.id);
						sendCommand(source, { type: 'discard' });
						source.close();
						throw new Error('Перенос отменён');
					}
					launches.delete(tab.id);
					discard(tab.id);
					detached.add(tab.id);
					rendered.delete(tab.id);
					if (store.activeId === tab.id) await open('/builds');
				}
				return;
			}
			case 'navigate':
				await open(request.path, false, tab.id);
				return;
			case 'saved': {
				if (!resolvePage(request.path)) throw new Error('Неизвестная страница');
				dirty.delete(tab.id);
				// Сохранённая форма закрывается также после закрепления пользователем.
				if (tab.pinned) store.pin(tab.id);
				store.close(tab.id, detached);
				forget(tab.id);
				const popup = popups.get(tab.id);
				popups.delete(tab.id);
				detached.delete(tab.id);
				await open(request.path);
				const target = store.tabs.find((item) => item.id === store.activeId);
				if (target) reload(target.id);
				ElMessage.success('Проект сохранён');
				if (popup) setTimeout(() => popup.close(), 100);
				return;
			}
			case 'return':
				if (popups.get(tab.id) !== source) throw new Error('Это не отдельное окно');
				await restore(tab.id);
				return;
		}
	}
	const stopRequests = handleWorkspaceRequests(handleRequest);

	/** Перемещает вкладку с клавиатуры или переводит фокус между заголовками. */
	function keydown(event: KeyboardEvent, tab: WorkspaceTab) {
		if (event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10')) {
			void showMenu(event, tab);
			return;
		}
		const index = visibleTabs.value.findIndex((item) => item.id === tab.id);
		if (event.key === 'Delete') {
			event.preventDefault();
			void close(tab);
			return;
		}
		if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
		event.preventDefault();
		const targetIndex = event.key === 'Home' ? 0 : event.key === 'End' ? visibleTabs.value.length - 1 : index + (event.key === 'ArrowLeft' ? -1 : 1);
		const target = visibleTabs.value[targetIndex];
		if (!target) return;
		if (event.altKey) store.move(tab.id, target.id);
		else {
			void open(target.path).then(() => tabButtons.get(target.id)?.focus({ preventScroll: true }));
		}
	}

	/** Отсоединяет окна при перезагрузке оболочки, оставляя им самостоятельную авторизацию. */
	function releaseWindows() {
		for (const popup of popups.values()) if (!popup.closed) sendCommand(popup, { type: 'release' });
	}

	/** Завершает дочерние сессии и удаляет страницы из памяти. */
	function endSession() {
		hideMenu();
		for (const frame of frames.values()) if (frame.contentWindow) sendCommand(frame.contentWindow, { type: 'logout' });
		for (const popup of popups.values()) {
			if (!popup.closed) {
				sendCommand(popup, { type: 'logout' });
			}
		}
		popups.clear();
		launches.clear();
		dirtyVersions.clear();
		store.reset();
		pageProjects.clear();
		labelWidths.clear();
		rendered.clear();
		dirty.clear();
		buildStatuses.clear();
		detached.clear();
		framePaths.clear();
		revisions.clear();
	}

	watch(
		() => auth.user?.id,
		(id) => {
			endSession();
			if (id == null) return;
			store.restore(id, resolvePage, firstRestore && initialWorkspacePath === '/' ? '/' : route.fullPath);
			firstRestore = false;
			void open(store.tabs.find((tab) => tab.id === store.activeId)?.path ?? '/builds', true);
		},
		{ immediate: true }
	);
	watch(
		() => route.fullPath,
		(path) => {
			const active = store.tabs.find((tab) => tab.id === store.activeId);
			if (auth.user && path !== '/login' && path !== active?.path) void open(path);
		}
	);
	watch(dark, (value) => {
		for (const frame of frames.values()) if (frame.contentWindow) sendCommand(frame.contentWindow, { type: 'theme', dark: value });
		for (const popup of popups.values()) if (!popup.closed) sendCommand(popup, { type: 'theme', dark: value });
	});

	onMounted(() => {
		if (typeof ResizeObserver !== 'undefined' && tabStrip.value) {
			stripObserver = new ResizeObserver(measureTabs);
			stripObserver.observe(tabStrip.value);
		}
		measureTabs();
		window.addEventListener('blur', hideMenu);
		window.addEventListener('pagehide', releaseWindows);
		window.addEventListener('builder:logout', endSession);
		poll = setInterval(() => {
			for (const [id, popup] of popups) {
				if (popup.closed && !disposed) {
					if (detached.has(id)) {
						forgetWindow(id);
					} else {
						popups.delete(id);
						launches.delete(id);
					}
				}
				const launch = launches.get(id);
				if (launch && Date.now() - launch.started > 20000) {
					popups.delete(id);
					launches.delete(id);
					sendCommand(popup, { type: 'release' });
					ElMessage.warning('Окно не подтвердило загрузку. Исходная вкладка сохранена.');
				}
			}
		}, 500);
	});
	onBeforeUnmount(() => {
		disposed = true;
		void prepareUpdate(false);
		stripObserver?.disconnect();
		clearInterval(poll);
		stopRequests();
		releaseWindows();
		window.removeEventListener('blur', hideMenu);
		window.removeEventListener('pagehide', releaseWindows);
		window.removeEventListener('builder:logout', endSession);
	});
</script>

<template>
	<div class="workspace">
		<div ref="tabStrip" class="workspace-tabs" :class="{ 'compact-fixed': compactFixed }" role="tablist" aria-label="Открытые страницы">
			<component
				:is="index === 0 ? 'div' : ElScrollbar"
				v-for="(group, index) in tabGroups"
				:key="index"
				:class="index === 0 ? 'workspace-tabs-fixed' : 'workspace-tabs-ordinary'"
				:view-class="index === 1 ? 'workspace-tabs-row' : undefined"
			>
				<div
					v-for="tab in group"
					:key="tab.id"
					class="workspace-tab"
					:class="{ active: store.activeId === tab.id, pinned: tab.pinned }"
					:draggable="!tab.root"
					@contextmenu="showMenu($event, tab)"
					@mousedown.middle.prevent
					@auxclick.middle.prevent.stop="close(tab)"
					@dragstart="dragging = tab.id"
					@dragover.prevent
					@drop.prevent="
						store.move(dragging, tab.id);
						dragging = '';
					"
					@dragend="dragging = ''"
				>
					<ElTooltip
						placement="top"
						:offset="8"
						:content="tabDescription(tab)"
						:disabled="!buildStatuses.has(tab.id) && !truncatedTabs.has(tab.id) && !(index === 0 && compactFixed)"
						:trigger="restoringTabFocusId === tab.id ? ['hover'] : ['hover', 'focus']"
						:trigger-keys="[]"
						:show-after="400"
					>
						<ElButton
							:id="`tab-${tab.id}`"
							:ref="
								(el) => {
									if (el) tabButtons.set(tab.id, (el as ComponentPublicInstance).$el as HTMLButtonElement);
									else
										void nextTick(() => {
											// При закреплении новый заголовок монтируется до удаления старого.
											if (!tabButtons.get(tab.id)?.isConnected) tabButtons.delete(tab.id);
										});
								}
							"
							class="workspace-tab-title"
							role="tab"
							:aria-selected="store.activeId === tab.id"
							:aria-label="tabDescription(tab)"
							aria-haspopup="menu"
							:aria-controls="`panel-${tab.id}`"
							:tabindex="store.activeId === tab.id ? 0 : -1"
							@click="open(tab.path)"
							@keydown="keydown($event, tab)"
						>
							<AppIcon :name="tabIcon(tab)" :class="['workspace-tab-icon', buildStatuses.get(tab.id)]" />
							<AppIcon v-if="tab.pinned" name="pin" class="workspace-pin" />
							<span class="workspace-label">{{ tab.title }}</span
							><span v-if="buildStatuses.has(tab.id)" class="sr-only"> — {{ statusNames[buildStatuses.get(tab.id)!] }}</span>
						</ElButton>
					</ElTooltip>
					<ElTooltip placement="top" :offset="8" v-if="!tab.root && !tab.pinned" content="Закрыть" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
						<ElButton link class="workspace-action" :aria-label="`Закрыть: ${tab.title}`" @click="close(tab)"><AppIcon name="close" /></ElButton>
					</ElTooltip>
				</div>
				<!-- Подсказка на обёртке сохраняет ARIA-атрибуты кнопки выпадающего меню. -->
				<ElTooltip
					placement="top"
					:offset="8"
					v-if="index === 0 && overflowTabs.length"
					content="Другие закреплённые вкладки"
					:trigger="['hover', 'focus']"
					:trigger-keys="[]"
					:show-after="400"
				>
					<span class="workspace-overflow-trigger">
						<ElDropdown trigger="click" @command="(path: string) => open(path)">
							<ElButton class="workspace-overflow" aria-label="Другие закреплённые вкладки"><AppIcon name="more" /></ElButton>
							<template #dropdown
								><ElDropdownMenu>
									<ElDropdownItem v-for="tab in overflowTabs" :key="tab.id" :command="tab.path" @contextmenu.prevent="showMenu($event, tab)">{{ tab.title }}</ElDropdownItem>
								</ElDropdownMenu></template
							>
						</ElDropdown>
					</span>
				</ElTooltip>
			</component>
		</div>
		<span ref="menuAnchor" class="workspace-menu-anchor" :style="menuPosition" aria-hidden="true" />
		<ElDropdown
			ref="contextMenu"
			trigger="contextmenu"
			:trigger-keys="[]"
			virtual-triggering
			:virtual-ref="menuAnchor"
			:show-arrow="false"
			placement="bottom-start"
			max-height="calc(100dvh - 16px)"
			@command="menuCommand"
			@visible-change="menuVisibility"
		>
			<template #dropdown>
				<ElDropdownMenu aria-label="Действия с вкладкой" @keydown.capture="menuKeydown" @keydown.esc.stop.prevent="hideMenu">
					<ElDropdownItem v-for="item in menuItems" :key="item.command" :command="item.command" :disabled="item.disabled" :divided="item.command === 'close'">
						<AppIcon :name="item.icon" /><span class="workspace-menu-label">{{ item.label }}</span>
					</ElDropdownItem>
				</ElDropdownMenu>
			</template>
		</ElDropdown>
		<div class="workspace-content">
			<template v-for="tab in contentTabs" :key="tab.id">
				<div
					v-if="rendered.has(tab.id) && !detached.has(tab.id)"
					:class="{ active: store.activeId === tab.id }"
					:inert="store.activeId !== tab.id"
					:aria-hidden="store.activeId !== tab.id"
					:id="`panel-${tab.id}`"
					role="tabpanel"
					:aria-labelledby="`tab-${tab.id}`"
					class="workspace-panel"
				>
					<iframe
						:key="revisions.get(tab.id) ?? 0"
						:ref="
							(el) => {
								if (el) frames.set(tab.id, el as HTMLIFrameElement);
								else frames.delete(tab.id);
							}
						"
						:src="framePaths.get(tab.id)"
						:title="tab.title"
						class="workspace-frame"
						@load="($event.currentTarget as HTMLIFrameElement).classList.add('loaded')"
					/>
				</div>
			</template>
		</div>
	</div>
</template>

<style scoped lang="scss">
	.workspace-menu-anchor {
		position: fixed;
		width: 0;
		height: 0;
		pointer-events: none;
	}
	.workspace-menu-label {
		margin-left: 8px;
	}
	.workspace {
		display: flex;
		flex-direction: column;
		height: 100%;
		min-width: 0;
	}
	.workspace-tabs {
		display: flex;
		flex-shrink: 0;
		gap: 4px;
		min-width: 0;
		padding: 8px 8px 0;
		background: var(--surface);
		box-shadow: inset 0 -1px var(--border);
	}
	.workspace-tabs-fixed,
	:deep(.workspace-tabs-row) {
		display: flex;
		gap: 4px;
	}
	.workspace-tabs-fixed {
		flex: 0 0 auto;
	}
	.workspace-tabs-ordinary {
		flex: 1;
		min-width: 0;
	}
	:deep(.workspace-tabs-row) {
		width: max-content;
		min-width: 100%;
	}
	.compact-fixed .workspace-tabs-fixed {
		.workspace-tab {
			width: 40px;
			padding: 0;
		}
		.workspace-tab-title {
			width: 40px;
			padding: 12px;
			position: relative;
		}
		.workspace-label {
			position: absolute;
			visibility: hidden;
			width: max-content;
		}
		.workspace-pin {
			display: none;
		}
	}
	.workspace-label {
		display: inline-block;
	}
	.workspace-overflow-trigger {
		display: inline-flex;
		flex-shrink: 0;
	}
	.workspace-overflow {
		width: 36px;
		height: 100%;
	}
	.workspace-tab {
		display: flex;
		align-items: center;
		flex-shrink: 0;
		border: 1px solid var(--border);
		border-radius: 7px 7px 0 0;
		background: var(--surface);
		padding-right: 4px;
	}
	.workspace-tab.active {
		background: var(--bg);
		border-bottom-color: var(--bg);
		box-shadow: inset 0 3px var(--el-color-primary);
	}
	.workspace-tab.pinned {
		border-top-color: var(--el-color-primary);
	}
	.workspace-tab-title {
		background: transparent;
		border: 0;
		color: var(--text);
		padding: 12px;
		max-width: 260px;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.workspace-action {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 36px;
		border: 0;
		background: transparent;
		color: var(--muted);
		border-radius: 4px;
	}
	.workspace-action:hover {
		color: var(--text);
		background: transparent;
	}
	button:focus-visible {
		outline: 2px solid var(--el-color-primary);
		outline-offset: -2px;
	}
	.workspace-content {
		flex: 1;
		position: relative;
		min-height: 0;
	}
	.workspace-panel {
		position: absolute;
		inset: 0;
		background: var(--bg);
		visibility: hidden;
		pointer-events: none;
		&.active {
			visibility: visible;
			pointer-events: auto;
		}
	}
	.workspace-frame {
		width: 100%;
		height: 100%;
		border: 0;
		background: var(--bg);
		display: block;
		&:not(.loaded) {
			visibility: hidden;
		}
	}
</style>
