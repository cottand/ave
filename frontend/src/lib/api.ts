import { redirect } from '@sveltejs/kit';

export type User = { id: string; name: string; email?: string };

export type Login = {
	user: User;
	chatId: string;
};

export type SignupStatus = {
	open: boolean;
	firstUser: boolean;
};

export type ChatDetail = {
	id: string;
	user: User | null;
};

export type Message = {
	id: string;
	// A wakeup message was posted by one of the agent's scheduled wakeups.
	// A summary marks where older history was summarised for the model.
	kind: 'user' | 'bot' | 'wakeup' | 'summary';
	timestamp: string;
	text: string;
	author: { id: string; name: string };
	citations: Citation[];
	steps: Step[];
	// turnId is the turn that produced a bot message.
	turnId?: string;
	wakeupId?: string;
	// todo is the plan a bot message's turn kept.
	todo?: TodoItem[];
	model?: string;
	effort?: string;
};

// KindCatalog is one agent kind's models and efforts.
export type KindCatalog = {
	kind: string;
	label: string;
	shortLabel: string;
	models: { id: string; label: string }[];
	defaultModel: string;
	efforts: string[] | null;
	defaultEffort: string;
	effortSetting: string;
};

export type Catalog = {
	kinds: KindCatalog[];
	defaultKind: string;
	modelSetting: string;
	modeSetting: string;
	modes: ApprovalMode[];
	defaultMode: ApprovalMode;
	// browser is whether chats have a browser the UI can show live.
	browser: boolean;
};

export type Step = {
	callId?: string;
	tool: string;
	label: string;
	approval?: string;
	approvalReason?: string;
};

export type Citation = {
	url: string;
	title: string;
	citedText: string;
};

export type Turn = {
	id: string;
	status: 'pending' | 'running' | 'failed' | 'awaiting';
	error?: string;
	createdAt: string;
	approvals?: Approval[];
	// steps and todo show a running turn's progress.
	steps: Step[];
	todo: TodoItem[];
};

export type TodoItem = {
	text: string;
	status: 'pending' | 'in_progress' | 'done';
};

// Memory is something the agent remembers about the user, across chats.
export type Memory = {
	id: string;
	kind: 'fact' | 'skill';
	title: string;
	content: string;
	updatedAt: string;
};

export type Approval = {
	id: string;
	tool: string;
	arguments: string;
	by: string;
	reason: string;
};

export type ApprovalMode = 'ask' | 'auto' | 'yolo';

export type Rule = {
	tool: string;
	arguments: string;
};

// Secret is a chat's stored credential; its value never leaves the server.
export type Secret = {
	id: string;
	name: string;
	createdAt: string;
};

// MCPServer is a remote MCP server whose tools the agent gets in a chat.
export type MCPServer = {
	id: string;
	name: string;
	url: string;
	transport: 'streamable_http' | 'sse';
	headers: Record<string, string>;
	authHeader: string;
	authPrefix: string;
	secretId: string | null;
	// oauth signs in with OAuth; the secret is then the client secret of
	// oauthClientId, and both may be empty to register ave automatically.
	oauth: boolean;
	oauthClientId: string;
	oauthScopes: string;
	// oauthMetadataUrl names the authorization server when it can't be
	// discovered; oauthAuthParams are added to its sign-in URL.
	oauthMetadataUrl: string;
	oauthAuthParams: string;
	disabled: boolean;
	allowedTools: string[];
	signedIn: boolean;
};

// Wakeup makes the agent wake itself up in the chat at a cron.
export type Wakeup = {
	id: string;
	cron: string;
	// timezone is the IANA zone the cron is in.
	timezone: string;
	mode: 'periodic' | 'periodic_disabled' | 'one_off_pending' | 'one_off_completed' | 'one_off_cancelled';
	prompt: string;
	nextRunAt?: string;
	lastRunAt?: string;
	createdAt: string;
};

export async function getJSON<T>(fetch: typeof globalThis.fetch, url: string): Promise<T> {
	const res = await fetch(url);
	if (res.status === 401) {
		redirect(307, '/');
	}
	if (!res.ok) {
		throw new Error(`${url}: ${res.status} ${res.statusText}`);
	}
	return res.json();
}

export async function postJSON<T>(url: string, body: unknown): Promise<T> {
	const res = await post(url, body);
	return res.json();
}

export async function del(url: string, body: unknown): Promise<void> {
	await send('DELETE', url, body);
}

export async function putJSON(url: string, body: unknown): Promise<void> {
	await send('PUT', url, body);
}

export async function patchJSON(url: string, body: unknown): Promise<void> {
	await send('PATCH', url, body);
}

async function send(method: string, url: string, body: unknown): Promise<void> {
	const res = await fetch(url, {
		method,
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(body)
	});
	if (!res.ok) {
		const { error } = await res.json().catch(() => ({ error: res.statusText }));
		throw new Error(error);
	}
}

export async function post(url: string, body?: unknown): Promise<Response> {
	const res = await fetch(url, {
		method: 'POST',
		headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	if (!res.ok) {
		const { error } = await res.json().catch(() => ({ error: res.statusText }));
		throw new Error(error);
	}
	return res;
}
