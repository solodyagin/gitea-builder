<script setup lang="ts">
	// --- External ---
	import { onBeforeUnmount, onMounted, reactive, ref, watchPostEffect } from 'vue';
	import ru from 'element-plus/es/locale/lang/ru';

	// --- Common ---
	import { http, errorText } from '@/api';

	// --- Types ---
	import type { TableInstance } from 'element-plus';
	import type { AuditEvent, Project } from '@/types';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';
	import PageLayout from '@/components/PageLayout.vue';

	const actions: Record<string, string> = {
		'publication.update': 'Настройка публикации артефакта',
		'publication.issue': 'Выпуск токена скачивания',
		'publication.revoke': 'Отзыв токена скачивания',
		'notification.update': 'Настройка уведомлений',
		'notification.test': 'Тестовое уведомление',
		'notification.personal.update': 'Личные настройки писем',
		'notification.email.request': 'Запрос подтверждения email',
		'notification.email.confirm': 'Подтверждение email',
		'notification.subscription.update': 'Личная подписка проекта',
		'notification.unsubscribe': 'Отписка от писем',
		'project.create': 'Создание проекта',
		'project.update': 'Изменение проекта',
		'project.delete': 'Удаление проекта',
		'deploy_server.test': 'Проверка SSH-соединения',
		'deploy_server.create': 'Создание сервера',
		'deploy_server.update': 'Изменение сервера',
		'deploy_server.delete': 'Удаление сервера',
		'user.create': 'Создание пользователя',
		'user.zitadel.create': 'Автосоздание из Zitadel',
		'user.zitadel.sync': 'Синхронизация прав Zitadel',
		'user.update': 'Изменение пользователя',
		'user.password': 'Смена пароля',
		'build.trigger': 'Запуск сборки',
		'build.webhook': 'Запуск через Gitea',
		'build.retry': 'Повтор задания',
		'build.cancel': 'Отмена задания',
		'release.promote': 'Продвижение релиза',
		'release.rollback': 'Откат релиза',
		'release.pin': 'Закрепление релиза',
		'release.unpin': 'Снятие закрепления',
		'queue.clear': 'Очистка очереди',
		'storage.cleanup': 'Очистка файлов',
		'storage.preview': 'Предпросмотр очистки',
	};
	const resources: Record<string, string> = {
		project: 'Проект',
		build: 'Задание',
		release: 'Релиз',
		user: 'Пользователь',
		deploy_server: 'Сервер',
		queue: 'Очередь',
		storage: 'Хранилище',
	};
	const table = ref<TableInstance>();
	const marker = ref<HTMLElement>();
	const items = ref<AuditEvent[]>([]);
	const projects = ref(new Map<number, string>());
	let projectsController: AbortController | undefined;

	/** Имена дополняют журнал независимо от доступности справочника проектов. */
	async function loadProjects() {
		projectsController?.abort();
		const request = new AbortController();
		projectsController = request;
		try {
			const { data } = await http.get<{ items: Project[] }>('/projects', { signal: request.signal });
			if (!request.signal.aborted) projects.value = new Map(data.items.map((project) => [project.id, project.name]));
		} catch {
			// Ошибка справочника не скрывает события; остаются идентификаторы проектов.
		}
	}

	function projectID(projectId: number | null, resourceType: string, resourceId: number | null) {
		return projectId || (resourceType === 'project' ? resourceId : null);
	}

	function refresh() {
		void loadProjects();
		void load();
	}
	const cursor = ref('');
	const busy = ref(false);
	const error = ref('');
	const filters = reactive({ q: '', action: '', resource_type: '', environment: '', project_id: '', outcome: '', from: null as Date | null, to: null as Date | null });
	let applied: Record<string, string> = {};
	let controller: AbortController | undefined;

	/** Загружает страницу применённого поиска; отменённый запрос не заменяет новые результаты. */
	async function load(more = false) {
		if (more && (busy.value || !cursor.value)) return;
		controller?.abort();
		if (!more) {
			items.value = [];
			cursor.value = '';
			table.value?.setScrollTop(0);
		}
		const request = new AbortController();
		controller = request;
		busy.value = true;
		error.value = '';
		try {
			const { data } = await http.get<{ items: AuditEvent[]; next_cursor: string }>('/audit-events', {
				params: { ...applied, cursor: more ? cursor.value : undefined },
				signal: request.signal,
			});
			if (request.signal.aborted) return;
			items.value = more ? [...items.value, ...data.items] : data.items;
			cursor.value = data.next_cursor;
		} catch (failure) {
			if (!request.signal.aborted) error.value = errorText(failure);
		} finally {
			if (controller === request) busy.value = false;
		}
	}

	/** Применяет фильтры и начинает поиск с первой страницы. */
	function search() {
		applied = {
			q: filters.q.trim(),
			action: filters.action,
			resource_type: filters.resource_type,
			environment: filters.environment,
			project_id: filters.project_id,
			outcome: filters.outcome,
		};
		if (filters.from) applied.from = filters.from.toISOString();
		if (filters.to) applied.to = filters.to.toISOString();
		void load();
	}

	/** Сбрасывает поиск и показывает последние события. */
	function reset() {
		Object.assign(filters, { q: '', action: '', resource_type: '', environment: '', project_id: '', outcome: '', from: null, to: null });
		search();
	}

	/** Форматирует время события в часовом поясе браузера. */
	function formatTime(value: string) {
		return new Date(value).toLocaleString('ru-RU');
	}

	// После каждой страницы наблюдаем заново: видимый маркер должен заполнить короткую таблицу.
	watchPostEffect((cleanup) => {
		if (!marker.value || busy.value || error.value || !cursor.value) return;
		const root = marker.value.closest('.el-scrollbar__wrap');
		if (!root) return;
		let active = true;
		const observer = new IntersectionObserver(
			(entries) => {
				if (active && entries.some((entry) => entry.isIntersecting)) void load(true);
			},
			{ root, rootMargin: '0px 0px 200px 0px' }
		);
		observer.observe(marker.value);
		cleanup(() => {
			active = false;
			observer.disconnect();
		});
	});

	onMounted(() => {
		search();
		void loadProjects();
	});
	onBeforeUnmount(() => {
		controller?.abort();
		projectsController?.abort();
	});
</script>

<template>
	<PageLayout class="audit-page">
		<template #header>
			<div class="page-title">
				<div>
					<div class="eyebrow">WORKSPACE / БЕЗОПАСНОСТЬ</div>
					<h1>Журнал действий</h1>
					<p class="muted">Изменения настроек и запросы запуска, продвижения и отмены. Успешный API-запрос не означает успешное завершение задания.</p>
				</div>
				<ElTooltip content="Обновить" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton @click="refresh"><AppIcon name="refresh" /> Обновить</ElButton></ElTooltip
				>
			</div>
			<ElConfigProvider :locale="ru">
				<ElForm label-position="top" class="audit-filters" @submit.prevent="search">
					<ElFormItem class="audit-search" label="Поиск"><ElInput v-model="filters.q" placeholder="Пользователь, IP или ID запроса" maxlength="256" clearable /></ElFormItem>

					<ElFormItem label="Действие"
						><ElSelect v-model="filters.action" aria-label="Действие" clearable placeholder="Все действия"
							><ElOption v-for="(label, value) in actions" :key="value" :label="label" :value="value" /></ElSelect
					></ElFormItem>
					<ElFormItem label="Объект"
						><ElSelect v-model="filters.resource_type" aria-label="Объект" clearable placeholder="Все объекты"
							><ElOption v-for="(label, value) in resources" :key="value" :label="label" :value="value" /></ElSelect
					></ElFormItem>
					<ElFormItem label="Окружение"
						><ElSelect v-model="filters.environment" aria-label="Окружение" clearable placeholder="Все окружения"
							><ElOption label="Staging" value="staging" /><ElOption label="Production" value="production" /></ElSelect
					></ElFormItem>
					<ElFormItem label="ID проекта"><ElInput v-model="filters.project_id" inputmode="numeric" maxlength="19" placeholder="Все проекты" /></ElFormItem>

					<ElFormItem label="Результат"
						><ElSelect v-model="filters.outcome" aria-label="Результат" clearable placeholder="Все результаты">
							<ElOption label="Успешно" value="success" /><ElOption label="Неудачно" value="failure" /> </ElSelect
					></ElFormItem>
					<ElFormItem class="audit-date-filter" label="С"
						><ElDatePicker v-model="filters.from" type="datetime" format="DD.MM.YYYY HH:mm" time-format="HH:mm" aria-label="Начало периода" placeholder="Дата и время" clearable
					/></ElFormItem>
					<ElFormItem class="audit-date-filter" label="По"
						><ElDatePicker v-model="filters.to" type="datetime" format="DD.MM.YYYY HH:mm" time-format="HH:mm" aria-label="Конец периода" placeholder="Дата и время" clearable
					/></ElFormItem>
					<ElFormItem class="audit-filter-actions"
						><ElTooltip content="Применить фильтры журнала" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
							><ElButton native-type="submit" type="primary"><AppIcon name="search" /> Найти</ElButton></ElTooltip
						>
						<ElTooltip content="Сбросить фильтры журнала" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
							><ElButton @click="reset"><AppIcon name="broom" /> Сбросить</ElButton></ElTooltip
						></ElFormItem
					>
				</ElForm>
			</ElConfigProvider>
		</template>
		<ElAlert v-if="error" :title="error" type="error" :closable="false" />
		<ElTable
			ref="table"
			height="100%"
			row-key="id"
			:data="items"
			:empty-text="busy ? 'Загрузка…' : error ? 'Не удалось загрузить журнал' : 'События не найдены'"
			style="width: 100%"
			aria-label="Действия пользователей"
		>
			<ElTableColumn label="Время" min-width="175"
				><template #default="{ row }">{{ formatTime(row.created_at) }}</template></ElTableColumn
			>
			<ElTableColumn label="Пользователь" min-width="150"
				><template #default="{ row }">{{ row.actor_type === 'webhook' ? 'Webhook Gitea' : row.username || 'Не определён' }}</template></ElTableColumn
			>

			<ElTableColumn label="Действие / объект" min-width="230"
				><template #default="{ row }">
					<strong>{{ actions[row.action] || row.action }}</strong>
					<div v-if="row.resource_type !== 'project' && (row.resource_type !== 'build' || !row.build_id || row.resource_id !== row.build_id)">
						{{ resources[row.resource_type] || row.resource_type }} {{ row.resource_id ? `#${row.resource_id}` : '' }}
					</div>
					<small v-if="row.environment">{{ row.environment }}</small>
					<div v-if="projectID(row.project_id, row.resource_type, row.resource_id)">
						<RouterLink
							v-if="projects.has(projectID(row.project_id, row.resource_type, row.resource_id)!)"
							:to="`/projects/${projectID(row.project_id, row.resource_type, row.resource_id)}/edit`"
							>Проект {{ projects.get(projectID(row.project_id, row.resource_type, row.resource_id)!) }}</RouterLink
						>
						<span v-else>Проект #{{ projectID(row.project_id, row.resource_type, row.resource_id) }}</span>
					</div>
					<RouterLink v-if="row.build_id" :to="`/builds/${row.build_id}`">Задание #{{ row.build_id }}</RouterLink>
					<div v-if="row.duplicate">Повторный запрос</div>
					<div v-if="row.affected_count != null">Отменено заданий: {{ row.affected_count }}</div>
				</template></ElTableColumn
			>

			<ElTableColumn label="Результат" min-width="120"
				><template #default="{ row }"
					><ElTag :type="row.outcome === 'success' ? 'success' : 'danger'">{{ row.outcome === 'success' ? 'Успешно' : 'Неудачно' }}</ElTag></template
				></ElTableColumn
			>
			<ElTableColumn prop="status_code" label="HTTP" min-width="80" />
			<ElTableColumn prop="ip" label="IP-адрес" min-width="140" />
			<ElTableColumn prop="request_id" label="ID запроса" min-width="210" />
			<template #append>
				<div v-if="cursor && !busy && !error" ref="marker" class="audit-scroll-marker" aria-hidden="true" />
			</template>
		</ElTable>
		<div v-if="busy || cursor || error" class="audit-footer">
			<p v-if="busy" role="status">Загрузка…</p>
			<div v-if="cursor || error" class="load-more">
				<ElTooltip :content="error ? 'Повторить' : 'Загрузить ещё'" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton :loading="busy" @click="load(!!cursor)"><AppIcon name="refresh" /> {{ error ? 'Повторить' : 'Загрузить ещё' }}</ElButton></ElTooltip
				>
			</div>
		</div>
	</PageLayout>
</template>

<style scoped lang="scss">
	.audit-page {
		display: flex;
		flex-direction: column;
		height: 100dvh;
		padding-bottom: 16px;
	}
	.audit-page :deep(.page-header) {
		flex-shrink: 0;
	}
	.audit-page :deep(.page-layout-body) {
		display: flex;
		flex: 1;
		min-height: 160px;
	}
	.audit-page :deep(.page-layout-content) {
		display: flex;
		flex-direction: column;
		flex: 1;
		min-height: 0;
	}
	.el-table {
		flex: 1;
		min-height: 160px;
	}
	.audit-footer {
		flex-shrink: 0;
		margin-top: 12px;
		p {
			margin: 0 0 8px;
		}
		.load-more {
			margin: 0;
			padding: 0;
		}
	}
	.audit-scroll-marker {
		height: 1px;
	}
	.audit-filters {
		display: flex;
		flex-wrap: wrap;
		align-items: end;
		gap: 10px;
		margin-bottom: 16px;
	}
	.audit-filters > .el-form-item {
		margin: 0;
		min-width: min(160px, 100%);
		flex: 1;
	}
	.audit-filters > .audit-search {
		flex: 2;
		min-width: min(260px, 100%);
	}
	.audit-filters > .audit-date-filter {
		min-width: min(220px, 100%);
	}
	.audit-filters .el-select,
	.audit-filters :deep(.el-date-editor) {
		width: 100%;
	}
	.audit-filters > .audit-filter-actions {
		flex: 0 0 auto;
	}
</style>
