<script setup lang="ts">
	import DeployCommandsEditor from '@/components/DeployCommandsEditor.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import type { DeployTarget, DeployServer } from '@/types';
	import HealthCheckEditor from '@/components/HealthCheckEditor.vue';

	defineProps<{ servers: DeployServer[] }>();
	const targets = defineModel<DeployTarget[]>({ required: true });

	/** Поднимает существующую цель на одну позицию, сохраняя обе записи. */
	function moveUp(index: number) {
		const target = targets.value[index];
		const previous = targets.value[index - 1];
		if (target && previous) {
			targets.value[index - 1] = target;
			targets.value[index] = previous;
		}
	}
</script>

<template>
	<div>
		<div v-for="(target, index) in targets" :key="index" class="deploy-target">
			<h4>Цель {{ index + 1 }}</h4>
			<ElFormItem label="SSH-сервер">
				<ElSelect v-model="target.server_id">
					<ElOption v-for="s in servers" :key="s.id" :label="s.name" :value="s.id" />
				</ElSelect>
			</ElFormItem>
			<ElRow :gutter="16">
				<ElCol :xs="24" :sm="12">
					<ElFormItem label="Артефакт (относительно /artifacts)">
						<ElInput v-model="target.artifact" placeholder="myapp" />
					</ElFormItem>
				</ElCol>
				<ElCol :xs="24" :sm="12">
					<ElFormItem label="Полный путь файла на сервере">
						<ElInput v-model="target.deploy_path" placeholder="/opt/myapp-3001" />
					</ElFormItem>
				</ElCol>
			</ElRow>
			<ElFormItem label="Systemd-служба">
				<ElInput v-model="target.service_name" placeholder="myapp@3001.service" />
			</ElFormItem>
			<DeployCommandsEditor
				v-model:pre-start-command="target.pre_start_command"
				v-model:rollback-command="target.rollback_command"
				v-model:command-timeout-seconds="target.command_timeout_seconds"
			/>
			<HealthCheckEditor v-model="target.health_check" />
			<ElFormItem>
				<ElCheckbox v-model="target.rootless">Использовать systemctl --user</ElCheckbox>
			</ElFormItem>
			<ElFormItem>
				<ElCheckbox
					:model-value="!!target.haproxy"
					@update:model-value="target.haproxy = $event ? { server_id: target.server_id, socket: '/run/haproxy/admin.sock', backend: '', server: '', wait_seconds: 0 } : undefined"
				>
					Переключать HAProxy MAINT/READY
				</ElCheckbox>
			</ElFormItem>
			<template v-if="target.haproxy">
				<ElFormItem label="SSH-сервер HAProxy">
					<ElSelect v-model="target.haproxy.server_id">
						<ElOption v-for="s in servers" :key="s.id" :label="s.name" :value="s.id" />
					</ElSelect>
				</ElFormItem>
				<ElFormItem label="Runtime API socket">
					<ElInput v-model="target.haproxy.socket" />
				</ElFormItem>
				<ElRow :gutter="16">
					<ElCol :xs="24" :sm="12">
						<ElFormItem label="Backend">
							<ElInput v-model="target.haproxy.backend" placeholder="myapp" />
						</ElFormItem>
					</ElCol>
					<ElCol :xs="24" :sm="12">
						<ElFormItem label="Server">
							<ElInput v-model="target.haproxy.server" placeholder="myapp-3001" />
						</ElFormItem>
					</ElCol>
				</ElRow>
				<ElFormItem label="Пауза после MAINT, секунд">
					<ElInputNumber v-model="target.haproxy.wait_seconds" :min="0" :max="300" />
				</ElFormItem>
				<p class="muted">
					На прокси нужны socat, sudo -n и admin socket HAProxy. После READY ожидается UP в HAProxy (до 60 секунд). Настройте check для проверки готовности приложения; без check
					проверяется только systemd.
				</p>
			</template>
			<ElButton native-type="button" :disabled="index === 0" @click="moveUp(index)">↑ Выше</ElButton>
			<ElButton native-type="button" type="danger" text @click="targets.splice(index, 1)">Удалить цель</ElButton>
		</div>
		<ElFormItem>
			<ElButton native-type="button" @click="targets.push({ server_id: 0, artifact: 'myapp', deploy_path: '', service_name: '', rootless: false })">
				<AppIcon name="plus" />Добавить цель SSH
			</ElButton>
		</ElFormItem>
	</div>
</template>

<style scoped lang="scss">
	.deploy-target h4 {
		margin: 0 0 18px;
	}
	.deploy-target > .el-button {
		margin: 0;
	}

	.deploy-target {
		border: 1px solid var(--el-border-color);
		border-radius: 8px;
		padding: 16px;
		margin: 16px 0;
	}
</style>
