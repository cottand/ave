export type Chat = {
	id: string;
	createdAt: string;
};

export type Login = {
	user: { id: string; name: string };
	chatId: string;
};

export type ChatDetail = {
	id: string;
	user: { id: string; name: string } | null;
};

export type Message = {
	id: string;
	kind: 'user' | 'bot';
	timestamp: string;
	text: string;
	author: { id: string; name: string };
	citations: Citation[];
	steps: Step[];
	// turnId is the turn that produced a bot message.
	turnId?: string;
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

export async function getJSON<T>(fetch: typeof globalThis.fetch, url: string): Promise<T> {
	const res = await fetch(url);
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
	const res = await fetch(url, {
		method: 'DELETE',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(body)
	});
	if (!res.ok) {
		const { error } = await res.json().catch(() => ({ error: res.statusText }));
		throw new Error(error);
	}
}

export async function putJSON(url: string, body: unknown): Promise<void> {
	const res = await fetch(url, {
		method: 'PUT',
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
