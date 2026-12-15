import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { defineComponent, h } from 'vue';
import { http } from '@/api';
import type { UpdatePublicationResponse } from '@/types';
import UpdatePublicationDialog from '@/components/UpdatePublicationDialog.vue';

vi.mock('element-plus/es/components/alert/style/css', () => ({}));
vi.mock('element-plus/es/components/scrollbar/style/css', () => ({}));
vi.mock('element-plus/es/components/button/style/css', () => ({}));
vi.mock('element-plus/es/components/tooltip/style/css', () => ({}));
vi.mock('element-plus/es/components/dialog/style/css', () => ({}));
vi.mock('element-plus/es/components/form/style/css', () => ({}));
vi.mock('element-plus/es/components/form-item/style/css', () => ({}));
vi.mock('element-plus/es/components/input/style/css', () => ({}));
vi.mock('element-plus/es/components/select/style/css', () => ({}));
vi.mock('element-plus/es/components/option/style/css', () => ({}));
vi.mock('element-plus/es/components/checkbox/style/css', () => ({}));
vi.mock('@/api', () => ({ http: { get: vi.fn<typeof http.get>(), put: vi.fn<typeof http.put>(), post: vi.fn<typeof http.post>() }, errorText: (error: Error) => error.message }));
const access = vi.hoisted(() => ({ isAdmin: true }));
vi.mock('@/stores/auth', () => ({ useAuthStore: () => access }));
const Button = defineComponent({
	props: ['disabled', 'nativeType'],
	setup:
		(props, { slots }) =>
		() =>
			h('button', { disabled: props.disabled, type: props.nativeType || 'button' }, slots.default?.()),
});
const Input = defineComponent({
	props: ['modelValue', 'type'],
	emits: ['update:modelValue'],
	setup:
		(props, { emit, slots }) =>
		() =>
			h('div', [
				h(props.type === 'textarea' ? 'textarea' : 'input', {
					value: props.modelValue,
					onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
				}),
				slots.append?.(),
			]),
});
let wrapper: ReturnType<typeof mount> | undefined;
let response: UpdatePublicationResponse;

/** Открывает диалог с контролируемым HTTP-клиентом. */
async function open() {
	wrapper = mount(UpdatePublicationDialog, {
		props: { projectId: 7, hasEnvironments: false },
		global: {
			stubs: {
				ElDialog: { template: '<section role="dialog"><slot /></section>' },
				ElScrollbar: { template: '<div><slot /></div>' },
				ElForm: { template: '<form><slot /></form>' },
				ElFormItem: { props: ['label'], template: '<label>{{ label }}<slot /></label>' },
				ElTooltip: { template: '<span><slot /></span>' },
				ElButton: Button,
				ElInput: Input,
				ElCheckbox: true,
				ElAlert: { props: ['title'], template: '<p role="alert">{{ title }}</p>' },
				AppIcon: true,
			},
		},
	});
	await flushPromises();
	return wrapper;
}

/** Находит действие по видимой подписи. */
async function click(label: string) {
	const button = wrapper?.findAll('button').find((item) => item.text() === label || item.attributes('aria-label') === label);
	if (!button) throw new Error(`Button missing: ${label}`);
	await button.trigger('click');
	await flushPromises();
}

beforeEach(() => {
	vi.resetAllMocks();
	access.isAdmin = true;
	response = {
		settings: {
			enabled: false,
			environment: '',
			base_url: 'https://builder.example',
			linux_binary: 'linux/application',
			linux_metadata: 'linux/release.json',
			windows_binary: 'windows/application.exe',
			windows_metadata: 'windows/release.json',
			key_id: 'key',
			public_key: 'PUBLIC KEY',
			active_build_id: 12,
			last_error: '',
		},
		links: { 'linux-amd64': 'https://builder.example/linux/latest.manifest.json', 'windows-amd64': 'https://builder.example/windows/latest.manifest.json' },
	};
	vi.mocked(http.get).mockImplementation(async () => ({ data: structuredClone(response) }));
	vi.mocked(http.put).mockResolvedValue({});
	vi.mocked(http.post).mockResolvedValue({});
	vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined) } });
});
afterEach(() => {
	wrapper?.unmount();
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
});

describe('update publication', () => {
	it('shows published build and copies the selected platform manifest URL', async () => {
		const view = await open();
		expect(view.text()).toContain('Опубликована сборка №12');
		await click('Скопировать ссылку windows-amd64');
		expect(navigator.clipboard.writeText).toHaveBeenCalledWith(response.links['windows-amd64']);
		expect(view.text()).toContain('Ссылка скопирована');
	});
	it('saves editable settings without submitting public keys or publication state', async () => {
		const view = await open();
		const field = view.findAll('label').find((item) => item.text().includes('Публичный HTTPS-префикс'));
		if (!field) throw new Error('Prefix field missing');
		await field.get('input').setValue('https://new.example');
		await view.get('form').trigger('submit');
		await flushPromises();
		expect(http.put).toHaveBeenCalledWith('/projects/7/update-publication', expect.objectContaining({ base_url: 'https://new.example' }), expect.anything());
		const payload = vi.mocked(http.put).mock.calls[0]?.[1];
		expect(payload).not.toHaveProperty('key_id');
		expect(payload).not.toHaveProperty('active_build_id');
		expect(view.text()).toContain('Ожидается следующая успешная сборка');
	});
	it('requires confirmation before replacing a key', async () => {
		await open();
		const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
		await click('Заменить ключ');
		expect(http.post).not.toHaveBeenCalled();
		confirm.mockReturnValue(true);
		await click('Заменить ключ');
		expect(http.post).toHaveBeenCalledWith('/projects/7/update-publication/key', { confirm: true }, expect.anything());
	});
	it('hides key management from the project owner', async () => {
		access.isAdmin = false;
		const view = await open();
		expect(view.text()).not.toContain('Заменить ключ');
		expect(view.text()).toContain('Скачать открытый ключ');
	});
	it('reports load errors and supports retry', async () => {
		vi.mocked(http.get).mockRejectedValueOnce(new Error('Load failed'));
		const view = await open();
		expect(view.text()).toContain('Load failed');
		await click('Повторить');
		expect(view.text()).toContain('Опубликована сборка №12');
	});
	it('aborts requests when closed and ignores a late load response', async () => {
		let resolve: ((value: { data: UpdatePublicationResponse }) => void) | undefined;
		vi.mocked(http.get).mockImplementationOnce(
			() =>
				new Promise((done) => {
					resolve = done;
				})
		);
		const view = await open();
		const signal = vi.mocked(http.get).mock.calls[0]?.[1]?.signal;
		view.unmount();
		expect(signal?.aborted).toBe(true);
		resolve?.({ data: response });
		await flushPromises();
		expect(http.put).not.toHaveBeenCalled();
	});
});
