import { mount, flushPromises } from '@vue/test-utils';
import { defineComponent } from 'vue';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { http } from '@/api';
import { useDeviceLogin } from '@/composables/device';

vi.mock('@/api', () => ({ http: { get: vi.fn<typeof http.get>(), post: vi.fn<typeof http.post>() }, errorText: (error: unknown) => String(error) }));

const authorization = {
	flow_id: 'opaque-flow',
	user_code: 'TEST-CODE',
	verification_uri: 'https://identity.example/device',
	expires_in: 30,
	interval: 5,
};

beforeEach(() => {
	vi.useFakeTimers();
	vi.clearAllMocks();
	vi.mocked(http.get).mockResolvedValue({ data: { zitadel: true } });
});
afterEach(() => vi.useRealTimers());

/** Монтирует composable с настоящим жизненным циклом Vue. */
function setup() {
	const complete = vi.fn<(token: string) => Promise<void>>().mockResolvedValue(undefined);
	let device!: ReturnType<typeof useDeviceLogin>;
	const wrapper = mount(
		defineComponent({
			setup() {
				device = useDeviceLogin(complete);
				return () => null;
			},
		})
	);
	return { device, complete, wrapper };
}

describe('Zitadel Device Flow', () => {
	it('waits for the interval, respects slow_down and completes once', async () => {
		vi.mocked(http.post)
			.mockResolvedValueOnce({ data: authorization })
			.mockResolvedValueOnce({ data: { status: 'slow_down', interval: 10 } })
			.mockResolvedValueOnce({ data: { access_token: 'local-token' } });
		const { device, complete, wrapper } = setup();
		await flushPromises();
		expect(device.enabled.value).toBe(true);
		const running = device.start();
		await flushPromises();
		expect(device.authorization.value?.user_code).toBe('TEST-CODE');
		await vi.advanceTimersByTimeAsync(4999);
		expect(http.post).toHaveBeenCalledTimes(1);
		await vi.advanceTimersByTimeAsync(1);
		expect(http.post).toHaveBeenCalledTimes(2);
		await vi.advanceTimersByTimeAsync(9999);
		expect(complete).not.toHaveBeenCalled();
		await vi.advanceTimersByTimeAsync(1);
		await running;
		expect(complete).toHaveBeenCalledExactlyOnceWith('local-token');
		expect(device.busy.value).toBe(false);
		wrapper.unmount();
	});

	it('cancels polling when unmounted', async () => {
		vi.mocked(http.post).mockResolvedValueOnce({ data: authorization });
		const { device, complete, wrapper } = setup();
		const running = device.start();
		await flushPromises();
		wrapper.unmount();
		await vi.advanceTimersByTimeAsync(60000);
		await running;
		expect(http.post).toHaveBeenCalledTimes(1);
		expect(complete).not.toHaveBeenCalled();
	});

	it('expires locally without polling after the code deadline', async () => {
		vi.mocked(http.post).mockResolvedValueOnce({ data: { ...authorization, expires_in: 2 } });
		const { device, complete, wrapper } = setup();
		const running = device.start();
		await flushPromises();
		await vi.advanceTimersByTimeAsync(2000);
		await running;
		expect(http.post).toHaveBeenCalledTimes(1);
		expect(device.error.value).toContain('истекло');
		expect(complete).not.toHaveBeenCalled();
		wrapper.unmount();
	});

	it('shows a rejected account and stops polling', async () => {
		vi.mocked(http.post).mockResolvedValueOnce({ data: authorization }).mockRejectedValueOnce(new Error('account is not linked'));
		const { device, complete, wrapper } = setup();
		const running = device.start();
		await flushPromises();
		await vi.advanceTimersByTimeAsync(5000);
		await running;
		expect(device.error.value).toContain('not linked');
		expect(device.busy.value).toBe(false);
		expect(complete).not.toHaveBeenCalled();
		wrapper.unmount();
	});
});
