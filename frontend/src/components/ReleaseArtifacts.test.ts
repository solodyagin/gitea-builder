import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { AxiosError, AxiosHeaders } from 'axios';
import { http } from '@/api';
import type { Release } from '@/types';
import ReleaseArtifacts from '@/components/ReleaseArtifacts.vue';

vi.mock('element-plus/es/components/alert/style/css', () => ({}));
vi.mock('element-plus/es/components/button/style/css', () => ({}));
vi.mock('@/api', () => ({ http: { get: vi.fn<typeof http.get>() }, errorText: (error: Error) => error.message }));

const release: Release = {
	id: 2,
	project_id: 1,
	build_id: 9,
	artifact_build_id: 7,
	source_release_id: 1,
	commit_sha: 'a'.repeat(40),
	status: 'success',
	created_at: '',
	finished_at: null,
	artifacts: [{ path: 'nested/app', size: 5, sha256: 'f'.repeat(64) }],
	targets: [],
};
let wrapper: ReturnType<typeof mount> | undefined;

/** Монтирует артефакты исторического релиза независимо от текущей страницы сборки. */
function open(value = release) {
	wrapper = mount(ReleaseArtifacts, { props: { release: value } });
	return wrapper;
}

describe('release artifact downloads', () => {
	beforeEach(() => {
		vi.resetAllMocks();
		vi.mocked(http.get).mockResolvedValue({ data: new Blob(['hello']) });
		vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
		vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: vi.fn<typeof URL.createObjectURL>(() => 'blob:release'), revokeObjectURL: vi.fn<typeof URL.revokeObjectURL>() }));
	});
	afterEach(() => {
		wrapper?.unmount();
		vi.restoreAllMocks();
		vi.unstubAllGlobals();
	});
	it('downloads files and ZIP through the release build, including a source release', async () => {
		const view = open();
		expect(view.text()).toContain('f'.repeat(64));
		await view.get('[aria-label="Скачать nested/app"]').trigger('click');
		await flushPromises();
		expect(http.get).toHaveBeenLastCalledWith('/builds/9/artifacts/download', expect.objectContaining({ params: { path: 'nested/app' }, responseType: 'blob' }));
		await view.get('button').trigger('click');
		await flushPromises();
		expect(http.get).toHaveBeenLastCalledWith('/builds/9/artifacts/archive', expect.objectContaining({ responseType: 'blob' }));
		expect(URL.revokeObjectURL).toHaveBeenCalledTimes(2);
	});
	it.each([
		{ ...release, artifacts_expired_at: '2026-01-01T00:00:00Z' },
		{ ...release, artifacts: [] },
	])('offers no downloads for an expired or empty set', (value) => {
		const view = open(value);
		expect(view.findAll('button')).toHaveLength(0);
		expect(http.get).not.toHaveBeenCalled();
	});
	it('shows a Blob error beside the release and permits retry', async () => {
		const view = open();
		const blob = new Blob();
		Object.defineProperty(blob, 'text', { value: async () => '{"error":"artifacts expired"}' });
		vi.mocked(http.get).mockRejectedValueOnce(
			new AxiosError('Request failed', undefined, undefined, undefined, {
				status: 410,
				data: blob,
				statusText: '',
				headers: new AxiosHeaders(),
				config: { headers: new AxiosHeaders() },
			})
		);
		await view.get('button').trigger('click');
		await flushPromises();
		expect(view.text()).toContain('artifacts expired');
		expect(URL.createObjectURL).not.toHaveBeenCalled();
		await view.get('button').trigger('click');
		await flushPromises();
		expect(view.text()).not.toContain('artifacts expired');
		expect(URL.createObjectURL).toHaveBeenCalledOnce();
	});
	it('cancels a download and ignores its result when the release expires', async () => {
		let finish: ((value: { data: Blob }) => void) | undefined;
		vi.mocked(http.get).mockImplementationOnce(
			() =>
				new Promise((resolve) => {
					finish = resolve;
				})
		);
		const view = open();
		await view.get('button').trigger('click');
		const signal = vi.mocked(http.get).mock.calls.at(-1)?.[1]?.signal;
		await view.setProps({ release: { ...release, artifacts_expired_at: '2026-01-01T00:00:00Z' } });
		finish?.({ data: new Blob(['stale']) });
		await flushPromises();
		expect(signal?.aborted).toBe(true);
		expect(URL.createObjectURL).not.toHaveBeenCalled();
	});
	it('keeps downloads independent between release cards and cancels them on unmount', async () => {
		vi.mocked(http.get).mockImplementation(() => new Promise(() => {}));
		const first = open();
		const second = mount(ReleaseArtifacts, { props: { release: { ...release, id: 3, build_id: 10 } } });
		try {
			await first.get('button').trigger('click');
			await second.get('button').trigger('click');
			expect(http.get).toHaveBeenCalledTimes(2);
			const signals = vi.mocked(http.get).mock.calls.map((call) => call[1]?.signal);
			first.unmount();
			expect(signals[0]?.aborted).toBe(true);
			expect(signals[1]?.aborted).toBe(false);
			second.unmount();
			expect(signals[1]?.aborted).toBe(true);
		} finally {
			second.unmount();
		}
	});
});
