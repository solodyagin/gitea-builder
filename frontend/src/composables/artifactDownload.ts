import { onUnmounted, ref, toValue, watch } from 'vue';
import type { MaybeRefOrGetter } from 'vue';
import axios from 'axios';
import { http, errorText } from '@/api';

/** Скачивает артефакты сборки с авторизацией; смена контекста отменяет запрос и сбрасывает ошибки. */
export function useArtifactDownload(buildId: MaybeRefOrGetter<number>, context: MaybeRefOrGetter<unknown> = buildId) {
	const downloading = ref(false);
	const error = ref('');
	let generation = 0;
	let controller: AbortController | undefined;

	/** Отменяет прежнее скачивание и запрещает его ответу менять текущий интерфейс. */
	function reset() {
		generation++;
		controller?.abort();
		downloading.value = false;
		error.value = '';
	}

	/** Сохраняет файл или ZIP и освобождает временный URL, декодируя ошибки сервера из Blob. */
	async function download(path?: string) {
		if (downloading.value) return;
		const current = generation;
		const id = toValue(buildId);
		controller = new AbortController();
		downloading.value = true;
		error.value = '';
		try {
			const { data } = await http.get<Blob>(`/builds/${id}/artifacts/${path === undefined ? 'archive' : 'download'}`, {
				params: path === undefined ? undefined : { path },
				responseType: 'blob',
				signal: controller.signal,
			});
			if (current !== generation) return;
			const url = URL.createObjectURL(data);
			const anchor = document.createElement('a');
			try {
				anchor.href = url;
				anchor.download = path?.split('/').at(-1) ?? `build-${id}-artifacts.zip`;
				document.body.append(anchor);
				anchor.click();
			} finally {
				anchor.remove();
				URL.revokeObjectURL(url);
			}
		} catch (cause) {
			let message = errorText(cause);
			if (axios.isAxiosError(cause) && cause.response?.data instanceof Blob) {
				try {
					const body: unknown = JSON.parse(await cause.response.data.text());
					if (typeof body === 'object' && body !== null && 'error' in body && typeof body.error === 'string' && body.error) message = body.error;
				} catch {
					/* Невалидный JSON сохраняет исходное сообщение HTTP-клиента. */
				}
			}
			if (current === generation && !axios.isCancel(cause)) error.value = message;
		} finally {
			if (current === generation) downloading.value = false;
		}
	}

	watch(() => toValue(context), reset, { flush: 'sync' });
	onUnmounted(reset);
	return { downloading, error, download };
}
