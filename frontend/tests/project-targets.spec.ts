import { generateKeyPairSync } from 'node:crypto';
import { test, expect, workspace } from './fixtures';

test('selected SSH targets clone independently, reorder and persist with HAProxy', async ({ page, request }) => {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill('admin');
	await page.locator('input[autocomplete="current-password"]').fill('browser-test-password');
	await page.getByRole('button', { name: 'Войти', exact: true }).click();
	await expect(page).toHaveURL(/builds/);
	const token = await page.evaluate(() => localStorage.getItem('gb_access'));
	const headers = { Authorization: `Bearer ${token}` };
	const { privateKey } = generateKeyPairSync('ed25519');
	const serverResponse = await request.post('/api/deploy-servers', {
		headers,
		data: {
			name: 'Clone regression SSH',
			kind: 'ssh',
			host: 'deploy.example.org',
			port: 22,
			user: 'deploy',
			ssh_key: privateKey.export({ type: 'pkcs8', format: 'pem' }).toString(),
		},
	});
	expect(serverResponse.status()).toBe(200);
	const server = await serverResponse.json();
	const targets = ['first', 'middle', 'last'].map((name) => ({
		server_id: server.id,
		artifact: name,
		deploy_path: `/opt/${name}`,
		service_name: `${name}.service`,
		rootless: false,
		haproxy_targets: [{ server_id: server.id, socket: '/run/haproxy/admin.sock', backend: name, server: name, wait_seconds: 0, ignore_errors: false }],
	}));
	const created = await request.post('/api/projects', {
		headers,
		data: { name: 'Clone regression project', repo_url: 'https://example.org/clone.git', webhook_secret: 'clone-browser-secret', deploy_targets: targets },
	});
	expect(created.status()).toBe(200);
	const project: { id: number } = await created.json();
	await page.goto(`/projects/${project.id}/edit`);
	const content = workspace(page);
	const editor = content.locator('.target-editor');
	const tree = editor.getByRole('tree');
	const path = editor.getByLabel('Полный путь файла на сервере', { exact: true });
	const service = editor.getByLabel('Systemd-служба', { exact: true });
	await expect(tree.getByRole('treeitem')).toHaveCount(3);
	await expect(tree.getByRole('treeitem').first()).toHaveAttribute('aria-expanded', 'false');
	await expect(tree.locator('[data-icon="server"]')).toHaveCount(3);
	await tree.getByText(/^Цель 3 ·/).click();
	await expect(service).toHaveValue('last.service');
	await tree
		.getByText(/^Цель 3 ·/)
		.locator('xpath=ancestor::*[@role="treeitem"][1]')
		.focus();
	await page.keyboard.press('ArrowUp');
	await expect(service).toHaveValue('middle.service');
	await tree.getByText(/^Цель 1 ·/).click();
	await expect(service).toHaveValue('first.service');
	await editor.getByRole('button', { name: 'Клонировать цель', exact: true }).click();
	await expect(service).toHaveValue('first.service');
	const duplicate = page.waitForResponse((response) => response.url().endsWith(`/api/projects/${project.id}`) && response.request().method() === 'PATCH');
	await content.getByRole('button', { name: 'Сохранить проект', exact: true }).click();
	expect((await duplicate).status()).toBe(400);
	await expect(content.getByText('duplicate deployment destination', { exact: true })).toBeVisible();
	const unchanged = await request.get('/api/projects', { headers });
	const unchangedProjects: { items: { id: number; deploy_targets: typeof targets }[] } = await unchanged.json();
	expect(unchangedProjects.items.find((item) => item.id === project.id)?.deploy_targets).toHaveLength(3);
	await path.fill('/opt/first-copy');
	await service.fill('first-copy.service');
	const copyNode = tree.getByText(/^Цель 2 ·/).locator('xpath=ancestor::*[@role="treeitem"][1]');
	await copyNode.focus();
	await page.keyboard.press('ArrowRight');
	await expect(copyNode).toHaveAttribute('aria-expanded', 'true');
	await expect(copyNode.locator('[data-icon="network-wired"]')).toHaveCount(1);
	await copyNode.getByText(/^HAProxy 1 ·/).click();
	await editor.getByLabel('Backend', { exact: true }).fill('copy-backend');
	await editor.getByLabel('Server', { exact: true }).fill('copy-server');
	for (const theme of ['light', 'dark']) {
		await content.locator('html').evaluate((root, value) => root.classList.toggle('dark', value === 'dark'), theme);
		for (const width of [1280, 390]) {
			await page.setViewportSize({ width, height: 844 });
			await expect(editor.getByRole('tree')).toBeVisible();
			expect(await content.locator('html').evaluate((root) => root.scrollWidth <= root.clientWidth)).toBe(true);
			const navigation = editor.getByRole('navigation', { name: 'Цели SSH' });
			await navigation.evaluate((node) => {
				node.scrollIntoView({ block: 'start' });
				window.scrollBy(0, -(document.querySelector('.page-header')?.getBoundingClientRect().height ?? 0) - 16);
			});
			await navigation.screenshot({ path: `test-results/ssh-target-tree-${theme}-${width}.png` });
		}
	}
	await content.locator('html').evaluate((root) => root.classList.remove('dark'));
	await page.setViewportSize({ width: 1280, height: 720 });
	await tree.getByText(/^Цель 1 ·/).click();
	await expect(path).toHaveValue('/opt/first');
	await tree.getByText(/^Цель 4 ·/).click();
	await tree
		.getByText(/^Цель 4 ·/)
		.locator('xpath=ancestor::*[@role="treeitem"][1]')
		.focus();
	await page.keyboard.press('ArrowUp');
	await expect(service).toHaveValue('middle.service');
	await editor.getByRole('button', { name: 'Клонировать цель', exact: true }).click();
	await expect(service).toHaveValue('middle.service');
	await path.fill('/opt/middle-copy');
	await service.fill('middle-copy.service');
	await editor.getByRole('button', { name: 'Ниже', exact: true }).click();
	await expect(service).toHaveValue('middle-copy.service');
	await expect(editor.getByRole('button', { name: 'Ниже', exact: true })).toBeDisabled();
	await editor.getByRole('button', { name: 'Выше', exact: true }).click();
	await expect(service).toHaveValue('middle-copy.service');
	await expect(editor.getByRole('button', { name: 'Ниже', exact: true })).toBeEnabled();
	await editor.getByRole('button', { name: 'Ниже', exact: true }).click();
	const saved = page.waitForResponse((response) => response.url().endsWith(`/api/projects/${project.id}`) && response.request().method() === 'PATCH');
	await content.getByRole('button', { name: 'Сохранить проект', exact: true }).click();
	const response = await saved;
	expect(response.status(), await response.text()).toBe(200);
	await expect(page).toHaveURL(/\/projects$/);
	await page.goto(`/projects/${project.id}/edit`);
	await expect(tree.getByText(/^Цель \d ·/)).toHaveCount(5);
	await tree.getByText(/^Цель 5 ·/).click();
	await expect(service).toHaveValue('middle-copy.service');
	await tree.getByText(/^Цель 1 ·/).click();
	await expect(editor.getByRole('button', { name: 'Выше', exact: true })).toBeDisabled();
	await expect(path).toHaveValue('/opt/first');
	await tree.getByText(/^Цель 2 ·/).click();
	await expect(service).toHaveValue('first-copy.service');
	await expect(path).toHaveValue('/opt/first-copy');
	const savedCopyNode = tree.getByText(/^Цель 2 ·/).locator('xpath=ancestor::*[@role="treeitem"][1]');
	await savedCopyNode.focus();
	await page.keyboard.press('ArrowRight');
	await savedCopyNode.getByText(/^HAProxy 1 ·/).click();
	await expect(editor.getByLabel('Backend', { exact: true })).toHaveValue('copy-backend');
	await expect(editor.getByLabel('Server', { exact: true })).toHaveValue('copy-server');
	await expect(editor.getByRole('button', { name: 'Выше', exact: true })).toHaveCount(0);
	await expect(editor.getByRole('button', { name: 'Ниже', exact: true })).toHaveCount(0);
	await editor.getByRole('button', { name: 'Удалить HAProxy', exact: true }).click();
	const proxyConfirmation = content.getByRole('dialog', { name: 'Удаление HAProxy', exact: true });
	await proxyConfirmation.getByRole('button', { name: 'Отмена', exact: true }).click();
	await expect(proxyConfirmation).toBeHidden();
	await expect(editor.getByLabel('Backend', { exact: true })).toHaveValue('copy-backend');
	await editor.getByRole('button', { name: 'Удалить HAProxy', exact: true }).click();
	await proxyConfirmation.getByRole('button', { name: 'Удалить', exact: true }).click();
	await expect(editor.getByLabel('Backend', { exact: true })).toHaveCount(0);
	await expect(path).toHaveValue('/opt/first-copy');
	await editor.getByRole('button', { name: 'Удалить цель', exact: true }).click();
	const targetConfirmation = content.getByRole('dialog', { name: 'Удаление цели SSH', exact: true });
	await targetConfirmation.getByRole('button', { name: 'Отмена', exact: true }).click();
	await expect(targetConfirmation).toBeHidden();
	await expect(path).toHaveValue('/opt/first-copy');
	await editor.getByRole('button', { name: 'Удалить цель', exact: true }).click();
	await targetConfirmation.getByRole('button', { name: 'Удалить', exact: true }).click();
	await expect(tree.getByText(/^Цель \d ·/)).toHaveCount(4);
});
