// Push notifications on this device. The browser's subscription is what says
// they are on; the server is told about it whenever a chat opens.
import { del, getJSON, putJSON } from '#lib/api.ts';

export type PushState =
	| 'unsupported'
	// iOS only has push in web apps installed to the Home Screen.
	| 'needs-install'
	// The user denied permission, which only browser settings can undo.
	| 'blocked'
	| 'off'
	| 'on';

function supported() {
	return 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
}

function isIOS() {
	// iPads say they are Macs, but Macs have no touch screen.
	return (
		/iPhone|iPad|iPod/.test(navigator.userAgent) ||
		(navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)
	);
}

function installed() {
	return matchMedia('(display-mode: standalone)').matches;
}

// syncPush returns whether notifications are on here. If they are, it registers
// the device for the chat's owner again, since the user may have switched or
// the server may have lost it.
export async function syncPush(chatId: string): Promise<PushState> {
	if (!supported()) return isIOS() && !installed() && isSecureContext ? 'needs-install' : 'unsupported';
	if (Notification.permission === 'denied') return 'blocked';
	const { pushManager } = await navigator.serviceWorker.ready;
	if (Notification.permission !== 'granted' || !(await pushManager.getSubscription())) return 'off';
	await subscribe(chatId);
	return 'on';
}

// enablePush must be called from a click: iOS only asks for permission then.
export async function enablePush(chatId: string): Promise<PushState> {
	const permission = await Notification.requestPermission();
	if (permission !== 'granted') return permission === 'denied' ? 'blocked' : 'off';
	try {
		await subscribe(chatId);
	} catch (e) {
		// Don't look enabled when the server doesn't know the device.
		await (await subscription())?.unsubscribe();
		throw e;
	}
	return 'on';
}

export async function disablePush(): Promise<PushState> {
	const sub = await subscription();
	if (sub) {
		await sub.unsubscribe();
		await forget(sub);
	}
	return 'off';
}

// detachPush stops the current user's notifications here but keeps them on for
// whoever logs in next, whose chat registers the device again.
export async function detachPush() {
	const sub = await subscription();
	if (sub) await forget(sub);
}

// clearNotifications dismisses the chat's notifications, once it is on screen.
export async function clearNotifications(chatId: string) {
	if (!supported()) return;
	const registration = await navigator.serviceWorker.getRegistration();
	const shown = (await registration?.getNotifications({ tag: `/chats/${chatId}` })) ?? [];
	for (const n of shown) n.close();
}

async function subscription() {
	if (!supported()) return null;
	const registration = await navigator.serviceWorker.getRegistration();
	return (await registration?.pushManager.getSubscription()) ?? null;
}

async function subscribe(chatId: string) {
	const { pushManager } = await navigator.serviceWorker.ready;
	const { publicKey } = await getJSON<{ publicKey: string }>(fetch, '/api/push/key');
	const key = decodeBase64Url(publicKey);

	let sub = await pushManager.getSubscription();
	if (sub && !sameKey(sub.options.applicationServerKey, key)) {
		// The server has new keys (e.g. its database was recreated), and can't
		// push to subscriptions made with the old ones.
		await sub.unsubscribe();
		sub = null;
	}
	sub ??= await pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
	await putJSON(`/api/chats/${chatId}/push/subscriptions`, sub);
}

async function forget(sub: PushSubscription) {
	try {
		await del('/api/push/subscriptions', { endpoint: sub.endpoint });
	} catch {
		// If the device unsubscribed, the server finds out on its next push.
	}
}

function decodeBase64Url(s: string) {
	return Uint8Array.from(atob(s.replaceAll('-', '+').replaceAll('_', '/')), (c) => c.charCodeAt(0));
}

function sameKey(a: ArrayBuffer | null, b: Uint8Array) {
	// Browsers that don't tell the key get the benefit of the doubt.
	if (!a) return true;
	const bytes = new Uint8Array(a);
	return bytes.length === b.length && bytes.every((v, i) => v === b[i]);
}
