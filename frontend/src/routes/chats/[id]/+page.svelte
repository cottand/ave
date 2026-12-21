<script lang="ts">
	import MessageCircleDashedIcon from '@lucide/svelte/icons/message-circle-dashed';
	import * as Bubble from '#lib/components/ui/bubble/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Message from '#lib/components/ui/message/index.js';
	import * as MessageScroller from '#lib/components/ui/message-scroller/index.js';
	import Composer from './composer.svelte';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	const time = new Intl.DateTimeFormat(undefined, { dateStyle: 'short', timeStyle: 'short' });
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
						<MessageScroller.Content class="gap-6 px-8 py-0">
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
			<Composer chatId={data.chatId} />
		</div>
	</div>
</MessageScroller.Provider>
