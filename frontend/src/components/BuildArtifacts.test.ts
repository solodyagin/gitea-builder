import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { AxiosError, AxiosHeaders } from 'axios';
import { http } from '@/api';
import BuildArtifacts from '@/components/BuildArtifacts.vue';

vi.mock('element-plus/es/components/alert/style/css', () => ({}));
vi.mock('element-plus/es/components/button/style/css', () => ({}));
vi.mock('element-plus/es/components/table/style/css', () => ({}));
vi.mock('element-plus/es/components/table-column/style/css', () => ({}));
vi.mock('@/api', () => ({ http: { get: vi.fn<typeof http.get>() }, errorText: (error: Error) => error.message }));

let wrapper: ReturnType<typeof mount> | undefined;

function responseError(status: number, data: unknown = {}) {
	return new AxiosError('Request failed', undefined, undefined, undefined, { status, data, statusText: '', headers: new AxiosHeaders(), config: { headers: new AxiosHeaders() } });
}

async function open(status = 'success', expiredAt?: string) {
	wrapper = mount(BuildArtifacts, { props: { buildId: 7, status, expiredAt } });
	await flushPromises();
	return wrapper;
}

describe('build artifact downloads', () => {
	beforeEach(() => {
		vi.resetAllMocks();
		vi.mocked(http.get).mockResolvedValue({
			data: {
				items: [
					{ path: 'nested/данные.txt', size: 5, sha256: 'a'.repeat(64) },
					{ path: 'empty', size: 0, sha256: 'b'.repeat(64) },
				],
			},
		});
		vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: vi.fn<typeof URL.createObjectURL>(() => 'blob:test'), revokeObjectURL: vi.fn<typeof URL.revokeObjectURL>() }));
		vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
	});

	afterEach(() => {
		wrapper?.unmount();
		vi.restoreAllMocks();
		vi.unstubAllGlobals();
	});

	it('lists files and downloads individual files and ZIP, releasing object URLs', async () => {
		const view = await open();
		const rows = view.findAll('.el-table__body-wrapper tr');
		expect(rows).toHaveLength(2);
		expect(rows[0]!.text()).toContain('nested/данные.txt');
		expect(rows[0]!.text()).toContain('5 Б');
		expect(rows[0]!.text()).toContain('a'.repeat(64));
		expect(rows[1]!.text()).toContain('empty');
		expect(rows[1]!.text()).toContain('0 Б');
		expect(view.findAll('th').map((header) => header.text())).toEqual(['Файл', 'Размер', 'SHA-256', '']);
		expect(rows[0]!.find('.artifact-file svg[data-icon="file"]').exists()).toBe(true);
		expect(rows[0]!.find('button svg[data-icon="download"]').exists()).toBe(true);
		expect(view.get('button').find('svg[data-icon="download"]').exists()).toBe(true);
		vi.mocked(http.get).mockResolvedValue({ data: new Blob(['hello']) });
		await view.get('[aria-label="Скачать nested/данные.txt"]').trigger('click');
		await flushPromises();
		expect(http.get).toHaveBeenLastCalledWith('/builds/7/artifacts/download', expect.objectContaining({ params: { path: 'nested/данные.txt' }, responseType: 'blob' }));
		expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:test');
		await view.findAll('button')[0]!.trigger('click');
		await flushPromises();
		expect(http.get).toHaveBeenLastCalledWith('/builds/7/artifacts/archive', expect.objectContaining({ responseType: 'blob' }));
		expect(URL.revokeObjectURL).toHaveBeenCalledTimes(2);
	});

	it.each([
		[0, '0 Б'],
		[512, '512 Б'],
		[1023, '1\u00a0023 Б'],
		[1024, '1 КБ'],
		[1536, '1,5 КБ'],
		[1024 ** 2 - 1024, '1\u00a0023 КБ'],
		[1024 ** 2, '1 МБ'],
		[1.5 * 1024 ** 2, '1,5 МБ'],
		[1.234 * 1024 ** 2, '1,2 МБ'],
		[1024 ** 3, '1 ГБ'],
		[1024 ** 4, '1 ТБ'],
		[1024 ** 5, '1 ПБ'],
		[1024 ** 6, '1 ЭБ'],
	])('formats %s bytes as %s', async (size, expected) => {
		vi.mocked(http.get).mockResolvedValue({ data: { items: [{ path: 'artifact.bin', size }] } });
		const view = await open();
		expect(view.get('.artifact-size').text()).toBe(expected);
	});

	it('waits for completion and loads files after a failed deployment', async () => {
		const view = await open('running');
		expect(http.get).not.toHaveBeenCalled();
		expect(view.text()).toContain('после завершения');
		await view.setProps({ status: 'failed' });
		await flushPromises();
		expect(view.text()).toContain('nested/данные.txt');
	});

	it.each([404, 410])('shows unavailable state for HTTP %s', async (status) => {
		vi.mocked(http.get).mockRejectedValue(responseError(status));
		const view = await open();
		expect(view.text()).toContain(status === 410 ? 'удалены по политике хранения' : 'Нет сохранённых артефактов');
		expect(view.findAll('button')).toHaveLength(0);
	});

	it('does not request expired artifacts', async () => {
		const view = await open('success', '2026-10-30T00:00:00Z');
		expect(http.get).not.toHaveBeenCalled();
		expect(view.text()).toContain('удалены по политике хранения');
	});

	it('ignores an old list after changing builds', async () => {
		let finish!: (value: { data: { items: { path: string; size: number }[] } }) => void;
		vi.mocked(http.get).mockImplementationOnce(() => new Promise((resolve) => (finish = resolve)));
		const view = await open();
		await view.setProps({ buildId: 8 });
		await flushPromises();
		finish({ data: { items: [{ path: 'stale', size: 1 }] } });
		await flushPromises();
		expect(view.text()).not.toContain('stale');
		expect(view.text()).toContain('nested/данные.txt');
	});

	it('decodes JSON errors received as Blob without creating download URLs', async () => {
		const view = await open();
		const blob = new Blob(['{"error":"artifacts expired"}']);
		Object.defineProperty(blob, 'text', { value: async () => '{"error":"artifacts expired"}' });
		vi.mocked(http.get).mockRejectedValue(responseError(410, blob));
		await view.findAll('button')[0]!.trigger('click');
		await flushPromises();
		expect(view.text()).toContain('artifacts expired');
		expect(URL.createObjectURL).not.toHaveBeenCalled();
	});

	it('cancels and ignores a download after navigation', async () => {
		const view = await open();
		let finish!: (value: { data: Blob }) => void;
		vi.mocked(http.get).mockImplementationOnce(() => new Promise((resolve) => (finish = resolve)));
		await view.findAll('button')[0]!.trigger('click');
		const signal = vi.mocked(http.get).mock.calls.at(-1)?.[1]?.signal;
		await view.setProps({ buildId: 8 });
		finish({ data: new Blob(['stale']) });
		await flushPromises();
		expect(signal?.aborted).toBe(true);
		expect(URL.createObjectURL).not.toHaveBeenCalled();
	});
});
