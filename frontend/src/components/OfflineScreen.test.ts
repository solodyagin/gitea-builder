import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { nextTick } from 'vue';
import OfflineScreen from '@/components/OfflineScreen.vue';

const wrappers: ReturnType<typeof mount>[] = [];

async function connection(online: boolean) {
	vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(online);
	window.dispatchEvent(new Event(online ? 'online' : 'offline'));
	await nextTick();
	await nextTick();
}

describe('offline screen', () => {
	beforeEach(() => {
		vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(true);
		Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
			configurable: true,
			value: function (this: HTMLDialogElement) {
				this.open = true;
			},
		});
		Object.defineProperty(HTMLDialogElement.prototype, 'close', {
			configurable: true,
			value: function (this: HTMLDialogElement) {
				this.open = false;
			},
		});
	});
	afterEach(() => {
		wrappers.forEach((wrapper) => wrapper.unmount());
		wrappers.length = 0;
		vi.restoreAllMocks();
		Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
		Reflect.deleteProperty(HTMLDialogElement.prototype, 'close');
	});

	it('opens on connection loss and closes on recovery', async () => {
		const wrapper = mount(OfflineScreen);
		wrappers.push(wrapper);
		expect(wrapper.get('dialog').element.open).toBe(false);
		await connection(false);
		expect(wrapper.get('dialog').element.open).toBe(true);
		expect(wrapper.text()).toContain('Нет подключения');
		const cancel = new Event('cancel', { cancelable: true });
		wrapper.get('dialog').element.dispatchEvent(cancel);
		expect(cancel.defaultPrevented).toBe(true);
		await connection(true);
		expect(wrapper.get('dialog').element.open).toBe(false);
	});

	it('opens when mounted offline and releases listeners on unmount', () => {
		vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false);
		const remove = vi.spyOn(window, 'removeEventListener');
		const wrapper = mount(OfflineScreen);
		expect(wrapper.get('dialog').element.open).toBe(true);
		wrapper.unmount();
		expect(remove).toHaveBeenCalledWith('online', expect.any(Function));
		expect(remove).toHaveBeenCalledWith('offline', expect.any(Function));
	});
});
