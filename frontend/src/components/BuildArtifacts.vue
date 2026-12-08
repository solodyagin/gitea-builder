<script setup lang="ts">
	import { onUnmounted, ref, watch } from 'vue';
	import axios from 'axios';
	import { http, errorText } from '@/api';
	import { terminal } from '@/types';
	import type { Artifact } from '@/types';
	import { useArtifactDownload } from '@/composables/artifactDownload';
	import AppIcon from '@/components/AppIcon.vue';

	const props = defineProps<{ buildId: number; status: string; expiredAt?: string | null }>();
	const items = ref<Artifact[]>([]);
	const loading = ref(false);
	const {
		downloading,
		error: downloadError,
		download,
	} = useArtifactDownload(
		() => props.buildId,
		() => [props.buildId, props.status, props.expiredAt]
	);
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
			controller = new AbortController();
			const { data } = await http.get<{ items: Artifact[] }>(`/builds/${props.buildId}/artifacts`, { signal: controller.signal });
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
		<ElAlert v-if="error || downloadError" :title="error || downloadError" type="error" :closable="false" />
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
				<ElTableColumn label="SHA-256" min-width="200">
					<template #default="{ row }"
						><code class="artifact-checksum">{{ row.sha256 }}</code></template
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

		.artifact-checksum {
			overflow-wrap: anywhere;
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
