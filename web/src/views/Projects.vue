<script setup lang="ts">
	import AppIcon from '../components/AppIcon.vue';
	import { computed, onMounted, ref } from 'vue';
	import { ElMessage, ElMessageBox } from 'element-plus';
	import { http, errorText } from '../api';
	import HealthCheckEditor from '../components/HealthCheckEditor.vue';
	import DeployTargetsEditor from '../components/DeployTargetsEditor.vue';
	import EnvironmentsEditor from '../components/EnvironmentsEditor.vue';
	import type { Environments, HealthCheck } from '../types';
	import type { Project, DeployServer, DeployTarget } from '../types';
	import { useAuthStore } from '../stores/auth';

	const auth = useAuthStore();
	const servers = ref<DeployServer[]>([]);
	const projects = ref<Project[]>([]);
	const dialog = ref(false);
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
	const origin = location.origin;

	/** Загружает доступные проекты и серверы деплоя. */
	async function load() {
		try {
			projects.value = (await http.get('/projects')).data.items;
			servers.value = (await http.get('/deploy-servers')).data.items;
		} catch (e) {
			error.value = errorText(e);
		}
	}

	/** Открывает форму создания или редактирования с копией целей деплоя. */
	function edit(p?: Project) {
		const { git_credentials_configured, ...projectFields } = p || {};
		gitConfigured.value = !!git_credentials_configured;
		form.value = JSON.parse(JSON.stringify({ ...defaults(), ...projectFields, deploy_targets: p?.deploy_targets || [] }));
		dialog.value = true;
		error.value = '';
	}

	/** Генерирует случайный webhook-секрет в hex-формате. */
	function secret() {
		form.value.webhook_secret = Array.from(crypto.getRandomValues(new Uint8Array(32)), (v) => v.toString(16).padStart(2, '0')).join('');
	}

	/** Сохраняет проект и обновляет список, показывая ошибки в форме. */
	async function save() {
		busy.value = true;
		try {
			const { id, ...data } = form.value;
			if (id) await http.patch(`/projects/${id}`, data);
			else await http.post('/projects', data);
			dialog.value = false;
			form.value = defaults();
			await load();
			ElMessage.success('Проект сохранён');
		} catch (e) {
			error.value = errorText(e);
		} finally {
			busy.value = false;
		}
	}

	/** Удаляет проект после подтверждения и обновляет список. */
	async function remove(p: Project) {
		try {
			await ElMessageBox.confirm(`Удалить проект «${p.name}»?`, 'Удаление', { type: 'warning' });
			await http.delete(`/projects/${p.id}`);
			await load();
		} catch (e) {
			if (e !== 'cancel' && e !== 'close') ElMessage.error(errorText(e));
		}
	}

	onMounted(load);
</script>

<template>
	<section class="page">
		<div class="page-title">
			<div>
				<div class="eyebrow">WORKSPACE / РЕПОЗИТОРИИ</div>
				<h1>Проекты</h1>
				<p class="muted">Настройте источник кода, сборку и сервер развёртывания.</p>
			</div>
			<ElButton
				v-if="auth.canCreateProjects"
				type="primary"
				size="large"
				@click="edit()"
				><AppIcon name="plus" /> Добавить проект</ElButton
			>
		</div>
		<ElAlert
			v-if="error && !dialog"
			:title="error"
			type="error"
		/>
		<div
			v-if="!projects.length"
			class="empty"
		>
			<span class="empty-icon"><AppIcon name="dataset" /></span>
			<h2>Подключите первый репозиторий</h2>
			<p>Создайте проект, затем добавьте вебхук в настройках Gitea.</p>
			<ElButton
				v-if="auth.canCreateProjects"
				type="primary"
				@click="edit()"
				>Добавить проект</ElButton
			>
		</div>
		<div class="project-grid">
			<article
				v-for="p in projects"
				:key="p.id"
				class="project-card"
			>
				<div class="build-head">
					<h2>{{ p.name }}</h2>
					<ElTag>{{ p.owner_id == null ? 'Общий' : p.owner_id === auth.user?.id ? 'Мой проект' : 'Личный проект' }}</ElTag>
					<span class="branch"><AppIcon name="branch" /> {{ p.target_branch }}</span>
				</div>
				<p class="muted repo-url">{{ p.repo_url }}</p>
				<dl>
					<dt>Деплой</dt>
					<dd>
						{{
							p.deploy_targets?.length
								? p.deploy_targets.length + ' целей (последовательно)'
								: p.deploy_server_id
									? servers.find((s) => s.id === p.deploy_server_id)?.name || 'Сервер #' + p.deploy_server_id
									: p.deploy_host || 'Только сборка'
						}}
					</dd>
					<dt>Команда</dt>
					<dd>
						<code>{{ p.build_command }}</code>
					</dd>
				</dl>
				<div class="webhook-info">
					<small>WEBHOOK URL</small><code>{{ origin }}/api/webhook/{{ p.id }}</code>
					<p>Gitea → Settings → Webhooks → Gitea. Выберите POST, application/json и событие Push; укажите секрет проекта.</p>
				</div>
				<footer v-if="auth.canManage(p)">
					<ElButton @click="$router.push(`/projects/${p.id}/notifications`)">Уведомления</ElButton><ElButton @click="edit(p)">Настроить</ElButton
					><ElButton
						type="danger"
						text
						@click="remove(p)"
						>Удалить</ElButton
					>
				</footer>
			</article>
		</div>
	</section>
	<ElDialog
		v-model="dialog"
		:title="form.id ? 'Настройки проекта' : 'Новый проект'"
		width="680px"
		top="5vh"
		@closed="
			form.git_username = '';
			form.git_token = '';
		"
		><ElAlert
			v-if="error"
			:title="error"
			type="error"
		/>
		<form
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
		</form></ElDialog
	>
</template>

<style scoped>
	.project-card footer {
		flex-wrap: wrap;
		gap: 8px;
	}
	.project-card footer :deep(.el-button) {
		margin-left: 0;
	}
	.project-form {
		max-height: calc(90vh - 100px);
		overflow-y: auto;
		padding-right: 8px;
	}
</style>
