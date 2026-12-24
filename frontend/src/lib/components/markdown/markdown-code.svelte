<script lang="ts">
	import * as CodeBlock from '#lib/components/ui/code-block/index.js';
	import { useHighlightedCode } from '#lib/hooks/use-highlighted-code.svelte.js';

	let { code, language }: { code: string; language: string } = $props();

	const lines = useHighlightedCode(
		() => code,
		() => language
	);
</script>

<CodeBlock.Root size="sm">
	<CodeBlock.Header>
		<CodeBlock.Title>{language || 'text'}</CodeBlock.Title>
		<CodeBlock.Actions>
			<CodeBlock.CopyButton value={code} />
		</CodeBlock.Actions>
	</CodeBlock.Header>
	<CodeBlock.Content>
		{#each lines.current as line, index (index)}
			<CodeBlock.Line code={line} />
		{/each}
	</CodeBlock.Content>
</CodeBlock.Root>
