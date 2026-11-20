<script setup lang="ts">
	// --- External ---
	import { computed, ref, watch } from 'vue';
	import { useRoute, useRouter } from 'vue-router';
	import { ElMessage } from 'element-plus';

	// --- Common ---
	import { http, errorText } from '@/api';
	import { buildTabStatuses, requestHost, workspaceHost } from '@/workspace/bridge';
	import { duration } from '@/types';

	// --- Stores and composables ---
	import { useBuildDetailStore } from '@/stores/builds';
	import { useAuthStore } from '@/stores/auth';
	import { useLive } from '@/composables/live';

	// --- Components ---
	import PageLayout from '@/components/PageLayout.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import BuildStatusBadge from '@/components/BuildStatusBadge.vue';
	import StepTimeline from '@/components/StepTimeline.vue';
	import LogViewer from '@/components/LogViewer.vue';
	import ReleaseHistory from '@/components/ReleaseHistory.vue';
	import BuildArtifacts from '@/components/BuildArtifacts.vue';

	const route = useRoute();
	const router = useRouter();
	const store = useBuildDetailStore();
	const auth = useAuthStore();
	const active = ref<number>();
	const error = ref('');

	const step = computed(() => store.build?.steps.find((s) => s.id === active.value) || store.build?.steps.find((s) => s.status === 'running') || store.build?.steps[0]);

	/** Загружает подробности сборки и отображает ошибку при сбое. */
	async function load() {
		try {
			await store.load(String(route.params.id));
			error.value = '';
		} catch (e) {
			error.value = errorText(e);
		}
	}

	useLive(load);
	watch(
		() => store.build,
		(build) => {
			if (!build || build.id !== Number(route.params.id) || !workspaceHost()) return;
			void requestHost({ type: 'project-title', path: route.fullPath, projectId: build.project.id, name: build.project.name }).catch(() => {});
			const status = buildTabStatuses.find((value) => value === build.status);
			if (status) void requestHost({ type: 'build-status', buildId: build.id, status }).catch(() => {});
		}
	);

	watch(
		() => route.params.id,
		() => {
			store.build = null;
			active.value = undefined;
			void load();
		},
		{ immediate: true }
	);

	/** Выполняет действие над сборкой и обновляет страницу либо открывает повторную сборку. */
	async function action(kind: string) {
		try {
			const { data } = await http.post(`/builds/${store.build?.id}/${kind}`);
			if (kind === 'retry') await router.push(`/builds/${data.build_id}`);
			else await load();
		} catch (e) {
			ElMessage.error(errorText(e));
		}
	}
</script>

<template>
	<PageLayout>
		<template #header>
			<div v-if="store.build" class="page-title">
				<div>
					<div class="eyebrow">PIPELINE / #{{ store.build.id }}</div>
					<h1>{{ store.build.project.name }} <BuildStatusBadge :status="store.build.status" /></h1>
					<p v-if="store.build.environment">
						Окружение: <strong>{{ store.build.environment }}</strong>
					</p>
					<p class="commit-message">{{ store.build.commit_message || 'Ручной запуск сборки' }}</p>
					<div class="build-meta">
						<span><AppIcon name="branch" />{{ store.build.ref }}</span
						><code>{{ store.build.commit_sha.slice(0, 12) || 'SHA ещё не определён' }}</code
						><span>{{ store.build.commit_author }}</span
						><span><AppIcon name="clock" />{{ duration(store.build.started_at, store.build.finished_at) }}</span>
					</div>
				</div>
				<div class="actions">
					<ElTooltip v-if="auth.canManage(store.build.project)" content="Открыть настройки проекта" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton @click="router.push(`/projects/${store.build.project.id}/edit`)"><AppIcon name="settings" /> Проект</ElButton></ElTooltip
					>
					<ElTooltip
						v-if="auth.canCancel(store.build)"
						:content="store.build.status === 'running' ? 'Остановить' : 'Отменить задачу'"
						:trigger="['hover', 'focus']"
						:trigger-keys="[]"
						:show-after="400"
						><ElButton @click="action('cancel')"
							><AppIcon name="stopping" />
							{{ store.build.status === 'running' ? 'Остановить' : 'Отменить задачу' }}
						</ElButton></ElTooltip
					>
					<ElTooltip
						v-if="
							auth.canRun(store.build.project) &&
							(store.build.environment !== 'production' || auth.canManage(store.build.project)) &&
							['success', 'failed', 'cancelled'].includes(store.build.status)
						"
						content="Повторить"
						:trigger="['hover', 'focus']"
						:trigger-keys="[]"
						:show-after="400"
						><ElButton @click="action('retry')"
							><AppIcon name="refresh" />
							Повторить
						</ElButton></ElTooltip
					>
					<a
						:href="store.build.project.repo_url.replace(/\.git$/, '') + (store.build.commit_sha ? '/commit/' + store.build.commit_sha : '')"
						target="_blank"
						rel="noopener noreferrer"
						class="open-link"
					>
						Gitea <AppIcon name="external" />
					</a>
				</div>
			</div>
		</template>
		<ElAlert v-if="error" :title="error" type="error" />
		<template v-if="store.build">
			<p v-if="store.build.source_release_id" class="muted">
				{{ store.build.promotion ? 'Продвижение релиза' : 'Откат к релизу' }} #{{ store.build.source_release_id }} без пересборки
			</p>
			<ElAlert v-if="store.build.cancel_reason" :title="store.build.cancel_reason" type="warning" :closable="false" />
			<div class="detail-grid">
				<div class="steps-panel">
					<div class="section-heading">ШАГИ ПАЙПЛАЙНА</div>
					<StepTimeline :steps="store.build.steps" :active="step?.id" @select="active = $event.id" />
				</div>
				<LogViewer v-if="step" :key="`${store.build.id}-${step.id}`" :build-id="store.build.id" :step="step" />
			</div>
			<BuildArtifacts :build-id="store.build.id" :status="store.build.status" :expired-at="store.build.artifacts_expired_at" />
			<ReleaseHistory :project="store.build.project" />
		</template>
	</PageLayout>
</template>
