<script lang="ts">
	import ShieldIcon from '@lucide/svelte/icons/shield';
	import { invalidate } from '$app/navigation';
	import { post, type Approval } from '#lib/api.ts';
	import MarkdownCode from '#lib/components/markdown/markdown-code.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as CodeBlock from '#lib/components/ui/code-block/index.js';
	import { Input } from '#lib/components/ui/input/index.js';

	let { chatId, approval }: { chatId: string; approval: Approval } = $props();

	const args = $derived.by((): Record<string, string> => {
		try {
			return JSON.parse(approval.arguments);
		} catch {
			return {};
		}
	});

	const why = $derived(
		approval.by === 'mode'
			? 'Ask mode: changes need your approval.'
			: `Auto mode asked because ${approval.reason || 'it was unsure'}.`
	);

	let message = $state('');
	let busy = $state(false);
	let error = $state('');

	async function answer(decision: 'allow' | 'deny', remember: 'none' | 'tool' | 'exact' = 'none') {
		busy = true;
		error = '';
		try {
			await post(`/api/chats/${chatId}/approvals/${approval.id}`, {
				decision,
				remember,
				message: decision === 'deny' ? message : undefined
			});
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busy = false;
			await invalidate('app:chat');
		}
	}

	function browserQuestion(a: Record<string, string>) {
		switch (a.action) {
			case 'open':
				return `Open ${a.url} in the browser?`;
			case 'click':
				return `Click ${a.ref} in the browser?`;
			case 'click_xy':
				return `Click at ${a.x},${a.y} in the browser?`;
			case 'fill':
				return `Fill ${a.ref} in the browser?`;
			case 'type':
				return `Type into ${a.ref} in the browser?`;
			case 'select':
				return `Pick “${a.text}” in ${a.ref}?`;
			case 'press':
				return `Press ${a.key} in the browser?`;
			case 'eval':
				return 'Run JavaScript in the browser?';
			case 'scroll':
				return 'Scroll the page?';
			case 'back':
				return 'Go back in the browser?';
			case 'reload':
				return 'Reload the page?';
			case 'close':
				return 'Close the browser?';
			default:
				return `Use the browser (${a.action})?`;
		}
	}

	function wakeupQuestion(a: Record<string, string>) {
		const zone = a.timezone ? `, ${a.timezone}` : '';
		if (a.repeat) return `Wake up on a schedule (${a.cron}${zone})?`;
		if (a.delay) return `Wake up in ${a.delay}?`;
		if (a.at) return `Wake up at ${new Date(a.at).toLocaleString()}?`;
		return `Wake up once at the next ${a.cron}${zone}?`;
	}

	function wakeupChange(a: Record<string, string | boolean>) {
		if (a.enabled === false) return 'Stop a wakeup?';
		if (a.enabled === true) return 'Restart a wakeup?';
		return 'Change a wakeup?';
	}

	function lines(s: string | undefined) {
		return (s ?? '').replace(/\n$/, '').split('\n');
	}
</script>

<div class="border-border bg-card flex flex-col gap-3 rounded-xl border p-4 text-sm">
	<div class="flex items-center gap-2 font-medium">
		<ShieldIcon class="text-muted-foreground size-4" />
		{#if approval.tool === 'shell'}
			Run a command?
		{:else if approval.tool === 'write_file'}
			Write <code class="font-mono text-xs">{args.path}</code>?
		{:else if approval.tool === 'edit_file'}
			Edit <code class="font-mono text-xs">{args.path}</code>?
		{:else if approval.tool === 'browser'}
			<span class="min-w-0 break-all">{browserQuestion(args)}</span>
		{:else if approval.tool === 'schedule_wakeup'}
			{wakeupQuestion(args)}
		{:else if approval.tool === 'update_wakeup'}
			{wakeupChange(args)}
		{:else}
			Use <code class="font-mono text-xs">{approval.tool}</code>?
		{/if}
	</div>

	{#if approval.tool === 'shell'}
		<MarkdownCode code={args.command ?? ''} language="bash" />
	{:else if approval.tool === 'write_file'}
		<MarkdownCode code={args.content ?? ''} language={(args.path ?? '').split('.').pop() ?? ''} />
	{:else if approval.tool === 'edit_file'}
		<CodeBlock.Root size="sm">
			<CodeBlock.Content>
				{#each lines(args.old_string) as line, i (`-${i}`)}
					<CodeBlock.Line variant="removed" code={line} />
				{/each}
				{#each lines(args.new_string) as line, i (`+${i}`)}
					<CodeBlock.Line variant="added" code={line} />
				{/each}
			</CodeBlock.Content>
		</CodeBlock.Root>
	{:else if approval.tool === 'schedule_wakeup' || approval.tool === 'update_wakeup'}
		{#if args.prompt}
			<p class="bg-muted rounded-md px-3 py-2 whitespace-pre-wrap">{args.prompt}</p>
		{/if}
		{#if approval.tool === 'update_wakeup' && (args.cron || args.timezone)}
			<p class="text-muted-foreground text-xs">
				New schedule:
				{#if args.cron}<code class="font-mono">{args.cron}</code>{/if}
				{args.timezone ?? ''}
			</p>
		{/if}
	{:else if approval.tool === 'browser'}
		{#if args.action === 'eval'}
			<MarkdownCode code={args.expression ?? ''} language="javascript" />
		{:else if args.action === 'fill' || args.action === 'type'}
			<MarkdownCode code={args.text ?? ''} language="text" />
		{/if}
	{:else}
		<MarkdownCode code={approval.arguments} language="json" />
	{/if}

	<p class="text-muted-foreground text-xs">{why}</p>

	<div class="flex flex-wrap items-center gap-2">
		<Button size="sm" disabled={busy} onclick={() => answer('allow')}>Allow once</Button>
		<Button size="sm" variant="outline" disabled={busy} onclick={() => answer('allow', 'tool')}>
			Always allow <code class="font-mono text-xs">{approval.tool}</code> here
		</Button>
		<Button size="sm" variant="outline" disabled={busy} onclick={() => answer('allow', 'exact')}>
			Always allow this exact call
		</Button>
	</div>
	<div class="flex items-center gap-2">
		<Input
			bind:value={message}
			placeholder="Tell the agent what to do instead (optional)"
			aria-label="Reason for denying"
			class="h-8 text-sm"
			disabled={busy}
			onkeydown={(e) => {
				if (e.key === 'Enter') answer('deny');
			}}
		/>
		<Button size="sm" variant="destructive" disabled={busy} onclick={() => answer('deny')}>Deny</Button>
	</div>
	{#if error}
		<p class="text-destructive text-xs">{error}</p>
	{/if}
</div>
