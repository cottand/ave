import { getJSON, type Message, type Turn } from '#lib/api.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch, params, depends }) => {
	depends('app:chat');
	const [messages, turns] = await Promise.all([
		getJSON<Message[]>(fetch, `/api/chats/${params.id}/messages`),
		getJSON<Turn[]>(fetch, `/api/chats/${params.id}/turns`)
	]);
	return { chatId: params.id, messages, turns };
};
