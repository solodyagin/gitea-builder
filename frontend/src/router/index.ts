import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router';
import { canonicalPath, requestHost, workspaceHost } from '@/workspace/bridge';
import { confirmDiscard } from '@/composables/unsavedChanges';
import { useAuthStore } from '@/stores/auth';

const pages: RouteRecordRaw[] = [
	{ path: '/builds', component: () => import('@/views/Builds.vue'), meta: { title: 'Сборки' } },
	{ path: '/builds/:id', component: () => import('@/views/Detail.vue'), meta: { title: 'Сборка' } },
	{ path: '/projects', component: () => import('@/views/Projects.vue'), meta: { title: 'Проекты' } },
	{ path: '/projects/new', component: () => import('@/views/ProjectForm.vue'), meta: { title: 'Новый проект' } },
	{ path: '/projects/:id/edit', component: () => import('@/views/ProjectForm.vue'), meta: { title: 'Настройки проекта' } },
	{ path: '/projects/:id/notifications', component: () => import('@/views/Notifications.vue'), meta: { title: 'Уведомления проекта' } },
	{ path: '/users', component: () => import('@/views/Users.vue'), meta: { title: 'Пользователи', admin: true } },
	{ path: '/auth-events', component: () => import('@/views/AuthEvents.vue'), meta: { title: 'Журнал входов', admin: true } },
	{ path: '/audit-events', component: () => import('@/views/AuditEvents.vue'), meta: { title: 'Журнал действий', admin: true } },
	{ path: '/settings', component: () => import('@/views/Settings.vue'), meta: { title: 'Настройки' } },
	{ path: '/help/:slug?', component: () => import('@/views/Help.vue'), meta: { title: 'Справка' } },
];

const router = createRouter({
	history: createWebHistory(),
	routes: [
		{ path: '/', redirect: '/builds' },
		{ path: '/login', component: () => import('@/views/Login.vue') },
		{ path: '/email/:action(confirm|unsubscribe)', component: () => import('@/views/EmailAction.vue'), meta: { public: true } },
		...pages,
		...pages.map((page) => ({ ...page, path: `/x${page.path}`, meta: { ...page.meta, detached: true } })),
		{ path: '/:pathMatch(.*)*', redirect: '/builds' },
	],
});

let localNavigation = 0;
/** Применяет навигацию родителя внутри страницы, не открывая новую вкладку. */
export async function navigateLocally(path: string) {
	localNavigation++;
	try {
		await router.replace(window.location.pathname.startsWith('/x/') ? `/x${path}` : path);
	} finally {
		localNavigation--;
	}
}

// Pinia устанавливается до роутера; получаем store при навигации и проверяем авторизацию и роль.
router.beforeEach(async (to, from) => {
	if (to.path === '/login' || to.meta.public) return;
	const host = workspaceHost();
	if (!host && from.meta.detached && !to.meta.detached) return `/x${to.fullPath}`;
	const path = canonicalPath(to.fullPath);
	const previous = canonicalPath(from.fullPath);
	if (host && from.matched.length && !localNavigation && path !== previous) {
		try {
			await requestHost({ type: 'navigate', path });
		} catch {
			return false;
		}
		return false;
	}
	if ((host || to.meta.detached) && from.matched.length && to.path !== from.path && !confirmDiscard()) return false;
	const auth = useAuthStore();
	try {
		if (!auth.user) await auth.load();
		if (to.meta.admin && auth.user?.role !== 'admin') return to.meta.detached ? '/x/builds' : '/builds';
	} catch {
		return '/login';
	}
});

export default router;

// Внутренние переходы справки и hash должны обновлять URL оболочки.
router.afterEach((to, from, failure) => {
	if (!failure && from.matched.length && workspaceHost() && to.path !== '/login') {
		void requestHost({ type: 'ready', path: canonicalPath(to.fullPath) }).catch(() => {});
	}
});
