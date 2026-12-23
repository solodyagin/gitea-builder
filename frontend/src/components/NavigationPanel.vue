<script setup lang="ts">
	// --- External ---
	import { computed } from 'vue';
	import { useRoute } from 'vue-router';

	// --- Stores and composables ---
	import { useAuthStore } from '@/stores/auth';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	const { collapsed = false, version, loggingOut } = defineProps<{ collapsed?: boolean; version: string; loggingOut: boolean }>();
	const emit = defineEmits<{ navigate: []; logout: [] }>();
	const auth = useAuthStore();
	const route = useRoute();
	const appTitle = import.meta.env.VITE_APP_TITLE;
	const items = computed(() => [
		{ path: '/builds', label: 'Сборки', icon: 'legend' as const },
		{ path: '/projects', label: 'Проекты', icon: 'dataset' as const },
		...(auth.isAdmin
			? [
					{ path: '/users', label: 'Пользователи', icon: 'users' as const },
					{ path: '/auth-events', label: 'Журнал входов', icon: 'auth' as const },
					{ path: '/audit-events', label: 'Журнал действий', icon: 'audit' as const },
				]
			: []),
		{ path: '/settings', label: 'Настройки', icon: 'settings' as const },
		{ path: '/help', label: 'Справка', icon: 'help' as const },
	]);
	const activePath = computed(() => items.value.find((item) => route.path === item.path || route.path.startsWith(`${item.path}/`))?.path ?? '');
	const userDescription = computed(() => `${auth.user?.username ?? ''} · ${auth.user?.role ?? ''}`);
</script>

<template>
	<div class="navigation-panel" :class="{ 'is-collapsed': collapsed }">
		<RouterLink class="brand" to="/builds" :aria-label="appTitle" @click="emit('navigate')">
			<img class="brand-mark" src="/favicon.svg" alt="" width="32" height="32" /><span class="navigation-caption">{{ appTitle }}</span>
		</RouterLink>
		<div class="nav-label" :class="{ 'sr-only': collapsed }">WORKSPACE</div>
		<nav aria-label="Основная навигация">
			<ElMenu :collapse="collapsed" :collapse-transition="false" :default-active="activePath">
				<ElMenuItem v-for="item in items" :key="item.path" :index="item.path">
					<ElTooltip
						:content="item.label"
						:disabled="!collapsed"
						placement="top-start"
						:offset="8"
						:fallback-placements="['right', 'bottom']"
						:trigger="['hover', 'focus']"
						:trigger-keys="[]"
						:show-after="400"
					>
						<RouterLink :to="item.path" :aria-label="item.label" @click.stop="emit('navigate')"
							><AppIcon :name="item.icon" /><span class="navigation-caption">{{ item.label }}</span></RouterLink
						>
					</ElTooltip>
				</ElMenuItem>
			</ElMenu>
		</nav>
		<div class="sidebar-bottom">
			<ElTooltip
				:content="userDescription"
				:trigger="['hover', 'focus']"
				:trigger-keys="[]"
				:disabled="!collapsed"
				placement="top-start"
				:offset="8"
				:fallback-placements="['right', 'bottom']"
			>
				<span class="avatar" :tabindex="collapsed ? 0 : undefined" :aria-label="userDescription"><AppIcon :name="auth.isAdmin ? 'admin' : 'user'" /></span>
			</ElTooltip>
			<div class="navigation-caption">
				<strong>{{ auth.user?.username }}</strong
				><small>{{ auth.user?.role }}</small>
			</div>
			<ElTooltip placement="top" :offset="8" content="Выйти" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
				<ElButton :disabled="loggingOut" class="icon-button" aria-label="Выйти" @click="emit('logout')"><AppIcon name="logout" /></ElButton>
			</ElTooltip>
			<span class="version navigation-caption">SELF-HOSTED · {{ version || 'Версия недоступна' }}</span>
		</div>
	</div>
</template>
