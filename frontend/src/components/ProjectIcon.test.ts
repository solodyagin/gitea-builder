import { mount } from '@vue/test-utils';
import { describe, expect, it } from 'vitest';
import ProjectIcon from './ProjectIcon.vue';

const icon = 'data:image/png;base64,fixture';

describe('project icon', () => {
	it('falls back when missing or broken and retries a replacement', async () => {
		const view = mount(ProjectIcon);
		expect(view.find('img').exists()).toBe(false);
		expect(view.find('svg').exists()).toBe(true);
		await view.setProps({ icon });
		expect(view.get('img').attributes('src')).toBe(icon);
		expect(view.get('img').attributes('alt')).toBe('');
		await view.get('img').trigger('error');
		expect(view.find('img').exists()).toBe(false);
		await view.setProps({ icon: icon + 'new' });
		expect(view.get('img').attributes('width')).toBe('32');
	});
});
