import { defineStore } from 'pinia';
import { ref } from 'vue';
import { http } from '@/api';
import type { Build } from '@/types';

/** Хранит список сборок с фильтрацией, пагинацией и защитой от устаревших ответов. */
export const useBuildsStore = defineStore('builds', () => {
	const items = ref<Build[]>([]);
	const cursor = ref('');
	const busy = ref(false);
	const more = ref(true);
	let generation = 0;
	let filters: Record<string, string> = {};

	/** Сбрасывает список и загружает первую страницу с новыми фильтрами. */
	async function reset(f: Record<string, string>) {
		generation++;
		busy.value = false;
		filters = { ...f };
		items.value = [];
		cursor.value = '';
		more.value = true;
		await next();
	}

	/** Добавляет следующую страницу, игнорируя ответы от предыдущего набора фильтров. */
	async function next() {
		if (busy.value || !more.value) return;
		const g = generation;
		busy.value = true;
		try {
			const { data } = await http.get('/builds', {
				params: { ...filters, cursor: cursor.value, limit: 20 },
			});
			if (g !== generation) return;
			// Live-обновление могло завершиться раньше страницы; сохраняем его более свежие данные.
			const loadedIDs = new Set(items.value.map((build) => build.id));
			items.value.push(...(data.items as Build[]).filter((build) => !loadedIDs.has(build.id)));
			cursor.value = data.next_cursor;
			more.value = !!cursor.value;
		} finally {
			if (g === generation) busy.value = false;
		}
	}

	/** Обновляет список и статусы активных сборок, сохраняя уже загруженные страницы. */
	async function update() {
		const g = generation;
		const { data } = await http.get('/builds', { params: { ...filters, limit: 20 } });
		if (g !== generation) return;
		const fresh = new Map<number, Build>((data.items as Build[]).map((b) => [b.id, b]));
		const old = await Promise.all(
			items.value
				.filter((b) => !fresh.has(b.id) && ['pending', 'running', 'cancel_requested'].includes(b.status))
				.map(async (b) => (await http.get(`/builds/${b.id}`)).data as Build)
		);
		if (g !== generation) return;
		for (const b of old) fresh.set(b.id, b);
		items.value = Array.from(new Map([...items.value, ...fresh.values()].map((b) => [b.id, b])).values())
			.filter((b) => !filters.status || b.status === filters.status)
			.sort((a, b) => b.id - a.id);
	}

	return { items, cursor, busy, more, reset, next, update };
});

/** Хранит подробные данные выбранной сборки. */
export const useBuildDetailStore = defineStore('buildDetail', () => {
	const build = ref<Build | null>(null);
	/** Загружает сборку вместе с проектом и шагами. */
	async function load(id: string) {
		build.value = (await http.get(`/builds/${id}`)).data;
	}
	return { build, load };
});
