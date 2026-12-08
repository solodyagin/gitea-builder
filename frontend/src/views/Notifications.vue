<script setup lang="ts">
	import { ref } from 'vue';
	import { useRoute } from 'vue-router';
	import PageLayout from '@/components/PageLayout.vue';
	import ProjectEmailSubscription from '@/components/ProjectEmailSubscription.vue';
	import ProjectWebhooks from '@/components/ProjectWebhooks.vue';
	const projectId = Number(useRoute().params.id);
	const name = ref('');
	const canManage = ref(false);
	/** Показывает административную часть только после проверки доступа личным API. */
	function loaded(project: { name: string }, manage: boolean) {
		name.value = project.name;
		canManage.value = manage;
	}
</script>
<template>
	<PageLayout>
		<template #header
			><h1>Уведомления</h1>
			<p class="muted">{{ name || `Проект #${projectId}` }}</p></template
		>
		<ProjectEmailSubscription :project-id="projectId" @loaded="loaded" />
		<ProjectWebhooks v-if="canManage" />
	</PageLayout>
</template>
