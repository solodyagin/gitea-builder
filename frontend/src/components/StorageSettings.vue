<script setup lang="ts">
	// --- External ---
	import { onMounted, ref } from 'vue';

	// --- Common ---
	import { confirmation } from '@/confirmation';
	import { http, errorText } from '@/api';

	// --- Types ---
	import type { StorageReport } from '@/types';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	const report = ref<StorageReport>();
	const busy = ref(false);
	const error = ref('');

	/** Форматирует объём для отчёта без раскрытия локальных путей хранения. */
	function size(bytes: number) {
		const units = ['Б', 'КиБ', 'МиБ', 'ГиБ', 'ТиБ'];
		let value = bytes;
		let unitIndex = 0;
		while (value >= 1024 && unitIndex < units.length - 1) {
			value /= 1024;
			unitIndex++;
		}
		return `${value.toLocaleString('ru-RU', { maximumFractionDigits: 1 })} ${units[unitIndex]}`;
	}

	/** Обновляет безопасный предпросмотр; не изменяет файлы. */
	async function preview() {
		busy.value = true;
		try {
			report.value = (await http.get('/storage')).data;
			error.value = '';
		} catch (e) {
			error.value = errorText(e);
		} finally {
			busy.value = false;
		}
	}

	/** Запускает очистку после подтверждения показанного объёма; сервер повторно проверяет защиту релизов. */
	async function cleanup() {
		if (!report.value) return;
		busy.value = true;
		try {
			await confirmation.confirm(
				`Удалить старые файлы по политике хранения? Предпросмотр: ${report.value.artifact_sets} комплектов артефактов, ${report.value.log_sets} комплектов логов, около ${size(report.value.reclaimable_bytes)}. Защита релизов будет проверена повторно.`,
				'Очистка хранилища',
				{ type: 'warning', confirmButtonText: 'Очистить', cancelButtonText: 'Отмена' }
			);
			report.value = (await http.post('/storage/cleanup', { dry_run: false })).data;
			error.value = '';
		} catch (e) {
			if (e !== 'cancel' && e !== 'close') error.value = errorText(e);
		} finally {
			busy.value = false;
		}
	}

	onMounted(preview);
</script>

<template>
	<div class="settings-card storage-settings">
		<h2>Хранение и место на диске</h2>
		<ElAlert v-if="error" :title="error" type="error" :closable="false" />
		<template v-if="report">
			<ElAlert
				v-if="report.usage.low_disk || report.usage.over_limit"
				title="Достигнут лимит хранения или мало свободного места. Защищённые версии не удаляются автоматически."
				type="warning"
				:closable="false"
			/>
			<p>Артефакты: {{ size(report.usage.artifacts_bytes) }} · Логи: {{ size(report.usage.logs_bytes) }} · Копии восстановления: {{ size(report.usage.backup_bytes) }}</p>
			<p v-for="disk in report.usage.disks" :key="disk.device">Свободно на диске: {{ size(disk.free_bytes) }} из {{ size(disk.total_bytes) }}</p>
			<p>Защищено комплектов артефактов: {{ report.usage.protected_artifacts }}. Текущие и закреплённые релизы, активные задания и ожидающие откаты сохраняются.</p>
			<p class="muted">
				Автоочистка: {{ report.policy.enabled ? 'включена' : 'выключена' }}. Срок артефактов:
				{{ report.policy.artifact_days ? report.policy.artifact_days + ' дн.' : 'без срока' }}; логов:
				{{ report.policy.log_days ? report.policy.log_days + ' дн.' : 'без срока' }} Сохраняется не менее {{ report.policy.keep_artifacts }} последних комплектов каждого проекта.
				Политика задаётся в config.yaml, раздел retention.
			</p>
			<p class="muted">
				Общий мягкий предел: {{ report.policy.max_bytes ? size(report.policy.max_bytes) : 'не задан' }}. Минимум свободного места:
				{{ report.policy.min_free_bytes ? size(report.policy.min_free_bytes) : 'не задан' }}.
			</p>
			<p v-if="report.dry_run">
				Можно удалить: {{ report.artifact_sets }} комплектов артефактов и {{ report.log_sets }} комплектов логов, около {{ size(report.reclaimable_bytes) }}.
			</p>
			<p v-else>Удалено: {{ report.artifact_sets }} комплектов артефактов и {{ report.log_sets }} комплектов логов, около {{ size(report.freed_bytes) }}.</p>
			<ElAlert v-if="report.last_error" title="Последняя очистка завершилась с ошибкой. Проверьте доступ к хранилищу и повторите предпросмотр." type="warning" :closable="false" />
			<p class="muted">Копии неудачного восстановления не очищаются автоматически. История сборок и релизов остаётся в БД.</p>
		</template>
		<ElTooltip content="Предпросмотр очистки" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
			><ElButton :disabled="busy" @click="preview"><AppIcon name="search" /> Предпросмотр очистки</ElButton></ElTooltip
		>
		<ElTooltip v-if="report?.dry_run" content="Выполнить очистку" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
			><ElButton :disabled="busy || (!report.artifact_sets && !report.log_sets)" @click="cleanup"><AppIcon name="broom" /> Выполнить очистку</ElButton></ElTooltip
		>
	</div>
</template>

<style scoped lang="scss">
	.storage-settings {
		overflow-wrap: anywhere;
	}
	.storage-settings .el-alert {
		margin: 12px 0;
	}
	.storage-settings > .el-button {
		margin-top: 12px;
	}
</style>
