import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createPinia, setActivePinia } from 'pinia';
import { http } from '@/api';
import { useBuildsStore } from '@/stores/builds';

vi.mock('@/api', () => ({ http: { get: vi.fn<typeof http.get>() } }));

beforeEach(() => {
	setActivePinia(createPinia());
	vi.clearAllMocks();
});

describe('cursor pagination', () => {
	it('loads pages and stops at the end', async () => {
		vi.mocked(http.get)
			.mockResolvedValueOnce({ data: { items: [{ id: 2 }], next_cursor: '2' } })
			.mockResolvedValueOnce({ data: { items: [{ id: 1 }], next_cursor: '' } });
		const store = useBuildsStore();
		await store.reset({ status: 'success' });
		await store.next();
		await store.next();
		expect(store.items.map((b) => b.id)).toEqual([2, 1]);
		expect(http.get).toHaveBeenCalledTimes(2);
		expect(store.more).toBe(false);
	});

	it('discards stale filter requests', async () => {
		let resolve: (v: unknown) => void = () => {};
		vi.mocked(http.get)
			.mockImplementationOnce(
				() =>
					new Promise((r) => {
						resolve = r;
					})
			)
			.mockResolvedValueOnce({ data: { items: [{ id: 3 }], next_cursor: '' } });
		const store = useBuildsStore();
		const stale = store.reset({ status: 'running' });
		await store.reset({ status: 'failed' });
		resolve({ data: { items: [{ id: 1 }], next_cursor: '' } });
		await stale;
		expect(store.items.map((b) => b.id)).toEqual([3]);
	});
});
