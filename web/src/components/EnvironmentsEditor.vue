<script setup lang="ts">
	import type { DeployServer, DeployTarget, EnvironmentConfig, Environments } from '../types';
	import DeployTargetsEditor from './DeployTargetsEditor.vue';
	import HealthCheckEditor from './HealthCheckEditor.vue';
	const props = defineProps<{ servers: DeployServer[]; initialTargets: DeployTarget[] }>();
	const environments = defineModel<Environments | null>({ required: true });
	const names = ['staging', 'production'] as const;
	/** Включает отдельные планы; прежние назначения можно использовать в staging, production настраивается явно. */
	function toggle(enabled: boolean | string | number) {
		if (!enabled) {
			environments.value = null;
			return;
		}
		const config = (): EnvironmentConfig => ({ deploy_targets: [], health_check: null, auto_rollback: false });
		const staging = config();
		staging.deploy_targets = JSON.parse(JSON.stringify(props.initialTargets));
		environments.value = { staging, production: config() };
	}
</script>
<template>
	<div class="environment-editor">
		<ElCheckbox
			:model-value="!!environments"
			@update:model-value="toggle"
			>Разделить staging и production</ElCheckbox
		>
		<template v-if="environments">
			<p class="muted">
				Сборки развёртываются в staging. В production владелец проекта или администратор продвигает готовый успешный релиз без пересборки. Для каждого окружения добавьте хотя бы
				одну цель SSH.
			</p>
			<section
				v-for="name in names"
				:key="name"
				:aria-label="`Настройки ${name}`"
			>
				<h3>{{ name === 'staging' ? 'Staging' : 'Production' }}</h3>
				<ElCheckbox v-model="environments[name].auto_rollback">Автоматически восстановить текущую цель SSH при ошибке</ElCheckbox>
				<HealthCheckEditor v-model="environments[name].health_check" />
				<DeployTargetsEditor
					v-model="environments[name].deploy_targets"
					:servers="servers"
				/>
			</section>
		</template>
	</div>
</template>

<style scoped>
	.environment-editor,
	.environment-editor section {
		display: grid;
		gap: 12px;
	}
	.environment-editor :deep(.el-checkbox) {
		height: auto;
		max-width: 100%;
		white-space: normal;
		align-items: flex-start;
	}
	.environment-editor :deep(.el-checkbox__label) {
		white-space: normal;
		overflow-wrap: anywhere;
		line-height: 1.5;
	}
	.environment-editor :deep(.el-checkbox__input) {
		margin-top: 3px;
	}
</style>
