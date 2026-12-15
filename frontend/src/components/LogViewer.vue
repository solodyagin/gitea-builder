<script setup lang="ts">
	// --- External ---
	import Convert from 'ansi-to-html';
	import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue';

	// --- Common ---
	import { http, errorText, accessToken } from '@/api';
	import { terminal } from '@/types';

	// --- Types ---
	import type { InputInstance, ScrollbarInstance } from 'element-plus';
	import type { Step, LogLine } from '@/types';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	const props = defineProps<{ buildId: number; step: Step }>();

	const lines = ref<LogLine[]>([]);
	const query = ref('');
	const error = ref('');
	const live = ref(false);
	const truncated = ref(false);
	const follow = ref(true);
	const scrollbar = ref<ScrollbarInstance>();
	const box = computed(() => scrollbar.value?.wrapRef);
	const loading = ref(false);
	const searchInput = ref<InputInstance>();

	/** Перехватывает сочетание поиска и переводит фокус в фильтр журнала. */
	function searchShortcut(e: KeyboardEvent) {
		if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f') {
			e.preventDefault();
			searchInput.value?.focus();
		}
	}

	onMounted(() => window.addEventListener('keydown', searchShortcut));
	onUnmounted(() => window.removeEventListener('keydown', searchShortcut));

	const ansi = new Convert({ escapeXML: true, newline: false, fg: 'var(--text)', bg: 'var(--bg)' });

	const filtered = computed(() => lines.value.filter((l) => !query.value || l.line.toLowerCase().includes(query.value.toLowerCase())));

	let source: EventSource | undefined;
	let generation = 0;
	let cursor = 0;
	let reconnect: ReturnType<typeof setTimeout> | undefined;

	/** Возобновляет автоматическую прокрутку к последним строкам. */
	function resumeScroll() {
		follow.value = true;
		void scroll();
	}

	/** Прокручивает журнал после обновления DOM, если включено слежение. */
	async function scroll() {
		await nextTick();
		if (follow.value && box.value) box.value.scrollTop = box.value.scrollHeight;
	}

	/** Отключает слежение, когда пользователь отходит от конца журнала. */
	function onScroll() {
		if (box.value) follow.value = box.value.scrollHeight - box.value.scrollTop - box.value.clientHeight < 60;
	}

	/** Подключает SSE с последнего курсора, игнорируя события устаревшего поколения загрузки. */
	async function connect(g: number) {
		if (props.step.log_expired_at) return;
		if (g !== generation) return;
		source?.close();
		try {
			await accessToken();
		} catch (e) {
			if (g === generation) error.value = errorText(e);
			return;
		}
		if (g !== generation) return;
		source = new EventSource(
			`/api/builds/${props.buildId}/steps/${props.step.id}/logs/stream?cursor=${cursor}&token=${encodeURIComponent(localStorage.getItem('gb_access') || '')}`
		);
		source.onopen = () => {
			live.value = true;
			error.value = '';
		};
		source.onmessage = (e) => {
			if (g !== generation) return;
			lines.value.push(JSON.parse(e.data));
			if (e.lastEventId) cursor = Number(e.lastEventId);
			void scroll();
		};
		source.addEventListener('retention', () => {
			source?.close();
			live.value = false;
			error.value = 'Логи удалены по политике хранения';
		});
		source.addEventListener('done', () => {
			source?.close();
			live.value = false;
		});
		source.addEventListener('truncated', () => {
			truncated.value = true;
		});
		source.addEventListener('expired', () => {
			source?.close();
			live.value = false;
			void connect(g);
		});
		source.onerror = () => {
			source?.close();
			live.value = false;
			if (g === generation) reconnect = setTimeout(() => connect(g), 2500);
		};
	}

	/** Загружает историю журнала и подключает поток для незавершённого шага. */
	async function load() {
		if (props.step.log_expired_at) {
			generation++;
			clearTimeout(reconnect);
			cursor = 0;
			loading.value = false;
			lines.value = [];
			source?.close();
			live.value = false;
			error.value = '';
			return;
		}
		const g = ++generation;
		clearTimeout(reconnect);
		source?.close();
		live.value = false;
		lines.value = [];
		cursor = 0;
		error.value = '';
		truncated.value = false;
		loading.value = true;
		try {
			for (;;) {
				const { data } = await http.get(`/builds/${props.buildId}/steps/${props.step.id}/logs`, {
					params: { cursor, limit: 2000 },
				});
				if (g !== generation) return;
				lines.value.push(...data.items);
				cursor = data.next_cursor;
				truncated.value = data.truncated;
				if (data.items.length < 2000) break;
			}
			await scroll();
			if (!terminal(props.step.status)) void connect(g);
		} catch (e) {
			if (g === generation) error.value = errorText(e);
		} finally {
			if (g === generation) loading.value = false;
		}
	}

	watch(() => [props.buildId, props.step.id, props.step.log_expired_at], load, { immediate: true });

	onUnmounted(() => {
		generation++;
		clearTimeout(reconnect);
		source?.close();
	});

	/** Копирует все загруженные строки журнала в буфер обмена. */
	async function copy() {
		try {
			await navigator.clipboard.writeText(lines.value.map((l) => l.line).join('\n'));
		} catch {
			error.value = 'Не удалось скопировать лог';
		}
	}

	/** Скачивает полный JSONL-журнал шага и освобождает временный URL. */
	async function download() {
		try {
			const { data } = await http.get(`/builds/${props.buildId}/steps/${props.step.id}/logs?download=1`, { responseType: 'blob' });
			const url = URL.createObjectURL(data);
			const a = document.createElement('a');
			a.href = url;
			a.download = `build-${props.buildId}-${props.step.name}.jsonl`;
			a.click();
			URL.revokeObjectURL(url);
		} catch (e) {
			error.value = errorText(e);
		}
	}
</script>

<template>
	<div class="log-panel">
		<header>
			<span>
				<strong>{{ step.name }}</strong>
				<span v-if="live" class="log-live"><AppIcon name="circle" />LIVE</span>
			</span>
			<div>
				<ElTooltip content="Копировать журнал в буфер обмена" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton size="small" @click="copy"><AppIcon name="copy" /> Копировать</ElButton></ElTooltip
				>
				<ElTooltip content="Скачать журнал" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton size="small" @click="download"><AppIcon name="download" /> Скачать</ElButton></ElTooltip
				>
			</div>
		</header>
		<ElInput ref="searchInput" v-model="query" placeholder="Поиск по логу" clearable />
		<ElAlert v-if="error" :title="error" type="error" />
		<ElAlert v-if="truncated" title="Достигнут лимит 10 МБ. Дальнейший вывод не сохраняется." type="warning" :closable="false" />
		<ElScrollbar ref="scrollbar" class="log-output" view-class="log-lines" height="510px" :tabindex="0" aria-label="Вывод журнала сборки" @scroll="onScroll">
			<p v-if="!lines.length" class="muted">
				{{ props.step.log_expired_at ? 'Логи удалены по политике хранения' : loading ? 'Загрузка логов…' : 'Ожидание вывода шага…' }}
			</p>
			<div v-for="(l, i) in filtered" :key="i" class="log-line">
				<span class="line-number">{{ i + 1 }}</span>
				<time>{{ new Date(l.ts).toLocaleTimeString(undefined, { hourCycle: 'h23', hour: '2-digit', minute: '2-digit', second: '2-digit' }) }}</time>
				<pre :class="l.stream" v-html="ansi.toHtml(l.line)" />
			</div>
		</ElScrollbar>
		<footer>
			<span
				>{{ lines.length }} строк <span v-if="query">· найдено {{ filtered.length }}</span>
			</span>
			<ElTooltip :content="follow ? 'Автопрокрутка' : 'Прокрутить вниз'" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton class="text-button" @click="resumeScroll"><AppIcon :name="follow ? 'check' : 'down'" /> {{ follow ? 'Автопрокрутка' : 'Прокрутить вниз' }}</ElButton></ElTooltip
			>
		</footer>
	</div>
</template>
