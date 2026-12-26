<script lang="ts">
	import ActivityIcon from '@lucide/svelte/icons/activity';
	import AlarmClockIcon from '@lucide/svelte/icons/alarm-clock';
	import AppWindowIcon from '@lucide/svelte/icons/app-window';
	import BookOpenIcon from '@lucide/svelte/icons/book-open';
	import BotIcon from '@lucide/svelte/icons/bot';
	import BrainIcon from '@lucide/svelte/icons/brain';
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
	import * as Trace from '#lib/components/ui/trace/index.js';

	let { chatId, turnId, steps }: { chatId: string; turnId?: string; steps: Step[] } = $props();

	function shortUrl(raw: string) {
		try {
			const u = new URL(raw);
			return u.host + u.pathname.replace(/\/$/, '');
		} catch {
			return raw;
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

<Trace.Root>
	{#each steps as step, index (index)}
		<Trace.Line>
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
			<Trace.Title class="min-w-0 truncate" title={step.approvalReason || step.label}>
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
			</Trace.Title>
		</Trace.Line>
		{#if attachment(step)?.image}
			<a href={attachment(step)?.url} target="_blank" rel="noreferrer" class="ms-7 block w-fit">
				<img
					src={attachment(step)?.url}
					alt={attachment(step)?.name}
					loading="lazy"
					class="border-border max-h-40 rounded-md border object-contain"
				/>
			</a>
		{:else if attachment(step)}
			<a
				href={attachment(step)?.url}
				download={attachment(step)?.name}
				class="border-border hover:bg-muted ms-7 flex w-fit max-w-full items-center gap-2 rounded-md border px-3 py-2 text-sm"
			>
				<DownloadIcon class="text-muted-foreground size-4 shrink-0" />
				<span class="truncate">{attachment(step)?.name}</span>
			</a>
		{/if}
	{/each}
</Trace.Root>
