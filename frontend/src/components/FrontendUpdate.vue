<script setup lang="ts">
	// --- External ---
	import { computed, onBeforeUnmount, onMounted, ref } from 'vue';

	// --- Common ---
	import { registerPWA } from '@/pwa';

	// --- Stores and composables ---
	import { allowUpdateReload, unsavedChangesRevision } from '@/composables/unsavedChanges';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	const props = defineProps<{ hasChanges: () => boolean; changesRevision: () => string; prepareFrames?: (allowed: boolean) => Promise<boolean> }>();
	const top = window.self === window.top;
	const available = ref(false);
	const visible = ref(false);
	const busy = ref(false);
	const locked = ref(false);
	const approval = ref(false);
	const error = ref('');
	const status = ref('');
	const title = computed(() => (approval.value ? 'Подтвердите обновление интерфейса' : 'Доступна новая версия интерфейса'));
	let version = '';
	let approvedRevision = '';
	let settle: ((value: boolean) => void) | undefined;
	let pwa: ReturnType<typeof registerPWA> | undefined;

	function revision() {
		return `${unsavedChangesRevision()}:${props.changesRevision()}`;
	}

	/** Блокирует редактирование согласившегося окна до решения остальных окон. */
	function approve(value: boolean) {
		if (value) {
			approvedRevision = revision();
			locked.value = true;
		}
		approval.value = false;
		settle?.(value);
		settle = undefined;
	}

	function abort(message: string) {
		approve(false);
		allowUpdateReload(false);
		void props.prepareFrames?.(false);
		locked.value = false;
		busy.value = false;
		error.value = message;
		if (top) visible.value = true;
	}

	onMounted(() => {
		pwa = registerPWA({
			available(value) {
				available.value = true;
				if (version !== value) {
					version = value;
					visible.value = true;
					error.value = '';
				}
			},
			status(value) {
				busy.value = true;
				visible.value = true;
				status.value = value === 'downloading' ? 'Скачивание новой версии…' : 'Ожидание подтверждения во всех окнах приложения…';
			},
			prepare() {
				visible.value = true;
				if (!props.hasChanges()) {
					approvedRevision = revision();
					locked.value = true;
					return Promise.resolve(true);
				}
				approval.value = true;
				return new Promise<boolean>((resolve) => {
					settle = resolve;
				});
			},
			async commit() {
				if (top && (!locked.value || revision() !== approvedRevision)) return false;
				if (top && props.prepareFrames && !(await props.prepareFrames(true))) return false;
				if (top && revision() !== approvedRevision) return false;
				allowUpdateReload(true);
				return true;
			},
			abort,
		});
	});
	onBeforeUnmount(() => {
		approve(false);
		allowUpdateReload(false);
		pwa?.stop();
	});

	/** Ошибки и отмена оставляют прежнюю версию и введённые данные. */
	async function install() {
		if (busy.value || !pwa) return;
		busy.value = true;
		error.value = '';
		status.value = 'Скачивание новой версии…';
		try {
			await pwa.install();
		} catch (reason) {
			if (busy.value) abort(reason instanceof Error ? reason.message : 'Не удалось установить обновление. Повторите попытку.');
		}
	}

	function close(value: boolean) {
		if (busy.value) return;
		visible.value = value;
	}
</script>

<template>
	<template v-if="top">
		<ElTooltip placement="top" :offset="8" v-if="available && !visible" content="Открыть обновление интерфейса" :trigger="['hover', 'focus']" :trigger-keys="[]">
			<ElButton class="frontend-update-button" type="primary" @click="visible = true"><AppIcon name="download" /> Обновить интерфейс</ElButton>
		</ElTooltip>
		<ElDialog
			:model-value="visible"
			:title="title"
			width="min(480px, calc(100vw - 32px))"
			append-to-body
			:show-close="!busy"
			:close-on-click-modal="!busy"
			:close-on-press-escape="!busy"
			@update:model-value="close"
		>
			<p v-if="approval">В этом окне есть несохранённые изменения. Установить обновление и перезагрузить все окна? Несохранённые изменения будут потеряны.</p>
			<p v-else-if="busy" role="status" aria-live="polite">{{ status }}</p>
			<p v-else>Доступна новая версия интерфейса. После скачивания приложение перезагрузит все открытые окна и восстановит вкладки.</p>
			<p v-if="error" role="alert">{{ error }}</p>
			<template #footer>
				<template v-if="approval">
					<ElTooltip placement="top" :offset="8" content="Оставить форму открытой и отложить установку" :trigger="['hover', 'focus']" :trigger-keys="[]"
						><ElButton @click="approve(false)"><AppIcon name="close" /> Отложить</ElButton></ElTooltip
					>
					<ElTooltip placement="top" :offset="8" content="Подтвердить потерю несохранённых изменений" :trigger="['hover', 'focus']" :trigger-keys="[]"
						><ElButton type="primary" @click="approve(true)"><AppIcon name="refresh" /> Установить</ElButton></ElTooltip
					>
				</template>
				<template v-else>
					<ElTooltip placement="top" :offset="8" content="Продолжить работу с текущей версией" :trigger="['hover', 'focus']" :trigger-keys="[]"
						><ElButton :disabled="busy" @click="visible = false"><AppIcon name="close" /> Позже</ElButton></ElTooltip
					>
					<ElTooltip placement="top" :offset="8" content="Скачать обновление и перезагрузить все окна" :trigger="['hover', 'focus']" :trigger-keys="[]"
						><ElButton type="primary" :loading="busy" @click="install"><AppIcon name="download" /> Скачать и установить</ElButton></ElTooltip
					>
				</template>
			</template>
		</ElDialog>
	</template>
</template>

<style scoped lang="scss">
	.frontend-update-button {
		position: fixed;
		right: 16px;
		bottom: 16px;
		z-index: 1000;
		max-width: calc(100vw - 32px);
	}
</style>
