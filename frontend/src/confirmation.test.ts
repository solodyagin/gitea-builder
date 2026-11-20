// --- External ---
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';

// --- Common ---
import { confirmation } from '@/confirmation';

// --- Components ---
import ConfirmationDialog from '@/components/ConfirmationDialog.vue';

vi.mock('element-plus/es/components/button/style/css', () => ({}));
vi.mock('element-plus/es/components/dialog/style/css', () => ({}));

afterEach(() => {
	document.body.innerHTML = '';
});

describe('confirmation dialogs', () => {
	it.each(['confirm', 'cancel', 'close'] as const)('settles once on %s with text and icons', async (action) => {
		const view = mount(ConfirmationDialog, {
			props: { message: '<b>Remove?</b>', title: 'Confirmation', confirmButtonText: 'Remove', cancelButtonText: 'Keep' },
			global: { stubs: { ElDialog: { name: 'ElDialog', template: '<section><slot /><slot name="footer" /></section>' }, ElButton: { template: '<button><slot /></button>' } } },
		});
		expect(view.text()).toContain('<b>Remove?</b>');
		expect(view.find('b').exists()).toBe(false);
		expect(view.get('button').find('svg').exists()).toBe(true);
		if (action === 'close') view.getComponent({ name: 'ElDialog' }).vm.$emit('update:modelValue', false);
		else await view.findAll('button')[action === 'confirm' ? 1 : 0]!.trigger('click');
		await view.findAll('button')[0]!.trigger('click');
		expect(view.emitted('settle')).toEqual([[action]]);
		view.unmount();
	});

	it('resolves confirmation and rejects cancellation, releasing the mounted dialog', async () => {
		const result = confirmation.confirm('Proceed?', 'Action', { confirmButtonText: 'Proceed', cancelButtonText: 'Cancel' });
		await flushPromises();
		const confirm = Array.from(document.querySelectorAll('button')).find((button) => button.textContent?.includes('Proceed'))!;
		confirm.click();
		await expect(result).resolves.toBe('confirm');
		await flushPromises();
		// В jsdom transition заканчивается после кадров анимации.
		await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull());
		const cancelled = confirmation.confirm('Proceed?', 'Action', { cancelButtonText: 'Keep' }).catch((reason: unknown) => reason);
		await flushPromises();
		Array.from(document.querySelectorAll('button'))
			.find((button) => button.textContent?.includes('Keep'))!
			.click();
		await expect(cancelled).resolves.toBe('cancel');
		await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull());
	});
});
