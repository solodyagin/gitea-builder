<script setup lang="ts">
	import type { HealthCheck } from '../types';
	const check = defineModel<HealthCheck | null | undefined>();
</script>

<template>
	<div>
		<ElCheckbox
			:model-value="!!check"
			@update:model-value="check = $event ? { url: '', expected_status: 200, timeout_seconds: 30, successes: 2 } : null"
			>Проверять HTTP-готовность приложения</ElCheckbox
		>
		<template v-if="check">
			<label
				>URL проверки (запрос с сервера Builder)<ElInput
					v-model="check.url"
					placeholder="http://app.internal:3001/health"
			/></label>
			<div class="form-row">
				<label
					>Ожидаемый HTTP-код<ElInputNumber
						v-model="check.expected_status"
						:min="200"
						:max="599"
				/></label>
				<label
					>Таймаут, секунд<ElInputNumber
						v-model="check.timeout_seconds"
						:min="1"
						:max="300"
				/></label>
				<label
					>Успехов подряд<ElInputNumber
						v-model="check.successes"
						:min="1"
						:max="10"
				/></label>
			</div>
		</template>
	</div>
</template>
