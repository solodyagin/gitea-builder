import { createHash } from 'node:crypto';
import { test as base } from '@playwright/test';

export { expect } from '@playwright/test';

export const test = base.extend({
	// Изолированный сервер доверяет loopback: разные клиенты не расходуют общий лимит входа.
	extraHTTPHeaders: async ({ extraHTTPHeaders }, use, testInfo) => {
		const bytes = createHash('sha256').update(testInfo.testId).digest();
		await use({ ...extraHTTPHeaders, 'X-Forwarded-For': `10.${bytes[0]}.${bytes[1]}.${bytes[2]}` });
	},
});

/** Возвращает содержимое выбранной вкладки; меню и полоса вкладок остаются в page. */
export function workspace(page: import('@playwright/test').Page) {
	return page.frameLocator('.workspace-frame:visible');
}
