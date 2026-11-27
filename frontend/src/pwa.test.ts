// --- External ---
import { afterEach, describe, expect, it, vi } from 'vitest';
// --- Common ---
import { registerPWA } from '@/pwa';

const handlers = () => ({
	available: vi.fn<(version: string) => void>(),
	status: vi.fn<(status: 'downloading' | 'preparing') => void>(),
	prepare: vi.fn<() => Promise<boolean>>(async () => true),
	commit: vi.fn<() => boolean>(() => true),
	abort: vi.fn<(error: string) => void>(),
});
const controllers: ReturnType<typeof registerPWA>[] = [];

afterEach(() => {
	controllers.splice(0).forEach((controller) => controller.stop());
	vi.unstubAllEnvs();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

describe('PWA registration', () => {
	it('ignores browsers without service worker support', () => {
		vi.stubGlobal('navigator', {});
		vi.stubEnv('PROD', true);
		const controller = registerPWA(handlers());
		controllers.push(controller);
		expect(controller.stop).toBeTypeOf('function');
	});
	it('does not register a worker in development', () => {
		const register = vi.fn<ServiceWorkerContainer['register']>();
		vi.stubGlobal('navigator', { serviceWorker: { register, removeEventListener: vi.fn<ServiceWorkerContainer['removeEventListener']>() } });
		vi.stubEnv('PROD', false);
		controllers.push(registerPWA(handlers()));
		expect(register).not.toHaveBeenCalled();
	});
	it('registers in production and tolerates registration failure', async () => {
		const register = vi.fn<ServiceWorkerContainer['register']>().mockRejectedValue(new Error('unsupported context'));
		const removeEventListener = vi.fn<ServiceWorkerContainer['removeEventListener']>();
		vi.stubGlobal('navigator', { serviceWorker: { register, addEventListener: vi.fn<ServiceWorkerContainer['addEventListener']>(), removeEventListener } });
		vi.stubEnv('PROD', true);
		const controller = registerPWA(handlers());
		await Promise.resolve();
		expect(register).toHaveBeenCalledWith('/sw.js', { scope: '/', updateViaCache: 'none' });
		controller.stop();
		expect(removeEventListener).toHaveBeenCalledWith('message', expect.any(Function));
	});
});
