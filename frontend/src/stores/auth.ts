// --- External ---
import { defineStore } from 'pinia';
import { ref, computed } from 'vue';

// --- Common ---
import { http, refreshToken, endSession } from '@/api';

// --- Types ---
import type { User, Project, Build } from '@/types';

// --- Stores and composables ---
import { applyUserTheme } from '@/composables/theme';

/** Хранит текущего пользователя и доступные ему действия в интерфейсе. */
export const useAuthStore = defineStore('auth', () => {
	const user = ref<User | null>(null);
	const isAdmin = computed(() => user.value?.role === 'admin');
	const canCreateProjects = computed(() => isAdmin.value || user.value?.role === 'developer');

	/** Проверяет возможность управления проектом для отображения действий. */
	function canManage(p: Project) {
		return isAdmin.value || (p.owner_id != null && p.owner_id === user.value?.id);
	}

	/** Проверяет возможность запуска сборки с учётом владельца и роли. */
	function canRun(p: Project) {
		return canManage(p) || (p.owner_id == null && user.value?.role === 'developer');
	}

	/** Проверяет доступность отмены или остановки сборки в её текущем состоянии. */
	function canCancel(b: Build) {
		if (!['pending', 'running'].includes(b.status)) return false;
		if (canManage(b.project)) return true;
		if (b.environment === 'production' || b.project.owner_id != null) return false;
		return user.value?.role === 'developer';
	}

	/** Загружает пользователя, обновляя токен при его отсутствии. */
	async function load() {
		if (!localStorage.getItem('gb_access')) await refreshToken();
		user.value = (await http.get('/me')).data;
		applyUserTheme(user.value);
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
			endSession();
			user.value = null;
			applyUserTheme(null);
		}
	}

	return { user, isAdmin, canCreateProjects, canManage, canRun, canCancel, load, login, logout, completeDeviceLogin };
});
