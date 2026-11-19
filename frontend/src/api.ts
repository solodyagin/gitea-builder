import { releaseHost, requestHost, workspaceHost, WorkspaceRequestError } from '@/workspace/bridge';
import axios from 'axios';
export const http = axios.create({ baseURL: import.meta.env.VITE_APP_API, withCredentials: true });

let refreshPromise: Promise<string> | null = null;
let sessionGeneration = 0;

/** Обновляет access-токен, объединяя одновременные запросы обновления. */
export async function refreshToken() {
	if (!refreshPromise) {
		const generation = sessionGeneration;
		const host = workspaceHost();
		refreshPromise = (
			host
				? requestHost({ type: 'refresh' })
						.catch(async (error: unknown) => {
							if (error instanceof WorkspaceRequestError && error.code === 'unknown-window' && window.self === window.top) releaseHost();
							// При перезагрузке родителя вынесенное окно продолжает собственную сессию.
							if (!workspaceHost() && window.self === window.top && generation === sessionGeneration) {
								return (await axios.post('/api/auth/refresh', {}, { withCredentials: true })).data.access_token as string;
							}
							throw error;
						})
						.then((token) => {
							if (typeof token !== 'string') throw new Error('Неверный ответ авторизации');
							return { data: { access_token: token } };
						})
				: axios.post('/api/auth/refresh', {}, { withCredentials: true })
		)
			.then((r) => {
				if (generation !== sessionGeneration) throw new Error('Сессия завершена');
				localStorage.setItem('gb_access', r.data.access_token);
				return r.data.access_token as string;
			})
			.catch((error: unknown) => {
				if (isAuthenticationFailure(error)) endSession();
				throw error;
			})
			.finally(() => {
				refreshPromise = null;
			});
	}
	return refreshPromise;
}

// Добавляем актуальный access-токен к каждому API-запросу.
http.interceptors.request.use((c) => {
	const token = localStorage.getItem('gb_access');
	if (token) c.headers.Authorization = `Bearer ${token}`;
	return c;
});

// После 401 один раз обновляем токен; при отказе обновления переводим пользователя на вход.
http.interceptors.response.use(
	(r) => r,
	async (e) => {
		const c = e.config;
		if (e.response?.status === 401 && !c._retried && !c.url.includes('/auth/')) {
			c._retried = true;
			try {
				await refreshToken();
				return http(c);
			} catch {
				// Сетевой сбой не уничтожает открытые формы; отказ сессии уже обработан refreshToken.
			}
		}
		throw e;
	}
);

/** Извлекает сообщение API или текст неизвестной ошибки. */
export const errorText = (e: unknown) => (axios.isAxiosError(e) ? e.response?.data?.error || e.message : String(e));

/** Возвращает токен с запасом срока жизни в 30 секунд либо обновляет его. */
export async function accessToken() {
	const token = localStorage.getItem('gb_access');
	if (token) {
		try {
			const claims = JSON.parse(atob((token.split('.')[1] ?? '').replace(/-/g, '+').replace(/_/g, '/')));
			if (claims.exp * 1000 > Date.now() + 30000) return token;
		} catch {
			/* Refresh malformed or expired tokens. */
		}
	}
	return refreshToken();
}

/** Отличает отказ авторизации от сетевого сбоя или потери связи с оболочкой. */
export function isAuthenticationFailure(error: unknown) {
	return (axios.isAxiosError(error) && error.response?.status === 401) || (error instanceof WorkspaceRequestError && error.code === 'unauthorized');
}

/** Очищает авторизацию во всех контекстах без повторного запроса logout. */
export function endSession() {
	sessionGeneration++;
	localStorage.removeItem('gb_access');
	window.dispatchEvent(new Event('builder:logout'));
}
