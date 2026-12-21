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
};

export async function getJSON<T>(fetch: typeof globalThis.fetch, url: string): Promise<T> {
	const res = await fetch(url);
	if (!res.ok) {
		throw new Error(`${url}: ${res.status} ${res.statusText}`);
	}
	return res.json();
}

export async function postJSON<T>(url: string, body: unknown): Promise<T> {
	const res = await fetch(url, {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(body)
	});
	if (!res.ok) {
		const { error } = await res.json().catch(() => ({ error: res.statusText }));
		throw new Error(error);
	}
	return res.json();
}
