<script setup lang="ts">
	// --- External ---
	import { computed, onBeforeUnmount, ref, useId, watch } from 'vue';
	import { useRoute, useRouter } from 'vue-router';
	import { ElMessage } from 'element-plus';

	// --- Common ---
	import { http, errorText } from '@/api';
	import { requestHost, workspaceHost } from '@/workspace/bridge';
	import { normalizeHAProxyTargets } from '@/deployTargets';

	// --- Types ---
	import type { FormInstance, FormRules } from 'element-plus';
	import type { Environments, HealthCheck, Project, DeployServer, DeployTarget } from '@/types';

	// --- Stores and composables ---
	import { useAuthStore } from '@/stores/auth';
	import { useUnsavedChanges } from '@/composables/unsavedChanges';
	import { useWorkspaceActivation } from '@/composables/workspaceActivation';

	// --- Components ---
	import ServerOption from '@/components/ServerOption.vue';
	import PageLayout from '@/components/PageLayout.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import ArtifactPublicationDialog from '@/components/ArtifactPublicationDialog.vue';
	import UpdatePublicationDialog from '@/components/UpdatePublicationDialog.vue';
	import ProjectIconEditor from '@/components/ProjectIconEditor.vue';
	import BuildCommandEditor from '@/components/BuildCommandEditor.vue';
	import HealthCheckEditor from '@/components/HealthCheckEditor.vue';
	import DeployTargetsEditor from '@/components/DeployTargetsEditor.vue';
	import EnvironmentsEditor from '@/components/EnvironmentsEditor.vue';

	const auth = useAuthStore();
	const servers = ref<DeployServer[]>([]);
	const route = useRoute();
	const router = useRouter();
	const project = ref<Project | null>(null);
	const loading = ref(true);
	const ready = ref(false);
	const authorized = computed(() => (project.value ? auth.canManage(project.value) : !route.params.id && auth.canCreateProjects));
	let controller: AbortController | undefined;
	let serversGeneration = 0;
	const busy = ref(false);
	const iconLoading = ref(false);
	const error = ref('');
	const gitConfigured = ref(false);
	const legacyDeployment = ref(false);
	const clearingCache = ref(false);
	const cacheError = ref('');
	const cacheMessage = ref('');

	/** Создаёт независимый набор начальных значений формы проекта. */
	const defaults = () => ({
		id: 0,
		environments: null as Environments | null,
		health_check: null as HealthCheck | null,
		auto_rollback: false,
		ignore_haproxy_errors: false,
		deploy_server_id: null as number | null,
		deploy_targets: [] as DeployTarget[],
		owner_id: null as number | null,
		name: '',
		icon: '',
		repo_url: '',
		target_branch: 'main',
		deploy_path: '',
		build_command: 'make clean && make all',
		go_proxy: '',
		go_no_proxy: '',
		go_no_sum_db: '',
		artifact_glob: '*',
		webhook_secret: '',
		allow_git_credentials_in_build: true,
		git_username: '',
		git_token: '',
		clear_git_credentials: false,
	});
	const form = ref(defaults());
	const webhookURL = computed(() => (form.value.id ? `${location.origin}/api/webhook/${form.value.id}` : ''));
	const gitDialog = ref(false);
	const goDialog = ref(false);
	const publicationDialog = ref(false);
	const updatePublicationDialog = ref(false);
	const gitDraft = ref({ git_username: '', git_token: '', clear_git_credentials: false });
	const goDraft = ref({ go_proxy: '', go_no_proxy: '', go_no_sum_db: '' });
	const gitCredentialsAvailable = computed(() => !form.value.clear_git_credentials && !!(gitConfigured.value || (form.value.git_username && form.value.git_token)));
	const gitStatus = computed(() =>
		form.value.clear_git_credentials
			? 'подготовлены к удалению'
			: form.value.git_username || form.value.git_token
				? 'подготовлены к замене'
				: gitConfigured.value
					? 'настроены'
					: 'не настроены (публичный репозиторий)'
	);
	const goStatus = computed(() => (form.value.go_proxy || form.value.go_no_proxy || form.value.go_no_sum_db ? 'Используются настройки проекта' : 'Наследуются настройки сервера'));

	/** Открывает независимый черновик Git credentials без чтения сохранённых секретов. */
	function openGitDialog() {
		const { git_username, git_token, clear_git_credentials } = form.value;
		gitDraft.value = { git_username, git_token, clear_git_credentials };
		gitDialog.value = true;
	}

	/** Открывает черновик настроек Go из текущей формы проекта. */
	function openGoDialog() {
		const { go_proxy, go_no_proxy, go_no_sum_db } = form.value;
		goDraft.value = { go_proxy, go_no_proxy, go_no_sum_db };
		goDialog.value = true;
	}

	/** Переносит Git credentials в форму; отправка выполняется при сохранении проекта. */
	function applyGit() {
		Object.assign(form.value, gitDraft.value);
		if (gitDraft.value.clear_git_credentials) form.value.allow_git_credentials_in_build = false;
		gitDialog.value = false;
	}

	/** Переносит настройки Go в форму без отдельного запроса к серверу. */
	function applyGo() {
		Object.assign(form.value, goDraft.value);
		goDialog.value = false;
	}

	watch(
		gitDialog,
		(open) => {
			if (!open) gitDraft.value = { git_username: '', git_token: '', clear_git_credentials: false };
		},
		{ flush: 'sync' }
	);
	watch(
		goDialog,
		(open) => {
			if (!open) goDraft.value = { go_proxy: '', go_no_proxy: '', go_no_sum_db: '' };
		},
		{ flush: 'sync' }
	);

	const { markSaved } = useUnsavedChanges(
		() => form.value,
		() => ready.value && authorized.value
	);
	const formId = useId();
	const formRef = ref<FormInstance>();
	const rules: FormRules = {
		name: [{ required: true, message: 'Введите название проекта', trigger: 'blur' }],
		repo_url: [{ required: true, message: 'Введите URL репозитория', trigger: 'blur' }],
	};
	/** Преобразует пустой пункт Element Plus в null для снятия привязки через API. */
	const deployServerSelection = computed({
		get: () => form.value.deploy_server_id ?? '',
		set: (value: number | '' | null) => {
			form.value.deploy_server_id = value === '' ? null : value;
		},
	});
	/** Формирует подпись S3-назначения из имени сервера и bucket. */
	function serverLabel(server: DeployServer) {
		return `${server.name} (S3: ${server.s3_bucket})`;
	}
	const availableS3Servers = computed(() =>
		servers.value.filter((server) => server.kind === 's3' && ((form.value.owner_id == null && auth.isAdmin) || server.allow_personal_projects))
	);
	const selectedServer = computed(() => servers.value.find((s) => s.id === form.value.deploy_server_id));
	const isS3 = computed(() => selectedServer.value?.kind === 's3');
	const availableSSHServers = computed(() =>
		servers.value.filter((server) => server.kind === 'ssh' && ((form.value.owner_id == null && auth.isAdmin) || server.allow_personal_projects))
	);
	/** Загружает форму текущего маршрута, отменяя запросы и очищая секреты предыдущей страницы. */
	async function load() {
		controller?.abort();
		const requestController = new AbortController();
		controller = requestController;
		const { signal } = requestController;
		gitDialog.value = false;
		goDialog.value = false;
		form.value = defaults();
		project.value = null;
		publicationDialog.value = false;
		updatePublicationDialog.value = false;
		clearingCache.value = false;
		cacheError.value = '';
		cacheMessage.value = '';
		servers.value = [];
		gitConfigured.value = false;
		legacyDeployment.value = false;
		error.value = '';
		busy.value = false;
		loading.value = true;
		ready.value = false;
		try {
			if (route.params.id) {
				const projectID = Number(route.params.id);
				if (!Number.isSafeInteger(projectID) || projectID <= 0) throw new Error('Проект не найден или недоступен');
				const { data } = await http.get<{ items: Project[] }>('/projects', { signal });
				if (signal.aborted) return;
				const existingProject = data.items.find((item) => item.id === projectID);
				if (!existingProject) throw new Error('Проект не найден или недоступен');
				if (!auth.canManage(existingProject)) throw new Error('Нет прав на изменение проекта');
				project.value = existingProject;
				if (workspaceHost()) void requestHost({ type: 'project-title', path: route.fullPath, projectId: existingProject.id, name: existingProject.name }).catch(() => {});
				const { git_credentials_configured, ...projectFields } = existingProject;
				gitConfigured.value = !!git_credentials_configured;
				form.value = JSON.parse(
					JSON.stringify({
						...defaults(),
						...Object.fromEntries(Object.entries(projectFields).filter(([key]) => key in defaults())),
						deploy_targets: existingProject.deploy_targets || [],
					})
				);
				normalizeHAProxyTargets(form.value.deploy_targets, form.value.ignore_haproxy_errors);
				if (form.value.environments) {
					normalizeHAProxyTargets(form.value.environments.staging.deploy_targets, form.value.ignore_haproxy_errors);
					normalizeHAProxyTargets(form.value.environments.production.deploy_targets, form.value.ignore_haproxy_errors);
				}
			} else if (!auth.canCreateProjects) {
				throw new Error('Нет прав на создание проектов');
			}
			const { data } = await http.get<{ items: DeployServer[] }>('/deploy-servers', { signal });
			if (!signal.aborted) {
				servers.value = data.items;
				legacyDeployment.value =
					!!project.value && !form.value.environments && !form.value.deploy_targets.length && !!(project.value.deploy_host || (form.value.deploy_server_id && !isS3.value));
				if (legacyDeployment.value) form.value.deploy_server_id = null;
				ready.value = true;
			}
		} catch (failure) {
			if (!signal.aborted) error.value = errorText(failure);
		} finally {
			if (!signal.aborted) loading.value = false;
		}
	}

	/** Очищает кэш сохранённого проекта и отменяет запрос при смене страницы. */
	async function clearCache() {
		if (clearingCache.value || !authorized.value || !project.value || !controller) return;
		const { signal } = controller;
		clearingCache.value = true;
		cacheError.value = '';
		cacheMessage.value = '';
		try {
			await http.delete(`/projects/${project.value.id}/cache`, { signal });
			if (!signal.aborted) cacheMessage.value = 'Кэш очищен. Следующая сборка загрузит зависимости заново.';
		} catch (failure) {
			if (!signal.aborted) cacheError.value = errorText(failure);
		} finally {
			if (!signal.aborted) clearingCache.value = false;
		}
	}

	/** Копирует публичный адрес вебхука без отправки формы. */
	async function copyWebhookURL() {
		if (!webhookURL.value) return;
		try {
			await navigator.clipboard.writeText(webhookURL.value);
			ElMessage.success('Адрес вебхука скопирован');
		} catch {
			ElMessage.error('Не удалось скопировать адрес вебхука');
		}
	}

	/** Копирует введённый секрет вебхука в буфер обмена. */
	async function copyWebhookSecret() {
		if (!form.value.webhook_secret) return;
		try {
			await navigator.clipboard.writeText(form.value.webhook_secret);
			ElMessage.success('Секрет вебхука скопирован');
		} catch {
			ElMessage.error('Не удалось скопировать секрет вебхука');
		}
	}

	/** Генерирует случайный webhook-секрет в hex-формате. */
	function secret() {
		form.value.webhook_secret = Array.from(crypto.getRandomValues(new Uint8Array(32)), (v) => v.toString(16).padStart(2, '0')).join('');
	}

	/** Проверяет обязательные поля и сохраняет доступный проект; при ошибке сохраняет введённые данные. */
	async function save() {
		if (busy.value || iconLoading.value || loading.value || !ready.value || !authorized.value || !controller || !formRef.value) return;
		const { signal } = controller;
		busy.value = true;
		error.value = '';
		try {
			const valid = await formRef.value.validate().catch(() => false);
			if (!valid || signal.aborted || !authorized.value) return;
			const { id, ...data } = form.value;
			data.allow_git_credentials_in_build = data.allow_git_credentials_in_build && gitCredentialsAvailable.value;
			let destination = '/projects';
			if (id) await http.patch(`/projects/${id}`, data, { signal });
			else {
				const { data: created } = await http.post<{ id: number }>('/projects', data, { signal });
				if (signal.aborted) return;
				if (!Number.isSafeInteger(created.id) || created.id <= 0) throw new Error('Сервер не вернул ID созданного проекта');
				destination = `/projects/${created.id}/edit`;
			}
			if (signal.aborted) return;
			markSaved();
			if (id && workspaceHost()) await requestHost({ type: 'project-title', path: route.fullPath, projectId: id, name: data.name });
			if (workspaceHost()) await requestHost({ type: 'saved', path: destination });
			else await router.push(destination);
			ElMessage.success('Проект сохранён');
		} catch (failure) {
			if (!signal.aborted) error.value = errorText(failure);
		} finally {
			if (!signal.aborted) busy.value = false;
		}
	}

	/** Обновляет назначения после посещения настроек, сохраняя введённые поля проекта. */
	async function refreshServers() {
		if (!ready.value || !authorized.value || !controller) return;
		const currentController = controller;
		const generation = ++serversGeneration;
		try {
			const { data } = await http.get<{ items: DeployServer[] }>('/deploy-servers', { signal: currentController.signal });
			if (generation === serversGeneration && controller === currentController && !currentController.signal.aborted) servers.value = data.items;
		} catch (failure) {
			if (generation === serversGeneration && controller === currentController && !currentController.signal.aborted) error.value = errorText(failure);
		}
	}
	useWorkspaceActivation(refreshServers);

	watch(() => route.path, load, { immediate: true });
	onBeforeUnmount(() => {
		controller?.abort();
		gitDialog.value = false;
		goDialog.value = false;
		form.value = defaults();
	});
</script>

<template>
	<PageLayout>
		<template #header>
			<div class="page-title">
				<div>
					<div class="eyebrow">WORKSPACE / РЕПОЗИТОРИИ</div>
					<h1>{{ route.params.id ? 'Настройки проекта' : 'Новый проект' }}</h1>
					<p class="muted">Настройте источник кода, сборку и сервер развёртывания.</p>
				</div>
				<div v-if="!loading && authorized && ready" class="project-actions">
					<ElTooltip content="Дополнительные действия проекта" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
						<ElDropdown trigger="click" :teleported="false">
							<ElButton native-type="button" title="Дополнительные действия проекта"><AppIcon name="more" /> Действия</ElButton>
							<template #dropdown>
								<ElDropdownMenu>
									<ElDropdownItem v-if="project" @click="publicationDialog = true"><AppIcon name="download" /> Публикация артефакта</ElDropdownItem>
									<ElDropdownItem v-if="project" @click="updatePublicationDialog = true"><AppIcon name="download" /> Публикация обновлений</ElDropdownItem>
									<ElDropdownItem v-if="project" :disabled="clearingCache" data-testid="clear-build-cache" @click="clearCache"
										><AppIcon name="broom" /> {{ clearingCache ? 'Очистка кэша…' : 'Очистить кэш' }}</ElDropdownItem
									>
									<ElDropdownItem :divided="!!project" @click="openGoDialog"><AppIcon name="settings" /> Настроить Go-модули</ElDropdownItem>
								</ElDropdownMenu>
							</template>
						</ElDropdown>
					</ElTooltip>
					<ElTooltip content="Сохранить проект" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
						<ElButton :form="formId" native-type="submit" type="primary" :loading="busy" :disabled="iconLoading"><AppIcon name="save" /> Сохранить проект</ElButton>
					</ElTooltip>
				</div>
			</div>
		</template>
		<ElAlert v-if="error" :title="error" type="error" />
		<ElAlert v-if="cacheError" :title="cacheError" type="error" />
		<p v-if="cacheMessage" role="status">{{ cacheMessage }}</p>
		<p v-if="loading" class="muted" role="status">Загрузка проекта…</p>
		<ElForm
			v-if="!loading && authorized && ready"
			:id="formId"
			ref="formRef"
			:model="form"
			:rules="rules"
			label-position="top"
			scroll-to-error
			novalidate
			@submit.prevent="save"
			class="project-form"
		>
			<div class="project-form-columns">
				<div class="project-main-settings">
					<ElFormItem v-if="auth.isAdmin && !form.id">
						<ElCheckbox :model-value="form.owner_id == null" @update:model-value="form.owner_id = $event ? null : auth.user!.id"
							>Общий проект (виден всем пользователям)</ElCheckbox
						>
					</ElFormItem>
					<p v-if="!auth.isAdmin" class="muted">Личный проект доступен вам и администраторам. Для деплоя выберите разрешённый сервер из каталога.</p>
					<ElFormItem label="Название" prop="name">
						<ElInput v-model="form.name" name="name" />
					</ElFormItem>
					<ElFormItem label="Иконка">
						<ProjectIconEditor v-model="form.icon" @busy="iconLoading = $event" />
					</ElFormItem>
					<ElFormItem label="URL репозитория (HTTP/HTTPS)" prop="repo_url">
						<ElInput v-model="form.repo_url" name="repo_url" placeholder="https://gitea.example.org/team/app.git" />
					</ElFormItem>
					<p class="muted">
						Git credentials: {{ gitStatus }}. Для передачи credentials используйте HTTPS.
						<RouterLink class="help-context" to="/help/private-repositories" target="_blank" rel="noopener noreferrer"
							>Справка по приватным репозиториям <AppIcon name="external"
						/></RouterLink>
					</p>
					<ElFormItem v-if="gitConfigured">
						<ElTooltip content="Изменить Git credentials" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
							><ElButton native-type="button" @click="openGitDialog"><AppIcon name="key" /> Изменить Git credentials</ElButton></ElTooltip
						>
					</ElFormItem>
					<template v-else>
						<ElRow :gutter="16">
							<ElCol :xs="24" :sm="12">
								<ElFormItem label="Git username">
									<ElInput v-model="form.git_username" name="git_username" autocomplete="off" :disabled="form.clear_git_credentials" />
								</ElFormItem>
							</ElCol>
							<ElCol :xs="24" :sm="12">
								<ElFormItem label="Git token / пароль">
									<ElInput v-model="form.git_token" name="git_token" type="password" show-password autocomplete="new-password" :disabled="form.clear_git_credentials" />
								</ElFormItem>
							</ElCol>
						</ElRow>
					</template>
					<ElFormItem>
						<ElCheckbox
							v-model="form.allow_git_credentials_in_build"
							name="allow_git_credentials_in_build"
							:disabled="!gitCredentialsAvailable"
							aria-describedby="git-build-credentials-note"
							>Разрешить Git-авторизацию в сборке</ElCheckbox
						>
					</ElFormItem>
					<p id="git-build-credentials-note" class="muted">Команды сборки смогут прочитать токен. Для git push нужен токен с правом записи.</p>
					<ElFormItem label="Целевая ветка">
						<ElInput v-model="form.target_branch" />
					</ElFormItem>
					<ElFormItem label="Адрес вебхука">
						<div v-if="webhookURL" class="webhook-secret-field">
							<ElInput :model-value="webhookURL" name="webhook_url" readonly />
							<ElTooltip content="Копировать адрес вебхука" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
								<ElButton native-type="button" aria-label="Копировать адрес вебхука" @click="copyWebhookURL"><AppIcon name="copy" /></ElButton>
							</ElTooltip>
						</div>
						<p v-else class="muted">Адрес появится после сохранения проекта</p>
					</ElFormItem>
					<ElFormItem :label="`Секрет вебхука ${form.id ? '(пусто — сохранить прежний)' : ''}`">
						<div class="webhook-secret-field">
							<ElInput v-model="form.webhook_secret" show-password type="password" />
							<ElTooltip content="Копировать секрет вебхука" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
								><ElButton native-type="button" aria-label="Копировать секрет вебхука" :disabled="!form.webhook_secret" @click="copyWebhookSecret"><AppIcon name="copy" /></ElButton
							></ElTooltip>
							<ElTooltip content="Генерировать случайный секрет вебхука" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
								><ElButton native-type="button" @click="secret"><AppIcon name="dice" /> Генерировать</ElButton></ElTooltip
							>
						</div>
					</ElFormItem>
				</div>
				<div class="project-build-settings">
					<ElFormItem label="Артефакты (glob)">
						<ElInput v-model="form.artifact_glob" />
					</ElFormItem>
					<ElFormItem label="Команда сборки">
						<BuildCommandEditor v-model="form.build_command" />
					</ElFormItem>
				</div>
				<ElCard class="project-deployment" shadow="never">
					<template #header><h3>Развёртывание</h3></template>
					<p>
						<RouterLink class="help-context" to="/help/deploy-host" target="_blank" rel="noopener noreferrer"
							>Подготовка SSH-сервера и настройка деплоя <AppIcon name="external"
						/></RouterLink>
					</p>
					<ElAlert
						v-if="legacyDeployment"
						title="Одиночное SSH-подключение больше не поддерживается. Добавьте цель SSH и укажите артефакт и полный путь файла. Сохранение без целей отключит прежний SSH-деплой."
						type="warning"
						:closable="false"
					/>
					<EnvironmentsEditor v-model="form.environments" :servers="availableSSHServers" :initial-targets="form.deploy_targets" />
					<template v-if="!form.environments">
						<template v-if="!isS3 || form.deploy_targets.length">
							<ElFormItem>
								<ElCheckbox v-model="form.auto_rollback">Автоматически восстановить текущую цель SSH при ошибке</ElCheckbox>
							</ElFormItem>
							<HealthCheckEditor v-model="form.health_check" />
							<p class="muted">Общая HTTP-проверка применяется к каждой цели без собственной проверки. При откате проверяется и восстановленная версия.</p>
						</template>
						<p class="muted">
							Цели SSH обновляются по порядку: MAINT → остановка → замена файла → команды перед запуском → запуск → проверка systemd → READY. При ошибке следующие цели не
							обновляются, проблемная цель остаётся в MAINT, если восстановление не завершилось успешно.
						</p>
						<DeployTargetsEditor v-model="form.deploy_targets" :servers="availableSSHServers" />
						<template v-if="!form.deploy_targets.length && availableS3Servers.length">
							<ElFormItem label="Сервер S3">
								<ElSelect v-model="deployServerSelection" clearable :value-on-clear="null" placeholder="Без S3-деплоя">
									<ElOption label="Без S3-деплоя" value="" />
									<ElOption v-for="s in availableS3Servers" :key="s.id" :label="serverLabel(s)" :value="s.id"><ServerOption :server="s" :label="serverLabel(s)" /></ElOption>
								</ElSelect>
								<p v-if="selectedServer?.description" class="muted server-note">{{ selectedServer.description }}</p>
							</ElFormItem>
							<p v-if="isS3" class="muted">
								Скопируйте результаты сборки в /artifacts. Все обычные файлы, подходящие под glob, будут загружены в bucket с указанным префиксом. Совпадающие ключи
								перезаписываются, остальные объекты сохраняются. Шаги systemd не выполняются.
							</p>
							<ElFormItem v-if="isS3" label="Префикс объектов (можно пустой)">
								<ElInput v-model="form.deploy_path" placeholder="releases/myapp/" />
							</ElFormItem>
						</template>
					</template>
				</ElCard>
			</div>
		</ElForm>
		<UpdatePublicationDialog
			v-if="updatePublicationDialog && project"
			:project-id="project.id"
			:has-environments="!!project.environments"
			@close="updatePublicationDialog = false"
		/>
		<ArtifactPublicationDialog v-if="publicationDialog && project" :project-id="project.id" :has-environments="!!project.environments" @close="publicationDialog = false" />
		<ElDialog v-model="gitDialog" title="Git credentials" width="min(560px, calc(100vw - 32px))" destroy-on-close>
			<ElForm label-position="top" @submit.prevent="applyGit">
				<p class="muted">Пустые поля сохраняют прежние credentials. Для передачи credentials используйте HTTPS.</p>
				<ElFormItem label="Git username">
					<ElInput v-model="gitDraft.git_username" autocomplete="off" :disabled="gitDraft.clear_git_credentials" />
				</ElFormItem>
				<ElFormItem label="Git token / пароль">
					<ElInput v-model="gitDraft.git_token" type="password" show-password autocomplete="new-password" :disabled="gitDraft.clear_git_credentials" />
				</ElFormItem>
				<ElFormItem>
					<ElCheckbox
						v-model="gitDraft.clear_git_credentials"
						@change="
							gitDraft.git_username = '';
							gitDraft.git_token = '';
						"
						>Удалить Git credentials</ElCheckbox
					>
				</ElFormItem>
				<p class="muted">Изменения отправляются на сервер кнопкой «Сохранить проект».</p>
				<ElTooltip content="Закрыть диалог без применения изменений" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton native-type="button" @click="gitDialog = false"><AppIcon name="close" /> Отмена</ElButton></ElTooltip
				>
				<ElTooltip content="Применить настройки к форме проекта" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton native-type="submit" type="primary"><AppIcon name="check" /> Применить</ElButton></ElTooltip
				>
			</ElForm>
		</ElDialog>
		<ElDialog v-model="goDialog" title="Go-модули" width="min(560px, calc(100vw - 32px))" destroy-on-close>
			<ElForm label-position="top" @submit.prevent="applyGo">
				<p class="muted">{{ goStatus }}</p>
				<p class="muted">Пустое поле наследует настройку сервера, затем значение Go в образе. Значения доступны сборке через go env. URL — без логина и токена.</p>
				<ElFormItem label="GOPROXY">
					<ElInput v-model="goDraft.go_proxy" name="go_proxy" placeholder="https://proxy.company.local,direct" />
				</ElFormItem>
				<ElFormItem label="GONOPROXY">
					<ElInput v-model="goDraft.go_no_proxy" name="go_no_proxy" placeholder="git.company.local/*" />
				</ElFormItem>
				<ElFormItem label="GONOSUMDB">
					<ElInput v-model="goDraft.go_no_sum_db" name="go_no_sum_db" placeholder="git.company.local/*" />
				</ElFormItem>
				<p class="muted">GONOPROXY загружает модули напрямую из Git. Для закрытого прокси укажите none; none также отключает унаследованные шаблоны GONOSUMDB.</p>
				<p class="muted">Изменения отправляются на сервер кнопкой «Сохранить проект».</p>
				<ElTooltip content="Закрыть диалог без применения изменений" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton native-type="button" @click="goDialog = false"><AppIcon name="close" /> Отмена</ElButton></ElTooltip
				>
				<ElTooltip content="Применить настройки к форме проекта" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton native-type="submit" type="primary"><AppIcon name="check" /> Применить</ElButton></ElTooltip
				>
			</ElForm>
		</ElDialog>
	</PageLayout>
</template>

<style scoped lang="scss">
	.project-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		align-items: center;
	}
	.project-form :deep(.el-form-item) {
		scroll-margin-top: calc(var(--page-header-height, 0px) + 16px);
	}
	.project-form-columns {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 24px;
		align-items: start;
	}
	.project-main-settings,
	.project-build-settings,
	.project-deployment {
		min-width: 0;
	}
	.project-deployment {
		grid-column: 1 / -1;
		--el-card-bg-color: var(--surface);
		--el-card-border-color: var(--border);
	}
	.project-deployment :deep(.el-card__header) h3 {
		margin: 0;
	}
	.server-note {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	@media (max-width: 1100px) {
		.project-form-columns {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	.project-form :deep(label) {
		margin: 0;
		font-size: var(--el-font-size-base);
	}
	.project-form :deep(.el-form-item__label) {
		height: auto;
		line-height: 1.5;
		margin-bottom: 8px;
	}
	.project-form :deep(.el-col),
	.project-form :deep(.el-form-item__content) {
		min-width: 0;
	}
	.project-form :deep(.el-input-number) {
		max-width: 100%;
	}
	.webhook-secret-field {
		display: flex;
		gap: 8px;
		width: 100%;
	}
	.webhook-secret-field > .el-input {
		min-width: 0;
	}
	.project-form :deep(.el-checkbox) {
		display: inline-flex;
		height: auto;
		max-width: 100%;
		white-space: normal;
		align-items: flex-start;
	}
	.project-form :deep(.el-checkbox__label) {
		white-space: normal;
		overflow-wrap: anywhere;
		line-height: 1.5;
	}
	.project-form :deep(.el-checkbox__input) {
		margin-top: 3px;
	}
</style>
