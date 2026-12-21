import { getJSON, type Message } from '#lib/api.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch, params }) => {
	const messages = await getJSON<Message[]>(fetch, `/api/chats/${params.id}/messages`);
	return { chatId: params.id, messages };
};
