import { beforeEach, describe, expect, it, vi } from 'vitest';
import { endSession, refreshToken } from '@/api';
import { WorkspaceRequestError } from '@/workspace/bridge';

const state = vi.hoisted(() => ({
	host: false,
	post: vi.fn<(...args: unknown[]) => Promise<{ data: { access_token: string } }>>(),
	requestHost: vi.fn<(...args: unknown[]) => Promise<unknown>>(),
}));
vi.mock('@/workspace/bridge', async (importOriginal) => ({
	...(await importOriginal<typeof import('@/workspace/bridge')>()),
	releaseHost: () => {
		state.host = false;
	},
	workspaceHost: () => (state.host ? window : null),
	requestHost: state.requestHost,
}));
vi.mock('axios', () => ({
	default: {
		post: state.post,
		isAxiosError: (error: unknown) => !!error && typeof error === 'object' && 'isAxiosError' in error,
		create: () => ({ interceptors: { request: { use: vi.fn<() => void>() }, response: { use: vi.fn<() => void>() } } }),
	},
}));

beforeEach(() => {
	vi.clearAllMocks();
	state.host = false;
	localStorage.clear();
});

describe('workspace authentication', () => {
	it('merges concurrent refresh requests in the parent', async () => {
		let complete!: (value: { data: { access_token: string } }) => void;
		state.post.mockImplementation(
			() =>
				new Promise((resolve) => {
					complete = resolve;
				})
		);
		const requests = [refreshToken(), refreshToken(), refreshToken()];
		expect(state.post).toHaveBeenCalledOnce();
		complete({ data: { access_token: 'new-token' } });
		expect(await Promise.all(requests)).toEqual(['new-token', 'new-token', 'new-token']);
		expect(localStorage.getItem('gb_access')).toBe('new-token');
	});

	it('delegates child refresh to its parent and merges concurrent requests', async () => {
		state.host = true;
		state.requestHost.mockResolvedValue('parent-token');
		expect(await Promise.all([refreshToken(), refreshToken()])).toEqual(['parent-token', 'parent-token']);
		expect(state.requestHost).toHaveBeenCalledExactlyOnceWith({ type: 'refresh' });
		expect(state.post).not.toHaveBeenCalled();
	});

	it('continues independently when its parent releases an in-flight refresh', async () => {
		state.host = true;
		state.requestHost.mockImplementation(async () => {
			state.host = false;
			throw new Error('released');
		});
		state.post.mockResolvedValue({ data: { access_token: 'independent-token' } });
		expect(await refreshToken()).toBe('independent-token');
		expect(state.post).toHaveBeenCalledOnce();
	});

	it('preserves the session and form context during a network failure in either window', async () => {
		localStorage.setItem('gb_access', 'existing-token');
		state.post.mockRejectedValue(new Error('network'));
		await expect(refreshToken()).rejects.toThrow('network');
		expect(localStorage.getItem('gb_access')).toBe('existing-token');
		state.host = true;
		state.requestHost.mockRejectedValue(new WorkspaceRequestError('unavailable'));
		await expect(refreshToken()).rejects.toThrow('Родительское окно недоступно');
		expect(localStorage.getItem('gb_access')).toBe('existing-token');
	});

	it('clears authentication and signals all consumers when refresh fails', async () => {
		localStorage.setItem('gb_access', 'expired');
		state.post.mockRejectedValue(Object.assign(new Error('rejected'), { isAxiosError: true, response: { status: 401 } }));
		const listener = vi.fn<() => void>();
		window.addEventListener('builder:logout', listener);
		await expect(refreshToken()).rejects.toThrow('rejected');
		expect(localStorage.getItem('gb_access')).toBeNull();
		expect(listener).toHaveBeenCalledOnce();
		window.removeEventListener('builder:logout', listener);
	});

	it('does not restore a token when logout overtakes an in-flight refresh', async () => {
		let complete!: (value: { data: { access_token: string } }) => void;
		state.post.mockImplementation(
			() =>
				new Promise((resolve) => {
					complete = resolve;
				})
		);
		const request = refreshToken();
		endSession();
		complete({ data: { access_token: 'old-session' } });
		await expect(request).rejects.toThrow('Сессия завершена');
		expect(localStorage.getItem('gb_access')).toBeNull();
	});
});
