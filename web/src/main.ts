import { createApp } from 'vue';
import { createPinia } from 'pinia';
import { createRouter, createWebHistory } from 'vue-router';

import ElementPlus from 'element-plus';
import 'element-plus/dist/index.css';
import 'element-plus/theme-chalk/dark/css-vars.css';

import App from '@/App.vue';
import Login from '@/views/Login.vue';
import Builds from '@/views/Builds.vue';
import Detail from '@/views/Detail.vue';
import Projects from '@/views/Projects.vue';
import ProjectForm from '@/views/ProjectForm.vue';
import Notifications from '@/views/Notifications.vue';
import Settings from '@/views/Settings.vue';
import Users from '@/views/Users.vue';
import AuthEvents from '@/views/AuthEvents.vue';
import AuditEvents from '@/views/AuditEvents.vue';
import { useAuthStore } from '@/stores/auth';
import { initializeTheme } from '@/composables/theme.ts';
import '@/assets/style.css';

const pinia = createPinia();

const router = createRouter({
	history: createWebHistory(),
	routes: [
		{ path: '/', redirect: '/builds' },
		{ path: '/login', component: Login },
		{ path: '/builds', component: Builds },
		{ path: '/builds/:id', component: Detail },
		{ path: '/projects', component: Projects },
		{ path: '/projects/new', component: ProjectForm },
		{ path: '/projects/:id/edit', component: ProjectForm },
		{ path: '/projects/:id/notifications', component: Notifications },
		{ path: '/users', component: Users, meta: { admin: true } },
		{ path: '/auth-events', component: AuthEvents, meta: { admin: true } },
		{ path: '/audit-events', component: AuditEvents, meta: { admin: true } },
		{ path: '/settings', component: Settings },
		{ path: '/help/:slug?', component: () => import('./views/Help.vue') },
		{ path: '/:pathMatch(.*)*', redirect: '/builds' },
	],
});

// Загружаем пользователя перед входом на защищённые страницы и проверяем роль администратора.
router.beforeEach(async (to) => {
	if (to.path === '/login') return;
	const auth = useAuthStore(pinia);
	try {
		if (!auth.user) await auth.load();
		if (to.meta.admin && auth.user?.role !== 'admin') return '/builds';
	} catch {
		return '/login';
	}
});

const app = createApp(App);
app.onUnmount(initializeTheme());
app.use(pinia);
app.use(router);
app.use(ElementPlus);
app.mount('#app');
