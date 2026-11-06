<script setup lang="ts">
	import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue';
	import { useRoute, useRouter } from 'vue-router';
	import { ElMessage } from 'element-plus';
	import { isAuthenticationFailure, refreshToken } from '@/api';
	import { useAuthStore } from '@/stores/auth';
	import { useTabsStore, type WorkspaceTab } from '@/stores/tabs';
	import { handleWorkspaceRequests, initialWorkspacePath, sendCommand, WorkspaceRequestError, type WorkspaceRequest } from '@/workspace/bridge';
	import { unsavedWarning } from '@/composables/unsavedChanges';
	import { useTheme } from '@/composables/theme';
	import AppIcon from '@/components/AppIcon.vue';

	const router = useRouter();
	const route = useRoute();
	const auth = useAuthStore();
	const store = useTabsStore();
	const dark = useTheme();
	const frames = new Map<string, HTMLIFrameElement>();
	const popups = new Map<string, Window>();
	const dirty = new Set<string>();
	const dirtyVersions = new Map<string, number>();
	const launches = reactive(new Map<string, { version: number; started: number }>());
	const rendered = reactive(new Set<string>());
	const detached = reactive(new Set<string>());
	const framePaths = reactive(new Map<string, string>());
	const revisions = reactive(new Map<string, number>());
	const dragging = ref('');
	const tabButtons = new Map<string, HTMLButtonElement>();
	const visibleTabs = computed(() => store.orderedTabs.filter((tab) => !detached.has(tab.id)));
	// Порядок iframe не зависит от порядка заголовков: перестановка DOM перезагружает iframe.
	const contentTabs = computed(() => [...store.tabs].sort((a, b) => a.id.localeCompare(b.id)));
	let poll: ReturnType<typeof setInterval> | undefined;
	let disposed = false;
	let firstRestore = true;

	/** Разрешает только известные внутренние маршруты и доступные текущей роли страницы. */
	function resolvePage(path: string) {
		if (!path.startsWith('/') || path.startsWith('//') || path.startsWith('/x/') || path.length > 8192) return null;
		const resolved = router.resolve(path);
		if (!resolved.meta.title || (resolved.meta.admin && !auth.isAdmin)) return null;
		const suffix = resolved.params.id ? ` #${String(resolved.params.id)}` : '';
		return { path: resolved.fullPath, title: `${String(resolved.meta.title)}${suffix}` };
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
		tabButtons.get(tab.id)?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
	}

	/** Активирует существующую вкладку или фокусирует её отдельное окно. */
	async function open(path: string, replace = false) {
		const page = resolvePage(path);
		if (!page) return;
		const existing = store.tabs.find((tab) => tab.id === page.path.split('#')[0] || (page.path.startsWith('/help') && tab.id.startsWith('/help')));
		const popup = existing && popups.get(existing.id);
		if (popup && !popup.closed) {
			popup.focus();
			await syncURL(true);
			return;
		}
		const oldPath = existing?.path;
		const previousActiveID = store.activeId;
		const alreadyRendered = existing && rendered.has(existing.id);
		const tab = store.open(page.path);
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
	}

	/** Закрывает обычную вкладку и переключает оболочку на выбранного соседа. */
	async function close(tab: WorkspaceTab) {
		if (tab.root || tab.pinned || !canDiscard(tab.id)) return;
		discard(tab.id);
		popups.get(tab.id)?.close();
		popups.delete(tab.id);
		detached.delete(tab.id);
		forget(tab.id);
		store.close(tab.id, detached);
		await open(store.tabs.find((item) => item.id === store.activeId)?.path ?? '/builds');
		tabButtons.get(store.activeId)?.focus();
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

	/** Восстанавливает вкладку после закрытия окна или подтверждённого возврата. */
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
				await open(request.path);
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
			tabButtons.get(target.id)?.focus();
			void open(target.path);
		}
	}

	/** Отсоединяет окна при перезагрузке оболочки, оставляя им самостоятельную авторизацию. */
	function releaseWindows() {
		for (const popup of popups.values()) if (!popup.closed) sendCommand(popup, { type: 'release' });
	}

	/** Завершает дочерние сессии и удаляет страницы из памяти. */
	function endSession() {
		for (const frame of frames.values()) if (frame.contentWindow) sendCommand(frame.contentWindow, { type: 'logout' });
		for (const popup of popups.values()) {
			if (!popup.closed) {
				sendCommand(popup, { type: 'logout' });
				popup.close();
			}
		}
		popups.clear();
		launches.clear();
		dirtyVersions.clear();
		store.reset();
		rendered.clear();
		dirty.clear();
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
			if (auth.user && path !== '/login') void open(path);
		}
	);
	watch(dark, (value) => {
		for (const frame of frames.values()) if (frame.contentWindow) sendCommand(frame.contentWindow, { type: 'theme', dark: value });
		for (const popup of popups.values()) if (!popup.closed) sendCommand(popup, { type: 'theme', dark: value });
	});

	onMounted(() => {
		window.addEventListener('pagehide', releaseWindows);
		window.addEventListener('builder:logout', endSession);
		poll = setInterval(() => {
			for (const [id, popup] of popups) {
				if (popup.closed && !disposed) {
					if (detached.has(id)) void restore(id);
					else {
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
		clearInterval(poll);
		stopRequests();
		releaseWindows();
		window.removeEventListener('pagehide', releaseWindows);
		window.removeEventListener('builder:logout', endSession);
	});
</script>

<template>
	<div class="workspace">
		<div class="workspace-tabs" role="tablist" aria-label="Открытые страницы">
			<div
				v-for="tab in visibleTabs"
				:key="tab.id"
				class="workspace-tab"
				:class="{ active: store.activeId === tab.id, pinned: tab.pinned }"
				:draggable="!tab.root"
				@dragstart="dragging = tab.id"
				@dragover.prevent
				@drop.prevent="
					store.move(dragging, tab.id);
					dragging = '';
				"
				@dragend="dragging = ''"
			>
				<button
					:id="`tab-${tab.id}`"
					:ref="
						(el) => {
							if (el) tabButtons.set(tab.id, el as HTMLButtonElement);
							else tabButtons.delete(tab.id);
						}
					"
					class="workspace-tab-title"
					role="tab"
					:aria-selected="store.activeId === tab.id"
					:aria-controls="`panel-${tab.id}`"
					:tabindex="store.activeId === tab.id ? 0 : -1"
					:title="tab.title"
					@click="open(tab.path)"
					@keydown="keydown($event, tab)"
				>
					{{ tab.title }}
				</button>
				<template v-if="!tab.root">
					<button
						class="workspace-action"
						:aria-label="`${tab.pinned ? 'Открепить' : 'Закрепить'}: ${tab.title}`"
						:title="tab.pinned ? 'Открепить' : 'Закрепить'"
						:aria-pressed="tab.pinned"
						@click="store.pin(tab.id)"
					>
						<AppIcon name="pin" />
					</button>
					<template v-if="!tab.pinned">
						<button class="workspace-action" :aria-label="`В отдельное окно: ${tab.title}`" title="В отдельное окно" :disabled="launches.has(tab.id)" @click="detach(tab)">
							<AppIcon name="external" />
						</button>
						<button class="workspace-action" :aria-label="`Закрыть: ${tab.title}`" title="Закрыть" @click="close(tab)"><AppIcon name="close" /></button>
					</template>
				</template>
			</div>
		</div>
		<div class="workspace-content">
			<template v-for="tab in contentTabs" :key="tab.id">
				<div
					v-if="rendered.has(tab.id) && !detached.has(tab.id)"
					v-show="store.activeId === tab.id"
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
					/>
				</div>
			</template>
		</div>
	</div>
</template>

<style scoped lang="scss">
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
		overflow-x: auto;
		padding: 8px 8px 0;
		background: var(--surface);
		border-bottom: 1px solid var(--border);
	}
	.workspace-tab {
		display: flex;
		align-items: center;
		flex-shrink: 0;
		border: 1px solid var(--border);
		border-bottom: 0;
		border-radius: 7px 7px 0 0;
		background: var(--surface);
		padding-right: 4px;
	}
	.workspace-tab.active {
		background: var(--bg);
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
		background: var(--el-fill-color-light);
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
	}
	.workspace-frame {
		width: 100%;
		height: 100%;
		border: 0;
		background: var(--bg);
		display: block;
	}
</style>
