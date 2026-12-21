import { error, redirect } from '@sveltejs/kit';
import { getJSON, type Chat } from '#lib/api.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch }) => {
	const chats = await getJSON<Chat[]>(fetch, '/api/chats');
	if (chats.length === 0) {
		error(404, 'No chats');
	}
	redirect(307, `/chats/${chats[0].id}`);
};
