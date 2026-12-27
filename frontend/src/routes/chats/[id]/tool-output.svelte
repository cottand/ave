<script lang="ts" module>
	// A call's output never changes once stored, so each is fetched once.
	const outputs = new Map<string, Promise<string>>();

	function load(url: string) {
		let output = outputs.get(url);
		if (!output) {
			output = fetch(url).then(async (res) => {
				const body: { text?: string; error?: string } = await res.json().catch(() => ({}));
				if (!res.ok || body.text === undefined) {
					throw new Error(body.error ? `No output: ${body.error}.` : `Loading the output failed (${res.status}).`);
				}
				return body.text;
			});
			output.catch(() => outputs.delete(url));
			outputs.set(url, output);
		}
		return output;
	}

	// pretty is the output re-indented when it is JSON.
	function pretty(text: string) {
		const trimmed = text.trim();
		if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) return null;
		try {
			return JSON.stringify(JSON.parse(trimmed), null, 2);
		} catch {
			return null;
		}
	}

	// markdownSource keeps the lines of the header that page outputs start with
	// ("Title: …", "URL: …", which characters) on their own lines once rendered.
	function markdownSource(text: string) {
		if (!/^(Title|URL): /.test(text)) return text;
		const end = text.indexOf('\n\n');
		const head = end < 0 ? text : text.slice(0, end);
		return head.replaceAll('\n', '  \n') + text.slice(head.length);
	}
</script>

<script lang="ts">
	import Markdown from '#lib/components/markdown/markdown.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as CodeBlock from '#lib/components/ui/code-block/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';

	// markdown says the tool writes markdown, e.g. a page it read.
	let { url, markdown = false }: { url: string; markdown?: boolean } = $props();

	let text = $state<string>();
	let error = $state<string>();
	let raw = $state(false);

	$effect(() => {
		text = error = undefined;
		load(url).then(
			(t) => (text = t),
			(e: Error) => (error = e.message)
		);
	});

	const json = $derived(text === undefined ? null : pretty(text));
	const format = $derived(json !== null ? 'JSON' : markdown ? 'Markdown' : null);
</script>

{#if error}
	<p class="text-muted-foreground text-sm">{error}</p>
{:else if text === undefined}
	<div class="text-muted-foreground flex items-center gap-2 text-sm"><Spinner /> Loading the output…</div>
{:else}
	<CodeBlock.Root size="sm" class="flex min-h-0 flex-col">
		<CodeBlock.Header>
			<CodeBlock.Title>{raw ? 'Raw' : (format ?? 'Output')}</CodeBlock.Title>
			<CodeBlock.Actions>
				{#if format}
					<Button size="xs" variant="ghost" aria-pressed={raw} onclick={() => (raw = !raw)}>
						{raw ? `Show ${format}` : 'Show raw'}
					</Button>
				{/if}
				<CodeBlock.CopyButton value={text} />
			</CodeBlock.Actions>
		</CodeBlock.Header>
		{#if format === 'Markdown' && !raw}
			<div class="scrollbar-thin min-h-0 flex-1 overflow-auto px-4 pt-2 pb-4 text-sm">
				<Markdown content={markdownSource(text)} class="min-w-0" />
			</div>
		{:else}
			<CodeBlock.Content wrap code={raw || json === null ? text : json} class="min-h-0 flex-1" />
		{/if}
	</CodeBlock.Root>
{/if}
