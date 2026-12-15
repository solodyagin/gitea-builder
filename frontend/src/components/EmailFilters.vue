<script setup lang="ts">
	const events = defineModel<string[]>('events', { required: true });
	const environments = defineModel<string[]>('environments', { required: true });
	defineProps<{ disabled?: boolean }>();
	const labels: Record<string, string> = {
		'build.failed': 'Ошибка сборки или деплоя',
		'build.recovered': 'Восстановление после ошибки',
		'build.succeeded': 'Любое успешное завершение',
		'release.promoted': 'Продвижение в production',
		'release.rolled_back': 'Откат production',
	};
</script>
<template>
	<ElFormItem label="События"
		><ElCheckboxGroup v-model="events" class="event-grid" :disabled="disabled"
			><ElCheckbox v-for="(label, event) in labels" :key="event" :value="event">{{ label }}</ElCheckbox></ElCheckboxGroup
		></ElFormItem
	>
	<ElFormItem label="Окружения"
		><ElCheckboxGroup v-model="environments" :disabled="disabled"
			><ElCheckbox value="">Без окружения</ElCheckbox><ElCheckbox value="staging">staging</ElCheckbox><ElCheckbox value="production">production</ElCheckbox></ElCheckboxGroup
		></ElFormItem
	>
</template>
<style scoped lang="scss">
	.event-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(240px, 100%), 1fr));
		gap: 12px 16px;
		width: 100%;
	}
	.event-grid :deep(.el-checkbox) {
		margin: 0;
		align-items: flex-start;
		min-width: 0;
	}
	.event-grid :deep(.el-checkbox__input) {
		margin-top: 3px;
	}
	.event-grid :deep(.el-checkbox__label) {
		min-width: 0;
		overflow-wrap: anywhere;
		line-height: 1.5;
	}
	:deep(.el-checkbox) {
		white-space: normal;
		height: auto;
		margin-block: 6px;
	}
</style>
