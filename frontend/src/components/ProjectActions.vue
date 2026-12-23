<script setup lang="ts">
	// --- Types ---
	import type { Project } from '@/types';

	// --- Stores and composables ---
	import { useAuthStore } from '@/stores/auth';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	defineProps<{ project: Project; compact?: boolean }>();
	defineEmits<{ remove: [] }>();
	const auth = useAuthStore();
</script>

<template>
	<div class="project-actions" :class="{ compact }">
		<ElTooltip placement="top" :offset="8" :disabled="!compact" content="Уведомления" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
			<ElButton aria-label="Уведомления" @click="$router.push(`/projects/${project.id}/notifications`)"><AppIcon name="bell" /><span v-if="!compact">Уведомления</span></ElButton>
		</ElTooltip>
		<ElTooltip
			placement="top"
			:offset="8"
			v-if="auth.canManage(project)"
			:disabled="!compact"
			content="Настроить"
			:trigger="['hover', 'focus']"
			:trigger-keys="[]"
			:show-after="400"
		>
			<ElButton aria-label="Настроить" @click="$router.push(`/projects/${project.id}/edit`)"><AppIcon name="settings" /><span v-if="!compact">Настроить</span></ElButton>
		</ElTooltip>
		<ElTooltip placement="top" :offset="8" v-if="auth.canManage(project)" :disabled="!compact" content="Удалить" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400">
			<ElButton type="danger" text aria-label="Удалить" @click="$emit('remove')"><AppIcon name="trash" /><span v-if="!compact">Удалить</span></ElButton>
		</ElTooltip>
	</div>
</template>

<style scoped lang="scss">
	.project-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		align-items: center;
	}
	.project-actions.compact {
		flex-wrap: nowrap;
	}
	.compact :deep(.el-button) {
		padding: 8px;
	}
	.project-actions :deep(.el-button) {
		margin-left: 0;
	}
</style>
