// The service worker only shows push notifications. It caches nothing and has
// no fetch handler, so pages always come from the server.
import { self } from '$app/service-worker';

// What the server sends (internal/push).
type Payload = {
	title: string;
	body: string;
	url: string;
};

// Take over right away: there is no cached state that a new version could break.
self.addEventListener('install', () => {
	self.skipWaiting();
});

self.addEventListener('push', (event) => {
	if (!event.data) return;
	const { title, body, url }: Payload = event.data.json();
	// Always show it, even with the app open: iOS drops the subscriptions of
	// apps that receive pushes silently. The server skips chats on screen.
	const options: NotificationOptions & { renotify: boolean } = {
		body,
		icon: '/icon-192.png',
		// Android draws the badge in the status bar from its alpha channel.
		badge: '/badge-96.png',
		// A chat's newer notification replaces its older one, and still alerts.
		tag: url,
		renotify: true,
		data: { url }
	};
	event.waitUntil(self.registration.showNotification(title, options));
});

self.addEventListener('notificationclick', (event) => {
	event.notification.close();
	event.waitUntil(open(event.notification.data.url));
});

// open shows the chat in a window that already has it, or in a new one.
async function open(url: string) {
	const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
	const existing = windows.find((w) => new URL(w.url).pathname === url);
	if (existing) {
		await existing.focus();
	} else {
		await self.clients.openWindow(url);
	}
}
