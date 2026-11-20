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
	import AppIcon from '@/components/AppIcon.vue';
	import WorkspaceTabs from '@/components/WorkspaceTabs.vue';

	// Composables
	const route = useRoute();
	const router = useRouter();
	const auth = useAuthStore();

	// Refs
	const version = ref('');
	const workspace = ref<InstanceType<typeof WorkspaceTabs>>();
	const loggingOut = ref(false);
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
		void router.replace('/login');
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
		window.addEventListener('builder:logout', sessionEnded);
		window.addEventListener('storage', storageChanged);
		window.addEventListener('builder:released', released);
		if (route.meta?.detached && managed.value)
			hostTimer = setInterval(() => {
				void checkHost();
			}, 1000);
	});
	onBeforeUnmount(() => {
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
	<RouterView v-if="route.path === '/login'" />
	<div v-else-if="childMode" class="workspace-child">
		<div v-if="route.meta.detached" class="workspace-window-toolbar">
			<ElTooltip v-if="managed" content="Вернуть во вкладки" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton :loading="returning" @click="returnToWorkspace"><AppIcon name="left" /> Вернуть во вкладки</ElButton></ElTooltip
			>
			<RouterLink v-else to="/builds" target="_blank" rel="noopener">Открыть Gitea Builder</RouterLink>
		</div>
		<RouterView />
	</div>
	<div v-else class="shell workspace-shell">
		<aside class="sidebar">
			<RouterLink class="brand" to="/builds">
				<img class="brand-mark" src="/favicon.svg" alt="" width="32" height="32" />
				<span>{{ appTitle }}</span>
			</RouterLink>
			<div class="nav-label">WORKSPACE</div>
			<nav>
				<RouterLink to="/builds"><AppIcon name="legend" /><span>Сборки</span></RouterLink>
				<RouterLink to="/projects"><AppIcon name="dataset" /><span>Проекты</span></RouterLink>
				<RouterLink v-if="auth.isAdmin" to="/users"><AppIcon name="users" /><span>Пользователи</span></RouterLink>
				<RouterLink v-if="auth.isAdmin" to="/auth-events"><AppIcon name="auth" /> <span>Журнал входов</span></RouterLink>
				<RouterLink v-if="auth.isAdmin" to="/audit-events"><AppIcon name="audit" /> <span>Журнал действий</span></RouterLink>
				<RouterLink to="/settings"><AppIcon name="settings" /><span>Настройки</span></RouterLink>
				<RouterLink to="/help"><AppIcon name="help" /><span>Справка</span></RouterLink>
			</nav>
			<div class="sidebar-bottom">
				<span class="avatar" :title="auth.isAdmin ? 'Администратор' : 'Пользователь'"><AppIcon :name="auth.isAdmin ? 'admin' : 'user'" /></span>
				<div>
					<strong>{{ auth.user?.username }}</strong
					><small>{{ auth.user?.role }}</small>
				</div>
				<ElTooltip content="Выйти" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton :disabled="loggingOut" class="icon-button" aria-label="Выйти" @click="logout"> <AppIcon name="logout" /> </ElButton
				></ElTooltip>
				<span class="version">SELF-HOSTED · {{ version || 'Версия недоступна' }}</span>
			</div>
		</aside>
		<main class="main workspace-main">
			<WorkspaceTabs ref="workspace" />
		</main>
	</div>
</template>
