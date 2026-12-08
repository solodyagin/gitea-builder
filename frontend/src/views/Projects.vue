<script setup lang="ts">
	// --- External ---
	import { onBeforeUnmount, onMounted, ref } from 'vue';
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

	const auth = useAuthStore();
	const servers = ref<DeployServer[]>([]);
	const projects = ref<Project[]>([]);
	const error = ref('');
	const origin = location.origin;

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
	<PageLayout>
		<template #header>
			<div class="page-title">
				<div>
					<div class="eyebrow">WORKSPACE / РЕПОЗИТОРИИ</div>
					<h1>Проекты</h1>
					<p class="muted">Настройте источник кода, сборку и сервер развёртывания.</p>
				</div>
				<ElTooltip v-if="auth.canCreateProjects" content="Добавить проект" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton type="primary" size="large" @click="$router.push('/projects/new')"><AppIcon name="plus" /> Добавить проект</ElButton></ElTooltip
				>
			</div>
		</template>
		<ElAlert v-if="error" :title="error" type="error" />
		<div v-if="!projects.length" class="empty">
			<span class="empty-icon"><AppIcon name="dataset" /></span>
			<h2>Подключите первый репозиторий</h2>
			<p>Создайте проект, затем добавьте вебхук в настройках Gitea.</p>
			<ElTooltip v-if="auth.canCreateProjects" content="Добавить проект" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton type="primary" @click="$router.push('/projects/new')"><AppIcon name="plus" /> Добавить проект</ElButton></ElTooltip
			>
		</div>
		<div class="project-grid">
			<article v-for="p in projects" :key="p.id" class="project-card">
				<div class="build-head">
					<h2 class="project-title">
						<ProjectIcon :icon="p.icon" /><span>{{ p.name }}</span>
					</h2>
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
				<footer>
					<ElTooltip content="Уведомления" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton @click="$router.push(`/projects/${p.id}/notifications`)"><AppIcon name="bell" /> Уведомления</ElButton></ElTooltip
					><ElTooltip v-if="auth.canManage(p)" content="Настроить" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton @click="$router.push(`/projects/${p.id}/edit`)"><AppIcon name="settings" /> Настроить</ElButton></ElTooltip
					><ElTooltip v-if="auth.canManage(p)" content="Удалить" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton type="danger" text @click="remove(p)"><AppIcon name="trash" /> Удалить</ElButton></ElTooltip
					>
				</footer>
			</article>
		</div>
	</PageLayout>
</template>

<style scoped lang="scss">
	.project-card footer {
		flex-wrap: wrap;
		gap: 8px;
	}
	.project-card footer :deep(.el-button) {
		margin-left: 0;
	}
</style>
