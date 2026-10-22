<script setup lang="ts">
	defineProps<{ status: string }>();

	const names: Record<string, string> = {
		pending: 'В очереди',
		running: 'Выполняется',
		success: 'Успешно',
		failed: 'Ошибка',
		cancelled: 'Отменена',
		cancel_requested: 'Отмена…',
		skipped: 'Пропущен',
	};
</script>

<template>
	<span
		class="status"
		:class="status"
		><span class="status-dot" />{{ names[status] || status }}</span
	>
</template>
