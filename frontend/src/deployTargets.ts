import type { DeployTarget } from '@/types';

/** Преобразует прежнюю настройку HAProxy до фиксации исходного состояния формы. */
export function normalizeHAProxyTargets(targets: DeployTarget[], projectDefault = false) {
	for (const target of targets) {
		if (!target.haproxy_targets?.length && target.haproxy) target.haproxy_targets = [{ ...target.haproxy }];
		target.haproxy_targets ??= [];
		for (const proxy of target.haproxy_targets) proxy.ignore_errors ??= projectDefault;
		delete target.haproxy;
	}
}
