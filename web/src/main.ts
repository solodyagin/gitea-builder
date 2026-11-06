import { createApp } from 'vue';
import { createPinia } from 'pinia';

// Загружаем общие переменные до темы приложения, чтобы ленивые страницы не меняли её цвета.
import 'element-plus/es/components/base/style/css';
import 'element-plus/dist/index.css';
import 'element-plus/theme-chalk/dark/css-vars.css';

import { registerPWA } from '@/pwa';
import App from '@/App.vue';
import router from '@/router';
import { initializeTheme } from '@/composables/theme.ts';
import '@/assets/style.scss';

const pinia = createPinia();

const app = createApp(App);
app.onUnmount(initializeTheme());
app.use(pinia);
app.use(router);
app.mount('#app');

registerPWA();
