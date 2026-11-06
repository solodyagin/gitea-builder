import { onBeforeUnmount, onMounted } from 'vue';

/** Обновляет справочные данные при выборе сохранённой страницы, не сбрасывая её форму и фильтры. */
export function useWorkspaceActivation(update: () => void | Promise<void>) {
	/** Запускает обновление; обработчик страницы отвечает за отображение ошибки и отмену запроса. */
	function activate() {
		void update();
	}
	onMounted(() => window.addEventListener('builder:activate', activate));
	onBeforeUnmount(() => window.removeEventListener('builder:activate', activate));
}
