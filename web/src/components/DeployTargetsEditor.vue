<script setup lang="ts">
	import AppIcon from './AppIcon.vue';
	import type { DeployTarget, DeployServer } from '../types';
	import HealthCheckEditor from './HealthCheckEditor.vue';
	defineProps<{ servers: DeployServer[] }>();
	const targets = defineModel<DeployTarget[]>({ required: true });
</script>
<template>
	<div>
		<div
			v-for="(target, index) in targets"
			:key="index"
			class="deploy-target"
		>
			<h4>Цель {{ index + 1 }}</h4>
			<label
				>SSH-сервер<ElSelect v-model="target.server_id">
					<ElOption
						v-for="s in servers"
						:key="s.id"
						:label="s.name"
						:value="s.id"
					/> </ElSelect
			></label>
			<div class="form-row">
				<label
					>Артефакт (относительно /artifacts)<ElInput
						v-model="target.artifact"
						placeholder="myapp"
				/></label>
				<label
					>Полный путь файла на сервере<ElInput
						v-model="target.deploy_path"
						placeholder="/opt/myapp-3001"
				/></label>
			</div>
			<label
				>Systemd-служба<ElInput
					v-model="target.service_name"
					placeholder="myapp@3001.service"
			/></label>
			<HealthCheckEditor v-model="target.health_check" />
			<ElCheckbox v-model="target.rootless">Использовать systemctl --user</ElCheckbox>
			<ElCheckbox
				:model-value="!!target.haproxy"
				@update:model-value="target.haproxy = $event ? { server_id: target.server_id, socket: '/run/haproxy/admin.sock', backend: '', server: '', wait_seconds: 0 } : undefined"
				>Переключать HAProxy MAINT/READY</ElCheckbox
			>
			<template v-if="target.haproxy">
				<label
					>SSH-сервер HAProxy<ElSelect v-model="target.haproxy.server_id">
						<ElOption
							v-for="s in servers"
							:key="s.id"
							:label="s.name"
							:value="s.id"
						/> </ElSelect
				></label>
				<label>Runtime API socket<ElInput v-model="target.haproxy.socket" /></label>
				<div class="form-row">
					<label
						>Backend<ElInput
							v-model="target.haproxy.backend"
							placeholder="myapp"
					/></label>
					<label
						>Server<ElInput
							v-model="target.haproxy.server"
							placeholder="myapp-3001"
					/></label>
				</div>
				<label
					>Пауза после MAINT, секунд<ElInputNumber
						v-model="target.haproxy.wait_seconds"
						:min="0"
						:max="300"
				/></label>
				<p class="muted">
					На прокси нужны socat, sudo -n и admin socket HAProxy. После READY ожидается UP в HAProxy (до 60 секунд). Настройте check для проверки готовности приложения; без check
					проверяется только systemd.
				</p>
			</template>
			<ElButton
				:disabled="index === 0"
				@click="[targets[index - 1], targets[index]] = [target, targets[index - 1]]"
				>↑ Выше</ElButton
			>
			<ElButton
				type="danger"
				text
				@click="targets.splice(index, 1)"
				>Удалить цель</ElButton
			>
		</div>
		<ElButton @click="targets.push({ server_id: 0, artifact: 'myapp', deploy_path: '', service_name: '', rootless: false })"><AppIcon name="plus" /> Добавить цель SSH</ElButton>
	</div>
</template>
<style scoped>
	.deploy-target label {
		margin: 0;
	}
	.deploy-target h4 {
		margin: 0;
	}
	.deploy-target > .el-button {
		margin: 0;
	}

	.deploy-target {
		border: 1px solid var(--el-border-color);
		border-radius: 8px;
		padding: 16px;
		margin: 16px 0;
		display: grid;
		gap: 12px;
	}
</style>
