<script setup lang="ts">
	import { ref, watch } from 'vue';
	import { useRoute, useRouter } from 'vue-router';
	import { useAuthStore } from '@/stores/auth';
	import { http } from '@/api';
	import OfflineScreen from '@/components/OfflineScreen.vue';
	import AppIcon from '@/components/AppIcon.vue';

	// Composables
	const route = useRoute();
	const router = useRouter();
	const auth = useAuthStore();

	// Refs
	const version = ref('');

	// Consts
	const appTitle = import.meta.env.VITE_APP_TITLE;

	// Загружаем версию после входа; завершённый запрос прежней сессии не меняет UI.
	watch(
		() => auth.user?.id,
		async (userID, _previousUserID, onCleanup) => {
			version.value = '';
			if (userID == null) return;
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
		await auth.logout();
		await router.push('/login');
	}
</script>

<template>
	<OfflineScreen />
	<RouterView v-if="route.path === '/login'" />
	<div v-else class="shell">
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
				<button class="icon-button" title="Выйти" aria-label="Выйти" @click="logout">
					<AppIcon name="logout" />
				</button>
				<span class="version">SELF-HOSTED · {{ version || 'Версия недоступна' }}</span>
			</div>
		</aside>
		<main class="main">
			<RouterView />
		</main>
	</div>
</template>
