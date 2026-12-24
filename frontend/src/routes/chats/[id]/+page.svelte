<script lang="ts">
	import ArrowUpRightIcon from '@lucide/svelte/icons/arrow-up-right';
	import CircleAlertIcon from '@lucide/svelte/icons/circle-alert';
	import GlobeIcon from '@lucide/svelte/icons/globe';
	import FilePenIcon from '@lucide/svelte/icons/file-pen';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import SearchIcon from '@lucide/svelte/icons/search';
	import TerminalIcon from '@lucide/svelte/icons/terminal';
	import WrenchIcon from '@lucide/svelte/icons/wrench';
	import MessageCircleDashedIcon from '@lucide/svelte/icons/message-circle-dashed';
	import { goto, invalidate } from '$app/navigation';
	import { forgetName } from '#lib/session.ts';
	import XIcon from '@lucide/svelte/icons/x';
	import { del, post, type Citation, type Rule, type Step, type Turn } from '#lib/api.ts';
	import * as Bubble from '#lib/components/ui/bubble/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Message from '#lib/components/ui/message/index.js';
	import * as MessageScroller from '#lib/components/ui/message-scroller/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import * as Trace from '#lib/components/ui/trace/index.js';
	import Markdown from '#lib/components/markdown/markdown.svelte';
	import Timestamp from '#lib/components/timestamp.svelte';
	import ApprovalCard from './approval-card.svelte';
	import Composer from './composer.svelte';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();


	let retrying = $state<string | null>(null);

	const chatId = $derived(data.chatId);

	$effect(() => {
		const events = new EventSource(`/api/chats/${chatId}/events`);
		events.addEventListener('changed', () => invalidate('app:chat'));
		// Catch up on anything missed while the stream was reconnecting.
		events.addEventListener('open', () => invalidate('app:chat'));
		return () => events.close();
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

	function sourceLabel(citation: Citation) {
		return citation.title || new URL(citation.url).hostname;
	}
</script>

{#snippet steps(list: Step[])}
	<Trace.Root>
		{#each list as step, index (index)}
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
<MessageScroller.Provider autoScroll defaultScrollPosition="end">
	<div class="mx-auto flex h-dvh w-full max-w-3xl flex-col gap-4">
		<div class="flex flex-col gap-1 px-4 pt-4 sm:px-8 sm:pt-8">
			<div class="flex items-baseline justify-between gap-4">
				<div class="text-xl font-semibold tracking-tight">ave</div>
				{#if data.chat.user}
					<div class="text-muted-foreground text-xs">
						{data.chat.user.name} ·
						<button type="button" class="hover:text-foreground underline underline-offset-4" onclick={switchUser}>
							Switch user
						</button>
					</div>
				{/if}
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
									{#if message.kind === 'user'}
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
													{@render steps(message.steps)}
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
