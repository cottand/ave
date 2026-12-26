<script lang="ts">
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import PlugIcon from '@lucide/svelte/icons/plug';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import XIcon from '@lucide/svelte/icons/x';
	import { del, getJSON, post, postJSON, putJSON, type MCPServer, type Secret } from '#lib/api.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';

	let { chatId, notice = null }: { chatId: string; notice?: { server: string; error?: string } | null } = $props();

	type Draft = Omit<MCPServer, 'id' | 'headers'> & { id?: string; headers: { key: string; value: string }[] };

	let secrets = $state<Secret[] | null>(null);
	let servers = $state<MCPServer[] | null>(null);
	let error = $state('');
	let newSecret = $state<{ name: string; value: string } | null>(null);
	let draft = $state<Draft | null>(null);
	// tested holds each server's Test result: its tools, or an error.
	let tested = $state<Record<string, { tools?: string[]; error?: string; busy?: boolean }>>({});

	async function load() {
		try {
			[secrets, servers] = await Promise.all([
				getJSON<Secret[]>(fetch, `/api/chats/${chatId}/secrets`),
				getJSON<MCPServer[]>(fetch, `/api/chats/${chatId}/mcp`)
			]);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}

	$effect(() => {
		load();
	});

	async function act(fn: () => Promise<unknown>) {
		error = '';
		try {
			await fn();
			await load();
			return true;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			return false;
		}
	}

	async function saveSecret() {
		if (!newSecret) return;
		const body = newSecret;
		if (await act(() => postJSON(`/api/chats/${chatId}/secrets`, body))) newSecret = null;
	}

	function edit(server?: MCPServer) {
		draft = server
			? { ...server, headers: Object.entries(server.headers).map(([key, value]) => ({ key, value })) }
			: {
					name: '',
					url: '',
					transport: 'streamable_http',
					headers: [],
					authHeader: 'Authorization',
					authPrefix: 'Bearer ',
					secretId: null,
					oauth: false,
					oauthClientId: '',
					oauthScopes: '',
					enabled: true,
					allowedTools: [],
					signedIn: false
				};
	}

	function toBody(d: Draft | MCPServer) {
		const headers = Array.isArray(d.headers)
			? Object.fromEntries(d.headers.filter((h) => h.key.trim()).map((h) => [h.key.trim(), h.value]))
			: d.headers;
		return { ...d, headers };
	}

	async function saveDraft() {
		if (!draft) return;
		const d = draft;
		const ok = await act(() =>
			d.id ? putJSON(`/api/chats/${chatId}/mcp/${d.id}`, toBody(d)) : postJSON(`/api/chats/${chatId}/mcp`, toBody(d))
		);
		if (ok) draft = null;
	}

	async function test(server: MCPServer) {
		tested[server.id] = { busy: true };
		try {
			const res = await post(`/api/chats/${chatId}/mcp/${server.id}/test`);
			tested[server.id] = await res.json();
		} catch (e) {
			tested[server.id] = { error: e instanceof Error ? e.message : String(e) };
		}
	}

	// signIn sends the browser to the server's sign-in, which returns to the
	// chat.
	async function signIn(server: MCPServer) {
		error = '';
		try {
			const { url } = await postJSON<{ url: string }>(`/api/chats/${chatId}/mcp/${server.id}/oauth`, {});
			location.assign(url);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}

	function toggleAllowed(name: string) {
		if (!draft) return;
		draft.allowedTools = draft.allowedTools.includes(name)
			? draft.allowedTools.filter((t) => t !== name)
			: [...draft.allowedTools, name];
	}

	const secretName = (id: string | null) => secrets?.find((s) => s.id === id)?.name;
</script>

{#snippet serverForm(d: Draft)}
	<div class="border-border flex flex-col gap-2 rounded-lg border p-3 text-sm">
		<div class="grid grid-cols-1 gap-2 sm:grid-cols-[8rem_1fr]">
			<Input bind:value={d.name} placeholder="name, e.g. github" aria-label="Name" />
			<Input bind:value={d.url} placeholder="https://example.com/mcp" aria-label="URL" />
		</div>
		<div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
			<Select.Root type="single" bind:value={d.transport}>
				<Select.Trigger aria-label="Transport">{d.transport === 'sse' ? 'SSE' : 'Streamable HTTP'}</Select.Trigger>
				<Select.Content>
					<Select.Item value="streamable_http" label="Streamable HTTP">Streamable HTTP</Select.Item>
					<Select.Item value="sse" label="SSE">SSE</Select.Item>
				</Select.Content>
			</Select.Root>
			<Select.Root type="single" value={d.oauth ? 'oauth' : 'secret'} onValueChange={(v) => (d.oauth = v === 'oauth')}>
				<Select.Trigger aria-label="Authentication">{d.oauth ? 'Sign in with OAuth' : 'Secret in a header'}</Select.Trigger>
				<Select.Content>
					<Select.Item value="secret" label="Secret in a header">Secret in a header</Select.Item>
					<Select.Item value="oauth" label="Sign in with OAuth">Sign in with OAuth</Select.Item>
				</Select.Content>
			</Select.Root>
		</div>
		<div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
			{#if d.oauth}
				<Input bind:value={d.oauthClientId} placeholder="Client ID (optional)" aria-label="OAuth client ID" />
			{/if}
			<Select.Root
				type="single"
				value={d.secretId ?? 'none'}
				onValueChange={(v) => (d.secretId = v === 'none' ? null : v)}
			>
				<Select.Trigger aria-label={d.oauth ? 'Client secret' : 'Secret'}>
					{secretName(d.secretId) ?? (d.oauth ? 'No client secret' : 'No secret')}
				</Select.Trigger>
				<Select.Content>
					<Select.Item value="none" label="None">None</Select.Item>
					{#each secrets ?? [] as secret (secret.id)}
						<Select.Item value={secret.id} label={secret.name}>{secret.name}</Select.Item>
					{/each}
				</Select.Content>
			</Select.Root>
			{#if d.oauth}
				<Input bind:value={d.oauthScopes} placeholder="Scopes (optional)" aria-label="OAuth scopes" class="sm:col-span-2" />
			{:else}
				<div class="flex gap-2">
					<Input bind:value={d.authHeader} placeholder="Authorization" aria-label="Auth header" />
					<Input bind:value={d.authPrefix} placeholder="Bearer " aria-label="Auth prefix" class="w-24" />
				</div>
			{/if}
		</div>
		{#if d.oauth}
			<p class="text-muted-foreground text-xs">
				Leave the client ID empty to register ave with the server automatically. Save, then sign in from the list.
			</p>
		{/if}
		{#each d.headers as header, i (i)}
			<div class="flex gap-2">
				<Input bind:value={header.key} placeholder="Header" aria-label="Header name" />
				<Input bind:value={header.value} placeholder="Value" aria-label="Header value" />
				<Button size="icon-sm" variant="ghost" aria-label="Remove header" onclick={() => d.headers.splice(i, 1)}>
					<XIcon />
				</Button>
			</div>
		{/each}
		<div class="flex flex-wrap items-center justify-between gap-2">
			<div class="flex items-center gap-3">
				<Button size="xs" variant="ghost" onclick={() => d.headers.push({ key: '', value: '' })}>
					<PlusIcon /> Header
				</Button>
				<label class="flex items-center gap-1.5 text-xs">
					<input type="checkbox" bind:checked={d.enabled} /> Enabled
				</label>
			</div>
			<div class="flex gap-2">
				<Button size="sm" variant="ghost" onclick={() => (draft = null)}>Cancel</Button>
				<Button size="sm" disabled={!d.name || !d.url} onclick={saveDraft}>Save</Button>
			</div>
		</div>
		{#if d.id && tested[d.id]?.tools}
			<div class="flex flex-col gap-1">
				<p class="text-muted-foreground text-xs">
					Tools the agent gets {d.allowedTools.length === 0 ? '(all, until you pick some)' : ''}:
				</p>
				<div class="flex flex-wrap gap-1.5">
					{#each tested[d.id].tools ?? [] as name (name)}
						<Button
							size="xs"
							variant={d.allowedTools.length === 0 || d.allowedTools.includes(name) ? 'secondary' : 'ghost'}
							aria-pressed={d.allowedTools.includes(name)}
							onclick={() => toggleAllowed(name)}
						>
							{name}
						</Button>
					{/each}
				</div>
			</div>
		{/if}
	</div>
{/snippet}

<div class="flex min-h-0 flex-col gap-5 overflow-y-auto">
	<p class="text-muted-foreground text-sm">
		Connect MCP servers to give the agent their tools in this chat. Credentials go in secrets, which the agent never
		sees.
	</p>
	{#if notice?.error}
		<p class="text-destructive text-sm">
			Couldn't sign in{notice.server ? ` to ${notice.server}` : ''}: {notice.error}
		</p>
	{:else if notice}
		<p class="text-sm">Signed in to {notice.server}.</p>
	{/if}
	{#if error}
		<p class="text-destructive text-sm">{error}</p>
	{/if}
	{#if secrets === null || servers === null}
		<Spinner />
	{:else}
		<section class="flex flex-col gap-2">
			<div class="flex items-center justify-between">
				<h3 class="text-sm font-medium">MCP servers</h3>
				<Button size="xs" variant="ghost" onclick={() => edit()}><PlusIcon /> Add</Button>
			</div>
			{#if draft && !draft.id}
				{@render serverForm(draft)}
			{/if}
			<ul class="flex flex-col gap-1.5">
				{#each servers as server (server.id)}
					{#if draft?.id === server.id}
						<li>{@render serverForm(draft)}</li>
					{:else}
						<li class="hover:bg-muted/60 flex flex-col gap-1 rounded-md px-2 py-1.5 text-sm">
							<div class="flex items-center gap-2">
								<PlugIcon class="text-muted-foreground size-4 shrink-0" />
								<div class="min-w-0 flex-1">
									<span class="font-medium">{server.name}</span>
									<span class="text-muted-foreground ms-1 truncate font-mono text-xs">{server.url}</span>
								</div>
								<label class="text-muted-foreground flex items-center gap-1 text-xs">
									<input
										type="checkbox"
										checked={server.enabled}
										aria-label={`Enable ${server.name}`}
										onchange={() =>
											act(() => putJSON(`/api/chats/${chatId}/mcp/${server.id}`, { ...toBody(server), enabled: !server.enabled }))}
									/>
									on
								</label>
								{#if server.oauth}
									<Button size="xs" variant={server.signedIn ? 'ghost' : 'secondary'} onclick={() => signIn(server)}>
										{server.signedIn ? 'Sign in again' : 'Sign in'}
									</Button>
								{/if}
								<Button size="xs" variant="ghost" disabled={tested[server.id]?.busy} onclick={() => test(server)}>Test</Button>
								<button type="button" class="text-muted-foreground hover:text-foreground rounded p-1" aria-label="Edit" onclick={() => edit(server)}>
									<PencilIcon class="size-3.5" />
								</button>
								<button
									type="button"
									class="text-muted-foreground hover:text-destructive rounded p-1"
									aria-label="Delete"
									onclick={() => act(() => del(`/api/chats/${chatId}/mcp/${server.id}`, undefined))}
								>
									<XIcon class="size-3.5" />
								</button>
							</div>
							{#if server.oauth}
								<span class="text-muted-foreground ps-6 text-xs">
									{#if server.signedIn}
										Signed in ·
										<button
											type="button"
											class="hover:text-foreground underline underline-offset-4"
											onclick={() => act(() => del(`/api/chats/${chatId}/mcp/${server.id}/oauth`, undefined))}
										>
											Sign out
										</button>
									{:else}
										Not signed in: the agent can't use it yet.
									{/if}
								</span>
							{/if}
							{#if tested[server.id]?.busy}
								<span class="text-muted-foreground ps-6 text-xs">Connecting…</span>
							{:else if tested[server.id]?.error}
								<span class="text-destructive ps-6 text-xs">{tested[server.id].error}</span>
							{:else if tested[server.id]?.tools}
								<span class="text-muted-foreground ps-6 text-xs">
									Connected: {tested[server.id].tools?.join(', ')}
								</span>
							{/if}
						</li>
					{/if}
				{:else}
					{#if !draft}
						<li class="text-muted-foreground px-2 text-sm">No MCP servers yet.</li>
					{/if}
				{/each}
			</ul>
		</section>

		<section class="flex flex-col gap-2">
			<div class="flex items-center justify-between">
				<h3 class="text-sm font-medium">Secrets</h3>
				<Button size="xs" variant="ghost" onclick={() => (newSecret = { name: '', value: '' })}><PlusIcon /> Add</Button>
			</div>
			{#if newSecret}
				<div class="border-border flex flex-col gap-2 rounded-lg border p-3 sm:flex-row">
					<Input bind:value={newSecret.name} placeholder="Name, e.g. GitHub token" aria-label="Secret name" />
					<Input bind:value={newSecret.value} type="password" autocomplete="off" placeholder="Value" aria-label="Secret value" />
					<div class="flex gap-2">
						<Button size="sm" variant="ghost" onclick={() => (newSecret = null)}>Cancel</Button>
						<Button size="sm" disabled={!newSecret.name.trim() || !newSecret.value} onclick={saveSecret}>Save</Button>
					</div>
				</div>
			{/if}
			<ul class="flex flex-col gap-1.5">
				{#each secrets as secret (secret.id)}
					<li class="hover:bg-muted/60 flex items-center gap-2 rounded-md px-2 py-1.5 text-sm">
						<span class="min-w-0 flex-1 truncate">{secret.name}</span>
						<span class="text-muted-foreground font-mono text-xs">••••••</span>
						<button
							type="button"
							class="text-muted-foreground hover:text-destructive rounded p-1"
							aria-label={`Delete ${secret.name}`}
							onclick={() => act(() => del(`/api/chats/${chatId}/secrets/${secret.id}`, undefined))}
						>
							<XIcon class="size-3.5" />
						</button>
					</li>
				{:else}
					{#if !newSecret}
						<li class="text-muted-foreground px-2 text-sm">No secrets yet.</li>
					{/if}
				{/each}
			</ul>
		</section>
	{/if}
</div>
