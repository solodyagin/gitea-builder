<script setup lang="ts">
	// --- External ---
	import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
	import { useRoute, useRouter } from 'vue-router';
	import { ElMessage } from 'element-plus';

	// --- Common ---
	import { http, endSession, errorText } from '@/api';
	import { confirmation } from '@/confirmation';
	import { releaseHost, requestHost, workspaceHost } from '@/workspace/bridge';

	// --- Stores and composables ---
	import { useAuthStore } from '@/stores/auth';
	import { confirmDiscard, discardChanges, hasUnsavedChanges } from '@/composables/unsavedChanges';

	// --- Components ---
	import OfflineScreen from '@/components/OfflineScreen.vue';
	import FrontendUpdate from '@/components/FrontendUpdate.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import WorkspaceTabs from '@/components/WorkspaceTabs.vue';
	import NavigationPanel from '@/components/NavigationPanel.vue';

	// Composables
	const route = useRoute();
	const router = useRouter();
	const auth = useAuthStore();

	// Refs
	const version = ref('');
	const workspace = ref<InstanceType<typeof WorkspaceTabs>>();
	const loggingOut = ref(false);
	const mobileQuery = window.matchMedia?.('(max-width: 1100px)');
	const mobile = ref(mobileQuery?.matches ?? false);
	const navigationOpen = ref(false);
	const sidebarCollapsed = ref(readSidebarPreference());

	/** Читает предпочтение панели; запрет хранилища не мешает работе навигации. */
	function readSidebarPreference() {
		try {
			return localStorage.getItem('builder_sidebar_collapsed') === 'true';
		} catch {
			return false;
		}
	}
	/** Переключает панель и по возможности сохраняет выбор в текущем браузере. */
	function toggleSidebar() {
		sidebarCollapsed.value = !sidebarCollapsed.value;
		try {
			localStorage.setItem('builder_sidebar_collapsed', String(sidebarCollapsed.value));
		} catch {
			// Панель остаётся доступной и без постоянного хранилища.
		}
	}
	/** Закрывает мобильное меню при переходе между режимами отображения. */
	function navigationSizeChanged(event: MediaQueryListEvent) {
		mobile.value = event.matches;
		navigationOpen.value = false;
	}
	watch(
		() => route.fullPath,
		() => {
			navigationOpen.value = false;
		}
	);
	const childMode = computed(() => window.self !== window.top || route.meta?.detached === true);
	const managed = ref(!!workspaceHost());
	const returning = ref(false);
	let hostTimer: ReturnType<typeof setInterval> | undefined;
	let checkingHost = false;

	/** Возвращает окно во вкладки только после подтверждения потери несохранённых данных. */
	async function returnToWorkspace() {
		if (returning.value || !confirmDiscard()) return;
		returning.value = true;
		clearInterval(hostTimer);
		try {
			await requestHost({ type: 'return' });
			discardChanges();
			window.close();
		} catch {
			releaseHost();
			managed.value = false;
			ElMessage.warning('Родительское окно недоступно. Страница продолжает работать самостоятельно.');
		} finally {
			returning.value = false;
		}
	}

	/** Очищает локальное состояние и показывает вход после завершения общей сессии. */
	function sessionEnded() {
		discardChanges();
		auth.user = null;
		if (!route.meta?.public) void router.replace('/login');
	}
	/** Следует завершению сессии из другого документа того же origin. */
	function storageChanged(event: StorageEvent) {
		if ((event.key === 'gb_access' || event.key === null) && event.newValue === null && localStorage.getItem('gb_access') === null) endSession();
	}
	/** Убирает действие возврата после разрыва связи с оболочкой. */
	function released() {
		managed.value = false;
		clearInterval(hostTimer);
	}
	/** Проверяет принадлежность окна после F5 родителя, даже если браузер потерял pagehide-сообщение. */
	async function checkHost() {
		if (checkingHost || !managed.value) return;
		checkingHost = true;
		try {
			await requestHost({ type: 'ping' }, 2000);
		} catch {
			releaseHost();
			released();
		} finally {
			checkingHost = false;
		}
	}
	onMounted(() => {
		mobileQuery?.addEventListener('change', navigationSizeChanged);
		window.addEventListener('builder:logout', sessionEnded);
		window.addEventListener('storage', storageChanged);
		window.addEventListener('builder:released', released);
		if (route.meta?.detached && managed.value)
			hostTimer = setInterval(() => {
				void checkHost();
			}, 1000);
	});
	onBeforeUnmount(() => {
		mobileQuery?.removeEventListener('change', navigationSizeChanged);
		clearInterval(hostTimer);
		window.removeEventListener('builder:logout', sessionEnded);
		window.removeEventListener('storage', storageChanged);
		window.removeEventListener('builder:released', released);
	});

	// Consts
	const appTitle = import.meta.env.VITE_APP_TITLE;

	// Загружаем версию после входа; завершённый запрос прежней сессии не меняет UI.
	watch(
		() => auth.user?.id,
		async (userID, _previousUserID, onCleanup) => {
			version.value = '';
			if (userID == null || childMode.value) return;
			let active = true;
			onCleanup(() => {
				active = false;
			});
			try {
				const response = await http.get<{ version: string }>('/version');
				if (active) version.value = response.data.version;
			} catch {
				// Недоступная версия не должна мешать работе приложения.
			}
		},
		{ immediate: true }
	);

	/** Согласует снятие beforeunload со всеми встроенными страницами перед обновлением. */
	async function prepareWorkspaceUpdate(allowed: boolean) {
		return (await workspace.value?.prepareUpdate(allowed)) ?? true;
	}

	/** Завершает сессию и переводит пользователя на страницу входа. */
	async function logout() {
		if (loggingOut.value) return;
		loggingOut.value = true;
		try {
			try {
				await confirmation.confirm(
					hasUnsavedChanges() || workspace.value?.hasUnsavedChanges?.() ? 'Выйти из аккаунта? Несохранённые изменения во вкладках и окнах будут потеряны.' : 'Выйти из аккаунта?',
					'Выход из аккаунта',
					{ confirmButtonText: 'Выйти', cancelButtonText: 'Отмена', type: 'warning' }
				);
			} catch {
				return;
			}
			discardChanges();
			await auth.logout();
			await router.push('/login');
		} catch (error) {
			ElMessage.error(errorText(error));
		} finally {
			loggingOut.value = false;
		}
	}
</script>

<template>
	<OfflineScreen />
	<FrontendUpdate
		:has-changes="() => hasUnsavedChanges() || !!workspace?.hasEmbeddedUnsavedChanges()"
		:changes-revision="() => workspace?.unsavedRevision() ?? ''"
		:prepare-frames="prepareWorkspaceUpdate"
	/>
	<RouterView v-if="route.path === '/login' || route.meta?.public" />
	<div v-else-if="childMode" class="workspace-child">
		<ElScrollbar class="workspace-page-scroll" view-class="workspace-page-content" :tabindex="0" aria-label="Содержимое страницы">
			<div v-if="route.meta.detached" class="workspace-window-toolbar">
				<ElTooltip v-if="managed" content="Вернуть во вкладки" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton :loading="returning" @click="returnToWorkspace"><AppIcon name="left" /> Вернуть во вкладки</ElButton></ElTooltip
				>
				<RouterLink v-else to="/builds" target="_blank" rel="noopener">Открыть Gitea Builder</RouterLink>
			</div>
			<RouterView />
		</ElScrollbar>
	</div>
	<div v-else class="shell workspace-shell" :class="{ 'navigation-mobile': mobile, 'sidebar-collapsed': !mobile && sidebarCollapsed }">
		<header v-if="mobile" class="mobile-navigation-bar">
			<ElTooltip content="Открыть меню" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
				<span
					><ElButton aria-label="Открыть меню" aria-controls="mobile-navigation" :aria-expanded="navigationOpen" @click="navigationOpen = true"><AppIcon name="menu" /></ElButton
				></span>
			</ElTooltip>
			<RouterLink class="brand" to="/builds"
				><img class="brand-mark" src="/favicon.svg" alt="" width="32" height="32" /><span>{{ appTitle }}</span></RouterLink
			>
		</header>
		<aside v-else class="sidebar">
			<ElScrollbar class="sidebar-scroll" view-class="sidebar-scroll-content" :tabindex="0" aria-label="Навигация">
				<ElTooltip :content="sidebarCollapsed ? 'Развернуть панель' : 'Свернуть панель'" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
					<span class="sidebar-toggle"
						><ElButton
							class="sidebar-toggle-button"
							:aria-label="sidebarCollapsed ? 'Развернуть панель' : 'Свернуть панель'"
							:aria-expanded="!sidebarCollapsed"
							aria-controls="desktop-navigation"
							@click="toggleSidebar"
							><AppIcon :name="sidebarCollapsed ? 'right' : 'left'" /></ElButton
					></span>
				</ElTooltip>
				<NavigationPanel id="desktop-navigation" :collapsed="sidebarCollapsed" :version="version" :logging-out="loggingOut" @logout="logout" />
			</ElScrollbar>
		</aside>
		<ElDrawer v-if="mobile" v-model="navigationOpen" class="navigation-drawer" direction="ltr" size="min(320px, 100vw)" title="Навигация" append-to-body>
			<ElScrollbar height="100%" view-class="sidebar-scroll-content" :tabindex="0" aria-label="Мобильная навигация">
				<NavigationPanel
					id="mobile-navigation"
					:version="version"
					:logging-out="loggingOut"
					@navigate="navigationOpen = false"
					@logout="
						navigationOpen = false;
						logout();
					"
				/>
			</ElScrollbar>
		</ElDrawer>
		<main class="main workspace-main">
			<WorkspaceTabs ref="workspace" />
		</main>
	</div>
</template>
