// --- External ---
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { createMemoryHistory, createRouter, RouterView } from 'vue-router';
import { ElForm, ElMessage, ElOption, ElSelect } from 'element-plus';

// --- Common ---
import { http } from '@/api';
import { workspaceHost, requestHost } from '@/workspace/bridge';
import { hasUnsavedChanges } from '@/composables/unsavedChanges';

// --- Components ---
import ProjectForm from '@/views/ProjectForm.vue';
import Projects from '@/views/Projects.vue';
import DeployTargetsEditor from '@/components/DeployTargetsEditor.vue';
import BuildCommandEditor from '@/components/BuildCommandEditor.vue';
import ProjectIconEditor from '@/components/ProjectIconEditor.vue';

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
vi.mock('element-plus/es/components/form/style/css', () => ({}));
vi.mock('element-plus/es/components/form-item/style/css', () => ({}));
vi.mock('element-plus/es/components/row/style/css', () => ({}));
vi.mock('element-plus/es/components/col/style/css', () => ({}));
vi.mock('@/components/HealthCheckEditor.vue', () => ({ default: { template: '<div />' } }));
vi.mock('@/components/DeployTargetsEditor.vue', () => ({ default: { template: '<div />' } }));
vi.mock('@/components/EnvironmentsEditor.vue', () => ({ default: { template: '<div />' } }));

vi.mock('@/workspace/bridge', async (importOriginal) => ({
	...(await importOriginal<typeof import('@/workspace/bridge')>()),
	workspaceHost: vi.fn<() => Window | null>(() => null),
	requestHost: vi.fn<typeof requestHost>(),
}));
vi.mock('@/api', () => ({
	http: {
		getUri: ({ url }: { url: string }) => `/api${url}`,
		put: vi.fn<typeof http.put>(),
		get: vi.fn<typeof http.get>(),
		patch: vi.fn<typeof http.patch>(),
		post: vi.fn<typeof http.post>(),
		delete: vi.fn<typeof http.delete>(),
	},
	errorText: (error: Error) => error.message,
}));
const auth = vi.hoisted(() => ({ isAdmin: true, canCreateProjects: true, canManage: vi.fn<() => boolean>(() => true), user: { id: 3 } }));
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }));

let wrapper: ReturnType<typeof mount>;
let router: ReturnType<typeof createRouter>;
let project: Record<string, unknown>;
const servers = [
	{ id: 1, name: 'SSH server', kind: 'ssh', host: 'example.org', user: 'deploy', port: 22 },
	{ id: 2, name: 'S3 server', kind: 's3', s3_bucket: 'artifacts' },
];

async function openProject() {
	await router.push('/projects/7/edit');
	await flushPromises();
}

async function chooseServer(serverID: number | null) {
	const select = wrapper.findComponent(ElSelect);
	const option = select.findAllComponents(ElOption).find((item) => item.props('value') === (serverID ?? ''))!;
	await option.trigger('click');
	await flushPromises();
}

async function clickButton(label: string) {
	if (['Настроить Go-модули', 'Публикация артефакта', 'Очистить кэш'].includes(label)) {
		await clickButton('Действия');
		await wrapper
			.get('[role="menu"]')
			.findAll('[role="menuitem"]')
			.find((item) => item.text() === label)!
			.trigger('click');
		await flushPromises();
		return;
	}
	const button = wrapper.findAll('button').find((button) => button.text() === label)!;
	if (label === 'Применить') await button.element.closest('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
	else await button.trigger('click');
	await flushPromises();
}

async function openGo() {
	await clickButton('Настроить Go-модули');
}

describe('project routes and form', () => {
	beforeEach(async () => {
		vi.resetAllMocks();
		vi.mocked(workspaceHost).mockReturnValue(null);
		vi.mocked(requestHost).mockResolvedValue(undefined);
		vi.mocked(http.post).mockImplementation(async (_url, data) => {
			project = { ...project, ...(data as Record<string, unknown>), id: 7 };
			return { data: project };
		});
		Element.prototype.scrollIntoView = vi.fn<Element['scrollIntoView']>();
		auth.isAdmin = true;
		auth.canCreateProjects = true;
		auth.canManage.mockReturnValue(true);
		project = { id: 7, name: 'Project', repo_url: 'https://example.org/repo.git', deploy_server_id: 2, deploy_path: 'site/' };
		vi.mocked(http.get).mockImplementation(async (url) => ({ data: { items: url === '/projects' ? [project] : servers } }));
		vi.mocked(http.patch).mockImplementation(async (_url, data) => {
			project = { ...project, ...(data as Record<string, unknown>) };
			return { data: project };
		});
		router = createRouter({
			history: createMemoryHistory(),
			routes: [
				{ path: '/projects', component: Projects },
				{ path: '/help/:slug', component: { template: '<div />' } },
				{ path: '/projects/:id/notifications', component: { template: '<div />' } },
				{ path: '/projects/new', component: ProjectForm },
				{ path: '/projects/:id/edit', component: ProjectForm },
			],
		});
		await router.push('/projects');
		wrapper = mount(RouterView, {
			global: {
				plugins: [router],
				stubs: {
					AppIcon: true,
					HealthCheckEditor: true,
					DeployTargetsEditor: true,
					EnvironmentsEditor: true,
				},
			},
		});
		await flushPromises();
	});

	afterEach(() => wrapper.unmount());

	it('shows a read-only webhook address and copies it without submitting', async () => {
		const writeText = vi.fn<(value: string) => Promise<void>>().mockResolvedValue(undefined);
		vi.stubGlobal('navigator', { clipboard: { writeText } });
		await openProject();
		const address = wrapper.get('input[name="webhook_url"]');
		expect((address.element as HTMLInputElement).value).toBe(`${location.origin}/api/webhook/7`);
		expect(address.attributes('readonly')).toBeDefined();
		await wrapper.get('button[aria-label="Копировать адрес вебхука"]').trigger('click');
		await flushPromises();
		expect(writeText).toHaveBeenCalledWith(`${location.origin}/api/webhook/7`);
		expect(http.patch).not.toHaveBeenCalled();
		expect(http.post).not.toHaveBeenCalled();
		vi.unstubAllGlobals();
	});

	it('reports webhook address clipboard failures', async () => {
		vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn<(value: string) => Promise<void>>().mockRejectedValue(new Error('Unavailable')) } });
		const message = vi.spyOn(ElMessage, 'error').mockImplementation(() => ({ close: vi.fn<() => void>() }));
		await openProject();
		await wrapper.get('button[aria-label="Копировать адрес вебхука"]').trigger('click');
		await flushPromises();
		expect(message).toHaveBeenCalledWith('Не удалось скопировать адрес вебхука');
		expect(http.patch).not.toHaveBeenCalled();
		vi.unstubAllGlobals();
	});

	it.each([false, true])('opens created project settings (workspace: %s)', async (workspace) => {
		await router.push('/projects/new');
		await flushPromises();
		expect(wrapper.text()).toContain('Адрес появится после сохранения проекта');
		expect(wrapper.find('input[name="webhook_url"]').exists()).toBe(false);
		expect(wrapper.find('button[aria-label="Копировать адрес вебхука"]').exists()).toBe(false);
		if (workspace) vi.mocked(workspaceHost).mockReturnValue(window);
		await wrapper.get('input[name="name"]').setValue('Created project');
		await wrapper.get('input[name="repo_url"]').setValue('https://example.org/created.git');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(hasUnsavedChanges()).toBe(false);
		expect(vi.mocked(requestHost).mock.calls.filter(([request]) => request.type === 'saved')).toEqual(workspace ? [[{ type: 'saved', path: '/projects/7/edit' }]] : []);
		expect(router.currentRoute.value.path).toBe(workspace ? '/projects/new' : '/projects/7/edit');
		expect(wrapper.find('input[name="webhook_url"]').exists()).toBe(!workspace);
	});

	it('keeps the new project draft when creation fails', async () => {
		vi.mocked(http.post).mockRejectedValueOnce(new Error('Ошибка создания проекта'));
		await router.push('/projects/new');
		await flushPromises();
		await wrapper.get('input[name="name"]').setValue('Draft project');
		await wrapper.get('input[name="repo_url"]').setValue('https://example.org/draft.git');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(router.currentRoute.value.path).toBe('/projects/new');
		expect((wrapper.get('input[name="name"]').element as HTMLInputElement).value).toBe('Draft project');
		expect(wrapper.text()).toContain('Ошибка создания проекта');
		expect(wrapper.find('input[name="webhook_url"]').exists()).toBe(false);
	});

	it('copies the current webhook secret without submitting the form', async () => {
		const writeText = vi.fn<(value: string) => Promise<void>>().mockResolvedValue(undefined);
		vi.stubGlobal('navigator', { clipboard: { writeText } });
		await openProject();
		const button = wrapper.get('button[aria-label="Копировать секрет вебхука"]');
		expect(button.attributes('disabled')).toBeDefined();
		await wrapper.get('.webhook-secret-field input[type="password"]').setValue('test-webhook-secret');
		await button.trigger('click');
		await flushPromises();
		expect(writeText).toHaveBeenCalledWith('test-webhook-secret');
		expect(http.patch).not.toHaveBeenCalled();
		vi.unstubAllGlobals();
	});

	it('reports clipboard failures without exposing the webhook secret', async () => {
		vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn<(value: string) => Promise<void>>().mockRejectedValue(new Error('secret must not appear')) } });
		const message = vi.spyOn(ElMessage, 'error').mockImplementation(() => ({ close: vi.fn<() => void>() }));
		await openProject();
		await wrapper.get('.webhook-secret-field input[type="password"]').setValue('test-webhook-secret');
		await wrapper.get('button[aria-label="Копировать секрет вебхука"]').trigger('click');
		await flushPromises();
		expect(message).toHaveBeenCalledWith('Не удалось скопировать секрет вебхука');
		message.mockRestore();
		vi.unstubAllGlobals();
	});

	it('loads legacy HAProxy policy without dirtying the form and saves explicit per-proxy values', async () => {
		const proxy = { server_id: 1, socket: '/run/haproxy/admin.sock', backend: 'apps', server: 'app', wait_seconds: 5 };
		project.ignore_haproxy_errors = true;
		project.deploy_targets = [{ server_id: 1, artifact: 'app', deploy_path: '/opt/app', service_name: 'app', rootless: false, haproxy: proxy }];
		await openProject();
		expect(hasUnsavedChanges()).toBe(false);
		expect(wrapper.findAll('label').some((label) => label.text() === 'Игнорировать ошибки HAProxy')).toBe(false);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith(
			'/projects/7',
			expect.objectContaining({
				ignore_haproxy_errors: true,
				deploy_targets: [expect.objectContaining({ haproxy_targets: [{ ...proxy, ignore_errors: true }] })],
			}),
			expect.anything()
		);
		expect((project.deploy_targets as { haproxy?: unknown }[])[0]!.haproxy).toBeUndefined();
	});

	it('preserves independent overrides when normalizing legacy environment plans', async () => {
		const proxy = { server_id: 1, socket: '/run/haproxy/admin.sock', backend: 'apps', server: 'app', wait_seconds: 0 };
		const target = { server_id: 1, artifact: 'app', deploy_path: '/opt/app', service_name: 'app', rootless: false };
		project.ignore_haproxy_errors = true;
		project.environments = {
			staging: { deploy_targets: [{ ...target, haproxy_targets: [{ ...proxy, ignore_errors: false }] }], health_check: null, auto_rollback: false },
			production: { deploy_targets: [{ ...target, haproxy: proxy }], health_check: null, auto_rollback: false },
		};
		await openProject();
		expect(hasUnsavedChanges()).toBe(false);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith(
			'/projects/7',
			expect.objectContaining({
				environments: expect.objectContaining({
					staging: expect.objectContaining({ deploy_targets: [expect.objectContaining({ haproxy_targets: [{ ...proxy, ignore_errors: false }] })] }),
					production: expect.objectContaining({ deploy_targets: [expect.objectContaining({ haproxy_targets: [{ ...proxy, ignore_errors: true }] })] }),
				}),
			}),
			expect.anything()
		);
	});

	it('saves SSH commands only inside deployment targets', async () => {
		await openProject();
		const targets = [
			{
				server_id: 1,
				artifact: 'app',
				deploy_path: '/opt/app',
				service_name: 'app.service',
				rootless: false,
				pre_start_command: './app prepare\nprintf ready',
				rollback_command: './app undo',
				command_timeout_seconds: 300,
			},
		];
		wrapper.getComponent(DeployTargetsEditor).vm.$emit('update:modelValue', targets);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith('/projects/7', expect.objectContaining({ deploy_targets: targets }), expect.anything());
		expect(vi.mocked(http.patch).mock.calls[0]![1]).not.toHaveProperty('pre_start_command');
	});

	it('saves icons with the form and discards unsaved changes', async () => {
		project.icon = 'data:image/png;base64,initial';
		await openProject();
		wrapper.getComponent(ProjectIconEditor).vm.$emit('update:modelValue', 'data:image/png;base64,new');
		expect(http.patch).not.toHaveBeenCalled();
		await router.push('/projects');
		await openProject();
		expect(wrapper.getComponent(ProjectIconEditor).props('modelValue')).toBe(project.icon);
		wrapper.getComponent(ProjectIconEditor).vm.$emit('update:modelValue', '');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith('/projects/7', expect.objectContaining({ icon: '' }), expect.anything());
	});

	it('preserves the pending icon and other fields after a save failure', async () => {
		await openProject();
		wrapper.getComponent(ProjectIconEditor).vm.$emit('update:modelValue', 'data:image/png;base64,pending');
		await wrapper.get('input[name="name"]').setValue('Pending name');
		vi.mocked(http.patch).mockRejectedValueOnce(new Error('Save failed'));
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(wrapper.getComponent(ProjectIconEditor).props('modelValue')).toBe('data:image/png;base64,pending');
		expect((wrapper.get('input[name="name"]').element as HTMLInputElement).value).toBe('Pending name');
		expect(wrapper.text()).toContain('Save failed');
	});

	it('preserves multiline build commands when saving and reopening', async () => {
		project.build_command = 'echo "initial"';
		await openProject();
		expect(wrapper.getComponent(BuildCommandEditor).props('modelValue')).toBe(project.build_command);
		const command = '# сборка\n  echo "$GIT_BRANCH"\n\tmake all\n\n';
		wrapper.getComponent(BuildCommandEditor).vm.$emit('update:modelValue', command);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith('/projects/7', expect.objectContaining({ build_command: command }), expect.anything());
		await openProject();
		expect(wrapper.getComponent(BuildCommandEditor).props('modelValue')).toBe(command);
	});

	it.each([2])('detaches server %s and preserves project settings after saving and reopening', async (serverID) => {
		project.deploy_server_id = serverID;
		await openProject();
		expect(wrapper.findComponent(ElSelect).findAllComponents(ElOption)[0]!.props('label')).toBe('Без S3-деплоя');
		await chooseServer(null);
		expect(http.patch).not.toHaveBeenCalled();
		expect(wrapper.text()).not.toContain('Пустой хост отключает деплой');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith(
			'/projects/7',
			expect.objectContaining({ deploy_server_id: null, deploy_path: 'site/' }),
			expect.objectContaining({ signal: expect.any(AbortSignal) })
		);
		await openProject();
		expect(wrapper.findComponent(ElSelect).props('modelValue')).toBe('');
	});

	it('retries loading and saves publication separately from the project', async () => {
		await openProject();
		vi.mocked(http.get)
			.mockRejectedValueOnce(new Error('Ошибка загрузки'))
			.mockResolvedValueOnce({ data: { enabled: false, environment: '', path: '', has_token: false } });
		await clickButton('Публикация артефакта');
		expect(wrapper.text()).toContain('Ошибка загрузки');
		await clickButton('Повторить');
		const dialog = wrapper.get('[role="dialog"]');
		await dialog.get('input[type="checkbox"]').setValue(true);
		await dialog.get('input[placeholder="dist/app"]').setValue('bin/app');
		await dialog.get('form').trigger('submit');
		await flushPromises();
		expect(http.put).toHaveBeenCalledWith(
			'/projects/7/publication',
			{ enabled: true, environment: '', path: 'bin/app' },
			expect.objectContaining({ signal: expect.any(AbortSignal) })
		);
		expect(dialog.text()).toContain('Настройки публикации сохранены');
		expect(http.patch).not.toHaveBeenCalled();
		expect(hasUnsavedChanges()).toBe(false);
	});

	it('edits Go module settings and restores server inheritance with empty fields', async () => {
		project.go_proxy = 'https://proxy.example.org,direct';
		project.go_no_proxy = 'none';
		project.go_no_sum_db = 'private.example.org/*';
		await openProject();
		await openGo();
		expect((wrapper.get('input[name="go_proxy"]').element as HTMLInputElement).value).toBe(project.go_proxy);
		expect((wrapper.get('input[name="go_no_proxy"]').element as HTMLInputElement).value).toBe('none');
		expect((wrapper.get('input[name="go_no_sum_db"]').element as HTMLInputElement).value).toBe(project.go_no_sum_db);
		await wrapper.get('input[name="go_proxy"]').setValue('direct');
		await wrapper.get('input[name="go_no_proxy"]').setValue('git.example.org/*');
		await clickButton('Применить');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith(
			'/projects/7',
			expect.objectContaining({ go_proxy: 'direct', go_no_proxy: 'git.example.org/*', go_no_sum_db: 'private.example.org/*' }),
			expect.objectContaining({ signal: expect.any(AbortSignal) })
		);
		await openProject();
		await openGo();
		for (const name of ['go_proxy', 'go_no_proxy', 'go_no_sum_db']) await wrapper.get(`input[name="${name}"]`).setValue('');
		await clickButton('Применить');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenLastCalledWith(
			'/projects/7',
			expect.objectContaining({ go_proxy: '', go_no_proxy: '', go_no_sum_db: '' }),
			expect.objectContaining({ signal: expect.any(AbortSignal) })
		);
		await openProject();
		await openGo();
		expect((wrapper.get('input[name="go_proxy"]').element as HTMLInputElement).value).toBe('');
	});

	it('discards Go drafts on cancellation and keeps applied values on reopening', async () => {
		await openProject();
		await openGo();
		await wrapper.get('input[name="go_proxy"]').setValue('discarded');
		await clickButton('Отмена');
		await openGo();
		expect((wrapper.get('input[name="go_proxy"]').element as HTMLInputElement).value).toBe('');
		await wrapper.get('input[name="go_proxy"]').setValue('direct');
		await clickButton('Применить');
		expect(http.patch).not.toHaveBeenCalled();
		await openGo();
		expect((wrapper.get('input[name="go_proxy"]').element as HTMLInputElement).value).toBe('direct');
	});

	it('discards Git drafts and applies replacement or removal only to the project form', async () => {
		project.git_credentials_configured = true;
		project.allow_git_credentials_in_build = true;
		await openProject();
		await clickButton('Изменить Git credentials');
		await wrapper.get('input[autocomplete="new-password"]').setValue('discarded');
		await clickButton('Отмена');
		expect((wrapper.get('input[name="allow_git_credentials_in_build"]').element as HTMLInputElement).checked).toBe(true);
		await clickButton('Изменить Git credentials');
		expect((wrapper.get('input[autocomplete="new-password"]').element as HTMLInputElement).value).toBe('');
		await wrapper.get('input[autocomplete="off"]').setValue('replacement');
		await wrapper.get('input[autocomplete="new-password"]').setValue('replacement-token');
		await clickButton('Применить');
		expect(http.patch).not.toHaveBeenCalled();
		expect(wrapper.text()).toContain('подготовлены к замене');
		await clickButton('Изменить Git credentials');
		await wrapper.get('[role="dialog"] input[type="checkbox"]').setValue(true);
		expect((wrapper.get('input[autocomplete="new-password"]').element as HTMLInputElement).disabled).toBe(true);
		await clickButton('Применить');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith(
			'/projects/7',
			expect.objectContaining({ clear_git_credentials: true, git_username: '', git_token: '', allow_git_credentials_in_build: false }),
			expect.anything()
		);
	});

	it('preserves disabled build authorization in existing projects', async () => {
		project.allow_git_credentials_in_build = false;
		await openProject();
		const authorization = wrapper.get('input[name="allow_git_credentials_in_build"]');
		expect((authorization.element as HTMLInputElement).checked).toBe(false);
		expect((authorization.element as HTMLInputElement).disabled).toBe(true);
		expect(wrapper.text()).toContain('Команды сборки смогут прочитать токен');
		await wrapper.get('input[name="git_username"]').setValue('build-user');
		await wrapper.get('input[name="git_token"]').setValue('build-token');
		expect((authorization.element as HTMLInputElement).disabled).toBe(false);
		await authorization.setValue(true);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith('/projects/7', expect.objectContaining({ allow_git_credentials_in_build: true }), expect.anything());
	});

	it('defaults new projects to build authorization and saves without credentials', async () => {
		await router.push('/projects/new');
		await flushPromises();
		expect((wrapper.get('input[name="allow_git_credentials_in_build"]').element as HTMLInputElement).checked).toBe(true);
		await wrapper.get('input[name="name"]').setValue('New project');
		await wrapper.get('input[name="repo_url"]').setValue('https://example.org/new.git');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.post).toHaveBeenCalledWith('/projects', expect.objectContaining({ allow_git_credentials_in_build: false }), expect.anything());
	});

	it('saves another server selected after clearing', async () => {
		await openProject();
		await chooseServer(null);
		await chooseServer(2);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledWith('/projects/7', expect.objectContaining({ deploy_server_id: 2 }), expect.objectContaining({ signal: expect.any(AbortSignal) }));
	});

	it('drops single SSH fields and asks to configure targets when opening an old project', async () => {
		project.deploy_server_id = 1;
		project.deploy_host = 'manual.example.org';
		project.deploy_user = 'manual-deploy';
		await openProject();
		expect(wrapper.text()).toContain('Одиночное SSH-подключение больше не поддерживается');
		expect(hasUnsavedChanges()).toBe(false);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		const payload = vi.mocked(http.patch).mock.calls[0]![1];
		expect(payload).toEqual(expect.objectContaining({ deploy_server_id: null, deploy_targets: [] }));
		for (const field of ['deploy_host', 'deploy_user', 'ssh_key', 'service_name', 'rootless', 'pre_start_command']) expect(payload).not.toHaveProperty(field);
	});

	it('discards an unsaved cleared selection when reopening the project', async () => {
		await openProject();
		await chooseServer(null);
		await router.push('/projects');
		await flushPromises();
		await openProject();
		expect(http.patch).not.toHaveBeenCalled();
		expect(wrapper.findComponent(ElSelect).props('modelValue')).toBe(2);
	});

	it('opens creation through both list buttons and saves with existing defaults', async () => {
		vi.mocked(http.get).mockImplementation(async (url) => ({ data: { items: url === '/projects' ? (project.name === 'New project' ? [project] : []) : servers } }));
		await router.push('/projects/new');
		await router.push('/projects');
		await flushPromises();
		for (const index of [0, 1]) {
			const buttons = wrapper.findAll('button').filter((button) => button.text().includes('Добавить проект'));
			await buttons[index]!.trigger('click');
			await flushPromises();
			expect(router.currentRoute.value.path).toBe('/projects/new');
			expect(wrapper.get('h1').text()).toBe('Новый проект');
			if (index === 0) {
				await router.push('/projects');
				await flushPromises();
			}
		}
		expect(wrapper.findAll('label').map((label) => label.text())).not.toContain('Хост');
		expect(
			wrapper
				.findComponent(ElSelect)
				.findAllComponents(ElOption)
				.map((option) => option.props('value'))
		).toEqual(['', 2]);
		await wrapper.get('input[name="name"]').setValue('New project');
		await wrapper.get('input[name="repo_url"]').setValue('https://example.org/new.git');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.post).toHaveBeenCalledWith(
			'/projects',
			expect.objectContaining({ target_branch: 'main', build_command: 'make clean && make all', deploy_server_id: null }),
			expect.anything()
		);
		expect(router.currentRoute.value.path).toBe('/projects/7/edit');
	});

	it.each(['creation', 'editing'])('validates required fields before %s and allows correction', async (mode) => {
		await router.push(mode === 'creation' ? '/projects/new' : '/projects/7/edit');
		await flushPromises();
		await wrapper.get('input[name="name"]').setValue('');
		await wrapper.get('input[name="repo_url"]').setValue('');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		await vi.waitFor(() => expect(wrapper.text()).toContain('Введите название проекта'));
		await vi.waitFor(() => expect(wrapper.text()).toContain('Введите URL репозитория'));
		expect(Element.prototype.scrollIntoView).toHaveBeenCalled();
		expect(http.post).not.toHaveBeenCalled();
		expect(http.patch).not.toHaveBeenCalled();
		await wrapper.get('input[name="name"]').setValue('Corrected project');
		await wrapper.get('input[name="repo_url"]').setValue('https://example.org/corrected.git');
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(mode === 'creation' ? http.post : http.patch).toHaveBeenCalledTimes(1);
		expect(router.currentRoute.value.path).toBe(mode === 'creation' ? '/projects/7/edit' : '/projects');
	});

	it('does not submit a new route after validation of the previous route completes', async () => {
		await openProject();
		let finishValidation!: (valid: boolean) => void;
		vi.spyOn(wrapper.findComponent(ElForm).vm.$.exposed!, 'validate').mockImplementationOnce(
			() =>
				new Promise<boolean>((resolve) => {
					finishValidation = resolve;
				})
		);
		await wrapper.get('form').trigger('submit');
		await router.push('/projects/new');
		await flushPromises();
		finishValidation(true);
		await flushPromises();
		expect(http.post).not.toHaveBeenCalled();
		expect(http.patch).not.toHaveBeenCalled();
		expect(router.currentRoute.value.path).toBe('/projects/new');
	});

	it('prevents duplicate saves while a request is pending', async () => {
		await openProject();
		let finishSave!: (result: { data: Record<string, unknown> }) => void;
		vi.mocked(http.patch).mockImplementationOnce(
			() =>
				new Promise((resolve) => {
					finishSave = resolve;
				})
		);
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(http.patch).toHaveBeenCalledTimes(1);
		finishSave({ data: project });
		await flushPromises();
		expect(router.currentRoute.value.path).toBe('/projects');
	});

	it('navigates from the project card to its settings', async () => {
		await wrapper
			.findAll('button')
			.find((button) => button.text() === 'Настроить')!
			.trigger('click');
		await flushPromises();
		expect(router.currentRoute.value.path).toBe('/projects/7/edit');
		expect(wrapper.get('h1').text()).toBe('Настройки проекта');
	});

	it('keeps entered values and the route after a failed save', async () => {
		await openProject();
		await openGo();
		await wrapper.get('input[name="go_proxy"]').setValue('direct');
		await clickButton('Применить');
		vi.mocked(http.patch).mockRejectedValueOnce(new Error('Ошибка сохранения'));
		await wrapper.get('form').trigger('submit');
		await flushPromises();
		expect(router.currentRoute.value.path).toBe('/projects/7/edit');
		expect(wrapper.text()).toContain('Ошибка сохранения');
		await openGo();
		expect((wrapper.get('input[name="go_proxy"]').element as HTMLInputElement).value).toBe('direct');
	});

	it.each(['creation', 'editing', 'missing', 'invalid', 'loading'])('hides the form when %s is unavailable', async (scenario) => {
		auth.canCreateProjects = scenario !== 'creation';
		auth.canManage.mockReturnValue(scenario !== 'editing');
		if (scenario === 'loading') vi.mocked(http.get).mockRejectedValue(new Error('Ошибка загрузки'));
		await router.push(
			scenario === 'creation' ? '/projects/new' : scenario === 'missing' ? '/projects/99/edit' : scenario === 'invalid' ? '/projects/bad/edit' : '/projects/7/edit'
		);
		await flushPromises();
		expect(wrapper.find('form').exists()).toBe(false);
		expect(wrapper.text()).toMatch(/Нет прав|Проект не найден|Ошибка загрузки/);
		expect(http.patch).not.toHaveBeenCalled();
		expect(http.post).not.toHaveBeenCalled();
	});

	it('allows owners to edit after creation permission is revoked', async () => {
		auth.canCreateProjects = false;
		await openProject();
		expect(wrapper.find('form').exists()).toBe(true);
	});

	it('resets fields and credentials when navigating from editing to creation', async () => {
		project.git_credentials_configured = true;
		await openProject();
		await clickButton('Изменить Git credentials');
		const password = wrapper.get('input[autocomplete="new-password"]');
		await password.setValue('temporary-token');
		await clickButton('Применить');
		await openGo();
		await wrapper.get('input[name="go_proxy"]').setValue('direct');
		await router.push('/projects/new');
		await flushPromises();
		expect((wrapper.get('input[autocomplete="new-password"]').element as HTMLInputElement).value).toBe('');
		await openGo();
		expect((wrapper.get('input[name="go_proxy"]').element as HTMLInputElement).value).toBe('');
		expect(wrapper.text()).toContain('не настроены (публичный репозиторий)');
	});

	it('aborts stale loads and ignores their results after navigating to another project', async () => {
		let resolveRequest!: (value: { data: { items: Record<string, unknown>[] } }) => void;
		const pending = new Promise<{ data: { items: Record<string, unknown>[] } }>((resolve) => {
			resolveRequest = resolve;
		});
		vi.mocked(http.get).mockReturnValueOnce(pending);
		await router.push('/projects/7/edit');
		await flushPromises();
		const signal = vi.mocked(http.get).mock.calls.at(-1)![1]!.signal!;
		expect(wrapper.find('form').exists()).toBe(false);
		await router.push('/projects/99/edit');
		await flushPromises();
		expect(signal.aborted).toBe(true);
		resolveRequest({ data: { items: [project] } });
		await flushPromises();
		expect(wrapper.text()).toContain('Проект не найден или недоступен');
		expect(wrapper.find('form').exists()).toBe(false);
	});

	it('очищает кэш сохранённого проекта', async () => {
		await openProject();
		vi.mocked(http.delete).mockResolvedValue({ data: undefined });
		await clickButton('Очистить кэш');
		await flushPromises();
		expect(http.delete).toHaveBeenCalledWith('/projects/7/cache', expect.objectContaining({ signal: expect.any(AbortSignal) }));
		expect(wrapper.text()).toContain('Кэш очищен');
	});
	it('показывает конфликт с выполняющейся сборкой и позволяет повторить', async () => {
		await openProject();
		vi.mocked(http.delete).mockRejectedValue(new Error('Кэш используется сборкой. Повторите после её завершения.'));
		await clickButton('Очистить кэш');
		await flushPromises();
		expect(wrapper.text()).toContain('Кэш используется сборкой');
		expect(wrapper.get('[data-testid="clear-build-cache"]').attributes('disabled')).toBeUndefined();
	});
	it('скрывает очистку при создании проекта', async () => {
		await router.push('/projects/new');
		await flushPromises();
		expect(wrapper.find('[data-testid="clear-build-cache"]').exists()).toBe(false);
	});
});
