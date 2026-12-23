<script setup lang="ts">
	// --- External ---
	import { ref, useTemplateRef } from 'vue';

	// --- Types ---
	import type { ButtonInstance } from 'element-plus';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	withDefaults(defineProps<{ message: string; title: string; confirmButtonText?: string; cancelButtonText?: string; type?: 'warning' }>(), {
		confirmButtonText: 'OK',
		cancelButtonText: 'Cancel',
	});
	const emit = defineEmits<{ settle: ['confirm' | 'cancel' | 'close']; closed: [] }>();
	const visible = ref(true);
	const confirmButton = useTemplateRef<ButtonInstance>('confirmButton');
	let settled = false;

	/** Завершает подтверждение один раз и запускает закрытие диалога. */
	function settle(action: 'confirm' | 'cancel' | 'close') {
		if (settled) return;
		settled = true;
		visible.value = false;
		emit('settle', action);
	}
</script>

<template>
	<ElDialog
		:model-value="visible"
		:title="title"
		width="min(480px, calc(100vw - 32px))"
		append-to-body
		@opened="confirmButton?.ref?.focus()"
		@close="settle('close')"
		@update:model-value="settle('close')"
		@closed="emit('closed')"
	>
		<p class="confirmation-message"><AppIcon v-if="type === 'warning'" name="error" /> {{ message }}</p>
		<template #footer>
			<ElTooltip
				placement="top"
				:offset="8"
				content="Отменить действие"
				:disabled="cancelButtonText.trim() === 'Отменить действие'"
				:trigger="['hover', 'focus']"
				:trigger-keys="[]"
				:show-after="400"
				><ElButton @click="settle('cancel')"><AppIcon name="close" /> {{ cancelButtonText }}</ElButton></ElTooltip
			>
			<ElTooltip
				placement="top"
				:offset="8"
				content="Подтвердить действие"
				:disabled="confirmButtonText.trim() === 'Подтвердить действие'"
				:trigger="['hover', 'focus']"
				:trigger-keys="[]"
				:show-after="400"
				><ElButton ref="confirmButton" type="primary" @click="settle('confirm')"><AppIcon name="check" /> {{ confirmButtonText }}</ElButton></ElTooltip
			>
		</template>
	</ElDialog>
</template>

<style scoped lang="scss">
	.confirmation-message {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
</style>
