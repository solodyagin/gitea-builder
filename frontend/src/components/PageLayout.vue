<script setup lang="ts">
	import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';

	defineSlots<{ header(): unknown; aside?(): unknown; default(): unknown }>();
	const header = ref<HTMLElement>();
	const aside = ref<HTMLElement>();
	const headerHeight = ref(0);
	const asideHeight = ref(0);
	const headerSticky = ref(false);
	const asideSticky = ref(false);
	const stacked = ref(false);
	const headerOffset = computed(() => (headerSticky.value ? headerHeight.value : 0));
	const scrollOffset = computed(() => headerOffset.value + (stacked.value && asideSticky.value ? asideHeight.value : 0));
	let observer: ResizeObserver | undefined;

	/** Оставляет под панелями минимум 160 пикселей; боковая колонка прокручивается независимо от статьи. */
	function measure() {
		headerHeight.value = header.value?.getBoundingClientRect().height ?? 0;
		asideHeight.value = aside.value?.getBoundingClientRect().height ?? 0;
		stacked.value = window.innerWidth <= 760;
		headerSticky.value = headerHeight.value + 160 <= window.innerHeight;
		asideSticky.value = !!aside.value && headerOffset.value + (stacked.value ? asideHeight.value : 0) + 160 <= window.innerHeight;
	}

	/** Следует появлению панелей, а изменение их содержимого отслеживает ResizeObserver. */
	function observe() {
		observer?.disconnect();
		if (header.value) observer?.observe(header.value);
		if (aside.value) observer?.observe(aside.value);
		measure();
	}

	/** Измеряет обновлённые слоты до прокрутки, чтобы якорь не перекрывался панелями. */
	async function scrollTo(target: HTMLElement) {
		await nextTick();
		measure();
		await nextTick();
		target.scrollIntoView();
	}
	defineExpose({ scrollTo });
	watch([header, aside], observe, { flush: 'post' });
	onMounted(() => {
		if (typeof ResizeObserver !== 'undefined') observer = new ResizeObserver(measure);
		observe();
		window.addEventListener('resize', measure);
	});
	onBeforeUnmount(() => {
		observer?.disconnect();
		window.removeEventListener('resize', measure);
	});
</script>

<template>
	<section class="page page-layout" :style="{ '--page-header-height': `${headerOffset}px`, '--page-scroll-offset': `${scrollOffset}px` }">
		<div ref="header" class="page-header" :class="{ sticky: headerSticky }"><slot name="header" /></div>
		<div class="page-layout-body" :class="{ 'with-aside': $slots.aside }">
			<div v-if="$slots.aside" ref="aside" class="page-layout-aside" :class="{ sticky: asideSticky }">
				<ElScrollbar :max-height="stacked ? undefined : `max(160px, calc(100dvh - ${headerOffset}px - 16px))`" :tabindex="0" aria-label="Боковая панель страницы"
					><slot name="aside"
				/></ElScrollbar>
			</div>
			<div class="page-layout-content"><slot /></div>
		</div>
	</section>
</template>

<style scoped lang="scss">
	.page-layout {
		padding-top: 0;
		--page-top-space: 24px;
	}

	.page-header {
		padding-top: var(--page-top-space);
		overflow-anchor: none;
		background: var(--bg);
		display: flow-root;
		z-index: 11;
		&.sticky {
			position: sticky;
			top: 0;
		}
	}
	.page-header > :deep(h1) {
		margin: 6px 0 12px;
	}
	.page-header > :deep(p) {
		margin: 0 0 12px;
	}
	.page-layout-body.with-aside {
		display: grid;
		grid-template-columns: 260px minmax(0, 1fr);
		gap: 28px;
		align-items: start;
	}
	.page-layout-aside {
		background: var(--bg);
		z-index: 10;
		&.sticky {
			position: sticky;
			top: var(--page-header-height);
		}
	}
	.page-layout-content {
		min-width: 0;
	}
	@media (min-width: 761px) {
		// Нижний отступ совпадает с запасом боковой панели: конец статьи не выталкивает её под шапку.
		.page-layout:has(> .page-layout-body.with-aside) {
			padding-bottom: 16px;
		}
		.page-layout-aside {
			max-height: max(160px, calc(100dvh - var(--page-header-height) - 16px));
		}
		.page-layout-aside :deep(.el-scrollbar__wrap) {
			overscroll-behavior: contain;
		}
	}
	@media (max-width: 1100px) {
		.page-layout {
			--page-top-space: 20px;
		}
		.page-layout-body.with-aside {
			grid-template-columns: 220px minmax(0, 1fr);
			gap: 18px;
		}
	}
	@media (max-width: 760px) {
		.page-layout {
			--page-top-space: 16px;
		}
		.page-layout-body.with-aside {
			display: block;
		}
		.page-layout-aside {
			margin-bottom: 18px;
		}
	}
</style>
