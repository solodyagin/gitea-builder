<script setup lang="ts">
	import { ref } from 'vue';
	import { useRouter } from 'vue-router';
	import { http, errorText } from '../api';
	import { useAuthStore } from '../stores/auth';
	import DeployServers from '../components/DeployServers.vue';
	import StorageSettings from '../components/StorageSettings.vue';

	const auth = useAuthStore();
	const dark = ref(localStorage.getItem('gb_theme') !== 'light');
	const current = ref('');
	const password = ref('');
	const error = ref('');
	const busy = ref(false);
	const router = useRouter();

	/** Применяет выбранную тему и сохраняет её в браузере. */
	function theme() {
		document.documentElement.classList.toggle('dark', dark.value);
		localStorage.setItem('gb_theme', dark.value ? 'dark' : 'light');
	}

	/** Меняет пароль и переводит пользователя на вход после отзыва сессий. */
	async function save() {
		busy.value = true;
		try {
			await http.post('/me/password', {
				current_password: current.value,
				new_password: password.value,
			});
			localStorage.removeItem('gb_access');
			await router.push('/login');
		} catch (e) {
			error.value = errorText(e);
		} finally {
			busy.value = false;
		}
	}
</script>

<template>
	<section class="page">
		<div class="eyebrow">WORKSPACE / ПРЕДПОЧТЕНИЯ</div>
		<h1>Настройки</h1>
		<DeployServers v-if="auth.isAdmin" />
		<StorageSettings v-if="auth.isAdmin" />
		<div class="settings-card">
			<h2>Внешний вид</h2>
			<ElSwitch
				v-model="dark"
				active-text="Тёмная тема"
				@change="theme"
			/>
		</div>
		<div class="settings-card">
			<h2>Смена пароля</h2>
			<p class="muted">После смены пароля все сеансы будут завершены.</p>
			<ElAlert
				v-if="error"
				:title="error"
				type="error"
			/>
			<form @submit.prevent="save">
				<label>Текущий пароль</label
				><ElInput
					v-model="current"
					type="password"
					show-password
					autocomplete="current-password"
				/><label>Новый пароль (не менее 12 символов)</label
				><ElInput
					v-model="password"
					type="password"
					show-password
					autocomplete="new-password"
					minlength="12"
				/><ElButton
					native-type="submit"
					type="primary"
					:loading="busy"
					>Сменить пароль</ElButton
				>
			</form>
		</div>
		<div class="settings-card">
			<h2>Уведомления</h2>
			<RouterLink
				class="help-context"
				to="/help/notifications"
				>Настройка SMTP и webhook-уведомлений</RouterLink
			>
			<p class="muted">Администратор задаёт SMTP и webhook-каналы в конфигурации сервера. Подписки на события находятся в разделе «Уведомления» каждого проекта.</p>
		</div>
	</section>
</template>
