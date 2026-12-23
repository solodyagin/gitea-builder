<script setup lang="ts">
	// --- External ---
	import { computed, onBeforeUnmount, onMounted, ref } from 'vue';

	// --- Common ---
	import { http, errorText } from '@/api';

	// --- Types ---
	import type { ArtifactPublication } from '@/types';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	const props = defineProps<{ projectId: number; hasEnvironments: boolean }>();
	const emit = defineEmits<{ close: [] }>();
	const endpoint = `/projects/${props.projectId}/publication`;
	const url = new URL(http.getUri({ url: `/projects/${props.projectId}/artifacts/latest` }), window.location.origin).href;
	const controller = new AbortController();
	const { signal } = controller;
	const settings = ref<ArtifactPublication>();
	const saved = ref('');
	const token = ref('');
	const busy = ref(false);
	const error = ref('');
	const message = ref('');
	const payload = computed(() => ({
		enabled: settings.value?.enabled ?? false,
		path: settings.value?.path ?? '',
		environment: settings.value?.environment ?? '',
	}));
	const dirty = computed(() => saved.value !== JSON.stringify(payload.value));

	onBeforeUnmount(() => controller.abort());

	/** Выполняет только одну операцию и игнорирует результат закрытого диалога. */
	async function run(operation: () => Promise<void>) {
		if (busy.value) return;
		busy.value = true;
		error.value = '';
		message.value = '';
		try {
			await operation();
		} catch (failure) {
			if (!signal.aborted) error.value = errorText(failure);
		} finally {
			if (!signal.aborted) busy.value = false;
		}
	}

	/** Загружает настройки для сохранённого режима окружений проекта. */
	function load() {
		return run(async () => {
			const { data } = await http.get<ArtifactPublication>(endpoint, { signal });
			if (signal.aborted) return;
			settings.value = data;
			saved.value = JSON.stringify(payload.value);
			if (props.hasEnvironments !== !!data.environment) {
				settings.value.enabled = false;
				settings.value.environment = props.hasEnvironments ? 'staging' : '';
			}
		});
	}
	onMounted(load);

	/** Сохраняет параметры отдельно от основной формы и управления токеном. */
	function save() {
		return run(async () => {
			await http.put(endpoint, payload.value, { signal });
			if (signal.aborted) return;
			saved.value = JSON.stringify(payload.value);
			message.value = 'Настройки публикации сохранены';
		});
	}

	/** Заменяет или отзывает токен после подтверждения потери доступа по старому токену. */
	function changeToken(revoke: boolean) {
		const current = settings.value;
		if (!current) return;
		if (current.has_token && !window.confirm(revoke ? 'Отозвать токен скачивания?' : 'Выпустить новый токен? Старый сразу перестанет работать.')) return;
		return run(async () => {
			token.value = '';
			if (revoke) {
				await http.delete(endpoint + '/token', { signal });
				if (signal.aborted) return;
				current.has_token = false;
				message.value = 'Токен отозван';
			} else {
				const { data } = await http.post<{ token: string }>(endpoint + '/token', null, { signal });
				if (signal.aborted) return;
				current.has_token = true;
				token.value = data.token;
			}
		});
	}

	/** Копирует в буфер только адрес, без данных авторизации. */
	function copyLink() {
		return run(async () => {
			await navigator.clipboard.writeText(url);
			if (!signal.aborted) message.value = 'Ссылка скопирована';
		});
	}
</script>

<template>
	<ElDialog :model-value="true" title="Публикация артефакта" width="min(560px, calc(100vw - 32px))" :close-on-click-modal="false" @close="emit('close')">
		<p class="muted">Настройки действуют сразу после сохранения публикации. Ссылка ведёт на файл последней успешной сборки.</p>
		<ElAlert v-if="error" type="error" :title="error" :closable="false" />
		<p v-if="message" role="status">{{ message }}</p>
		<template v-if="!settings">
			<p v-if="busy" role="status">Загрузка настроек…</p>
			<ElTooltip placement="top" :offset="8" v-else content="Повторить загрузку" :trigger="['hover', 'focus']" :trigger-keys="[]"
				><ElButton @click="load"><AppIcon name="refresh" /> Повторить</ElButton></ElTooltip
			>
		</template>
		<ElForm v-else label-position="top" :disabled="busy" @submit.prevent="save">
			<ElFormItem><ElCheckbox v-model="settings.enabled">Включить публикацию</ElCheckbox></ElFormItem>
			<ElFormItem label="Путь к файлу относительно /artifacts">
				<ElInput v-model="settings.path" placeholder="dist/app" :required="settings.enabled" />
			</ElFormItem>
			<ElFormItem v-if="hasEnvironments" label="Окружение">
				<ElSelect v-model="settings.environment"><ElOption label="Staging" value="staging" /><ElOption label="Production" value="production" /></ElSelect>
			</ElFormItem>
			<ElFormItem>
				<ElTooltip placement="top" :offset="8" content="Сохранить отдельно от настроек проекта" :trigger="['hover', 'focus']" :trigger-keys="[]"
					><ElButton native-type="submit" type="primary" :disabled="!dirty || (settings.enabled && !settings.path)"
						><AppIcon name="save" /> Сохранить публикацию</ElButton
					></ElTooltip
				>
			</ElFormItem>
			<ElFormItem label="Постоянная ссылка">
				<ElInput :model-value="url" readonly>
					<template #append
						><ElTooltip placement="top" :offset="8" content="Скопировать ссылку" :trigger="['hover', 'focus']" :trigger-keys="[]"
							><ElButton aria-label="Скопировать ссылку" @click="copyLink"><AppIcon name="copy" /></ElButton></ElTooltip
					></template>
				</ElInput>
			</ElFormItem>
			<p class="muted">Для скачивания включите публикацию и передайте токен в заголовке <code>Authorization: Bearer &lt;токен&gt;</code>.</p>
			<div class="token-actions">
				<ElTooltip placement="top" :offset="8" content="Выпустить токен для сохранённой публикации" :trigger="['hover', 'focus']" :trigger-keys="[]"
					><ElButton :disabled="dirty || !settings.enabled" @click="changeToken(false)"
						><AppIcon name="key" /> {{ settings.has_token ? 'Перевыпустить токен' : 'Выпустить токен' }}</ElButton
					></ElTooltip
				>
				<ElTooltip placement="top" :offset="8" v-if="settings.has_token" content="Отключить доступ по токену" :trigger="['hover', 'focus']" :trigger-keys="[]"
					><ElButton type="danger" plain @click="changeToken(true)"><AppIcon name="trash" /> Отозвать токен</ElButton></ElTooltip
				>
			</div>
			<ElFormItem v-if="token" label="Сохраните токен до закрытия окна. Повторно увидеть его нельзя."
				><ElInput :model-value="token" type="password" show-password readonly autocomplete="off"
			/></ElFormItem>
		</ElForm>
	</ElDialog>
</template>
<style scoped lang="scss">
	.token-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		margin-bottom: 12px;
		.el-button {
			margin: 0;
		}
	}
</style>
