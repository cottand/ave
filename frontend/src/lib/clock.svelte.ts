// A clock shared by everything that shows relative times, ticking often enough
// for "x minutes ago" to stay right.
export const clock = $state({ now: Date.now() });

if (typeof window !== 'undefined') {
	setInterval(() => (clock.now = Date.now()), 30_000);
}

const units: [Intl.RelativeTimeFormatUnit, number][] = [
	['year', 365 * 24 * 3600],
	['month', 30 * 24 * 3600],
	['week', 7 * 24 * 3600],
	['day', 24 * 3600],
	['hour', 3600],
	['minute', 60]
];

const relative = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' });

// relativeTime formats a time as e.g. "4 minutes ago" or "yesterday".
export function relativeTime(date: Date, now: number) {
	const seconds = Math.round((date.getTime() - now) / 1000);
	if (Math.abs(seconds) < 60) {
		return 'just now';
	}
	for (const [unit, size] of units) {
		if (Math.abs(seconds) >= size) {
			return relative.format(Math.round(seconds / size), unit);
		}
	}
	return 'just now';
}
