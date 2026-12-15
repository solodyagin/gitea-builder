// --- External ---
import { afterEach, describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';

// --- Components ---
import InfiniteScroll from '@/components/InfiniteScroll.vue';

afterEach(() => {
	vi.unstubAllGlobals();
	document.body.innerHTML = '';
});

describe('infinite scroll', () => {
	it('loads near the end of its scroll container and releases the observer', () => {
		const root = document.createElement('div');
		root.className = 'el-scrollbar__wrap';
		document.body.append(root);
		const disconnect = vi.fn<() => void>();
		const observe = vi.fn<(target: Element) => void>();
		let callback: IntersectionObserverCallback | undefined;
		let options: IntersectionObserverInit | undefined;
		vi.stubGlobal(
			'IntersectionObserver',
			class {
				constructor(handler: IntersectionObserverCallback, config: IntersectionObserverInit) {
					callback = handler;
					options = config;
				}
				observe = observe;
				disconnect = disconnect;
			}
		);
		const view = mount(InfiniteScroll, { attachTo: root });
		expect(options).toEqual({ root, rootMargin: '200px' });
		expect(observe).toHaveBeenCalledWith(view.element);
		callback?.([{ isIntersecting: false }] as IntersectionObserverEntry[], {} as IntersectionObserver);
		expect(view.emitted('load')).toBeUndefined();
		callback?.([{ isIntersecting: true }] as IntersectionObserverEntry[], {} as IntersectionObserver);
		expect(view.emitted('load')).toHaveLength(1);
		view.unmount();
		expect(disconnect).toHaveBeenCalledOnce();
	});
});
