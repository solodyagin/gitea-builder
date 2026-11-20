<script setup lang="ts">
	// --- External ---
	import { ref } from 'vue';
	import { useRouter } from 'vue-router';

	// --- Common ---
	import { errorText } from '@/api';

	// --- Stores and composables ---
	import { useAuthStore } from '@/stores/auth';
	import { useDeviceLogin } from '@/composables/device';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	// Composables
	const router = useRouter();
	const auth = useAuthStore();
	const device = useDeviceLogin(async (token) => {
		await auth.completeDeviceLogin(token);
		await router.push('/builds');
	});
	const { enabled: zitadelEnabled, authorization, error: deviceError, busy: deviceBusy } = device;

	// Refs
	const username = ref('');
	const password = ref('');
	const error = ref('');
	const busy = ref(false);

	// Consts
	const appTitle = import.meta.env.VITE_APP_TITLE;

	/** Выполняет вход и переводит пользователя к списку сборок. */
	async function submit() {
		device.cancel();
		busy.value = true;
		error.value = '';
		try {
			await auth.login(username.value, password.value);
			await router.push('/builds');
		} catch (e) {
			error.value = errorText(e);
		} finally {
			busy.value = false;
		}
	}
</script>

<template>
	<div class="login-page">
		<div class="login-intro">
			<div class="brand">
				<img class="brand-mark" src="/favicon.svg" alt="" width="32" height="32" />
				{{ appTitle }}
			</div>
			<div>
				<span class="eyebrow">ОТ КОММИТА ДО ПРОДАКШЕНА</span>
				<h1>Ваш код.<br />Ваша инфраструктура.<br /><span>Всё под контролем.</span></h1>
				<p>Сборка, развёртывание и логи — в одном рабочем пространстве.</p>
			</div>
			<span class="muted">SELF-HOSTED CI/CD</span>
		</div>
		<div class="login-form">
			<span class="eyebrow">ДОБРО ПОЖАЛОВАТЬ</span>
			<h2>Вход в рабочее пространство</h2>
			<p class="muted">Используйте учётную запись Gitea Builder.</p>
			<ElAlert v-if="error" :title="error" type="error" :closable="false" />
			<ElForm label-position="top" @submit.prevent="submit">
				<ElFormItem label="Имя пользователя" for="username">
					<ElInput id="username" v-model="username" autocomplete="username" size="large" required />
				</ElFormItem>
				<ElFormItem label="Пароль" for="password">
					<ElInput id="password" v-model="password" type="password" autocomplete="current-password" show-password size="large" required />
				</ElFormItem>
				<ElTooltip content="Войти" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton native-type="submit" type="primary" size="large" :loading="busy"><AppIcon name="auth" /> Войти</ElButton></ElTooltip
				>
			</ElForm>
			<div v-if="zitadelEnabled" class="device-login">
				<ElTooltip content="Войти через Zitadel" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton :disabled="busy" :loading="deviceBusy && !authorization" @click="device.start"><AppIcon name="auth" /> Войти через Zitadel</ElButton></ElTooltip
				>
				<div v-if="authorization" role="status">
					<p>Откройте Zitadel и подтвердите код:</p>
					<p class="device-code">{{ authorization.user_code }}</p>
					<a :href="authorization.verification_uri_complete || authorization.verification_uri" target="_blank" rel="noopener noreferrer">
						Открыть Zitadel <AppIcon name="external" />
					</a>
					<p class="muted">Ожидаем подтверждения. Введите этот код только для начатого вами входа.</p>
					<ElTooltip content="Отменить вход" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton @click="device.cancel"><AppIcon name="close" /> Отменить вход</ElButton></ElTooltip
					>
				</div>
				<ElAlert v-if="deviceError" :title="deviceError" type="error" :closable="false" />
			</div>
			<p class="hint">Учётная запись администратора создаётся при первом запуске сервера.</p>
		</div>
	</div>
</template>

<style scoped lang="scss">
	.device-login {
		margin-top: 24px;
	}
	.device-code {
		font-size: 24px;
		font-weight: 700;
		letter-spacing: 0.15em;
	}
</style>
