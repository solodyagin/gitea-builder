import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { ElOption, ElSelect } from 'element-plus';
import Projects from './Projects.vue';
import { http } from '../api';

vi.mock('element-plus/es/components/base/style/css', () => ({}));
vi.mock('element-plus/es/components/message/style/css', () => ({}));
vi.mock('element-plus/es/components/message-box/style/css', () => ({}));
vi.mock('element-plus/es/components/alert/style/css', () => ({}));
vi.mock('element-plus/es/components/button/style/css', () => ({}));
vi.mock('element-plus/es/components/checkbox/style/css', () => ({}));
vi.mock('element-plus/es/components/dialog/style/css', () => ({}));
vi.mock('element-plus/es/components/input/style/css', () => ({}));
vi.mock('element-plus/es/components/input-number/style/css', () => ({}));
vi.mock('element-plus/es/components/option/style/css', () => ({}));
vi.mock('element-plus/es/components/select/style/css', () => ({}));
vi.mock('element-plus/es/components/tag/style/css', () => ({}));
vi.mock('../components/HealthCheckEditor.vue', () => ({ default: { template: '<div />' } }));
vi.mock('../components/DeployTargetsEditor.vue', () => ({ default: { template: '<div />' } }));
vi.mock('../components/EnvironmentsEditor.vue', () => ({ default: { template: '<div />' } }));

vi.mock('../api', () => ({ http: { get: vi.fn(), patch: vi.fn() }, errorText: String }));
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ isAdmin: true, canCreateProjects: true, canManage: () => true }) }));

let wrapper: ReturnType<typeof mount>;
let project: Record<string, unknown>;
const servers = [
	{ id: 1, name: 'SSH server', kind: 'ssh', host: 'example.org', user: 'deploy', port: 22 },
	{ id: 2, name: 'S3 server', kind: 's3', s3_bucket: 'artifacts' },
];

async function openProject() {
	await wrapper
		.findAll('button')
		.find((button) => button.text() === 'Настроить')!
		.trigger('click');
	await flushPromises();
}

async function chooseServer(serverID: number | null) {
	const select = wrapper.findComponent(ElSelect);
	const option = select.findAllComponents(ElOption).find((item) => item.props('value') === (serverID ?? ''))!;
	await option.trigger('click');
	await flushPromises();
}

describe('project deployment server selection', () => {
	beforeEach(async () => {
		vi.resetAllMocks();
		project = { id: 7, name: 'Project', repo_url: 'https://example.org/repo.git', deploy_server_id: 1, deploy_host: '', deploy_path: '/opt/app', service_name: 'app.service' };
		vi.mocked(http.get).mockImplementation(async (url) => ({ data: { items: url === '/projects' ? [project] : servers } }));
		vi.mocked(http.patch).mockImplementation(async (_url, data) => {
			project = { ...project, ...(data as Record<string, unknown>) };
			return { data: project };
		});
		wrapper = mount(Projects, {
			global: {
				stubs: {
					AppIcon: true,
					RouterLink: { template: '<a><slot /></a>' },
					HealthCheckEditor: true,
					DeployTargetsEditor: true,
					EnvironmentsEditor: true,
					ElDialog: {
						props: ['modelValue'],
						template: `<div v-if="modelValue"><button type="button" class="close-dialog" @click="$emit('update:modelValue', false)">Закрыть</button><slot /></div>`,
					},
				},
			},
		});
		await flushPromises();
	});

	afterEach(() => wrapper.unmount());

	it.each([1, 2])('detaches server %s and preserves project settings after saving and reopening', async (serverID) => {
		project.deploy_server_id = serverID;
		await openProject();
		expect(wrapper.findComponent(ElSelect).findAllComponents(ElOption)[0].props('label')).toBe('Без сервера');
		await chooseServer(null);
		expect(http.patch).not.toHaveBeenCalled();
		expect(wrapper.text()).toContain('Пустой хост отключает деплой');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith(
			'/projects/7',
			expect.objectContaining({ deploy_server_id: null, deploy_host: '', deploy_path: '/opt/app', service_name: 'app.service' })
		);
		await openProject();
		expect(wrapper.findComponent(ElSelect).props('modelValue')).toBe('');
	});

	it('edits Go module settings and restores server inheritance with empty fields', async () => {
		project.go_proxy = 'https://proxy.example.org,direct';
		project.go_no_proxy = 'none';
		project.go_no_sum_db = 'private.example.org/*';
		await openProject();
		expect((wrapper.get('input[name="go_proxy"]').element as HTMLInputElement).value).toBe(project.go_proxy);
		expect((wrapper.get('input[name="go_no_proxy"]').element as HTMLInputElement).value).toBe('none');
		expect((wrapper.get('input[name="go_no_sum_db"]').element as HTMLInputElement).value).toBe(project.go_no_sum_db);
		await wrapper.get('input[name="go_proxy"]').setValue('direct');
		await wrapper.get('input[name="go_no_proxy"]').setValue('git.example.org/*');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith(
			'/projects/7',
			expect.objectContaining({ go_proxy: 'direct', go_no_proxy: 'git.example.org/*', go_no_sum_db: 'private.example.org/*' })
		);
		await openProject();
		for (const name of ['go_proxy', 'go_no_proxy', 'go_no_sum_db']) await wrapper.get(`input[name="${name}"]`).setValue('');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenLastCalledWith('/projects/7', expect.objectContaining({ go_proxy: '', go_no_proxy: '', go_no_sum_db: '' }));
		await openProject();
		expect((wrapper.get('input[name="go_proxy"]').element as HTMLInputElement).value).toBe('');
	});

	it('saves another server selected after clearing', async () => {
		await openProject();
		await chooseServer(null);
		await chooseServer(2);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith('/projects/7', expect.objectContaining({ deploy_server_id: 2 }));
	});

	it('preserves manual SSH settings when detaching a catalog server', async () => {
		project.deploy_host = 'manual.example.org';
		project.deploy_user = 'manual-deploy';
		await openProject();
		await chooseServer(null);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith('/projects/7', expect.objectContaining({ deploy_server_id: null, deploy_host: 'manual.example.org', deploy_user: 'manual-deploy' }));
	});

	it('discards an unsaved cleared selection when reopening the project', async () => {
		await openProject();
		await chooseServer(null);
		await wrapper.get('.close-dialog').trigger('click');
		await openProject();
		expect(http.patch).not.toHaveBeenCalled();
		expect(wrapper.findComponent(ElSelect).props('modelValue')).toBe(1);
	});
});
