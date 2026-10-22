import axios from 'axios';
export const http = axios.create({ baseURL: '/api', withCredentials: true });

let refreshPromise: Promise<string> | null = null;

export async function refreshToken() {
	if (!refreshPromise) {
		refreshPromise = axios
			.post('/api/auth/refresh', {}, { withCredentials: true })
			.then((r) => {
				localStorage.setItem('gb_access', r.data.access_token);
				return r.data.access_token as string;
			})
			.finally(() => {
				refreshPromise = null;
			});
	}
	return refreshPromise;
}

http.interceptors.request.use((c) => {
	const token = localStorage.getItem('gb_access');
	if (token) c.headers.Authorization = `Bearer ${token}`;
	return c;
});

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
				localStorage.removeItem('gb_access');
				if (location.pathname != '/login') location.assign('/login');
			}
		}
		throw e;
	}
);

export const errorText = (e: unknown) => (axios.isAxiosError(e) ? e.response?.data?.error || e.message : String(e));

export async function accessToken() {
	const token = localStorage.getItem('gb_access');
	if (token) {
		try {
			const claims = JSON.parse(atob(token.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')));
			if (claims.exp * 1000 > Date.now() + 30000) return token;
		} catch {
			/* Refresh malformed or expired tokens. */
		}
	}
	return refreshToken();
}
