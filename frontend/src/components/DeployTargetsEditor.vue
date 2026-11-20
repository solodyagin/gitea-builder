<script setup lang="ts">
	import { ref, toRaw, watch } from 'vue';
	import { normalizeHAProxyTargets } from '@/deployTargets';
	import DeployCommandsEditor from '@/components/DeployCommandsEditor.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import type { DeployTarget, DeployServer, HAProxyTarget } from '@/types';
	import HealthCheckEditor from '@/components/HealthCheckEditor.vue';

	defineProps<{ servers: DeployServer[] }>();
	const targets = defineModel<DeployTarget[]>({ required: true });

	// Прежняя одиночная настройка редактируется и сохраняется как список.
	watch(() => targets.value.slice(), normalizeHAProxyTargets, { immediate: true });

	/** Добавляет независимые настройки нового прокси. */
	function addProxy(target: DeployTarget) {
		const proxy: HAProxyTarget = { server_id: target.server_id, socket: '/run/haproxy/admin.sock', backend: '', server: '', wait_seconds: 0 };
		(target.haproxy_targets ??= []).push(proxy);
	}

	/** Включает список прокси либо удаляет его настройки. */
	function toggleProxies(target: DeployTarget, enabled: boolean) {
		if (enabled) addProxy(target);
		else target.haproxy_targets = [];
	}

	const expanded = ref<number[]>([]);
	const identities = new WeakMap<object, number>();
	let nextIdentity = 0;

	/** Возвращает локальный ключ цели, сохраняющийся при перестановке записей. */
	function targetKey(target: object) {
		const raw = toRaw(target);
		let identity = identities.get(raw);
		if (identity === undefined) {
			identity = ++nextIdentity;
			identities.set(raw, identity);
		}
		return identity;
	}

	/** Добавляет и раскрывает новую цель, не меняя состояние остальных панелей. */
	function addTarget() {
		const target: DeployTarget = { server_id: 0, artifact: 'myapp', deploy_path: '', service_name: '', rootless: false };
		targets.value.push(target);
		expanded.value.push(targetKey(target));
	}

	/** Удаляет цель и её локальное состояние раскрытия. */
	function removeTarget(index: number, target: DeployTarget) {
		expanded.value = expanded.value.filter((key) => key !== targetKey(target));
		targets.value.splice(index, 1);
	}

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
		<ElCollapse v-model="expanded">
			<ElCollapseItem v-for="(target, index) in targets" :key="targetKey(target)" :name="targetKey(target)" class="deploy-target">
				<template #title>
					<span class="target-title"
						>Цель {{ index + 1 }} · {{ servers.find((server) => server.id === target.server_id)?.name || 'SSH-сервер не выбран'
						}}<template v-if="target.deploy_path"> · {{ target.deploy_path }}</template></span
					>
				</template>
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
					<ElCheckbox :model-value="!!target.haproxy_targets?.length" @update:model-value="toggleProxies(target, !!$event)"> Переключать HAProxy MAINT/READY </ElCheckbox>
				</ElFormItem>
				<template v-if="target.haproxy_targets?.length">
					<section v-for="(proxy, proxyIndex) in target.haproxy_targets" :key="targetKey(proxy)" class="proxy-target" :aria-label="`HAProxy ${proxyIndex + 1}`">
						<h4>HAProxy {{ proxyIndex + 1 }}</h4>
						<ElFormItem label="SSH-сервер HAProxy">
							<ElSelect v-model="proxy.server_id">
								<ElOption v-for="s in servers" :key="s.id" :label="s.name" :value="s.id" />
							</ElSelect>
						</ElFormItem>
						<ElFormItem label="Runtime API socket">
							<ElInput v-model="proxy.socket" />
						</ElFormItem>
						<ElRow :gutter="16">
							<ElCol :xs="24" :sm="12">
								<ElFormItem label="Backend">
									<ElInput v-model="proxy.backend" placeholder="myapp" />
								</ElFormItem>
							</ElCol>
							<ElCol :xs="24" :sm="12">
								<ElFormItem label="Server">
									<ElInput v-model="proxy.server" placeholder="myapp-3001" />
								</ElFormItem>
							</ElCol>
						</ElRow>
						<ElFormItem label="Пауза после MAINT, секунд">
							<ElInputNumber v-model="proxy.wait_seconds" :min="0" :max="300" />
						</ElFormItem>
						<ElButton native-type="button" type="danger" text @click="target.haproxy_targets.splice(proxyIndex, 1)">Удалить HAProxy</ElButton>
					</section>
					<ElButton native-type="button" @click="addProxy(target)">Добавить HAProxy</ElButton>
					<p class="muted">
						На прокси нужны socat, sudo -n и admin socket HAProxy. После READY ожидается UP в HAProxy (до 60 секунд). Настройте check для проверки готовности приложения; без check
						проверяется только systemd.
					</p>
				</template>
				<ElButton native-type="button" :disabled="index === 0" @click="moveUp(index)">↑ Выше</ElButton>
				<ElButton native-type="button" type="danger" text @click="removeTarget(index, target)">Удалить цель</ElButton>
			</ElCollapseItem>
		</ElCollapse>
		<ElFormItem>
			<ElButton native-type="button" @click="addTarget"> <AppIcon name="plus" />Добавить цель SSH </ElButton>
		</ElFormItem>
	</div>
</template>

<style scoped lang="scss">
	.proxy-target {
		border: 1px solid var(--border);
		border-radius: 6px;
		padding: 16px;
		margin-bottom: 16px;
	}
	.target-title {
		display: block;
		min-width: 0;
		padding: 8px 0;
		overflow-wrap: anywhere;
		line-height: 1.5;
	}
	.deploy-target :deep(.el-collapse-item__title) {
		min-width: 0;
	}
	.deploy-target :deep(.el-collapse-item__header) {
		height: auto;
		min-height: 48px;
	}
	.deploy-target :deep(.el-collapse-item__content) {
		padding: 16px 0;
	}
</style>
