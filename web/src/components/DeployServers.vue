<script setup lang="ts">
	import { onBeforeUnmount, onMounted, ref } from 'vue';
	import { ElMessage, ElMessageBox } from 'element-plus';
	import { http, errorText } from '@/api';
	import { useWorkspaceActivation } from '@/composables/workspaceActivation';
	import type { DeployServer } from '@/types';
	import AppIcon from '@/components/AppIcon.vue';
	import { useUnsavedChanges } from '@/composables/unsavedChanges';

	const servers = ref<DeployServer[]>([]);
	const dialog = ref(false);
	const busy = ref(false);
	const error = ref('');
	const editing = ref<number | null>(null);
	const clearToken = ref(false);

	let loadController: AbortController | undefined;
	onBeforeUnmount(() => loadController?.abort());

	/** Создаёт начальные настройки SSH- или S3-сервера без секретов. */
	const defaults = () => ({
		name: '',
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
			await ElMessageBox.confirm(`Удалить сервер «${s.name}»?`, 'Удаление сервера', {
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
		<ElButton type="primary" @click="edit()"><AppIcon name="plus" /> Добавить назначение</ElButton>
		<ElAlert v-if="error && !dialog" :title="error" type="error" />
		<ElTable :data="servers" style="width: 100%; margin-top: 16px">
			<ElTableColumn prop="name" label="Название" min-width="160" />
			<ElTableColumn label="Подключение" min-width="220">
				<template #default="{ row }">{{ row.kind === 's3' ? `s3://${row.s3_bucket} (${row.s3_region})` : `${row.user}@${row.host}:${row.port}` }}</template>
			</ElTableColumn>
			<ElTableColumn label="Доступ" min-width="170">
				<template #default="{ row }">{{ row.allow_personal_projects ? 'Общие и личные проекты' : 'Общие проекты' }}</template>
			</ElTableColumn>
			<!-- @vue-generic {DeployServer} -->
			<ElTableColumn label="Действия" width="280">
				<template #default="{ row }">
					<div class="actions">
						<ElButton @click="edit(row)"><AppIcon name="edit" /> Изменить</ElButton>
						<ElButton type="danger" text @click="remove(row)"><AppIcon name="trash" /> Удалить</ElButton>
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

			<ElButton native-type="submit" type="primary" :loading="busy">Сохранить сервер</ElButton>
		</ElForm>
	</ElDialog>
</template>
