<script setup lang="ts">
	import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
	import { EditorState } from '@codemirror/state';
	import { EditorView, keymap } from '@codemirror/view';
	import { defaultKeymap, history, historyKeymap } from '@codemirror/commands';
	import { HighlightStyle, StreamLanguage, syntaxHighlighting } from '@codemirror/language';
	import { shell } from '@codemirror/legacy-modes/mode/shell';
	import { tags } from '@lezer/highlight';

	const props = defineProps<{ modelValue: string }>();
	const emit = defineEmits<{ 'update:modelValue': [value: string] }>();
	const container = ref<HTMLElement>();
	let editor: EditorView | undefined;
	const highlighting = HighlightStyle.define([
		{ tag: tags.keyword, class: 'bash-keyword' },
		{ tag: [tags.string, tags.special(tags.string)], class: 'bash-string' },
		{ tag: tags.comment, class: 'bash-comment' },
		{ tag: [tags.number, tags.bool], class: 'bash-number' },
		{ tag: [tags.variableName, tags.special(tags.variableName)], class: 'bash-variable' },
		{ tag: [tags.function(tags.variableName), tags.standard(tags.variableName)], class: 'bash-command' },
		{ tag: tags.operator, class: 'bash-operator' },
	]);

	onMounted(() => {
		editor = new EditorView({
			parent: container.value,
			state: EditorState.create({
				doc: props.modelValue,
				extensions: [
					StreamLanguage.define(shell),
					syntaxHighlighting(highlighting),
					history(),
					keymap.of([...defaultKeymap, ...historyKeymap]),
					EditorView.lineWrapping,
					EditorView.contentAttributes.of({ 'aria-label': 'Команда сборки', 'aria-multiline': 'true', spellcheck: 'false' }),
					// Внешняя загрузка формы не должна повторно отправлять то же значение родителю.
					EditorView.updateListener.of((update) => {
						if (!update.docChanged) return;
						const value = update.state.doc.toString();
						if (value !== props.modelValue) emit('update:modelValue', value);
					}),
				],
			}),
		});
	});

	watch(
		() => props.modelValue,
		(value) => {
			if (!editor || editor.state.doc.toString() === value) return;
			editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: value } });
		}
	);

	onBeforeUnmount(() => editor?.destroy());
</script>

<template>
	<div ref="container" class="build-command-editor" />
</template>

<style scoped lang="scss">
	.build-command-editor {
		width: 100%;
		min-width: 0;
		--bash-keyword: #853ac2;
		--bash-string: #237343;
		--bash-comment: #667085;
		--bash-number: #a14e0c;
		--bash-variable: #a33157;
		--bash-command: #175da6;
		--bash-operator: #685524;
	}

	html.dark .build-command-editor {
		--bash-keyword: #d4a1ff;
		--bash-string: #91d6a3;
		--bash-comment: #a0aec0;
		--bash-number: #ffc38a;
		--bash-variable: #ffa3c2;
		--bash-command: #8cc5ff;
		--bash-operator: #e3cf91;
	}

	.build-command-editor :deep(.cm-editor) {
		overflow: hidden;
		border: 1px solid var(--el-border-color);
		border-radius: var(--el-border-radius-base);
		background: var(--surface);
		color: var(--text);
	}

	.build-command-editor :deep(.cm-editor.cm-focused) {
		outline: 2px solid var(--el-color-primary);
		outline-offset: -1px;
	}

	.build-command-editor :deep(.cm-scroller) {
		max-height: 496px;
		overflow: auto;
		font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
		font-size: 14px;
		line-height: 24px;
	}

	.build-command-editor :deep(.cm-content) {
		min-height: 208px;
		padding: 8px 0;
		caret-color: var(--text);
	}

	.build-command-editor :deep(.cm-line) {
		padding: 0 12px;
	}

	.build-command-editor :deep(.bash-keyword) {
		color: var(--bash-keyword);
	}
	.build-command-editor :deep(.bash-string) {
		color: var(--bash-string);
	}
	.build-command-editor :deep(.bash-comment) {
		color: var(--bash-comment);
	}
	.build-command-editor :deep(.bash-number) {
		color: var(--bash-number);
	}
	.build-command-editor :deep(.bash-variable) {
		color: var(--bash-variable);
	}
	.build-command-editor :deep(.bash-command) {
		color: var(--bash-command);
	}
	.build-command-editor :deep(.bash-operator) {
		color: var(--bash-operator);
	}
</style>
