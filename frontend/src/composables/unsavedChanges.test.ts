import { afterEach, describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { defineComponent, ref } from 'vue';
import { confirmDiscard, discardChanges, hasUnsavedChanges, useUnsavedChanges } from '@/composables/unsavedChanges';

afterEach(() => {
	discardChanges();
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
