<script setup lang="ts">
	import { onUnmounted, ref, watch } from 'vue';
	import axios from 'axios';
	import { http, errorText } from '@/api';
	import { terminal } from '@/types';
	import AppIcon from '@/components/AppIcon.vue';

	const props = defineProps<{ buildId: number; status: string; expiredAt?: string | null }>();
	const items = ref<{ path: string; size: number }[]>([]);
	const loading = ref(false);
	const downloading = ref(false);
	const error = ref('');
	const unavailable = ref('');
	let generation = 0;
	let controller: AbortController | undefined;

	/** Форматирует размер в единицах по 1024 с точностью до одного знака после запятой. */
	function formatSize(bytes: number) {
		const units = ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ', 'ПБ', 'ЭБ'];
		let value = bytes;
		let unitIndex = 0;
		while (value >= 1024 && unitIndex < units.length - 1) {
			value /= 1024;
			unitIndex++;
		}
		return `${value.toLocaleString('ru-RU', { maximumFractionDigits: 1 })} ${units[unitIndex]}`;
	}

	/** Загружает доступный комплект после завершения задания, игнорируя ответы предыдущей сборки. */
	async function load() {
		const current = ++generation;
		controller?.abort();
		downloading.value = false;
		items.value = [];
		error.value = '';
		unavailable.value = '';
		loading.value = false;
		if (props.expiredAt) {
			unavailable.value = 'Артефакты удалены по политике хранения';
			return;
		}
		if (!terminal(props.status)) {
			unavailable.value = 'Артефакты будут доступны после завершения сборки';
			return;
		}
		loading.value = true;
		try {
			const { data } = await http.get(`/builds/${props.buildId}/artifacts`);
			if (current === generation) items.value = data.items;
		} catch (cause) {
			if (current !== generation) return;
			if (axios.isAxiosError(cause) && cause.response?.status === 410) unavailable.value = 'Артефакты удалены по политике хранения';
			else if (axios.isAxiosError(cause) && cause.response?.status === 404) unavailable.value = 'Нет сохранённых артефактов';
			else error.value = errorText(cause);
		} finally {
			if (current === generation) loading.value = false;
		}
	}

	/** Скачивает файл или ZIP с авторизацией, освобождая URL и декодируя ошибки из Blob. */
	async function download(path?: string) {
		if (downloading.value) return;
		const current = generation;
		const buildId = props.buildId;
		controller = new AbortController();
		downloading.value = true;
		error.value = '';
		try {
			const { data } = await http.get(`/builds/${buildId}/artifacts/${path === undefined ? 'archive' : 'download'}`, {
				params: path === undefined ? undefined : { path },
				responseType: 'blob',
				signal: controller.signal,
			});
			if (current !== generation) return;
			const url = URL.createObjectURL(data);
			try {
				const anchor = document.createElement('a');
				anchor.href = url;
				anchor.download = path?.split('/').at(-1) ?? `build-${buildId}-artifacts.zip`;
				document.body.append(anchor);
				anchor.click();
				anchor.remove();
			} finally {
				URL.revokeObjectURL(url);
			}
		} catch (cause) {
			let message = errorText(cause);
			if (axios.isAxiosError(cause) && cause.response?.data instanceof Blob) {
				try {
					message = JSON.parse(await cause.response.data.text()).error || message;
				} catch {
					/* Невалидный JSON сохраняет исходное сообщение HTTP-клиента. */
				}
			}
			if (current === generation && !axios.isCancel(cause)) error.value = message;
		} finally {
			if (current === generation) downloading.value = false;
		}
	}

	watch(() => [props.buildId, props.status, props.expiredAt], load, { immediate: true });
	onUnmounted(() => {
		generation++;
		controller?.abort();
	});
</script>

<template>
	<section class="build-artifacts">
		<h2>Артефакты</h2>
		<p v-if="loading" class="muted">Загрузка артефактов…</p>
		<p v-else-if="unavailable" class="muted">{{ unavailable }}</p>
		<ElAlert v-if="error" :title="error" type="error" :closable="false" />
		<template v-if="items.length">
			<ElTooltip content="Скачать всё ZIP" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton :loading="downloading" :disabled="downloading" @click="download()"><AppIcon name="download" /> Скачать всё ZIP</ElButton></ElTooltip
			>
			<ElTable :data="items" row-key="path" class="artifacts-table">
				<ElTableColumn label="Файл" min-width="120">
					<template #default="{ row }">
						<span class="artifact-file"
							><AppIcon name="file" /><span>{{ row.path }}</span></span
						>
					</template>
				</ElTableColumn>
				<ElTableColumn label="Размер" width="140">
					<template #default="{ row }"
						><span class="artifact-size">{{ formatSize(row.size) }}</span></template
					>
				</ElTableColumn>
				<ElTableColumn label="" width="80" align="right">
					<template #default="{ row }">
						<ElTooltip :content="`Скачать ${row.path}`" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
							><ElButton :disabled="downloading" :aria-label="`Скачать ${row.path}`" @click="download(row.path)"><AppIcon name="download" /></ElButton
						></ElTooltip>
					</template>
				</ElTableColumn>
			</ElTable>
		</template>
		<p v-else-if="!loading && !unavailable && !error" class="muted">Нет сохранённых артефактов</p>
	</section>
</template>

<style scoped lang="scss">
	.build-artifacts {
		margin-block: 1.5rem;

		min-width: 0;

		.artifacts-table {
			margin-top: 1rem;
		}

		.artifact-size {
			white-space: nowrap;
		}

		.artifact-file {
			display: flex;
			align-items: baseline;
			gap: 0.5rem;

			> svg {
				flex-shrink: 0;
			}

			> span {
				min-width: 0;
				overflow-wrap: anywhere;
			}
		}

		.el-button :deep(svg) {
			margin-right: 0.35rem;
		}
		.artifacts-table .el-button :deep(svg) {
			margin-right: 0;
		}
	}
</style>
