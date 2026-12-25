import { getJSON, type Catalog, type ChatDetail, type Message, type Rule, type Turn, type Wakeup } from '#lib/api.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch, params, depends }) => {
	depends('app:chat');
	const [chat, messages, turns, catalog, settings, rules, wakeups] = await Promise.all([
		getJSON<ChatDetail>(fetch, `/api/chats/${params.id}`),
		getJSON<Message[]>(fetch, `/api/chats/${params.id}/messages`),
		getJSON<Turn[]>(fetch, `/api/chats/${params.id}/turns`),
		getJSON<Catalog>(fetch, '/api/agent'),
		getJSON<Record<string, string>>(fetch, `/api/chats/${params.id}/settings`),
		getJSON<Rule[]>(fetch, `/api/chats/${params.id}/rules`),
		getJSON<Wakeup[]>(fetch, `/api/chats/${params.id}/wakeups`)
	]);
	return { chatId: params.id, chat, messages, turns, catalog, settings, rules, wakeups };
};
