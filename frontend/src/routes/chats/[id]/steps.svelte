<script lang="ts">
	import ActivityIcon from '@lucide/svelte/icons/activity';
	import ArrowUpRightIcon from '@lucide/svelte/icons/arrow-up-right';
	import AlarmClockIcon from '@lucide/svelte/icons/alarm-clock';
	import AppWindowIcon from '@lucide/svelte/icons/app-window';
	import BookOpenIcon from '@lucide/svelte/icons/book-open';
	import BotIcon from '@lucide/svelte/icons/bot';
	import BrainIcon from '@lucide/svelte/icons/brain';
	import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
	import DownloadIcon from '@lucide/svelte/icons/download';
	import FilePenIcon from '@lucide/svelte/icons/file-pen';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import ListChecksIcon from '@lucide/svelte/icons/list-checks';
	import MessageCircleQuestionIcon from '@lucide/svelte/icons/message-circle-question-mark';
	import PaperclipIcon from '@lucide/svelte/icons/paperclip';
	import PlugIcon from '@lucide/svelte/icons/plug';
	import ScrollTextIcon from '@lucide/svelte/icons/scroll-text';
	import TextSearchIcon from '@lucide/svelte/icons/text-search';
	import SearchIcon from '@lucide/svelte/icons/search';
	import TerminalIcon from '@lucide/svelte/icons/terminal';
	import WrenchIcon from '@lucide/svelte/icons/wrench';
	import type { Step } from '#lib/api.ts';
	import * as Sheet from '#lib/components/ui/sheet/index.js';
	import * as Trace from '#lib/components/ui/trace/index.js';
	import { MediaQuery } from 'svelte/reactivity';
	import ToolOutput from './tool-output.svelte';

	// outputs says whether the turn has stored its calls' outputs, which it does
	// when it pauses or finishes. While running, the steps show expanded.
	let {
		chatId,
		turnId,
		steps,
		outputs = false,
		running = false
	}: { chatId: string; turnId?: string; steps: Step[]; outputs?: boolean; running?: boolean } = $props();

	let open = $state<boolean>();
	const desktop = new MediaQuery('min-width: 640px');

	function shortUrl(raw: string) {
		try {
			const u = new URL(raw);
			return u.host + u.pathname.replace(/\/$/, '');
		} catch {
			return raw;
		}
	}

	// webUrl is raw when it is an http or https URL, the only kind that is
	// safe to link to.
	function webUrl(raw: string) {
		try {
			const u = new URL(raw);
			return u.protocol === 'http:' || u.protocol === 'https:' ? u.href : null;
		} catch {
			return null;
		}
	}

	function basename(path: string) {
		return path.split('/').filter(Boolean).at(-1) ?? path;
	}

	// split separates a label's action from its target, e.g. "open <url>".
	function split(label: string) {
		const [action, ...rest] = label.split(' ');
		return [action, rest.join(' ')] as const;
	}

	function browserStep(label: string) {
		const [action, target] = split(label);
		switch (action) {
			case 'open':
				return `Opened ${shortUrl(target)}`;
			case 'click':
				return `Clicked ${target}`;
			case 'fill':
				return `Filled ${target}`;
			case 'type':
				return `Typed into ${target}`;
			case 'select':
				return `Picked an option in ${target}`;
			case 'press':
				return `Pressed ${target}`;
			case 'read':
				return 'Read the page';
			case 'get_text':
				return target ? `Read the text of ${target}` : 'Read the page text';
			case 'snapshot':
				return 'Looked at the page';
			case 'screenshot':
				return 'Took a screenshot';
			case 'get_url':
				return 'Checked the URL';
			case 'scroll':
				return 'Scrolled';
			case 'back':
				return 'Went back';
			case 'reload':
				return 'Reloaded the page';
			case 'eval':
				return 'Ran JavaScript on the page';
			case 'close':
				return 'Closed the browser';
			default:
				return label;
		}
	}

	// memoryStep reads labels such as "add fact", "add Weekly report" or
	// "read memory_…".
	function memoryStep(label: string) {
		const [action, target] = split(label);
		const named = target && !target.startsWith('memory_') && target !== 'fact' && target !== 'skill';
		switch (action) {
			case 'add':
				return named ? `Saved the skill “${target}”` : 'Remembered something';
			case 'replace':
				return named ? `Updated “${target}”` : 'Updated a memory';
			case 'remove':
				return 'Forgot a memory';
			case 'read':
				return named ? `Recalled “${target}”` : 'Recalled a skill';
			default:
				return 'Used its memory';
		}
	}

	function processStep(label: string) {
		const [action, id] = split(label);
		switch (action) {
			case 'list':
				return 'Checked background processes';
			case 'output':
				return `Read the output of ${id}`;
			case 'wait':
				return `Waited for ${id}`;
			case 'kill':
				return `Stopped ${id}`;
			default:
				return label;
		}
	}

	// periodicStep splits a step label such as "every 0 9 * * * in Europe/Madrid".
	function periodicStep(label: string) {
		const [, cron, zone] = label.match(/^every (.+?)(?: in (\S+))?$/) ?? [];
		return cron ? { cron, zone } : null;
	}

	// mcpTool splits an MCP tool's name, <server>__<tool>.
	function mcpTool(name: string) {
		const i = name.indexOf('__');
		return i > 0 ? { server: name.slice(0, i), tool: name.slice(i + 2) } : null;
	}

	function openedUrl(step: Step) {
		if (step.tool !== 'browser') return null;
		const [action, target] = split(step.label);
		return action === 'open' ? webUrl(target) : null;
	}

	// linkedUrl is the page a step read, linked from its output.
	function linkedUrl(step: Step) {
		return step.tool === 'web_fetch' ? webUrl(step.label) : null;
	}

	// writesMarkdown is whether a step's output is markdown: a page it read, a
	// delegate's answer or a skill it recalled.
	function writesMarkdown(step: Step) {
		const [action] = split(step.label);
		return (
			step.tool === 'web_fetch' ||
			step.tool === 'delegate' ||
			(step.tool === 'browser' && action === 'read') ||
			(step.tool === 'memory' && action === 'read')
		);
	}

	function outputUrl(step: Step) {
		if (!outputs || !turnId || !step.callId || attachment(step) || step.approval === 'denied') return null;
		return `/api/chats/${chatId}/turns/${turnId}/outputs/${step.callId}`;
	}

	const imageFile = /\.(png|jpe?g|gif|webp|avif)$/i;

	// attachment is what a step shows below it: a screenshot, or a shared file.
	function attachment(step: Step) {
		if (!turnId || !step.callId) return null;
		if (step.tool === 'browser' && step.label === 'screenshot') {
			return { url: `/api/chats/${chatId}/turns/${turnId}/screenshots/${step.callId}`, image: true, name: 'Screenshot' };
		}
		if (step.tool === 'share_file') {
			const name = basename(step.label);
			return { url: `/api/chats/${chatId}/turns/${turnId}/files/${step.callId}`, image: imageFile.test(name), name };
		}
		return null;
	}
</script>

{#snippet icon(step: Step)}
	<Trace.Icon>
	{#if step.tool === 'web_search'}
		<SearchIcon />
	{:else if step.tool === 'web_fetch'}
		<BookOpenIcon />
	{:else if step.tool === 'shell'}
		<TerminalIcon />
	{:else if step.tool === 'read_file'}
		<FileTextIcon />
	{:else if step.tool === 'write_file' || step.tool === 'edit_file'}
		<FilePenIcon />
	{:else if step.tool === 'browser'}
		<AppWindowIcon />
	{:else if step.tool.endsWith('_wakeup') || step.tool === 'list_wakeups'}
		<AlarmClockIcon />
	{:else if step.tool === 'memory'}
		<BrainIcon />
	{:else if step.tool === 'todo'}
		<ListChecksIcon />
	{:else if step.tool === 'ask_user'}
		<MessageCircleQuestionIcon />
	{:else if step.tool === 'share_file'}
		<PaperclipIcon />
	{:else if step.tool === 'process'}
		<ActivityIcon />
	{:else if step.tool === 'delegate'}
		<BotIcon />
	{:else if step.tool === 'summarize'}
		<ScrollTextIcon />
	{:else if step.tool === 'chat_search'}
		<TextSearchIcon />
	{:else if mcpTool(step.tool)}
		<PlugIcon />
	{:else}
		<WrenchIcon />
	{/if}
	</Trace.Icon>
{/snippet}

{#snippet title(step: Step)}
	{#if step.tool === 'web_search'}
		Searched “{step.label}”
	{:else if step.tool === 'web_fetch'}
		Read {shortUrl(step.label)}
	{:else if step.tool === 'shell'}
		Ran <code class="font-mono text-xs">{step.label}</code>
	{:else if step.tool === 'read_file'}
		Read <code class="font-mono text-xs">{step.label}</code>
	{:else if step.tool === 'write_file'}
		Wrote <code class="font-mono text-xs">{step.label}</code>
	{:else if step.tool === 'edit_file'}
		Edited <code class="font-mono text-xs">{step.label}</code>
	{:else if step.tool === 'browser'}
		{browserStep(step.label)}
	{:else if step.tool === 'schedule_wakeup' && periodicStep(step.label)}
		Scheduled a wakeup every <code class="font-mono text-xs">{periodicStep(step.label)?.cron}</code>
		{periodicStep(step.label)?.zone ? `in ${periodicStep(step.label)?.zone}` : ''}
	{:else if step.tool === 'schedule_wakeup'}
		Scheduled a wakeup {step.label}
	{:else if step.tool === 'update_wakeup'}
		Changed a wakeup
	{:else if step.tool === 'list_wakeups'}
		Checked its wakeups
	{:else if step.tool === 'memory'}
		{memoryStep(step.label)}
	{:else if step.tool === 'todo'}
		Updated the plan ({step.label} done)
	{:else if step.tool === 'ask_user'}
		Asked “{step.label}”
	{:else if step.tool === 'share_file'}
		Shared {basename(step.label)}
	{:else if step.tool === 'process'}
		{processStep(step.label)}
	{:else if step.tool === 'delegate'}
		Delegated research: {step.label}
	{:else if step.tool === 'summarize'}
		Summarising the conversation
	{:else if step.tool === 'chat_search'}
		{step.label.startsWith('usermsg_') || step.label.startsWith('botmsg_') || step.label.startsWith('call_') || step.label.startsWith('summary_')
			? 'Read back through the chat'
			: `Searched the chat for “${step.label}”`}
	{:else if mcpTool(step.tool)}
		Used <code class="font-mono text-xs">{mcpTool(step.tool)?.tool}</code> on {mcpTool(step.tool)?.server}
	{:else}
		{step.tool}: {step.label}
	{/if}
	{#if step.approval === 'denied'}
		<span class="text-destructive ms-1 text-xs">denied</span>
	{:else if step.tool !== 'ask_user' && (step.approval === 'classifier' || step.approval === 'rule' || step.approval === 'user')}
		<span class="text-muted-foreground ms-1 text-xs">
			{step.approval === 'classifier' ? 'auto-approved' : step.approval === 'rule' ? 'allowed by rule' : 'approved'}
		</span>
	{/if}
{/snippet}

{#snippet attached(file: ReturnType<typeof attachment>)}
	{#if file?.image}
		<a href={file.url} target="_blank" rel="noreferrer" class="ms-7 block w-fit">
			<img src={file.url} alt={file.name} loading="lazy" class="border-border max-h-40 rounded-md border object-contain" />
		</a>
	{:else if file}
		<a
			href={file.url}
			download={file.name}
			class="border-border hover:bg-muted ms-7 flex w-fit max-w-full items-center gap-2 rounded-md border px-3 py-2 text-sm"
		>
			<DownloadIcon class="text-muted-foreground size-4 shrink-0" />
			<span class="truncate">{file.name}</span>
		</a>
	{/if}
{/snippet}

<!-- A step is a link when it opened a page, opens its output in a sheet when that is stored, and is a plain line otherwise. -->
{#snippet line(step: Step)}
	{#if openedUrl(step)}
		<a href={openedUrl(step)} target="_blank" rel="noreferrer">
			<Trace.Line>
				{@render icon(step)}
				<Trace.Title class="min-w-0 truncate" title={step.approvalReason || step.label}>
					{@render title(step)}
					<span class="sr-only"> (opens in a new tab)</span>
				</Trace.Title>
				<Trace.Icon><ArrowUpRightIcon /></Trace.Icon>
			</Trace.Line>
		</a>
	{:else if outputUrl(step)}
		<Sheet.Root>
			<Sheet.Trigger>
				<Trace.Line>
					{@render icon(step)}
					<Trace.Title class="min-w-0 truncate" title={step.approvalReason || step.label}>
						{@render title(step)}
					</Trace.Title>
					<Trace.Icon><ChevronRightIcon /></Trace.Icon>
				</Trace.Line>
			</Sheet.Trigger>
			<Sheet.Content
				side={desktop.current ? 'right' : 'bottom'}
				class="data-[side=bottom]:max-h-[90dvh] data-[side=right]:w-full data-[side=right]:sm:max-w-2xl"
			>
				<Sheet.Header class="min-w-0 pe-12">
					<Sheet.Title class="min-w-0 wrap-break-word">{@render title(step)}</Sheet.Title>
					<Sheet.Description class="min-w-0 font-mono text-xs break-all">
						{#if linkedUrl(step)}
							<a href={linkedUrl(step)} target="_blank" rel="noreferrer" class="hover:text-foreground underline underline-offset-4">
								{step.label}
							</a>
						{:else}
							{step.tool}
						{/if}
					</Sheet.Description>
					{#if step.approvalReason}
						<p class="text-muted-foreground text-xs">{step.approvalReason}</p>
					{/if}
				</Sheet.Header>
				<div class="flex min-h-0 flex-1 flex-col px-4 pb-4">
					<ToolOutput url={outputUrl(step) ?? ''} markdown={writesMarkdown(step)} />
				</div>
			</Sheet.Content>
		</Sheet.Root>
	{:else}
		<Trace.Line>
			{@render icon(step)}
			<Trace.Title class="min-w-0 truncate" title={step.approvalReason || step.label}>
				{@render title(step)}
			</Trace.Title>
		</Trace.Line>
	{/if}
{/snippet}

{#if steps.length === 1}
	<Trace.Root>
		{@render line(steps[0])}
		{@render attached(attachment(steps[0]))}
	</Trace.Root>
{:else}
	<Trace.Root>
		<Trace.Collapsible open={open ?? running} onOpenChange={(value) => (open = value)}>
			<Trace.CollapsibleTrigger>
				<Trace.Line status={running ? 'running' : undefined}>
					<Trace.Icon><WrenchIcon /></Trace.Icon>
					<Trace.Title>{running ? `Using tools (${steps.length} so far)` : `Used ${steps.length} tools`}</Trace.Title>
				</Trace.Line>
			</Trace.CollapsibleTrigger>
			<Trace.CollapsibleContent>
				<Trace.Root>
					{#each steps as step, index (index)}
						{@render line(step)}
						{#if step.tool !== 'share_file'}
							{@render attached(attachment(step))}
						{/if}
					{/each}
				</Trace.Root>
			</Trace.CollapsibleContent>
		</Trace.Collapsible>
		{#each steps.filter((step) => step.tool === 'share_file') as step, index (index)}
			{@render attached(attachment(step))}
		{/each}
	</Trace.Root>
{/if}
