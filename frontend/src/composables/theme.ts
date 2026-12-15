// --- External ---
import { computed, ref } from 'vue';

// --- Common ---
import { http } from '@/api';

const dark = ref(false);
export const themeSaving = ref(false);
export const themeError = ref('');
let themeUserId: number | null = null;
let userGeneration = 0;

/** Применяет серверную настройку после входа; локальное значение служит только кэшем. */
export function applyUserTheme(user: { id: number; theme?: string } | null) {
	if (themeUserId === user?.id && themeSaving.value) return;
	if (themeUserId !== (user?.id ?? null)) {
		userGeneration++;
		themeSaving.value = false;
		themeError.value = '';
	}
	themeUserId = user?.id ?? null;
	if (user?.theme === 'light' || user?.theme === 'dark') localStorage.setItem('builder_theme', user.theme);
	else localStorage.removeItem('builder_theme');
	initializeTheme();
}

/** Сохраняет выбор на сервере и обновляет кэш только после успешного ответа. */
export async function saveTheme(isDark: boolean) {
	if (themeSaving.value || themeUserId === null) return;
	const generation = userGeneration;
	const previous = dark.value;
	themeSaving.value = true;
	themeError.value = '';
	stopFollowingSystem();
	applyWorkspaceTheme(isDark);
	try {
		await http.put('/me/theme', { theme: isDark ? 'dark' : 'light' });
		if (generation !== userGeneration) return;
		localStorage.setItem('builder_theme', isDark ? 'dark' : 'light');
	} catch {
		if (generation !== userGeneration) return;
		applyWorkspaceTheme(previous);
		initializeTheme();
		themeError.value = 'Не удалось сохранить тему. Повторите переключение.';
	} finally {
		if (generation === userGeneration) themeSaving.value = false;
	}
}
let stopFollowingSystem: () => void = () => undefined;
let disposeTheme: () => void = () => undefined;

/** Обновляет общую тему и класс корневого элемента страницы. */
export function applyWorkspaceTheme(isDark: boolean) {
	dark.value = isDark;
	document.documentElement.classList.toggle('dark', isDark);
}

/** Применяет сохранённую или системную тему и синхронизирует выбор между окнами. */
export function initializeTheme() {
	disposeTheme();
	const preference = window.matchMedia?.('(prefers-color-scheme: dark)');
	/** Следует системной теме, пока пользователь не сделал ручной выбор. */
	function followSystem(event: MediaQueryListEvent) {
		applyWorkspaceTheme(event.matches);
	}
	/** Перечитывает предпочтение без записи в хранилище и повторных событий. */
	function synchronize() {
		stopFollowingSystem();
		stopFollowingSystem = () => undefined;
		const saved = localStorage.getItem('builder_theme');
		if (saved === 'light' || saved === 'dark') {
			applyWorkspaceTheme(saved === 'dark');
			return;
		}
		applyWorkspaceTheme(preference?.matches ?? false);
		preference?.addEventListener('change', followSystem);
		stopFollowingSystem = () => preference?.removeEventListener('change', followSystem);
	}
	/** Принимает ручной выбор из другого документа приложения. */
	function storageChanged(event: StorageEvent) {
		if (event.key === 'builder_theme' || event.key === null) synchronize();
	}
	synchronize();
	window.addEventListener('storage', storageChanged);
	disposeTheme = () => {
		stopFollowingSystem();
		window.removeEventListener('storage', storageChanged);
	};
	return () => disposeTheme();
}

/** Предоставляет текущую тему и сохраняет ручной выбор в профиле пользователя. */
export function useTheme() {
	return computed({
		get: () => dark.value,
		set: (isDark: boolean) => {
			void saveTheme(isDark);
		},
	});
}
