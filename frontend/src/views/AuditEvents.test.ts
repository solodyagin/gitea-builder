import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { defineComponent, h } from 'vue';
import AuditEvents from '@/views/AuditEvents.vue';
import { http } from '@/api';

vi.mock('element-plus/es/components/base/style/css', () => ({}));
vi.mock('element-plus/es/components/table/style/css', () => ({}));
vi.mock('element-plus/es/components/table-column/style/css', () => ({}));
vi.mock('element-plus/es/components/tag/style/css', () => ({}));
vi.mock('element-plus/es/components/button/style/css', () => ({}));
vi.mock('element-plus/es/components/alert/style/css', () => ({}));
vi.mock('element-plus/es/components/input/style/css', () => ({}));
vi.mock('element-plus/es/components/select/style/css', () => ({}));
vi.mock('element-plus/es/components/option/style/css', () => ({}));
vi.mock('element-plus/es/components/date-picker/style/css', () => ({}));

vi.mock('@/api', () => ({ http: { get: vi.fn<typeof http.get>() }, errorText: (error: Error) => error.message }));

const auditGet = vi.fn<typeof http.get>();
const projectsGet = vi.fn<typeof http.get>();
const setScrollTop = vi.fn<(top: number) => void>();
const observers: { fire: () => void; disconnect: ReturnType<typeof vi.fn>; options: IntersectionObserverInit }[] = [];
const Table = defineComponent({
	props: ['data'],
	setup(props, { slots, expose }) {
		expose({ setScrollTop });
		return () => h('div', { class: 'el-scrollbar__wrap' }, [props.data.map((row: { id: number }) => h('p', { class: 'event' }, String(row.id))), slots.append?.()]);
	},
});
const Button = defineComponent({
	props: ['loading', 'nativeType'],
	setup(props, { slots }) {
		return () => h('button', { type: props.nativeType || 'button', disabled: !!props.loading }, slots.default?.());
	},
});
let wrapper: ReturnType<typeof mount>;

async function open() {
	wrapper = mount(AuditEvents, {
		global: {
			stubs: { ElTable: Table, ElTableColumn: true, ElButton: Button, ElDatePicker: true, ElInput: true, ElSelect: true, ElOption: true, ElAlert: true, RouterLink: true },
		},
	});
	await flushPromises();
}

async function click(text: string) {
	await wrapper
		.findAll('button')
		.find((button) => button.text() === text)!
		.trigger('click');
	await flushPromises();
}

function page(ids: number[], cursor = '') {
	return { data: { items: ids.map((id) => ({ id })), next_cursor: cursor } };
}

describe('audit table pagination', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auditGet.mockReset();
		projectsGet.mockReset().mockResolvedValue({ data: { items: [] } });
		vi.mocked(http.get).mockImplementation((url, config) => (url === '/projects' ? projectsGet(url, config) : auditGet(url, config)));
		observers.length = 0;
		vi.stubGlobal(
			'IntersectionObserver',
			class {
				constructor(callback: IntersectionObserverCallback, options: IntersectionObserverInit) {
					observers.push({
						fire: () => callback([{ isIntersecting: true } as IntersectionObserverEntry], this as unknown as IntersectionObserver),
						disconnect: this.disconnect,
						options,
					});
				}
				observe = vi.fn<() => void>();
				disconnect = vi.fn<() => void>();
			}
		);
	});
	afterEach(() => {
		wrapper?.unmount();
		vi.unstubAllGlobals();
	});

	it('renders project links and retries unavailable names without hiding audit rows', async () => {
		projectsGet.mockRejectedValueOnce(new Error('offline')).mockResolvedValue({ data: { items: [{ id: 1, name: 'myapp' }] } });
		auditGet.mockResolvedValue({
			data: {
				items: [1, 2].map((id) => ({ id, project_id: id, resource_type: 'project', resource_id: id, action: 'project.update', created_at: '2026-01-01T00:00:00Z' })),
				next_cursor: '',
			},
		});
		wrapper = mount(AuditEvents, {
			global: {
				stubs: {
					ElButton: Button,
					ElDatePicker: true,
					ElInput: true,
					ElSelect: true,
					ElOption: true,
					ElAlert: true,
					RouterLink: defineComponent({ props: ['to'], template: '<a :href="to"><slot /></a>' }),
				},
			},
		});
		await flushPromises();
		expect(wrapper.text()).toContain('Проект #1');
		expect(wrapper.text()).toContain('Проект #2');
		await click('Обновить');
		expect(wrapper.get('a[href="/projects/1/edit"]').text()).toBe('Проект myapp');
		expect(wrapper.find('a[href="/projects/2/edit"]').exists()).toBe(false);
		expect(wrapper.text()).toContain('Проект #2');
	});

	it.each(['from', 'to'] as const)('sends a single %s boundary as UTC and omits it after clearing', async (boundary) => {
		auditGet.mockResolvedValue(page([1]));
		await open();
		const picker = wrapper.findAllComponents({ name: 'ElDatePicker' })[boundary === 'from' ? 0 : 1]!;
		const date = new Date(2026, 10, 6, 14, 25);
		picker.vm.$emit('update:modelValue', date);
		expect(auditGet).toHaveBeenCalledTimes(1);
		await wrapper.find('form').trigger('submit');
		await flushPromises();
		const params = auditGet.mock.calls.at(-1)![1]!.params;
		expect(params).toEqual(expect.objectContaining({ [boundary]: date.toISOString() }));
		expect(params).not.toHaveProperty(boundary === 'from' ? 'to' : 'from');
		picker.vm.$emit('update:modelValue', null);
		await wrapper.find('form').trigger('submit');
		await flushPromises();
		expect(auditGet.mock.calls.at(-1)![1]!.params).not.toHaveProperty(boundary);
	});

	it('keeps the applied period on refresh and pagination, then clears both boundaries on reset', async () => {
		auditGet.mockResolvedValue(page([3], '3'));
		await open();
		const pickers = wrapper.findAllComponents({ name: 'ElDatePicker' });
		const from = new Date(2026, 10, 6, 9, 15);
		const to = new Date(2026, 10, 6, 18, 45);
		pickers[0]!.vm.$emit('update:modelValue', from);
		pickers[1]!.vm.$emit('update:modelValue', to);
		await wrapper.find('form').trigger('submit');
		await flushPromises();
		const period = { from: from.toISOString(), to: to.toISOString() };
		expect(auditGet.mock.calls.at(-1)![1]!.params).toMatchObject(period);
		pickers[0]!.vm.$emit('update:modelValue', new Date(2026, 10, 7));
		pickers[1]!.vm.$emit('update:modelValue', null);
		await click('Обновить');
		expect(auditGet.mock.calls.at(-1)![1]!.params).toMatchObject(period);
		await click('Загрузить ещё');
		expect(auditGet.mock.calls.at(-1)![1]!.params).toMatchObject({ ...period, cursor: '3' });
		await click('Сбросить');
		const params = auditGet.mock.calls.at(-1)![1]!.params;
		expect(params).not.toHaveProperty('from');
		expect(params).not.toHaveProperty('to');
		for (const picker of pickers) expect(picker.props('modelValue')).toBeNull();
	});

	it('appends pages once, rechecks a visible marker and stops at the end', async () => {
		auditGet
			.mockResolvedValueOnce(page([3], '3'))
			.mockResolvedValueOnce(page([2], '2'))
			.mockResolvedValueOnce(page([1]));
		await open();
		expect(observers[0]!.options.root).toBe(wrapper.find('.el-scrollbar__wrap').element);
		expect(observers[0]!.options.rootMargin).toBe('0px 0px 200px 0px');
		observers[0]!.fire();
		observers[0]!.fire();
		await flushPromises();
		expect(auditGet).toHaveBeenCalledTimes(2);
		expect(auditGet).toHaveBeenLastCalledWith('/audit-events', expect.objectContaining({ params: expect.objectContaining({ cursor: '3' }) }));
		expect(wrapper.findAll('.event').map((row) => row.text())).toEqual(['3', '2']);
		expect(setScrollTop).toHaveBeenCalledTimes(1);
		expect(observers[0]!.disconnect).toHaveBeenCalled();
		observers[1]!.fire();
		await flushPromises();
		expect(wrapper.findAll('.event').map((row) => row.text())).toEqual(['3', '2', '1']);
		expect(wrapper.find('.audit-scroll-marker').exists()).toBe(false);
		expect(wrapper.text()).not.toContain('Загрузить ещё');
	});

	it('keeps rows after failure and retries the same cursor only on demand', async () => {
		auditGet
			.mockResolvedValueOnce(page([2], '2'))
			.mockRejectedValueOnce(new Error('offline'))
			.mockResolvedValueOnce(page([1]));
		await open();
		observers[0]!.fire();
		await flushPromises();
		expect(wrapper.findAll('.event')).toHaveLength(1);
		expect(wrapper.find('.audit-scroll-marker').exists()).toBe(false);
		observers[0]!.fire();
		expect(auditGet).toHaveBeenCalledTimes(2);
		await click('Повторить');
		expect(auditGet).toHaveBeenLastCalledWith('/audit-events', expect.objectContaining({ params: expect.objectContaining({ cursor: '2' }) }));
		expect(wrapper.findAll('.event')).toHaveLength(2);
	});

	it.each(['search', 'refresh', 'reset'])('cancels pending pagination on %s and ignores its late response', async (action) => {
		let resolveOld!: (value: ReturnType<typeof page>) => void;
		auditGet
			.mockResolvedValueOnce(page([3], '3'))
			.mockImplementationOnce(
				() =>
					new Promise((resolve) => {
						resolveOld = resolve;
					})
			)
			.mockResolvedValueOnce(page([9]));
		await open();
		observers[0]!.fire();
		await flushPromises();
		const signal = auditGet.mock.calls[1]![1]!.signal!;
		if (action === 'search') {
			wrapper.findComponent({ name: 'ElInput' }).vm.$emit('update:modelValue', ' operator ');
			await wrapper.find('form').trigger('submit');
			await flushPromises();
		} else await click(action === 'refresh' ? 'Обновить' : 'Сбросить');
		expect(signal.aborted).toBe(true);
		expect(setScrollTop).toHaveBeenLastCalledWith(0);
		expect(auditGet).toHaveBeenLastCalledWith('/audit-events', expect.objectContaining({ params: expect.objectContaining({ cursor: undefined }) }));
		expect(auditGet).toHaveBeenLastCalledWith('/audit-events', expect.objectContaining({ params: expect.objectContaining({ q: action === 'search' ? 'operator' : '' }) }));
		resolveOld(page([2], '2'));
		await flushPromises();
		expect(wrapper.findAll('.event').map((row) => row.text())).toEqual(['9']);
	});

	it('retries the first page after an initial failure', async () => {
		auditGet.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(page([1]));
		await open();
		await click('Повторить');
		expect(wrapper.findAll('.event')).toHaveLength(1);
	});

	it('disconnects the observer and cancels a pending request on unmount', async () => {
		auditGet.mockResolvedValueOnce(page([2], '2')).mockImplementationOnce(() => new Promise(() => {}));
		await open();
		observers[0]!.fire();
		const signal = auditGet.mock.calls[1]![1]!.signal!;
		wrapper.unmount();
		expect(signal.aborted).toBe(true);
		expect(observers[0]!.disconnect).toHaveBeenCalled();
		observers[0]!.fire();
		expect(auditGet).toHaveBeenCalledTimes(2);
	});
});
