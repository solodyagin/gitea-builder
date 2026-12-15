<script setup lang="ts">
	// --- External ---
	import { computed, onBeforeUnmount, onMounted, ref } from 'vue';

	// --- Common ---
	import { http, errorText } from '@/api';

	// --- Stores and composables ---
	import { useAuthStore } from '@/stores/auth';

	// --- Types ---
	import type { UpdatePublication, UpdatePublicationResponse } from '@/types';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	const props = defineProps<{ projectId: number; hasEnvironments: boolean }>();
	const emit = defineEmits<{ close: [] }>();
	const auth = useAuthStore();
	const endpoint = `/projects/${props.projectId}/update-publication`;
	const controller = new AbortController();
	const settings = ref<UpdatePublication>({
		enabled: false,
		environment: '',
		base_url: '',
		linux_binary: '',
		linux_metadata: '',
		windows_binary: '',
		windows_metadata: '',
		key_id: '',
		public_key: '',
		active_build_id: null,
		last_error: '',
	});
	const loaded = ref(false);
	const links = ref<Record<string, string>>({});
	const busy = ref(false);
	const error = ref('');
	const message = ref('');
	const saved = ref('');
	const payload = computed(() => ({
		enabled: settings.value?.enabled ?? false,
		environment: settings.value?.environment ?? '',
		base_url: settings.value?.base_url ?? '',
		linux_binary: settings.value?.linux_binary ?? '',
		linux_metadata: settings.value?.linux_metadata ?? '',
		windows_binary: settings.value?.windows_binary ?? '',
		windows_metadata: settings.value?.windows_metadata ?? '',
	}));
	const dirty = computed(() => saved.value !== JSON.stringify(payload.value));
	onBeforeUnmount(() => controller.abort());

	/** Выполняет одну операцию и не обновляет состояние закрытого окна. */
	async function run(operation: () => Promise<void>) {
		if (busy.value) return;
		busy.value = true;
		error.value = '';
		message.value = '';
		try {
			await operation();
		} catch (failure) {
			if (!controller.signal.aborted) error.value = errorText(failure);
		} finally {
			if (!controller.signal.aborted) busy.value = false;
		}
	}

	/** Загружает настройки и ссылки, вычисленные сервером из сохранённого HTTPS-префикса. */
	async function reload() {
		const { data } = await http.get<UpdatePublicationResponse>(endpoint, { signal: controller.signal });
		if (controller.signal.aborted) return;
		settings.value = data.settings;
		loaded.value = true;
		links.value = data.links;
		saved.value = JSON.stringify(payload.value);
		if (props.hasEnvironments !== !!data.settings.environment) {
			settings.value.enabled = false;
			settings.value.environment = props.hasEnvironments ? 'staging' : '';
		}
	}

	/** Повторяет загрузку после ошибки. */
	function load() {
		return run(reload);
	}
	onMounted(load);

	/** Сохраняет настройки; новая публикация появится после следующей успешной сборки. */
	function save() {
		return run(async () => {
			await http.put(endpoint, payload.value, { signal: controller.signal });
			if (controller.signal.aborted) return;
			await reload();
			if (!controller.signal.aborted) message.value = 'Настройки сохранены. Ожидается следующая успешная сборка.';
		});
	}

	/** Создаёт ключ после подтверждения сброса публикации и доверия клиентов. */
	function replaceKey() {
		if (!window.confirm('Создать новый ключ? Публикация будет отключена. Установите новый открытый ключ на всех клиентах перед включением обновлений.')) return;
		return run(async () => {
			await http.post(endpoint + '/key', { confirm: true }, { signal: controller.signal });
			if (!controller.signal.aborted) await reload();
		});
	}

	/** Скачивает публичный ключ через общий авторизованный клиент. */
	function downloadKey() {
		return run(async () => {
			const { data } = await http.get<string>(endpoint + '/public-key', { signal: controller.signal, responseType: 'text' });
			if (controller.signal.aborted) return;
			const url = URL.createObjectURL(new Blob([data], { type: 'application/x-pem-file' }));
			const anchor = document.createElement('a');
			anchor.href = url;
			anchor.download = 'release-public.pem';
			anchor.click();
			setTimeout(() => URL.revokeObjectURL(url), 0);
		});
	}

	/** Копирует постоянный адрес манифеста для настройки клиента. */
	function copyLink(url: string) {
		return run(async () => {
			await navigator.clipboard.writeText(url);
			if (!controller.signal.aborted) message.value = 'Ссылка скопирована';
		});
	}
</script>

<template>
	<ElDialog :model-value="true" title="Публикация обновлений" width="min(680px, calc(100vw - 32px))" top="5vh" :close-on-click-modal="false" @close="emit('close')">
		<ElScrollbar max-height="calc(100dvh - 180px)">
			<p class="muted">Linux и Windows публикуются вместе после успешной сборки и проверки. Файлы обновлений будут доступны публично.</p>
			<ElAlert v-if="error" type="error" :title="error" :closable="false" />
			<p v-if="message" role="status">{{ message }}</p>
			<template v-if="!loaded">
				<p v-if="busy" role="status">Загрузка настроек…</p>
				<ElTooltip v-else content="Повторить загрузку" :trigger="['hover', 'focus']" :trigger-keys="[]">
					<ElButton @click="load"><AppIcon name="refresh" /> Повторить</ElButton>
				</ElTooltip>
			</template>
			<template v-else>
				<ElAlert v-if="settings.last_error" type="warning" :title="settings.last_error" :closable="false" />
				<p v-if="settings.active_build_id" role="status">Опубликована сборка №{{ settings.active_build_id }}</p>
				<p v-else role="status">Опубликованных обновлений нет.</p>
				<ElForm label-position="top" :disabled="busy" @submit.prevent="save">
					<ElFormItem><ElCheckbox v-model="settings.enabled" :disabled="!settings.key_id">Включить публикацию обновлений</ElCheckbox></ElFormItem>
					<ElFormItem label="Публичный HTTPS-префикс">
						<ElInput v-model="settings.base_url" placeholder="https://builder.example" :required="settings.enabled" />
					</ElFormItem>
					<ElFormItem v-if="hasEnvironments" label="Окружение">
						<ElSelect v-model="settings.environment"><ElOption label="Staging" value="staging" /><ElOption label="Production" value="production" /></ElSelect>
					</ElFormItem>
					<ElFormItem label="Linux amd64: путь к бинарнику относительно /artifacts"><ElInput v-model="settings.linux_binary" placeholder="linux/application" /></ElFormItem>
					<ElFormItem label="Linux amd64: путь к JSON метаданных"><ElInput v-model="settings.linux_metadata" placeholder="linux/release.json" /></ElFormItem>
					<ElFormItem label="Windows amd64: путь к бинарнику относительно /artifacts"
						><ElInput v-model="settings.windows_binary" placeholder="windows/application.exe"
					/></ElFormItem>
					<ElFormItem label="Windows amd64: путь к JSON метаданных"><ElInput v-model="settings.windows_metadata" placeholder="windows/release.json" /></ElFormItem>
					<p class="muted">Изменение настроек сбрасывает текущую публикацию. Команда сборки и исходники определяют содержимое автоматически подписываемых обновлений.</p>
					<ElTooltip content="Сохранить настройки и дождаться следующей сборки" :trigger="['hover', 'focus']" :trigger-keys="[]">
						<ElButton native-type="submit" type="primary" :disabled="!dirty"><AppIcon name="save" /> Сохранить публикацию</ElButton>
					</ElTooltip>
				</ElForm>
				<h3>Ключ подписи</h3>
				<p v-if="!settings.key_id" class="muted">Администратор должен создать ключ перед включением публикации.</p>
				<ElForm label-position="top">
					<ElFormItem v-if="settings.public_key" label="Открытый ключ"><ElInput :model-value="settings.public_key" type="textarea" :rows="3" readonly /></ElFormItem>
				</ElForm>
				<div class="update-key-actions">
					<ElTooltip v-if="settings.key_id" content="Скачать открытый ключ для клиентов обновлений" :trigger="['hover', 'focus']" :trigger-keys="[]">
						<ElButton :disabled="busy" @click="downloadKey"><AppIcon name="download" /> Скачать открытый ключ</ElButton>
					</ElTooltip>
					<ElTooltip v-if="auth.isAdmin" content="Создать новый ключ и отключить публикацию" :trigger="['hover', 'focus']" :trigger-keys="[]">
						<ElButton :disabled="busy || dirty" :type="settings.key_id ? 'danger' : 'primary'" @click="replaceKey"
							><AppIcon name="key" /> {{ settings.key_id ? 'Заменить ключ' : 'Создать ключ' }}</ElButton
						>
					</ElTooltip>
				</div>
				<h3>Постоянные ссылки</h3>
				<p class="muted">Укажите адрес манифеста нужной платформы в настройках клиента. До первой успешной публикации ссылка отвечает 404.</p>
				<ElForm label-position="top">
					<ElFormItem v-for="(url, platform) in links" :key="platform" :label="String(platform)">
						<ElInput :model-value="url" readonly>
							<template #append>
								<ElTooltip content="Скопировать адрес манифеста" :trigger="['hover', 'focus']" :trigger-keys="[]">
									<ElButton :disabled="busy" :aria-label="`Скопировать ссылку ${platform}`" @click="copyLink(url)"><AppIcon name="copy" /></ElButton>
								</ElTooltip>
							</template>
						</ElInput>
					</ElFormItem>
				</ElForm>
			</template>
		</ElScrollbar>
	</ElDialog>
</template>

<style scoped lang="scss">
	.update-key-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		margin-bottom: 12px;
	}
</style>
