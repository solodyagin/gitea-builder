<script setup lang="ts">
	import type { HealthCheck } from '../types';
	const check = defineModel<HealthCheck | null | undefined>();
</script>

<template>
	<div>
		<ElFormItem>
			<ElCheckbox
				:model-value="!!check"
				@update:model-value="check = $event ? { url: '', expected_status: 200, timeout_seconds: 30, successes: 2 } : null"
				>Проверять HTTP-готовность приложения</ElCheckbox
			>
		</ElFormItem>
		<template v-if="check">
			<ElFormItem label="URL проверки (запрос с сервера Builder)">
				<ElInput
					v-model="check!.url"
					placeholder="http://app.internal:3001/health"
				/>
			</ElFormItem>
			<ElRow :gutter="16">
				<ElCol
					:xs="24"
					:sm="8"
				>
					<ElFormItem label="Ожидаемый HTTP-код">
						<ElInputNumber
							v-model="check!.expected_status"
							:min="200"
							:max="599"
						/>
					</ElFormItem>
				</ElCol>
				<ElCol
					:xs="24"
					:sm="8"
				>
					<ElFormItem label="Таймаут, секунд">
						<ElInputNumber
							v-model="check!.timeout_seconds"
							:min="1"
							:max="300"
						/>
					</ElFormItem>
				</ElCol>
				<ElCol
					:xs="24"
					:sm="8"
				>
					<ElFormItem label="Успехов подряд">
						<ElInputNumber
							v-model="check!.successes"
							:min="1"
							:max="10"
						/>
					</ElFormItem>
				</ElCol>
			</ElRow>
		</template>
	</div>
</template>
