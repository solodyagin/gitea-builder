import { afterEach, describe, expect, it, vi } from 'vitest';
import { canonicalPath, handleWorkspaceRequests, initializeWorkspaceBridge, isWorkspaceRequest } from '@/workspace/bridge';

let stop: (() => void) | undefined;
let stopHost: (() => void) | undefined;
afterEach(() => {
	stop?.();
	stopHost?.();
	vi.restoreAllMocks();
});

describe('workspace protocol', () => {
	it('rejects malformed operations and preserves canonical query/hash', () => {
		expect(isWorkspaceRequest({ type: 'navigate', path: 1 })).toBe(false);
		expect(isWorkspaceRequest({ type: 'dirty', dirty: 'true' })).toBe(false);
		expect(isWorkspaceRequest({ type: 'update-ready', token: 123 })).toBe(false);
		expect(isWorkspaceRequest({ type: 'update-ready', token: 'a'.repeat(101) })).toBe(false);
		expect(isWorkspaceRequest({ type: 'update-ready', token: 'current-attempt' })).toBe(true);
		expect(isWorkspaceRequest({ type: 'run', method: 'logout' })).toBe(false);
		expect(isWorkspaceRequest({ type: 'navigate', path: '/projects' })).toBe(true);
		expect(canonicalPath('/x/projects?owner=1#top')).toBe('/projects?owner=1#top');
	});

	it('ignores foreign origins and commands from unknown windows', async () => {
		const commands = vi.fn<() => void>();
		const requests = vi.fn<() => Promise<undefined>>(async () => undefined);
		stop = initializeWorkspaceBridge(commands);
		stopHost = handleWorkspaceRequests(requests);
		window.dispatchEvent(
			new MessageEvent('message', { origin: 'https://evil.test', source: window, data: { channel: 'builder-workspace', id: 'a', request: { type: 'refresh' } } })
		);
		window.dispatchEvent(new MessageEvent('message', { origin: location.origin, source: window, data: { channel: 'builder-workspace', command: { type: 'logout' } } }));
		await Promise.resolve();
		expect(commands).not.toHaveBeenCalled();
		expect(requests).not.toHaveBeenCalled();
	});
});

describe('build status validation', () => {
	it.each([
		{ type: 'build-status', buildId: -1, status: 'success' },
		{ type: 'build-status', buildId: '7', status: 'success' },
		{ type: 'build-status', buildId: 7, status: 'unknown' },
	])('rejects invalid status metadata: %j', (request) => expect(isWorkspaceRequest(request)).toBe(false));
	it('accepts a known state and positive build id', () => expect(isWorkspaceRequest({ type: 'build-status', buildId: 7, status: 'running' })).toBe(true));
});

describe('project title validation', () => {
	it.each([
		{ type: 'project-title', path: '/projects/1/edit', projectId: -1, name: 'myapp' },
		{ type: 'project-title', path: '/projects/1/edit', projectId: 1, name: '' },
		{ type: 'project-title', projectId: 1, name: 'myapp' },
	])('rejects invalid project metadata: %j', (request) => expect(isWorkspaceRequest(request)).toBe(false));
	it('accepts project metadata', () => expect(isWorkspaceRequest({ type: 'project-title', path: '/projects/1/edit', projectId: 1, name: 'myapp' })).toBe(true));
});
