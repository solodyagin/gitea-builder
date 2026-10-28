<script setup lang="ts">
	import { onBeforeUnmount, onMounted, reactive, ref, watchPostEffect } from 'vue';
	import type { TableInstance } from 'element-plus';
	import { http, errorText } from '../api';
	import type { AuditEvent } from '../types';

	const actions: Record<string, string> = {
		'notification.update': 'Настройка уведомлений',
		'notification.test': 'Тестовое уведомление',
		'project.create': 'Создание проекта',
		'project.update': 'Изменение проекта',
		'project.delete': 'Удаление проекта',
		'deploy_server.create': 'Создание сервера',
		'deploy_server.update': 'Изменение сервера',
		'deploy_server.delete': 'Удаление сервера',
		'user.create': 'Создание пользователя',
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
	const cursor = ref('');
	const busy = ref(false);
	const error = ref('');
	const filters = reactive({ q: '', action: '', resource_type: '', environment: '', project_id: '', outcome: '', from: '', to: '' });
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
		if (filters.from) applied.from = new Date(filters.from).toISOString();
		if (filters.to) applied.to = new Date(filters.to).toISOString();
		void load();
	}

	/** Сбрасывает поиск и показывает последние события. */
	function reset() {
		Object.assign(filters, { q: '', action: '', resource_type: '', environment: '', project_id: '', outcome: '', from: '', to: '' });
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

	onMounted(search);
	onBeforeUnmount(() => controller?.abort());
</script>

<template>
	<section class="page">
		<div class="page-title">
			<div>
				<div class="eyebrow">WORKSPACE / БЕЗОПАСНОСТЬ</div>
				<h1>Журнал действий</h1>
				<p class="muted">Изменения настроек и запросы запуска, продвижения и отмены. Успешный API-запрос не означает успешное завершение задания.</p>
			</div>
			<ElButton @click="load()">Обновить</ElButton>
		</div>
		<form
			class="audit-filters"
			@submit.prevent="search"
		>
			<label class="audit-search"
				>Поиск<ElInput
					v-model="filters.q"
					placeholder="Пользователь, IP или ID запроса"
					maxlength="256"
					clearable
			/></label>

			<label
				>Действие<ElSelect
					v-model="filters.action"
					aria-label="Действие"
					clearable
					placeholder="Все действия"
					><ElOption
						v-for="(label, value) in actions"
						:key="value"
						:label="label"
						:value="value" /></ElSelect
			></label>
			<label
				>Объект<ElSelect
					v-model="filters.resource_type"
					aria-label="Объект"
					clearable
					placeholder="Все объекты"
					><ElOption
						v-for="(label, value) in resources"
						:key="value"
						:label="label"
						:value="value" /></ElSelect
			></label>
			<label
				>Окружение<ElSelect
					v-model="filters.environment"
					aria-label="Окружение"
					clearable
					placeholder="Все окружения"
					><ElOption
						label="Staging"
						value="staging" /><ElOption
						label="Production"
						value="production" /></ElSelect
			></label>
			<label
				>ID проекта<ElInput
					v-model="filters.project_id"
					inputmode="numeric"
					maxlength="19"
					placeholder="Все проекты"
			/></label>

			<label
				>Результат<ElSelect
					v-model="filters.outcome"
					aria-label="Результат"
					clearable
					placeholder="Все результаты"
				>
					<ElOption
						label="Успешно"
						value="success"
					/><ElOption
						label="Неудачно"
						value="failure"
					/> </ElSelect
			></label>
			<label
				>С<input
					v-model="filters.from"
					type="datetime-local"
					aria-label="Начало периода"
			/></label>
			<label
				>По<input
					v-model="filters.to"
					type="datetime-local"
					aria-label="Конец периода"
			/></label>
			<ElButton
				native-type="submit"
				type="primary"
				>Найти</ElButton
			>
			<ElButton @click="reset">Сбросить</ElButton>
		</form>
		<ElAlert
			v-if="error"
			:title="error"
			type="error"
			:closable="false"
		/>
		<ElTable
			ref="table"
			height="60vh"
			row-key="id"
			:data="items"
			:empty-text="busy ? 'Загрузка…' : error ? 'Не удалось загрузить журнал' : 'События не найдены'"
			style="width: 100%"
			aria-label="Действия пользователей"
		>
			<ElTableColumn
				label="Время"
				min-width="175"
				><template #default="{ row }">{{ formatTime(row.created_at) }}</template></ElTableColumn
			>
			<ElTableColumn
				label="Пользователь"
				min-width="150"
				><template #default="{ row }">{{ row.actor_type === 'webhook' ? 'Webhook Gitea' : row.username || 'Не определён' }}</template></ElTableColumn
			>

			<ElTableColumn
				label="Действие / объект"
				min-width="230"
				><template #default="{ row }">
					<strong>{{ actions[row.action] || row.action }}</strong>
					<div v-if="row.resource_type !== 'build' || !row.build_id || row.resource_id !== row.build_id">
						{{ resources[row.resource_type] || row.resource_type }} {{ row.resource_id ? `#${row.resource_id}` : '' }}
					</div>
					<small v-if="row.environment">{{ row.environment }}</small>
					<div v-if="row.project_id && row.resource_type !== 'project'">Проект #{{ row.project_id }}</div>
					<RouterLink
						v-if="row.build_id"
						:to="`/builds/${row.build_id}`"
						>Задание #{{ row.build_id }}</RouterLink
					>
					<div v-if="row.duplicate">Повторный запрос</div>
					<div v-if="row.affected_count != null">Отменено заданий: {{ row.affected_count }}</div>
				</template></ElTableColumn
			>
			<ElTableColumn
				label="Поля запроса"
				min-width="210"
				><template #default="{ row }">{{ row.fields?.join(', ') || '—' }}</template></ElTableColumn
			>

			<ElTableColumn
				label="Результат"
				min-width="120"
				><template #default="{ row }"
					><ElTag :type="row.outcome === 'success' ? 'success' : 'danger'">{{ row.outcome === 'success' ? 'Успешно' : 'Неудачно' }}</ElTag></template
				></ElTableColumn
			>
			<ElTableColumn
				prop="status_code"
				label="HTTP"
				min-width="80"
			/>
			<ElTableColumn
				prop="ip"
				label="IP-адрес"
				min-width="140"
			/>
			<ElTableColumn
				prop="request_id"
				label="ID запроса"
				min-width="210"
			/>
			<template #append>
				<div
					v-if="cursor && !busy && !error"
					ref="marker"
					class="audit-scroll-marker"
					aria-hidden="true"
				/>
			</template>
		</ElTable>
		<p
			v-if="busy"
			role="status"
		>
			Загрузка…
		</p>
		<div
			v-if="cursor || error"
			class="load-more"
		>
			<ElButton
				:loading="busy"
				@click="load(!!cursor)"
				>{{ error ? 'Повторить' : 'Загрузить ещё' }}</ElButton
			>
		</div>
	</section>
</template>

<style scoped>
	.audit-scroll-marker {
		height: 1px;
	}
	.audit-filters {
		display: flex;
		flex-wrap: wrap;
		align-items: end;
		gap: 12px;
		margin-bottom: 24px;
	}
	.audit-filters label {
		margin: 0;
		min-width: 160px;
		flex: 1;
	}
	.audit-filters .audit-search {
		flex: 2;
		min-width: 260px;
	}
	.audit-filters .el-select,
	.audit-filters input {
		display: block;
		width: 100%;
		margin-top: 8px;
	}
	.audit-filters input {
		height: 32px;
		padding: 4px 8px;
		border: 1px solid var(--border);
		border-radius: 7px;
		background: var(--surface);
		color: var(--text);
	}
	.audit-filters > .el-button {
		margin: 0;
	}
</style>
