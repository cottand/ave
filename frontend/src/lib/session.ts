// The signed-in user's name, remembered by this browser. There is no
// authentication yet: the name is all a login is.
const key = 'ave.user';

export function savedName(): string | null {
	try {
		return localStorage.getItem(key);
	} catch {
		return null;
	}
}

export function saveName(name: string) {
	try {
		localStorage.setItem(key, name);
	} catch {
		// Without storage the user just logs in again next time.
	}
}

export function forgetName() {
	try {
		localStorage.removeItem(key);
	} catch {
		// Nothing was remembered.
	}
}
