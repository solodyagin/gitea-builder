<script setup lang="ts">
	// --- External ---
	import { computed, nextTick, ref, toRaw, useTemplateRef, watch } from 'vue';

	// --- Common ---
	import { normalizeHAProxyTargets } from '@/deployTargets';
	import { confirmation } from '@/confirmation';

	// --- Types ---
	import type { TreeInstance } from 'element-plus';
	import type { DeployTarget, DeployServer, HAProxyTarget } from '@/types';

	// --- Components ---
	import ServerOption from '@/components/ServerOption.vue';
	import DeployCommandsEditor from '@/components/DeployCommandsEditor.vue';
	import AppIcon from '@/components/AppIcon.vue';
	import HealthCheckEditor from '@/components/HealthCheckEditor.vue';

	const props = defineProps<{ servers: DeployServer[] }>();
	const targets = defineModel<DeployTarget[]>({ required: true });

	// Прежняя одиночная настройка редактируется и сохраняется как список.
	watch(
		() => targets.value.slice(),
		(items) => normalizeHAProxyTargets(items),
		{ immediate: true }
	);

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

	const selected = ref<number>();
	const confirmingRemoval = ref(false);
	const expandedKeys = ref<number[]>([]);
	const targetTree = useTemplateRef<TreeInstance>('targetTree');
	const serverById = computed(() => new Map(props.servers.map((s) => [s.id, s])));
	interface TreeItem {
		id: number;
		label: string;
		target: DeployTarget;
		proxy?: HAProxyTarget;
		children?: TreeItem[];
	}
	const tree = computed<TreeItem[]>(() =>
		targets.value.map((target, i) => ({
			id: targetKey(target),
			target,
			label: [`Цель ${i + 1}`, serverById.value.get(target.server_id)?.name || 'SSH-сервер не выбран', target.deploy_path].filter(Boolean).join(' · '),
			children: target.haproxy_targets?.map((proxy, j) => ({
				id: targetKey(proxy),
				target,
				proxy,
				label: [`HAProxy ${j + 1}`, serverById.value.get(proxy.server_id)?.name, [proxy.backend, proxy.server].filter(Boolean).join('/')].filter(Boolean).join(' · '),
			})),
		}))
	);
	// Element Plus раскрывает родителя выбранного HAProxy при замене данных дерева.
	// После обновления восстанавливаем явный выбор пользователя, включая свёрнутые ветви.
	watch(
		[tree, expandedKeys],
		async (_value, _oldValue, onCleanup) => {
			let cancelled = false;
			onCleanup(() => {
				cancelled = true;
			});
			await nextTick();
			if (cancelled) return;
			for (const item of tree.value) {
				const node = targetTree.value?.getNode(item.id);
				if (!node) continue;
				if (expandedKeys.value.includes(item.id)) node.expand();
				else node.collapse();
			}
		},
		{ flush: 'post' }
	);
	/** Сохраняет раскрытие ветви при обновлении подписей и перестановке целей. */
	function setExpanded(key: number, expanded: boolean) {
		if (expandedKeys.value.includes(key) === expanded) return;
		expandedKeys.value = expanded ? [...expandedKeys.value, key] : expandedKeys.value.filter((id) => id !== key);
	}
	const active = computed(() => tree.value.flatMap((n) => [n, ...(n.children ?? [])]).find((n) => n.id === selected.value) ?? tree.value[0]);
	const target = computed(() => active.value?.target);
	const proxy = computed(() => active.value?.proxy);
	const description = computed(() => serverById.value.get(proxy.value?.server_id ?? target.value?.server_id ?? 0)?.description);
	/** Согласует действия редактора с текущим узлом дерева, включая программный выбор. */
	function selectNode(node: TreeItem | null) {
		if (node) selected.value = node.id;
	}
	/** Делает строку под клавиатурным фокусом текущей целью действий и редактирования. */
	function handleTreeFocus(event: FocusEvent) {
		const item = event.target;
		if (!(item instanceof HTMLElement) || item.getAttribute('role') !== 'treeitem') return;
		const key = item.dataset.key;
		const node = tree.value.flatMap((node) => [node, ...(node.children ?? [])]).find((node) => String(node.id) === key);
		if (node) selectNode(node);
	}
	/** Активирует строку дерева с клавиатуры, включая раскрытие и сворачивание стрелками. */
	function handleTreeKey(event: KeyboardEvent) {
		const item = event.target;
		if (!(item instanceof HTMLElement) || item.getAttribute('role') !== 'treeitem') return;
		if (event.key === 'Enter' || event.key === ' ') {
			event.preventDefault();
			event.stopPropagation();
			item.click();
		} else if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
			event.preventDefault();
			event.stopPropagation();
			const expand = event.key === 'ArrowRight';
			const icon = item.querySelector<HTMLElement>(':scope > .el-tree-node__content > .el-tree-node__expand-icon:not(.is-leaf)');
			if (icon && expand !== (item.getAttribute('aria-expanded') === 'true')) icon.click();
		}
	}
	function addTarget() {
		const item: DeployTarget = { server_id: 0, artifact: 'myapp', deploy_path: '', service_name: '', rootless: false };
		targets.value.push(item);
		selected.value = targetKey(item);
	}
	function addProxy(item: DeployTarget) {
		const child: HAProxyTarget = { server_id: item.server_id, socket: '/run/haproxy/admin.sock', backend: '', server: '', wait_seconds: 0, ignore_errors: false };
		(item.haproxy_targets ??= []).push(child);
		selected.value = targetKey(child);
		setExpanded(targetKey(item), true);
	}
	function cloneNode(node: TreeItem) {
		if (node.proxy && node.target.haproxy_targets) {
			const siblings = node.target.haproxy_targets;
			const copy = { ...node.proxy };
			siblings.splice(siblings.indexOf(node.proxy) + 1, 0, copy);
			selected.value = targetKey(copy);
			setExpanded(targetKey(node.target), true);
		} else {
			const copy = structuredClone(toRaw(node.target));
			targets.value.splice(targets.value.indexOf(node.target) + 1, 0, copy);
			selected.value = targetKey(copy);
		}
	}
	/** Удаляет выбранную цель вместе с HAProxy либо отдельный прокси только после подтверждения. */
	async function removeNode(node: TreeItem) {
		if (confirmingRemoval.value) return;
		confirmingRemoval.value = true;
		try {
			await confirmation.confirm(
				node.proxy ? 'Удалить выбранный HAProxy из цели SSH?' : 'Удалить выбранную цель SSH вместе со всеми её HAProxy?',
				node.proxy ? 'Удаление HAProxy' : 'Удаление цели SSH',
				{ type: 'warning', confirmButtonText: 'Удалить', cancelButtonText: 'Отмена' }
			);
		} catch (reason) {
			if (reason === 'cancel' || reason === 'close') return;
			throw reason;
		} finally {
			confirmingRemoval.value = false;
		}
		if (!targets.value.includes(node.target)) return;
		if (node.proxy) {
			if (!node.target.haproxy_targets) return;
			const index = node.target.haproxy_targets.indexOf(node.proxy);
			if (index < 0) return;
			node.target.haproxy_targets.splice(index, 1);
			selected.value = targetKey(node.target);
		} else {
			const index = targets.value.indexOf(node.target);
			setExpanded(node.id, false);
			targets.value.splice(index, 1);
			const next = targets.value[index] ?? targets.value[index - 1];
			selected.value = next && targetKey(next);
		}
	}
	/** Перемещает выбранную SSH-цель на соседнюю позицию, сохраняя её выбор и вложенные настройки. */
	function moveTarget(direction: -1 | 1) {
		const node = active.value;
		if (!node || node.proxy) return;
		const index = targets.value.indexOf(node.target);
		const nextIndex = index + direction;
		if (index < 0 || nextIndex < 0 || nextIndex >= targets.value.length) return;
		targets.value.splice(index, 1);
		targets.value.splice(nextIndex, 0, node.target);
		selected.value = node.id;
	}
</script>
<template>
	<div class="target-editor">
		<ElTooltip content="Добавить цель SSH" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
			><ElButton native-type="button" @click="addTarget"><AppIcon name="plus" />Добавить цель SSH</ElButton></ElTooltip
		>
		<p v-if="!active" class="muted">Добавьте SSH-цель для последовательного деплоя.</p>
		<div v-else class="panels">
			<nav aria-label="Цели SSH">
				<ElTree
					ref="targetTree"
					@keydown.capture="handleTreeKey"
					@focusin="handleTreeFocus"
					:data="tree"
					node-key="id"
					:default-expanded-keys="expandedKeys"
					@node-expand="setExpanded($event.id, true)"
					@node-collapse="setExpanded($event.id, false)"
					highlight-current
					:current-node-key="active.id"
					:expand-on-click-node="false"
					aria-label="Цели SSH"
					@current-change="selectNode"
					@node-click="selectNode"
				>
					<template #default="{ data }">
						<span class="el-tree-node__label target-node">
							<AppIcon :name="data.proxy ? 'network' : 'server'" />
							<span>{{ data.label }}</span>
						</span>
					</template>
				</ElTree>
				<div class="actions">
					<ElTooltip content="Добавить HAProxy" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton @click="addProxy(active.target)"><AppIcon name="plus" /> Добавить HAProxy</ElButton></ElTooltip
					>
					<ElTooltip :content="`Клонировать ${proxy ? 'HAProxy' : 'цель'}`" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton @click="cloneNode(active)"><AppIcon name="copy" /> Клонировать {{ proxy ? 'HAProxy' : 'цель' }}</ElButton></ElTooltip
					>
					<div v-if="!proxy" class="target-order">
						<ElTooltip content="Переместить выбранную SSH-цель выше" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
							><ElButton native-type="button" :disabled="active.target === targets[0]" @click="moveTarget(-1)"><AppIcon name="up" /> Выше</ElButton></ElTooltip
						>
						<ElTooltip content="Переместить выбранную SSH-цель ниже" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
							><ElButton native-type="button" :disabled="active.target === targets[targets.length - 1]" @click="moveTarget(1)"><AppIcon name="down" /> Ниже</ElButton></ElTooltip
						>
					</div>
					<ElTooltip :content="`Удалить ${proxy ? 'HAProxy' : 'цель'}`" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton type="danger" text :disabled="confirmingRemoval" @click="removeNode(active)"
							><AppIcon name="trash" /> Удалить {{ proxy ? 'HAProxy' : 'цель' }}</ElButton
						></ElTooltip
					>
				</div>
			</nav>
			<section :key="active.id" :aria-label="active.label">
				<template v-if="proxy"
					><ElFormItem label="SSH-сервер HAProxy">
						<ElSelect v-model="proxy.server_id" :empty-values="[0, '', null, undefined]" placeholder="Выберите SSH-сервер">
							<ElOption v-for="s in servers" :key="s.id" :label="s.name" :value="s.id"><ServerOption :server="s" /></ElOption>
						</ElSelect>
						<p v-if="description" class="server-note muted">{{ description }}</p>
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
					<ElFormItem>
						<ElCheckbox v-model="proxy.ignore_errors">Игнорировать ошибки HAProxy</ElCheckbox>
					</ElFormItem>
					<p v-if="proxy.ignore_errors" class="muted">Ошибки этого прокси записываются как предупреждения и не прерывают деплой.</p>
					<p class="muted">
						На прокси нужны socat, sudo -n и admin socket HAProxy. После READY ожидается UP в HAProxy (до 60 секунд). Настройте check для проверки готовности приложения.
					</p> </template
				><template v-else-if="target"
					><ElFormItem label="SSH-сервер">
						<ElSelect v-model="target.server_id" :empty-values="[0, '', null, undefined]" placeholder="Выберите SSH-сервер">
							<ElOption v-for="s in servers" :key="s.id" :label="s.name" :value="s.id"><ServerOption :server="s" /></ElOption>
						</ElSelect>
						<p v-if="description" class="server-note muted">{{ description }}</p>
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
				</template>
			</section>
		</div>
	</div>
</template>
<style scoped lang="scss">
	.target-editor {
		container-type: inline-size;
	}
	.panels {
		display: grid;
		grid-template-columns: minmax(0, 2fr) minmax(0, 3fr);
		gap: 16px;
		margin-block: 16px;
	}
	nav,
	section {
		min-width: 0;
	}
	nav {
		border: 1px solid var(--border);
		border-radius: 6px;
		padding: 8px;
		align-self: start;
	}
	nav :deep(.el-tree-node__content) {
		height: auto;
		min-height: 32px;
	}
	nav :deep(.el-tree-node__label) {
		white-space: normal;
		overflow-wrap: anywhere;
	}
	.target-node {
		display: flex;
		align-items: baseline;
		gap: 8px;
		min-width: 0;
	}
	.target-node :deep(svg) {
		flex-shrink: 0;
	}
	.actions,
	.target-order {
		display: flex;
		gap: 4px;
	}
	.actions {
		flex-wrap: wrap;
		margin-top: 8px;
	}
	.actions .el-button {
		margin: 0;
	}
	.server-note {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	@container (max-width:699px) {
		.panels {
			grid-template-columns: minmax(0, 1fr);
		}
	}
</style>
