// --- External ---
import { afterEach, describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { defineComponent, ref } from 'vue';

// --- Stores and composables ---
import { allowUpdateReload, initializeUnsavedGuard, confirmDiscard, discardChanges, hasUnsavedChanges, useUnsavedChanges } from '@/composables/unsavedChanges';

afterEach(() => {
	discardChanges();
	allowUpdateReload(false);
	vi.restoreAllMocks();
});

describe('unsaved forms', () => {
	it('tracks loading, editing, saving, closing and cleanup without persisting values', () => {
		const form = ref({ password: '' });
		const enabled = ref(false);
		let markSaved = () => {};
		let close = (_done: () => void) => {};
		const wrapper = mount(
			defineComponent({
				setup() {
					const guard = useUnsavedChanges(
						() => form.value,
						() => enabled.value
					);
					markSaved = guard.markSaved;
					close = guard.beforeClose;
					return () => null;
				},
			})
		);
		form.value.password = 'loaded';
		expect(hasUnsavedChanges()).toBe(false);
		enabled.value = true;
		expect(hasUnsavedChanges()).toBe(false);
		form.value.password = 'edited';
		expect(hasUnsavedChanges()).toBe(true);
		vi.spyOn(window, 'confirm').mockReturnValue(false);
		expect(confirmDiscard()).toBe(false);
		const done = vi.fn<() => void>();
		close(done);
		expect(done).not.toHaveBeenCalled();
		markSaved();
		expect(hasUnsavedChanges()).toBe(false);
		close(done);
		expect(done).toHaveBeenCalledOnce();
		form.value.password = 'changed again';
		wrapper.unmount();
		expect(hasUnsavedChanges()).toBe(false);
	});
});

it('restores beforeunload protection when a coordinated update is cancelled', () => {
	const form = ref('initial');
	const wrapper = mount(
		defineComponent({
			setup() {
				useUnsavedChanges(() => form.value);
				return () => null;
			},
		})
	);
	const stop = initializeUnsavedGuard();
	form.value = 'edited';
	const unload = () => {
		const event = new Event('beforeunload', { cancelable: true });
		window.dispatchEvent(event);
		return event.defaultPrevented;
	};
	expect(unload()).toBe(true);
	allowUpdateReload(true);
	expect(unload()).toBe(false);
	expect(hasUnsavedChanges()).toBe(true);
	allowUpdateReload(false);
	expect(unload()).toBe(true);
	expect(form.value).toBe('edited');
	stop();
	wrapper.unmount();
});
