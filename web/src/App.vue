<script setup lang="ts">
	import AppIcon from './components/AppIcon.vue';
	import { useRoute, useRouter } from 'vue-router';
	import { useAuthStore } from './stores/auth';

	const route = useRoute();
	const router = useRouter();
	const auth = useAuthStore();

	/** Завершает сессию и переводит пользователя на страницу входа. */
	async function logout() {
		await auth.logout();
		await router.push('/login');
	}
</script>

<template>
	<RouterView v-if="route.path === '/login'" />
	<div
		v-else
		class="shell"
	>
		<aside class="sidebar">
			<RouterLink
				class="brand"
				to="/builds"
			>
				<span class="brand-mark"><AppIcon name="external" /></span><span>Gitea Builder</span>
			</RouterLink>
			<div class="nav-label">WORKSPACE</div>
			<nav>
				<RouterLink to="/builds"><AppIcon name="legend" /> <span>Сборки</span></RouterLink>
				<RouterLink to="/projects"><AppIcon name="dataset" /> <span>Проекты</span></RouterLink>
				<RouterLink
					v-if="auth.isAdmin"
					to="/users"
					><AppIcon name="users" /> <span>Пользователи</span></RouterLink
				>
				<RouterLink
					v-if="auth.isAdmin"
					to="/auth-events"
					><AppIcon name="auth" /> <span>Журнал входов</span></RouterLink
				>
				<RouterLink
					v-if="auth.isAdmin"
					to="/audit-events"
					><AppIcon name="audit" /> <span>Журнал действий</span></RouterLink
				>
				<RouterLink to="/settings"><AppIcon name="settings" /> <span>Настройки</span></RouterLink>
				<RouterLink to="/help"><AppIcon name="help" /> <span>Справка</span></RouterLink>
			</nav>
			<div class="sidebar-bottom">
				<span class="avatar">{{ auth.user?.username.slice(0, 1).toUpperCase() }}</span>
				<div>
					<strong>{{ auth.user?.username }}</strong
					><small>{{ auth.user?.role }}</small>
				</div>
				<button
					class="icon-button"
					title="Выйти"
					aria-label="Выйти"
					@click="logout"
				>
					<AppIcon name="logout" />
				</button>
			</div>
		</aside>
		<main class="main">
			<header class="topbar">
				<span
					>Рабочее пространство
					<span class="muted"
						>/
						{{
							route.path.endsWith('/notifications')
								? 'Уведомления'
								: route.path.startsWith('/audit-events')
									? 'Журнал действий'
									: route.path.startsWith('/auth-events')
										? 'Журнал входов'
										: route.path.startsWith('/users')
											? 'Пользователи'
											: route.path.startsWith('/projects')
												? 'Проекты'
												: route.path.startsWith('/help')
													? 'Справка'
													: route.path === '/settings'
														? 'Настройки'
														: 'Сборки'
						}}</span
					></span
				><span class="version">SELF-HOSTED · v0.1</span>
			</header>
			<RouterView />
		</main>
	</div>
</template>
