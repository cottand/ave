<script lang="ts">
	import CircleIcon from '@lucide/svelte/icons/circle';
	import CircleCheckIcon from '@lucide/svelte/icons/circle-check-big';
	import CircleDotIcon from '@lucide/svelte/icons/circle-dot';
	import ListChecksIcon from '@lucide/svelte/icons/list-checks';
	import type { TodoItem } from '#lib/api.ts';
	import * as Trace from '#lib/components/ui/trace/index.js';

	// open shows the items; a finished turn's plan starts folded.
	let { items, open = true }: { items: TodoItem[]; open?: boolean } = $props();

	const done = $derived(items.filter((i) => i.status === 'done').length);
</script>

<Trace.Root>
	<Trace.Collapsible {open}>
		<Trace.CollapsibleTrigger>
			<Trace.Line>
				<Trace.Icon>
					<ListChecksIcon />
				</Trace.Icon>
				<Trace.Title>Plan · {done} of {items.length} done</Trace.Title>
			</Trace.Line>
		</Trace.CollapsibleTrigger>
		<Trace.CollapsibleContent>
			<ul class="ms-7 flex flex-col gap-1 py-1 text-sm">
				{#each items as item, index (index)}
					<li class="flex items-start gap-2">
						{#if item.status === 'done'}
							<CircleCheckIcon class="text-muted-foreground mt-0.5 size-4 shrink-0" />
							<span class="text-muted-foreground line-through">{item.text}</span>
						{:else if item.status === 'in_progress'}
							<CircleDotIcon class="text-primary mt-0.5 size-4 shrink-0" />
							<span class="font-medium">{item.text}</span>
						{:else}
							<CircleIcon class="text-muted-foreground mt-0.5 size-4 shrink-0" />
							<span>{item.text}</span>
						{/if}
					</li>
				{/each}
			</ul>
		</Trace.CollapsibleContent>
	</Trace.Collapsible>
</Trace.Root>
