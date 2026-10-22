<script setup lang="ts">
	import { computed, ref, watch } from 'vue';
	import { useRoute, useRouter } from 'vue-router';
	import { ElMessage } from 'element-plus';
	import { http, errorText } from '../api';
	import { useBuildDetailStore } from '../stores/builds';
	import { useAuthStore } from '../stores/auth';
	import { useLive } from '../live';
	import { duration } from '../types';
	import BuildStatusBadge from '../components/BuildStatusBadge.vue';
	import StepTimeline from '../components/StepTimeline.vue';
	import LogViewer from '../components/LogViewer.vue';

	const route = useRoute(),
		router = useRouter(),
		store = useBuildDetailStore(),
		auth = useAuthStore(),
		active = ref<number>(),
		error = ref('');

	const step = computed(() => store.build?.steps.find((s) => s.id === active.value) || store.build?.steps.find((s) => s.status === 'running') || store.build?.steps[0]);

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
		() => route.params.id,
		() => {
			store.build = null;
			active.value = undefined;
			void load();
		},
		{ immediate: true }
	);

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
	<section class="page">
		<RouterLink
			to="/builds"
			class="back-link"
			>← Все сборки</RouterLink
		><ElAlert
			v-if="error"
			:title="error"
			type="error"
		/><template v-if="store.build"
			><div class="page-title">
				<div>
					<div class="eyebrow">PIPELINE / #{{ store.build.id }}</div>
					<h1>{{ store.build.project.name }} <BuildStatusBadge :status="store.build.status" /></h1>
					<p>{{ store.build.commit_message || 'Ручной запуск сборки' }}</p>
					<div class="build-meta">
						<span>⑂ {{ store.build.ref }}</span
						><code>{{ store.build.commit_sha.slice(0, 12) || 'SHA ещё не определён' }}</code
						><span>{{ store.build.commit_author }}</span
						><span>◷ {{ duration(store.build.started_at, store.build.finished_at) }}</span>
					</div>
				</div>
				<div class="actions">
					<ElButton
						v-if="auth.canCancel(store.build)"
						@click="action('cancel')"
						>{{ store.build.status === 'running' ? 'Остановить' : 'Отменить задачу' }}</ElButton
					><ElButton
						v-if="auth.canRun(store.build.project) && ['success', 'failed', 'cancelled'].includes(store.build.status)"
						@click="action('retry')"
						>Повторить</ElButton
					><a
						:href="store.build.project.repo_url.replace(/\.git$/, '') + (store.build.commit_sha ? '/commit/' + store.build.commit_sha : '')"
						target="_blank"
						rel="noopener noreferrer"
						class="open-link"
						>Gitea ↗</a
					>
				</div>
			</div>
			<ElAlert
				v-if="store.build.cancel_reason"
				:title="store.build.cancel_reason"
				type="warning"
				:closable="false" />
			<div class="detail-grid">
				<div class="steps-panel">
					<div class="section-heading">ШАГИ ПАЙПЛАЙНА</div>
					<StepTimeline
						:steps="store.build.steps"
						:active="step?.id"
						@select="active = $event.id"
					/>
				</div>
				<LogViewer
					v-if="step"
					:key="`${store.build.id}-${step.id}`"
					:build-id="store.build.id"
					:step="step"
				/></div
		></template>
	</section>
</template>
