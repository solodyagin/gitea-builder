<script setup lang="ts">
	import { FontAwesomeIcon } from '@fortawesome/vue-fontawesome';
	import {
		faLayerGroup,
		faXmark,
		faArrowLeft,
		faArrowRight,
		faList,
		faPlus,
		faCircleCheck,
		faUsers,
		faRightToBracket,
		faClipboardList,
		faGear,
		faCircleQuestion,
		faRightFromBracket,
		faArrowUpRightFromSquare,
		faCodeBranch,
		faClock,
		faArrowDown,
		faCircle,
	} from '@fortawesome/free-solid-svg-icons';

	const icons = {
		dataset: faLayerGroup,
		close: faXmark,
		left: faArrowLeft,
		right: faArrowRight,
		legend: faList,
		plus: faPlus,
		check: faCircleCheck,
		users: faUsers,
		auth: faRightToBracket,
		audit: faClipboardList,
		settings: faGear,
		help: faCircleQuestion,
		logout: faRightFromBracket,
		external: faArrowUpRightFromSquare,
		branch: faCodeBranch,
		clock: faClock,
		down: faArrowDown,
		circle: faCircle,
	};

	defineProps<{ name: keyof typeof icons }>();
</script>

<template>
	<FontAwesomeIcon
		:icon="icons[name]"
		aria-hidden="true"
	/>
</template>
