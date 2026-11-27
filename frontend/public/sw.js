// vite-plugin-pwa injectManifest внедряет ресурсы; загрузка обновлений отложена до согласия.
const ASSETS = self.__WB_MANIFEST;
const RELEASE = { assets: ASSETS.map((asset) => ({ path: new URL(asset.url, self.location.origin).pathname, integrity: asset.integrity })) };
let CACHE_NAME;
const releaseReady = crypto.subtle.digest('SHA-256', new TextEncoder().encode(JSON.stringify(ASSETS))).then((digest) => {
	RELEASE.version = Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, '0')).join('');
	CACHE_NAME = `${CACHE_PREFIX}${RELEASE.version}`;
});
const CACHE_PREFIX = 'builder-pwa-';
const READY = '/__builder_pwa_complete__';
const INSTALLED = '/__builder_pwa_installed__';
const TRANSACTION = '/__builder_pwa_transaction__';
let downloading;
let installing = false;
let approvedClients = [];

/** Исключает API, скачивания, неизвестные и служебные адреса. */
function isPage(path) {
	return /^\/(?:$|login\/?$|(?:x\/)?(?:builds(?:\/\d+)?|projects(?:\/(?:new|\d+\/(?:edit|notifications)))?|users|auth-events|audit-events|settings|help(?:\/[^/]+)?)\/?$)/.test(
		path
	);
}

async function windows() {
	return (await self.clients.matchAll({ type: 'window', includeUncontrolled: true })).filter((client) => client.frameType === 'top-level' && isPage(new URL(client.url).pathname));
}

/** Ответ ограничен по времени: спящее или старое окно не разрешает установку молча. */
function ask(client, type) {
	return new Promise((resolve, reject) => {
		const channel = new MessageChannel();
		const timer = setTimeout(() => {
			channel.port1.close();
			reject(new Error('Одно из окон не ответило. Вернитесь во все окна приложения и повторите установку.'));
		}, 15000);
		channel.port1.onmessage = (event) => {
			clearTimeout(timer);
			channel.port1.close();
			resolve(event.data);
		};
		try {
			client.postMessage({ channel: 'builder-pwa', type, version: RELEASE.version }, [channel.port2]);
		} catch (error) {
			clearTimeout(timer);
			channel.port1.close();
			channel.port2.close();
			reject(error);
		}
	});
}

async function broadcast(type, extra = {}) {
	for (const client of await windows()) client.postMessage({ channel: 'builder-pwa', type, version: RELEASE.version, ...extra });
}

/** Маркер записывается последним: частично скачанная версия никогда не используется. */
async function download() {
	await releaseReady;
	if (downloading) return downloading;
	downloading = (async () => {
		const cache = await caches.open(CACHE_NAME);
		if (await cache.match(READY)) return;
		try {
			// Ограничиваем число одновременных запросов, включая ленивые страницы и шрифты.
			let next = 0;
			const results = await Promise.allSettled(
				Array.from({ length: 6 }, async () => {
					while (next < RELEASE.assets.length) {
						const asset = RELEASE.assets[next++];
						const response = await fetch(
							new Request(asset.path === '/index.html' ? '/' : asset.path, {
								cache: 'no-store',
								integrity: asset.integrity,
								credentials: 'omit',
								redirect: 'error',
								signal: AbortSignal.timeout(30000),
							})
						);
						if (!response.ok) throw new Error('Не удалось скачать файлы новой версии. Проверьте сеть и повторите попытку.');
						await cache.put(asset.path, response);
					}
				})
			);
			const failure = results.find((result) => result.status === 'rejected');
			if (failure) throw failure.reason;
			await cache.put(READY, new Response(RELEASE.version));
		} catch (error) {
			await caches.delete(CACHE_NAME);
			throw error;
		}
	})();
	try {
		await downloading;
	} finally {
		downloading = undefined;
	}
}

/** Не удаляет файлы документов, продолжающих работать на прежней версии. */
async function clean() {
	await releaseReady;
	if (!(await (await caches.open(CACHE_NAME)).match(INSTALLED))) return;
	const clients = await windows();
	const versions = await Promise.all(clients.map((client) => ask(client, 'client-version').catch(() => null)));
	if (versions.some((version) => typeof version !== 'string' || !/^[a-f0-9]{64}$/.test(version))) return;
	const keep = new Set([CACHE_NAME, ...versions.map((version) => `${CACHE_PREFIX}${version}`)]);
	if (self.registration.waiting) {
		const pending = await ask(self.registration.waiting, 'version').catch(() => null);
		if (!pending?.version) return;
		keep.add(`${CACHE_PREFIX}${pending.version}`);
	}
	await Promise.all((await caches.keys()).filter((name) => name.startsWith(CACHE_PREFIX) && !keep.has(name)).map((name) => caches.delete(name)));
}

async function installUpdate() {
	await releaseReady;
	if (installing) throw new Error('Установка уже выполняется в другом окне.');
	installing = true;
	try {
		await broadcast('downloading');
		await download();
		await broadcast('preparing');
		const clients = await windows();
		const tops = clients.filter((client) => client.frameType === 'top-level');
		const answers = await Promise.all(tops.map((client) => ask(client, 'prepare')));
		if (answers.some((answer) => answer !== true)) throw new Error('Установка отложена. Несохранённые изменения сохранены в открытых окнах.');
		const current = await windows();
		if (current.length !== clients.length || current.some((client) => !clients.some((previous) => previous.id === client.id)))
			throw new Error('Список открытых страниц изменился. Повторите установку.');
		// Снимаем beforeunload во всех документах только после общего согласия.
		const ready = await Promise.all(current.map((client) => ask(client, 'commit')));
		if (ready.some((answer) => answer !== true)) throw new Error('Не удалось подготовить все страницы. Повторите установку.');
		const finalClients = await windows();
		if (finalClients.length !== current.length || finalClients.some((client) => !current.some((previous) => previous.id === client.id)))
			throw new Error('Список открытых страниц изменился. Повторите установку.');
		approvedClients = tops.map((client) => client.id);
		await (await caches.open(CACHE_NAME)).put(TRANSACTION, new Response(JSON.stringify(approvedClients)));
		if (self.registration.active?.scriptURL && self.registration.waiting) await self.skipWaiting();
		else {
			await (await caches.open(CACHE_NAME)).put(INSTALLED, new Response(RELEASE.version));
			await reloadApproved();
		}
	} catch (error) {
		await broadcast('aborted', { error: error instanceof Error ? error.message : 'Не удалось установить обновление. Повторите попытку.' });
		throw error;
	} finally {
		installing = false;
	}
}

async function reloadApproved() {
	const cache = await caches.open(CACHE_NAME);
	const transaction = await cache.match(TRANSACTION);
	approvedClients = transaction ? await transaction.json() : [];
	await cache.delete(TRANSACTION);
	await self.clients.claim();
	for (const id of approvedClients) {
		const client = await self.clients.get(id);
		client?.postMessage({ channel: 'builder-pwa', type: 'reload', version: RELEASE.version });
	}
	const reloaded = approvedClients.length > 0;
	approvedClients = [];
	return reloaded;
}

self.addEventListener('install', (event) => {
	// Только первая установка скачивает файлы без диалога.
	if (!self.registration.active) event.waitUntil(download().then(async () => (await caches.open(CACHE_NAME)).put(INSTALLED, new Response(RELEASE.version))));
});

self.addEventListener('activate', (event) => {
	event.waitUntil(
		(async () => {
			await releaseReady;
			// Закрытие всех окон активирует worker естественно, но не означает согласия на скачивание.
			const cache = await caches.open(CACHE_NAME);
			if ((await cache.match(INSTALLED)) || (await cache.match(TRANSACTION))) {
				await cache.put(INSTALLED, new Response(RELEASE.version));
				if (!(await reloadApproved())) await clean();
			}
		})()
	);
});

self.addEventListener('message', (event) => {
	const sourceURL = event.source?.url || event.source?.scriptURL;
	if (event.data?.channel !== 'builder-pwa' || !sourceURL || new URL(sourceURL).origin !== self.location.origin) return;
	const port = event.ports[0];
	if (event.data.type === 'version')
		event.waitUntil(releaseReady.then(async () => port?.postMessage({ version: RELEASE.version, installed: !!(await (await caches.open(CACHE_NAME)).match(INSTALLED)) })));
	if (event.data.type === 'install' && event.source.frameType === 'top-level' && isPage(new URL(event.source.url).pathname)) {
		event.waitUntil(
			installUpdate().then(
				() => port?.postMessage({ ok: true }),
				() => port?.postMessage({ ok: false })
			)
		);
	}
	if (event.data.type === 'clean') event.waitUntil(clean());
});

self.addEventListener('fetch', (event) => {
	const { request } = event;
	const url = new URL(request.url);
	if (request.method !== 'GET' || url.origin !== self.location.origin) return;
	const navigation = request.mode === 'navigate' && isPage(url.pathname);
	const asset = RELEASE.assets.some((entry) => entry.path === url.pathname);
	if (!navigation && !asset) {
		// Старые хешированные чанки нужны открытым документам до общей установки.
		if (!url.pathname.startsWith('/assets/')) return;
		event.respondWith(caches.match(url.pathname).then((cached) => cached || fetch(request)));
		return;
	}
	event.respondWith(
		(async () => {
			await releaseReady;
			// До согласия на новую версию сохраняем комплект прежней даже после закрытия всех окон.
			const names = [CACHE_NAME, ...(await caches.keys()).filter((name) => name.startsWith(CACHE_PREFIX) && name !== CACHE_NAME).reverse()];
			for (const name of names) {
				const cache = await caches.open(name);
				if (!(await cache.match(INSTALLED))) continue;
				const response = await cache.match(navigation ? '/index.html' : url.pathname);
				if (!response) continue;
				if (!navigation) return response;
				const headers = new Headers(response.headers);
				headers.delete('content-length');
				return new Response((await response.text()).replace('</head>', `<meta name="builder-version" content="${name.slice(CACHE_PREFIX.length)}" /></head>`), { headers });
			}
			try {
				return await fetch(request);
			} catch (error) {
				if (navigation) return (await caches.match('/offline.html')) || Response.error();
				throw error;
			}
		})()
	);
});
