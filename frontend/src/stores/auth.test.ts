import { beforeEach, describe, expect, it } from 'vitest';
import { createPinia, setActivePinia } from 'pinia';
import { useAuthStore } from '@/stores/auth';
import type { Build, Project, User } from '@/types';

beforeEach(() => setActivePinia(createPinia()));

describe('встроенные роли и владение проектами', () => {
	it.each<User['role']>(['viewer', 'developer', 'admin'])('проверяет права роли %s', (role) => {
		const auth = useAuthStore();
		auth.user = { id: 7, username: 'user', role };
		const shared = { owner_id: null } as Project;
		const own = { owner_id: 7 } as Project;
		const other = { owner_id: 8 } as Project;
		expect(auth.canCreateProjects).toBe(role !== 'viewer');
		expect(auth.canManage(shared)).toBe(role === 'admin');
		expect(auth.canRun(shared)).toBe(role !== 'viewer');
		expect(auth.canManage(own)).toBe(true);
		expect(auth.canRun(own)).toBe(true);
		expect(auth.canManage(other)).toBe(role === 'admin');
		expect(auth.canRun(other)).toBe(role === 'admin');
		for (const status of ['pending', 'running']) {
			for (const environment of ['staging', 'production']) {
				const build = { status, environment, project: shared } as Build;
				expect(auth.canCancel(build)).toBe(role === 'admin' || (role === 'developer' && environment !== 'production'));
				expect(auth.canCancel({ ...build, project: own })).toBe(true);
				expect(auth.canCancel({ ...build, project: other })).toBe(role === 'admin');
			}
		}
		expect(auth.canCancel({ status: 'success', project: own } as Build)).toBe(false);
	});
});
