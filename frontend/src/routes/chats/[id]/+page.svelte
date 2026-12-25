<script lang="ts">
	import AlarmClockIcon from '@lucide/svelte/icons/alarm-clock';
	import AppWindowIcon from '@lucide/svelte/icons/app-window';
	import ArrowUpRightIcon from '@lucide/svelte/icons/arrow-up-right';
	import CircleAlertIcon from '@lucide/svelte/icons/circle-alert';
	import GlobeIcon from '@lucide/svelte/icons/globe';
	import FilePenIcon from '@lucide/svelte/icons/file-pen';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import SearchIcon from '@lucide/svelte/icons/search';
	import TerminalIcon from '@lucide/svelte/icons/terminal';
	import WrenchIcon from '@lucide/svelte/icons/wrench';
	import MessageCircleDashedIcon from '@lucide/svelte/icons/message-circle-dashed';
	import { MediaQuery } from 'svelte/reactivity';
	import { goto, invalidate } from '$app/navigation';
	import { forgetName } from '#lib/session.ts';
	import XIcon from '@lucide/svelte/icons/x';
	import {
		del,
		patchJSON,
		post,
		type Citation,
		type Message as ChatMessage,
		type Rule,
		type Step,
		type Turn,
		type Wakeup
	} from '#lib/api.ts';
	import { clock, relativeTime } from '#lib/clock.svelte.ts';
	import * as Bubble from '#lib/components/ui/bubble/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Drawer from '#lib/components/ui/drawer/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Message from '#lib/components/ui/message/index.js';
	import * as MessageScroller from '#lib/components/ui/message-scroller/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import * as Trace from '#lib/components/ui/trace/index.js';
	import Markdown from '#lib/components/markdown/markdown.svelte';
	import Timestamp from '#lib/components/timestamp.svelte';
	import ApprovalCard from './approval-card.svelte';
	import BrowserView from './browser-view.svelte';
	import Composer from './composer.svelte';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();


	let retrying = $state<string | null>(null);

	const chatId = $derived(data.chatId);

	$effect(() => {
		let events: EventSource | undefined;
		let watchdog: ReturnType<typeof setTimeout> | undefined;
		// The server pings every 25s. A stream silent for longer has died
		// without the browser noticing (proxies can drop it), or gave up
		// reconnecting, so start a new one.
		const alive = () => {
			clearTimeout(watchdog);
			watchdog = setTimeout(connect, 60_000);
		};
		const connect = () => {
			events?.close();
			events = new EventSource(`/api/chats/${chatId}/events`);
			events.addEventListener('changed', () => {
				alive();
				invalidate('app:chat');
			});
			events.addEventListener('ping', alive);
			// Catch up on anything missed while the stream was reconnecting.
			events.addEventListener('open', () => {
				alive();
				invalidate('app:chat');
			});
			alive();
		};
		connect();

		// Phones suspend background tabs and installed apps; catch up when
		// shown again.
		const onVisible = () => {
			if (document.visibilityState === 'visible') invalidate('app:chat');
		};
		document.addEventListener('visibilitychange', onVisible);
		return () => {
			clearTimeout(watchdog);
			events?.close();
			document.removeEventListener('visibilitychange', onVisible);
		};
	});

	async function retry(turn: Turn) {
		retrying = turn.id;
		try {
			await post(`/api/chats/${chatId}/turns/${turn.id}/retry`);
		} finally {
			retrying = null;
			await invalidate('app:chat');
		}
	}

	function switchUser() {
		forgetName();
		goto('/');
	}

	async function removeRule(rule: Rule) {
		try {
			await del(`/api/chats/${chatId}/rules`, rule);
		} finally {
			await invalidate('app:chat');
		}
	}

	const wide = new MediaQuery('min-width: 1024px');
	let browserOpen = $state(false);

	// The live view opens when the agent starts using the browser.
	const browserSteps = $derived(
		data.messages.reduce((n, m) => n + m.steps.filter((s) => s.tool === 'browser').length, 0)
	);
	let seenBrowserSteps: number | null = null;
	$effect(() => {
		const n = browserSteps;
		if (seenBrowserSteps !== null && n > seenBrowserSteps) browserOpen = true;
		seenBrowserSteps = n;
	});

	function shortUrl(raw: string) {
		try {
			const u = new URL(raw);
			return u.host + u.pathname.replace(/\/$/, '');
		} catch {
			return raw;
		}
	}

	// browserStep describes a browser step from its label, e.g. "open <url>"
	// or "click e3".
	function browserStep(label: string) {
		const [action, ...rest] = label.split(' ');
		const target = rest.join(' ');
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

	function screenshotUrl(message: ChatMessage, step: Step) {
		if (step.tool !== 'browser' || step.label !== 'screenshot' || !message.turnId || !step.callId) return null;
		return `/api/chats/${chatId}/turns/${message.turnId}/screenshots/${step.callId}`;
	}

	async function stopWakeup(wakeup: Wakeup) {
		try {
			await patchJSON(`/api/chats/${chatId}/wakeups/${wakeup.id}`, { enabled: false });
		} finally {
			await invalidate('app:chat');
		}
	}

	function wakeupWhen(wakeup: Wakeup) {
		const cron = wakeup.timezone === 'UTC' ? wakeup.cron : `${wakeup.cron} ${wakeup.timezone}`;
		if (!wakeup.nextRunAt) return cron;
		const next = relativeTime(new Date(wakeup.nextRunAt), clock.now);
		return wakeup.mode === 'periodic' ? `${cron}, next ${next}` : next;
	}

	// periodicStep splits a step label such as "every 0 9 * * * in Europe/Madrid".
	function periodicStep(label: string) {
		const [, cron, zone] = label.match(/^every (.+?)(?: in (\S+))?$/) ?? [];
		return cron ? { cron, zone } : null;
	}

	function sourceLabel(citation: Citation) {
		return citation.title || new URL(citation.url).hostname;
	}
</script>

{#snippet steps(message: ChatMessage)}
	<Trace.Root>
		{#each message.steps as step, index (index)}
			<Trace.Line>
				<Trace.Icon>
					{#if step.tool === 'web_search'}
						<SearchIcon />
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
					{:else}
						<WrenchIcon />
					{/if}
				</Trace.Icon>
				<Trace.Title class="min-w-0 truncate" title={step.approvalReason}>
					{#if step.tool === 'web_search'}
						Searched “{step.label}”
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
					{:else}
						{step.tool}: {step.label}
					{/if}
					{#if step.approval === 'denied'}
						<span class="text-destructive ms-1 text-xs">denied</span>
					{:else if step.approval === 'classifier' || step.approval === 'rule' || step.approval === 'user'}
						<span class="text-muted-foreground ms-1 text-xs">
							{step.approval === 'classifier' ? 'auto-approved' : step.approval === 'rule' ? 'allowed by rule' : 'approved'}
						</span>
					{/if}
				</Trace.Title>
			</Trace.Line>
			{#if screenshotUrl(message, step)}
				<a href={screenshotUrl(message, step)} target="_blank" rel="noreferrer" class="ms-7 block w-fit">
					<img
						src={screenshotUrl(message, step)}
						alt="What the agent saw"
						loading="lazy"
						class="border-border max-h-40 rounded-md border object-contain"
					/>
				</a>
			{/if}
		{/each}
	</Trace.Root>
{/snippet}

{#snippet sources(citations: Citation[])}
	<Trace.Root>
		<Trace.Collapsible>
			<Trace.CollapsibleTrigger>
				<Trace.Line>
					<Trace.Icon>
						<GlobeIcon />
					</Trace.Icon>
					<Trace.Title>Used {citations.length} {citations.length === 1 ? 'source' : 'sources'}</Trace.Title>
				</Trace.Line>
			</Trace.CollapsibleTrigger>
			<Trace.CollapsibleContent>
				<Trace.Root>
					{#each citations as citation (citation.url)}
						<a href={citation.url} target="_blank" rel="noreferrer" title={citation.citedText}>
							<Trace.Line>
								<Trace.Title>
									{sourceLabel(citation)}
									<span class="sr-only"> (opens in a new tab)</span>
								</Trace.Title>
								<Trace.Icon>
									<ArrowUpRightIcon />
								</Trace.Icon>
							</Trace.Line>
						</a>
					{/each}
				</Trace.Root>
			</Trace.CollapsibleContent>
		</Trace.Collapsible>
	</Trace.Root>
{/snippet}

<!--
	Rows are not scroll anchors: anchoring parks a new turn near the top to leave room for a
	streamed reply, which this chat does not have. The view follows the live edge instead.
-->
<div class="flex h-dvh">
	<MessageScroller.Provider autoScroll defaultScrollPosition="end">
		<div class="mx-auto flex h-dvh min-w-0 max-w-3xl flex-1 flex-col gap-4">
			<div class="flex flex-col gap-1 px-4 pt-4 sm:px-8 sm:pt-8">
				<div class="flex items-baseline justify-between gap-4">
					<div class="text-xl font-semibold tracking-tight">ave</div>
					<div class="flex items-center gap-3">
						{#if data.catalog.browser}
							<Button
								size="xs"
								variant={browserOpen ? 'secondary' : 'ghost'}
								aria-pressed={browserOpen}
								onclick={() => (browserOpen = !browserOpen)}
							>
								<AppWindowIcon />
								Browser
							</Button>
						{/if}
						{#if data.chat.user}
							<div class="text-muted-foreground text-xs">
								{data.chat.user.name} ·
								<button type="button" class="hover:text-foreground underline underline-offset-4" onclick={switchUser}>
									Switch user
								</button>
							</div>
						{/if}
					</div>
				</div>
				{#if data.rules.length > 0}
					<div class="text-muted-foreground flex flex-wrap items-center gap-1.5 pt-1 text-xs">
						Always allowed here:
						{#each data.rules as rule (rule.tool + rule.arguments)}
							<span class="border-border inline-flex items-center gap-1 rounded-full border py-0.5 ps-2 pe-1">
								<code class="max-w-64 truncate font-mono" title={rule.arguments || undefined}>
									{rule.tool}{rule.arguments ? ` ${rule.arguments}` : ''}
								</code>
								<button
									type="button"
									class="hover:text-foreground rounded-full p-0.5"
									aria-label={`Stop always allowing ${rule.tool}`}
									onclick={() => removeRule(rule)}
								>
									<XIcon class="size-3" />
								</button>
							</span>
						{/each}
					</div>
				{/if}
				{#if data.wakeups.length > 0}
					<div class="text-muted-foreground flex flex-wrap items-center gap-1.5 pt-1 text-xs">
						Wakes up:
						{#each data.wakeups as wakeup (wakeup.id)}
							<span
								class="border-border inline-flex items-center gap-1 rounded-full border py-0.5 ps-2 pe-1"
								title={wakeup.prompt}
							>
								<AlarmClockIcon class="size-3 shrink-0" />
								<span class="max-w-64 truncate">{wakeupWhen(wakeup)}: {wakeup.prompt}</span>
								<button
									type="button"
									class="hover:text-foreground rounded-full p-0.5"
									aria-label={`Stop the wakeup “${wakeup.prompt}”`}
									onclick={() => stopWakeup(wakeup)}
								>
									<XIcon class="size-3" />
								</button>
							</span>
						{/each}
					</div>
				{/if}
			</div>
			<div class="min-h-0 flex-1">
				{#if data.messages.length === 0}
					<Empty.Root class="h-full">
						<Empty.Header>
							<Empty.Media variant="icon">
								<MessageCircleDashedIcon />
							</Empty.Media>
							<Empty.Title>No messages yet</Empty.Title>
							<Empty.Description>Write something below to start the conversation.</Empty.Description>
						</Empty.Header>
					</Empty.Root>
				{:else}
					<MessageScroller.Root>
						<MessageScroller.Viewport>
							<MessageScroller.Content class="gap-6 px-4 py-0 sm:px-8">
								{#each data.messages as message (message.id)}
									<MessageScroller.Item messageId={message.id}>
										{#if message.kind === 'wakeup'}
											<Message.Root align="end" class="group/message">
												<Message.Content>
													<Bubble.Root align="end" variant="outline">
														<Bubble.Content class="border">
															<div class="text-muted-foreground flex items-center gap-1.5 text-xs">
																<AlarmClockIcon class="size-3.5" />
																Scheduled wakeup
															</div>
															<div class="whitespace-pre-wrap">{message.text}</div>
														</Bubble.Content>
													</Bubble.Root>
													<Message.Footer
														class="opacity-0 transition-opacity group-focus-within/message:opacity-100 group-hover/message:opacity-100 [@media(hover:none)]:opacity-100"
													>
														<Timestamp iso={message.timestamp} />
													</Message.Footer>
												</Message.Content>
											</Message.Root>
										{:else if message.kind === 'user'}
											<Message.Root align="end" class="group/message">
												<Message.Content>
													<Bubble.Root align="end" variant="muted">
														<Bubble.Content class="whitespace-pre-wrap">{message.text}</Bubble.Content>
													</Bubble.Root>
													<Message.Footer class="opacity-0 transition-opacity group-focus-within/message:opacity-100 group-hover/message:opacity-100 [@media(hover:none)]:opacity-100">
														<Timestamp iso={message.timestamp} />
													</Message.Footer>
												</Message.Content>
											</Message.Root>
										{:else}
											<Message.Root class="group/message">
												<Message.Content class="gap-3">
													<Message.Header class="px-0">{message.author.name}</Message.Header>
													{#if message.steps.length > 0}
														{@render steps(message)}
													{/if}
													<Markdown content={message.text} class="min-w-0" />
													{#if message.citations.length > 0}
														{@render sources(message.citations)}
													{/if}
													<Message.Footer class="px-0 opacity-0 transition-opacity group-focus-within/message:opacity-100 group-hover/message:opacity-100 [@media(hover:none)]:opacity-100">
														<Timestamp iso={message.timestamp} />
													</Message.Footer>
												</Message.Content>
											</Message.Root>
										{/if}
									</MessageScroller.Item>
								{/each}
								{#each data.turns as turn (turn.id)}
									<MessageScroller.Item messageId={turn.id}>
										<Message.Root>
											<Message.Content>
												{#if turn.status === 'awaiting'}
													<div class="flex flex-col gap-3">
														{#each turn.approvals ?? [] as approval (approval.id)}
															<ApprovalCard chatId={data.chatId} {approval} />
														{/each}
													</div>
												{:else if turn.status === 'failed'}
													<Trace.Root>
														<Trace.Line status="error">
															<Trace.Icon>
																<CircleAlertIcon />
															</Trace.Icon>
															<Trace.Title>Reply failed: {turn.error}</Trace.Title>
														</Trace.Line>
													</Trace.Root>
													<Button
														variant="outline"
														size="sm"
														class="self-start"
														disabled={retrying === turn.id}
														onclick={() => retry(turn)}
													>
														Retry
													</Button>
												{:else}
													<Trace.Root>
														<Trace.Line status="running">
															<Trace.Icon>
																<Spinner />
															</Trace.Icon>
															<Trace.Title>Thinking…</Trace.Title>
														</Trace.Line>
													</Trace.Root>
												{/if}
											</Message.Content>
										</Message.Root>
									</MessageScroller.Item>
								{/each}
							</MessageScroller.Content>
						</MessageScroller.Viewport>
						<MessageScroller.Button />
					</MessageScroller.Root>
				{/if}
			</div>
			<div class="px-4 pb-[max(1rem,env(safe-area-inset-bottom))] sm:px-8 sm:pb-8">
				<Composer
					chatId={data.chatId}
					catalog={data.catalog}
					settings={data.settings}
					awaiting={data.turns.some((t) => t.status === 'awaiting')}
				/>
			</div>
		</div>
	</MessageScroller.Provider>
	{#if browserOpen && wide.current}
		<aside class="border-border flex h-dvh w-[min(48vw,56rem)] shrink-0 flex-col border-s p-4">
			<BrowserView {chatId} onclose={() => (browserOpen = false)} />
		</aside>
	{/if}
</div>

{#if !wide.current && data.catalog.browser}
	<Drawer.Root bind:open={browserOpen}>
		<Drawer.Content class="h-[85dvh]">
			<Drawer.Header class="sr-only">
				<Drawer.Title>Browser</Drawer.Title>
			</Drawer.Header>
			<div class="h-full min-h-0 p-4" data-vaul-no-drag>
				{#if browserOpen}
					<BrowserView {chatId} onclose={() => (browserOpen = false)} />
				{/if}
			</div>
		</Drawer.Content>
	</Drawer.Root>
{/if}
