<script setup lang="ts">
	import { FontAwesomeIcon } from '@fortawesome/vue-fontawesome';
	import {
		faThumbtack,
		faLayerGroup,
		faXmark,
		faArrowLeft,
		faArrowRight,
		faList,
		faPlus,
		faCircleCheck,
		faUsers,
		faUser,
		faUserShield,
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
		faFile,
		faDownload,
		faBell,
		faPenToSquare,
		faTrash,
		faBroom,
	} from '@fortawesome/free-solid-svg-icons';

	const icons = {
		pin: faThumbtack,
		dataset: faLayerGroup,
		close: faXmark,
		left: faArrowLeft,
		right: faArrowRight,
		legend: faList,
		plus: faPlus,
		check: faCircleCheck,
		users: faUsers,
		user: faUser,
		admin: faUserShield,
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
		file: faFile,
		download: faDownload,
		bell: faBell,
		edit: faPenToSquare,
		trash: faTrash,
		broom: faBroom,
	};

	defineProps<{ name: keyof typeof icons }>();
</script>

<template>
	<FontAwesomeIcon :icon="icons[name]" class="fa-fw" aria-hidden="true" />
</template>
