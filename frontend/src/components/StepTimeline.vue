<script setup lang="ts">
	// --- Common ---
	import { duration } from '@/types';

	// --- Types ---
	import type { Step } from '@/types';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	defineProps<{ steps: Step[]; active?: number }>();
	defineEmits<{ select: [Step] }>();
</script>

<template>
	<div class="step-list">
		<ElTooltip
			placement="top"
			:offset="8"
			v-for="(s, i) in steps"
			:key="s.id"
			:content="`Открыть журнал шага ${s.name}`"
			:trigger="['hover', 'focus']"
			:trigger-keys="[]"
			:show-after="400"
			><ElButton class="step-item" :class="{ selected: s.id === active }" @click="$emit('select', s)">
				<span class="step-symbol" :class="s.status">
					<AppIcon v-if="s.status === 'success'" name="check" />
					<AppIcon v-else-if="s.status === 'failed'" name="close" />
					<template v-else><AppIcon :name="s.status === 'running' ? 'spinner' : s.status === 'cancelled' ? 'cancelled' : 'clock'" /> {{ i + 1 }}</template>
				</span>
				<span>
					<strong>{{ s.name }}</strong>
					<small>
						{{ s.status === 'running' ? 'В реальном времени' : duration(s.started_at, s.finished_at) }}
						<template v-if="s.exit_code !== null"> · exit {{ s.exit_code }}</template>
					</small>
				</span>
			</ElButton></ElTooltip
		>
	</div>
</template>

<style scoped lang="scss">
	.step-symbol {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 2px;
		flex-shrink: 0;
	}
</style>
