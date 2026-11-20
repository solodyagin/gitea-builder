import { describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { defineComponent, reactive } from 'vue';
import { ElInputNumber } from 'element-plus';
import DeployCommandsEditor from '@/components/DeployCommandsEditor.vue';
import DeployTargetsEditor from '@/components/DeployTargetsEditor.vue';
import type { DeployTarget } from '@/types';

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
		await wrapper.findAll('.el-tree-node__label')[3]!.trigger('click');
		await click('Клонировать HAProxy');
		await wrapper.get('section input[type="checkbox"]').setValue(true);
		expect(state.targets[1]!.haproxy_targets!.map((proxy) => proxy.ignore_errors)).toEqual([false, true]);
		expect(state.targets[0]!.haproxy_targets).toEqual([{ ...legacy, ignore_errors: false }]);
		await click('Удалить HAProxy');
		expect(state.targets[1]!.haproxy_targets).toHaveLength(1);
		wrapper.unmount();
	});
});
