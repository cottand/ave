import { getJSON, type Message, type Turn, type Wakeup } from '#lib/api.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch, params, depends }) => {
	depends('app:chat');
	const [messages, turns, wakeups] = await Promise.all([
		getJSON<Message[]>(fetch, `/api/chats/${params.id}/messages`),
		getJSON<Turn[]>(fetch, `/api/chats/${params.id}/turns`),
		getJSON<Wakeup[]>(fetch, `/api/chats/${params.id}/wakeups`)
	]);
	return { chatId: params.id, messages, turns, wakeups };
};
