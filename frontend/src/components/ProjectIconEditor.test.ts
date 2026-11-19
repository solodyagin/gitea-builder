import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import ProjectIconEditor from '@/components/ProjectIconEditor.vue';

vi.mock('element-plus/es/components/button/style/css', () => ({}));

/** Заменяет декодер браузера, чтобы управлять размерами и моментом завершения загрузки. */
function mockImage(width = 16, height = 8) {
	class MockImage {
		naturalWidth = width;
		naturalHeight = height;
		onload?: () => void;
		set src(_value: string) {
			queueMicrotask(() => this.onload?.());
		}
	}
	vi.stubGlobal('Image', MockImage);
}

/** Передаёт файл через обычное событие input. */
async function select(view: ReturnType<typeof mount>, file: File) {
	const input = view.get('input');
	Object.defineProperty(input.element, 'files', { configurable: true, value: [file] });
	await input.trigger('change');
}

afterEach(() => vi.unstubAllGlobals());

describe('project icon editor', () => {
	it('previews the file locally and allows removal', async () => {
		mockImage();
		const view = mount(ProjectIconEditor, { props: { modelValue: '', 'onUpdate:modelValue': (value: string) => view.setProps({ modelValue: value }) } });
		await select(view, new File(['png bytes'], 'icon.png', { type: 'image/png' }));
		await vi.waitFor(() => expect(view.props('modelValue')).toMatch(/^data:image\/png;base64,/));
		expect(view.find('img').exists()).toBe(true);
		expect(view.emitted('busy')?.at(-1)).toEqual([false]);
		await view
			.findAll('button')
			.find((button) => button.text() === 'Удалить иконку')!
			.trigger('click');
		expect(view.props('modelValue')).toBe('');
		view.unmount();
	});

	it.each([new File(['svg'], 'icon.svg', { type: 'image/svg+xml' }), new File([new Uint8Array(1024 * 1024 + 1)], 'big.png', { type: 'image/png' })])(
		'keeps the previous image on an invalid file',
		async (file) => {
			const view = mount(ProjectIconEditor, { props: { modelValue: 'previous' } });
			await select(view, file);
			expect(view.get('[role="alert"]').text()).toContain('до 1 МиБ');
			expect(view.emitted('update:modelValue')).toBeUndefined();
			view.unmount();
		}
	);

	it('rejects excessive dimensions without replacing the image', async () => {
		mockImage(2049, 1);
		const view = mount(ProjectIconEditor, { props: { modelValue: 'previous' } });
		await select(view, new File(['bytes'], 'wide.jpg', { type: 'image/jpeg' }));
		await vi.waitFor(() => expect(view.find('[role="alert"]').exists()).toBe(true));
		expect(view.emitted('update:modelValue')).toBeUndefined();
		view.unmount();
	});

	it('ignores reading that finishes after unmount', async () => {
		mockImage();
		const view = mount(ProjectIconEditor, { props: { modelValue: '' } });
		await select(view, new File(['bytes'], 'icon.png', { type: 'image/png' }));
		view.unmount();
		await flushPromises();
		expect(view.emitted('update:modelValue')).toBeUndefined();
	});
});
