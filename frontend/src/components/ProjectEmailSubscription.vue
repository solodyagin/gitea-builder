<script setup lang="ts">
	import { onMounted, onBeforeUnmount, ref } from 'vue';
	import { ElMessage } from 'element-plus';
	import { http, errorText } from '@/api';
	import { useUnsavedChanges } from '@/composables/unsavedChanges';
	import EmailFilters from '@/components/EmailFilters.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import type { PersonalNotificationSubscription } from '@/types';
	const props = defineProps<{ projectId: number }>();
	const emit = defineEmits<{ loaded: [project: { name: string }, canManage: boolean] }>();
	const rule = ref<PersonalNotificationSubscription>({ mode: 'inherit', events: ['build.failed', 'build.recovered'], environments: ['', 'staging', 'production'] });
	const loaded = ref(false),
		busy = ref(false),
		error = ref('');
	const controller = new AbortController();
	const { markSaved } = useUnsavedChanges(
		() => rule.value,
		() => loaded.value
	);
	/** Загружает собственное правило независимо от прав управления webhook. */
	async function load() {
		busy.value = true;
		error.value = '';
		try {
			const { data } = await http.get<{ subscription: PersonalNotificationSubscription; project: { name: string }; can_manage: boolean }>(
				`/projects/${props.projectId}/email-subscription`,
				{ signal: controller.signal }
			);
			rule.value = data.subscription;
			loaded.value = true;
			markSaved();
			emit('loaded', data.project, data.can_manage);
		} catch (failure) {
			if (!controller.signal.aborted) error.value = errorText(failure);
		} finally {
			busy.value = false;
		}
	}
	/** Сохраняет исключение только для текущего пользователя. */
	async function save() {
		busy.value = true;
		error.value = '';
		try {
			await http.put(`/projects/${props.projectId}/email-subscription`, rule.value, { signal: controller.signal });
			markSaved();
			ElMessage.success('Личная подписка сохранена');
		} catch (failure) {
			if (!controller.signal.aborted) error.value = errorText(failure);
		} finally {
			busy.value = false;
		}
	}
	onMounted(load);
	onBeforeUnmount(() => controller.abort());
</script>
<template>
	<div class="project-email">
		<h2>Мои письма</h2>
		<ElAlert v-if="error" :title="error" type="error" :closable="false" />
		<p v-if="busy && !loaded" role="status">Загрузка настроек…</p>
		<ElTooltip v-if="error && !loaded" content="Повторить загрузку подписки" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
			><ElButton :disabled="busy" @click="load"><AppIcon name="refresh" /> Повторить загрузку</ElButton></ElTooltip
		>
		<ElForm v-if="loaded" label-position="top" @submit.prevent="save">
			<ElFormItem label="Подписка на этот проект"
				><ElSelect v-model="rule.mode" :disabled="busy"
					><ElOption label="Использовать общую подписку" value="inherit" /><ElOption label="Отдельные настройки проекта" value="custom" /><ElOption
						label="Не получать письма об этом проекте"
						value="off" /></ElSelect
			></ElFormItem>
			<EmailFilters v-if="rule.mode === 'custom'" v-model:events="rule.events" v-model:environments="rule.environments" :disabled="busy" />
			<p class="muted">Отдельные настройки заменяют общие. Общий выключатель «Разрешить мне письма» действует и для этого проекта.</p>
			<ElTooltip content="Сохранить мою подписку" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton native-type="submit" type="primary" :disabled="busy || !rule.events.length || !rule.environments.length"
					><AppIcon name="save" /> Сохранить мою подписку</ElButton
				></ElTooltip
			>
		</ElForm>
		<RouterLink to="/settings">Мой email и общие настройки писем</RouterLink>
	</div>
</template>
<style scoped lang="scss">
	.project-email {
		padding-block: 16px;
		max-width: 760px;
	}
	.el-select {
		width: 100%;
	}
</style>
