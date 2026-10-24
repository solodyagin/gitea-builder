import { defineStore } from 'pinia';
import { ref, computed } from 'vue';
import { http, refreshToken } from '../api';
import type { User, Project, Build } from '../types';

/** Хранит текущего пользователя и доступные ему действия в интерфейсе. */
export const useAuthStore = defineStore('auth', () => {
	const user = ref<User | null>(null);
	const isAdmin = computed(() => user.value?.role === 'admin');
	const canCreateProjects = computed(() => isAdmin.value || !!user.value?.can_create_projects);

	/** Проверяет возможность управления проектом для отображения действий. */
	function canManage(p: Project) {
		return isAdmin.value || (p.owner_id != null && p.owner_id === user.value?.id);
	}

	/** Проверяет возможность запуска сборки с учётом владельца и роли. */
	function canRun(p: Project) {
		return canManage(p) || (p.owner_id == null && user.value?.role === 'operator');
	}

	/** Проверяет доступность отмены или остановки сборки в её текущем состоянии. */
	function canCancel(b: Build) {
		if (!['pending', 'running'].includes(b.status)) return false;
		if (canManage(b.project)) return true;
		if (b.environment === 'production' || b.project.owner_id != null) return false;
		return user.value?.role === 'operator' || (b.status === 'pending' ? !!user.value?.can_cancel_shared_tasks : !!user.value?.can_stop_shared_builds);
	}

	/** Загружает пользователя, обновляя токен при его отсутствии. */
	async function load() {
		if (!localStorage.getItem('gb_access')) await refreshToken();
		user.value = (await http.get('/me')).data;
	}

	/** Сохраняет локальный токен после подтверждения Zitadel и загружает права пользователя. */
	async function completeDeviceLogin(token: string) {
		localStorage.setItem('gb_access', token);
		await load();
	}

	/** Создаёт сессию, сохраняет access-токен и загружает пользователя. */
	async function login(username: string, password: string) {
		const r = await http.post('/auth/login', { username, password });
		localStorage.setItem('gb_access', r.data.access_token);
		await load();
	}

	/** Отзывает сессию и очищает локальные данные даже при ошибке запроса. */
	async function logout() {
		try {
			await http.post('/auth/logout');
		} finally {
			localStorage.removeItem('gb_access');
			user.value = null;
		}
	}

	return { user, isAdmin, canCreateProjects, canManage, canRun, canCancel, load, login, logout, completeDeviceLogin };
});
