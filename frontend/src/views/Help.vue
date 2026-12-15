<script setup lang="ts">
	// --- External ---
	import { computed, nextTick, ref, watch } from 'vue';
	import { useRoute, useRouter } from 'vue-router';

	// --- Common ---
	import { helpArticles, renderHelp, searchHelp } from '@/help/content';

	// --- Components ---
	import AppIcon from '@/components/AppIcon.vue';
	import PageLayout from '@/components/PageLayout.vue';

	const layout = ref<InstanceType<typeof PageLayout>>();
	const route = useRoute();
	const router = useRouter();
	const query = ref('');
	const navigationOpen = ref(false);
	const articleElement = ref<HTMLElement>();
	const article = computed(() => helpArticles.find((item) => item.slug === (route.params.slug || 'index')));
	const rendered = computed(() => (article.value ? renderHelp(article.value.content, article.value.source_path) : undefined));
	const matches = computed(() => searchHelp(query.value));
	const groups = computed(() => [...new Set(matches.value.map((item) => item.group))]);

	/** Прокручивает к заголовку после смены статьи или якоря, сохраняя навигацию браузера. */
	async function scrollToHeading() {
		await nextTick();
		if (route.hash) {
			try {
				const target = document.getElementById(decodeURIComponent(route.hash.slice(1)));
				if (target) await layout.value?.scrollTo(target);
			} catch {
				// Некорректный percent-escape в URL не должен мешать чтению статьи.
			}
		} else {
			if (articleElement.value) await layout.value?.scrollTo(articleElement.value);
		}
	}

	/** Открывает внутренние ссылки через router, оставляя внешние и скачивание браузеру. */
	function navigate(event: MouseEvent) {
		if (event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
		const link = (event.target as HTMLElement).closest('a');
		const href = link?.getAttribute('href');
		if (!href || (!href.startsWith('/help/') && !href.startsWith('#'))) return;
		event.preventDefault();
		void router.push(href.startsWith('#') ? { path: route.path, hash: href } : href);
	}

	watch(() => route.fullPath, scrollToHeading, { immediate: true });
</script>

<template>
	<PageLayout ref="layout" class="help-page">
		<template #header>
			<div class="eyebrow">WORKSPACE / ДОКУМЕНТАЦИЯ</div>
			<div class="page-title">
				<div>
					<h1>Справка</h1>
					<p class="muted">Установка, настройка и работа с Gitea Builder. Доступна без интернета.</p>
				</div>
			</div>
		</template>
		<template #aside>
			<aside class="help-sidebar" aria-label="Разделы справки">
				<ElForm label-position="top" @submit.prevent
					><ElFormItem label="Поиск по справке" for="help-search"><ElInput id="help-search" v-model="query" type="search" placeholder="Например, SSH или SMTP" /></ElFormItem
				></ElForm>
				<p v-if="query.trim()" class="muted" role="status">Найдено статей: {{ matches.length }}</p>
				<p v-if="!matches.length" class="muted">Ничего не найдено. Попробуйте другие слова.</p>
				<!-- Обёртка не даёт ElTooltip перезаписать aria-controls и aria-expanded кнопки. -->
				<ElTooltip content="Статьи и разделы" :trigger="['hover', 'focus']" :trigger-keys="[]" :show-after="400"
					><span class="help-menu-trigger">
						<ElButton class="help-menu-toggle" :aria-expanded="!!(navigationOpen || query.trim())" aria-controls="help-sections" @click="navigationOpen = !navigationOpen">
							<AppIcon :name="navigationOpen ? 'up' : 'down'" /> Статьи и разделы
						</ElButton>
					</span></ElTooltip
				>
				<div id="help-sections" class="help-sections" :class="{ expanded: navigationOpen || query.trim() }">
					<nav v-for="group in groups" :key="group" :aria-label="group">
						<h2>{{ group }}</h2>
						<RouterLink
							v-for="item in matches.filter((item) => item.group === group)"
							:key="item.slug"
							:to="`/help/${item.slug}`"
							:aria-current="article?.slug === item.slug ? 'page' : undefined"
							@click="navigationOpen = false"
						>
							{{ item.title }}
						</RouterLink>
					</nav>
				</div>
			</aside>
		</template>
		<div ref="articleElement" class="help-reading">
			<template v-if="article && rendered">
				<div class="help-meta muted">{{ article.group }}</div>
				<article class="help-article" @click="navigate">
					<div v-html="rendered.title_html" />
					<details v-if="rendered.headings.some((heading) => heading.level === 2)" class="help-toc" open>
						<summary>В этой статье</summary>
						<ul>
							<li v-for="heading in rendered.headings.filter((heading) => heading.level === 2)" :key="heading.id">
								<RouterLink :to="{ path: route.path, hash: `#${heading.id}` }">{{ heading.title }}</RouterLink>
							</li>
						</ul>
					</details>
					<div v-html="rendered.body_html" />
				</article>
			</template>
			<div v-else class="empty">
				<h2>Статья не найдена</h2>
				<p>Проверьте адрес или выберите статью в оглавлении.</p>
				<RouterLink class="help-link" to="/help/index">Открыть оглавление</RouterLink>
			</div>
		</div>
	</PageLayout>
</template>

<style scoped lang="scss">
	@media (min-width: 761px) {
		.help-page :deep(.page-layout-aside > .el-scrollbar) {
			background: var(--surface);
			border-radius: 10px;
			&::after {
				content: '';
				position: absolute;
				inset: 0;
				border: 1px solid var(--border);
				border-radius: inherit;
				pointer-events: none;
				z-index: 2;
			}
		}
		.help-page .help-sidebar {
			border: 0;
			border-radius: 0;
		}
		.help-sidebar > .el-form {
			position: sticky;
			top: 0;
			z-index: 1;
			background: var(--surface);
			padding-top: 20px;
			margin-top: -20px;
			padding-bottom: 12px;
		}
		.help-sidebar > .el-form :deep(.el-form-item) {
			margin-bottom: 0;
		}
	}
	.help-sidebar {
		padding: 20px;
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: 10px;
	}
	.help-menu-trigger {
		display: none;
		width: 100%;
	}
	.help-menu-toggle {
		display: block;
		background: var(--bg);
		color: var(--text);
		border: 1px solid var(--border);
		border-radius: 7px;
		padding: 10px;
		margin-top: 12px;
		width: 100%;
		text-align: left;
	}
	.help-sidebar p {
		font-size: 12px;
	}
	.help-sidebar nav {
		margin-top: 24px;
		gap: 3px;
	}
	.help-sidebar h2 {
		font-size: 13px;
		margin: 0 0 8px;
	}
	.help-sidebar nav a {
		padding: 8px;
		font-size: 13px;
	}
	.help-reading {
		min-width: 0;
		padding: 28px;
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: 10px;
		scroll-margin-top: calc(var(--page-scroll-offset, 0px) + 24px);
	}
	.help-meta {
		font-size: 12px;
		margin-bottom: 16px;
	}
	.help-toc {
		padding: 14px 18px;
		background: var(--bg);
		border: 1px solid var(--border);
		border-radius: 8px;
		font-size: 13px;
		margin-bottom: 24px;
	}
	.help-toc summary {
		cursor: pointer;
	}
	.help-toc li {
		margin: 8px 0;
	}
	.help-toc a,
	.help-link,
	.help-article :deep(a) {
		color: var(--el-color-primary);
		text-decoration: underline;
		text-underline-offset: 3px;
	}
	.help-article {
		line-height: 1.75;
		font-size: 14px;
		overflow-wrap: anywhere;
	}
	.help-article :deep([id]) {
		scroll-margin-top: calc(var(--page-scroll-offset, 0px) + 24px);
	}
	.help-article :deep(h1) {
		font-size: 28px;
		margin-top: 0;
	}
	.help-article :deep(h2),
	.help-article :deep(h3) {
		margin-top: 32px;
	}
	.help-article :deep(pre) {
		background: var(--bg);
		padding: 18px;
		border: 1px solid var(--border);
		border-radius: 8px;
		overflow-x: auto;
		font-size: 12px;
	}
	.help-article :deep(:not(pre) > code) {
		background: var(--bg);
		padding: 2px 5px;
		border-radius: 4px;
		font-size: 0.9em;
	}
	.help-article :deep(table) {
		display: block;
		width: 100%;
		overflow-x: auto;
		border-collapse: collapse;
		font-size: 13px;
	}
	.help-article :deep(th),
	.help-article :deep(td) {
		border: 1px solid var(--border);
		padding: 10px 12px;
		text-align: left;
		min-width: 130px;
	}
	.help-article :deep(blockquote) {
		border-left: 3px solid var(--accent);
		padding-left: 16px;
		margin-left: 0;
		color: var(--muted);
	}
	.help-article :deep(li) {
		margin: 6px 0;
	}
	@media (max-width: 1100px) {
		.help-reading {
			padding: 20px;
		}
	}
	@media (max-width: 760px) {
		.help-menu-trigger {
			display: block;
		}
		.help-sections {
			display: none;
		}
		.help-sections.expanded {
			display: block;
		}
		.help-sidebar nav {
			display: flex;
			flex-direction: column;
			margin-top: 18px;
		}
		.help-reading {
			padding: 18px;
		}
	}
</style>
