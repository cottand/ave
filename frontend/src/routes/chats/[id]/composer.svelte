<script lang="ts">
	import ArrowUpIcon from '@lucide/svelte/icons/arrow-up';
	import { useMessageScroller } from '@shadcn-svelte/primitives/message-scroller';
	import { invalidateAll } from '$app/navigation';
	import { postJSON, type Message } from '#lib/api.ts';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';

	let { chatId }: { chatId: string } = $props();

	const scroller = useMessageScroller();

	let text = $state('');
	let sending = $state(false);
	let sendError = $state('');
	let form = $state<HTMLFormElement | null>(null);

	const canSend = $derived(text.trim().length > 0 && !sending);

	async function onSubmit(event: SubmitEvent) {
		event.preventDefault();
		if (!canSend) return;

		sending = true;
		sendError = '';
		try {
			await postJSON<Message>(`/api/chats/${chatId}/messages`, { text: text.trim() });
			text = '';
			// Sending re-engages following even if the reader had scrolled up.
			scroller.scrollToEnd({ behavior: 'smooth' });
			await invalidateAll();
		} catch (e) {
			sendError = e instanceof Error ? e.message : String(e);
		} finally {
			sending = false;
		}
	}
</script>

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
			<InputGroup.Button type="submit" variant="default" size="icon-sm" disabled={!canSend} class="ml-auto">
				<ArrowUpIcon />
				<span class="sr-only">Send</span>
			</InputGroup.Button>
		</InputGroup.Addon>
	</InputGroup.Root>
</form>
