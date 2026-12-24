<script lang="ts">
	import { Streamdown } from 'svelte-streamdown';
	import MarkdownCode from './markdown-code.svelte';

	let { content, class: className }: { content: string; class?: string } = $props();
</script>

<Streamdown {content} static baseTheme="shadcn" class={className}>
	{#snippet code({ token })}
		<MarkdownCode code={token.text} language={token.lang ?? ''} />
	{/snippet}
</Streamdown>
