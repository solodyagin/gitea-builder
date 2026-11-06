import { computed, ref } from 'vue';

const dark = ref(false);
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
	return disposeTheme;
}

/** Предоставляет текущую тему; ручной выбор сохраняется и отключает системную подписку. */
export function useTheme() {
	return computed({
		get: () => dark.value,
		set: (isDark: boolean) => {
			stopFollowingSystem();
			applyWorkspaceTheme(isDark);
			localStorage.setItem('builder_theme', isDark ? 'dark' : 'light');
		},
	});
}
