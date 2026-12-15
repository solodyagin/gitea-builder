import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { nextTick } from 'vue';
import PageLayout from '@/components/PageLayout.vue';

let view: VueWrapper | undefined;
let headerHeight = 100;
let asideHeight = 200;
let resized: () => void;
const disconnect = vi.fn<() => void>();
const observe = vi.fn<(element: Element) => void>();

beforeEach(() => {
	headerHeight = 100;
	asideHeight = 200;
	vi.stubGlobal('innerHeight', 800);
	vi.stubGlobal('innerWidth', 1440);
	vi.stubGlobal(
		'ResizeObserver',
		class {
			constructor(callback: () => void) {
				resized = callback;
			}
			observe = observe;
			disconnect = disconnect;
		}
	);
	vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
		return { height: this.classList.contains('page-header') ? headerHeight : asideHeight } as DOMRect;
	});
});
afterEach(() => {
	view?.unmount();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
	vi.clearAllMocks();
});

/** Монтирует layout с настоящими слотами без сетевых запросов. */
async function render(withAside = true) {
	view = mount(PageLayout, {
		global: { stubs: { ElScrollbar: { template: '<div><slot /></div>' } } },
		slots: { header: '<h1>Страница</h1>', default: '<article id="target">Содержимое</article>', ...(withAside ? { aside: '<nav>Поиск и статьи</nav>' } : {}) },
	});
	await flushPromises();
	return view;
}

describe('page layout', () => {
	it('keeps the header independent from an optional sidebar and observes both panels', async () => {
		const wrapper = await render();
		expect(wrapper.get('.page-header').classes()).toContain('sticky');
		expect(wrapper.get('.page-layout-aside').classes()).toContain('sticky');
		expect(wrapper.element.style.getPropertyValue('--page-header-height')).toBe('100px');
		expect(wrapper.element.style.getPropertyValue('--page-scroll-offset')).toBe('100px');
		expect(observe).toHaveBeenCalledWith(wrapper.get('.page-header').element);
		expect(observe).toHaveBeenCalledWith(wrapper.get('.page-layout-aside').element);
	});

	it('keeps a tall desktop sidebar pinned beside the content', async () => {
		const wrapper = await render();
		asideHeight = 1200;
		resized();
		await nextTick();
		expect(wrapper.get('.page-layout-aside').classes()).toContain('sticky');
		expect(wrapper.element.style.getPropertyValue('--page-scroll-offset')).toBe('100px');
	});

	it('releases a tall stacked sidebar after expansion while keeping its header pinned', async () => {
		vi.stubGlobal('innerWidth', 390);
		const wrapper = await render();
		asideHeight = 600;
		resized();
		await nextTick();
		expect(wrapper.get('.page-layout-aside').classes()).not.toContain('sticky');
		expect(wrapper.get('.page-header').classes()).toContain('sticky');
		asideHeight = 200;
		resized();
		await nextTick();
		expect(wrapper.get('.page-layout-aside').classes()).toContain('sticky');
	});

	it('includes the stacked sidebar in anchor offsets and updates them on viewport changes', async () => {
		const wrapper = await render();
		vi.stubGlobal('innerWidth', 390);
		window.dispatchEvent(new Event('resize'));
		await nextTick();
		expect(wrapper.element.style.getPropertyValue('--page-scroll-offset')).toBe('300px');
		vi.stubGlobal('innerHeight', 400);
		window.dispatchEvent(new Event('resize'));
		await nextTick();
		expect(wrapper.get('.page-layout-aside').classes()).not.toContain('sticky');
		expect(wrapper.element.style.getPropertyValue('--page-scroll-offset')).toBe('100px');
	});

	it('requires at least 160 pixels below the header and clears its offset when released', async () => {
		const wrapper = await render(false);
		headerHeight = 640;
		resized();
		await nextTick();
		expect(wrapper.get('.page-header').classes()).toContain('sticky');
		headerHeight = 641;
		resized();
		await nextTick();
		expect(wrapper.get('.page-header').classes()).not.toContain('sticky');
		expect(wrapper.element.style.getPropertyValue('--page-scroll-offset')).toBe('0px');
		expect(wrapper.find('.page-layout-aside').exists()).toBe(false);
	});

	it('measures changed slot dimensions before scrolling to a target', async () => {
		const wrapper = await render();
		vi.stubGlobal('innerWidth', 390);
		asideHeight = 250;
		const target = wrapper.get<HTMLElement>('#target').element;
		const scroll = vi.fn<() => void>(() => {
			expect(wrapper.element.style.getPropertyValue('--page-scroll-offset')).toBe('350px');
		});
		target.scrollIntoView = scroll;
		await (wrapper.vm as InstanceType<typeof PageLayout>).scrollTo(target);
		expect(scroll).toHaveBeenCalledOnce();
	});

	it('disconnects observers and removes its resize listener on unmount', async () => {
		await render();
		const remove = vi.spyOn(window, 'removeEventListener');
		disconnect.mockClear();
		view!.unmount();
		view = undefined;
		expect(disconnect).toHaveBeenCalledOnce();
		expect(remove).toHaveBeenCalledWith('resize', expect.any(Function));
	});
});
