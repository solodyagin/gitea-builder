import { mount, flushPromises } from '@vue/test-utils';
import { beforeEach, expect, it, vi } from 'vitest';
import ElementPlus from 'element-plus';
import EmailAction from '@/views/EmailAction.vue';
const mock = vi.hoisted(() => ({ post: vi.fn<(...args: unknown[]) => Promise<unknown>>(), path: '/email/unsubscribe' }));
vi.mock('@/api', () => ({ http: { post: mock.post }, errorText: () => 'Недействительная ссылка' }));
vi.mock('vue-router', () => ({ useRoute: () => ({ path: mock.path }) }));
beforeEach(() => {
	mock.post.mockReset().mockResolvedValue({});
	mock.path = '/email/unsubscribe';
	window.history.replaceState({}, '', '/email/unsubscribe#token=fixture-token');
});
it('opening an unsubscribe link removes the token from the address bar without changing settings', async () => {
	const wrapper = mount(EmailAction, { global: { plugins: [ElementPlus], stubs: { AppIcon: true, RouterLink: true } } });
	await flushPromises();
	expect(mock.post).not.toHaveBeenCalled();
	expect(location.hash).toBe('');
	const buttons = wrapper.findAll('button');
	await buttons.find((button) => button.text() === 'Только этот проект')!.trigger('click');
	await flushPromises();
	expect(mock.post).toHaveBeenCalledWith('/email/unsubscribe', { token: 'fixture-token', scope: 'project' }, expect.anything());
	expect(wrapper.text()).toContain('Почтовые уведомления отключены');
	wrapper.unmount();
});
it('requires an explicit action to confirm email and shows expired-token errors', async () => {
	mock.path = '/email/confirm';
	mock.post.mockRejectedValue(new Error('expired'));
	const wrapper = mount(EmailAction, { global: { plugins: [ElementPlus], stubs: { AppIcon: true, RouterLink: true } } });
	await flushPromises();
	expect(mock.post).not.toHaveBeenCalled();
	await wrapper.find('button').trigger('click');
	await flushPromises();
	expect(mock.post).toHaveBeenCalledWith('/email/confirm', { token: 'fixture-token', scope: undefined }, expect.anything());
	expect(wrapper.text()).toContain('Недействительная ссылка');
	wrapper.unmount();
});

it('reopens the action choice when the same link is opened again in the same document', async () => {
	const wrapper = mount(EmailAction, { global: { plugins: [ElementPlus], stubs: { AppIcon: true, RouterLink: true } } });
	await wrapper
		.findAll('button')
		.find((button) => button.text() === 'Только этот проект')!
		.trigger('click');
	await flushPromises();
	expect(wrapper.text()).toContain('Почтовые уведомления отключены');
	window.history.replaceState({}, '', '/email/unsubscribe#token=fixture-token');
	window.dispatchEvent(new HashChangeEvent('hashchange'));
	await flushPromises();
	expect(wrapper.findAll('button').some((button) => button.text() === 'Все уведомления')).toBe(true);
	expect(mock.post).toHaveBeenCalledTimes(1);
	expect(location.hash).toBe('');
	wrapper.unmount();
});
