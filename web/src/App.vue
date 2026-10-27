<script setup lang="ts">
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
				<span class="brand-mark">↗</span><span>Gitea<span class="muted"> Builder</span></span>
			</RouterLink>
			<div class="nav-label">WORKSPACE</div>
			<nav>
				<RouterLink to="/builds"><span aria-hidden="true">▤</span> <span>Сборки</span></RouterLink>
				<RouterLink to="/projects"><span aria-hidden="true">◇</span> <span>Проекты</span></RouterLink>
				<RouterLink
					v-if="auth.isAdmin"
					to="/users"
					><span aria-hidden="true">♙</span> <span>Пользователи</span></RouterLink
				>
				<RouterLink
					v-if="auth.isAdmin"
					to="/auth-events"
					><span aria-hidden="true">▣</span> <span>Журнал входов</span></RouterLink
				>
				<RouterLink
					v-if="auth.isAdmin"
					to="/audit-events"
					><span aria-hidden="true">▥</span> <span>Журнал действий</span></RouterLink
				>
				<RouterLink to="/settings"><span aria-hidden="true">⚙</span> <span>Настройки</span></RouterLink>
				<RouterLink to="/help"><span aria-hidden="true">?</span> <span>Справка</span></RouterLink>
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
					@click="logout"
				>
					↪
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
