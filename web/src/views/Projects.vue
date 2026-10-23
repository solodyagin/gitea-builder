<script setup lang="ts">
	import { computed, onMounted, ref } from 'vue';
	import { ElMessage, ElMessageBox } from 'element-plus';
	import { http, errorText } from '../api';
	import HealthCheckEditor from '../components/HealthCheckEditor.vue';
	import type { HealthCheck } from '../types';
	import type { Project, DeployServer, DeployTarget } from '../types';
	import { useAuthStore } from '../stores/auth';

	const auth = useAuthStore();
	const servers = ref<DeployServer[]>([]);
	const projects = ref<Project[]>([]);
	const dialog = ref(false);
	const busy = ref(false);
	const error = ref('');

	/** Создаёт независимый набор начальных значений формы проекта. */
	const defaults = () => ({
		id: 0,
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
		artifact_glob: '*',
		rootless: false,
		webhook_secret: '',
		ssh_key: '',
	});
	const form = ref(defaults());
	const isS3 = computed(() => servers.value.find((s) => s.id === form.value.deploy_server_id)?.kind === 's3');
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
		form.value = JSON.parse(JSON.stringify({ ...defaults(), ...p, deploy_targets: p?.deploy_targets || [] }));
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
				>＋ Добавить проект</ElButton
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
			<span class="empty-icon">◇</span>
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
					<span class="branch">⑂ {{ p.target_branch }}</span>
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
					<ElButton @click="edit(p)">Настроить</ElButton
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
			<h3>Развёртывание</h3>
			<template v-if="!isS3 || form.deploy_targets.length">
				<ElCheckbox v-model="form.auto_rollback">Автоматически восстановить текущую цель SSH при ошибке</ElCheckbox>
				<HealthCheckEditor v-model="form.health_check" />
				<p class="muted">Общая HTTP-проверка применяется к каждой цели без собственной проверки. При откате проверяется и восстановленная версия.</p>
			</template>
			<p class="muted">
				Цели SSH обновляются по порядку: MAINT → остановка → замена файла → запуск → проверка systemd → READY. При ошибке следующие цели не обновляются, проблемная цель остаётся в
				MAINT, если восстановление не завершилось успешно.
			</p>
			<div
				v-for="(target, index) in form.deploy_targets"
				:key="index"
				class="deploy-target"
			>
				<h4>Цель {{ index + 1 }}</h4>
				<label
					>SSH-сервер<ElSelect v-model="target.server_id">
						<ElOption
							v-for="s in servers.filter((s) => s.kind === 'ssh' && ((form.owner_id == null && auth.isAdmin) || s.allow_personal_projects))"
							:key="s.id"
							:label="s.name"
							:value="s.id"
						/> </ElSelect
				></label>
				<div class="form-row">
					<label
						>Артефакт (относительно /artifacts)<ElInput
							v-model="target.artifact"
							placeholder="myapp"
					/></label>
					<label
						>Полный путь файла на сервере<ElInput
							v-model="target.deploy_path"
							placeholder="/opt/myapp-3001"
					/></label>
				</div>
				<label
					>Systemd-служба<ElInput
						v-model="target.service_name"
						placeholder="myapp@3001.service"
				/></label>
				<HealthCheckEditor v-model="target.health_check" />
				<ElCheckbox v-model="target.rootless">Использовать systemctl --user</ElCheckbox>
				<ElCheckbox
					:model-value="!!target.haproxy"
					@update:model-value="target.haproxy = $event ? { server_id: target.server_id, socket: '/run/haproxy/admin.sock', backend: '', server: '', wait_seconds: 0 } : undefined"
					>Переключать HAProxy MAINT/READY</ElCheckbox
				>
				<template v-if="target.haproxy">
					<label
						>SSH-сервер HAProxy<ElSelect v-model="target.haproxy.server_id">
							<ElOption
								v-for="s in servers.filter((s) => s.kind === 'ssh' && ((form.owner_id == null && auth.isAdmin) || s.allow_personal_projects))"
								:key="s.id"
								:label="s.name"
								:value="s.id"
							/> </ElSelect
					></label>
					<label>Runtime API socket<ElInput v-model="target.haproxy.socket" /></label>
					<div class="form-row">
						<label
							>Backend<ElInput
								v-model="target.haproxy.backend"
								placeholder="myapp"
						/></label>
						<label
							>Server<ElInput
								v-model="target.haproxy.server"
								placeholder="myapp-3001"
						/></label>
					</div>
					<label
						>Пауза после MAINT, секунд<ElInputNumber
							v-model="target.haproxy.wait_seconds"
							:min="0"
							:max="300"
					/></label>
					<p class="muted">
						На прокси нужны socat, sudo -n и admin socket HAProxy. После READY ожидается UP в HAProxy (до 60 секунд). Настройте check для проверки готовности приложения; без check
						проверяется только systemd.
					</p>
				</template>
				<ElButton
					:disabled="index === 0"
					@click="[form.deploy_targets[index - 1], form.deploy_targets[index]] = [target, form.deploy_targets[index - 1]]"
					>↑ Выше</ElButton
				>
				<ElButton
					type="danger"
					text
					@click="form.deploy_targets.splice(index, 1)"
					>Удалить цель</ElButton
				>
			</div>
			<ElButton @click="form.deploy_targets.push({ server_id: 0, artifact: 'myapp', deploy_path: '', service_name: '', rootless: false })">＋ Добавить цель SSH</ElButton>
			<template v-if="!form.deploy_targets.length">
				<label
					>Сервер для деплоя<ElSelect
						v-model="form.deploy_server_id"
						clearable
						:value-on-clear="null"
						placeholder="Без сервера из каталога"
					>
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
						:rows="3" /></label></template
			><ElButton
				native-type="submit"
				type="primary"
				:loading="busy"
				>Сохранить проект</ElButton
			>
		</form></ElDialog
	>
</template>

<style scoped>
	.project-form {
		max-height: calc(90vh - 100px);
		overflow-y: auto;
		padding-right: 8px;
	}
	.deploy-target label {
		margin: 0;
	}
	.deploy-target h4 {
		margin: 0;
	}
	.deploy-target > .el-button {
		margin: 0;
	}

	.deploy-target {
		border: 1px solid var(--el-border-color);
		border-radius: 8px;
		padding: 16px;
		margin: 16px 0;
		display: grid;
		gap: 12px;
	}
</style>
