<script setup lang="ts">
	// --- External ---
	import { onBeforeUnmount, onMounted, ref } from 'vue';
	import { useRoute } from 'vue-router';
	import { ElMessage } from 'element-plus';

	// --- Common ---
	import { errorText, http } from '@/api';

	// --- Types ---
	import type { NotificationDelivery, NotificationRule } from '@/types';

	// --- Stores and composables ---
	import { useUnsavedChanges } from '@/composables/unsavedChanges';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';

	const projectID = Number(useRoute().params.id);
	const project = ref({ id: projectID, name: '', has_environments: false });
	const enabled = ref(false);
	const authorized = ref(false);
	const channels = ref<string[]>([]);
	const rules = ref<NotificationRule[]>([]);
	const items = ref<NotificationDelivery[]>([]);
	const cursor = ref('');
	const busy = ref(true);
	const historyBusy = ref(false);
	const error = ref('');
	const testChannel = ref('');
	const testEnvironment = ref('');
	const controller = new AbortController();
	const { markSaved } = useUnsavedChanges(
		() => rules.value,
		() => authorized.value
	);
	let refreshTimer: ReturnType<typeof setInterval> | undefined;
	const events: Record<string, string> = {
		'build.failed': 'Ошибка сборки или деплоя',
		'build.recovered': 'Восстановление после ошибки',
		'build.succeeded': 'Любое успешное завершение',
		'release.promoted': 'Успешное продвижение в production',
		'release.rolled_back': 'Успешный откат production',
		'notification.test': 'Тестовая отправка',
	};
	const statuses: Record<string, string> = { pending: 'В очереди', delivered: 'Доставлено', failed: 'Не доставлено', cancelled: 'Отменено' };
	const errors: Record<string, string> = {
		http_error: 'Получатель вернул ошибку HTTP',
		smtp_error: 'Ошибка SMTP или защищённого соединения',
		network_error: 'Сетевая ошибка или тайм-аут',
		channel_unavailable: 'Канал отключён, изменён или недоступен проекту',
		rule_disabled: 'Подписка удалена, отключена или изменена',
		invalid_payload: 'Повреждённые данные уведомления',
		configuration_error: 'Ошибка настройки канала',
	};

	/** Показывает время в часовом поясе браузера. */
	function date(value: string) {
		return new Date(value).toLocaleString();
	}

	/** Загружает страницу истории; в фоне обновляет состояния только первой страницы. */
	async function loadHistory(more = false) {
		if (historyBusy.value) return;
		historyBusy.value = true;
		try {
			const { data } = await http.get<{ items: NotificationDelivery[]; next_cursor: string }>(`/projects/${projectID}/notifications/deliveries`, {
				params: { cursor: more ? cursor.value : undefined },
				signal: controller.signal,
			});
			items.value = more ? [...items.value, ...data.items] : data.items;
			cursor.value = data.next_cursor;
		} catch (failure) {
			if (!controller.signal.aborted) error.value = errorText(failure);
		} finally {
			historyBusy.value = false;
		}
	}

	/** Загружает доступные владельцу каналы и правила без адресов получателей или секретов. */
	async function load() {
		try {
			const { data } = await http.get(`/projects/${projectID}/notifications`, { signal: controller.signal });
			project.value = data.project;
			authorized.value = true;
			enabled.value = data.enabled;
			channels.value = data.channels;
			rules.value = data.rules;
			markSaved();
			testChannel.value = data.channels[0] || '';
			testEnvironment.value = data.project.has_environments ? 'staging' : '';
			await loadHistory();
		} catch (failure) {
			if (!controller.signal.aborted) error.value = errorText(failure);
		} finally {
			busy.value = false;
		}
	}

	/** Добавляет подписку на ошибки и восстановление для первого свободного канала/окружения. */
	function addRule() {
		for (const environment of project.value.has_environments ? ['staging', 'production'] : ['']) {
			for (const channel of channels.value) {
				if (!rules.value.some((rule) => rule.environment === environment && rule.channel === channel)) {
					rules.value.push({ environment, channel, enabled: true, events: ['build.failed', 'build.recovered'] });
					return;
				}
			}
		}
		ElMessage.info('Для каждого канала и окружения уже есть правило');
	}

	/** Сохраняет только правила; сервер повторно проверяет права, события и доступность каналов. */
	async function save() {
		busy.value = true;
		error.value = '';
		try {
			await http.put(`/projects/${projectID}/notifications`, {
				rules: rules.value.map(({ environment, channel, enabled, events }) => ({ environment, channel, enabled, events })),
			});
			markSaved();
			ElMessage.success('Правила уведомлений сохранены');
		} catch (failure) {
			error.value = errorText(failure);
		} finally {
			busy.value = false;
		}
	}

	/** Ставит безопасный подписанный тест в очередь; факт доставки отображается в истории. */
	async function sendTest() {
		busy.value = true;
		error.value = '';
		try {
			await http.post(`/projects/${projectID}/notifications/test`, { channel: testChannel.value, environment: testEnvironment.value });
			ElMessage.success('Тест поставлен в очередь');
			await loadHistory();
		} catch (failure) {
			error.value = errorText(failure);
		} finally {
			busy.value = false;
		}
	}

	onMounted(() => {
		void load();
		// Обновляем ожидающие доставки без фоновых запросов после ухода со страницы или при просмотре старой истории.
		refreshTimer = setInterval(() => {
			if (items.value.length <= 50 && items.value.some((delivery) => delivery.status === 'pending')) void loadHistory();
		}, 3000);
	});
	onBeforeUnmount(() => {
		controller.abort();
		clearInterval(refreshTimer);
	});
</script>

<template>
	<section class="page notifications-page">
		<div class="page-title">
			<div>
				<h1>Уведомления</h1>
				<p class="muted">{{ project.name || `Проект #${projectID}` }} · Email / Webhook</p>
			</div>
		</div>
		<ElAlert v-if="error" :title="error" type="error" :closable="false" />
		<template v-if="authorized">
			<ElAlert v-if="!enabled && !busy" title="Уведомления выключены на сервере. Администратор может настроить почтовые или webhook-каналы." type="info" :closable="false" />
			<ElAlert v-if="enabled && !channels.length" title="Для этого проекта нет разрешённых каналов. Обратитесь к администратору." type="info" :closable="false" />
			<p class="muted">По умолчанию подписка сообщает об ошибке и восстановлении. Успех, восстановление и продвижение одного задания объединяются в одну доставку на канал.</p>
			<div v-for="(rule, index) in rules" :key="index" class="notification-rule">
				<div class="rule-controls">
					<ElSwitch v-model="rule.enabled" :disabled="busy" :aria-label="`Правило ${index + 1} включено`" />
					<ElSelect v-model="rule.channel" :disabled="busy" aria-label="Канал правила" placeholder="Канал">
						<ElOption v-for="channel in channels" :key="channel" :label="channel" :value="channel" />
					</ElSelect>
					<ElTag v-if="!project.has_environments">Без окружения</ElTag>
					<ElSelect v-else v-model="rule.environment" :disabled="busy" aria-label="Окружение правила">
						<ElOption label="staging" value="staging" /><ElOption label="production" value="production" />
					</ElSelect>
					<ElTooltip content="Удалить правило" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton type="danger" text :disabled="busy" @click="rules.splice(index, 1)"><AppIcon name="trash" /> Удалить правило</ElButton></ElTooltip
					>
				</div>
				<ElCheckboxGroup v-model="rule.events" :disabled="busy">
					<ElCheckbox v-for="(label, event) in events" v-show="event !== 'notification.test'" :key="event" :value="event">{{ label }}</ElCheckbox>
				</ElCheckboxGroup>
			</div>
			<div class="rule-controls">
				<ElTooltip content="Добавить правило" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton :disabled="busy || !channels.length || rules.length >= 20" @click="addRule"><AppIcon name="plus" /> Добавить правило</ElButton></ElTooltip
				>
				<ElTooltip content="Сохранить правила" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton type="primary" :loading="busy" @click="save"><AppIcon name="save" /> Сохранить правила</ElButton></ElTooltip
				>
			</div>
			<h2>Проверка канала</h2>
			<div class="rule-controls">
				<ElSelect v-model="testChannel" :disabled="busy" aria-label="Канал теста" placeholder="Канал"
					><ElOption v-for="channel in channels" :key="channel" :label="channel" :value="channel"
				/></ElSelect>
				<ElTag v-if="!project.has_environments">Без окружения</ElTag>
				<ElSelect v-else v-model="testEnvironment" :disabled="busy" aria-label="Окружение теста">
					<ElOption label="staging" value="staging" /><ElOption label="production" value="production" />
				</ElSelect>
				<ElTooltip content="Отправить тест" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton :disabled="busy || !enabled || !testChannel" @click="sendTest"><AppIcon name="send" /> Отправить тест</ElButton></ElTooltip
				>
			</div>
			<h2>История доставки</h2>
			<p class="muted">Раскройте строку, чтобы увидеть попытки. Адреса получателей, подписи и тела ответов не отображаются.</p>
			<ElTooltip content="Обновить историю" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton :loading="historyBusy" @click="loadHistory()"><AppIcon name="refresh" /> Обновить историю</ElButton></ElTooltip
			>
			<div class="history-table">
				<ElTable :data="items" row-key="id" empty-text="Уведомлений пока нет">
					<ElTableColumn type="expand">
						<template #default="{ row }">
							<div class="attempts">
								<p>
									<code>{{ row.id }}</code>
								</p>
								<p v-if="row.error_kind">{{ errors[row.error_kind] || row.error_kind }}</p>
								<p v-if="row.status === 'pending' && row.attempt_count">Следующая попытка: {{ date(row.next_attempt_at) }}</p>
								<p v-if="!row.attempts.length">Попыток ещё не было.</p>
								<p v-for="attempt in row.attempts" :key="attempt.id">
									№{{ attempt.number }} · {{ date(attempt.created_at) }} · {{ attempt.status_code ? `HTTP ${attempt.status_code}` : 'Без HTTP-кода' }} ·
									{{ attempt.duration_ms }} мс ·
									{{ errors[attempt.error_kind] || 'Успешно' }}
								</p>
							</div>
						</template>
					</ElTableColumn>
					<ElTableColumn label="Время" min-width="165"
						><template #default="{ row }">{{ date(row.created_at) }}</template></ElTableColumn
					>
					<ElTableColumn label="Событие" min-width="220"
						><template #default="{ row }">{{ events[row.event] || row.event }}</template></ElTableColumn
					>
					<ElTableColumn prop="channel" label="Канал" min-width="110" />
					<ElTableColumn label="Окружение" min-width="110"
						><template #default="{ row }">{{ row.environment || '—' }}</template></ElTableColumn
					>
					<ElTableColumn label="Результат" min-width="140"
						><template #default="{ row }"
							><ElTag :type="row.status === 'delivered' ? 'success' : row.status === 'failed' ? 'danger' : 'info'">{{ statuses[row.status] }}</ElTag></template
						></ElTableColumn
					>
					<ElTableColumn prop="attempt_count" label="Попытки" width="110" />
					<ElTableColumn label="Задание" width="100"
						><template #default="{ row }"
							><RouterLink v-if="row.build_id" :to="`/builds/${row.build_id}`">#{{ row.build_id }}</RouterLink
							><span v-else>—</span></template
						></ElTableColumn
					>
				</ElTable>
			</div>
			<ElTooltip v-if="cursor" content="Загрузить ещё" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton :loading="historyBusy" @click="loadHistory(true)"><AppIcon name="down" /> Загрузить ещё</ElButton></ElTooltip
			>
		</template>
	</section>
</template>

<style scoped lang="scss">
	.notification-rule {
		border: 1px solid var(--el-border-color);
		border-radius: 10px;
		padding: 16px;
		margin: 16px 0;
	}
	.rule-controls {
		display: flex;
		flex-wrap: wrap;
		gap: 12px;
		align-items: center;
		margin: 16px 0;
	}
	.rule-controls :deep(.el-select) {
		width: 210px;
		max-width: 100%;
	}
	.notification-rule :deep(.el-checkbox) {
		height: auto;
		white-space: normal;
		margin-block: 8px;
	}
	.history-table {
		overflow-x: auto;
		margin-block: 16px;
	}
	.history-table :deep(.el-table) {
		min-width: 1000px;
	}
	.attempts {
		padding: 12px 20px;
		overflow-wrap: anywhere;
	}
</style>
