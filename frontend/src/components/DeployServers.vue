<script setup lang="ts">
	// --- External ---
	import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
	import { ElMessage } from 'element-plus';

	// --- Common ---
	import { confirmation } from '@/confirmation';
	import { http, errorText } from '@/api';

	// --- Types ---
	import type { DeployServer } from '@/types';

	// --- Stores and composables ---
	import { useWorkspaceActivation } from '@/composables/workspaceActivation';
	import { useUnsavedChanges } from '@/composables/unsavedChanges';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	const servers = ref<DeployServer[]>([]);
	const dialog = ref(false);
	const busy = ref(false);
	const error = ref('');
	const editing = ref<number | null>(null);
	const clearToken = ref(false);

	const checking = ref<string | null>(null);
	let checkController: AbortController | undefined;
	let loadController: AbortController | undefined;
	onBeforeUnmount(() => {
		loadController?.abort();
		cancelCheck();
	});

	/** Создаёт начальные настройки SSH- или S3-сервера без секретов. */
	const defaults = () => ({
		name: '',
		description: '',
		kind: 'ssh' as 'ssh' | 's3',
		s3_bucket: '',
		s3_region: 'us-east-1',
		s3_endpoint: '',
		s3_path_style: false,
		s3_access_key: '',
		s3_secret_key: '',
		s3_session_token: '',
		host: '',
		port: 22,
		user: 'deploy',
		ssh_key: '',
		host_key: '',
		allow_personal_projects: false,
	});
	const form = ref(defaults());
	const { beforeClose } = useUnsavedChanges(
		() => ({ form: form.value, clearToken: clearToken.value }),
		() => dialog.value
	);

	/** Отменяет проверку и исключает обработку её запоздавшего результата. */
	function cancelCheck() {
		checkController?.abort();
		checkController = undefined;
		checking.value = null;
	}

	watch(
		() => [dialog.value, form.value.kind, form.value.host, form.value.port, form.value.user, form.value.ssh_key, form.value.host_key],
		() => {
			if (checking.value === 'form') cancelCheck();
		},
		{ flush: 'sync' }
	);

	/** Проверяет текущие SSH-параметры формы или сохранённый сервер без сохранения. */
	async function testConnection(server?: DeployServer) {
		if (checking.value !== null || busy.value) return;
		const controller = new AbortController();
		checkController = controller;
		checking.value = server ? String(server.id) : 'form';
		const serverID = server?.id ?? editing.value;
		const data = server
			? {}
			: {
					host: form.value.host,
					port: form.value.port,
					user: form.value.user,
					ssh_key: form.value.ssh_key,
					host_key: form.value.host_key,
				};
		try {
			await http.post(serverID ? `/deploy-servers/${serverID}/test` : '/deploy-servers/test', data, { signal: controller.signal });
			if (checkController === controller && !controller.signal.aborted) ElMessage.success('SSH-соединение установлено');
		} catch (failure) {
			if (checkController === controller && !controller.signal.aborted) ElMessage.error(errorText(failure));
		} finally {
			if (checkController === controller) {
				checking.value = null;
				checkController = undefined;
			}
		}
	}

	/** Загружает доступные серверы деплоя. */
	async function load() {
		loadController?.abort();
		loadController = new AbortController();
		const { signal } = loadController;
		try {
			const response = await http.get('/deploy-servers', { signal });
			if (!signal.aborted) {
				servers.value = response.data.items;
				error.value = '';
			}
		} catch (failure) {
			if (!signal.aborted) error.value = errorText(failure);
		}
	}

	/** Открывает форму сервера, оставляя поля сохранённых секретов пустыми. */
	function edit(s?: DeployServer) {
		cancelCheck();
		clearToken.value = false;
		editing.value = s?.id ?? null;
		form.value = s
			? {
					...defaults(),
					kind: s.kind || 'ssh',
					s3_bucket: s.s3_bucket,
					s3_region: s.s3_region || 'us-east-1',
					s3_endpoint: s.s3_endpoint,
					s3_path_style: s.s3_path_style,
					name: s.name,
					description: s.description,
					host: s.host,
					port: s.port,
					user: s.user,
					ssh_key: '',
					host_key: s.host_key,
					allow_personal_projects: s.allow_personal_projects,
				}
			: defaults();
		error.value = '';
		dialog.value = true;
	}

	/** Сохраняет сервер и очищает секреты формы после успешного запроса. */
	async function save() {
		cancelCheck();
		busy.value = true;
		try {
			const data = {
				...form.value,
				s3_session_token: form.value.s3_session_token || (clearToken.value ? '' : undefined),
			};
			if (editing.value) await http.patch(`/deploy-servers/${editing.value}`, data);
			else await http.post('/deploy-servers', data);
			form.value.ssh_key = '';
			form.value.s3_access_key = '';
			form.value.s3_secret_key = '';
			form.value.s3_session_token = '';
			dialog.value = false;
			await load();
			ElMessage.success('Сервер сохранён');
		} catch (e) {
			error.value = errorText(e);
		} finally {
			busy.value = false;
		}
	}

	/** Удаляет сервер после подтверждения и обновляет каталог. */
	async function remove(s: DeployServer) {
		try {
			await confirmation.confirm(`Удалить сервер «${s.name}»?`, 'Удаление сервера', {
				type: 'warning',
			});
			await http.delete(`/deploy-servers/${s.id}`);
			await load();
		} catch (e) {
			if (e !== 'cancel' && e !== 'close') ElMessage.error(errorText(e));
		}
	}

	useWorkspaceActivation(load);
	onMounted(load);
</script>

<template>
	<div class="settings-card" style="max-width: 100%">
		<h2>Серверы для деплоя</h2>
		<p class="muted">Назначения SSH и S3. Путь или префикс объектов задаётся в проекте.</p>
		<ElTooltip content="Добавить назначение" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
			><ElButton type="primary" @click="edit()"><AppIcon name="plus" /> Добавить назначение</ElButton></ElTooltip
		>
		<ElAlert v-if="error && !dialog" :title="error" type="error" />
		<ElTable :data="servers" style="width: 100%; margin-top: 16px">
			<ElTableColumn prop="name" label="Название" min-width="160"
				><template #default="{ row }"><AppIcon :name="row.kind === 's3' ? 'cloud' : 'server'" /> {{ row.name }}</template></ElTableColumn
			>
			<ElTableColumn label="Описание" min-width="220">
				<template #default="{ row }"
					><span class="server-description">{{ row.description || '—' }}</span></template
				>
			</ElTableColumn>
			<ElTableColumn label="Подключение" min-width="220">
				<template #default="{ row }">{{ row.kind === 's3' ? `s3://${row.s3_bucket} (${row.s3_region})` : `${row.user}@${row.host}:${row.port}` }}</template>
			</ElTableColumn>
			<ElTableColumn label="Доступ" min-width="170">
				<template #default="{ row }">{{ row.allow_personal_projects ? 'Общие и личные проекты' : 'Общие проекты' }}</template>
			</ElTableColumn>
			<!-- @vue-generic {DeployServer} -->
			<ElTableColumn label="Действия" width="180">
				<template #default="{ row }">
					<div class="actions">
						<ElTooltip :trigger="['hover', 'focus']" :trigger-keys="[]" v-if="row.kind !== 's3'" content="Проверить соединение">
							<ElButton aria-label="Проверить соединение" :loading="checking === String(row.id)" :disabled="checking !== null" @click="testConnection(row)"
								><AppIcon name="plug"
							/></ElButton>
						</ElTooltip>
						<ElTooltip :trigger="['hover', 'focus']" :trigger-keys="[]" content="Изменить"
							><ElButton aria-label="Изменить" @click="edit(row)"><AppIcon name="edit" /></ElButton
						></ElTooltip>
						<ElTooltip :trigger="['hover', 'focus']" :trigger-keys="[]" content="Удалить"
							><ElButton type="danger" text aria-label="Удалить" @click="remove(row)"><AppIcon name="trash" /></ElButton
						></ElTooltip>
					</div>
				</template>
			</ElTableColumn>
		</ElTable>
	</div>

	<ElDialog :before-close="beforeClose" v-model="dialog" :title="editing ? 'Настройки назначения' : 'Новое назначение'" width="640px" @closed="form = defaults()">
		<ElAlert v-if="error" :title="error" type="error" />

		<ElForm label-position="top" class="project-form" @submit.prevent="save">
			<ElFormItem label="Название сервера">
				<ElInput v-model="form.name" required maxlength="100" />
			</ElFormItem>

			<ElFormItem label="Описание">
				<ElInput v-model="form.description" type="textarea" :rows="3" />
			</ElFormItem>

			<ElFormItem label="Тип">
				<ElSelect v-model="form.kind" :disabled="editing !== null">
					<ElOption label="SSH" value="ssh" />
					<ElOption label="S3" value="s3" />
				</ElSelect>
			</ElFormItem>

			<template v-if="form.kind === 's3'">
				<ElFormItem label="Bucket"><ElInput v-model="form.s3_bucket" required /></ElFormItem>
				<ElFormItem label="Region"><ElInput v-model="form.s3_region" required /></ElFormItem>
				<ElFormItem label="Endpoint (пусто — AWS S3)"><ElInput v-model="form.s3_endpoint" placeholder="https://s3.example.org" /></ElFormItem>
				<ElCheckbox v-model="form.s3_path_style">Path-style адресация (MinIO и совместимые хранилища)</ElCheckbox>
				<ElFormItem label="Access key ID"><ElInput v-model="form.s3_access_key" type="password" show-password :required="!editing" autocomplete="off" /></ElFormItem>
				<ElFormItem label="Secret access key"><ElInput v-model="form.s3_secret_key" type="password" show-password :required="!editing" autocomplete="off" /></ElFormItem>
				<ElFormItem label="Session token (необязательно)"><ElInput v-model="form.s3_session_token" type="password" show-password autocomplete="off" /></ElFormItem>
				<ElCheckbox v-if="editing" v-model="clearToken">Удалить сохранённый session token</ElCheckbox>
				<p class="muted">Ключи хранятся зашифрованными и не возвращаются API. Пустые поля сохраняют текущие значения. Нужен доступ s3:PutObject к выбранному bucket и префиксу.</p>
			</template>

			<template v-else>
				<ElRow :gutter="16">
					<ElCol :xs="24" :sm="12">
						<ElFormItem label="SSH host">
							<ElInput v-model="form.host" placeholder="app.example.org" required />
						</ElFormItem>
					</ElCol>
					<ElCol :xs="24" :sm="12">
						<ElFormItem label="SSH port">
							<ElInputNumber v-model="form.port" :min="1" :max="65535" />
						</ElFormItem>
					</ElCol>
				</ElRow>

				<ElFormItem label="SSH user">
					<ElInput v-model="form.user" required />
				</ElFormItem>

				<ElFormItem :label="`Приватный SSH-ключ ${editing ? '(пусто — сохранить текущий)' : '(обязательно)'}`">
					<ElInput v-model="form.ssh_key" type="textarea" :rows="5" :required="!editing" autocomplete="off" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" />
					<p class="muted">Ed25519 или RSA от 4096 бит, без парольной фразы. Ключ хранится зашифрованным и не возвращается при чтении.</p>
				</ElFormItem>

				<ElFormItem label="Публичный host key сервера">
					<ElInput v-model="form.host_key" type="textarea" :rows="2" placeholder="ssh-ed25519 AAAA…" />
					<p class="muted">
						Укажите проверенный ключ сервера в формате OpenSSH (тип и base64). Если поле пустое, используется общий known_hosts. Проверка подлинности сервера обязательна.
						<RouterLink class="help-context" to="/help/deploy-host#проверка-подлинности-сервера" target="_blank" rel="noopener noreferrer">
							Как проверить host key <AppIcon name="external" />
						</RouterLink>
					</p>
				</ElFormItem>
			</template>

			<ElCheckbox v-model="form.allow_personal_projects">Разрешить использование в личных проектах</ElCheckbox>

			<p class="muted">
				Это разрешает владельцам личных проектов выполнять деплой с учётными данными этого сервера. По умолчанию сервер доступен только для назначения администратором в общих
				проектах.
			</p>

			<div class="actions deploy-server-form-actions">
				<ElTooltip v-if="form.kind === 'ssh'" content="Проверить соединение" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton :loading="checking === 'form'" :disabled="checking !== null || busy" @click="testConnection()"
						><AppIcon name="plug" /> Проверить соединение</ElButton
					></ElTooltip
				>
				<ElTooltip content="Сохранить сервер" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton native-type="submit" type="primary" :loading="busy"><AppIcon name="save" /> Сохранить сервер</ElButton></ElTooltip
				>
			</div>
		</ElForm>
	</ElDialog>
</template>

<style scoped lang="scss">
	.server-description {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	.deploy-server-form-actions {
		flex-wrap: wrap;
		gap: 12px;

		.el-button + .el-button {
			margin-left: 0;
		}
	}
</style>
