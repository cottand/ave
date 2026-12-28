<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { postJSON, type Login, type SignupStatus } from '#lib/api.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';

	let mode = $state<'signin' | 'signup'>('signin');
	let signup = $state<SignupStatus>({ open: false, firstUser: false });
	let name = $state('');
	let password = $state('');
	let confirm = $state('');
	let busy = $state(true);
	let error = $state('');
	let accessEmail = $state('');

	const mismatch = $derived(mode === 'signup' && confirm !== '' && confirm !== password);
	// Through Cloudflare Access a new account needs no password: Access signs
	// it in, and a password only allows signing in without Access.
	const passwordOptional = $derived(mode === 'signup' && accessEmail !== '');
	const ready = $derived(
		name.trim() !== '' &&
			(mode === 'signin'
				? password !== ''
				: (password === '' && passwordOptional) || (password !== '' && confirm === password))
	);

	async function submit() {
		busy = true;
		error = '';
		try {
			const res = await postJSON<Login>(mode === 'signup' ? '/api/signup' : '/api/login', {
				name: name.trim(),
				password
			});
			await goto(`/chats/${res.chatId}`, { replaceState: true });
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			busy = false;
		}
	}

	function switchTo(next: 'signin' | 'signup') {
		mode = next;
		error = '';
		confirm = '';
		if (next === 'signup' && accessEmail && name === '') name = accessEmail.split('@')[0];
	}

	// A browser that is still signed in goes straight to its chat. A new
	// instance starts on creating its first account.
	onMount(async () => {
		const me = await fetch('/api/me');
		if (me.ok) {
			const login: Login = await me.json();
			await goto(`/chats/${login.chatId}`, { replaceState: true });
			return;
		}
		accessEmail = (await me.json().catch(() => ({}))).accessEmail ?? '';
		const res = await fetch('/api/signup');
		if (res.ok) {
			signup = await res.json();
			if (signup.firstUser) switchTo('signup');
		}
		busy = false;
	});
</script>

<div class="flex min-h-dvh items-center justify-center px-4">
	<form
		class="flex w-full max-w-sm flex-col gap-4"
		onsubmit={(e) => {
			e.preventDefault();
			if (ready) submit();
		}}
	>
		<div class="flex flex-col gap-1">
			{#if mode === 'signin'}
				<h1 class="text-lg font-medium">Sign in to ave</h1>
				<p class="text-muted-foreground text-sm">
					{#if accessEmail}
						You're signed in to Cloudflare as {accessEmail}. Sign in once with your ave name and password to link
						that email to your account.
					{:else}
						Use your name and password.
					{/if}
				</p>
			{:else}
				<h1 class="text-lg font-medium">Create an account</h1>
				<p class="text-muted-foreground text-sm">
					{#if signup.firstUser}
						This is a new ave. The first account is yours; after it, sign-ups close unless the server allows them.
					{:else if accessEmail}
						Pick a name. Your account is linked to your Cloudflare email.
					{:else}
						Pick a name and a password of at least 8 characters.
					{/if}
				</p>
			{/if}
		</div>
		{#if mode === 'signup' && accessEmail}
			<div class="flex flex-col gap-1">
				<Input value={accessEmail} aria-label="Email" class="bg-muted/50" readonly tabindex={-1} />
				<p class="text-muted-foreground text-xs">From Cloudflare Access.</p>
			</div>
		{/if}
		<Input
			bind:value={name}
			placeholder="Your name"
			aria-label="Your name"
			autocomplete="username"
			maxlength={64}
			disabled={busy}
			autofocus
		/>
		<Input
			bind:value={password}
			type="password"
			placeholder={passwordOptional ? 'Password (optional)' : 'Password'}
			aria-label="Password"
			autocomplete={mode === 'signup' ? 'new-password' : 'current-password'}
			maxlength={256}
			disabled={busy}
		/>
		{#if passwordOptional}
			<p class="text-muted-foreground -mt-2 text-xs">Only needed to sign in without Cloudflare.</p>
		{/if}
		{#if mode === 'signup' && (!passwordOptional || password !== '')}
			<Input
				bind:value={confirm}
				type="password"
				placeholder="Confirm password"
				aria-label="Confirm password"
				autocomplete="new-password"
				maxlength={256}
				disabled={busy}
			/>
			{#if mismatch}
				<p class="text-destructive text-sm">The passwords don't match.</p>
			{/if}
		{/if}
		{#if error}
			<p class="text-destructive text-sm">{error}</p>
		{/if}
		<Button type="submit" disabled={busy || !ready}>
			{mode === 'signup' ? 'Create account' : 'Sign in'}
		</Button>
		{#if mode === 'signin' && signup.open}
			<p class="text-muted-foreground text-center text-sm">
				New here?
				<button type="button" class="hover:text-foreground underline underline-offset-4" onclick={() => switchTo('signup')}>
					Create an account
				</button>
			</p>
		{:else if mode === 'signup' && !signup.firstUser}
			<p class="text-muted-foreground text-center text-sm">
				Already have an account?
				<button type="button" class="hover:text-foreground underline underline-offset-4" onclick={() => switchTo('signin')}>
					Sign in
				</button>
			</p>
		{/if}
	</form>
</div>
