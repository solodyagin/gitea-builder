export interface PWAHandlers {
	available: (version: string) => void;
	status: (status: 'downloading' | 'preparing') => void;
	prepare: () => Promise<boolean>;
	commit: () => boolean | Promise<boolean>;
	abort: (error: string) => void;
}

/** Обменивается сообщениями с worker, освобождая порт и таймер при любом результате. */
export function workerRequest(worker: ServiceWorker, type: string, timeout = 15000): Promise<unknown> {
	return new Promise((resolve, reject) => {
		const channel = new MessageChannel();
		const timer = setTimeout(() => {
			channel.port1.close();
			reject(new Error('Service worker не ответил. Повторите попытку.'));
		}, timeout);
		channel.port1.onmessage = (event: MessageEvent<unknown>) => {
			clearTimeout(timer);
			channel.port1.close();
			resolve(event.data);
		};
		try {
			worker.postMessage({ channel: 'builder-pwa', type }, [channel.port2]);
		} catch (error) {
			clearTimeout(timer);
			channel.port1.close();
			channel.port2.close();
			reject(error);
		}
	});
}

/** Регистрирует PWA и управляет обновлением; iframe участвуют только в подготовке перезагрузки. */
export function registerPWA(handlers: PWAHandlers) {
	let registration: ServiceWorkerRegistration | undefined;
	let candidate: ServiceWorker | undefined;
	let stopped = false;
	let checking = false;
	let committed = '';
	let recovery: ReturnType<typeof setTimeout> | undefined;
	const watched = new Map<ServiceWorker, () => void>();
	const top = window.self === window.top;

	/** Отказ регистрации или поддержки оставляет обычный сайт работоспособным. */
	async function inspect() {
		if (stopped || !top || !registration) return;
		const worker = registration.waiting ?? registration.active;
		if (!worker) return;
		try {
			const result = await workerRequest(worker, 'version');
			if (
				!stopped &&
				result &&
				typeof result === 'object' &&
				(worker === registration.waiting || (worker === registration.active && 'installed' in result && result.installed === false)) &&
				'version' in result &&
				typeof result.version === 'string'
			) {
				candidate = worker;
				handlers.available(result.version);
			}
		} catch {
			// Старый worker не поддерживает протокол; следующая проверка повторит обнаружение.
		}
	}

	/** Подписывается и на уже устанавливаемый worker, и на последующие обновления. */
	function watchWorker() {
		const worker = registration?.installing;
		if (!worker || watched.has(worker)) return;
		const changed = () => {
			if (worker.state === 'installed' || worker.state === 'activated') void inspect();
		};
		watched.set(worker, changed);
		worker.addEventListener('statechange', changed);
		changed();
	}

	async function check() {
		if (!registration || checking || stopped || !top || !navigator.onLine) return;
		checking = true;
		try {
			await registration.update();
			await inspect();
		} catch {
			// Недоступный сервер не мешает использовать установленную версию.
		} finally {
			checking = false;
		}
	}
	function visible() {
		if (document.visibilityState === 'visible') void check();
	}

	/** Принимает команды только от worker приложения, а не от сообщений других окон. */
	async function receive(event: MessageEvent<unknown>) {
		const source = event.source;
		if (!source || !('scriptURL' in source) || source.scriptURL !== new URL('/sw.js', location.origin).href) return;
		const data = event.data;
		if (!data || typeof data !== 'object' || !('channel' in data) || data.channel !== 'builder-pwa' || !('type' in data)) return;
		const port = event.ports[0];
		switch (data.type) {
			case 'client-version':
				port?.postMessage(document.querySelector<HTMLMetaElement>('meta[name="builder-version"]')?.content ?? null);
				break;
			case 'downloading':
			case 'preparing':
				if (top) handlers.status(data.type);
				break;
			case 'prepare':
				port?.postMessage(top && (await handlers.prepare()));
				break;
			case 'commit': {
				const ready = await handlers.commit();
				if (ready && 'version' in data && typeof data.version === 'string') {
					committed = data.version;
					clearTimeout(recovery);
					recovery = setTimeout(() => {
						committed = '';
						handlers.abort('Перезагрузка не завершилась. Повторите установку.');
					}, 30000);
				}
				port?.postMessage(ready);
				break;
			}
			case 'aborted':
				clearTimeout(recovery);
				committed = '';
				handlers.abort('error' in data && typeof data.error === 'string' ? data.error : 'Установка отложена.');
				break;
			case 'reload':
				if (top && 'version' in data && data.version === committed) window.location.reload();
				break;
		}
		port?.close();
	}

	if (import.meta.env.PROD && 'serviceWorker' in navigator) {
		navigator.serviceWorker.addEventListener('message', receive);
		navigator.serviceWorker.startMessages?.();
		void (top ? navigator.serviceWorker.register('/sw.js', { scope: '/', updateViaCache: 'none' }) : navigator.serviceWorker.getRegistration())
			.then((value) => {
				if (stopped || !value) return;
				registration = value;
				registration.addEventListener('updatefound', watchWorker);
				watchWorker();
				void inspect();
				registration.active?.postMessage({ channel: 'builder-pwa', type: 'clean' });
			})
			.catch(() => {
				// Кэширование необязательно: интерфейс продолжает работать как обычный сайт.
			});
	}
	const timer = setInterval(
		() => {
			void check();
		},
		5 * 60 * 1000
	);
	window.addEventListener('online', check);
	document.addEventListener('visibilitychange', visible);

	return {
		/** Скачивание запускается только явным действием пользователя. */
		install() {
			const worker = candidate ?? registration?.waiting;
			if (!worker) return Promise.reject(new Error('Обновление недоступно. Перезагрузите страницу и повторите попытку.'));
			return workerRequest(worker, 'install', 180000).then((result) => {
				if (!result || typeof result !== 'object' || !('ok' in result) || result.ok !== true) throw new Error('Установка отложена. Проверьте остальные окна приложения.');
			});
		},
		stop() {
			stopped = true;
			clearTimeout(recovery);
			clearInterval(timer);
			window.removeEventListener('online', check);
			document.removeEventListener('visibilitychange', visible);
			if ('serviceWorker' in navigator) navigator.serviceWorker.removeEventListener('message', receive);
			registration?.removeEventListener('updatefound', watchWorker);
			for (const [worker, listener] of watched) worker.removeEventListener('statechange', listener);
		},
	};
}
