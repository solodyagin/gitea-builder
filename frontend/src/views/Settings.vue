<script setup lang="ts">
	// --- External ---
	import { ref } from 'vue';
	import { useRouter } from 'vue-router';

	// --- Common ---
	import { http, errorText, endSession } from '@/api';

	// --- Stores and composables ---
	import { useAuthStore } from '@/stores/auth';
	import { useTheme, themeSaving, themeError } from '@/composables/theme';
	import { useUnsavedChanges } from '@/composables/unsavedChanges';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';
	import PersonalNotifications from '@/components/PersonalNotifications.vue';
	import PageLayout from '@/components/PageLayout.vue';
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
	<PageLayout>
		<template #header>
			<div class="eyebrow">WORKSPACE / ПРЕДПОЧТЕНИЯ</div>
			<h1>Настройки</h1>
		</template>

		<div class="settings-grid">
			<div v-if="auth.isAdmin" class="deploy-servers-panel">
				<DeployServers />
			</div>

			<div class="settings-column">
				<StorageSettings v-if="auth.isAdmin" />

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
						<ElTooltip content="Сменить пароль" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
							><ElButton native-type="submit" type="primary" :loading="busy"><AppIcon name="key" /> Сменить пароль </ElButton></ElTooltip
						>
					</ElForm>
				</div>

				<div v-else class="settings-card">
					<h2>Вход через Zitadel</h2>
					<p class="muted">Пароль управляется вашим провайдером. Для перехода на локальный вход обратитесь к администратору Gitea Builder.</p>
				</div>
			</div>
			<div class="settings-column">
				<div class="settings-card">
					<h2>Внешний вид</h2>
					<ElAlert v-if="themeError" :title="themeError" type="error" :closable="false" />
					<ElSwitch :disabled="themeSaving" v-model="dark" aria-label="Тёмная тема" active-text="Тёмная тема" />
				</div>
				<PersonalNotifications />
			</div>
		</div>
	</PageLayout>
</template>

<style scoped lang="scss">
	.settings-grid {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 22px;
		align-items: start;
		margin-top: 22px;
	}
	.settings-column {
		display: flex;
		flex-direction: column;
		gap: 22px;
		min-width: 0;
	}
	.settings-grid :deep(.settings-card) {
		min-width: 0;
		max-width: none;
		margin-top: 0;
	}
	.deploy-servers-panel {
		grid-column: 1 / -1;
		min-width: 0;
	}
	@media (max-width: 1100px) {
		.settings-grid {
			grid-template-columns: minmax(0, 1fr);
		}
	}
</style>
