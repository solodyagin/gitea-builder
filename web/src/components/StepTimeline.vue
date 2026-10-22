<script setup lang="ts">
	import type { Step } from '../types';
	import { duration } from '../types';

	defineProps<{ steps: Step[]; active?: number }>();
	defineEmits<{ select: [Step] }>();
</script>

<template>
	<div class="step-list">
		<button
			v-for="(s, i) in steps"
			:key="s.id"
			class="step-item"
			:class="{ selected: s.id === active }"
			@click="$emit('select', s)"
		>
			<span
				class="step-symbol"
				:class="s.status"
				>{{ s.status === 'success' ? '✓' : s.status === 'failed' ? '×' : i + 1 }}</span
			><span
				><strong>{{ s.name }}</strong
				><small
					>{{ s.status === 'running' ? 'В реальном времени' : duration(s.started_at, s.finished_at)
					}}<template v-if="s.exit_code !== null"> · exit {{ s.exit_code }}</template></small
				></span
			>
		</button>
	</div>
</template>
