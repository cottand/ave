<script lang="ts">
	import BriefcaseBusinessIcon from '@lucide/svelte/icons/briefcase-business';
	import CheckIcon from '@lucide/svelte/icons/check';
	import ChevronLeftIcon from '@lucide/svelte/icons/chevron-left';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import GitBranchIcon from '@lucide/svelte/icons/git-branch';
	import NotebookTextIcon from '@lucide/svelte/icons/notebook-text';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import PlugIcon from '@lucide/svelte/icons/plug';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import WrenchIcon from '@lucide/svelte/icons/wrench';
	import XIcon from '@lucide/svelte/icons/x';
	import { del, getJSON, post, postJSON, putJSON, type MCPServer, type Secret } from '#lib/api.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import {
		connectors,
		googleServer,
		googleServices,
		presetServer,
		type ConnectorId,
		type ServerFields
	} from './connectors.ts';

	let { chatId, notice = null }: { chatId: string; notice?: { server: string; error?: string } | null } = $props();

	// Draft is a server being added or edited. preset is the connector it
	// started from; the short form shows only what that connector needs,
	// until advanced asks for every setting. newSecret is a secret to create
	// with the server.
	type Draft = ServerFields & {
		id?: string;
		headers: { key: string; value: string }[];
		preset: ConnectorId;
		googleService: string;
		advanced: boolean;
		newSecret: { name: string; value: string } | null;
	};

	const connectorLabel = (id: ConnectorId) => connectors.find((c) => c.id === id)?.label ?? '';

	let secrets = $state<Secret[] | null>(null);
	let servers = $state<MCPServer[] | null>(null);
	let error = $state('');
	let newSecret = $state<{ name: string; value: string } | null>(null);
	let picking = $state(false);
	let draft = $state<Draft | null>(null);
	let copied = $state(false);
	// tested holds each server's Test result: its tools, or an error.
	let tested = $state<Record<string, { tools?: string[]; error?: string; busy?: boolean }>>({});

	const callbackURL = `${location.origin}/api/oauth/callback`;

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

	function start(preset: ConnectorId) {
		picking = false;
		draft = {
			...presetServer(preset),
			headers: [],
			preset,
			googleService: googleServices[0].id,
			advanced: preset === 'custom',
			newSecret: null
		};
	}

	function edit(server: MCPServer) {
		picking = false;
		draft = {
			...server,
			headers: Object.entries(server.headers).map(([key, value]) => ({ key, value })),
			preset: 'custom',
			googleService: '',
			advanced: true,
			newSecret: null
		};
	}

	function pickGoogleService(d: Draft, id: string) {
		const service = googleServices.find((s) => s.id === id);
		if (!service) return;
		Object.assign(d, googleServer(service), { googleService: id });
	}

	function toBody(d: Draft | MCPServer) {
		const headers = Array.isArray(d.headers)
			? Object.fromEntries(d.headers.filter((h) => h.key.trim()).map((h) => [h.key.trim(), h.value]))
			: d.headers;
		const { preset: _p, googleService: _g, advanced: _a, newSecret: _n, signedIn: _s, ...fields } = d as Draft &
			MCPServer;
		return { ...fields, headers };
	}

	async function saveDraft() {
		if (!draft) return;
		const d = draft;
		const ok = await act(async () => {
			const body = toBody(d);
			if (d.newSecret) {
				const created = await postJSON<Secret>(`/api/chats/${chatId}/secrets`, d.newSecret);
				d.newSecret = null;
				d.secretId = body.secretId = created.id;
			}
			await (d.id ? putJSON(`/api/chats/${chatId}/mcp/${d.id}`, body) : postJSON(`/api/chats/${chatId}/mcp`, body));
		});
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

	async function copyCallback() {
		try {
			await navigator.clipboard.writeText(callbackURL);
			copied = true;
			setTimeout(() => (copied = false), 1500);
		} catch {
			// The URL stays visible to copy by hand.
		}
	}

	function toggleAllowed(name: string) {
		if (!draft) return;
		draft.allowedTools = draft.allowedTools.includes(name)
			? draft.allowedTools.filter((t) => t !== name)
			: [...draft.allowedTools, name];
	}

	const secretName = (id: string | null) => secrets?.find((s) => s.id === id)?.name;
	const hasSecret = (d: Draft) => d.secretId !== null || (d.newSecret !== null && d.newSecret.name.trim() !== '' && d.newSecret.value !== '');

	function canSave(d: Draft) {
		if (!d.name || !d.url) return false;
		if (d.newSecret && !hasSecret(d)) return false;
		if (d.advanced) return true;
		if (d.preset === 'github') return hasSecret(d);
		if (d.preset === 'google') return d.oauthClientId.trim() !== '' && hasSecret(d);
		return true;
	}
</script>

{#snippet connectorIcon(id: ConnectorId, className: string)}
	{#if id === 'notion'}
		<NotebookTextIcon class={className} />
	{:else if id === 'github'}
		<GitBranchIcon class={className} />
	{:else if id === 'google'}
		<BriefcaseBusinessIcon class={className} />
	{:else}
		<WrenchIcon class={className} />
	{/if}
{/snippet}

{#snippet secretPicker(d: Draft, label: string, none: string)}
	<Select.Root
		type="single"
		value={d.newSecret ? 'new' : (d.secretId ?? 'none')}
		onValueChange={(v) => {
			d.newSecret = v === 'new' ? { name: d.newSecret?.name || `${d.name || 'server'} ${label.toLowerCase()}`, value: '' } : null;
			d.secretId = v === 'none' || v === 'new' ? null : v;
		}}
	>
		<Select.Trigger aria-label={label} class="w-full">
			{d.newSecret ? 'New secret' : (secretName(d.secretId) ?? none)}
		</Select.Trigger>
		<Select.Content>
			<Select.Item value="none" label={none}>{none}</Select.Item>
			{#each secrets ?? [] as secret (secret.id)}
				<Select.Item value={secret.id} label={secret.name}>{secret.name}</Select.Item>
			{/each}
			<Select.Item value="new" label="New secret">New secret…</Select.Item>
		</Select.Content>
	</Select.Root>
	{#if d.newSecret}
		<div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
			<Input bind:value={d.newSecret.name} placeholder="Secret name" aria-label="New secret name" />
			<Input
				bind:value={d.newSecret.value}
				type="password"
				autocomplete="off"
				placeholder={label}
				aria-label="New secret value"
			/>
		</div>
	{/if}
{/snippet}

{#snippet callbackHint()}
	<div class="flex min-w-0 items-center gap-1.5">
		<code class="bg-muted min-w-0 truncate rounded px-1.5 py-0.5 text-xs">{callbackURL}</code>
		<Button size="icon-xs" variant="ghost" aria-label="Copy the redirect URI" onclick={copyCallback}>
			{#if copied}<CheckIcon />{:else}<CopyIcon />{/if}
		</Button>
	</div>
{/snippet}

{#snippet presetForm(d: Draft)}
	{#if d.preset === 'notion'}
		<Input bind:value={d.name} placeholder="Name" aria-label="Name" />
		<p class="text-muted-foreground text-xs">Save, then sign in with your Notion account from the list.</p>
	{:else if d.preset === 'github'}
		<Input bind:value={d.name} placeholder="Name" aria-label="Name" />
		{@render secretPicker(d, 'Personal access token', 'Pick a token')}
		<p class="text-muted-foreground text-xs">
			Create a token on
			<a class="underline underline-offset-4" href="https://github.com/settings/personal-access-tokens/new" target="_blank" rel="noreferrer">
				GitHub
			</a>
			with access to the repositories the agent should use. It is sent as a bearer token.
		</p>
	{:else if d.preset === 'google'}
		<div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
			<Select.Root type="single" value={d.googleService} onValueChange={(v) => pickGoogleService(d, v)}>
				<Select.Trigger aria-label="Google service" class="w-full">
					{googleServices.find((s) => s.id === d.googleService)?.label ?? 'Service'}
				</Select.Trigger>
				<Select.Content>
					{#each googleServices as service (service.id)}
						<Select.Item value={service.id} label={service.label}>{service.label}</Select.Item>
					{/each}
				</Select.Content>
			</Select.Root>
			<Input bind:value={d.name} placeholder="Name" aria-label="Name" />
		</div>
		<Input bind:value={d.oauthClientId} placeholder="OAuth client ID" aria-label="OAuth client ID" />
		{@render secretPicker(d, 'Client secret', 'Pick the client secret')}
		<ol class="text-muted-foreground flex list-decimal flex-col gap-1 ps-4 text-xs">
			<li>
				In
				<a
					class="underline underline-offset-4"
					href="https://console.cloud.google.com/auth/clients/create"
					target="_blank"
					rel="noreferrer">Google Cloud</a
				>, enable the service's API and its MCP server, and create a <em>Web application</em> client with
				<em>Use this client for an AI-powered agent</em> selected.
			</li>
			<li>Add this as an authorized redirect URI: {@render callbackHint()}</li>
			<li>Paste the client ID and secret here, save, then sign in from the list.</li>
		</ol>
	{/if}
{/snippet}

{#snippet fullForm(d: Draft)}
	<div class="grid grid-cols-1 gap-2 sm:grid-cols-[8rem_1fr]">
		<Input bind:value={d.name} placeholder="name, e.g. github" aria-label="Name" />
		<Input bind:value={d.url} placeholder="https://example.com/mcp" aria-label="URL" />
	</div>
	<div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
		<Select.Root type="single" bind:value={d.transport}>
			<Select.Trigger aria-label="Transport" class="w-full">{d.transport === 'sse' ? 'SSE' : 'Streamable HTTP'}</Select.Trigger>
			<Select.Content>
				<Select.Item value="streamable_http" label="Streamable HTTP">Streamable HTTP</Select.Item>
				<Select.Item value="sse" label="SSE">SSE</Select.Item>
			</Select.Content>
		</Select.Root>
		<Select.Root type="single" value={d.oauth ? 'oauth' : 'secret'} onValueChange={(v) => (d.oauth = v === 'oauth')}>
			<Select.Trigger aria-label="Authentication" class="w-full">
				{d.oauth ? 'Sign in with OAuth' : 'Secret in a header'}
			</Select.Trigger>
			<Select.Content>
				<Select.Item value="secret" label="Secret in a header">Secret in a header</Select.Item>
				<Select.Item value="oauth" label="Sign in with OAuth">Sign in with OAuth</Select.Item>
			</Select.Content>
		</Select.Root>
	</div>
	{#if d.oauth}
		<Input bind:value={d.oauthClientId} placeholder="Client ID (optional)" aria-label="OAuth client ID" />
		{@render secretPicker(d, 'Client secret', 'No client secret')}
		<Input bind:value={d.oauthScopes} placeholder="Scopes (optional)" aria-label="OAuth scopes" />
		<Input
			bind:value={d.oauthMetadataUrl}
			placeholder="Authorization server metadata URL (optional)"
			aria-label="Authorization server metadata URL"
		/>
		<Input
			bind:value={d.oauthAuthParams}
			placeholder="Extra sign-in parameters, e.g. access_type=offline (optional)"
			aria-label="Extra sign-in parameters"
		/>
		<p class="text-muted-foreground text-xs">
			Leave the client ID empty to register ave with the server automatically. A client you register yourself needs
			this redirect URI:
		</p>
		{@render callbackHint()}
	{:else}
		{@render secretPicker(d, 'Secret', 'No secret')}
		<div class="flex gap-2">
			<Input bind:value={d.authHeader} placeholder="Authorization" aria-label="Auth header" />
			<Input bind:value={d.authPrefix} placeholder="Bearer " aria-label="Auth prefix" class="w-24 shrink-0" />
		</div>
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
	<div class="flex flex-wrap items-center gap-3">
		<Button size="xs" variant="ghost" onclick={() => d.headers.push({ key: '', value: '' })}>
			<PlusIcon /> Header
		</Button>
		<label class="flex items-center gap-1.5 text-xs">
			<input type="checkbox" bind:checked={() => !d.disabled, (on) => (d.disabled = !on)} /> Enabled
		</label>
	</div>
{/snippet}

{#snippet serverForm(d: Draft)}
	<div class="border-border flex flex-col gap-2 rounded-lg border p-3 text-sm">
		{#if !d.id}
			<div class="flex items-center gap-2 font-medium">
				{@render connectorIcon(d.preset, 'text-muted-foreground size-4')}
				{connectorLabel(d.preset)}
			</div>
		{/if}
		{#if d.advanced}
			{@render fullForm(d)}
		{:else}
			{@render presetForm(d)}
		{/if}
		<div class="flex flex-wrap items-center justify-between gap-2 pt-1">
			{#if !d.advanced}
				<Button size="xs" variant="ghost" onclick={() => (d.advanced = true)}>All settings</Button>
			{:else}
				<span></span>
			{/if}
			<div class="flex gap-2">
				<Button size="sm" variant="ghost" onclick={() => (draft = null)}>Cancel</Button>
				<Button size="sm" disabled={!canSave(d)} onclick={saveDraft}>Save</Button>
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

{#snippet picker()}
	<div class="flex flex-col gap-2">
		<div class="flex items-center gap-1">
			<Button size="icon-xs" variant="ghost" aria-label="Back" onclick={() => (picking = false)}>
				<ChevronLeftIcon />
			</Button>
			<span class="text-muted-foreground text-xs">Choose a connector</span>
		</div>
		<div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
			{#each connectors as connector (connector.id)}
				<button
					type="button"
					class="border-border hover:bg-muted/60 flex items-start gap-3 rounded-lg border p-3 text-start"
					onclick={() => start(connector.id)}
				>
					{@render connectorIcon(connector.id, 'text-muted-foreground mt-0.5 size-4 shrink-0')}
					<span class="flex min-w-0 flex-col gap-0.5">
						<span class="text-sm font-medium">{connector.label}</span>
						<span class="text-muted-foreground text-xs">{connector.description}</span>
					</span>
				</button>
			{/each}
		</div>
	</div>
{/snippet}

<div class="flex min-h-0 flex-col gap-5 overflow-y-auto">
	<p class="text-muted-foreground text-sm">
		Connect MCP servers to give the agent their tools in this chat. Credentials go in secrets, which the agent never
		sees.
	</p>
	{#if notice?.error}
		<p class="text-destructive text-sm break-words">
			Couldn't sign in{notice.server ? ` to ${notice.server}` : ''}: {notice.error}
		</p>
	{:else if notice}
		<p class="text-sm">Signed in to {notice.server}.</p>
	{/if}
	{#if error}
		<p class="text-destructive text-sm break-words">{error}</p>
	{/if}
	{#if secrets === null || servers === null}
		<Spinner />
	{:else}
		<section class="flex flex-col gap-2">
			<div class="flex items-center justify-between">
				<h3 class="text-sm font-medium">MCP servers</h3>
				{#if !picking && !(draft && !draft.id)}
					<Button
						size="xs"
						variant="ghost"
						onclick={() => {
							draft = null;
							picking = true;
						}}
					>
						<PlusIcon /> Add
					</Button>
				{/if}
			</div>
			{#if picking}
				{@render picker()}
			{:else if draft && !draft.id}
				{@render serverForm(draft)}
			{/if}
			<ul class="flex flex-col gap-2">
				{#each servers as server (server.id)}
					{#if draft?.id === server.id}
						<li>{@render serverForm(draft)}</li>
					{:else}
						<li class="border-border flex min-w-0 flex-col gap-1.5 rounded-lg border p-2.5 text-sm">
							<div class="flex items-center gap-2">
								<PlugIcon class="text-muted-foreground size-4 shrink-0" />
								<span class="min-w-0 flex-1 truncate font-medium">{server.name}</span>
								<label class="text-muted-foreground flex items-center gap-1 text-xs">
									<input
										type="checkbox"
										checked={!server.disabled}
										aria-label={`Enable ${server.name}`}
										onchange={() =>
											act(() => putJSON(`/api/chats/${chatId}/mcp/${server.id}`, { ...toBody(server), disabled: !server.disabled }))}
									/>
									on
								</label>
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
							<span class="text-muted-foreground truncate ps-6 font-mono text-xs">{server.url}</span>
							<div class="flex flex-wrap items-center gap-x-3 gap-y-1.5 ps-6">
								{#if server.oauth}
									<span class="text-muted-foreground text-xs">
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
											Not signed in yet
										{/if}
									</span>
								{/if}
								<div class="ms-auto flex gap-1.5">
									{#if server.oauth}
										<Button size="xs" variant={server.signedIn ? 'ghost' : 'secondary'} onclick={() => signIn(server)}>
											{server.signedIn ? 'Sign in again' : 'Sign in'}
										</Button>
									{/if}
									<Button size="xs" variant="ghost" disabled={tested[server.id]?.busy} onclick={() => test(server)}>Test</Button>
								</div>
							</div>
							{#if tested[server.id]?.busy}
								<span class="text-muted-foreground ps-6 text-xs">Connecting…</span>
							{:else if tested[server.id]?.error}
								<span class="text-destructive ps-6 text-xs break-words">{tested[server.id].error}</span>
							{:else if tested[server.id]?.tools}
								<span class="text-muted-foreground ps-6 text-xs break-words">
									Connected: {tested[server.id].tools?.join(', ')}
								</span>
							{/if}
						</li>
					{/if}
				{:else}
					{#if !draft && !picking}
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
