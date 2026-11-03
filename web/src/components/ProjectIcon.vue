<script setup lang="ts">
	import { ref, watch } from 'vue';
	import AppIcon from '@/components/AppIcon.vue';

	const props = defineProps<{ icon?: string }>();
	const failed = ref(false);
	watch(
		() => props.icon,
		() => {
			failed.value = false;
		}
	);
</script>

<template>
	<span class="project-icon" aria-hidden="true">
		<img v-if="icon && !failed" :src="icon" alt="" width="32" height="32" @error="failed = true" />
		<AppIcon v-else name="dataset" />
	</span>
</template>

<style scoped lang="scss">
	.project-icon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 32px;
		flex: 0 0 32px;
		vertical-align: middle;
		color: var(--el-text-color-secondary);
	}
	img {
		object-fit: contain;
	}
</style>
