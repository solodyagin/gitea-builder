<script setup lang="ts">
	import { ref, onMounted, onUnmounted } from 'vue';

	const emit = defineEmits<{ load: [] }>();
	const el = ref<HTMLElement>();
	let observer: IntersectionObserver;

	// Наблюдаем за нижним маркером, чтобы запрашивать следующую страницу при прокрутке.
	onMounted(() => {
		observer = new IntersectionObserver(
			(entries) => {
				if (entries[0]?.isIntersecting) emit('load');
			},
			{ root: el.value?.closest('.el-scrollbar__wrap') ?? null, rootMargin: '200px' }
		);
		if (el.value) observer.observe(el.value);
	});

	onUnmounted(() => observer?.disconnect());
</script>

<template>
	<div ref="el" class="load-more">
		<slot />
	</div>
</template>
