import { describe, it, expect } from 'vitest';
import { mount } from '@vue/test-utils';
import Badge from '@/components/BuildStatusBadge.vue';
import StepTimeline from '@/components/StepTimeline.vue';
import { duration, terminal, type Step } from '@/types';

describe('build presentation', () => {
	it('renders status labels and semantic styling', () => {
		const w = mount(Badge, { props: { status: 'failed' } });
		expect(w.text()).toContain('Ошибка');
		expect(w.classes()).toContain('failed');
	});

	it('emits selected step with exit information', async () => {
		const step: Step = {
			id: 1,
			name: 'build',
			status: 'failed',
			position: 2,
			started_at: '2025-01-01T00:00:00Z',
			finished_at: '2025-01-01T00:01:05Z',
			exit_code: 2,
			truncated: false,
		};
		const w = mount(StepTimeline, { props: { steps: [step], active: 1 } });
		expect(w.text()).toContain('exit 2');
		await w.get('button').trigger('click');
		expect(w.emitted('select')?.[0]).toEqual([step]);
	});

	it('formats duration and identifies terminal states', () => {
		expect(duration(null, null)).toBe('—');
		expect(duration('2025-01-01T00:00:00Z', '2025-01-01T00:01:05Z')).toBe('1м 5с');
		expect(terminal('running')).toBe(false);
		expect(terminal('cancelled')).toBe(true);
	});
});
