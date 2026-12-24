export type Chat = {
	id: string;
	createdAt: string;
};

export type Message = {
	id: string;
	kind: 'user' | 'bot';
	timestamp: string;
	text: string;
	author: { id: string; name: string };
	citations: Citation[];
	steps: Step[];
	model?: string;
	effort?: string;
};

export type Catalog = {
	kind: string;
	modelSetting: string;
	effortSetting: string;
	models: { id: string; label: string }[];
	defaultModel: string;
	efforts: string[] | null;
	defaultEffort: string;
};

export type Step = {
	tool: string;
	label: string;
};

export type Citation = {
	url: string;
	title: string;
	citedText: string;
};

export type Turn = {
	id: string;
	status: 'pending' | 'running' | 'failed';
	error?: string;
	createdAt: string;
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
