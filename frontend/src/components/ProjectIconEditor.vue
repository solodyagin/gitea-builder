<script setup lang="ts">
	// --- External ---
	import { onBeforeUnmount, ref } from 'vue';

	// --- Types ---
	import type { UploadFile, UploadInstance } from 'element-plus';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';
	import ProjectIcon from '@/components/ProjectIcon.vue';

	const model = defineModel<string>({ required: true });
	const emit = defineEmits<{ busy: [value: boolean] }>();
	const error = ref('');
	const input = ref<UploadInstance>();
	let reader: FileReader | undefined;
	let generation = 0;

	/** Проверяет файл и размеры изображения до локального предпросмотра; сохранением управляет форма проекта. */
	function select(upload: UploadFile) {
		const file = upload.raw;
		if (!file) return;
		const current = ++generation;
		reader?.abort();
		error.value = '';
		input.value?.clearFiles();
		if (!['image/png', 'image/jpeg'].includes(file.type) || file.size > 1024 * 1024) {
			error.value = 'Выберите PNG или JPEG размером до 1 МиБ.';
			emit('busy', false);
			return;
		}
		emit('busy', true);
		reader = new FileReader();
		/** Сохраняет прежнюю иконку и разрешает повторный выбор при ошибке чтения. */
		const fail = () => {
			if (current !== generation) return;
			error.value = 'Не удалось прочитать изображение. Нужен PNG или JPEG до 2048 × 2048 пикселей.';
			emit('busy', false);
		};
		reader.onerror = fail;
		reader.onload = () => {
			if (current !== generation) return;
			const value = String(reader?.result ?? '');
			const image = new Image();
			image.onerror = fail;
			image.onload = () => {
				if (current !== generation) return;
				if (!image.naturalWidth || !image.naturalHeight || image.naturalWidth > 2048 || image.naturalHeight > 2048) {
					fail();
					return;
				}
				model.value = value;
				emit('busy', false);
			};
			image.src = value;
		};
		reader.readAsDataURL(file);
	}

	/** Удаляет иконку только из локальной формы и отменяет незавершённое чтение. */
	function remove() {
		generation++;
		reader?.abort();
		model.value = '';
		error.value = '';
		emit('busy', false);
	}

	onBeforeUnmount(() => {
		generation++;
		reader?.abort();
		emit('busy', false);
	});
</script>

<template>
	<div class="project-icon-editor">
		<div class="icon-controls">
			<ProjectIcon :icon="model" />
			<ElUpload ref="input" accept="image/png,image/jpeg" :auto-upload="false" :show-file-list="false" :on-change="select"
				><ElTooltip content="Выбрать иконку" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton><AppIcon name="file" /> Выбрать иконку</ElButton></ElTooltip
				></ElUpload
			>
			<ElTooltip v-if="model" content="Удалить иконку" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton native-type="button" @click="remove"><AppIcon name="trash" /> Удалить иконку</ElButton></ElTooltip
			>
		</div>
		<p class="muted">PNG или JPEG, до 1 МиБ и 2048 × 2048 пикселей. Изменения применяются при сохранении проекта.</p>
		<p v-if="error" class="icon-error" role="alert">{{ error }}</p>
	</div>
</template>

<style scoped lang="scss">
	.project-icon-editor {
		width: 100%;
	}
	.icon-controls {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 12px;
	}
	p {
		margin: 8px 0 0;
		line-height: 1.5;
	}
	.icon-error {
		color: var(--el-color-danger);
	}
</style>
