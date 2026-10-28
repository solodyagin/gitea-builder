<script setup lang="ts">
	import { onMounted, ref } from 'vue';
	import { ElMessage } from 'element-plus';
	import { http, errorText } from '../api';
	import { useAuthStore } from '../stores/auth';
	import AppIcon from '../components/AppIcon.vue';
	import type { User } from '../types';

	const auth = useAuthStore();
	const users = ref<User[]>([]);
	const dialog = ref(false);
	const busy = ref(false);
	const error = ref('');
	const deletingUser = ref<User>();
	const transferOwnerId = ref<number>();
	const deleting = ref(false);
	const deleteError = ref('');
	/** Создаёт начальные значения формы пользователя с ролью наблюдателя. */
	const defaults = () => ({
		id: 0,
		username: '',
		zitadel_subject: '',
		password: '',
		role: 'viewer' as User['role'],
		can_create_projects: false,
		can_stop_shared_builds: false,
		can_cancel_shared_tasks: false,
	});
	const form = ref(defaults());

	/** Загружает список пользователей для администратора. */
	async function load() {
		try {
			users.value = (await http.get('/users')).data.items;
		} catch (e) {
			error.value = errorText(e);
		}
	}

	/** Открывает форму создания или редактирования пользователя. */
	function edit(u?: User) {
		form.value = { ...defaults(), ...u };
		error.value = '';
		dialog.value = true;
	}

	/** Сохраняет пользователя и повторно запрашивает вход при изменении собственной учётной записи. */
	async function save() {
		busy.value = true;
		try {
			const { id, ...data } = form.value;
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

	onMounted(load);
</script>

<template>
	<section class="page">
		<div class="page-title">
			<div>
				<div class="eyebrow">WORKSPACE / ДОСТУП</div>
				<h1>Пользователи</h1>
				<p class="muted">Назначайте права отдельно для каждого пользователя.</p>
			</div>
			<ElButton
				type="primary"
				@click="edit()"
				>Добавить пользователя</ElButton
			>
		</div>
		<ElAlert
			v-if="error && !dialog"
			:title="error"
			type="error"
		/>
		<ElTable
			:data="users"
			style="width: 100%"
		>
			<ElTableColumn
				prop="username"
				label="Пользователь"
				min-width="150"
			>
				<template #default="{ row }">
					<span :title="row.role === 'admin' ? 'Администратор' : 'Пользователь'">
						<AppIcon :name="row.role === 'admin' ? 'admin' : 'user'" />
					</span>
					{{ row.username }}
				</template>
			</ElTableColumn>
			<ElTableColumn
				label="Права"
				min-width="350"
				><template #default="{ row }">
					<span v-if="row.role === 'admin'">Администратор — полный доступ</span>
					<span v-else-if="row.role === 'operator'">Оператор (прежняя роль): запуск и отмена общих сборок</span>
					<span v-else>Просмотр общих проектов</span>
					<div
						v-if="row.role !== 'admin'"
						class="muted"
					>
						<span v-if="row.can_create_projects">Свои проекты · </span><span v-if="row.can_stop_shared_builds">Остановка сборок · </span
						><span v-if="row.can_cancel_shared_tasks">Отмена задач в очереди</span>
					</div>
				</template></ElTableColumn
			>
			<!-- @vue-generic {User} -->
			<ElTableColumn
				label=""
				width="250"
				><template #default="{ row }">
					<ElButton @click="edit(row)">Изменить</ElButton>
					<ElButton
						type="danger"
						:disabled="row.id === auth.user?.id"
						@click="confirmDelete(row)"
						>Удалить</ElButton
					>
				</template></ElTableColumn
			>
		</ElTable>
	</section>
	<ElDialog
		:model-value="!!deletingUser"
		title="Удаление пользователя"
		width="min(600px, 95vw)"
		:close-on-click-modal="!deleting"
		:close-on-press-escape="!deleting"
		:show-close="!deleting"
		@update:model-value="!deleting && (deletingUser = undefined)"
	>
		<form
			class="project-form"
			@submit.prevent="removeUser"
		>
			<p>Удалить пользователя «{{ deletingUser?.username }}»? Его доступ будет отозван, все сессии завершатся.</p>
			<p class="muted">
				Если у пользователя есть личные проекты, выберите нового владельца. Проекты, история сборок, настройки и артефакты сохранятся. Учётная запись в Zitadel не удаляется.
			</p>
			<ElAlert
				v-if="deleteError"
				:title="deleteError"
				type="error"
				:closable="false"
			/>
			<label
				>Новый владелец проектов
				<ElSelect
					v-model="transferOwnerId"
					aria-label="Новый владелец проектов"
					placeholder="Выберите пользователя"
					clearable
					:disabled="deleting"
					@change="deleteError = ''"
				>
					<ElOption
						v-for="user in users.filter((candidate) => candidate.id !== deletingUser?.id)"
						:key="user.id"
						:label="user.username"
						:value="user.id"
					/>
				</ElSelect>
			</label>
			<div>
				<ElButton
					:disabled="deleting"
					@click="deletingUser = undefined"
					>Отмена</ElButton
				>
				<ElButton
					native-type="submit"
					type="danger"
					:loading="deleting"
					>Удалить пользователя</ElButton
				>
			</div>
		</form>
	</ElDialog>
	<ElDialog
		v-model="dialog"
		:title="form.id ? 'Права пользователя' : 'Новый пользователь'"
		width="600px"
	>
		<ElAlert
			v-if="error"
			:title="error"
			type="error"
		/>
		<form
			class="project-form"
			@submit.prevent="save"
		>
			<label
				>Имя пользователя<ElInput
					v-model="form.username"
					:disabled="!!form.id"
					required
					maxlength="100"
			/></label>
			<label
				>{{ form.id ? 'Новый пароль (пусто — оставить прежний)' : 'Пароль (не менее 12 символов)'
				}}<ElInput
					v-model="form.password"
					type="password"
					show-password
					:required="!form.id && !form.zitadel_subject"
					autocomplete="new-password"
			/></label>
			<label
				>Zitadel User ID (subject)<ElInput
					v-model="form.zitadel_subject"
					maxlength="255"
					autocomplete="off"
			/></label>
			<p class="muted">Точный User ID из Zitadel, а не email. Пустое поле отключает привязку. Для новой учётной записи с Zitadel локальный пароль необязателен.</p>
			<ElCheckbox
				:model-value="form.role === 'admin'"
				@update:model-value="form.role = $event ? 'admin' : 'viewer'"
				>Администратор</ElCheckbox
			>
			<p
				v-if="form.role === 'admin'"
				class="muted"
			>
				Полный доступ ко всем проектам, сборкам и управлению пользователями.
			</p>
			<template v-else>
				<p>Просмотр хода сборок общих проектов доступен всегда. Дополнительные права можно сочетать.</p>
				<ElAlert
					v-if="form.role === 'operator'"
					title="Сохранена прежняя роль оператора. Чтобы перейти к отдельным правам, нажмите кнопку ниже."
					type="info"
				/>
				<ElButton
					v-if="form.role === 'operator'"
					@click="form.role = 'viewer'"
					>Перейти к отдельным правам</ElButton
				>
				<ElCheckbox v-model="form.can_create_projects">Создавать свои проекты</ElCheckbox>
				<ElCheckbox v-model="form.can_stop_shared_builds">Останавливать выполняемые сборки общих проектов</ElCheckbox>
				<ElCheckbox v-model="form.can_cancel_shared_tasks">Отменять задачи в очереди общих проектов</ElCheckbox>
			</template>
			<p
				v-if="form.id"
				class="muted"
			>
				После сохранения пользователь должен войти заново. Последнего администратора нельзя лишить прав администратора.
			</p>
			<ElButton
				native-type="submit"
				type="primary"
				:loading="busy"
				>Сохранить пользователя</ElButton
			>
		</form>
	</ElDialog>
</template>
