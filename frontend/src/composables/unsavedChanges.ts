import { computed, onBeforeUnmount, ref, watch } from 'vue';
import { requestHost, workspaceHost } from '@/workspace/bridge';

let updateReload = false;
let revision = 0;
const sources = new Set<() => boolean>();
export const unsavedWarning = 'Несохранённые изменения будут потеряны. Продолжить?';

/** Проверяет зарегистрированные формы текущего документа. */
export function hasUnsavedChanges() {
	return [...sources].some((source) => source());
}

/** Подтверждает уничтожение формы; переключение вкладок не вызывает эту функцию. */
export function confirmDiscard() {
	return !hasUnsavedChanges() || window.confirm(unsavedWarning);
}

/** Передаёт родителю только признак изменений, без значений формы. */
function reportDirty() {
	revision++;
	if (workspaceHost()) void requestHost({ type: 'dirty', dirty: hasUnsavedChanges() }).catch(() => {});
}

/** Регистрирует редактируемую форму; снимки хранятся только в памяти до размонтирования. */
export function useUnsavedChanges(value: () => unknown, enabled: () => boolean = () => true) {
	const baseline = ref(JSON.stringify(value()));
	const dirty = computed(() => enabled() && JSON.stringify(value()) !== baseline.value);
	const source = () => dirty.value;
	sources.add(source);
	const stop = watch(() => [enabled(), JSON.stringify(value()), baseline.value], reportDirty, { flush: 'sync' });
	/** Принимает загруженное или успешно сохранённое значение за исходное. */
	function markSaved() {
		baseline.value = JSON.stringify(value());
		reportDirty();
	}
	watch(
		enabled,
		(active) => {
			if (active) markSaved();
		},
		{ flush: 'sync' }
	);
	onBeforeUnmount(() => {
		stop();
		sources.delete(source);
		reportDirty();
	});
	/** Подтверждает закрытие диалога, оставляя отменённое редактирование открытым. */
	function beforeClose(done: () => void) {
		if (!dirty.value || window.confirm(unsavedWarning)) done();
	}
	return { dirty, markSaved, beforeClose };
}

/** Предупреждает о перезагрузке документа с несохранёнными формами. */
export function initializeUnsavedGuard() {
	/** Запрашивает стандартное подтверждение браузера при уничтожении документа. */
	function beforeUnload(event: BeforeUnloadEvent) {
		if (updateReload || !hasUnsavedChanges()) return;
		event.preventDefault();
		event.returnValue = '';
	}
	window.addEventListener('beforeunload', beforeUnload);
	return () => window.removeEventListener('beforeunload', beforeUnload);
}

/** Снимает защиту только после подтверждения уничтожения документа или завершения сессии. */
export function discardChanges() {
	sources.clear();
}

/** Временно снимает beforeunload после согласования обновления, не изменяя формы. */
export function allowUpdateReload(value: boolean) {
	updateReload = value;
}

/** Позволяет заметить правки формы после подтверждения установки. */
export function unsavedChangesRevision() {
	return revision;
}
