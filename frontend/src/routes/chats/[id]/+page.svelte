<script lang="ts">
	import { tick } from 'svelte';
	import { invalidateAll } from '$app/navigation';
	import { postJSON, type Message } from '#lib/api.ts';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	let log: HTMLElement;

	const time = new Intl.DateTimeFormat(undefined, { dateStyle: 'short', timeStyle: 'short' });

	let text = $state('');
	let sending = $state(false);
	let sendError = $state('');

	$effect(() => {
		data.messages;
		tick().then(() => log.scrollTo({ top: log.scrollHeight }));
	});

	async function send(event: SubmitEvent) {
		event.preventDefault();
		if (!text.trim() || sending) return;

		sending = true;
		sendError = '';
		try {
			await postJSON<Message>(`/api/chats/${data.chatId}/messages`, { text });
			text = '';
			await invalidateAll();
		} catch (e) {
			sendError = e instanceof Error ? e.message : String(e);
		} finally {
			sending = false;
		}
	}

	function onKeydown(event: KeyboardEvent) {
		if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
			event.preventDefault();
			(event.currentTarget as HTMLTextAreaElement).form?.requestSubmit();
		}
	}
</script>

<main>
	<header>{data.chatId}</header>

	<ol bind:this={log}>
		{#each data.messages as message (message.id)}
			<li class={message.kind}>
				<div class="meta">
					<span class="author">{message.author.name}</span>
					<time datetime={message.timestamp}>{time.format(new Date(message.timestamp))}</time>
				</div>
				<p>{message.text}</p>
			</li>
		{:else}
			<li class="empty">No messages yet</li>
		{/each}
	</ol>

	<form onsubmit={send}>
		{#if sendError}
			<p class="error">{sendError}</p>
		{/if}
		<textarea
			bind:value={text}
			onkeydown={onKeydown}
			placeholder="Write a message…"
			aria-label="Message"
			rows="2"
			maxlength="10000"
			disabled={sending}
		></textarea>
		<button type="submit" disabled={sending || !text.trim()}>Send</button>
	</form>
</main>

<style>
	main {
		display: flex;
		flex-direction: column;
		height: 100dvh;
		max-width: 48rem;
		margin: 0 auto;
		font-family: system-ui, sans-serif;
	}

	header {
		padding: 0.75rem 1rem;
		border-bottom: 1px solid #ddd;
		font-family: ui-monospace, monospace;
		font-size: 0.85rem;
		color: #666;
	}

	ol {
		flex: 1;
		overflow-y: auto;
		list-style: none;
		margin: 0;
		padding: 1rem;
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
	}

	li {
		max-width: 80%;
		padding: 0.5rem 0.75rem;
		border-radius: 0.75rem;
		background: #f1f1f4;
	}

	li.user {
		align-self: flex-end;
		background: #dbeafe;
	}

	li.empty {
		align-self: center;
		background: none;
		color: #888;
	}

	.meta {
		display: flex;
		gap: 0.5rem;
		font-size: 0.75rem;
		color: #666;
	}

	.author {
		font-weight: 600;
	}

	li p {
		margin: 0.25rem 0 0;
		white-space: pre-wrap;
	}

	form {
		display: grid;
		grid-template-columns: 1fr auto;
		gap: 0.5rem;
		padding: 0.75rem 1rem;
		border-top: 1px solid #ddd;
	}

	textarea {
		resize: none;
		padding: 0.5rem 0.75rem;
		border: 1px solid #ccc;
		border-radius: 0.5rem;
		font: inherit;
	}

	button {
		padding: 0 1.25rem;
		border: none;
		border-radius: 0.5rem;
		background: #2563eb;
		color: white;
		font: inherit;
		cursor: pointer;
	}

	button:disabled {
		opacity: 0.5;
		cursor: default;
	}

	.error {
		grid-column: 1 / -1;
		margin: 0;
		color: #b91c1c;
		font-size: 0.85rem;
	}
</style>
