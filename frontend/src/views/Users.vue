<script setup lang="ts">
	// --- External ---
	import { onBeforeUnmount, onMounted, ref } from 'vue';
	import { ElMessage } from 'element-plus';

	// --- Common ---
	import { http, errorText } from '@/api';

	// --- Types ---
	import type { User } from '@/types';

	// --- Stores and composables ---
	import { useWorkspaceActivation } from '@/composables/workspaceActivation';
	import { useAuthStore } from '@/stores/auth';
	import { useUnsavedChanges } from '@/composables/unsavedChanges';

	// --- Components ---
	import PageLayout from '@/components/PageLayout.vue';
	import AppIcon from '@/components/AppIcon.vue';

	const auth = useAuthStore();

	const users = ref<User[]>([]);
	const dialog = ref(false);
	const busy = ref(false);
	const error = ref('');
	const deletingUser = ref<User>();
	const transferOwnerId = ref<number>();
	const deleting = ref(false);
	const deleteError = ref('');

	let loadController: AbortController | undefined;
	onBeforeUnmount(() => loadController?.abort());

	/** Создаёт начальные значения формы пользователя с ролью наблюдателя. */
	const defaults = () => ({
		id: 0,
		username: '',
		zitadel_subject: '',
		password: '',
		role: 'viewer' as User['role'],
	});
	const form = ref(defaults());
	const mode = ref<'local' | 'zitadel' | 'link' | 'convert'>('local');
	const { beforeClose } = useUnsavedChanges(
		() => ({ form: form.value, mode: mode.value }),
		() => dialog.value
	);

	/** Загружает список пользователей для администратора. */
	async function load() {
		loadController?.abort();
		loadController = new AbortController();
		const { signal } = loadController;
		try {
			const response = await http.get('/users', { signal });
			if (!signal.aborted) {
				users.value = response.data.items;
				error.value = '';
			}
		} catch (failure) {
			if (!signal.aborted) error.value = errorText(failure);
		}
	}

	/** Открывает форму создания или редактирования пользователя. */
	function edit(u?: User) {
		form.value = { ...defaults(), ...u };
		mode.value = u?.zitadel_subject ? 'zitadel' : 'local';
		error.value = '';
		dialog.value = true;
	}

	/** Переключает форму на привязку; локальный пароль будет удалён после сохранения. */
	function beginLink() {
		mode.value = 'link';
		form.value.password = '';
	}

	/** Готовит преобразование в локального пользователя с новым паролем и явно выбранными правами. */
	function beginConversion() {
		mode.value = 'convert';
		form.value.zitadel_subject = '';
		form.value.password = '';
		form.value.role = 'viewer';
	}

	/** Сохраняет пользователя и повторно запрашивает вход при изменении собственной учётной записи. */
	async function save() {
		busy.value = true;
		try {
			const { id, ...values } = form.value;
			const data = mode.value === 'zitadel' || mode.value === 'link' ? { username: values.username, zitadel_subject: values.zitadel_subject } : values;
			if (id) await http.patch(`/users/${id}`, data);
			else await http.post('/users', data);
			dialog.value = false;
			if (id === auth.user?.id) {
				// The successful update has already revoked this session.
				await auth.logout().catch(() => {});
				location.assign('/login');
				return;
			}
			await load();
			ElMessage.success('Пользователь сохранён');
		} catch (e) {
			error.value = errorText(e);
		} finally {
			busy.value = false;
		}
	}

	/** Открывает подтверждение удаления без заранее выбранного преемника. */
	function confirmDelete(user: User) {
		deletingUser.value = user;
		transferOwnerId.value = undefined;
		deleteError.value = '';
	}

	/** Удаляет пользователя и передаёт проекты; при отказе сохраняет диалог для исправления выбора. */
	async function removeUser() {
		if (!deletingUser.value || deleting.value) return;
		deleting.value = true;
		deleteError.value = '';
		try {
			await http.delete(`/users/${deletingUser.value.id}`, {
				data: transferOwnerId.value ? { transfer_owner_id: transferOwnerId.value } : undefined,
			});
			deletingUser.value = undefined;
			await load();
			ElMessage.success('Пользователь удалён');
		} catch (e) {
			deleteError.value = errorText(e);
		} finally {
			deleting.value = false;
		}
	}

	useWorkspaceActivation(load);
	onMounted(load);
</script>

<template>
	<PageLayout>
		<template #header>
			<div class="page-title">
				<div>
					<div class="eyebrow">WORKSPACE / ДОСТУП</div>
					<h1>Пользователи</h1>
					<p class="muted">Назначайте права отдельно для каждого пользователя.</p>
				</div>
				<ElTooltip content="Добавить пользователя" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton type="primary" @click="edit()"><AppIcon name="plus" /> Добавить пользователя</ElButton></ElTooltip
				>
			</div>
		</template>

		<ElAlert v-if="error && !dialog" :title="error" type="error" />

		<ElTable :data="users" style="width: 100%">
			<ElTableColumn prop="username" label="Пользователь" min-width="150">
				<template #default="{ row }">
					<span :title="row.role === 'admin' ? 'Администратор' : 'Пользователь'">
						<AppIcon :name="row.role === 'admin' ? 'admin' : 'user'" />
					</span>
					{{ row.username }}
				</template>
			</ElTableColumn>
			<ElTableColumn label="Вход" width="130"
				><template #default="{ row }">{{ row.zitadel_subject ? 'Zitadel' : 'Локальный' }}</template></ElTableColumn
			>
			<ElTableColumn label="Права" min-width="350">
				<template #default="{ row }">
					<span v-if="row.role === 'admin'">Администратор — полный доступ</span>
					<span v-else-if="row.role === 'developer'">Разработчик — свои проекты и управление общими сборками</span>
					<span v-else>Наблюдатель — просмотр общих проектов</span>
				</template>
			</ElTableColumn>
			<!-- @vue-generic {User} -->
			<ElTableColumn label="Действия" width="140">
				<template #default="{ row }">
					<ElTooltip content="Изменить" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton aria-label="Изменить" @click="edit(row)"><AppIcon name="edit" /></ElButton
					></ElTooltip>
					<ElTooltip content="Удалить" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton aria-label="Удалить" type="danger" :disabled="row.id === auth.user?.id" @click="confirmDelete(row)"><AppIcon name="trash" /></ElButton
					></ElTooltip>
				</template>
			</ElTableColumn>
		</ElTable>
	</PageLayout>

	<ElDialog
		:model-value="!!deletingUser"
		title="Удаление пользователя"
		width="min(600px, 95vw)"
		:close-on-click-modal="!deleting"
		:close-on-press-escape="!deleting"
		:show-close="!deleting"
		@update:model-value="!deleting && (deletingUser = undefined)"
	>
		<ElForm label-position="top" class="project-form" @submit.prevent="removeUser">
			<p>Удалить пользователя «{{ deletingUser?.username }}»? Его доступ будет отозван, все сессии завершатся.</p>
			<p class="muted">
				Если у пользователя есть личные проекты, выберите нового владельца. Проекты, история сборок, настройки и артефакты сохранятся. Учётная запись в Zitadel не удаляется.
			</p>
			<ElAlert v-if="deleteError" :title="deleteError" type="error" :closable="false" />
			<ElFormItem label="Новый владелец проектов">
				<ElSelect v-model="transferOwnerId" aria-label="Новый владелец проектов" placeholder="Выберите пользователя" clearable :disabled="deleting" @change="deleteError = ''">
					<ElOption v-for="user in users.filter((candidate) => candidate.id !== deletingUser?.id)" :key="user.id" :label="user.username" :value="user.id" />
				</ElSelect>
			</ElFormItem>
			<div>
				<ElTooltip content="Отменить удаление пользователя" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton :disabled="deleting" @click="deletingUser = undefined"><AppIcon name="close" /> Отмена</ElButton></ElTooltip
				>
				<ElTooltip content="Удалить пользователя" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton native-type="submit" type="danger" :loading="deleting"><AppIcon name="trash" /> Удалить пользователя</ElButton></ElTooltip
				>
			</div>
		</ElForm>
	</ElDialog>

	<ElDialog :before-close="beforeClose" v-model="dialog" :title="form.id ? 'Права пользователя' : 'Новый пользователь'" width="600px">
		<ElAlert v-if="error" :title="error" type="error" />
		<ElForm label-position="top" class="project-form" @submit.prevent="save">
			<ElFormItem label="Имя пользователя"><ElInput v-model="form.username" :disabled="!!form.id" required maxlength="100" /></ElFormItem>
			<ElFormItem
				v-if="mode === 'local' || mode === 'convert'"
				:label="form.id && mode !== 'convert' ? 'Новый пароль (пусто — оставить прежний)' : 'Пароль (не менее 12 символов)'"
			>
				<ElInput v-model="form.password" type="password" show-password :required="!form.id || mode === 'convert'" autocomplete="new-password" />
			</ElFormItem>

			<ElTooltip v-if="mode === 'local'" content="Привязать к Zitadel" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton @click="beginLink"><AppIcon name="plug" /> Привязать к Zitadel</ElButton></ElTooltip
			>
			<ElTooltip v-if="mode === 'zitadel'" content="Преобразовать в локального" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
				><ElButton @click="beginConversion"><AppIcon name="user" /> Преобразовать в локального</ElButton></ElTooltip
			>
			<ElAlert
				v-if="mode === 'link'"
				title="После сохранения вход возможен только через Zitadel. Локальный пароль будет удалён, права загрузятся при следующем входе."
				type="info"
				:closable="false"
			/>
			<ElAlert
				v-if="mode === 'convert'"
				title="Задайте новый локальный пароль и права. Прежняя идентичность Zitadel не сможет автоматически создать новую запись."
				type="info"
				:closable="false"
			/>
			<ElAlert v-if="mode === 'zitadel'" title="Вход и права управляются Zitadel. Права обновляются при каждом входе." type="info" :closable="false" />
			<ElFormItem v-if="mode === 'link' || mode === 'zitadel'" label="Zitadel User ID (subject)">
				<ElInput v-model="form.zitadel_subject" :disabled="mode === 'zitadel'" :required="mode === 'link'" maxlength="255" autocomplete="off" />
				<p class="muted">Точный User ID из Zitadel, а не email. Привязка заменяет локальный вход. Для отвязки используйте преобразование в локального пользователя.</p>
			</ElFormItem>

			<ElFormItem label="Роль" for="user-role">
				<ElSelect id="user-role" v-model="form.role" :disabled="mode === 'zitadel' || mode === 'link'">
					<ElOption label="Наблюдатель (viewer)" value="viewer" />
					<ElOption label="Разработчик (developer)" value="developer" />
					<ElOption label="Администратор (admin)" value="admin" />
				</ElSelect>
				<p class="muted">
					{{
						form.role === 'admin'
							? 'Полный доступ и администрирование системы.'
							: form.role === 'developer'
								? 'Создание своих проектов, запуск, повтор, остановка общих сборок и отмена задач. Production — только владельцу и администратору.'
								: 'Просмотр общих проектов, сборок, логов и артефактов.'
					}}
				</p>
			</ElFormItem>
			<p v-if="form.id" class="muted">После сохранения пользователь должен войти заново. Последнего локального администратора нельзя удалить, понизить или привязать к Zitadel.</p>

			<div>
				<ElTooltip content="Сохранить пользователя" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton native-type="submit" type="primary" :loading="busy"><AppIcon name="save" /> Сохранить пользователя</ElButton></ElTooltip
				>
			</div>
		</ElForm>
	</ElDialog>
</template>
