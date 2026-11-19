import { readFileSync, readdirSync, existsSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, resolve, relative, extname } from 'node:path';
import { createRequire } from 'node:module';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const require = createRequire(resolve(root, 'frontend/package.json'));
const MarkdownIt = require('markdown-it');
const markdown = new MarkdownIt({ html: false });
const manifest = JSON.parse(readFileSync(resolve(root, 'docs/help.json'), 'utf8'));
const errors = [];
const registered = new Set();

/** Возвращает якоря заголовков с теми же правилами кириллицы и повторов, что и интерфейс. */
function headings(tokens) {
	const used = new Map();
	return new Set(tokens.flatMap((token, index) => {
		if (token.type !== 'heading_open') return [];
		const inline = tokens[index + 1];
		const text = inline.children?.filter((child) => child.type === 'text' || child.type === 'code_inline').map((child) => child.content).join('') || inline.content;
		const base = text.toLowerCase().replace(/[^\p{L}\p{N}_\s-]/gu, '').replace(/\s/g, '-');
		const count = used.get(base) || 0;
		used.set(base, count + 1);
		return [count ? `${base}-${count}` : base];
	}));
}

/** Проверяет локальные ссылки и якоря, не выполняя запросов к внешним ресурсам. */
function checkLinks(path, embedded) {
	const tokens = markdown.parse(readFileSync(path, 'utf8'), {});
	for (const token of tokens.flatMap((token) => token.children || [])) {
		if (token.type !== 'link_open') continue;
		const href = token.attrGet('href') || '';
		if (/^https?:\/\//i.test(href)) continue;
		if (/^[a-z][a-z\d+.-]*:/i.test(href) || href.startsWith('//')) {
			errors.push(`${relative(root, path)}: запрещённая схема ссылки ${href}`);
			continue;
		}
		const target = new URL(href, `https://help.invalid/${relative(root, path)}`);
		const targetPath = resolve(root, '.' + decodeURIComponent(target.pathname));
		if (!existsSync(targetPath)) {
			errors.push(`${relative(root, path)}: отсутствует ${href}`);
			continue;
		}
		if (embedded && !registered.has(relative(resolve(root, 'docs'), targetPath)) && !['configs/config.example.yaml', 'examples/prometheus.yml', 'examples/myapp.service'].includes(relative(root, targetPath))) {
			errors.push(`${relative(root, path)}: ссылка вне встроенной справки ${href}`);
		}
		if (extname(targetPath) === '.md' && target.hash) {
			const anchors = headings(markdown.parse(readFileSync(targetPath, 'utf8'), {}));
			if (!anchors.has(decodeURIComponent(target.hash.slice(1)))) errors.push(`${relative(root, path)}: нет якоря ${href}`);
		}
	}
}

for (const group of manifest) {
	if (!group.title?.trim() || !group.articles?.length) errors.push('Пустой раздел оглавления');
	for (const filename of group.articles || []) {
		if (!/^[a-z][a-z0-9-]*\.md$/.test(filename)) errors.push(`Недопустимая статья ${filename}`);
		if (registered.has(filename)) errors.push(`Статья повторяется: ${filename}`);
		registered.add(filename);
	}
}
for (const filename of ['index.md', 'quickstart.md', 'installation.md', 'deploy-host.md', 'usage.md', 'configuration.md', 'troubleshooting.md', 'development.md']) {
	if (!registered.has(filename)) errors.push(`Нет обязательной статьи ${filename}`);
}
for (const filename of readdirSync(resolve(root, 'docs'))) {
	if (filename.endsWith('.md') && !registered.has(filename)) errors.push(`Статья не включена в оглавление: ${filename}`);
}
for (const filename of registered) {
	const path = resolve(root, 'docs', filename);
	if (!existsSync(path)) {
		errors.push(`Отсутствует статья ${filename}`);
		continue;
	}
	const tokens = markdown.parse(readFileSync(path, 'utf8'), {});
	if (tokens[0]?.type !== 'heading_open' || tokens[0].tag !== 'h1') errors.push(`Статья должна начинаться с H1: ${filename}`);
	checkLinks(path, true);
}
checkLinks(resolve(root, 'README.md'), false);
if (errors.length) {
	process.stderr.write(errors.join('\n') + '\n');
	process.exitCode = 1;
} else {
	process.stdout.write(`Справка: ${registered.size} статей, оглавление, локальные ссылки и якоря проверены.\n`);
}
