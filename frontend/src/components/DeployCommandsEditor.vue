<script setup lang="ts">
	import { computed } from 'vue';

	const prepare = defineModel<string>('preStartCommand', { default: '' });
	const rollback = defineModel<string>('rollbackCommand', { default: '' });
	const timeout = defineModel<number>('commandTimeoutSeconds', { default: 300 });
	const displayedTimeout = computed({
		get: () => timeout.value || 300,
		set: (value: number) => {
			timeout.value = value;
		},
	});
</script>

<template>
	<ElFormItem label="Команды перед запуском службы">
		<ElInput v-model="prepare" type="textarea" :rows="3" placeholder="./app prepare" />
	</ElFormItem>
	<ElFormItem label="Команды при откате">
		<ElInput v-model="rollback" type="textarea" :rows="3" placeholder="./app undo-prepare" />
	</ElFormItem>
	<ElFormItem label="Таймаут команд">
		<ElInputNumber v-model="displayedTimeout" :min="1" :max="3600" :precision="0" :value-on-clear="300" />
		<span class="muted">секунд на каждый скрипт</span>
	</ElFormItem>
	<p class="muted">
		Необязательные Bash-скрипты задаются парой и требуют автоматического восстановления. Выполняются по SSH от пользователя цели в каталоге деплоя (для назначения-файла — в
		родительском каталоге). Команды при откате должны учитывать частичное выполнение подготовки.
	</p>
</template>
