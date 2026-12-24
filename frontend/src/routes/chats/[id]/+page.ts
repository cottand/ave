import { getJSON, type Catalog, type Message, type Rule, type Turn } from '#lib/api.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch, params, depends }) => {
	depends('app:chat');
	const [messages, turns, catalog, settings, rules] = await Promise.all([
		getJSON<Message[]>(fetch, `/api/chats/${params.id}/messages`),
		getJSON<Turn[]>(fetch, `/api/chats/${params.id}/turns`),
		getJSON<Catalog>(fetch, '/api/agent'),
		getJSON<Record<string, string>>(fetch, `/api/chats/${params.id}/settings`),
		getJSON<Rule[]>(fetch, `/api/chats/${params.id}/rules`)
	]);
	return { chatId: params.id, messages, turns, catalog, settings, rules };
};
