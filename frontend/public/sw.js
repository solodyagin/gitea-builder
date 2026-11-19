const CACHE_PREFIX = 'builder-pwa-';
const CACHE_NAME = `${CACHE_PREFIX}v1`;
const OFFLINE_URL = '/offline.html';

// Кэш содержит только публичную автономную страницу, без данных приложения.
self.addEventListener('install', (event) => {
	event.waitUntil(caches.open(CACHE_NAME).then((cache) => cache.add(new Request(OFFLINE_URL, { cache: 'reload' }))));
});

self.addEventListener('activate', (event) => {
	event.waitUntil(caches.keys().then((keys) => Promise.all(keys.filter((key) => key.startsWith(CACHE_PREFIX) && key !== CACHE_NAME).map((key) => caches.delete(key)))));
});

self.addEventListener('fetch', (event) => {
	const { request } = event;
	const url = new URL(request.url);
	// Обрабатываем только навигацию по страницам SPA, исключая скачивания и служебные URL.
	if (
		request.method !== 'GET' ||
		request.mode !== 'navigate' ||
		url.origin !== self.location.origin ||
		!/^\/(?:$|login\/?$|builds(?:\/\d+)?\/?$|projects(?:\/(?:new|\d+\/(?:edit|notifications)))?\/?$|users\/?$|auth-events\/?$|audit-events\/?$|settings\/?$|help(?:\/[^/]+)?\/?$)/.test(
			url.pathname
		)
	)
		return;
	event.respondWith(fetch(request).catch(async () => (await caches.match(OFFLINE_URL, { cacheName: CACHE_NAME })) || Response.error()));
});
