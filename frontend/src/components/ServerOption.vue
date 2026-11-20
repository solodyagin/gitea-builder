<script setup lang="ts">
	import type { DeployServer } from '@/types';
	defineProps<{ server: DeployServer; label?: string }>();
</script>
<template>
	<span>{{ label ?? server.name }}</span
	><small v-if="server.description" class="server-option-description muted">{{ server.description }}</small>
</template>
<style scoped lang="scss">
	small {
		display: block;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		line-height: 1.4;
	}
	:global(.el-select-dropdown__item:has(> small.server-option-description)) {
		height: auto;
		padding-block: 4px;
	}
</style>
