/** Регистрирует автономный экран; отказ поддержки или регистрации не блокирует приложение. */
export function registerPWA() {
	if (!import.meta.env.PROD || !('serviceWorker' in navigator)) return;
	void navigator.serviceWorker.register('/sw.js', { scope: '/', updateViaCache: 'none' }).catch(() => {
		// PWA необязательна: интерфейс продолжает работать как обычный сайт.
	});
}
