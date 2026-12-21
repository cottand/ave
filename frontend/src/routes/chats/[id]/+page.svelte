<script lang="ts">
	import ArrowUpIcon from '@lucide/svelte/icons/arrow-up';
	import MessageCircleDashedIcon from '@lucide/svelte/icons/message-circle-dashed';
	import { invalidateAll } from '$app/navigation';
	import { postJSON, type Message as ChatMessage } from '#lib/api.ts';
	import * as Bubble from '#lib/components/ui/bubble/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';
	import * as Message from '#lib/components/ui/message/index.js';
	import * as MessageScroller from '#lib/components/ui/message-scroller/index.js';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	let text = $state('');
	let sending = $state(false);
	let sendError = $state('');
	let form = $state<HTMLFormElement | null>(null);

	const canSend = $derived(text.trim().length > 0 && !sending);
	const time = new Intl.DateTimeFormat(undefined, { dateStyle: 'short', timeStyle: 'short' });

	async function onSubmit(event: SubmitEvent) {
		event.preventDefault();
		if (!canSend) return;

		sending = true;
		sendError = '';
		try {
			await postJSON<ChatMessage>(`/api/chats/${data.chatId}/messages`, { text: text.trim() });
			text = '';
			await invalidateAll();
		} catch (e) {
			sendError = e instanceof Error ? e.message : String(e);
		} finally {
			sending = false;
		}
	}
</script>

<!--
	Rows are not scroll anchors: anchoring parks a new turn near the top to leave room for a
	streamed reply, which this chat does not have. The view follows the live edge instead.
-->
<MessageScroller.Provider autoScroll defaultScrollPosition="end">
	<div class="mx-auto flex h-dvh w-full max-w-3xl flex-col gap-4">
		<div class="flex flex-col gap-1 px-8 pt-8">
			<div class="font-medium">Chat</div>
			<div class="text-muted-foreground font-mono text-xs">{data.chatId}</div>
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
						<MessageScroller.Content aria-busy={sending} class="gap-6 px-8 py-0">
							{#each data.messages as message (message.id)}
								<MessageScroller.Item messageId={message.id}>
									{#if message.kind === 'user'}
										<Message.Root align="end">
											<Message.Content>
												<Bubble.Root align="end" variant="muted">
													<Bubble.Content class="whitespace-pre-wrap">{message.text}</Bubble.Content>
												</Bubble.Root>
												<Message.Footer>
													<time datetime={message.timestamp}>
														{time.format(new Date(message.timestamp))}
													</time>
												</Message.Footer>
											</Message.Content>
										</Message.Root>
									{:else}
										<Message.Root>
											<Message.Content class="gap-3">
												<Message.Header>{message.author.name}</Message.Header>
												<Bubble.Root variant="ghost">
													<Bubble.Content class="whitespace-pre-wrap">{message.text}</Bubble.Content>
												</Bubble.Root>
												<Message.Footer>
													<time datetime={message.timestamp}>
														{time.format(new Date(message.timestamp))}
													</time>
												</Message.Footer>
											</Message.Content>
										</Message.Root>
									{/if}
								</MessageScroller.Item>
							{/each}
						</MessageScroller.Content>
					</MessageScroller.Viewport>
					<MessageScroller.Button />
				</MessageScroller.Root>
			{/if}
		</div>
		<div class="px-8 pb-8">
			<form bind:this={form} onsubmit={onSubmit} class="w-full">
				{#if sendError}
					<p class="text-destructive mb-2 text-sm">{sendError}</p>
				{/if}
				<InputGroup.Root>
					<InputGroup.Textarea
						bind:value={text}
						placeholder="Write a message…"
						aria-label="Message"
						class="min-h-14"
						maxlength={10000}
						disabled={sending}
						onkeydown={(event) => {
							if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
								event.preventDefault();
								form?.requestSubmit();
							}
						}}
					/>
					<InputGroup.Addon align="block-end" class="pt-1">
						<InputGroup.Button
							type="submit"
							variant="default"
							size="icon-sm"
							disabled={!canSend}
							class="ml-auto"
						>
							<ArrowUpIcon />
							<span class="sr-only">Send</span>
						</InputGroup.Button>
					</InputGroup.Addon>
				</InputGroup.Root>
			</form>
		</div>
	</div>
</MessageScroller.Provider>
