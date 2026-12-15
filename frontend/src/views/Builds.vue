<script setup lang="ts">
	// --- External ---
	import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue';
	import { useRouter } from 'vue-router';
	import { ElMessage } from 'element-plus';
	import ru from 'element-plus/es/locale/lang/ru';

	// --- Common ---
	import { http, errorText } from '@/api';
	import { duration } from '@/types';

	// --- Types ---
	import type { Project, Build } from '@/types';

	// --- Stores and composables ---
	import { useBuildsStore } from '@/stores/builds';
	import { useAuthStore } from '@/stores/auth';
	import { useLive } from '@/composables/live';
	import { useWorkspaceActivation } from '@/composables/workspaceActivation';
	import { useUnsavedChanges } from '@/composables/unsavedChanges';

	// --- Components ---
	import PageLayout from '@/components/PageLayout.vue';
	import ProjectIcon from '@/components/ProjectIcon.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import BuildStatusBadge from '@/components/BuildStatusBadge.vue';
	import InfiniteScroll from '@/components/InfiniteScroll.vue';

	// Composables
	const store = useBuildsStore();
	const auth = useAuthStore();
	const router = useRouter();
	const live = useLive(() => store.update());

	// Refs
	const projects = ref<Project[]>([]);
	const error = ref('');
	const trigger = ref(false);
	const triggerProject = ref<number>();
	const triggering = ref(false);
	const { beforeClose } = useUnsavedChanges(
		() => triggerProject.value,
		() => trigger.value
	);
	const filters = reactive({ project_id: '', status: '', environment: '', branch: '', from: '', to: '' });
	const filtersExpanded = ref(false);
	const activeFilterCount = computed(() => Object.values(filters).filter(Boolean).length);

	// Computed
	const runnableProjects = computed(() => projects.value.filter(auth.canRun));
	const running = computed(() => store.items.filter((b) => b.status === 'running').length);

	let loadController: AbortController | undefined;
	onBeforeUnmount(() => loadController?.abort());

	/** Убирает пустые фильтры и переводит даты в ISO-формат для API. */
	function params() {
		return Object.fromEntries(
			Object.entries(filters)
				.filter(([, v]) => v)
				.map(([k, v]) => [k, k === 'from' || k === 'to' ? new Date(v).toISOString() : v])
		);
	}

	/** Загружает первую страницу сборок с текущими фильтрами. */
	async function load() {
		try {
			error.value = '';
			await store.reset(params());
		} catch (e) {
			error.value = errorText(e);
		}
	}

	/** Загружает следующую страницу и отображает ошибку при сбое. */
	async function next() {
		try {
			await store.next();
		} catch (e) {
			error.value = errorText(e);
		}
	}

	/** Отменяет или повторяет сборку, обновляя список либо открывая новую сборку. */
	async function action(b: Build, kind: string) {
		try {
			const { data } = await http.post(`/builds/${b.id}/${kind}`);
			if (kind === 'retry') await router.push(`/builds/${data.build_id}`);
			else await store.update();
		} catch (e) {
			ElMessage.error(errorText(e));
		}
	}

	/** Запускает сборку выбранного проекта и открывает её страницу. */
	async function start() {
		if (!triggerProject.value) return;
		triggering.value = true;
		try {
			const { data } = await http.post('/builds', { project_id: triggerProject.value });
			trigger.value = false;
			await router.push(`/builds/${data.build_id}`);
		} catch (e) {
			ElMessage.error(errorText(e));
		} finally {
			triggering.value = false;
		}
	}

	/** Обновляет доступные проекты без сброса списка сборок, фильтров и пагинации. */
	async function loadProjects() {
		loadController?.abort();
		loadController = new AbortController();
		const { signal } = loadController;
		try {
			const response = await http.get('/projects', { signal });
			if (!signal.aborted) {
				projects.value = response.data.items;
				error.value = '';
			}
		} catch (failure) {
			if (!signal.aborted) error.value = errorText(failure);
		}
	}
	useWorkspaceActivation(loadProjects);
	onMounted(async () => {
		await load();
		await loadProjects();
	});

	let debounce: ReturnType<typeof setTimeout>;

	watch(filters, () => {
		clearTimeout(debounce);
		debounce = setTimeout(load, 300);
	});
</script>

<template>
	<PageLayout class="builds-page">
		<template #header>
			<div class="page-title">
				<div>
					<div class="eyebrow">PIPELINES / ОБЗОР</div>
					<h1>
						Сборки
						<span class="live-state" :class="{ online: live }"><AppIcon name="circle" /> {{ live ? 'Live' : 'Переподключение' }}</span>
					</h1>
					<p class="muted">Отслеживайте путь каждого коммита до развёртывания.</p>
				</div>
				<ElTooltip v-if="runnableProjects.length" content="Запустить сборку" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton type="primary" size="large" @click="trigger = true"><AppIcon name="plus" /> Запустить сборку</ElButton></ElTooltip
				>
			</div>
			<div class="summary-grid">
				<div>
					<small>ЗАГРУЖЕНО СБОРОК</small><strong>{{ store.items.length }}</strong
					><span>в текущей выборке</span>
				</div>
				<div>
					<small>ВЫПОЛНЯЕТСЯ</small><strong class="blue">{{ running }}</strong
					><span>активные пайплайны в выборке</span>
				</div>
				<div>
					<small>В ОЧЕРЕДИ</small><strong>{{ store.items.filter((b) => b.status === 'pending').length }}</strong
					><span>ожидают свободного воркера</span>
				</div>
				<div>
					<small>УСПЕШНО</small><strong class="green">{{ store.items.filter((b) => b.status === 'success').length }}</strong
					><span>завершено в текущей выборке</span>
				</div>
			</div>
			<ElTooltip content="Показать или скрыть фильтры" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
				<span class="filters-toggle-container">
					<ElButton class="filters-toggle" :aria-expanded="filtersExpanded" aria-controls="builds-filters" @click="filtersExpanded = !filtersExpanded">
						<AppIcon name="search" /> Фильтры{{ activeFilterCount ? ` (${activeFilterCount})` : '' }} <AppIcon :name="filtersExpanded ? 'up' : 'down'" />
					</ElButton>
				</span>
			</ElTooltip>
			<ElConfigProvider :locale="ru">
				<div id="builds-filters" class="filters builds-filters" :class="{ expanded: filtersExpanded }">
					<ElSelect v-model="filters.project_id" placeholder="Все проекты" clearable><ElOption v-for="p in projects" :key="p.id" :label="p.name" :value="String(p.id)" /></ElSelect
					><ElSelect v-model="filters.status" placeholder="Все статусы" clearable
						><ElOption v-for="s in ['pending', 'running', 'success', 'failed', 'cancelled', 'cancel_requested']" :key="s" :label="s" :value="s" /></ElSelect
					><ElSelect v-model="filters.environment" placeholder="Окружение" clearable aria-label="Окружение сборок"
						><ElOption label="Staging" value="staging" /><ElOption label="Production" value="production" /></ElSelect
					><ElInput v-model="filters.branch" placeholder="Ветка" clearable /><ElDatePicker
						v-model="filters.from"
						type="datetime"
						format="DD.MM.YYYY HH:mm"
						time-format="HH:mm"
						value-format="YYYY-MM-DDTHH:mm"
						aria-label="С даты"
						placeholder="С даты"
						clearable
					/><ElDatePicker
						v-model="filters.to"
						type="datetime"
						format="DD.MM.YYYY HH:mm"
						time-format="HH:mm"
						value-format="YYYY-MM-DDTHH:mm"
						aria-label="По дату"
						placeholder="По дату"
						clearable
					/>
				</div>
			</ElConfigProvider>
			<div class="section-heading">
				<span>ИСТОРИЯ СБОРОК</span><span>Новые сверху <AppIcon name="down" /></span>
			</div>
		</template>
		<ElAlert v-if="error" :title="error" type="error" />
		<div v-if="!store.items.length && !store.busy" class="empty">
			<span class="empty-icon"><AppIcon name="external" /></span>
			<h2>Здесь начнётся история сборок</h2>
			<p>Добавьте проект и отправьте push из Gitea<br />или запустите первую сборку вручную.</p>
			<ElTooltip v-if="auth.canCreateProjects" content="Перейти к проектам" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton @click="router.push('/projects')"><AppIcon name="dataset" /> Перейти к проектам</ElButton></ElTooltip
			>
		</div>
		<article v-for="b in store.items" :key="b.id" class="build-card" :class="b.status">
			<div class="build-card-main">
				<div class="build-head">
					<RouterLink :to="`/builds/${b.id}`" class="build-name"
						><ProjectIcon :icon="b.project.icon" />{{ b.project.name }}
						<small v-if="b.environment" class="muted">{{ b.environment }}</small>
						<span class="muted">#{{ b.id }}</span></RouterLink
					><BuildStatusBadge :status="b.status" />
				</div>
				<p class="commit-message">{{ b.commit_message || 'Ручной запуск сборки' }}</p>
				<div class="build-meta">
					<span><AppIcon name="branch" /> {{ b.ref }}</span
					><code>{{ b.commit_sha.slice(0, 10) || 'определяется при клонировании' }}</code
					><span>{{ b.commit_author || '—' }}</span
					><span>{{ new Date(b.queued_at).toLocaleString('ru') }}</span>
				</div>
				<div class="mini-steps">
					<span v-for="s in b.steps" :key="s.id" :class="s.status" :title="`${s.name}: ${s.status}`" />
				</div>
			</div>
			<div class="build-card-side">
				<span class="duration"><AppIcon name="clock" /> {{ duration(b.started_at, b.finished_at) }}</span>
				<div>
					<ElTooltip
						v-if="auth.canCancel(b)"
						:content="b.status === 'running' ? 'Остановить' : 'Отменить задачу'"
						:trigger="['hover', 'focus']"
						:trigger-keys="[]"
						:show-after="400"
						><ElButton size="small" @click="action(b, 'cancel')"><AppIcon name="stopping" /> {{ b.status === 'running' ? 'Остановить' : 'Отменить задачу' }}</ElButton></ElTooltip
					><ElTooltip
						v-if="auth.canRun(b.project) && ['failed', 'success', 'cancelled'].includes(b.status)"
						content="Повторить"
						:trigger="['hover', 'focus']"
						:trigger-keys="[]"
						:show-after="400"
						><ElButton size="small" @click="action(b, 'retry')"><AppIcon name="refresh" /> Повторить</ElButton></ElTooltip
					><RouterLink class="open-link" :to="`/builds/${b.id}`">Открыть <AppIcon name="external" /></RouterLink>
				</div>
			</div>
		</article>
		<InfiniteScroll v-if="store.more" @load="next"
			><ElTooltip content="Загрузить ещё" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton :loading="store.busy" @click="next"><AppIcon name="down" /> Загрузить ещё</ElButton></ElTooltip
			></InfiniteScroll
		>
		<p v-else-if="store.items.length" class="end-list">Вся история загружена</p>
	</PageLayout>
	<ElDialog :before-close="beforeClose" v-model="trigger" title="Запуск сборки" width="440px"
		><p>Будет собран последний коммит целевой ветки проекта.</p>
		<ElSelect v-model="triggerProject" placeholder="Выберите проект" style="width: 100%"
			><ElOption v-for="p in runnableProjects" :key="p.id" :label="p.name" :value="p.id" /></ElSelect
		><template #footer
			><ElTooltip content="Запустить сборку выбранного проекта" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton type="primary" :disabled="!triggerProject" :loading="triggering" @click="start"><AppIcon name="build" /> Запустить</ElButton></ElTooltip
			></template
		></ElDialog
	>
</template>

<style scoped lang="scss">
	.page-title,
	.summary-grid {
		margin-bottom: 16px;
	}
	.summary-grid > div {
		padding: 12px 16px;
	}
	.summary-grid strong {
		font-size: 24px;
		margin: 6px 0 4px;
	}
	.filters-toggle-container {
		display: none;
	}
	.builds-filters {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		margin-bottom: 16px;
	}
	.builds-filters :deep(.el-select),
	.builds-filters :deep(.el-input) {
		width: 100%;
		max-width: none;
		min-width: 0;
	}

	.builds-filters :deep(.el-date-editor.el-input) {
		flex-shrink: 0;
		max-width: none;
		min-width: 0;
	}
	@media (min-width: 1400px) {
		.builds-filters {
			grid-template-columns: repeat(6, minmax(0, 1fr));
		}
	}
	@media (max-width: 760px) {
		.page-title {
			flex-direction: row;
			align-items: center;
			flex-wrap: wrap;
			gap: 8px;
			margin-bottom: 12px;
		}
		.eyebrow,
		.page-title p,
		.summary-grid span {
			display: none;
		}
		h1 {
			margin: 0;
		}
		.summary-grid {
			margin-bottom: 12px;
		}
		.summary-grid > div {
			display: flex;
			align-items: center;
			justify-content: space-between;
			gap: 8px;
			padding: 8px 12px;
		}
		.summary-grid > div:nth-child(even) {
			border-right: 0;
		}
		.summary-grid > div:nth-last-child(-n + 2) {
			border-bottom: 0;
		}
		.summary-grid small {
			letter-spacing: 0;
		}
		.summary-grid strong {
			font-size: 20px;
			margin: 0;
		}
		.filters-toggle-container {
			display: block;
			margin-bottom: 12px;
		}
		.builds-filters {
			display: none;
			grid-template-columns: repeat(2, minmax(0, 1fr));
		}
		.builds-filters.expanded {
			display: grid;
		}
	}
</style>
