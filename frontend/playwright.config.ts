import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
	testDir: './tests',
	forbidOnly: !!process.env.CI,
	projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
	workers: 1,
	use: {
		baseURL: 'http://127.0.0.1:18080',
		trace: 'retain-on-failure',
	},
	webServer: {
		command: 'python3 ../scripts/e2e-server.py',
		env: {
			ACLI_E2E_NOTIFICATIONS: '1',
		},
		url: 'http://127.0.0.1:18080/healthz',
		reuseExistingServer: false,
		timeout: 240000,
	},
	timeout: 60000,
});
