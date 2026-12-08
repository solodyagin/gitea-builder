// --- External ---
import { describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { defineComponent, reactive } from 'vue';
import { ElInputNumber } from 'element-plus';

// --- Types ---
import type { DeployTarget } from '@/types';

// --- Components ---
import DeployCommandsEditor from '@/components/DeployCommandsEditor.vue';
import DeployTargetsEditor from '@/components/DeployTargetsEditor.vue';

vi.mock('@/confirmation', () => ({ confirmation: { confirm: vi.fn<() => Promise<void>>().mockResolvedValue(undefined) } }));

vi.mock('element-plus/es/components/tree/style/css', () => ({}));
vi.mock('element-plus/es/components/input/style/css', () => ({}));
vi.mock('element-plus/es/components/input-number/style/css', () => ({}));
vi.mock('element-plus/es/components/form-item/style/css', () => ({}));
vi.mock('element-plus/es/components/select/style/css', () => ({}));
vi.mock('element-plus/es/components/option/style/css', () => ({}));
vi.mock('element-plus/es/components/checkbox/style/css', () => ({}));
vi.mock('element-plus/es/components/row/style/css', () => ({}));
vi.mock('element-plus/es/components/col/style/css', () => ({}));
vi.mock('element-plus/es/components/button/style/css', () => ({}));

/** Создаёт прежнюю цель без полей скриптов для проверки совместимости формы. */
function target(): DeployTarget {
	return { server_id: 1, artifact: 'app', deploy_path: '/opt/app', service_name: 'app.service', rootless: false };
}

describe('deployment commands', () => {
	it('starts collapsed and preserves manual expansion when labels change and targets move', async () => {
		const state = reactive({
			targets: [
				{ ...target(), haproxy_targets: [{ server_id: 2, socket: '/run/haproxy/admin.sock', backend: 'apps', server: 'one', wait_seconds: 0 }] },
				{ ...target(), deploy_path: '/opt/second' },
			],
		});
		const wrapper = mount(
			defineComponent({
				components: { DeployTargetsEditor },
				setup: () => ({ state }),
				template: '<DeployTargetsEditor v-model="state.targets" :servers="[]" />',
			}),
			{ global: { stubs: { HealthCheckEditor: true, AppIcon: true } } }
		);
		const first = () => wrapper.findAll('[role="treeitem"]')[0]!;
		expect(first().attributes('aria-expanded')).toBe('false');
		expect(wrapper.findAll('.el-tree-node__label').map((label) => label.text())).toHaveLength(2);
		await first().trigger('keydown', { key: 'ArrowRight' });
		expect(first().attributes('aria-expanded')).toBe('true');
		state.targets[0]!.deploy_path = '/opt/renamed';
		await wrapper.vm.$nextTick();
		expect(first().attributes('aria-expanded')).toBe('true');
		await wrapper
			.findAll('button')
			.find((button) => button.text() === 'Ниже')!
			.trigger('click');
		const moved = wrapper.findAll('[role="treeitem"]')[1]!;
		expect(moved.attributes('aria-expanded')).toBe('true');
		await moved.trigger('keydown', { key: 'ArrowLeft' });
		expect(moved.attributes('aria-expanded')).toBe('false');
		state.targets[1]!.deploy_path = '/opt/collapsed';
		await wrapper.vm.$nextTick();
		expect(wrapper.findAll('[role="treeitem"]')[1]!.attributes('aria-expanded')).toBe('false');
		wrapper.unmount();
	});

	it('reveals added and cloned HAProxy nodes without expanding other branches', async () => {
		const proxy = { server_id: 2, socket: '/run/haproxy/admin.sock', backend: 'apps', server: 'one', wait_seconds: 0 };
		const state = reactive({
			targets: [
				{ ...target(), haproxy_targets: [{ ...proxy }] },
				{ ...target(), haproxy_targets: [{ ...proxy }] },
			],
		});
		const wrapper = mount(
			defineComponent({
				components: { DeployTargetsEditor },
				setup: () => ({ state }),
				template: '<DeployTargetsEditor v-model="state.targets" :servers="[]" />',
			}),
			{ global: { stubs: { HealthCheckEditor: true, AppIcon: true } } }
		);
		const click = async (name: string) => {
			await wrapper
				.findAll('button')
				.find((button) => button.text() === name)!
				.trigger('click');
		};
		await click('Добавить HAProxy');
		expect(wrapper.findAll('[role="treeitem"]')[0]!.attributes('aria-expanded')).toBe('true');
		expect(wrapper.findAll('[role="treeitem"]').at(-1)!.attributes('aria-expanded')).toBe('false');
		expect(wrapper.get('section').attributes('aria-label')).toContain('HAProxy 2');
		expect(wrapper.find('.is-current .el-tree-node__label').text()).toContain('HAProxy 2');
		await wrapper.findAll('.el-tree-node__expand-icon:not(.is-leaf)')[0]!.trigger('click');
		await wrapper.get('section input[placeholder="myapp"]').setValue('edited-while-collapsed');
		await flushPromises();
		expect(wrapper.findAll('[role="treeitem"]')[0]!.attributes('aria-expanded')).toBe('false');
		await click('Клонировать HAProxy');
		expect(wrapper.findAll('[role="treeitem"]')[0]!.attributes('aria-expanded')).toBe('true');
		expect(wrapper.get('section').attributes('aria-label')).toContain('HAProxy 3');
		expect(wrapper.find('.is-current .el-tree-node__label').text()).toContain('HAProxy 3');
		expect(state.targets[0]!.haproxy_targets).toHaveLength(3);
		wrapper.unmount();
	});

	it('clones the selected target after editing its label and switching from HAProxy', async () => {
		const state = reactive({
			targets: ['first', 'middle', 'last'].map((name) => ({
				...target(),
				deploy_path: `/opt/${name}`,
				service_name: `${name}.service`,
				haproxy_targets: [{ server_id: 2, socket: '/run/haproxy/admin.sock', backend: name, server: name, wait_seconds: 0 }],
				health_check: { url: `https://example.org/${name}`, timeout_seconds: 5, expected_status: 200, successes: 3 },
			})),
		});
		const wrapper = mount(
			defineComponent({
				components: { DeployTargetsEditor },
				setup: () => ({ state }),
				template: '<DeployTargetsEditor v-model="state.targets" :servers="[]" />',
			}),
			{ global: { stubs: { HealthCheckEditor: true, AppIcon: true } } }
		);
		const select = async (prefix: string) => {
			const label = wrapper.findAll('.el-tree-node__label').find((label) => label.text().startsWith(prefix));
			if (!label) throw new Error(`Missing node ${prefix}`);
			await label.trigger('click');
		};
		const button = (name: string) => {
			const button = wrapper.findAll('button').find((button) => button.text() === name);
			if (!button) throw new Error(`Missing button ${name}`);
			return button;
		};
		await select('Цель 3');
		await select('Цель 1');
		await button('Клонировать цель').trigger('click');
		expect(state.targets.map((target) => target.service_name)).toEqual(['first.service', 'first.service', 'middle.service', 'last.service']);
		const path = wrapper.findAll('section input').find((input) => input.element.getAttribute('placeholder') === '/opt/myapp-3001');
		if (!path) throw new Error('Missing deployment path');
		await path.setValue('/opt/first-copy');
		expect(state.targets.map((target) => target.deploy_path)).toEqual(['/opt/first', '/opt/first-copy', '/opt/middle', '/opt/last']);
		await button('Ниже').trigger('click');
		expect(state.targets.map((target) => target.deploy_path)).toEqual(['/opt/first', '/opt/middle', '/opt/first-copy', '/opt/last']);
		await button('Ниже').trigger('click');
		expect(button('Ниже').attributes('disabled')).toBeDefined();
		expect(state.targets[3]?.deploy_path).toBe('/opt/first-copy');
		await button('Выше').trigger('click');
		await button('Выше').trigger('click');
		expect(state.targets[1]?.deploy_path).toBe('/opt/first-copy');
		await select('Цель 3');
		await wrapper.findAll('.el-tree-node__expand-icon:not(.is-leaf)')[2]!.trigger('click');
		await select('HAProxy 1 · middle');
		expect(wrapper.findAll('button').some((button) => ['Выше', 'Ниже'].includes(button.text()))).toBe(false);
		const backend = wrapper.find('section input[placeholder="myapp"]');
		await backend.setValue('edited-middle');
		await select('Цель 3');
		await button('Клонировать цель').trigger('click');
		expect(state.targets.map((target) => target.service_name)).toEqual(['first.service', 'first.service', 'middle.service', 'middle.service', 'last.service']);
		expect(state.targets[3]).toEqual(state.targets[2]);
		expect(state.targets[3]?.haproxy_targets).not.toBe(state.targets[2]?.haproxy_targets);
		expect(state.targets[3]?.health_check).not.toBe(state.targets[2]?.health_check);
		await select('Цель 1');
		expect(button('Выше').attributes('disabled')).toBeDefined();
		wrapper.unmount();
	});
	it('selects the moved target, clones it and recovers from an empty tree', async () => {
		const state = reactive({ targets: [target(), { ...target(), deploy_path: '/opt/second' }] });
		const wrapper = mount(
			defineComponent({
				components: { DeployTargetsEditor },
				setup: () => ({ state }),
				template: '<DeployTargetsEditor v-model="state.targets" :servers="[]" />',
			}),
			{ global: { stubs: { HealthCheckEditor: true, AppIcon: true } } }
		);
		const click = (name: string) =>
			wrapper
				.findAll('button')
				.find((button) => button.text() === name)!
				.trigger('click');
		await wrapper.findAll('.el-tree-node__label')[1]!.trigger('click');
		await click('Выше');
		expect(state.targets[0]!.deploy_path).toBe('/opt/second');
		await click('Клонировать цель');
		expect(state.targets[1]).toEqual(state.targets[0]);
		await click('Удалить цель');
		await click('Удалить цель');
		await click('Удалить цель');
		expect(wrapper.find('section').exists()).toBe(false);
		await click('Добавить цель SSH');
		expect(state.targets[0]!.artifact).toBe('myapp');
		wrapper.unmount();
	});

	it('edits commands independently for each target and keeps them when reordered', async () => {
		const state = reactive({ targets: [target(), target()] });
		const wrapper = mount(
			defineComponent({
				components: { DeployTargetsEditor },
				setup: () => ({ state }),
				template: '<DeployTargetsEditor v-model="state.targets" :servers="[]" />',
			}),
			{ global: { stubs: { HealthCheckEditor: true, AppIcon: true } } }
		);
		await wrapper.findAll('.el-tree-node__label')[1]!.trigger('click');
		const editor = wrapper.getComponent(DeployCommandsEditor);
		expect(editor.getComponent(ElInputNumber).props('modelValue')).toBe(300);
		const fields = editor.findAll('textarea');
		await fields[0]!.setValue('prepare-second\nprintf done');
		await fields[1]!.setValue('undo-second');
		editor.getComponent(ElInputNumber).vm.$emit('update:modelValue', 900);
		expect(state.targets[0]!.pre_start_command).toBeUndefined();
		expect(state.targets[1]).toMatchObject({ pre_start_command: 'prepare-second\nprintf done', rollback_command: 'undo-second', command_timeout_seconds: 900 });
		const moveUp = wrapper.findAll('button').filter((button) => button.text().includes('Выше'));
		await moveUp[0]!.trigger('click');
		expect(state.targets[0]!.pre_start_command).toBe('prepare-second\nprintf done');
		expect(state.targets[1]!.pre_start_command).toBeUndefined();
		wrapper.unmount();
	});
	it('converts legacy HAProxy and edits a list without losing remaining entries', async () => {
		const legacy = { server_id: 2, socket: '/run/haproxy/admin.sock', backend: 'apps', server: 'old', wait_seconds: 5 };
		const state = reactive<{ targets: DeployTarget[] }>({ targets: [{ ...target(), haproxy: legacy }] });
		const wrapper = mount(
			defineComponent({
				components: { DeployTargetsEditor },
				setup: () => ({ state }),
				template: '<DeployTargetsEditor v-model="state.targets" :servers="[]" />',
			}),
			{ global: { stubs: { HealthCheckEditor: true, AppIcon: true } } }
		);
		expect(state.targets[0]!.haproxy).toBeUndefined();
		expect(state.targets[0]!.haproxy_targets).toEqual([{ ...legacy, ignore_errors: false }]);
		const click = (name: string) =>
			wrapper
				.findAll('button')
				.find((button) => button.text() === name)!
				.trigger('click');
		await click('Клонировать цель');
		await wrapper.findAll('.el-tree-node__expand-icon:not(.is-leaf)')[1]!.trigger('click');
		await wrapper.findAll('.el-tree-node__label')[2]!.trigger('click');
		await click('Клонировать HAProxy');
		await wrapper.get('section input[type="checkbox"]').setValue(true);
		expect(state.targets[1]!.haproxy_targets!.map((proxy) => proxy.ignore_errors)).toEqual([false, true]);
		expect(state.targets[0]!.haproxy_targets).toEqual([{ ...legacy, ignore_errors: false }]);
		await click('Удалить HAProxy');
		expect(state.targets[1]!.haproxy_targets).toHaveLength(1);
		wrapper.unmount();
	});
});
