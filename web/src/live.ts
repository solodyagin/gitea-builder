import { onMounted, onUnmounted, ref } from 'vue';
import { accessToken } from './api';

export function useLive(update: () => Promise<void>) {
	const connected = ref(false);
	let ws: WebSocket | undefined;
	let timer: ReturnType<typeof setTimeout> | undefined;
	let closed = false;
	let pending = false;

	async function connect() {
		if (closed) return;

		try {
			await accessToken();
		} catch {
			timer = setTimeout(connect, 5000);
			return;
		}
		if (closed) return;

		ws = new WebSocket(
			`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/builds/stream?token=${encodeURIComponent(localStorage.getItem('gb_access') || '')}`
		);

		ws.onopen = () => {
			connected.value = true;
			void update().catch(() => {});
		};

		ws.onmessage = () => {
			if (!pending) {
				pending = true;
				setTimeout(() => {
					pending = false;
					if (!closed) void update().catch(() => {});
				}, 100);
			}
		};

		ws.onclose = () => {
			connected.value = false;
			if (!closed) timer = setTimeout(connect, 2500);
		};
	}

	onMounted(connect);

	onUnmounted(() => {
		closed = true;
		clearTimeout(timer);
		ws?.close();
	});

	return connected;
}
