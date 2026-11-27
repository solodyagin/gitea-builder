// @vitest-environment node
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';
import { webcrypto } from 'node:crypto';
import { MessageChannel } from 'node:worker_threads';
import { describe, expect, it, vi } from 'vitest';

const source = readFileSync(new URL('../public/sw.js', import.meta.url), 'utf8');
const origin = 'https://builder.test';
const assets = ['/index.html', '/offline.html', '/assets/main.js', '/assets/lazy.js', '/favicon.svg'];

function worker(options: { active?: boolean; clients?: { id: string; frameType: string; postMessage: ReturnType<typeof vi.fn> }[] } = {}) {
	const listeners = new Map<string, (event: unknown) => void>();
	const stores = new Map<string, Map<string, Response>>();
	const fetch = vi
		.fn<typeof globalThis.fetch>()
		.mockImplementation(async (request) => new Response(String(request instanceof Request ? new URL(request.url).pathname.replace(/^\/$/, '/index.html') : request)));
	const caches = {
		open: vi.fn<
			(
				name: string
			) => Promise<{ match: (url: string) => Promise<Response | undefined>; put: (url: string, response: Response) => Promise<void>; delete: (url: string) => Promise<boolean> }>
		>(async (name) => {
			let store = stores.get(name);
			if (!store) {
				store = new Map();
				stores.set(name, store);
			}
			return {
				match: async (url: string) => store.get(url)?.clone(),
				put: async (url: string, response: Response) => {
					store.set(url, response.clone());
				},
				delete: async (url: string) => store.delete(url),
			};
		}),
		match: vi.fn<(url: string) => Promise<Response | undefined>>(async (url) => {
			for (const store of stores.values()) {
				if (store.has(url)) return store.get(url)?.clone();
			}
		}),
		keys: vi.fn<() => Promise<string[]>>(async () => [...stores.keys()]),
		delete: vi.fn<(key: string) => Promise<boolean>>(async (key) => stores.delete(key)),
	};
	const clients = options.clients ?? [];
	const skipWaiting = vi.fn<() => Promise<void>>(async () => {});
	runInNewContext(source, {
		self: {
			__WB_MANIFEST: assets.map((url) => ({ url, revision: 'fixture', integrity: 'sha256-fixture' })),
			location: { origin },
			registration: { active: options.active ? { scriptURL: `${origin}/sw.js` } : null, waiting: options.active ? {} : null },
			clients: {
				matchAll: async () => clients.map((client) => ({ ...client, url: `${origin}/login` })),
				claim: vi.fn<() => Promise<void>>(async () => {}),
				get: async (id: string) => clients.find((client) => client.id === id),
			},
			skipWaiting,
			addEventListener: (name: string, listener: (event: unknown) => void) => listeners.set(name, listener),
		},
		caches,
		fetch,
		URL,
		Response,
		Headers,
		TextEncoder,
		crypto: webcrypto,
		Uint8Array,
		MessageChannel,
		setTimeout,
		clearTimeout,
		AbortSignal,
		Request: class extends Request {
			constructor(url: string, init: RequestInit) {
				super(new URL(url, origin), init);
			}
		},
	});
	async function trigger(name: string, extra = {}) {
		let task = Promise.resolve<unknown>(undefined);
		listeners.get(name)?.({
			waitUntil: (value: Promise<unknown>) => {
				task = value;
			},
			...extra,
		});
		await task;
	}
	async function navigate(path: string, mode = 'navigate', method = 'GET') {
		let response: Promise<Response> | undefined;
		listeners.get('fetch')?.({
			request: { method, mode, url: new URL(path, origin).href },
			respondWith: (value: Promise<Response>) => {
				response = value;
			},
		});
		return response;
	}
	return { fetch, caches, stores, trigger, navigate, skipWaiting };
}

function client(id: string, accept = true) {
	return {
		id,
		frameType: 'top-level',
		postMessage: vi.fn<(message: { type: string }, ports?: MessagePort[]) => void>((message, ports) => {
			const reply = message.type === 'prepare' ? accept : message.type === 'client-version' ? 'a'.repeat(64) : true;
			ports?.[0]?.postMessage(reply);
			ports?.[0]?.close();
		}),
	};
}

async function install(current: ReturnType<typeof worker>) {
	await current.trigger('install');
}

describe('service worker caching', () => {
	it('downloads the complete frontend only on first installation', async () => {
		const first = worker();
		await install(first);
		expect(first.fetch).toHaveBeenCalledTimes(assets.length);
		expect([...first.stores.values()][0]?.has('/__builder_pwa_complete__')).toBe(true);
		const update = worker({ active: true });
		await install(update);
		expect(update.fetch).not.toHaveBeenCalled();
	});

	it.each(['/api/projects', '/api/builds/1/artifacts/download', '/healthz', '/readyz', '/metrics', '/unknown', 'https://other.test/builds'])(
		'does not intercept %s',
		async (path) => {
			const current = worker();
			expect(await current.navigate(path)).toBeUndefined();
			expect(current.fetch).not.toHaveBeenCalled();
		}
	);

	it('serves cached SPA routes including detached windows and lazy modules without network', async () => {
		const current = worker();
		await install(current);
		current.fetch.mockRejectedValue(new TypeError('offline'));
		expect(await (await current.navigate('/projects/42/edit'))?.text()).toBe('/index.html');
		expect(await (await current.navigate('/x/projects/new'))?.text()).toBe('/index.html');
		expect(await (await current.navigate('/assets/lazy.js', 'cors'))?.text()).toBe('/assets/lazy.js');
		expect(await current.navigate('/projects', 'navigate', 'POST')).toBeUndefined();
	});

	it('does not publish an incomplete cache and permits retry', async () => {
		const current = worker();
		current.fetch.mockRejectedValueOnce(new TypeError('integrity mismatch'));
		await expect(install(current)).rejects.toThrow('integrity mismatch');
		expect(current.stores.size).toBe(0);
		await install(current);
		expect([...current.stores.values()][0]?.has('/__builder_pwa_complete__')).toBe(true);
	});

	it('keeps the working version when any window refuses the update', async () => {
		const clients = [client('first'), client('second', false)];
		const current = worker({ active: true, clients });
		await current.trigger('message', { data: { channel: 'builder-pwa', type: 'install' }, source: { url: `${origin}/login`, frameType: 'top-level' }, ports: [] });
		expect(current.skipWaiting).not.toHaveBeenCalled();
		for (const item of clients) expect(item.postMessage).toHaveBeenCalledWith(expect.objectContaining({ type: 'aborted' }));
		expect([...current.stores.values()][0]?.has('/__builder_pwa_complete__')).toBe(true);
	});

	it('postpones installation if a window does not reply within fifteen seconds', async () => {
		vi.useFakeTimers();
		try {
			let started = () => {};
			const preparing = new Promise<void>((resolve) => {
				started = resolve;
			});
			const silent = {
				id: 'silent',
				frameType: 'top-level',
				postMessage: vi.fn<(message: { type: string }, ports?: MessagePort[]) => void>((message, ports) => {
					if (message.type === 'prepare') started();
					ports?.[0]?.close();
				}),
			};
			const current = worker({ active: true, clients: [silent] });
			const task = current.trigger('message', { data: { channel: 'builder-pwa', type: 'install' }, source: { url: `${origin}/login`, frameType: 'top-level' }, ports: [] });
			await preparing;
			await vi.advanceTimersByTimeAsync(15001);
			await task;
			expect(current.skipWaiting).not.toHaveBeenCalled();
			expect(silent.postMessage).toHaveBeenCalledWith(expect.objectContaining({ type: 'aborted' }));
		} finally {
			vi.useRealTimers();
		}
	});

	it('does not install a downloaded version after a refused update activates naturally', async () => {
		const current = worker({ active: true, clients: [client('refusing', false)] });
		await current.trigger('message', { data: { channel: 'builder-pwa', type: 'install' }, source: { url: `${origin}/login`, frameType: 'top-level' }, ports: [] });
		await current.trigger('activate');
		expect([...current.stores.values()][0]?.has('/__builder_pwa_complete__')).toBe(true);
		expect([...current.stores.values()][0]?.has('/__builder_pwa_installed__')).toBe(false);
	});

	it('cleans obsolete caches while preserving versions used by open documents and other apps', async () => {
		const current = worker({ clients: [client('current')] });
		await install(current);
		const own = [...current.stores.keys()][0];
		current.stores.set('builder-pwa-v3', new Map());
		current.stores.set(`builder-pwa-${'a'.repeat(64)}`, new Map());
		current.stores.set('other-app', new Map());
		await current.trigger('message', { data: { channel: 'builder-pwa', type: 'clean' }, source: { url: `${origin}/login` }, ports: [] });
		expect([...current.stores.keys()]).toEqual([own, `builder-pwa-${'a'.repeat(64)}`, 'other-app']);
	});

	it('does not download an update when a waiting worker activates naturally', async () => {
		const current = worker({ active: true });
		await current.trigger('activate');
		expect(current.fetch).not.toHaveBeenCalled();
	});

	it('activates only after every window has agreed and reloads the approved windows', async () => {
		const clients = [client('first'), client('second')];
		const current = worker({ active: true, clients });
		await current.trigger('message', { data: { channel: 'builder-pwa', type: 'install' }, source: { url: `${origin}/login`, frameType: 'top-level' }, ports: [] });
		expect(current.skipWaiting).toHaveBeenCalledOnce();
		await current.trigger('activate');
		for (const item of clients) expect(item.postMessage).toHaveBeenCalledWith(expect.objectContaining({ type: 'reload' }));
	});
});
