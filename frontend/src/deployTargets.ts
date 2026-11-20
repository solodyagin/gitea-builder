import type { DeployTarget } from '@/types';

/** Преобразует прежнюю настройку HAProxy до фиксации исходного состояния формы. */
export function normalizeHAProxyTargets(targets: DeployTarget[]) {
	for (const target of targets) {
		target.haproxy_targets ??= target.haproxy ? [{ ...target.haproxy }] : [];
		delete target.haproxy;
	}
}
