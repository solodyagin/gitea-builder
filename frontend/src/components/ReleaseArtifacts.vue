<script setup lang="ts">
	import type { Release } from '@/types';
	import { useArtifactDownload } from '@/composables/artifactDownload';
	import AppIcon from '@/components/AppIcon.vue';

	const props = defineProps<{ release: Release }>();
	const { downloading, error, download } = useArtifactDownload(
		() => props.release.build_id,
		() => [props.release.build_id, props.release.artifacts_expired_at]
	);
</script>

<template>
	<details class="release-artifacts">
		<summary>Артефакты и SHA-256</summary>
		<ElAlert v-if="error" :title="error" type="error" :closable="false" />
		<template v-if="release.artifacts.length">
			<ElTooltip v-if="!release.artifacts_expired_at" content="Скачать всё ZIP" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
				<ElButton :loading="downloading" :disabled="downloading" @click="download()"><AppIcon name="download" /> Скачать всё ZIP</ElButton>
			</ElTooltip>
			<ul>
				<li v-for="artifact in release.artifacts" :key="artifact.path">
					{{ artifact.path }} · {{ artifact.size }} байт · <code>{{ artifact.sha256 }}</code>
					<ElTooltip v-if="!release.artifacts_expired_at" :content="`Скачать ${artifact.path}`" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
						<ElButton :disabled="downloading" :aria-label="`Скачать ${artifact.path}`" @click="download(artifact.path)"><AppIcon name="download" /></ElButton>
					</ElTooltip>
				</li>
			</ul>
		</template>
		<p v-else class="muted">Нет сохранённых артефактов</p>
	</details>
</template>

<style scoped lang="scss">
	.release-artifacts {
		margin: 12px 0;
		overflow-wrap: anywhere;
		summary {
			cursor: pointer;
		}
		li {
			margin: 6px 0;
		}
		.el-button {
			margin: 4px;
		}
	}
</style>
