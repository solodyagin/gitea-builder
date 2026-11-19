import { afterEach, describe, expect, it, vi } from 'vitest';
import { registerPWA } from '@/pwa';

afterEach(() => {
	vi.unstubAllEnvs();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

describe('PWA registration', () => {
	it('ignores browsers without service worker support', () => {
		vi.stubGlobal('navigator', {});
		vi.stubEnv('PROD', true);
		expect(registerPWA).not.toThrow();
	});
	it('does not register a worker in development', () => {
		const register = vi.fn<ServiceWorkerContainer['register']>();
		vi.stubGlobal('navigator', { serviceWorker: { register } });
		vi.stubEnv('PROD', false);
		registerPWA();
		expect(register).not.toHaveBeenCalled();
	});

	it('registers in production and tolerates registration failure', async () => {
		const register = vi.fn<ServiceWorkerContainer['register']>().mockRejectedValue(new Error('unsupported context'));
		vi.stubGlobal('navigator', { serviceWorker: { register } });
		vi.stubEnv('PROD', true);
		registerPWA();
		await Promise.resolve();
		expect(register).toHaveBeenCalledWith('/sw.js', { scope: '/', updateViaCache: 'none' });
	});
});
