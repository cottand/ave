<script lang="ts">
	import BellIcon from '@lucide/svelte/icons/bell';
	import BellOffIcon from '@lucide/svelte/icons/bell-off';
	import BellRingIcon from '@lucide/svelte/icons/bell-ring';
	import { Button } from '#lib/components/ui/button/index.js';
	import { disablePush, enablePush, syncPush, type PushState } from '#lib/push.ts';

	// hint is what the user has to do, or what went wrong, for the page to show.
	let { chatId, hint = $bindable('') }: { chatId: string; hint?: string } = $props();

	let status = $state<PushState>('unsupported');
	let busy = $state(false);

	$effect(() => {
		let current = true;
		syncPush(chatId)
			.then((s) => {
				if (current) status = s;
			})
			.catch((e) => {
				// Still offer the toggle, which reports what goes wrong.
				console.warn('registering for push notifications', e);
				if (current) status = 'off';
			});
		return () => {
			current = false;
		};
	});

	const hints: Partial<Record<PushState, string>> = {
		'needs-install': 'To get notifications, add ave to your Home Screen (Share → Add to Home Screen) and open it there.',
		blocked: 'Notifications are blocked. Allow them for this site in your browser or system settings.'
	};

	async function toggle() {
		const instructions = hints[status] ?? '';
		if (instructions && hint === instructions) {
			// Tapping again dismisses them.
			hint = '';
			return;
		}
		if (status === 'needs-install') {
			hint = instructions;
			return;
		}
		hint = '';
		busy = true;
		try {
			status = status === 'on' ? await disablePush() : await enablePush(chatId);
			hint = hints[status] ?? '';
		} catch (e) {
			hint = `Couldn't change notifications: ${e instanceof Error ? e.message : e}`;
		} finally {
			busy = false;
		}
	}
</script>

{#if status !== 'unsupported'}
	<Button
		size="icon-xs"
		variant={status === 'on' ? 'secondary' : 'ghost'}
		aria-pressed={status === 'on'}
		aria-label="Notifications on this device"
		title={status === 'on' ? 'Turn off notifications on this device' : 'Notify me on this device'}
		disabled={busy}
		onclick={toggle}
	>
		{#if status === 'on'}
			<BellRingIcon />
		{:else if status === 'blocked'}
			<BellOffIcon />
		{:else}
			<BellIcon />
		{/if}
	</Button>
{/if}
