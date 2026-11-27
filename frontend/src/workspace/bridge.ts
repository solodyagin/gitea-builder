export const buildTabStatuses = ['pending', 'running', 'cancel_requested', 'success', 'failed', 'cancelled'] as const;
export type BuildTabStatus = (typeof buildTabStatuses)[number];

/** Узкий протокол между оболочкой и принадлежащими ей страницами. */
export type WorkspaceRequest =
	| { type: 'refresh' | 'return' | 'ping' }
	| { type: 'ready'; path: string }
	| { type: 'navigate' | 'saved'; path: string }
	| { type: 'dirty'; dirty: boolean }
	| { type: 'update-ready'; token: string }
	| { type: 'project-title'; path: string; projectId: number; name: string }
	| { type: 'build-status'; buildId: number; status: BuildTabStatus };
export type WorkspaceCommand =
	| { type: 'navigate'; path: string }
	| { type: 'release' | 'logout' | 'reload' | 'discard' | 'activate' }
	| { type: 'theme'; dark: boolean }
	| { type: 'update-reload'; token: string; allowed: boolean };

type Envelope = { channel: 'builder-workspace'; id: string; request: WorkspaceRequest };
export type WorkspaceErrorCode = 'unauthorized' | 'unavailable' | 'unknown-window';
/** Передаёт только категорию отказа, без HTTP-ответов или секретов. */
export class WorkspaceRequestError extends Error {
	/** Создаёт безопасное описание отказа для вызывающего окна. */
	constructor(public readonly code: WorkspaceErrorCode) {
		super(code === 'unauthorized' ? 'Сессия завершена' : 'Родительское окно недоступно');
	}
}
type Reply = { channel: 'builder-workspace'; reply: string; ok: boolean; value?: unknown; error?: WorkspaceErrorCode };
type Command = { channel: 'builder-workspace'; command: WorkspaceCommand };
type HostHandler = (source: Window, request: WorkspaceRequest) => Promise<unknown>;
const channel = 'builder-workspace';
export const initialWorkspacePath = location.pathname + location.search + location.hash;
const pending = new Map<string, { source: Window; resolve: (value: unknown) => void; reject: (reason: Error) => void; timer: ReturnType<typeof setTimeout> }>();
let hostHandler: HostHandler | undefined;
let commandHandler: ((command: WorkspaceCommand) => void) | undefined;
let released = false;
let sequence = 0;

/** Возвращает родителя только для iframe или специального маршрута окна. */
export function workspaceHost(): Window | null {
	if (released) return null;
	if (window.self !== window.top) return window.parent;
	if (window.location.pathname.startsWith('/x/') && window.opener && !window.opener.closed) return window.opener;
	return null;
}

/** Проверяет структуру запроса до передачи обработчику оболочки. */
export function isWorkspaceRequest(value: unknown): value is WorkspaceRequest {
	if (!value || typeof value !== 'object' || !('type' in value)) return false;
	switch (value.type) {
		case 'ping':
		case 'refresh':
		case 'return':
			return true;
		case 'ready':
		case 'navigate':
		case 'saved':
			return 'path' in value && typeof value.path === 'string' && value.path.length <= 8192;
		case 'project-title':
			return (
				'path' in value &&
				typeof value.path === 'string' &&
				value.path.length <= 8192 &&
				'projectId' in value &&
				Number.isSafeInteger(value.projectId) &&
				Number(value.projectId) > 0 &&
				'name' in value &&
				typeof value.name === 'string' &&
				value.name.trim().length > 0 &&
				value.name.length <= 4096
			);
		case 'build-status':
			return (
				'buildId' in value && Number.isSafeInteger(value.buildId) && Number(value.buildId) > 0 && 'status' in value && buildTabStatuses.some((status) => status === value.status)
			);
		case 'update-ready':
			return 'token' in value && typeof value.token === 'string' && value.token.length <= 100;
		case 'dirty':
			return 'dirty' in value && typeof value.dirty === 'boolean';
		default:
			return false;
	}
}

/** Проверяет разрешённые команды родителя. */
function isCommand(value: unknown): value is WorkspaceCommand {
	if (!value || typeof value !== 'object' || !('type' in value)) return false;
	if (value.type === 'update-reload')
		return 'token' in value && typeof value.token === 'string' && value.token.length <= 100 && 'allowed' in value && typeof value.allowed === 'boolean';
	if (['release', 'logout', 'reload', 'discard', 'activate'].includes(String(value.type))) return true;
	if (value.type === 'navigate') return 'path' in value && typeof value.path === 'string' && value.path.startsWith('/') && !value.path.startsWith('//');
	return value.type === 'theme' && 'dark' in value && typeof value.dark === 'boolean';
}

/** Отправляет запрос с ограниченным временем ожидания и проверкой источника ответа. */
export function requestHost(request: WorkspaceRequest, timeout = 15000): Promise<unknown> {
	const source = workspaceHost();
	if (!source) return Promise.reject(new Error('Родительское окно недоступно'));
	const id = `${Date.now()}-${++sequence}`;
	return new Promise((resolve, reject) => {
		const timer = setTimeout(() => {
			pending.delete(id);
			reject(new Error('Родительское окно не ответило'));
		}, timeout);
		pending.set(id, { source, resolve, reject, timer });
		source.postMessage({ channel, id, request } satisfies Envelope, location.origin);
	});
}

/** Посылает команду только явно зарегистрированному дочернему окну. */
export function sendCommand(target: Window, command: WorkspaceCommand) {
	target.postMessage({ channel, command } satisfies Command, location.origin);
}

/** Освобождает ожидания при разрыве связи с родителем. */
export function releaseHost() {
	released = true;
	for (const item of pending.values()) {
		clearTimeout(item.timer);
		item.reject(new Error('Связь с родителем завершена'));
	}
	pending.clear();
}

/** Регистрирует обработчик оболочки; неизвестные окна отсекаются самим обработчиком. */
export function handleWorkspaceRequests(handler: HostHandler) {
	hostHandler = handler;
	return () => {
		if (hostHandler === handler) hostHandler = undefined;
	};
}

/** Подключает транспорт до роутера, чтобы начальная авторизация iframe использовала родителя. */
export function initializeWorkspaceBridge(handler: (command: WorkspaceCommand) => void) {
	commandHandler = handler;
	/** Принимает только сообщения своего origin и ответы ожидаемого окна. */
	async function receive(event: MessageEvent) {
		if (event.origin !== location.origin || !event.source || !event.data || typeof event.data !== 'object' || event.data.channel !== channel) return;
		const data = event.data;
		if (typeof data.reply === 'string' && typeof data.ok === 'boolean') {
			const item = pending.get(data.reply);
			if (!item || item.source !== event.source) return;
			clearTimeout(item.timer);
			pending.delete(data.reply);
			if (data.ok) item.resolve(data.value);
			else item.reject(new WorkspaceRequestError(data.error === 'unauthorized' || data.error === 'unknown-window' ? data.error : 'unavailable'));
		} else if (isCommand(data.command) && event.source === workspaceHost()) {
			commandHandler?.(data.command);
		} else if (typeof data.id === 'string' && isWorkspaceRequest(data.request) && hostHandler) {
			try {
				const value = await hostHandler(event.source as Window, data.request);
				(event.source as Window).postMessage({ channel, reply: data.id, ok: true, value } satisfies Reply, location.origin);
			} catch (error) {
				const code = error instanceof WorkspaceRequestError ? error.code : 'unavailable';
				(event.source as Window).postMessage({ channel, reply: data.id, ok: false, error: code } satisfies Reply, location.origin);
			}
		}
	}
	window.addEventListener('message', receive);
	return () => {
		window.removeEventListener('message', receive);
		commandHandler = undefined;
		releaseHost();
	};
}

/** Убирает технический префикс окна, сохраняя query и hash страницы. */
export function canonicalPath(path: string) {
	return path.startsWith('/x/') ? path.slice(2) : path;
}
