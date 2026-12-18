// --- External ---
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';

// --- Common ---
import { http } from '@/api';
import { confirmation } from '@/confirmation';

// --- Components ---
import Projects from '@/views/Projects.vue';

vi.mock('element-plus/es/components/base/style/css', () => ({}));
vi.mock('element-plus/es/components/button/style/css', () => ({}));
vi.mock('element-plus/es/components/tag/style/css', () => ({}));
vi.mock('element-plus/es/components/alert/style/css', () => ({}));
vi.mock('element-plus/es/components/table/style/css', () => ({}));
vi.mock('element-plus/es/components/table-column/style/css', () => ({}));
vi.mock('element-plus/es/components/radio-group/style/css', () => ({}));
vi.mock('element-plus/es/components/radio-button/style/css', () => ({}));
vi.mock('@/api', () => ({ http: { get: vi.fn<typeof http.get>(), delete: vi.fn<typeof http.delete>() }, errorText: (error: Error) => error.message }));
vi.mock('@/confirmation', () => ({ confirmation: { confirm: vi.fn<typeof confirmation.confirm>() } }));
const auth = vi.hoisted(() => ({ user: { id: 3 }, canCreateProjects: true, canManage: vi.fn<() => boolean>(() => true) }));
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }));
const push = vi.fn<(path: string) => void>();
let wrapper: ReturnType<typeof mount>;

async function open() {
	wrapper = mount(Projects, { global: { mocks: { $router: { push } }, stubs: { AppIcon: true } } });
	await flushPromises();
}

async function mode(value: 'cards' | 'list') {
	await wrapper.get(`input[value="${value}"]`).setValue();
	await flushPromises();
}

describe('project views', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		localStorage.clear();
		auth.user.id = 3;
		auth.canCreateProjects = true;
		auth.canManage.mockReturnValue(true);
		vi.mocked(http.get).mockImplementation(async (url) => ({
			data: {
				items:
					url === '/projects'
						? [
								{ id: 7, name: 'Shared project', repo_url: 'https://example.org/shared.git', target_branch: 'main', owner_id: null, deploy_server_id: 2 },
								{ id: 8, name: 'My project', repo_url: 'https://example.org/mine.git', target_branch: 'release', owner_id: 3 },
							]
						: [{ id: 2, name: 'Deploy server' }],
			},
		}));
	});
	afterEach(() => {
		wrapper?.unmount();
		vi.restoreAllMocks();
	});

	it('switches both ways without reloading data and restores the saved choice', async () => {
		await open();
		expect(wrapper.findAll('.project-card')).toHaveLength(2);
		expect(http.get).toHaveBeenCalledTimes(2);
		await mode('list');
		expect(wrapper.find('.project-card').exists()).toBe(false);
		expect(wrapper.get('[aria-label="Список проектов"]').text()).toContain('Shared project');
		expect(localStorage.getItem('builder_projects_view_3')).toBe('list');
		await mode('cards');
		expect(wrapper.findAll('.project-card')).toHaveLength(2);
		expect(http.get).toHaveBeenCalledTimes(2);
		await mode('list');
		wrapper.unmount();
		await open();
		expect(wrapper.find('[aria-label="Список проектов"]').exists()).toBe(true);
	});

	it('isolates user preferences and falls back to cards for unknown values', async () => {
		localStorage.setItem('builder_projects_view_3', 'list');
		auth.user.id = 4;
		await open();
		expect(wrapper.find('.project-card').exists()).toBe(true);
		await mode('list');
		expect(localStorage.getItem('builder_projects_view_4')).toBe('list');
		expect(localStorage.getItem('builder_projects_view_3')).toBe('list');
		wrapper.unmount();
		localStorage.setItem('builder_projects_view_4', 'invalid');
		await open();
		expect(wrapper.find('.project-card').exists()).toBe(true);
	});

	it('switches views when storage is unavailable', async () => {
		vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
			throw new Error('Unavailable');
		});
		vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
			throw new Error('Unavailable');
		});
		await open();
		await mode('list');
		expect(wrapper.find('[aria-label="Список проектов"]').exists()).toBe(true);
		await mode('cards');
		expect(wrapper.findAll('.project-card')).toHaveLength(2);
	});

	it('shows table fields and expands webhook instructions', async () => {
		await open();
		await mode('list');
		const table = wrapper.get('[aria-label="Список проектов"]');
		for (const text of [
			'Проект',
			'Доступ',
			'Ветка',
			'Деплой',
			'Действия',
			'Shared project',
			'https://example.org/shared.git',
			'Общий',
			'Мой проект',
			'main',
			'release',
			'Deploy server',
			'Только сборка',
		]) {
			expect(table.text()).toContain(text);
		}
		expect(table.text()).not.toContain('WEBHOOK URL');
		await table.find('.el-table__expand-icon').trigger('click');
		await flushPromises();
		expect(table.text()).toContain('/api/webhook/7');
		expect(table.text()).toContain('Gitea → Settings → Webhooks → Gitea');
	});

	it('keeps the switch and notifications visible without management rights', async () => {
		auth.canCreateProjects = false;
		auth.canManage.mockReturnValue(false);
		await open();
		await mode('list');
		expect(wrapper.find('[aria-label="Режим просмотра проектов"]').exists()).toBe(true);
		expect(wrapper.findAll('button[aria-label="Уведомления"]')).toHaveLength(2);
		expect(wrapper.find('button[aria-label="Настроить"]').exists()).toBe(false);
		expect(wrapper.find('button[aria-label="Удалить"]').exists()).toBe(false);
		expect(wrapper.text()).not.toContain('Добавить проект');
		await wrapper.get('button[aria-label="Уведомления"]').trigger('click');
		expect(push).toHaveBeenCalledWith('/projects/7/notifications');
	});

	it('keeps the empty state and request errors in either mode', async () => {
		vi.mocked(http.get).mockResolvedValue({ data: { items: [] } });
		await open();
		await mode('list');
		expect(wrapper.text()).toContain('Подключите первый репозиторий');
		expect(wrapper.find('[aria-label="Список проектов"]').exists()).toBe(false);
		wrapper.unmount();
		vi.mocked(http.get).mockRejectedValue(new Error('Ошибка загрузки проектов'));
		await open();
		expect(wrapper.text()).toContain('Ошибка загрузки проектов');
		await mode('cards');
		expect(wrapper.text()).toContain('Ошибка загрузки проектов');
	});

	it('uses existing settings navigation and requires confirmation before deleting', async () => {
		await open();
		await mode('list');
		await wrapper.get('button[aria-label="Настроить"]').trigger('click');
		expect(push).toHaveBeenCalledWith('/projects/7/edit');
		vi.mocked(confirmation.confirm).mockRejectedValueOnce('cancel');
		await wrapper.get('button[aria-label="Удалить"]').trigger('click');
		await flushPromises();
		expect(http.delete).not.toHaveBeenCalled();
		vi.mocked(confirmation.confirm).mockResolvedValueOnce('confirm');
		await wrapper.get('button[aria-label="Удалить"]').trigger('click');
		await flushPromises();
		expect(confirmation.confirm).toHaveBeenCalledWith('Удалить проект «Shared project»?', 'Удаление', { type: 'warning' });
		expect(http.delete).toHaveBeenCalledWith('/projects/7');
		expect(http.get).toHaveBeenCalledTimes(4);
	});
});
