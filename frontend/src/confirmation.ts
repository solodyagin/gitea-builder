// --- External ---
import { createApp } from 'vue';

// --- Components ---
import ConfirmationDialog from '@/components/ConfirmationDialog.vue';

interface ConfirmationOptions {
	type?: 'warning';
	confirmButtonText?: string;
	cancelButtonText?: string;
}

/** Показывает подтверждение с иконками; отмена и закрытие сохраняют контракт вызывающего кода. */
function confirm(message: string, title: string, options: ConfirmationOptions = {}): Promise<'confirm'> {
	return new Promise((resolve, reject) => {
		const container = document.createElement('div');
		document.body.append(container);
		const app = createApp(ConfirmationDialog, {
			...options,
			message,
			title,
			onSettle: (action: 'confirm' | 'cancel' | 'close') => {
				if (action === 'confirm') resolve(action);
				else reject(action);
			},
			onClosed: () => {
				app.unmount();
				container.remove();
			},
		});
		app.mount(container);
	});
}

export const confirmation = { confirm };
