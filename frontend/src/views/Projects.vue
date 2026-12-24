<script setup lang="ts">
	// --- External ---
	import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
	import { RouterLink } from 'vue-router';
	import { ElMessage } from 'element-plus';

	// --- Common ---
	import { confirmation } from '@/confirmation';
	import { http, errorText } from '@/api';

	// --- Types ---
	import type { Project, DeployServer } from '@/types';

	// --- Stores and composables ---
	import { useWorkspaceActivation } from '@/composables/workspaceActivation';
	import { useAuthStore } from '@/stores/auth';

	// --- Components ---
	import PageLayout from '@/components/PageLayout.vue';
	import ProjectIcon from '@/components/ProjectIcon.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import ProjectActions from '@/components/ProjectActions.vue';

	const auth = useAuthStore();
	const servers = ref<DeployServer[]>([]);
	const projects = ref<Project[]>([]);
	const error = ref('');
	const origin = location.origin;

	const viewMode = ref<'cards' | 'list'>('cards');

	// При смене пользователя восстанавливаем только его предпочтение; запрет хранилища не мешает просмотру.
	watch(
		() => auth.user?.id,
		(userID) => {
			viewMode.value = 'cards';
			if (userID == null) return;
			try {
				if (localStorage.getItem(`builder_projects_view_${userID}`) === 'list') viewMode.value = 'list';
			} catch {
				// Режим остаётся локальным состоянием страницы.
			}
		},
		{ immediate: true }
	);

	/** Меняет представление без повторной загрузки и по возможности сохраняет выбор пользователя. */
	function changeView(value: string | number | boolean | undefined) {
		if (value !== 'cards' && value !== 'list') return;
		viewMode.value = value;
		if (auth.user?.id == null) return;
		try {
			localStorage.setItem(`builder_projects_view_${auth.user.id}`, value);
		} catch {
			// Недоступное хранилище не блокирует переключение.
		}
	}

	/** Возвращает одинаковую подпись принадлежности для карточки и строки таблицы. */
	function accessLabel(project: Project) {
		return project.owner_id == null ? 'Общий' : project.owner_id === auth.user?.id ? 'Мой проект' : 'Личный проект';
	}

	/** Описывает назначение деплоя по данным проекта и доступному каталогу серверов. */
	function deploymentLabel(project: Project) {
		return project.deploy_targets?.length
			? project.deploy_targets.length + ' целей (последовательно)'
			: project.deploy_server_id
				? servers.value.find((server) => server.id === project.deploy_server_id)?.name || 'Сервер #' + project.deploy_server_id
				: project.deploy_host || 'Только сборка';
	}

	let loadController: AbortController | undefined;
	onBeforeUnmount(() => loadController?.abort());

	/** Загружает доступные проекты и серверы для подписей карточек. */
	async function load() {
		loadController?.abort();
		loadController = new AbortController();
		const { signal } = loadController;
		try {
			const projectResponse = await http.get('/projects', { signal });
			const serverResponse = await http.get('/deploy-servers', { signal });
			if (!signal.aborted) {
				projects.value = projectResponse.data.items;
				servers.value = serverResponse.data.items;
				error.value = '';
			}
		} catch (failure) {
			if (!signal.aborted) error.value = errorText(failure);
		}
	}

	/** Удаляет проект после подтверждения и обновляет список. */
	async function remove(p: Project) {
		try {
			await confirmation.confirm(`Удалить проект «${p.name}»?`, 'Удаление', { type: 'warning' });
			await http.delete(`/projects/${p.id}`);
			await load();
		} catch (e) {
			if (e !== 'cancel' && e !== 'close') ElMessage.error(errorText(e));
		}
	}

	useWorkspaceActivation(load);
	onMounted(load);
</script>

<template>
	<PageLayout class="projects-page">
		<template #header>
			<div class="page-title">
				<div>
					<div class="eyebrow">WORKSPACE / РЕПОЗИТОРИИ</div>
					<h1>Проекты</h1>
					<p class="muted">Настройте источник кода, сборку и сервер развёртывания.</p>
				</div>
				<div class="project-toolbar">
					<ElRadioGroup :model-value="viewMode" aria-label="Режим просмотра проектов" @update:model-value="changeView">
						<ElRadioButton value="cards"><AppIcon name="dataset" /> Карточки</ElRadioButton>
						<ElRadioButton value="list"><AppIcon name="legend" /> Список</ElRadioButton>
					</ElRadioGroup>
					<ElButton v-if="auth.canCreateProjects" type="primary" size="large" @click="$router.push('/projects/new')"><AppIcon name="plus" /> Добавить проект</ElButton>
				</div>
			</div>
		</template>
		<ElAlert v-if="error" :title="error" type="error" />
		<div v-if="!projects.length" class="empty">
			<span class="empty-icon"><AppIcon name="dataset" /></span>
			<h2>Подключите первый репозиторий</h2>
			<p>Создайте проект, затем добавьте вебхук в настройках Gitea.</p>
			<ElButton v-if="auth.canCreateProjects" type="primary" @click="$router.push('/projects/new')"><AppIcon name="plus" /> Добавить проект</ElButton>
		</div>
		<div v-else-if="viewMode === 'cards'" class="project-grid">
			<article v-for="p in projects" :key="p.id" class="project-card">
				<div class="build-head">
					<h2 class="project-title">
						<component :is="auth.canManage(p) ? RouterLink : 'span'" :to="auth.canManage(p) ? `/projects/${p.id}/edit` : undefined" class="project-name">
							<ProjectIcon :icon="p.icon" /><span>{{ p.name }}</span>
						</component>
					</h2>
					<ElTag>{{ accessLabel(p) }}</ElTag>
					<span class="branch"><AppIcon name="branch" /> {{ p.target_branch }}</span>
				</div>
				<p class="muted repo-url">{{ p.repo_url }}</p>
				<dl>
					<dt>Деплой</dt>
					<dd>{{ deploymentLabel(p) }}</dd>
				</dl>
				<div class="webhook-info">
					<small>WEBHOOK URL</small><code>{{ origin }}/api/webhook/{{ p.id }}</code>
					<p>Gitea → Settings → Webhooks → Gitea. Выберите POST, application/json и событие Push; укажите секрет проекта.</p>
				</div>
				<footer><ProjectActions :project="p" @remove="remove(p)" /></footer>
			</article>
		</div>
		<ElTable v-else :data="projects" row-key="id" class="project-table" aria-label="Список проектов" style="width: 100%">
			<!-- @vue-generic {Project} -->
			<ElTableColumn type="expand" width="48">
				<template #default="{ row }">
					<div class="webhook-info project-webhook">
						<small>WEBHOOK URL</small><code>{{ origin }}/api/webhook/{{ row.id }}</code>
						<p>Gitea → Settings → Webhooks → Gitea. Выберите POST, application/json и событие Push; укажите секрет проекта.</p>
					</div>
				</template>
			</ElTableColumn>
			<!-- @vue-generic {Project} -->
			<ElTableColumn label="Проект" min-width="300">
				<template #default="{ row }">
					<component :is="auth.canManage(row) ? RouterLink : 'div'" :to="auth.canManage(row) ? `/projects/${row.id}/edit` : undefined" class="project-title project-name">
						<ProjectIcon :icon="row.icon" /><strong>{{ row.name }}</strong>
					</component>
					<div class="muted repo-url">{{ row.repo_url }}</div>
				</template>
			</ElTableColumn>
			<!-- @vue-generic {Project} -->
			<ElTableColumn label="Доступ" min-width="155"
				><template #default="{ row }"
					><ElTag>{{ accessLabel(row) }}</ElTag></template
				></ElTableColumn
			>
			<!-- @vue-generic {Project} -->
			<ElTableColumn label="Ветка" min-width="145"
				><template #default="{ row }"
					><span class="project-branch"><AppIcon name="branch" /> {{ row.target_branch }}</span></template
				></ElTableColumn
			>
			<!-- @vue-generic {Project} -->
			<ElTableColumn label="Деплой" min-width="210"
				><template #default="{ row }">{{ deploymentLabel(row) }}</template></ElTableColumn
			>
			<!-- @vue-generic {Project} -->
			<ElTableColumn label="Действия" width="160"
				><template #default="{ row }"><ProjectActions :project="row" compact @remove="remove(row)" /></template
			></ElTableColumn>
		</ElTable>
	</PageLayout>
</template>

<style scoped lang="scss">
	.page-title {
		margin-bottom: 16px;
	}

	.project-card footer {
		flex-wrap: wrap;
		gap: 8px;
	}
	.project-toolbar {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 12px;
	}
	.projects-page :deep(.page-layout-body),
	.project-table {
		min-width: 0;
		max-width: 100%;
	}
	.project-name {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
		max-width: 100%;
		color: inherit;
	}
	a.project-name:hover,
	a.project-name:focus-visible {
		color: var(--el-color-primary);
		text-decoration: underline;
	}
	.project-table .project-title {
		font-size: inherit;
		margin: 0 0 4px;
	}
	.project-table .project-title strong,
	.project-table .repo-url,
	.project-branch {
		overflow-wrap: anywhere;
	}
	.project-table :deep(.el-table__expanded-cell) {
		padding: 16px;
	}
	.project-webhook {
		padding: 16px;
	}
	.project-webhook code {
		overflow-wrap: anywhere;
	}
</style>
