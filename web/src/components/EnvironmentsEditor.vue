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
		<ElFormItem>
			<ElCheckbox
				:model-value="!!environments"
				@update:model-value="toggle"
				>Разделить staging и production</ElCheckbox
			>
		</ElFormItem>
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
				<ElFormItem>
					<ElCheckbox v-model="environments[name].auto_rollback">Автоматически восстановить текущую цель SSH при ошибке</ElCheckbox>
				</ElFormItem>
				<HealthCheckEditor v-model="environments[name].health_check" />
				<DeployTargetsEditor
					v-model="environments[name].deploy_targets"
					:servers="servers"
				/>
			</section>
		</template>
	</div>
</template>
