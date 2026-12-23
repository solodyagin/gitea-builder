<script setup lang="ts">
	// --- External ---
	import { onBeforeUnmount, onMounted, ref, watch, nextTick } from 'vue';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	const offline = ref(!navigator.onLine);
	const dialog = ref<HTMLDialogElement | null>(null);
	let previousFocus: HTMLElement | null = null;

	/** Следует сигналу браузера о сети, не подменяя проверку доступности API. */
	function updateConnection() {
		offline.value = !navigator.onLine;
	}

	/** Повторяет загрузку текущего URL по явному действию пользователя. */
	function retry() {
		window.location.reload();
	}

	watch(offline, async (value) => {
		await nextTick();
		if (value) {
			previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
			dialog.value?.showModal();
		} else {
			dialog.value?.close();
			previousFocus?.focus();
		}
	});

	onMounted(() => {
		window.addEventListener('online', updateConnection);
		window.addEventListener('offline', updateConnection);
		if (offline.value) dialog.value?.showModal();
	});
	onBeforeUnmount(() => {
		window.removeEventListener('online', updateConnection);
		window.removeEventListener('offline', updateConnection);
		dialog.value?.close();
	});
</script>

<template>
	<dialog ref="dialog" class="offline-screen" aria-labelledby="offline-title" aria-describedby="offline-description" @cancel.prevent>
		<img src="/favicon.svg" width="64" height="64" alt="" />
		<h1 id="offline-title">Нет подключения</h1>
		<p id="offline-description">Проверьте подключение к сети. Работа продолжится после его восстановления.</p>
		<!-- Подсказка остаётся в верхнем слое нативного dialog. -->
		<ElTooltip placement="top" :offset="8" content="Повторить загрузку страницы" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400" :teleported="false"
			><ElButton autofocus native-type="button" @click="retry"><AppIcon name="refresh" /> Повторить</ElButton></ElTooltip
		>
		<p class="hint">Повторная загрузка может удалить несохранённые изменения.</p>
	</dialog>
</template>

<style scoped lang="scss">
	.offline-screen {
		max-width: min(440px, calc(100% - 32px));
		max-height: calc(100% - 32px);
		overflow: auto;
		padding: 32px;
		border: 1px solid var(--border);
		border-radius: 12px;
		background: var(--surface);
		color: var(--text);
		text-align: center;

		&::backdrop {
			background: var(--bg);
		}

		button {
			padding: 12px 24px;
			border: 1px solid var(--border);
			border-radius: 7px;
			background: var(--accent);
			color: #0c3529;
		}
	}
</style>
