<script setup lang="ts">
	// --- External ---
	import { ref, watch } from 'vue';
	import { useRouter } from 'vue-router';

	// --- Common ---
	import { confirmation } from '@/confirmation';
	import { http, errorText } from '@/api';

	// --- Types ---
	import type { Project, Release } from '@/types';

	// --- Stores and composables ---
	import { useAuthStore } from '@/stores/auth';
	import { useLive } from '@/composables/live';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	// Composables
	const router = useRouter();
	const auth = useAuthStore();

	// Props
	const props = defineProps<{ project: Project }>();

	// Refs
	const releases = ref<Release[]>([]);
	const error = ref('');
	const busy = ref(false);
	const cursor = ref('');
	const environment = ref('');

	// Consts & vars
	let generation = 0;

	const labels: Record<string, string> = {
		pending: 'Ожидает',
		deploying: 'Развёртывается',
		success: 'Успешно',
		failed: 'Ошибка',
		cancelled: 'Отменён',
		interrupted: 'Прерван',
		rolled_back: 'Восстановлена прежняя версия',
		rollback_failed: 'Ошибка восстановления',
	};

	/** Загружает историю видимого проекта и игнорирует ответы от предыдущего проекта. */
	async function load(more = false) {
		const current = ++generation;
		try {
			const { data } = await http.get(`/projects/${props.project.id}/releases`, {
				params: { cursor: more ? cursor.value : undefined, environment: environment.value || undefined },
			});
			if (current !== generation) return;
			releases.value = more ? [...releases.value, ...data.items] : data.items;
			cursor.value = data.next_cursor;
			error.value = '';
		} catch (e) {
			if (current === generation) error.value = errorText(e);
		}
	}

	/** После подтверждения ставит развёртывание сохранённого релиза в очередь и открывает задание. */
	async function rollback(release: Release) {
		busy.value = true;
		try {
			await confirmation.confirm(
				`Развернуть сохранённые артефакты релиза #${release.id} (${release.commit_sha.slice(0, 12)})? Службы проекта будут обновлены через очередь.`,
				'Откат релиза',
				{ type: 'warning', confirmButtonText: 'Развернуть', cancelButtonText: 'Отмена' }
			);
			const { data } = await http.post(`/releases/${release.id}/rollback`);
			await router.push(`/builds/${data.build_id}`);
		} catch (e) {
			if (e !== 'cancel' && e !== 'close') error.value = errorText(e);
		} finally {
			busy.value = false;
		}
	}

	/** Продвигает готовые артефакты staging в production после подтверждения назначения. */
	async function promote(release: Release) {
		busy.value = true;
		try {
			await confirmation.confirm(`Продвинуть релиз #${release.id} (${release.commit_sha.slice(0, 12)}) в production без пересборки?`, 'Продвижение в production', {
				type: 'warning',
				confirmButtonText: 'Продвинуть',
				cancelButtonText: 'Отмена',
			});
			const { data } = await http.post(`/releases/${release.id}/promote`);
			await router.push(`/builds/${data.build_id}`);
		} catch (e) {
			if (e !== 'cancel' && e !== 'close') error.value = errorText(e);
		} finally {
			busy.value = false;
		}
	}

	/** Закрепляет доступный релиз либо снимает закрепление, сохраняя защиту установленных версий на сервере. */
	async function pin(release: Release) {
		busy.value = true;
		try {
			await http.patch(`/releases/${release.id}`, { pinned: !release.pinned });
			await load();
		} catch (e) {
			error.value = errorText(e);
		} finally {
			busy.value = false;
		}
	}

	watch(
		() => props.project.id,
		() => {
			releases.value = [];
			cursor.value = '';
			void load();
		},
		{ immediate: true }
	);

	useLive(() => load());
</script>

<template>
	<section class="steps-panel release-history" aria-label="История релизов">
		<h2>Релизы SSH</h2>
		<ElFormItem label="Окружение релизов">
			<ElSelect v-model="environment" @change="load()">
				<ElOption label="Все окружения" value="" />
				<ElOption label="Staging" value="staging" />
				<ElOption label="Production" value="production" />
			</ElSelect>
		</ElFormItem>
		<ElAlert v-if="error" :title="error" type="error" :closable="false" />
		<p v-if="!releases.length && !error" class="muted">Релиз появится после запуска SSH-деплоя.</p>
		<div v-for="release in releases" :key="release.id" class="release-card">
			<p>
				<strong>Релиз #{{ release.id }}</strong> · {{ release.environment || 'Без окружения' }} · {{ labels[release.status] || release.status }} ·
				<code>{{ release.commit_sha.slice(0, 12) }}</code> ·
				<RouterLink :to="`/builds/${release.build_id}`">Задание #{{ release.build_id }}</RouterLink>
			</p>
			<p v-if="release.pinned" class="muted">Закреплён: артефакты защищены от очистки</p>
			<p v-if="release.artifacts_expired_at" class="muted">Артефакты удалены по политике хранения</p>
			<p v-if="release.source_release_id" class="muted">Артефакты релиза #{{ release.source_release_id }}, без пересборки</p>
			<ul>
				<li v-for="(target, index) in release.targets" :key="index">
					{{ target.host }}:{{ target.deploy_path }} · {{ target.service_name }} — {{ labels[target.status] || target.status }}
				</li>
			</ul>
			<details>
				<summary>Артефакты и SHA-256</summary>
				<ul>
					<li v-for="artifact in release.artifacts" :key="artifact.path">
						{{ artifact.path }} · {{ artifact.size }} байт · <code>{{ artifact.sha256 }}</code>
					</li>
				</ul>
			</details>
			<ElTooltip
				v-if="auth.canManage(project) && release.status === 'success' && !release.artifacts_expired_at"
				:content="release.pinned ? 'Снять закрепление' : 'Закрепить релиз'"
				:trigger="['hover', 'focus']"
				:trigger-keys="[]"
				:show-after="400"
				><ElButton :disabled="busy" @click="pin(release)"
					><AppIcon name="pin" />
					{{ release.pinned ? 'Снять закрепление' : 'Закрепить релиз' }}
				</ElButton></ElTooltip
			>
			<ElTooltip
				v-if="
					auth.canRun(project) &&
					(release.environment !== 'production' || auth.canManage(project)) &&
					!!project.environments === !!release.environment &&
					release.status === 'success' &&
					!release.artifacts_expired_at
				"
				content="Откатить к этому релизу"
				:trigger="['hover', 'focus']"
				:trigger-keys="[]"
				:show-after="400"
				><ElButton :disabled="busy" @click="rollback(release)"
					><AppIcon name="left" />
					Откатить к этому релизу
				</ElButton></ElTooltip
			>
			<ElTooltip
				v-if="auth.canManage(project) && project.environments && release.environment === 'staging' && release.status === 'success' && !release.artifacts_expired_at"
				content="Продвинуть в production"
				:trigger="['hover', 'focus']"
				:trigger-keys="[]"
				:show-after="400"
				><ElButton :disabled="busy" @click="promote(release)"
					><AppIcon name="up" />
					Продвинуть в production
				</ElButton></ElTooltip
			>
		</div>
		<ElTooltip v-if="cursor" content="Показать ещё" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
			><ElButton @click="load(true)"><AppIcon name="down" /> Показать ещё </ElButton></ElTooltip
		>
	</section>
</template>

<style scoped lang="scss">
	.release-history {
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.release-card {
		border: 1px solid var(--border);
		border-radius: 8px;
		padding: 16px;
		margin: 16px 0;
	}
	.release-card p:first-child {
		margin-top: 0;
	}
	.release-card details {
		margin: 12px 0;
	}
	.release-card summary {
		cursor: pointer;
	}
	.release-card li {
		margin: 6px 0;
	}
	.release-card .el-button {
		max-width: 100%;
		white-space: normal;
		height: auto;
		min-height: 32px;
	}
</style>
