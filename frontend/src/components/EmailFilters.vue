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
		><ElCheckboxGroup v-model="events" :disabled="disabled"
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
	:deep(.el-checkbox) {
		white-space: normal;
		height: auto;
		margin-block: 6px;
	}
</style>
