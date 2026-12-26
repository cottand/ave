import { getJSON, type Catalog, type ChatDetail, type Rule } from '#lib/api.ts';
import type { LayoutLoad } from './$types';

// What only the user changes, so it isn't refetched each time the agent does
// something.
export const load: LayoutLoad = async ({ fetch, params, depends }) => {
	depends('app:chat-settings');
	const [chat, catalog, settings, rules] = await Promise.all([
		getJSON<ChatDetail>(fetch, `/api/chats/${params.id}`),
		getJSON<Catalog>(fetch, '/api/agent'),
		getJSON<Record<string, string>>(fetch, `/api/chats/${params.id}/settings`),
		getJSON<Rule[]>(fetch, `/api/chats/${params.id}/rules`)
	]);
	return { chat, catalog, settings, rules };
};
