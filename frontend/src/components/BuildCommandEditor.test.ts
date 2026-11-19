import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import { EditorView } from '@codemirror/view';
import BuildCommandEditor from './BuildCommandEditor.vue';

describe('build command editor', () => {
	it('loads a command and synchronizes external changes without emitting them', async () => {
		const wrapper = mount(BuildCommandEditor, { props: { modelValue: 'echo "$GIT_BRANCH"' } });
		const editor = EditorView.findFromDOM(wrapper.get('.cm-editor').element as HTMLElement)!;
		expect(editor.state.doc.toString()).toBe('echo "$GIT_BRANCH"');
		await wrapper.setProps({ modelValue: '# сборка\nmake all\n' });
		expect(editor.state.doc.toString()).toBe('# сборка\nmake all\n');
		expect(wrapper.emitted('update:modelValue')).toBeUndefined();
		wrapper.unmount();
	});

	it('emits edited text including whitespace and accepts the same value back', async () => {
		const wrapper = mount(BuildCommandEditor, { props: { modelValue: '' } });
		const editor = EditorView.findFromDOM(wrapper.get('.cm-editor').element as HTMLElement)!;
		const command = '# сборка\n  echo "$GIT_BRANCH"\n\tmake all\n\n';
		editor.dispatch({ changes: { from: 0, insert: command } });
		expect(wrapper.emitted('update:modelValue')).toEqual([[command]]);
		await wrapper.setProps({ modelValue: command });
		expect(wrapper.emitted('update:modelValue')).toHaveLength(1);
		expect(editor.state.doc.toString()).toBe(command);
		wrapper.unmount();
	});
});
