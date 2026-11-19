import MarkdownIt, { type Token } from 'markdown-it';
import manifest from '../../../docs/help.json';
import configExample from '../../../configs/config.example.yaml?url&no-inline';
import prometheusExample from '../../../examples/prometheus.yml?url&no-inline';
import serviceExample from '../../../examples/myapp.service?url&no-inline';

export interface HelpArticle {
	slug: string;
	title: string;
	group: string;
	content: string;
	source_path: string;
}

export interface HelpHeading {
	id: string;
	title: string;
	level: number;
}

const sources = import.meta.glob(['../../../docs/*.md'], {
	query: '?raw',
	import: 'default',
	eager: true,
}) as Record<string, string>;
const markdown = new MarkdownIt({ html: false, linkify: false, typographer: false });
const attachments: Record<string, string> = {
	'/configs/config.example.yaml': configExample,
	'/examples/prometheus.yml': prometheusExample,
	'/examples/myapp.service': serviceExample,
};

/** Создаёт устойчивый якорь заголовка с поддержкой кириллицы и повторов. */
export function headingID(title: string, used: Map<string, number>): string {
	const base = title
		.toLowerCase()
		.replace(/[^\p{L}\p{N}_\s-]/gu, '')
		.replace(/\s/g, '-');
	const count = used.get(base) || 0;
	used.set(base, count + 1);
	return count ? `${base}-${count}` : base;
}

/** Извлекает текст заголовка без Markdown-разметки для поиска и якорей. */
function headingText(token: Token): string {
	return (
		token.children
			?.filter((child) => child.type === 'text' || child.type === 'code_inline')
			.map((child) => child.content)
			.join('') || token.content
	);
}

export const helpArticles: HelpArticle[] = manifest.flatMap((group) =>
	group.articles.map((filename) => {
		const content = sources[`../../../docs/${filename}`];
		if (!content) throw new Error(`Не найдена статья справки: ${filename}`);
		const tokens = markdown.parse(content, {});
		const heading = tokens.findIndex((token) => token.type === 'heading_open');
		const titleToken = heading >= 0 ? tokens[heading + 1] : undefined;
		return {
			slug: filename.replace(/\.md$/, ''),
			title: titleToken ? headingText(titleToken) : filename,
			group: group.title,
			content,
			source_path: `/docs/${filename}`,
		};
	})
);

/** Ищет все слова запроса в названии, разделе и полном тексте статей без учёта регистра. */
export function searchHelp(query: string): HelpArticle[] {
	const words = query.toLocaleLowerCase('ru').trim().split(/\s+/).filter(Boolean);
	return helpArticles.filter((article) => {
		const text = `${article.title} ${article.group} ${article.content}`.toLocaleLowerCase('ru');
		return words.every((word) => text.includes(word));
	});
}

/** Переводит ссылки на статьи в маршруты справки, разрешая только HTTP(S) и известные вложения. */
export function helpLink(href: string, sourcePath: string): string | undefined {
	if (/^https?:\/\//i.test(href)) return href;
	if (href.startsWith('#')) return href;
	if (/^[a-z][a-z\d+.-]*:/i.test(href) || href.startsWith('//')) return;
	const target = new URL(href, `https://help.invalid${sourcePath}`);
	const article = helpArticles.find((item) => item.source_path === target.pathname);
	if (article) return `/help/${article.slug}${target.hash}`;
	return attachments[target.pathname];
}

/** Рендерит только текстовую справку: HTML отключён, изображения не запрашиваются, ссылки ограничены. */
export function renderHelp(content: string, sourcePath: string): { html: string; title_html: string; body_html: string; headings: HelpHeading[] } {
	const renderer = new MarkdownIt({ html: false, linkify: false, typographer: false });
	const headings: HelpHeading[] = [];
	const used = new Map<string, number>();
	const tokens = renderer.parse(content, {});
	for (let index = 0; index < tokens.length; index++) {
		const token = tokens[index];
		const inline = tokens[index + 1];
		if (token?.type !== 'heading_open' || !inline) continue;
		const title = headingText(inline);
		const id = headingID(title, used);
		const level = Number(token.tag.slice(1));
		headings.push({ id, title, level });
		token.attrSet('id', id);
	}
	renderer.renderer.rules.link_open = (tokens, index, options, environment, self) => {
		const token = tokens[index];
		if (!token) return '';
		const href = helpLink(String(token.attrGet('href') || ''), sourcePath);
		if (href) token.attrSet('href', href);
		else token.attrSet('href', '#');
		if (href && /^https?:\/\//i.test(href)) {
			token.attrSet('target', '_blank');
			token.attrSet('rel', 'noopener noreferrer');
		}
		return self.renderToken(tokens, index, options);
	};
	renderer.renderer.rules.image = (tokens, index) => renderer.utils.escapeHtml(tokens[index]?.content ?? '');
	const titleEnd = tokens[0]?.type === 'heading_open' && tokens[0].tag === 'h1' ? 3 : 0;
	const title_html = renderer.renderer.render(tokens.slice(0, titleEnd), renderer.options, {});
	const body_html = renderer.renderer.render(tokens.slice(titleEnd), renderer.options, {});
	return { html: title_html + body_html, title_html, body_html, headings };
}
