<script setup lang="ts">
	import { computed, onBeforeUnmount, ref, onMounted } from 'vue';
	import { useRoute } from 'vue-router';
	import { http, errorText } from '@/api';
	import AppIcon from '@/components/AppIcon.vue';
	const route = useRoute();
	const confirm = computed(() => route.path === '/email/confirm');
	// Токен хранится только в памяти страницы; удаляем фрагмент из истории до любых действий пользователя.
	const token = ref('');
	const busy = ref(false),
		done = ref(false),
		error = ref('');
	let controller = new AbortController();
	/** Читает повторно открытую ссылку без перезагрузки документа и убирает токен из истории. */
	function receiveToken() {
		const received = new URLSearchParams(window.location.hash.slice(1)).get('token');
		if (!received) return;
		controller.abort();
		controller = new AbortController();
		busy.value = false;
		token.value = received;
		done.value = false;
		error.value = '';
		window.history.replaceState(window.history.state, '', window.location.pathname);
	}
	receiveToken();
	onMounted(() => window.addEventListener('hashchange', receiveToken));
	/** Только явное нажатие подтверждает адрес или отключает выбранную область уведомлений. */
	async function submit(scope?: 'project' | 'all') {
		if (busy.value) return;
		const operation = controller;
		busy.value = true;
		error.value = '';
		try {
			await http.post(confirm.value ? '/email/confirm' : '/email/unsubscribe', { token: token.value, scope }, { signal: operation.signal });
			if (!operation.signal.aborted) done.value = true;
		} catch (failure) {
			if (!operation.signal.aborted) error.value = errorText(failure);
		} finally {
			if (controller === operation) busy.value = false;
		}
	}
	onBeforeUnmount(() => {
		controller.abort();
		window.removeEventListener('hashchange', receiveToken);
	});
</script>
<template>
	<main class="email-action">
		<h1>{{ confirm ? 'Подтверждение email' : 'Отписка от писем' }}</h1>
		<ElAlert v-if="error" :title="error" type="error" :closable="false" />
		<ElAlert
			v-if="done"
			:title="confirm ? 'Email подтверждён. Настройки подписок сохранены.' : 'Почтовые уведомления отключены. Остальные настройки сохранены.'"
			type="success"
			:closable="false"
		/>
		<template v-else-if="token">
			<p>
				{{
					confirm
						? 'Подтвердите использование этого адреса для уведомлений Gitea Builder. Это действие не включает ранее отключённые письма.'
						: 'Выберите, какие письма отключить для своего аккаунта. Открытие этой страницы ничего не меняет.'
				}}
			</p>
			<div class="actions">
				<ElTooltip v-if="confirm" content="Подтвердить адрес" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><ElButton type="primary" :loading="busy" @click="submit()"><AppIcon name="save" /> Подтвердить адрес</ElButton></ElTooltip
				>
				<template v-else>
					<ElTooltip content="Отключить письма об этом проекте" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton :disabled="busy" @click="submit('project')">Только этот проект</ElButton></ElTooltip
					>
					<ElTooltip content="Отключить все мои письма" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
						><ElButton type="danger" :disabled="busy" @click="submit('all')">Все уведомления</ElButton></ElTooltip
					>
				</template>
			</div>
		</template>
		<ElAlert v-else title="В ссылке нет токена. Запросите новое письмо в настройках профиля." type="warning" :closable="false" />
		<p><RouterLink to="/settings">Открыть настройки Gitea Builder</RouterLink></p>
	</main>
</template>
<style scoped lang="scss">
	.email-action {
		max-width: 680px;
		padding: 24px;
		margin: 40px auto;
		overflow-wrap: anywhere;
	}
	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: 12px;
	}
</style>
