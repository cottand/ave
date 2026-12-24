<script lang="ts">
	import * as Tooltip from '#lib/components/ui/tooltip/index.js';
	import { clock, relativeTime } from '#lib/clock.svelte.ts';

	let { iso, class: className }: { iso: string; class?: string } = $props();

	const date = $derived(new Date(iso));
	const exact = new Intl.DateTimeFormat(undefined, { dateStyle: 'short', timeStyle: 'medium' });
</script>

<Tooltip.Root>
	<Tooltip.Trigger class={className}>
		{#snippet child({ props })}
			<time {...props} datetime={iso}>{relativeTime(date, clock.now)}</time>
		{/snippet}
	</Tooltip.Trigger>
	<Tooltip.Content>{exact.format(date)}</Tooltip.Content>
</Tooltip.Root>
