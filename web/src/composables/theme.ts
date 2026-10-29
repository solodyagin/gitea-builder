import { computed, ref } from 'vue';

const dark = ref(false);
let stopFollowingSystem: () => void = () => undefined;

/** Обновляет общую тему и класс корневого элемента страницы. */
function applyTheme(isDark: boolean) {
	dark.value = isDark;
	document.documentElement.classList.toggle('dark', isDark);
}

/** Применяет сохранённую или системную тему до монтирования; возвращает очистку подписки. */
export function initializeTheme() {
	stopFollowingSystem();
	const saved = localStorage.getItem('builder_theme');
	if (saved === 'light' || saved === 'dark') {
		applyTheme(saved === 'dark');
		return stopFollowingSystem;
	}
	const preference = window.matchMedia?.('(prefers-color-scheme: dark)');
	applyTheme(preference?.matches ?? false);
	if (!preference) return stopFollowingSystem;

	/** Следует системной теме, пока пользователь не сделал ручной выбор. */
	function followSystem(event: MediaQueryListEvent) {
		applyTheme(event.matches);
	}

	preference.addEventListener('change', followSystem);
	stopFollowingSystem = () => preference.removeEventListener('change', followSystem);
	return stopFollowingSystem;
}

/** Предоставляет текущую тему; ручной выбор сохраняется и отключает системную подписку. */
export function useTheme() {
	return computed({
		get: () => dark.value,
		set: (isDark: boolean) => {
			stopFollowingSystem();
			applyTheme(isDark);
			localStorage.setItem('builder_theme', isDark ? 'dark' : 'light');
		},
	});
}
