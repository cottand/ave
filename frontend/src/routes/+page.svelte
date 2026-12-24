<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { postJSON, type Login } from '#lib/api.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { saveName, savedName } from '#lib/session.ts';

	let name = $state('');
	let busy = $state(true);
	let error = $state('');

	async function login(as: string) {
		busy = true;
		error = '';
		try {
			const res = await postJSON<Login>('/api/login', { name: as });
			saveName(res.user.name);
			await goto(`/chats/${res.chatId}`, { replaceState: true });
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			busy = false;
		}
	}

	onMount(() => {
		const saved = savedName();
		if (saved) {
			login(saved);
		} else {
			busy = false;
		}
	});
</script>

<svelte:head>
	<title>ave</title>
</svelte:head>

<div class="flex min-h-dvh items-center justify-center px-4">
	<form
		class="flex w-full max-w-sm flex-col gap-4"
		onsubmit={(e) => {
			e.preventDefault();
			if (name.trim()) login(name.trim());
		}}
	>
		<div class="flex flex-col gap-1">
			<h1 class="text-lg font-medium">Welcome to ave</h1>
			<p class="text-muted-foreground text-sm">What should we call you?</p>
		</div>
		<Input bind:value={name} placeholder="Your name" aria-label="Your name" maxlength={64} disabled={busy} autofocus />
		{#if error}
			<p class="text-destructive text-sm">{error}</p>
		{/if}
		<Button type="submit" disabled={busy || !name.trim()}>Continue</Button>
	</form>
</div>
