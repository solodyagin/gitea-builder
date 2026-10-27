import { describe, expect, it } from 'vitest';
import { helpArticles, headingID, helpLink, renderHelp, searchHelp } from './content';

describe('встроенная справка', () => {
	it('включает пользовательские статьи', () => {
		expect(helpArticles.find((article) => article.slug === 'quickstart')?.title).toBe('Первый запуск и первая сборка');
		expect(new Set(helpArticles.map((article) => article.slug)).size).toBe(helpArticles.length);
	});

	it('ищет все слова по полному тексту с учётом регистра, пробелов и кириллицы', () => {
		expect(searchHelp('  ПАРОЛЬ   SMTP ').map((article) => article.slug)).toContain('notifications');
		expect(searchHelp('несуществующееслово')).toEqual([]);
		expect(searchHelp(' ')).toHaveLength(helpArticles.length);
	});

	it('создаёт якоря кириллических заголовков и различает повторы', () => {
		const used = new Map<string, number>();
		expect(headingID('SSH: ключи и доступ', used)).toBe('ssh-ключи-и-доступ');
		expect(headingID('SSH: ключи и доступ', used)).toBe('ssh-ключи-и-доступ-1');
		const result = renderHelp('# Статья\n\n## **SSH** и `systemd`\n\n## **SSH** и `systemd`', '/docs/deploy-host.md');
		expect(result.headings.map((heading) => heading.id)).toEqual(['статья', 'ssh-и-systemd', 'ssh-и-systemd-1']);
		expect(result.html).toContain('id="ssh-и-systemd-1"');
		expect(result.title_html).toContain('<h1');
		expect(result.body_html).not.toContain('<h1');
	});

	it('сохраняет переходы между статьями, якоря, примеры и безопасные внешние ссылки', () => {
		expect(helpLink('releases.md#ручной-откат', '/docs/usage.md')).toBe('/help/releases#%D1%80%D1%83%D1%87%D0%BD%D0%BE%D0%B9-%D0%BE%D1%82%D0%BA%D0%B0%D1%82');
		expect(helpLink('#раздел', '/docs/usage.md')).toBe('#раздел');
		expect(helpLink('../configs/config.example.yaml', '/docs/handbook.md')).toBeTruthy();
		const result = renderHelp('[Внешняя](https://example.org)\n\n```sh\necho hello\n```\n\n| A | B |\n| --- | --- |\n| 1 | 2 |', '/docs/index.md');
		expect(result.html).toContain('rel="noopener noreferrer"');
		expect(result.html).toContain('<table>');
		expect(result.html).toContain('<code class="language-sh">echo hello');
	});

	it('не исполняет HTML, не загружает картинки и не создаёт ссылки на опасные схемы или неизвестные файлы', () => {
		const result = renderHelp('<script>alert(1)</script>\n\n![Tracker](https://example.org/pixel)\n\n[bad](javascript:alert(1))\n\n[secret](../.env)', '/docs/index.md');
		expect(result.html).not.toContain('<script>');
		expect(result.html).not.toContain('<img');
		expect(result.html).not.toContain('href="javascript:');
		expect(result.html).not.toContain('href="../.env');
		for (const href of ['javascript:alert(1)', 'data:text/html,test', '//example.org', '../.env', 'file:///etc/passwd']) {
			expect(helpLink(href, '/docs/index.md')).toBeUndefined();
		}
	});
});
