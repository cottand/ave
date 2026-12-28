<script lang="ts">
	import AlarmClockIcon from '@lucide/svelte/icons/alarm-clock';
	import AppWindowIcon from '@lucide/svelte/icons/app-window';
	import BrainIcon from '@lucide/svelte/icons/brain';
	import EllipsisVerticalIcon from '@lucide/svelte/icons/ellipsis-vertical';
	import LogOutIcon from '@lucide/svelte/icons/log-out';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import PlugIcon from '@lucide/svelte/icons/plug';
	import ScrollTextIcon from '@lucide/svelte/icons/scroll-text';
	import ArrowUpRightIcon from '@lucide/svelte/icons/arrow-up-right';
	import CircleAlertIcon from '@lucide/svelte/icons/circle-alert';
	import GlobeIcon from '@lucide/svelte/icons/globe';
	import MessageCircleDashedIcon from '@lucide/svelte/icons/message-circle-dashed';
	import { MediaQuery } from 'svelte/reactivity';
	import { goto, invalidate, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { onMount } from 'svelte';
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
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import * as Drawer from '#lib/components/ui/drawer/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Message from '#lib/components/ui/message/index.js';
	import * as MessageScroller from '#lib/components/ui/message-scroller/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import * as Trace from '#lib/components/ui/trace/index.js';
	import Markdown from '#lib/components/markdown/markdown.svelte';
	import Timestamp from '#lib/components/timestamp.svelte';
	import ApprovalCard from './approval-card.svelte';
	import ConnectionsPanel from './connections-panel.svelte';
	import MemoryPanel from './memory-panel.svelte';
	import Steps from './steps.svelte';
	import TodoList from './todo-list.svelte';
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

	// Behind Cloudflare Access the browser also signs out there, which would
	// otherwise sign it straight back in.
	async function signOut() {
		const res = await post('/api/logout');
		if (res.status === 200) {
			const { logoutUrl }: { logoutUrl: string } = await res.json();
			location.assign(logoutUrl);
			return;
		}
		await goto('/');
	}

	async function removeRule(rule: Rule) {
		try {
			await del(`/api/chats/${chatId}/rules`, rule);
		} finally {
			await invalidate('app:chat-settings');
		}
	}

	const wide = new MediaQuery('min-width: 1024px');
	// Wider screens get the header buttons, and panels that slide in from the
	// side; phones get a menu and panels from the bottom.
	const desktop = new MediaQuery('min-width: 640px');
	const panelDirection = $derived(desktop.current ? 'right' : 'bottom');
	let browserOpen = $state(false);
	let memoryOpen = $state(false);
	let connectionsOpen = $state(false);
	let mcpNotice = $state<{ server: string; error?: string } | null>(null);

	// An MCP server's sign-in returns here, saying how it went.
	onMount(() => {
		const params = page.url.searchParams;
		if (!params.has('mcp') && !params.has('mcp_error')) return;
		mcpNotice = { server: params.get('mcp') ?? '', error: params.get('mcp_error') ?? undefined };
		connectionsOpen = true;
		replaceState(page.url.pathname, page.state);
	});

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

		function sourceLabel(citation: Citation) {
		return citation.title || new URL(citation.url).hostname;
	}
</script>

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
				<div class="flex items-center justify-between gap-4">
					<div class="flex items-center gap-1">
						<div class="sm:hidden">
							<DropdownMenu.Root>
								<DropdownMenu.Trigger>
									{#snippet child({ props })}
										<Button {...props} size="icon-sm" variant="ghost" aria-label="Menu" class="-ms-2">
											<EllipsisVerticalIcon />
										</Button>
									{/snippet}
								</DropdownMenu.Trigger>
								<DropdownMenu.Content align="start" class="w-52">
									<DropdownMenu.Item onSelect={() => (connectionsOpen = true)}>
										<PlugIcon />
										Connections
									</DropdownMenu.Item>
									<DropdownMenu.Item onSelect={() => (memoryOpen = true)}>
										<BrainIcon />
										Memory
									</DropdownMenu.Item>
									{#if data.catalog.browser}
										<DropdownMenu.Item onSelect={() => (browserOpen = true)}>
											<AppWindowIcon />
											Browser
										</DropdownMenu.Item>
									{/if}
									<DropdownMenu.Separator />
									{#if data.chat.user}
										<DropdownMenu.Label class="text-muted-foreground font-normal">
											<div class="truncate">Signed in as {data.chat.user.name}</div>
											{#if data.chat.user.email}
												<div class="truncate text-xs">{data.chat.user.email}</div>
											{/if}
										</DropdownMenu.Label>
									{/if}
									<DropdownMenu.Item onSelect={signOut}>
										<LogOutIcon />
										Sign out
									</DropdownMenu.Item>
								</DropdownMenu.Content>
							</DropdownMenu.Root>
						</div>
						<div class="text-xl font-semibold tracking-tight">ave</div>
					</div>
					<div class="hidden items-center gap-3 sm:flex">
						<Button size="xs" variant={connectionsOpen ? 'secondary' : 'ghost'} onclick={() => (connectionsOpen = true)}>
							<PlugIcon />
							Connections
						</Button>
						<Button size="xs" variant={memoryOpen ? 'secondary' : 'ghost'} onclick={() => (memoryOpen = true)}>
							<BrainIcon />
							Memory
						</Button>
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
								{data.chat.user.name}
								{#if data.chat.user.email}
									({data.chat.user.email})
								{/if}
								·
								<button type="button" class="hover:text-foreground underline underline-offset-4" onclick={signOut}>
									Sign out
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
										{#if message.kind === 'summary'}
											<div class="text-muted-foreground flex flex-col gap-2 py-2 text-xs">
												<div class="flex items-center gap-3">
													<div class="bg-border h-px flex-1"></div>
													<ScrollTextIcon class="size-3.5" />
													<span>Conversation summarised · <Timestamp iso={message.timestamp} /></span>
													<div class="bg-border h-px flex-1"></div>
												</div>
												<Collapsible.Root class="flex flex-col items-center gap-2">
													<Collapsible.Trigger class="hover:text-foreground underline underline-offset-4">Show summary</Collapsible.Trigger>
													<Collapsible.Content class="bg-muted/40 border-border w-full rounded-lg border px-4 py-3 text-sm">
														<p class="text-muted-foreground mb-2 text-xs">
															The agent now sees this summary instead of the messages above; it can still search them.
														</p>
														<Markdown content={message.text} class="min-w-0" />
													</Collapsible.Content>
												</Collapsible.Root>
											</div>
										{:else if message.kind === 'wakeup'}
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
														<Steps {chatId} turnId={message.turnId} steps={message.steps} outputs />
													{/if}
													<Markdown content={message.text} class="min-w-0" />
													{#if message.todo?.length}
														<TodoList items={message.todo} open={false} />
													{/if}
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
												{#if turn.steps.length > 0 && turn.status !== 'failed'}
													<Steps
														{chatId}
														turnId={turn.id}
														steps={turn.steps}
														outputs={turn.status === 'awaiting'}
														running={turn.status === 'running'}
													/>
												{/if}
												{#if turn.todo.length > 0 && turn.status !== 'failed'}
													<TodoList items={turn.todo} />
												{/if}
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
	<Drawer.Root bind:open={browserOpen} direction={panelDirection} shouldScaleBackground={!desktop.current}>
		<Drawer.Content
			class="h-[85dvh] data-[vaul-drawer-direction=right]:h-full data-[vaul-drawer-direction=right]:w-[90vw] data-[vaul-drawer-direction=right]:sm:max-w-none"
		>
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

<Drawer.Root bind:open={memoryOpen} direction={panelDirection} shouldScaleBackground={!desktop.current}>
	<Drawer.Content
		class="max-h-[85dvh] data-[vaul-drawer-direction=right]:max-h-none data-[vaul-drawer-direction=right]:w-full data-[vaul-drawer-direction=right]:sm:max-w-lg"
	>
		<Drawer.Header>
			<Drawer.Title>Memory</Drawer.Title>
		</Drawer.Header>
		<div class="mx-auto flex min-h-0 w-full max-w-2xl flex-col px-4 pb-6">
			{#if memoryOpen}
				<MemoryPanel {chatId} />
			{/if}
		</div>
	</Drawer.Content>
</Drawer.Root>

<Drawer.Root bind:open={connectionsOpen} direction={panelDirection} shouldScaleBackground={!desktop.current}>
	<Drawer.Content
		class="max-h-[85dvh] data-[vaul-drawer-direction=right]:max-h-none data-[vaul-drawer-direction=right]:w-full data-[vaul-drawer-direction=right]:sm:max-w-lg"
	>
		<Drawer.Header>
			<Drawer.Title>Connections</Drawer.Title>
		</Drawer.Header>
		<div class="mx-auto flex min-h-0 w-full max-w-2xl flex-col px-4 pb-6">
			{#if connectionsOpen}
				<ConnectionsPanel {chatId} notice={mcpNotice} />
			{/if}
		</div>
	</Drawer.Content>
</Drawer.Root>
