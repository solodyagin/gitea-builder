import { createRouter, createWebHistory } from 'vue-router';
import { useAuthStore } from '@/stores/auth';

const router = createRouter({
	history: createWebHistory(),
	routes: [
		{ path: '/', redirect: '/builds' },
		{ path: '/login', component: () => import('@/views/Login.vue') },
		{ path: '/builds', component: () => import('@/views/Builds.vue') },
		{ path: '/builds/:id', component: () => import('@/views/Detail.vue') },
		{ path: '/projects', component: () => import('@/views/Projects.vue') },
		{ path: '/projects/new', component: () => import('@/views/ProjectForm.vue') },
		{ path: '/projects/:id/edit', component: () => import('@/views/ProjectForm.vue') },
		{ path: '/projects/:id/notifications', component: () => import('@/views/Notifications.vue') },
		{ path: '/users', component: () => import('@/views/Users.vue'), meta: { admin: true } },
		{ path: '/auth-events', component: () => import('@/views/AuthEvents.vue'), meta: { admin: true } },
		{ path: '/audit-events', component: () => import('@/views/AuditEvents.vue'), meta: { admin: true } },
		{ path: '/settings', component: () => import('@/views/Settings.vue') },
		{ path: '/help/:slug?', component: () => import('@/views/Help.vue') },
		{ path: '/:pathMatch(.*)*', redirect: '/builds' },
	],
});

// Pinia устанавливается до роутера; получаем store при навигации и проверяем авторизацию и роль.
router.beforeEach(async (to) => {
	if (to.path === '/login') return;
	const auth = useAuthStore();
	try {
		if (!auth.user) await auth.load();
		if (to.meta.admin && auth.user?.role !== 'admin') return '/builds';
	} catch {
		return '/login';
	}
});

export default router;
