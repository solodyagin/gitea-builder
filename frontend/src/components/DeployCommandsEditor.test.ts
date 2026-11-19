import { describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { defineComponent, reactive } from 'vue';
import { ElInputNumber } from 'element-plus';
import DeployCommandsEditor from '@/components/DeployCommandsEditor.vue';
import DeployTargetsEditor from '@/components/DeployTargetsEditor.vue';
import type { DeployTarget } from '@/types';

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
});
