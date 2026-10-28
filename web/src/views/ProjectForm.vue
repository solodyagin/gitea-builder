<script setup lang="ts">
	import AppIcon from '../components/AppIcon.vue';
	import { computed, onBeforeUnmount, ref, watch } from 'vue';
	import { useRoute, useRouter } from 'vue-router';
	import { ElMessage } from 'element-plus';
	import { http, errorText } from '../api';
	import HealthCheckEditor from '../components/HealthCheckEditor.vue';
	import DeployTargetsEditor from '../components/DeployTargetsEditor.vue';
	import EnvironmentsEditor from '../components/EnvironmentsEditor.vue';
	import type { Environments, HealthCheck } from '../types';
	import type { Project, DeployServer, DeployTarget } from '../types';
	import { useAuthStore } from '../stores/auth';

	const auth = useAuthStore();
	const servers = ref<DeployServer[]>([]);
	const route = useRoute();
	const router = useRouter();
	const project = ref<Project | null>(null);
	const loading = ref(true);
	const ready = ref(false);
	const authorized = computed(() => (project.value ? auth.canManage(project.value) : !route.params.id && auth.canCreateProjects));
	let controller: AbortController | undefined;
	const busy = ref(false);
	const error = ref('');
	const gitConfigured = ref(false);

	/** Создаёт независимый набор начальных значений формы проекта. */
	const defaults = () => ({
		id: 0,
		environments: null as Environments | null,
		health_check: null as HealthCheck | null,
		auto_rollback: false,
		deploy_server_id: null as number | null,
		deploy_targets: [] as DeployTarget[],
		owner_id: null as number | null,
		name: '',
		repo_url: '',
		target_branch: 'main',
		deploy_host: '',
		deploy_port: 22,
		deploy_user: '',
		deploy_path: '',
		service_name: '',
		build_command: 'make clean && make all',
		go_proxy: '',
		go_no_proxy: '',
		go_no_sum_db: '',
		artifact_glob: '*',
		rootless: false,
		webhook_secret: '',
		ssh_key: '',
		git_username: '',
		git_token: '',
		clear_git_credentials: false,
	});
	const form = ref(defaults());
	/** Преобразует пустой пункт Element Plus в null для снятия привязки через API. */
	const deployServerSelection = computed({
		get: () => form.value.deploy_server_id ?? '',
		set: (value: number | '' | null) => {
			form.value.deploy_server_id = value === '' ? null : value;
		},
	});
	const isS3 = computed(() => servers.value.find((s) => s.id === form.value.deploy_server_id)?.kind === 's3');
	const availableSSHServers = computed(() =>
		servers.value.filter((server) => server.kind === 'ssh' && ((form.value.owner_id == null && auth.isAdmin) || server.allow_personal_projects))
	);
	/** Загружает форму текущего маршрута, отменяя запросы и очищая секреты предыдущей страницы. */
	async function load() {
		controller?.abort();
		const requestController = new AbortController();
		controller = requestController;
		const { signal } = requestController;
		form.value = defaults();
		project.value = null;
		servers.value = [];
		gitConfigured.value = false;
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
				const { git_credentials_configured, ...projectFields } = existingProject;
				gitConfigured.value = !!git_credentials_configured;
				form.value = JSON.parse(JSON.stringify({ ...defaults(), ...projectFields, deploy_targets: existingProject.deploy_targets || [] }));
			} else if (!auth.canCreateProjects) {
				throw new Error('Нет прав на создание проектов');
			}
			const { data } = await http.get<{ items: DeployServer[] }>('/deploy-servers', { signal });
			if (!signal.aborted) {
				servers.value = data.items;
				ready.value = true;
			}
		} catch (failure) {
			if (!signal.aborted) error.value = errorText(failure);
		} finally {
			if (!signal.aborted) loading.value = false;
		}
	}

	/** Генерирует случайный webhook-секрет в hex-формате. */
	function secret() {
		form.value.webhook_secret = Array.from(crypto.getRandomValues(new Uint8Array(32)), (v) => v.toString(16).padStart(2, '0')).join('');
	}

	/** Сохраняет доступный проект и возвращает к списку; при ошибке сохраняет введённые данные. */
	async function save() {
		if (busy.value || loading.value || !ready.value || !authorized.value || !controller) return;
		const { signal } = controller;
		busy.value = true;
		error.value = '';
		try {
			const { id, ...data } = form.value;
			if (id) await http.patch(`/projects/${id}`, data, { signal });
			else await http.post('/projects', data, { signal });
			if (signal.aborted) return;
			await router.push('/projects');
			ElMessage.success('Проект сохранён');
		} catch (failure) {
			if (!signal.aborted) error.value = errorText(failure);
		} finally {
			if (!signal.aborted) busy.value = false;
		}
	}

	watch(() => route.path, load, { immediate: true });
	onBeforeUnmount(() => {
		controller?.abort();
		form.value = defaults();
	});
</script>

<template>
	<section class="page">
		<div class="page-title">
			<div>
				<div class="eyebrow">WORKSPACE / РЕПОЗИТОРИИ</div>
				<h1>{{ route.params.id ? 'Настройки проекта' : 'Новый проект' }}</h1>
				<p class="muted">Настройте источник кода, сборку и сервер развёртывания.</p>
			</div>
			<ElButton @click="router.push('/projects')">К списку проектов</ElButton>
		</div>
		<ElAlert
			v-if="error"
			:title="error"
			type="error"
		/>
		<p
			v-if="loading"
			class="muted"
			role="status"
		>
			Загрузка проекта…
		</p>
		<form
			v-if="!loading && authorized && ready"
			@submit.prevent="save"
			class="project-form"
		>
			<ElCheckbox
				v-if="auth.isAdmin && !form.id"
				:model-value="form.owner_id == null"
				@update:model-value="form.owner_id = $event ? null : auth.user!.id"
				>Общий проект (виден всем пользователям)</ElCheckbox
			>
			<p
				v-if="!auth.isAdmin"
				class="muted"
			>
				Личный проект доступен вам и администраторам. Для деплоя выберите разрешённый сервер или укажите собственный SSH-ключ.
			</p>
			<label
				>Название<ElInput
					v-model="form.name"
					required /></label
			><label
				>URL репозитория (HTTP/HTTPS)<ElInput
					v-model="form.repo_url"
					placeholder="https://gitea.example.org/team/app.git"
					required
			/></label>
			<p class="muted">
				Git credentials: {{ gitConfigured ? 'настроены; пустые поля сохраняют прежние' : 'не настроены (публичный репозиторий)' }}. Для передачи credentials используйте HTTPS.
				<RouterLink
					class="help-context"
					to="/help/private-repositories"
					target="_blank"
					rel="noopener noreferrer"
					>Справка по приватным репозиториям <AppIcon name="external"
				/></RouterLink>
			</p>
			<div class="form-row">
				<label
					>Git username<ElInput
						v-model="form.git_username"
						autocomplete="off"
						:disabled="form.clear_git_credentials"
				/></label>
				<label
					>Git token / пароль<ElInput
						v-model="form.git_token"
						type="password"
						show-password
						autocomplete="new-password"
						:disabled="form.clear_git_credentials"
				/></label>
			</div>
			<ElCheckbox
				v-if="gitConfigured"
				v-model="form.clear_git_credentials"
				@change="
					form.git_username = '';
					form.git_token = '';
				"
				>Удалить Git credentials</ElCheckbox
			>
			<div class="form-row">
				<label>Целевая ветка<ElInput v-model="form.target_branch" /></label><label>Артефакты (glob)<ElInput v-model="form.artifact_glob" /></label>
			</div>
			<label
				>Секрет вебхука {{ form.id ? '(пусто — сохранить прежний)' : '' }}
				<div class="secret-field">
					<ElInput
						v-model="form.webhook_secret"
						show-password
						type="password"
					/><ElButton @click="secret">Создать</ElButton>
				</div></label
			><label
				>Команда сборки<ElInput
					v-model="form.build_command"
					type="textarea"
			/></label>
			<h3>Go-модули</h3>
			<p class="muted">Пустое поле наследует настройку сервера, затем значение Go в образе. Значения доступны сборке через go env. URL — без логина и токена.</p>
			<label
				>GOPROXY<ElInput
					v-model="form.go_proxy"
					name="go_proxy"
					placeholder="https://proxy.company.local,direct"
			/></label>
			<label
				>GONOPROXY<ElInput
					v-model="form.go_no_proxy"
					name="go_no_proxy"
					placeholder="git.company.local/*"
			/></label>
			<label
				>GONOSUMDB<ElInput
					v-model="form.go_no_sum_db"
					name="go_no_sum_db"
					placeholder="git.company.local/*"
			/></label>
			<p class="muted">GONOPROXY загружает модули напрямую из Git. Для закрытого прокси укажите none; none также отключает унаследованные шаблоны GONOSUMDB.</p>
			<h3>Развёртывание</h3>
			<p>
				<RouterLink
					class="help-context"
					to="/help/deploy-host"
					target="_blank"
					rel="noopener noreferrer"
					>Подготовка SSH-сервера и настройка деплоя <AppIcon name="external"
				/></RouterLink>
			</p>
			<EnvironmentsEditor
				v-model="form.environments"
				:servers="availableSSHServers"
				:initial-targets="form.deploy_targets"
			/>
			<template v-if="!form.environments">
				<template v-if="!isS3 || form.deploy_targets.length">
					<ElCheckbox v-model="form.auto_rollback">Автоматически восстановить текущую цель SSH при ошибке</ElCheckbox>
					<HealthCheckEditor v-model="form.health_check" />
					<p class="muted">Общая HTTP-проверка применяется к каждой цели без собственной проверки. При откате проверяется и восстановленная версия.</p>
				</template>
				<p class="muted">
					Цели SSH обновляются по порядку: MAINT → остановка → замена файла → запуск → проверка systemd → READY. При ошибке следующие цели не обновляются, проблемная цель остаётся
					в MAINT, если восстановление не завершилось успешно.
				</p>
				<DeployTargetsEditor
					v-model="form.deploy_targets"
					:servers="availableSSHServers"
				/>
				<template v-if="!form.deploy_targets.length">
					<label
						>Сервер для деплоя<ElSelect
							v-model="deployServerSelection"
							clearable
							:value-on-clear="null"
							placeholder="Без сервера из каталога"
						>
							<ElOption
								label="Без сервера"
								value=""
							/>
							<ElOption
								v-for="s in servers.filter((s) => (form.owner_id == null && auth.isAdmin) || s.allow_personal_projects)"
								:key="s.id"
								:label="s.kind === 's3' ? `${s.name} (S3: ${s.s3_bucket})` : `${s.name} (${s.user}@${s.host}:${s.port})`"
								:value="s.id"
							/> </ElSelect
					></label>
					<p
						v-if="isS3"
						class="muted"
					>
						Скопируйте результаты сборки в /artifacts. Все обычные файлы, подходящие под glob, будут загружены в bucket с указанным префиксом. Совпадающие ключи перезаписываются,
						остальные объекты сохраняются. Шаги systemd не выполняются.
					</p>
					<p
						v-else-if="form.deploy_server_id"
						class="muted"
					>
						Host, port, пользователь и ключ берутся из выбранного сервера. Ниже укажите путь и службу проекта.
					</p>
					<p
						v-else
						class="muted"
					>
						Можно указать SSH-подключение вручную. Пустой хост отключает деплой.
					</p>
					<div class="form-row">
						<label v-if="!form.deploy_server_id">Хост<ElInput v-model="form.deploy_host" /></label
						><label v-if="!form.deploy_server_id"
							>Порт<ElInputNumber
								v-model="form.deploy_port"
								:min="1"
								:max="65535"
						/></label>
					</div>
					<div class="form-row">
						<label v-if="!form.deploy_server_id">Пользователь<ElInput v-model="form.deploy_user" /></label
						><label
							>{{ isS3 ? 'Префикс объектов (можно пустой)' : 'Путь'
							}}<ElInput
								v-model="form.deploy_path"
								:placeholder="isS3 ? 'releases/myapp/' : '/opt/myapp/bin'"
						/></label>
					</div>
					<label v-if="!isS3"
						>Systemd-служба<ElInput
							v-model="form.service_name"
							placeholder="myapp.service" /></label
					><ElCheckbox
						v-if="!isS3"
						v-model="form.rootless"
						>Использовать systemctl --user</ElCheckbox
					><label v-if="!form.deploy_server_id"
						>Приватный SSH-ключ (пусто — глобальный/текущий)<ElInput
							v-model="form.ssh_key"
							type="textarea"
							:rows="3" /></label
				></template>
			</template>
			<ElButton
				native-type="submit"
				type="primary"
				:loading="busy"
				>Сохранить проект</ElButton
			>
		</form>
	</section>
</template>

<style scoped>
	.project-form {
		max-width: 900px;
	}
	.form-row label > .el-input-number {
		display: flex;
	}
	.project-form :deep(.el-checkbox) {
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
