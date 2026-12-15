<script setup lang="ts">
	import { onMounted, onBeforeUnmount, ref } from 'vue';
	import { ElMessage } from 'element-plus';
	import { http, errorText } from '@/api';
	import { useUnsavedChanges } from '@/composables/unsavedChanges';
	import EmailFilters from '@/components/EmailFilters.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import type { PersonalNotificationProfile } from '@/types';
	const profile = ref<PersonalNotificationProfile>({
		email: '',
		pending_email: '',
		enabled: false,
		subscribed: false,
		events: ['build.failed', 'build.recovered'],
		environments: ['', 'staging', 'production'],
	});
	const email = ref('');
	const available = ref(false);
	const loaded = ref(false);
	const busy = ref(false);
	const error = ref('');
	const controller = new AbortController();
	const { markSaved } = useUnsavedChanges(
		() => ({ enabled: profile.value.enabled, subscribed: profile.value.subscribed, events: profile.value.events, environments: profile.value.environments }),
		() => loaded.value
	);
	/** Загружает только собственный профиль; после ухода ответы не меняют состояние. */
	async function load() {
		busy.value = true;
		error.value = '';
		try {
			const { data } = await http.get<{ profile: PersonalNotificationProfile; available: boolean }>('/me/notifications', { signal: controller.signal });
			available.value = data.available;
			if (loaded.value) {
				profile.value.email = data.profile.email;
				profile.value.pending_email = data.profile.pending_email;
			} else {
				profile.value = data.profile;
				email.value = data.profile.pending_email || data.profile.email;
				loaded.value = true;
				markSaved();
			}
		} catch (failure) {
			if (!controller.signal.aborted) error.value = errorText(failure);
		} finally {
			busy.value = false;
		}
	}
	/** Сохраняет выключатель и фильтры, сохраняя проектные исключения. */
	async function save() {
		busy.value = true;
		error.value = '';
		try {
			await http.put('/me/notifications', profile.value, { signal: controller.signal });
			markSaved();
			ElMessage.success('Настройки писем сохранены');
		} catch (failure) {
			if (!controller.signal.aborted) error.value = errorText(failure);
		} finally {
			busy.value = false;
		}
	}
	/** Запрашивает подтверждение нового адреса; старый адрес действует до подтверждения. */
	async function verify() {
		busy.value = true;
		error.value = '';
		try {
			await http.post('/me/email', { email: email.value }, { signal: controller.signal });
			profile.value.pending_email = email.value;
			ElMessage.success('Письмо подтверждения отправлено. Проверьте почту.');
		} catch (failure) {
			if (!controller.signal.aborted) error.value = errorText(failure);
		} finally {
			busy.value = false;
		}
	}
	onMounted(load);
	onBeforeUnmount(() => controller.abort());
</script>
<template>
	<div class="settings-card personal-notifications">
		<h2>Мои почтовые уведомления</h2>
		<ElAlert v-if="error" :title="error" type="error" :closable="false" />
		<p v-if="busy && !loaded" role="status">Загрузка настроек…</p>
		<ElTooltip v-if="error && !loaded" content="Повторить загрузку настроек" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
			><ElButton :disabled="busy" @click="load"><AppIcon name="refresh" /> Повторить загрузку</ElButton></ElTooltip
		>
		<ElAlert v-if="loaded && !available" title="Почта не настроена на сервере. Обратитесь к администратору." type="info" :closable="false" />
		<template v-if="loaded">
			<p>
				Подтверждённый email: <strong>{{ profile.email || 'не указан' }}</strong>
			</p>
			<p v-if="profile.pending_email" class="muted">Ожидает подтверждения: {{ profile.pending_email }}. До подтверждения письма отправляются на прежний адрес.</p>
			<ElForm label-position="top" @submit.prevent="verify">
				<ElFormItem label="Email для уведомлений"><ElInput v-model="email" type="email" autocomplete="email" :disabled="busy || !available" /></ElFormItem>
				<ElTooltip content="Отправить или повторить подтверждение email" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton native-type="submit" :disabled="busy || !available || !email"><AppIcon name="send" /> Подтвердить email</ElButton></ElTooltip
				>
			</ElForm>
			<ElForm label-position="top" @submit.prevent="save">
				<ElFormItem><ElSwitch v-model="profile.enabled" :disabled="busy" aria-label="Разрешить мне письма" active-text="Разрешить мне письма" /></ElFormItem>
				<p class="muted">Выключатель отключает все мои письма. Подписки и исключения сохраняются для повторного включения.</p>
				<ElFormItem><ElSwitch v-model="profile.subscribed" :disabled="busy" aria-label="Все доступные мне проекты" active-text="Все доступные мне проекты" /></ElFormItem>
				<p class="muted">Включает проекты, доступ к которым появится позже. Отдельные настройки проекта полностью заменяют общие фильтры.</p>
				<EmailFilters v-model:events="profile.events" v-model:environments="profile.environments" :disabled="busy" />
				<ElTooltip content="Сохранить настройки писем" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton native-type="submit" type="primary" :disabled="busy || !profile.events.length || !profile.environments.length"
						><AppIcon name="save" /> Сохранить настройки писем</ElButton
					></ElTooltip
				>
			</ElForm>
			<p v-if="!profile.email" class="muted">Письма начнут приходить после подтверждения email и включения подписки.</p>
			<ElTooltip content="Обновить статус email" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton :loading="busy" @click="load"><AppIcon name="refresh" /> Обновить статус</ElButton></ElTooltip
			>
		</template>
		<RouterLink class="help-context" to="/help/notifications">Справка об уведомлениях</RouterLink>
	</div>
</template>
<style scoped lang="scss">
	.personal-notifications {
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.el-form {
		margin-block: 20px;
	}
	.help-context {
		display: block;
		margin-top: 12px;
	}
</style>
