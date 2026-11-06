<script setup lang="ts">
	import ProjectIcon from '@/components/ProjectIcon.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import { onMounted, ref } from 'vue';
	import { ElMessage, ElMessageBox } from 'element-plus';
	import { http, errorText } from '@/api';
	import type { Project, DeployServer } from '@/types';
	import { useAuthStore } from '@/stores/auth';

	const auth = useAuthStore();
	const servers = ref<DeployServer[]>([]);
	const projects = ref<Project[]>([]);
	const error = ref('');
	const origin = location.origin;

	/** Загружает доступные проекты и серверы для подписей карточек. */
	async function load() {
		try {
			projects.value = (await http.get('/projects')).data.items;
			servers.value = (await http.get('/deploy-servers')).data.items;
		} catch (failure) {
			error.value = errorText(failure);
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
			<ElButton v-if="auth.canCreateProjects" type="primary" size="large" @click="$router.push('/projects/new')"><AppIcon name="plus" /> Добавить проект</ElButton>
		</div>
		<ElAlert v-if="error" :title="error" type="error" />
		<div v-if="!projects.length" class="empty">
			<span class="empty-icon"><AppIcon name="dataset" /></span>
			<h2>Подключите первый репозиторий</h2>
			<p>Создайте проект, затем добавьте вебхук в настройках Gitea.</p>
			<ElButton v-if="auth.canCreateProjects" type="primary" @click="$router.push('/projects/new')">Добавить проект</ElButton>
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
				<footer v-if="auth.canManage(p)">
					<ElButton @click="$router.push(`/projects/${p.id}/notifications`)"><AppIcon name="bell" /> Уведомления</ElButton
					><ElButton @click="$router.push(`/projects/${p.id}/edit`)"><AppIcon name="settings" /> Настроить</ElButton
					><ElButton type="danger" text @click="remove(p)"><AppIcon name="trash" /> Удалить</ElButton>
				</footer>
			</article>
		</div>
	</section>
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
