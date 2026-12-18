<script setup lang="ts">
	// --- External ---
	import { onBeforeUnmount, onMounted, reactive, ref, watchPostEffect } from 'vue';
	import ru from 'element-plus/es/locale/lang/ru';

	// --- Common ---
	import { http, errorText } from '@/api';

	// --- Types ---
	import type { TableInstance } from 'element-plus';
	import type { AuthEvent } from '@/types';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';
	import PageLayout from '@/components/PageLayout.vue';

	const table = ref<TableInstance>();
	const marker = ref<HTMLElement>();
	const items = ref<AuthEvent[]>([]);
	const cursor = ref('');
	const busy = ref(false);
	const error = ref('');
	const filters = reactive({ q: '', event: '', outcome: '', from: null as Date | null, to: null as Date | null });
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
			const { data } = await http.get<{ items: AuthEvent[]; next_cursor: string }>('/auth-events', {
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
		applied = { q: filters.q.trim(), event: filters.event, outcome: filters.outcome };
		if (filters.from) applied.from = filters.from.toISOString();
		if (filters.to) applied.to = filters.to.toISOString();
		void load();
	}

	/** Сбрасывает поиск и показывает последние события. */
	function reset() {
		Object.assign(filters, { q: '', event: '', outcome: '', from: null, to: null });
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
	<PageLayout class="auth-events-page">
		<template #header>
			<div class="page-title">
				<div>
					<div class="eyebrow">WORKSPACE / БЕЗОПАСНОСТЬ</div>
					<h1>Журнал входов</h1>
					<p class="muted">Входы, выходы и неудачные попытки пользователей. Время указано в вашем часовом поясе.</p>
				</div>
				<ElTooltip content="Обновить" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton @click="load()"><AppIcon name="refresh" /> Обновить</ElButton></ElTooltip
				>
			</div>
			<ElConfigProvider :locale="ru">
				<ElForm label-position="top" class="audit-filters" @submit.prevent="search">
					<ElFormItem label="Поиск" class="audit-search">
						<ElInput v-model="filters.q" placeholder="Пользователь, IP или ID запроса" maxlength="256" clearable />
					</ElFormItem>
					<ElFormItem label="Событие">
						<ElSelect v-model="filters.event" aria-label="Событие" clearable placeholder="Все события">
							<ElOption label="Вход" value="auth.login" />
							<ElOption label="Выход" value="auth.logout" />
						</ElSelect>
					</ElFormItem>
					<ElFormItem label="Результат">
						<ElSelect v-model="filters.outcome" aria-label="Результат" clearable placeholder="Все результаты">
							<ElOption label="Успешно" value="success" />
							<ElOption label="Неудачно" value="failure" />
						</ElSelect>
					</ElFormItem>
					<ElFormItem label="С" class="audit-date-filter">
						<ElDatePicker v-model="filters.from" type="datetime" format="DD.MM.YYYY HH:mm" time-format="HH:mm" aria-label="Начало периода" placeholder="Дата и время" clearable />
					</ElFormItem>
					<ElFormItem label="По" class="audit-date-filter">
						<ElDatePicker v-model="filters.to" type="datetime" format="DD.MM.YYYY HH:mm" time-format="HH:mm" aria-label="Конец периода" placeholder="Дата и время" clearable />
					</ElFormItem>
					<ElFormItem class="audit-filter-actions">
						<ElTooltip content="Применить фильтры журнала" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
							><ElButton native-type="submit" type="primary"><AppIcon name="search" /> Найти</ElButton></ElTooltip
						>
						<ElTooltip content="Сбросить фильтры журнала" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
							><ElButton @click="reset"><AppIcon name="broom" /> Сбросить</ElButton></ElTooltip
						>
					</ElFormItem>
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
			aria-label="События авторизации"
		>
			<ElTableColumn label="Время" min-width="175">
				<template #default="{ row }">
					{{ formatTime(row.created_at) }}
				</template>
			</ElTableColumn>
			<ElTableColumn label="Пользователь" min-width="150">
				<template #default="{ row }">
					{{ row.username || 'Не определён' }}
				</template>
			</ElTableColumn>
			<ElTableColumn label="Событие" min-width="100">
				<template #default="{ row }">
					{{ row.event === 'auth.login' ? 'Вход' : 'Выход' }}
				</template>
			</ElTableColumn>
			<ElTableColumn label="Результат" min-width="120">
				<template #default="{ row }">
					<ElTag :type="row.outcome === 'success' ? 'success' : 'danger'">
						{{ row.outcome === 'success' ? 'Успешно' : 'Неудачно' }}
					</ElTag>
				</template>
			</ElTableColumn>
			<ElTableColumn label="Способ" min-width="100">
				<template #default="{ row }">
					{{ row.auth_method === 'password' ? 'Пароль' : row.auth_method === 'zitadel' ? 'Zitadel' : '—' }}
				</template>
			</ElTableColumn>
			<ElTableColumn prop="ip" label="IP-адрес" min-width="140" />
			<ElTableColumn prop="request_id" label="ID запроса" min-width="210" />
			<template #append>
				<div v-if="cursor && !busy && !error" ref="marker" class="audit-scroll-marker" aria-hidden="true" />
			</template>
		</ElTable>
		<div v-if="busy || cursor || error" class="auth-events-footer">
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
	.auth-events-page {
		display: flex;
		flex-direction: column;
		height: 100dvh;
		padding-bottom: 16px;
	}
	.auth-events-page :deep(.page-header) {
		flex-shrink: 0;
	}
	.auth-events-page :deep(.page-layout-body) {
		display: flex;
		flex: 1;
		min-height: 160px;
	}
	.auth-events-page :deep(.page-layout-content) {
		display: flex;
		flex-direction: column;
		flex: 1;
		min-height: 0;
	}
	.el-table {
		flex: 1;
		min-height: 160px;
	}
	.auth-events-footer {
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
