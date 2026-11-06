<script setup lang="ts">
	import { ref } from 'vue';
	import { useRouter } from 'vue-router';
	import { http, errorText, endSession } from '@/api';
	import { useAuthStore } from '@/stores/auth';
	import { useTheme } from '@/composables/theme';
	import { useUnsavedChanges } from '@/composables/unsavedChanges';
	import DeployServers from '@/components/DeployServers.vue';
	import StorageSettings from '@/components/StorageSettings.vue';

	const auth = useAuthStore();
	const dark = useTheme();
	const current = ref('');
	const password = ref('');
	const error = ref('');
	const busy = ref(false);
	useUnsavedChanges(() => ({ current: current.value, password: password.value }));
	const router = useRouter();

	/** Меняет пароль и переводит пользователя на вход после отзыва сессий. */
	async function save() {
		busy.value = true;
		try {
			await http.post('/me/password', {
				current_password: current.value,
				new_password: password.value,
			});
			endSession();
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
			<ElSwitch v-model="dark" aria-label="Тёмная тема" active-text="Тёмная тема" />
		</div>

		<div v-if="!auth.user?.zitadel_subject" class="settings-card">
			<h2>Смена пароля</h2>
			<p class="muted">После смены пароля все сеансы будут завершены.</p>
			<ElAlert v-if="error" :title="error" type="error" />
			<ElForm label-position="top" @submit.prevent="save">
				<ElFormItem label="Текущий пароль">
					<ElInput v-model="current" type="password" show-password autocomplete="current-password" />
				</ElFormItem>
				<ElFormItem label="Новый пароль (не менее 12 символов)">
					<ElInput v-model="password" type="password" show-password autocomplete="new-password" minlength="12" />
				</ElFormItem>
				<ElButton native-type="submit" type="primary" :loading="busy"> Сменить пароль </ElButton>
			</ElForm>
		</div>

		<div v-else class="settings-card">
			<h2>Вход через Zitadel</h2>
			<p class="muted">Пароль управляется вашим провайдером. Для перехода на локальный вход обратитесь к администратору Gitea Builder.</p>
		</div>
		<div class="settings-card">
			<h2>Уведомления</h2>
			<RouterLink class="help-context" to="/help/notifications">Настройка SMTP и webhook-уведомлений</RouterLink>
			<p class="muted">Администратор задаёт SMTP и webhook-каналы в конфигурации сервера. Подписки на события находятся в разделе «Уведомления» каждого проекта.</p>
		</div>
	</section>
</template>
