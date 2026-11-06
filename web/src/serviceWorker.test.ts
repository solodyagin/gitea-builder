// @vitest-environment node
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';
import { describe, expect, it, vi } from 'vitest';

const source = readFileSync(new URL('../public/sw.js', import.meta.url), 'utf8');

function worker() {
	const listeners = new Map<string, (event: unknown) => void>();
	const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(new Response('online'));
	const caches = {
		match: vi.fn<(url: string, options: { cacheName: string }) => Promise<Response>>().mockResolvedValue(new Response('offline')),
		keys: vi.fn<() => Promise<string[]>>().mockResolvedValue(['builder-pwa-v0', 'builder-pwa-v1', 'other-app']),
		delete: vi.fn<(key: string) => Promise<boolean>>().mockResolvedValue(true),
	};
	runInNewContext(source, {
		self: { location: { origin: 'https://builder.test' }, addEventListener: (name: string, listener: (event: unknown) => void) => listeners.set(name, listener) },
		caches,
		fetch,
		URL,
		Response,
	});
	return { listeners, fetch, caches };
}

describe('service worker boundaries', () => {
	it.each(['/api/projects', '/api/builds/1/artifacts/download', '/healthz', '/readyz', '/metrics', '/assets/main.js', '/unknown', 'https://other.test/builds'])(
		'does not intercept %s',
		(path) => {
			const { listeners, fetch } = worker();
			const respondWith = vi.fn<(response: Promise<Response>) => void>();
			listeners.get('fetch')!({ request: { method: 'GET', mode: 'navigate', url: new URL(path, 'https://builder.test').href }, respondWith });
			expect(respondWith).not.toHaveBeenCalled();
			expect(fetch).not.toHaveBeenCalled();
		}
	);

	it('uses the offline page only for failed SPA navigation and preserves HTTP errors', async () => {
		const { listeners, fetch, caches } = worker();
		const request = { method: 'GET', mode: 'navigate', url: 'https://builder.test/projects/42/edit' };
		let response!: Promise<Response>;
		const event = {
			request,
			respondWith: (value: Promise<Response>) => {
				response = value;
			},
		};
		fetch.mockResolvedValueOnce(new Response('server error', { status: 503 }));
		listeners.get('fetch')!(event);
		expect((await response).status).toBe(503);
		expect(caches.match).not.toHaveBeenCalled();
		fetch.mockRejectedValueOnce(new TypeError('offline'));
		listeners.get('fetch')!(event);
		expect(await (await response).text()).toBe('offline');
		expect(caches.match).toHaveBeenCalledWith('/offline.html', { cacheName: 'builder-pwa-v1' });
	});

	it('cleans only previous versions of its own cache', async () => {
		const { listeners, caches } = worker();
		let activation!: Promise<unknown>;
		listeners.get('activate')!({
			waitUntil: (value: Promise<unknown>) => {
				activation = value;
			},
		});
		await activation;
		expect(caches.delete).toHaveBeenCalledExactlyOnceWith('builder-pwa-v0');
	});
});
