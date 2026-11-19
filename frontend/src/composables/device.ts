import { onMounted, onUnmounted, ref } from 'vue';
import { http, errorText } from '@/api';

export interface DeviceAuthorization {
	flow_id: string;
	user_code: string;
	verification_uri: string;
	verification_uri_complete?: string;
	expires_in: number;
	interval: number;
}

/** Управляет подтверждением Zitadel, соблюдая интервал опроса и отменяя запросы при уходе со страницы. */
export function useDeviceLogin(complete: (token: string) => Promise<void>) {
	const enabled = ref(false);
	const authorization = ref<DeviceAuthorization>();
	const error = ref('');
	const busy = ref(false);
	let controller: AbortController | undefined;
	let timer: ReturnType<typeof setTimeout> | undefined;

	/** Останавливает текущую попытку и удаляет отображаемый код. */
	function cancel() {
		controller?.abort();
		clearTimeout(timer);
		authorization.value = undefined;
		busy.value = false;
	}

	/** Начинает отдельную попытку входа и ожидает подтверждения до истечения кода. */
	async function start() {
		cancel();
		const attempt = new AbortController();
		controller = attempt;
		busy.value = true;
		error.value = '';
		try {
			const { data } = await http.post<DeviceAuthorization>('/auth/zitadel/device', {}, { signal: attempt.signal });
			if (attempt.signal.aborted) return;
			authorization.value = data;
			const expires = Date.now() + data.expires_in * 1000;
			let interval = data.interval;
			while (!attempt.signal.aborted) {
				if (Date.now() >= expires) throw new Error('Время подтверждения истекло. Начните вход заново.');
				await new Promise<void>((resolve) => {
					const finish = () => {
						attempt.signal.removeEventListener('abort', finish);
						resolve();
					};
					timer = setTimeout(finish, Math.min(interval * 1000, expires - Date.now()));
					attempt.signal.addEventListener('abort', finish, { once: true });
				});
				if (attempt.signal.aborted) return;
				if (Date.now() >= expires) throw new Error('Время подтверждения истекло. Начните вход заново.');
				const response = await http.post('/auth/zitadel/token', { flow_id: data.flow_id }, { signal: attempt.signal });
				if (attempt.signal.aborted) return;
				if (response.data.access_token) {
					await complete(response.data.access_token);
					return;
				}
				interval = Math.max(5, response.data.interval || interval);
			}
		} catch (failure) {
			if (!attempt.signal.aborted) error.value = errorText(failure);
		} finally {
			if (controller === attempt) {
				busy.value = false;
				authorization.value = undefined;
			}
		}
	}

	onMounted(async () => {
		try {
			enabled.value = (await http.get('/auth/providers')).data.zitadel;
		} catch {
			enabled.value = false;
		}
	});

	onUnmounted(cancel);

	return { enabled, authorization, error, busy, start, cancel };
}
