import { createApp } from 'vue';
import { createPinia } from 'pinia';

// Загружаем общие переменные до темы приложения, чтобы ленивые страницы не меняли её цвета.
import 'element-plus/es/components/base/style/css';
import 'element-plus/dist/index.css';
import 'element-plus/theme-chalk/dark/css-vars.css';

import App from '@/App.vue';
import router, { navigateLocally } from '@/router';
import { endSession } from '@/api';
import { canonicalPath, initializeWorkspaceBridge, releaseHost, requestHost, workspaceHost } from '@/workspace/bridge';
import { allowUpdateReload, discardChanges, initializeUnsavedGuard } from '@/composables/unsavedChanges';
import { applyWorkspaceTheme, initializeTheme } from '@/composables/theme';
import '@/assets/style.scss';

// Обработчики устанавливаются до начальной проверки авторизации роутером.
const stopBridge = initializeWorkspaceBridge((command) => {
	switch (command.type) {
		case 'navigate':
			void navigateLocally(command.path);
			break;
		case 'activate':
			window.dispatchEvent(new Event('builder:activate'));
			break;
		case 'update-reload':
			allowUpdateReload(command.allowed);
			if (command.allowed) void requestHost({ type: 'update-ready', token: command.token }).catch(() => allowUpdateReload(false));
			break;
		case 'reload':
			location.reload();
			break;
		case 'discard':
			discardChanges();
			break;
		case 'theme':
			applyWorkspaceTheme(command.dark);
			break;
		case 'logout':
			discardChanges();
			endSession();
			// Управляемое окно закрывается после снятия собственной защиты формы.
			if (window.self === window.top && window.location.pathname.startsWith('/x/')) window.close();
			break;
		case 'release':
			releaseHost();
			window.dispatchEvent(new Event('builder:released'));
			break;
	}
});
const stopUnsavedGuard = initializeUnsavedGuard();
const pinia = createPinia();

const app = createApp(App);
app.onUnmount(initializeTheme());
app.onUnmount(stopBridge);
app.onUnmount(stopUnsavedGuard);
app.use(pinia);
app.use(router);

// Окно после F5 родителя становится самостоятельным, если новый родитель его не зарегистрировал.
void router.isReady().then(async () => {
	app.mount('#app');
	if (!workspaceHost()) return;
	try {
		await requestHost({ type: 'ready', path: canonicalPath(router.currentRoute.value.fullPath) }, 2000);
	} catch {
		if (window.self === window.top) {
			releaseHost();
			window.dispatchEvent(new Event('builder:released'));
		}
	}
});
