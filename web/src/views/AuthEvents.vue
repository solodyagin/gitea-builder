<script setup lang="ts">
	import { onBeforeUnmount, onMounted, reactive, ref, watchPostEffect } from 'vue';
	import type { TableInstance } from 'element-plus';
	import { http, errorText } from '../api';
	import type { AuthEvent } from '../types';

	const table = ref<TableInstance>();
	const marker = ref<HTMLElement>();
	const items = ref<AuthEvent[]>([]);
	const cursor = ref('');
	const busy = ref(false);
	const error = ref('');
	const filters = reactive({ q: '', event: '', outcome: '', from: '', to: '' });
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
		if (filters.from) applied.from = new Date(filters.from).toISOString();
		if (filters.to) applied.to = new Date(filters.to).toISOString();
		void load();
	}

	/** Сбрасывает поиск и показывает последние события. */
	function reset() {
		Object.assign(filters, { q: '', event: '', outcome: '', from: '', to: '' });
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
				<h1>Журнал входов</h1>
				<p class="muted">Входы, выходы и неудачные попытки пользователей. Время указано в вашем часовом поясе.</p>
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
				>Событие<ElSelect
					v-model="filters.event"
					aria-label="Событие"
					clearable
					placeholder="Все события"
				>
					<ElOption
						label="Вход"
						value="auth.login"
					/><ElOption
						label="Выход"
						value="auth.logout"
					/> </ElSelect
			></label>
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
			aria-label="События авторизации"
		>
			<ElTableColumn
				label="Время"
				min-width="175"
				><template #default="{ row }">{{ formatTime(row.created_at) }}</template></ElTableColumn
			>
			<ElTableColumn
				label="Пользователь"
				min-width="150"
				><template #default="{ row }">{{ row.username || 'Не определён' }}</template></ElTableColumn
			>
			<ElTableColumn
				label="Событие"
				min-width="100"
				><template #default="{ row }">{{ row.event === 'auth.login' ? 'Вход' : 'Выход' }}</template></ElTableColumn
			>
			<ElTableColumn
				label="Результат"
				min-width="120"
				><template #default="{ row }"
					><ElTag :type="row.outcome === 'success' ? 'success' : 'danger'">{{ row.outcome === 'success' ? 'Успешно' : 'Неудачно' }}</ElTag></template
				></ElTableColumn
			>
			<ElTableColumn
				label="Способ"
				min-width="100"
				><template #default="{ row }">{{ row.auth_method === 'password' ? 'Пароль' : row.auth_method === 'zitadel' ? 'Zitadel' : '—' }}</template></ElTableColumn
			>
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
