import { describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { defineComponent, reactive } from 'vue';
import { ElInputNumber } from 'element-plus';
import DeployCommandsEditor from '@/components/DeployCommandsEditor.vue';
import DeployTargetsEditor from '@/components/DeployTargetsEditor.vue';
import type { DeployTarget } from '@/types';

vi.mock('element-plus/es/components/card/style/css', () => ({}));
vi.mock('element-plus/es/components/collapse-transition/style/css', () => ({}));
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
	it('keeps panel state and values with a target through collapse, reorder and removal', async () => {
		const state = reactive({ targets: [target(), { ...target(), deploy_path: '/opt/second' }] });
		const wrapper = mount(
			defineComponent({
				components: { DeployTargetsEditor },
				setup: () => ({ state }),
				template: '<DeployTargetsEditor v-model="state.targets" :servers="[]" />',
			}),
			{ global: { stubs: { HealthCheckEditor: true, AppIcon: true } } }
		);
		const headers = () => wrapper.findAll('button[aria-expanded]');
		expect(headers().map((header) => header.attributes('aria-expanded'))).toEqual(['false', 'false']);
		await headers()[1]!.trigger('click');
		await wrapper
			.findAll('button')
			.filter((button) => button.text().includes('Выше'))[1]!
			.trigger('click');
		expect(headers()[0]!.attributes('aria-expanded')).toBe('true');
		expect(wrapper.findAll('.target-title')[0]!.text()).toContain('/opt/second');
		await headers()[1]!.trigger('click');
		expect(headers().map((header) => header.attributes('aria-expanded'))).toEqual(['true', 'true']);
		await headers()[0]!.trigger('click');
		await headers()[0]!.trigger('click');
		expect(state.targets[0]!.deploy_path).toBe('/opt/second');
		await wrapper
			.findAll('button')
			.find((button) => button.text() === 'Удалить цель')!
			.trigger('click');
		expect(headers()[0]!.attributes('aria-expanded')).toBe('true');
		await wrapper
			.findAll('button')
			.find((button) => button.text().includes('Добавить цель SSH'))!
			.trigger('click');
		expect(headers().map((header) => header.attributes('aria-expanded'))).toEqual(['true', 'true']);
		expect(state.targets[1]!.artifact).toBe('myapp');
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
		const editors = wrapper.findAllComponents(DeployCommandsEditor);
		expect(editors[0]!.getComponent(ElInputNumber).props('modelValue')).toBe(300);
		const fields = editors[1]!.findAll('textarea');
		await fields[0]!.setValue('prepare-second\nprintf done');
		await fields[1]!.setValue('undo-second');
		editors[1]!.getComponent(ElInputNumber).vm.$emit('update:modelValue', 900);
		expect(state.targets[0]!.pre_start_command).toBeUndefined();
		expect(state.targets[1]).toMatchObject({ pre_start_command: 'prepare-second\nprintf done', rollback_command: 'undo-second', command_timeout_seconds: 900 });
		const moveUp = wrapper.findAll('button').filter((button) => button.text().includes('Выше'));
		await moveUp[1]!.trigger('click');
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
		await wrapper.find('button[aria-expanded]').trigger('click');
		await wrapper
			.findAll('button')
			.find((button) => button.text() === 'Добавить HAProxy')!
			.trigger('click');
		const sections = wrapper.findAll('.proxy-target');
		expect(sections).toHaveLength(2);
		const checkbox = sections[0]!.findAll('input[type="checkbox"]')[0]!;
		await checkbox.setValue(true);
		expect(state.targets[0]!.haproxy_targets!.map((proxy) => proxy.ignore_errors)).toEqual([true, false]);
		await sections[1]!.findAll('input')[3]!.setValue('second');
		expect(state.targets[0]!.haproxy_targets![1]!.server).toBe('second');
		await sections[0]!
			.findAll('button')
			.find((button) => button.text() === 'Удалить HAProxy')!
			.trigger('click');
		expect(state.targets[0]!.haproxy_targets).toHaveLength(1);
		expect(state.targets[0]!.haproxy_targets![0]!.server).toBe('second');
		wrapper.unmount();
	});
});
