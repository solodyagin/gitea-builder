// --- External ---
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { computed, defineComponent, h, inject, provide } from 'vue';
import { ElMessage } from 'element-plus';

// --- Common ---
import { http } from '@/api';

// --- Types ---
import type { ComputedRef } from 'vue';
import type { DeployServer } from '@/types';

// --- Stores and composables ---
import { hasUnsavedChanges } from '@/composables/unsavedChanges';

// --- Components ---
import DeployServers from '@/components/DeployServers.vue';

vi.mock('element-plus/es/components/button/style/css', () => ({}));
vi.mock('element-plus/es/components/alert/style/css', () => ({}));
vi.mock('element-plus/es/components/table/style/css', () => ({}));
vi.mock('element-plus/es/components/table-column/style/css', () => ({}));
vi.mock('element-plus/es/components/tooltip/style/css', () => ({}));
vi.mock('element-plus/es/components/dialog/style/css', () => ({}));
vi.mock('element-plus/es/components/form/style/css', () => ({}));
vi.mock('element-plus/es/components/form-item/style/css', () => ({}));
vi.mock('element-plus/es/components/input/style/css', () => ({}));
vi.mock('element-plus/es/components/input-number/style/css', () => ({}));
vi.mock('element-plus/es/components/select/style/css', () => ({}));
vi.mock('element-plus/es/components/option/style/css', () => ({}));
vi.mock('element-plus/es/components/checkbox/style/css', () => ({}));
vi.mock('element-plus/es/components/row/style/css', () => ({}));
vi.mock('element-plus/es/components/col/style/css', () => ({}));
vi.mock('@/api', () => ({
	http: { get: vi.fn<typeof http.get>(), post: vi.fn<typeof http.post>(), patch: vi.fn<typeof http.patch>(), delete: vi.fn<typeof http.delete>() },
	errorText: (error: Error) => error.message,
}));
vi.mock('element-plus', async (original) => ({
	...(await original<object>()),
	ElMessage: { success: vi.fn<(message: string) => void>(), error: vi.fn<(message: string) => void>() },
}));

const Button = defineComponent({
	props: ['loading', 'disabled', 'nativeType'],
	setup:
		(props, { slots }) =>
		() =>
			h('button', { type: props.nativeType || 'button', disabled: !!(props.loading || props.disabled) }, slots.default?.()),
});
const Dialog = defineComponent({
	props: ['modelValue'],
	emits: ['update:modelValue', 'closed'],
	setup:
		(props, { slots }) =>
		() =>
			props.modelValue ? h('section', { role: 'dialog' }, slots.default?.()) : null,
});
const Input = defineComponent({
	props: ['modelValue', 'type'],
	emits: ['update:modelValue'],
	setup:
		(props, { emit }) =>
		() =>
			h(props.type === 'textarea' ? 'textarea' : 'input', {
				value: props.modelValue,
				onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
			}),
});
const Table = defineComponent({
	props: ['data'],
	setup(props, { slots }) {
		provide(
			'rows',
			computed(() => props.data)
		);
		return () => h('div', slots.default?.());
	},
});
const Column = defineComponent({
	setup(_, { slots }) {
		const rows = inject<ComputedRef<DeployServer[]>>('rows')!;
		return () =>
			h(
				'div',
				rows.value.map((row) => slots.default?.({ row }))
			);
	},
});
const Field = defineComponent({
	props: ['label'],
	setup:
		(props, { slots }) =>
		() =>
			h('label', [props.label, slots.default?.()]),
});
const server = {
	description: 'Основной сервер',
	id: 7,
	kind: 'ssh',
	name: 'Test server',
	host: 'saved.example.org',
	port: 22,
	user: 'deploy',
	host_key: '',
	allow_personal_projects: false,
};
let wrapper: ReturnType<typeof mount>;

/** Монтирует форму с управляемыми HTTP-ответами и видимыми действиями таблицы. */
async function open(items: object[] = []) {
	vi.mocked(http.get).mockResolvedValue({ data: { items } });
	wrapper = mount(DeployServers, {
		global: {
			stubs: {
				ElButton: Button,
				ElDialog: Dialog,
				ElTable: Table,
				ElTableColumn: Column,
				ElFormItem: Field,
				ElInput: Input,
				ElInputNumber: Input,
				ElSelect: Input,
				ElOption: true,
				ElCheckbox: true,
				ElForm: { template: '<form><slot /></form>' },
				ElRow: { template: '<div><slot /></div>' },
				ElCol: { template: '<div><slot /></div>' },
				ElTooltip: { template: '<div><slot /></div>' },
				ElAlert: true,
				AppIcon: true,
				RouterLink: true,
			},
		},
	});
	await flushPromises();
}

/** Нажимает действие по видимому тексту или доступной подписи. */
async function click(name: string) {
	await wrapper
		.findAll('button')
		.find((button) => button.attributes('aria-label') === name || button.text() === name)!
		.trigger('click');
	await flushPromises();
}

/** Меняет значение поля по его пользовательской подписи. */
async function fill(label: string, value: string) {
	await wrapper
		.findAll('label')
		.find((field) => field.text().startsWith(label))!
		.get('input, textarea')
		.setValue(value);
}

beforeEach(() => {
	vi.clearAllMocks();
	vi.mocked(http.post).mockReset().mockResolvedValue({});
});
afterEach(() => wrapper?.unmount());

describe('SSH connection checks', () => {
	it('checks current form values without saving and reports success', async () => {
		await open();
		await click('Добавить назначение');
		await fill('SSH host', 'new.example.org');
		await fill('Приватный SSH-ключ', 'private-test-key');
		await click('Проверить соединение');
		expect(http.post).toHaveBeenCalledExactlyOnceWith(
			'/deploy-servers/test',
			{ host: 'new.example.org', port: 22, user: 'deploy', ssh_key: 'private-test-key', host_key: '' },
			{ signal: expect.any(AbortSignal) }
		);
		expect(http.patch).not.toHaveBeenCalled();
		expect(ElMessage.success).toHaveBeenCalledWith('SSH-соединение установлено');
		expect(wrapper.find('[role="dialog"]').exists()).toBe(true);
	});

	it('checks saved parameters from the table and uses form overrides with a blank key when editing', async () => {
		await open([server]);
		await click('Проверить соединение');
		expect(http.post).toHaveBeenLastCalledWith('/deploy-servers/7/test', {}, { signal: expect.any(AbortSignal) });
		await click('Изменить');
		await fill('SSH host', 'changed.example.org');
		await wrapper
			.get('[role="dialog"]')
			.findAll('button')
			.find((button) => button.text() === 'Проверить соединение')!
			.trigger('click');
		await flushPromises();
		expect(http.post).toHaveBeenLastCalledWith('/deploy-servers/7/test', expect.objectContaining({ host: 'changed.example.org', ssh_key: '' }), {
			signal: expect.any(AbortSignal),
		});
	});

	it('blocks repeated checks, displays errors and allows retry', async () => {
		await open([server]);
		let reject!: (reason: Error) => void;
		vi.mocked(http.post).mockImplementationOnce(
			() =>
				new Promise((_, fail) => {
					reject = fail;
				})
		);
		await click('Проверить соединение');
		expect(wrapper.get('button[aria-label="Проверить соединение"]').attributes('disabled')).toBeDefined();
		await click('Проверить соединение');
		expect(http.post).toHaveBeenCalledTimes(1);
		reject(new Error('SSH failed'));
		await flushPromises();
		expect(ElMessage.error).toHaveBeenCalledWith('SSH failed');
		await click('Проверить соединение');
		expect(http.post).toHaveBeenCalledTimes(2);
	});

	it.each(['edit', 'close', 'unmount'])('cancels on %s and ignores stale success and failure', async (action) => {
		await open();
		await click('Добавить назначение');
		let resolve!: (response: object) => void;
		let reject!: (reason: Error) => void;
		vi.mocked(http.post).mockImplementationOnce(
			() =>
				new Promise((done, fail) => {
					resolve = done;
					reject = fail;
				})
		);
		await click('Проверить соединение');
		const signal = vi.mocked(http.post).mock.calls[0]![2]!.signal!;
		if (action === 'edit') await fill('SSH host', 'edited.example.org');
		if (action === 'close') wrapper.getComponent(Dialog).vm.$emit('update:modelValue', false);
		if (action === 'unmount') wrapper.unmount();
		expect(signal.aborted).toBe(true);
		if (action === 'close') reject(new Error('late failure'));
		else resolve({});
		await flushPromises();
		expect(ElMessage.success).not.toHaveBeenCalled();
		expect(ElMessage.error).not.toHaveBeenCalled();
		if (action === 'edit') {
			await click('Проверить соединение');
		}
		expect(http.post).toHaveBeenCalledTimes(action === 'edit' ? 2 : 1);
	});

	it('does not offer SSH checking for S3', async () => {
		await open([{ ...server, kind: 's3' }]);
		expect(wrapper.find('button[aria-label="Проверить соединение"]').exists()).toBe(false);
		await click('Изменить');
		expect(wrapper.get('[role="dialog"]').text()).not.toContain('Проверить соединение');
	});
});

describe('server descriptions', () => {
	it.each(['ssh', 's3'])('creates a %s destination with a multiline description', async (kind) => {
		await open();
		await click('Добавить назначение');
		await fill('Тип', kind);
		await fill('Описание', 'Production\nОсновное назначение');
		expect(hasUnsavedChanges()).toBe(true);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.post).toHaveBeenCalledWith('/deploy-servers', expect.objectContaining({ kind, description: 'Production\nОсновное назначение' }));
		expect(hasUnsavedChanges()).toBe(false);
	});

	it('renders descriptions as text and permits editing and clearing them', async () => {
		await open([{ ...server, description: '<b>Основной сервер</b>' }]);
		expect(wrapper.get('.server-description').text()).toBe('<b>Основной сервер</b>');
		expect(wrapper.get('.server-description').find('b').exists()).toBe(false);
		await click('Изменить');
		expect(
			wrapper
				.findAll('label')
				.find((label) => label.text().startsWith('Описание'))!
				.get('textarea').element.value
		).toBe('<b>Основной сервер</b>');
		await fill('Описание', 'Staging');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenLastCalledWith('/deploy-servers/7', expect.objectContaining({ description: 'Staging' }));
		await click('Изменить');
		await fill('Описание', '');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenLastCalledWith('/deploy-servers/7', expect.objectContaining({ description: '' }));
	});

	it('shows a placeholder for an empty description', async () => {
		await open([{ ...server, description: '' }]);
		expect(wrapper.get('.server-description').text()).toBe('—');
	});
});
