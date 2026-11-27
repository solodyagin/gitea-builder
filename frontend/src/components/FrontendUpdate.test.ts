// --- External ---
import { afterEach, describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { nextTick } from 'vue';

// --- Types ---
import type { PWAHandlers } from '@/pwa';

// --- Components ---
import FrontendUpdate from '@/components/FrontendUpdate.vue';

const mocks = vi.hoisted(() => ({
	install: vi.fn<() => Promise<void>>(async () => {}),
	stop: vi.fn<() => void>(),
	allow: vi.fn<(value: boolean) => void>(),
	revision: vi.fn<() => number>(() => 0),
	handlers: undefined as PWAHandlers | undefined,
}));
vi.mock('@/pwa', () => ({
	registerPWA: (handlers: PWAHandlers) => {
		mocks.handlers = handlers;
		return { install: mocks.install, stop: mocks.stop };
	},
}));
vi.mock('@/composables/unsavedChanges', () => ({ allowUpdateReload: mocks.allow, unsavedChangesRevision: mocks.revision }));
const wrappers: ReturnType<typeof mount>[] = [];
function component(dirty = false) {
	const wrapper = mount(FrontendUpdate, {
		props: { hasChanges: () => dirty, changesRevision: () => '' },
		global: {
			stubs: {
				ElDialog: { props: ['modelValue'], template: '<div v-if="modelValue" role="dialog"><slot /><slot name="footer" /></div>' },
				ElTooltip: { template: '<slot />' },
				ElButton: { template: '<button><slot /></button>' },
				AppIcon: true,
			},
		},
	});
	wrappers.push(wrapper);
	const handlers = mocks.handlers;
	if (!handlers) throw new Error('PWA handlers missing');
	return { wrapper, handlers };
}
function button(wrapper: ReturnType<typeof mount>, text: string) {
	const target = wrapper.findAll('button').find((element) => element.text() === text);
	if (!target) throw new Error(`Button missing: ${text}`);
	return target;
}

afterEach(() => {
	wrappers.splice(0).forEach((wrapper) => wrapper.unmount());
	vi.clearAllMocks();
	mocks.revision.mockReturnValue(0);
});

describe('frontend update dialog', () => {
	it('offers an update without downloading and lets the user reopen it after postponing', async () => {
		const { wrapper, handlers } = component();
		handlers.available('new-version');
		await nextTick();
		expect(wrapper.find('[role="dialog"]').exists()).toBe(true);
		expect(mocks.install).not.toHaveBeenCalled();
		await button(wrapper, 'Позже').trigger('click');
		await button(wrapper, 'Обновить интерфейс').trigger('click');
		await button(wrapper, 'Скачать и установить').trigger('click');
		expect(mocks.install).toHaveBeenCalledOnce();
	});

	it('keeps dirty forms protected if the user postpones installation', async () => {
		const { wrapper, handlers } = component(true);
		handlers.status('preparing');
		const ready = handlers.prepare();
		await nextTick();
		await button(wrapper, 'Отложить').trigger('click');
		expect(await ready).toBe(false);
		expect(await handlers.commit()).toBe(false);
		expect(mocks.allow).not.toHaveBeenCalledWith(true);
	});

	it('rejects edits made after approval and restores the guard on abort', async () => {
		const { wrapper, handlers } = component(true);
		const ready = handlers.prepare();
		await nextTick();
		await button(wrapper, 'Установить').trigger('click');
		expect(await ready).toBe(true);
		mocks.revision.mockReturnValue(1);
		expect(await handlers.commit()).toBe(false);
		handlers.abort('Другое окно не ответило');
		await nextTick();
		expect(wrapper.get('[role="alert"]').text()).toBe('Другое окно не ответило');
		expect(mocks.allow).toHaveBeenLastCalledWith(false);
	});

	it('temporarily bypasses beforeunload only after approval and releases resources', async () => {
		const { wrapper, handlers } = component();
		expect(await handlers.prepare()).toBe(true);
		expect(await handlers.commit()).toBe(true);
		expect(mocks.allow).toHaveBeenLastCalledWith(true);
		wrapper.unmount();
		expect(mocks.stop).toHaveBeenCalledOnce();
		expect(mocks.allow).toHaveBeenLastCalledWith(false);
	});
});
